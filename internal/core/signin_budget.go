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

// failBudget counts the failure rows written in the current minute and what was left out.
//
// A failure beyond its budget is counted and not written. The summary for a minute is written
// when the minute ends, by the timer of StartSignIn (flushSummaries), and, if a sign-in write
// comes first, by that write; a stop of the server writes the summary of the minute in
// progress. The state is in memory, so a crash loses the counts of the minute in progress;
// the account's own counters and lockout.start are not affected.
//
// The state changes only after the transaction that wrote for it has committed: a budgetTx
// holds what a transaction would change and applies it once the commit has succeeded, so a
// rolled-back transaction leaves the counts as they were, for the next attempt, and a row
// counted as written is a row that was. txMu is held for the whole transaction so that no
// other transaction reads the state between the writes and the apply; it is taken before the
// database's write lock and never while another lock is held.
type failBudget struct {
	txMu sync.Mutex // serialises the transactions that use the budget

	mu                sync.Mutex // guards the fields below; held briefly, never across a write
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

// budgetTx is what one write transaction will change in the budget, held until it commits.
type budgetTx struct {
	b *failBudget
	// rolled is set when the transaction wrote the summary of the minute the budget holds, or
	// moved on to a new one; minute is the one it moves to (zero after a drain).
	rolled bool
	minute time.Time
	// counted says what to add after the commit: "" for nothing, else the kind, with written
	// telling a row that was written from one that was left out.
	counted string
	written bool
	target  int64
}

// run runs fn in one write transaction of st, with a budgetTx for the budget's part of it, and
// applies the budgetTx only if the transaction committed.
func (b *failBudget) run(ctx context.Context, st *store.Store, fn func(q store.Querier, bt *budgetTx) error) error {
	b.txMu.Lock()
	defer b.txMu.Unlock()
	bt := &budgetTx{b: b}
	if err := st.WithTx(ctx, func(q store.Querier) error { return fn(q, bt) }); err != nil {
		return err
	}
	bt.apply()
	return nil
}

// apply moves the budget on and counts, once the transaction has committed.
func (bt *budgetTx) apply() {
	b := bt.b
	b.mu.Lock()
	defer b.mu.Unlock()
	if bt.rolled {
		b.minute = bt.minute
		b.accountWritten, b.unknownWritten = 0, 0
		b.accountSuppressed, b.unknownSuppressed = 0, 0
		b.targets = nil
	}
	switch {
	case bt.counted == "":
	case bt.written && bt.counted == kindAccount:
		b.accountWritten++
	case bt.written:
		b.unknownWritten++
	case bt.counted == kindAccount:
		b.accountSuppressed++
		if b.targets == nil {
			b.targets = map[int64]int{}
		}
		b.targets[bt.target]++
	default:
		b.unknownSuppressed++
	}
}

// roll moves the transaction on to the minute of now. When a minute has passed and rows were
// left out in it, it writes the summary row for each kind that overflowed, through q. The
// counts are cleared by apply, after the commit. Calling it again in the same transaction does
// nothing.
func (bt *budgetTx) roll(ctx context.Context, q store.Querier, now time.Time) error {
	if bt.rolled {
		return nil
	}
	b := bt.b
	minute := now.UTC().Truncate(time.Minute)
	b.mu.Lock()
	held := b.minute
	b.mu.Unlock()
	if held.Equal(minute) {
		return nil
	}
	if !held.IsZero() {
		if err := b.writeSummaries(ctx, q, held.Add(time.Minute)); err != nil {
			return err
		}
	}
	bt.rolled, bt.minute = true, minute
	return nil
}

// drain writes the summary of the minute in progress, for a server that is stopping, dated at
// at (the end of the minute, or now if sooner), and clears the counts at the commit.
func (bt *budgetTx) drain(ctx context.Context, q store.Querier, now time.Time) error {
	b := bt.b
	b.mu.Lock()
	held := b.minute
	b.mu.Unlock()
	if held.IsZero() {
		return nil
	}
	at := held.Add(time.Minute)
	if now.Before(at) {
		at = now
	}
	if err := b.writeSummaries(ctx, q, at); err != nil {
		return err
	}
	bt.rolled, bt.minute = true, time.Time{}
	return nil
}

// writeSummaries writes the signin.failures_suppressed rows of the minute b holds, dated at:
// one for each kind that overflowed. An account row names the largest 20 targets, largest
// first (ties by user id), and the rest as one count. A target outside the 20 is counted only
// in that rest. The caller holds txMu, so the counts do not move while this reads them.
func (b *failBudget) writeSummaries(ctx context.Context, q store.Querier, at time.Time) error {
	b.mu.Lock()
	minute := b.minute.Format(time.RFC3339)
	accountSuppressed, unknownSuppressed := b.accountSuppressed, b.unknownSuppressed
	list := make([]summaryTarget, 0, len(b.targets))
	for id, n := range b.targets {
		list = append(list, summaryTarget{UserID: id, Count: n})
	}
	b.mu.Unlock()
	if accountSuppressed > 0 {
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
			"minute": minute, "kind": kindAccount, "suppressed": accountSuppressed, "targets": list, "rest": rest,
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
	if unknownSuppressed > 0 {
		detail, err := json.Marshal(map[string]any{"minute": minute, "kind": kindUnknown, "suppressed": unknownSuppressed})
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

// flush writes the summary of a minute that has ended, if one is due, in the transaction.
func (bt *budgetTx) flush(ctx context.Context, q store.Querier, now time.Time) error {
	return bt.roll(ctx, q, now)
}

// admit rolls the transaction to the minute of now and reports whether a failure row of the
// kind may be written. target is the user id of an account failure, 0 for an unknown name. A
// failure that may not is counted, against its target for the account kind, once the
// transaction commits. The row itself counts as written only then too.
func (bt *budgetTx) admit(ctx context.Context, q store.Querier, now time.Time, kind string, target int64) (bool, error) {
	if err := bt.roll(ctx, q, now); err != nil {
		return false, err
	}
	b := bt.b
	b.mu.Lock()
	accountWritten, unknownWritten := b.accountWritten, b.unknownWritten
	b.mu.Unlock()
	if bt.rolled {
		accountWritten, unknownWritten = 0, 0
	}
	bt.counted, bt.target = kindUnknown, target
	written := unknownWritten < unknownFailureBudget
	if kind == kindAccount {
		bt.counted = kindAccount
		written = accountWritten < accountFailureBudget
	}
	bt.written = written
	return written, nil
}

// due reports whether a summary should be written now: a minute with rows left out has ended
// at now, or, for final, there are rows left out in the minute in progress. It reads the state
// only, so the timer can ask each second without opening a transaction.
func (b *failBudget) due(now time.Time, final bool) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.minute.IsZero() || (b.accountSuppressed == 0 && b.unknownSuppressed == 0) {
		return false
	}
	return final || !b.minute.Equal(now.UTC().Truncate(time.Minute))
}
