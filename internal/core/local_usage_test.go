package core_test

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/core"
	"github.com/djm56/cairnbook/internal/store"
)

// usageClock is the fixed time the clock tests run at.
var usageClock = time.Date(2026, 12, 15, 23, 59, 30, 0, time.UTC)

// pricesFor is a ModelPriceSet request for model-a on day with every price 1.
func pricesFor(day string) core.ModelPriceSetRequest {
	return core.ModelPriceSetRequest{
		Model: "model-a", EffectiveFrom: day, InputPrice: "1", OutputPrice: "1",
		CacheReadPrice: "1", CacheWrite5mPrice: "1", CacheWrite1hPrice: "1",
	}
}

// operatorCtx is an operator's context.
func operatorCtx() context.Context {
	return core.WithCaller(context.Background(), core.Caller{Agent: "ops", Role: core.RoleOperator})
}

// TestModelPriceSetUsesTheServersDay checks the day rules against a fixed clock, which a conformance
// case cannot move: today is the UTC day of the clock, the default is today, tomorrow is refused with
// the fixed reason, and a day close to midnight is not shifted by the machine's own zone.
func TestModelPriceSetUsesTheServersDay(t *testing.T) {
	l, _ := openLocal(t)
	l.SetClock(func() time.Time { return usageClock.In(time.FixedZone("far", 14*3600)) }) // a zone ahead of UTC

	def, err := l.ModelPriceSet(operatorCtx(), pricesFor(""))
	if err != nil || def.EffectiveFrom != "2026-12-15" {
		t.Fatalf("default day = %+v, %v; want 2026-12-15, the UTC day of the clock", def, err)
	}
	tomorrow, err := l.ModelPriceSet(operatorCtx(), pricesFor("2026-12-16"))
	if core.KindOf(err) != core.KindInvalid || !strings.HasSuffix(err.Error(), "effective_from must not be after today (UTC)") {
		t.Errorf("tomorrow = %+v, %v; want invalid with the fixed reason", tomorrow, err)
	}
	if _, err := l.ModelPriceSet(operatorCtx(), pricesFor("2026-12-15")); err != nil {
		t.Errorf("today again (same day as the latest): %v", err)
	}
	if _, err := l.ModelPriceSet(operatorCtx(), pricesFor("2026-12-14")); core.KindOf(err) != core.KindInvalid {
		t.Errorf("yesterday after today: error %v, want invalid (backdated)", err)
	}
	list, err := l.ModelPriceList(operatorCtx(), core.ModelPriceListRequest{})
	if err != nil || len(list.Prices) != 2 {
		t.Errorf("prices = %+v, %v; want the two accepted", list, err)
	}
}

// TestUsageReportRecordedByAndClock checks that a report is recorded as project:agent, that the
// collector's name is kept as it is, and that the project is created at the clock's time.
func TestUsageReportRecordedByAndClock(t *testing.T) {
	l, st := openLocal(t)
	l.SetClock(func() time.Time { return usageClock })
	rec := core.UsageRecord{MessageID: "m1", Model: "model-a", SessionID: "s", OccurredAt: "2026-12-15T10:00:00Z"}
	for _, agentName := range []string{"main", core.CollectorAgent} {
		rec.MessageID = "m-" + agentName
		if _, err := l.UsageReport(agent("acme-api", agentName), core.UsageReportRequest{Records: []core.UsageRecord{rec}}); err != nil {
			t.Fatalf("report as %s: %v", agentName, err)
		}
		var by, at string
		if err := st.WithReadTx(context.Background(), func(q store.Querier) error {
			return q.QueryRowContext(context.Background(),
				`SELECT recorded_by, recorded_at FROM token_usage WHERE message_id = ?`, rec.MessageID).Scan(&by, &at)
		}); err != nil {
			t.Fatalf("read %s: %v", rec.MessageID, err)
		}
		if by != "acme-api:"+agentName {
			t.Errorf("recorded_by = %q, want %q", by, "acme-api:"+agentName)
		}
		if at != "2026-12-15T23:59:30.000000000Z" {
			t.Errorf("recorded_at = %q, want the clock's time", at)
		}
	}
}

// TestUsageSummaryOffsetCannotOverflow checks that an offset at the top of the integer range is an
// empty page, and an offset past the clamp is not an error or a wrapped negative.
func TestUsageSummaryOffsetCannotOverflow(t *testing.T) {
	l, _ := openLocal(t)
	rec := core.UsageRecord{MessageID: "m1", Model: "model-a", SessionID: "s", OccurredAt: "2026-12-15T10:00:00Z"}
	if _, err := l.UsageReport(agent("acme-api", "main"), core.UsageReportRequest{Records: []core.UsageRecord{rec}}); err != nil {
		t.Fatal(err)
	}
	for _, off := range []int{math.MaxInt32, math.MaxInt32 + 1, math.MaxInt64} {
		for _, limit := range []int{0, 1, 100} {
			got, err := l.UsageSummary(operatorCtx(), core.UsageSummaryRequest{Limit: limit, Offset: off})
			if err != nil {
				t.Errorf("offset %d limit %d: %v", off, limit, err)
				continue
			}
			if len(got.Rows) != 0 || got.Total != 1 || got.Totals.Messages != 1 {
				t.Errorf("offset %d limit %d = %d rows, total %d, messages %d; want an empty page of one group", off, limit, len(got.Rows), got.Total, got.Totals.Messages)
			}
		}
	}
}

// TestAIReviewNameIsReservedForWrites checks the reserved name of the AI review (CONTRACT §9
// item 96) against an agent write, usage_report and an operator call, in lower and upper case:
// each is invalid, and the message does not echo the name. A read is not refused.
func TestAIReviewNameIsReservedForWrites(t *testing.T) {
	l, _ := openLocal(t)
	for _, name := range []string{core.ReviewAgent, "AI-REVIEW", "Ai-Review"} {
		_, err := l.TaskStart(agent("acme-api", name), core.TaskStartRequest{Title: "t", Goal: "g"})
		if core.KindOf(err) != core.KindInvalid {
			t.Errorf("TaskStart as %s: %v, want invalid", name, err)
		} else if strings.Contains(strings.ToLower(err.Error()), "ai-review") {
			t.Errorf("TaskStart as %s echoes the name: %v", name, err)
		}
		rec := core.UsageRecord{MessageID: "m-" + name, Model: "model-a", SessionID: "s", OccurredAt: "2026-12-15T10:00:00Z"}
		if _, err := l.UsageReport(agent("acme-api", name), core.UsageReportRequest{Records: []core.UsageRecord{rec}}); core.KindOf(err) != core.KindInvalid {
			t.Errorf("UsageReport as %s: %v, want invalid (only the collector's name is let through)", name, err)
		}
		named := core.WithCaller(context.Background(), core.Caller{Agent: name, Role: core.RoleOperator})
		if _, err := l.ModelPriceSet(named, pricesFor("2020-01-01")); core.KindOf(err) != core.KindInvalid {
			t.Errorf("ModelPriceSet named as %s: %v, want invalid", name, err)
		}
	}
	if _, err := l.TaskCurrent(agent("acme-api", core.ReviewAgent)); err != nil {
		t.Errorf("TaskCurrent as the AI review: %v", err)
	}
	// A name that only contains it is an ordinary agent name.
	if _, err := l.TaskStart(agent("acme-api", "ai-review2"), core.TaskStartRequest{Title: "t", Goal: "g"}); err != nil {
		t.Errorf("TaskStart as ai-review2: %v", err)
	}
}

// TestCollectorNameIsReservedForWrites checks the reserved name against writes that conformance
// does not reach with a name set at this layer: an agent write, and the operator's name.
func TestCollectorNameIsReservedForWrites(t *testing.T) {
	l, _ := openLocal(t)
	_, err := l.TaskStart(agent("acme-api", core.CollectorAgent), core.TaskStartRequest{Title: "t", Goal: "g"})
	if core.KindOf(err) != core.KindInvalid {
		t.Errorf("TaskStart as the collector: %v, want invalid", err)
	}
	named := core.WithCaller(context.Background(), core.Caller{Agent: core.CollectorAgent, Role: core.RoleOperator})
	if _, err := l.ModelPriceSet(named, pricesFor("2020-01-01")); core.KindOf(err) != core.KindInvalid {
		t.Errorf("ModelPriceSet named as the collector: %v, want invalid", err)
	}
	// The name is fine on a read, and on the one write it is reserved for.
	if _, err := l.TaskCurrent(agent("acme-api", core.CollectorAgent)); err != nil {
		t.Errorf("TaskCurrent as the collector: %v", err)
	}
}
