package core

import (
	"context"
	"encoding/json"
	"sort"
	"sync"
	"time"

	"github.com/djm56/cairnbook/internal/store"
)

// The bounds on failure rows (DESIGN §5.6.9). account_events is append-only and cannot be
// pruned, so a flood of failures must not grow it without limit. Failures against an
// existing account and failures of an unknown name have a budget each, so a flood of one
// kind cannot hide the other.
const (
	// accountFailureBudget is the signin.failure rows a minute for failures against an
	// existing account, from every address together.
	accountFailureBudget = 30
	// unknownFailureBudget is the signin.failure rows a minute for unknown names.
	unknownFailureBudget = 10
	// summaryTargets is the most targets a signin.failures_suppressed row names.
	summaryTargets = 20
)

// The kinds a suppressed-failures row names.
const (
	kindAccount = "account"
	kindUnknown = "unknown"
)

// failBudget counts the failure rows written in the current minute and what was left out. It
// is used only inside a write transaction of the sign-in, so its mutex is held for one
// decision and one insert, and never while another lock is waited for.
//
// A failure beyond its budget is counted and not written. The summary for a minute is written
// by the first sign-in write of a later minute (flush): there is no timer, so a minute whose
// summary is due and with no later sign-in activity is written at the next one. The state is
// in memory, so a restart before the flush loses that minute's counts; the account's own
// counters and lockout.start are not affected.
type failBudget struct {
	mu                sync.Mutex
	minute            time.Time
	accountWritten    int
	unknownWritten    int
	accountSuppressed int
	unknownSuppressed int
	targets           map[int64]int
}

// summaryTarget is one target of an account summary: a user id and how many of its failure
// rows were left out in the minute.
type summaryTarget struct {
	UserID int64 `json:"user_id"`
	Count  int   `json:"count"`
}

// roll moves the budget on to the minute of now. When a minute has passed and rows were left
// out in it, it writes the summary row for each kind that overflowed, through q, before the
// counts start again. The caller holds b.mu and is inside a write transaction.
func (b *failBudget) roll(ctx context.Context, q store.Querier, now time.Time) error {
	minute := now.UTC().Truncate(time.Minute)
	if b.minute.Equal(minute) {
		return nil
	}
	if !b.minute.IsZero() {
		if err := b.writeSummaries(ctx, q); err != nil {
			return err
		}
	}
	b.minute = minute
	b.accountWritten, b.unknownWritten = 0, 0
	b.accountSuppressed, b.unknownSuppressed = 0, 0
	b.targets = nil
	return nil
}

// writeSummaries writes the signin.failures_suppressed rows of the minute b holds: one for
// each kind that overflowed. An account row names the largest 20 targets, largest first
// (ties by user id), and the rest as one count. A target outside the 20 is counted only in
// that rest.
func (b *failBudget) writeSummaries(ctx context.Context, q store.Querier) error {
	at := b.minute.Add(time.Minute)
	minute := b.minute.Format(time.RFC3339)
	if b.accountSuppressed > 0 {
		list := make([]summaryTarget, 0, len(b.targets))
		for id, n := range b.targets {
			list = append(list, summaryTarget{UserID: id, Count: n})
		}
		sort.Slice(list, func(i, j int) bool {
			if list[i].Count != list[j].Count {
				return list[i].Count > list[j].Count
			}
			return list[i].UserID < list[j].UserID
		})
		rest := 0
		if len(list) > summaryTargets {
			for _, t := range list[summaryTargets:] {
				rest += t.Count
			}
			list = list[:summaryTargets]
		}
		detail, err := json.Marshal(map[string]any{
			"minute": minute, "kind": kindAccount, "suppressed": b.accountSuppressed, "targets": list, "rest": rest,
		})
		if err != nil {
			return err
		}
		if err := store.InsertAccountEvent(ctx, q, store.AccountEventNew{
			OccurredAt: at, ActorKind: "anonymous", Action: "signin.failures_suppressed", Detail: string(detail),
		}); err != nil {
			return err
		}
	}
	if b.unknownSuppressed > 0 {
		detail, err := json.Marshal(map[string]any{"minute": minute, "kind": kindUnknown, "suppressed": b.unknownSuppressed})
		if err != nil {
			return err
		}
		if err := store.InsertAccountEvent(ctx, q, store.AccountEventNew{
			OccurredAt: at, ActorKind: "anonymous", Action: "signin.failures_suppressed", Detail: string(detail),
		}); err != nil {
			return err
		}
	}
	return nil
}

// flush writes the summary of a minute that has ended, if one is due, in the transaction q.
func (b *failBudget) flush(ctx context.Context, q store.Querier, now time.Time) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.roll(ctx, q, now)
}

// admit rolls the budget to the minute of now and reports whether a failure row of the kind
// may be written. target is the user id of an account failure, 0 for an unknown name. A
// failure that may not is counted, against its target for the account kind.
func (b *failBudget) admit(ctx context.Context, q store.Querier, now time.Time, kind string, target int64) (bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.roll(ctx, q, now); err != nil {
		return false, err
	}
	switch kind {
	case kindAccount:
		if b.accountWritten < accountFailureBudget {
			b.accountWritten++
			return true, nil
		}
		b.accountSuppressed++
		if b.targets == nil {
			b.targets = map[int64]int{}
		}
		b.targets[target]++
	default:
		if b.unknownWritten < unknownFailureBudget {
			b.unknownWritten++
			return true, nil
		}
		b.unknownSuppressed++
	}
	return false, nil
}
