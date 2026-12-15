package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math/big"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// usageNow is the fixed clock of the usage tests: "today" is 2026-12-15 (UTC). Every function
// under test takes its clock as an argument, so no test reads the wall clock.
var usageNow = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

// fixedClock returns a Clock that always reads t.
func fixedClock(t time.Time) Clock { return func() time.Time { return t } }

// priceA and priceB are two prices for one model, in nano-dollars for one token. B is twice A.
var (
	priceA = PriceNano{Input: 1000, Output: 5000, CacheRead: 100, CacheWrite5m: 1250, CacheWrite1h: 2000}
	priceB = PriceNano{Input: 2000, Output: 10000, CacheRead: 200, CacheWrite5m: 2500, CacheWrite1h: 4000}
)

// msgCost is the cost, in nano-dollars, of the message mkRec makes with output tokens out, at
// priceA: 10 input, out output, 1000 cache read, 100 five-minute and 50 one-hour cache-write tokens.
func msgCost(out int64) int64 {
	return 10*1000 + out*5000 + 1000*100 + 100*1250 + 50*2000
}

// mkRec returns a usage record of message id for model, with the counts msgCost describes and the
// given output tokens.
func mkRec(id, model string, out int64, at time.Time) UsageRecord {
	return UsageRecord{
		MessageID: id, Model: model, SessionID: "sess-1", OccurredAt: at,
		Counts: UsageCounts{Input: 10, Output: out, CacheRead: 1000, CacheWrite5m: 100, CacheWrite1h: 50},
	}
}

// activeTask inserts an active task of project, started at started, and returns its id.
func activeTask(t *testing.T, s *Store, id, project string, started time.Time) string {
	t.Helper()
	task := newTask(id, project, started)
	task.Status = "active"
	task.StartedAt = &started
	insertTask(t, s, task)
	return id
}

// recordAs runs one usage_report for project and harness at now, and fails the test on error.
func recordAs(t *testing.T, s *Store, project, harness string, now time.Time, recs ...UsageRecord) UsageResult {
	t.Helper()
	var res UsageResult
	err := s.WithTx(context.Background(), func(q Querier) error {
		var err error
		res, err = RecordUsage(context.Background(), q, UsageReport{
			Project: project, Harness: harness, RecordedBy: project + ":main", Clock: fixedClock(now), Records: recs,
		})
		return err
	})
	if err != nil {
		t.Fatalf("RecordUsage: %v", err)
	}
	return res
}

// record is recordAs for the common case: project acme-api, harness claude-code, at usageNow.
func record(t *testing.T, s *Store, recs ...UsageRecord) UsageResult {
	t.Helper()
	return recordAs(t, s, "acme-api", "claude-code", usageNow, recs...)
}

// setPrice runs AddModelPrice for model on day at now, as operator "ops", and returns its result and error.
func setPrice(s *Store, model, day string, p PriceNano, now time.Time) (PriceAdded, error) {
	var out PriceAdded
	err := s.WithTx(context.Background(), func(q Querier) error {
		var err error
		out, err = AddModelPrice(context.Background(), q, ModelPriceRow{
			Model: model, EffectiveFrom: day, Price: p, SetBy: "ops",
		}, fixedClock(now))
		return err
	})
	return out, err
}

// mustSetPrice is setPrice that fails the test on error.
func mustSetPrice(t *testing.T, s *Store, model, day string, p PriceNano, now time.Time) PriceAdded {
	t.Helper()
	out, err := setPrice(s, model, day, p, now)
	if err != nil {
		t.Fatalf("AddModelPrice %s %s: %v", model, day, err)
	}
	return out
}

// countRows returns the single integer a query selects.
func countRows(t *testing.T, s *Store, query string, args ...any) int {
	t.Helper()
	var n int
	if err := s.db.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

// usageRowOf is a token_usage row as the tests read it.
type usageRowOf struct {
	task    sql.NullString
	step    sql.NullInt64
	price   sql.NullInt64
	counts  UsageCounts
	project string
}

// readUsage returns the row of message id, and fails the test when there is none.
func readUsage(t *testing.T, s *Store, id string) usageRowOf {
	t.Helper()
	var r usageRowOf
	err := s.db.QueryRow(`SELECT task_id, step_id, price_id, input_tokens, output_tokens, cache_read_tokens,
		cache_write_5m_tokens, cache_write_1h_tokens, project FROM token_usage WHERE message_id = ?`, id).
		Scan(&r.task, &r.step, &r.price, &r.counts.Input, &r.counts.Output, &r.counts.CacheRead,
			&r.counts.CacheWrite5m, &r.counts.CacheWrite1h, &r.project)
	if err != nil {
		t.Fatalf("read usage %s: %v", id, err)
	}
	return r
}

// lockOf returns the price id a task locked for a model, or 0 when it has no lock.
func lockOf(t *testing.T, s *Store, task, model string) int64 {
	t.Helper()
	l, err := GetTaskPriceLock(context.Background(), s, task, model)
	if errors.Is(err, ErrNotFound) {
		return 0
	}
	if err != nil {
		t.Fatalf("GetTaskPriceLock: %v", err)
	}
	return l.PriceID
}

// wantCost fails the test unless f's cost is exactly want nano-dollars.
func wantCost(t *testing.T, name string, f UsageFigures, want int64) {
	t.Helper()
	if f.CostNano == nil || f.CostNano.Cmp(big.NewInt(want)) != 0 {
		t.Errorf("%s: cost = %v, want %d", name, f.CostNano, want)
	}
}

// wantNoCost fails the test when f has a cost: an unpriced group must never show one, zero included.
func wantNoCost(t *testing.T, name string, f UsageFigures) {
	t.Helper()
	if f.CostNano != nil {
		t.Errorf("%s: cost = %v, want none", name, f.CostNano)
	}
}

// summary runs UsageSummary in a read transaction.
func summary(t *testing.T, s *Store, f UsageFilter) UsageSummaryResult {
	t.Helper()
	var out UsageSummaryResult
	err := s.WithReadTx(context.Background(), func(q Querier) error {
		var err error
		out, err = UsageSummary(context.Background(), q, f)
		return err
	})
	if err != nil {
		t.Fatalf("UsageSummary %+v: %v", f, err)
	}
	return out
}

// TestRecordUsageLargerOutputWins checks CONTRACT §9 items 66 and 67: a new id makes a row, the same
// id again with an equal or smaller output changes nothing, a larger output replaces all five counts
// together, an id of another project is ignored whatever its counts, a record that fits no row is
// rejected alone, and an id twice in one call is handled in order.
func TestRecordUsageLargerOutputWins(t *testing.T) {
	s := openTemp(t)
	seedProjects(t, s, "acme-api", "other")

	res := record(t, s, mkRec("m1", "model-a", 100, usageNow))
	if res.Accepted != 1 || res.Outcomes[0] != UsageAccepted {
		t.Fatalf("first report = %+v, want one accepted", res)
	}
	for name, out := range map[string]int64{"equal": 100, "smaller": 50} {
		r := mkRec("m1", "model-a", out, usageNow)
		r.Counts.Input = 999 // another count differs: it must not be taken either
		res = record(t, s, r)
		if res.Ignored != 1 || res.Outcomes[0] != UsageIgnored {
			t.Errorf("%s output: %+v, want ignored", name, res)
		}
		if got := readUsage(t, s, "m1").counts; got != mkRec("m1", "model-a", 100, usageNow).Counts {
			t.Errorf("%s output changed the counts to %+v", name, got)
		}
	}

	larger := UsageRecord{MessageID: "m1", Model: "model-a", SessionID: "sess-1", OccurredAt: usageNow,
		Counts: UsageCounts{Input: 11, Output: 300, CacheRead: 22, CacheWrite5m: 33, CacheWrite1h: 44}}
	res = record(t, s, larger)
	if res.Updated != 1 || res.Outcomes[0] != UsageUpdated {
		t.Fatalf("larger output: %+v, want updated", res)
	}
	if got := readUsage(t, s, "m1").counts; got != larger.Counts {
		t.Errorf("counts after a larger output = %+v, want all five replaced by %+v", got, larger.Counts)
	}

	// Another project's report of the same id: ignored, even with a much larger output.
	res = recordAs(t, s, "other", "claude-code", usageNow, mkRec("m1", "model-a", 9000, usageNow))
	if res.Ignored != 1 || readUsage(t, s, "m1").counts != larger.Counts || readUsage(t, s, "m1").project != "acme-api" {
		t.Errorf("another project's id: %+v, want ignored and the row unchanged", res)
	}

	// One call: a new id twice (second is ignored, equal output), a rejected record, and a good one.
	bad := mkRec("m2", "model-a", 1, usageNow)
	bad.Counts.Input = MaxUsageCount + 1
	res = record(t, s, mkRec("m3", "model-a", 5, usageNow), mkRec("m3", "model-a", 5, usageNow), bad, mkRec("m4", "model-a", 5, usageNow))
	want := []UsageOutcome{UsageAccepted, UsageIgnored, UsageRejected, UsageAccepted}
	for i, w := range want {
		if res.Outcomes[i] != w {
			t.Errorf("outcome %d = %s, want %s", i, res.Outcomes[i], w)
		}
	}
	if res.Accepted+res.Updated+res.Ignored+res.Rejected != len(want) || res.Rejected != 1 {
		t.Errorf("counts %+v do not add up to the %d records", res, len(want))
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM token_usage WHERE message_id = 'm2'`); n != 0 {
		t.Errorf("a rejected record was written (%d rows)", n)
	}
}

// TestRecordUsageAttributionStaysAfterUpdate checks CONTRACT §9 items 67 to 69: a new row takes the
// project's active task and that task's active step at report time (a pending step does not count),
// a project with no active task makes an unattributed row, and a later larger-output update never
// re-attributes the row, even though another task and step are active by then.
func TestRecordUsageAttributionStaysAfterUpdate(t *testing.T) {
	s := openTemp(t)
	seedProjects(t, s, "acme-api")

	// No active task: the row has neither a task nor a step.
	res := record(t, s, mkRec("none", "model-a", 10, usageNow))
	if r := readUsage(t, s, "none"); r.task.Valid || r.step.Valid || res.TaskID != "" || res.StepID != nil {
		t.Errorf("row with no active task = %+v, result %+v; want no task and no step", r, res)
	}

	// An active task with only a pending step: the task, no step.
	first := activeTask(t, s, "task-20261215-01", "acme-api", usageNow.Add(-2*time.Hour))
	pending := insertStepAt(t, s, first, "later", "pending")
	record(t, s, mkRec("task-only", "model-a", 10, usageNow))
	if r := readUsage(t, s, "task-only"); r.task.String != first || r.step.Valid {
		t.Errorf("row with a pending step only = %+v, want the task and no step (pending step %d)", r, pending)
	}

	// Two active steps: the one started last.
	older := insertStepAt(t, s, first, "older", "active")
	newer := insertStepAt(t, s, first, "newer", "active")
	for id, at := range map[int64]time.Time{older: usageNow.Add(-time.Hour), newer: usageNow.Add(-time.Minute)} {
		if _, err := s.db.Exec(`UPDATE steps SET started_at = ? WHERE id = ?`, formatTime(at), id); err != nil {
			t.Fatalf("start step: %v", err)
		}
	}
	res = record(t, s, mkRec("attributed", "model-a", 10, usageNow))
	r := readUsage(t, s, "attributed")
	if r.task.String != first || r.step.Int64 != newer || res.TaskID != first || res.StepID == nil || *res.StepID != newer {
		t.Errorf("attributed row = %+v, result %+v; want task %s step %d", r, res, first, newer)
	}

	// The task is closed and another starts, with its own active step.
	if _, err := s.db.Exec(`UPDATE tasks SET status = 'done' WHERE id = ?`, first); err != nil {
		t.Fatalf("close: %v", err)
	}
	second := activeTask(t, s, "task-20261215-02", "acme-api", usageNow)
	secondStep := insertStepAt(t, s, second, "work", "active")
	res = record(t, s, mkRec("attributed", "model-a", 99, usageNow)) // a larger output, now
	if res.Updated != 1 {
		t.Fatalf("larger output: %+v, want updated", res)
	}
	after := readUsage(t, s, "attributed")
	if after.task.String != first || after.step.Int64 != newer {
		t.Errorf("after the update the row is attributed to %v / %v, want it unchanged at %s / %d (not %s / %d)",
			after.task.String, after.step.Int64, first, newer, second, secondStep)
	}
	if after.counts.Output != 99 {
		t.Errorf("output after the update = %d, want 99", after.counts.Output)
	}
}

// TestLockAtFirstUsage checks the first rule of CONTRACT §9 item 78: the first usage of a priced
// model attributed to a task locks the task to the price in force, in the same transaction, and a
// second report for that task and model makes no second lock. The price in force is the latest row
// on or before today, the higher id on a tie, and a row that is later is not yet in force.
func TestLockAtFirstUsage(t *testing.T) {
	s := openTemp(t)
	seedProjects(t, s, "acme-api")
	mustSetPrice(t, s, "model-a", "2026-11-01", priceA, usageNow)
	mustSetPrice(t, s, "model-a", "2026-12-10", priceB, usageNow)
	mustSetPrice(t, s, "model-a", "2026-12-10", priceA, usageNow) // the same day, higher id: wins over the one above
	tie := mustSetPrice(t, s, "model-a", "2026-12-15", priceB, usageNow)

	task := activeTask(t, s, "task-20261215-01", "acme-api", usageNow.Add(-time.Hour))
	if got := lockOf(t, s, task, "model-a"); got != 0 {
		t.Fatalf("lock before any usage = %d, want none", got)
	}
	record(t, s, mkRec("m1", "model-a", 10, usageNow))
	if got := lockOf(t, s, task, "model-a"); got != tie.Price.ID {
		t.Errorf("lock = price %d, want %d (the latest day on or before today)", got, tie.Price.ID)
	}
	l, _ := GetTaskPriceLock(context.Background(), s, task, "model-a")
	if l.LockedBy != "acme-api:main" || !l.LockedAt.Equal(usageNow) {
		t.Errorf("lock = %+v, want locked by the report's author at its time", l)
	}
	record(t, s, mkRec("m2", "model-a", 10, usageNow))
	if n := countRows(t, s, `SELECT COUNT(*) FROM task_price_locks`); n != 1 {
		t.Errorf("locks after two reports = %d, want 1", n)
	}
	if r := readUsage(t, s, "m1"); r.price.Valid {
		t.Errorf("an attributed row has price_id %d; only a row with no task has one", r.price.Int64)
	}
}

// TestLaterPriceLeavesLockedTaskUnchanged checks that a price added after a task locked does not
// change its cost, and that a task that locks after the price uses it (CONTRACT §9 items 73, 78).
// The summary reads the cost from the lock and returns the locked price object.
func TestLaterPriceLeavesLockedTaskUnchanged(t *testing.T) {
	s := openTemp(t)
	seedProjects(t, s, "acme-api")
	p1 := mustSetPrice(t, s, "model-a", "2026-12-01", priceA, usageNow)
	first := activeTask(t, s, "task-20261215-01", "acme-api", usageNow.Add(-2*time.Hour))
	record(t, s, mkRec("m1", "model-a", 100, usageNow))

	p2 := mustSetPrice(t, s, "model-a", "2026-12-15", priceB, usageNow.Add(time.Minute))
	if _, err := s.db.Exec(`UPDATE tasks SET status = 'done' WHERE id = ?`, first); err != nil {
		t.Fatal(err)
	}
	second := activeTask(t, s, "task-20261215-02", "acme-api", usageNow.Add(time.Hour))
	record(t, s, mkRec("m2", "model-a", 100, usageNow))
	// The first task reports again after the new price: its lock is kept.
	record(t, s, mkRec("m1", "model-a", 200, usageNow))

	if got := lockOf(t, s, first, "model-a"); got != p1.Price.ID {
		t.Errorf("first task lock = %d, want it kept at %d", got, p1.Price.ID)
	}
	if got := lockOf(t, s, second, "model-a"); got != p2.Price.ID {
		t.Errorf("second task lock = %d, want the later price %d", got, p2.Price.ID)
	}

	got := summary(t, s, UsageFilter{GroupBy: []string{GroupTask, GroupModel}, Limit: 10})
	if len(got.Rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(got.Rows))
	}
	// The first task's message was updated to output 200, still at price A.
	wantCost(t, "first task", got.Rows[0].UsageFigures, priceA.Cost(UsageCounts{Input: 10, Output: 200, CacheRead: 1000, CacheWrite5m: 100, CacheWrite1h: 50}).Int64())
	wantCost(t, "second task", got.Rows[1].UsageFigures, priceB.Cost(UsageCounts{Input: 10, Output: 100, CacheRead: 1000, CacheWrite5m: 100, CacheWrite1h: 50}).Int64())
	if p := got.Rows[0].Price; p == nil || p.PriceID != p1.Price.ID || p.Price != priceA {
		t.Errorf("first task price object = %+v, want price %d at A", p, p1.Price.ID)
	}
	if p := got.Rows[1].Price; p == nil || p.PriceID != p2.Price.ID || p.Price != priceB {
		t.Errorf("second task price object = %+v, want price %d at B", p, p2.Price.ID)
	}
}

// TestUnpricedThenPricedLocksTasksAndPricesRows checks the second rule of CONTRACT §9 item 78: a
// model with no price makes no lock and no price_id, shows no cost (never zero), and the first
// price added for it, even backdated to a day before the usage, locks every task with usage of the
// model and sets price_id on every no-task row. A later price changes none of them.
func TestUnpricedThenPricedLocksTasksAndPricesRows(t *testing.T) {
	s := openTemp(t)
	seedProjects(t, s, "acme-api")
	taskA := activeTask(t, s, "task-20261215-01", "acme-api", usageNow.Add(-3*time.Hour))
	record(t, s, mkRec("a1", "model-x", 100, usageNow), mkRec("a2", "model-y", 100, usageNow))
	if _, err := s.db.Exec(`UPDATE tasks SET status = 'done' WHERE id = ?`, taskA); err != nil {
		t.Fatal(err)
	}
	taskB := activeTask(t, s, "task-20261215-02", "acme-api", usageNow.Add(-2*time.Hour))
	record(t, s, mkRec("b1", "model-x", 100, usageNow))
	if _, err := s.db.Exec(`UPDATE tasks SET status = 'done' WHERE id = ?`, taskB); err != nil {
		t.Fatal(err)
	}
	record(t, s, mkRec("n1", "model-x", 100, usageNow), mkRec("n2", "model-y", 100, usageNow)) // no active task

	if n := countRows(t, s, `SELECT COUNT(*) FROM task_price_locks`); n != 0 {
		t.Fatalf("locks for an unpriced model = %d, want 0", n)
	}
	before := summary(t, s, UsageFilter{GroupBy: []string{GroupModel}, Limit: 10})
	for _, r := range before.Rows {
		wantNoCost(t, *r.Key.Model, r.UsageFigures)
	}
	if before.Totals.UnpricedMessages != 5 {
		t.Errorf("unpriced messages = %d, want 5", before.Totals.UnpricedMessages)
	}
	wantNoCost(t, "totals", before.Totals)

	// The first price of model-x, backdated to a day before any usage: allowed, and it locks.
	added := mustSetPrice(t, s, "model-x", "2026-10-01", priceA, usageNow.Add(time.Hour))
	if added.TasksLocked != 2 || added.RowsPriced != 1 {
		t.Errorf("first price: locked %d tasks and priced %d rows, want 2 and 1", added.TasksLocked, added.RowsPriced)
	}
	for _, task := range []string{taskA, taskB} {
		if got := lockOf(t, s, task, "model-x"); got != added.Price.ID {
			t.Errorf("%s lock for model-x = %d, want %d", task, got, added.Price.ID)
		}
		l, _ := GetTaskPriceLock(context.Background(), s, task, "model-x")
		if l.LockedBy != "ops" || !l.LockedAt.Equal(usageNow.Add(time.Hour)) {
			t.Errorf("%s lock = %+v, want made by the operator at the price's time", task, l)
		}
	}
	if got := lockOf(t, s, taskA, "model-y"); got != 0 {
		t.Errorf("model-y lock = %d, want none: its price was not added", got)
	}
	if r := readUsage(t, s, "n1"); r.price.Int64 != added.Price.ID {
		t.Errorf("no-task row of model-x price_id = %v, want %d", r.price, added.Price.ID)
	}
	if r := readUsage(t, s, "n2"); r.price.Valid {
		t.Errorf("no-task row of model-y price_id = %d, want none", r.price.Int64)
	}

	// A second price changes no lock and no price_id.
	mustSetPrice(t, s, "model-x", "2026-12-15", priceB, usageNow.Add(2*time.Hour))
	if got := lockOf(t, s, taskA, "model-x"); got != added.Price.ID {
		t.Errorf("lock after a later price = %d, want it kept at %d", got, added.Price.ID)
	}
	if r := readUsage(t, s, "n1"); r.price.Int64 != added.Price.ID {
		t.Errorf("price_id after a later price = %d, want it kept at %d", r.price.Int64, added.Price.ID)
	}

	after := summary(t, s, UsageFilter{GroupBy: []string{GroupModel}, Limit: 10})
	// Rows are model-x then model-y. model-x is a1, b1 and n1, all at price A.
	x, y := after.Rows[0], after.Rows[1]
	wantCost(t, "model-x", x.UsageFigures, 3*msgCost(100))
	if x.UnpricedMessages != 0 || y.UnpricedMessages != 2 {
		t.Errorf("unpriced: model-x %d, model-y %d; want 0 and 2 (a2 and n2)", x.UnpricedMessages, y.UnpricedMessages)
	}
	wantNoCost(t, "model-y", y.UsageFigures)
}

// TestPriceDateRules checks CONTRACT §8 and §9 item 72: a model with no price takes any past day, a
// day earlier than the model's latest is refused with the fixed reason, a day equal to the latest
// is allowed and affects only later locks, and a day after today is refused with its fixed reason.
func TestPriceDateRules(t *testing.T) {
	s := openTemp(t)
	seedProjects(t, s, "acme-api")

	// A day far in the past is fine for a model with no price.
	mustSetPrice(t, s, "model-a", "2020-01-01", priceA, usageNow)

	if _, err := setPrice(s, "model-a", "2026-12-16", priceB, usageNow); !errors.Is(err, ErrPriceInFuture) ||
		!strings.Contains(err.Error(), "effective_from must not be after today (UTC)") {
		t.Errorf("tomorrow: err = %v, want the future reason", err)
	}
	// The day is today's UTC day by the clock given: 23:59 UTC today is still today.
	late := time.Date(2026, 12, 15, 23, 59, 59, 0, time.UTC)
	mustSetPrice(t, s, "model-a", "2026-12-15", priceB, late)

	if _, err := setPrice(s, "model-a", "2026-12-14", priceA, usageNow); !errors.Is(err, ErrPriceBackdated) ||
		!strings.Contains(err.Error(), "effective_from must not be earlier than the latest price date for this model") {
		t.Errorf("a day before the latest: err = %v, want the backdated reason", err)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM model_prices WHERE model = 'model-a'`); n != 2 {
		t.Errorf("rows after a refusal = %d, want 2", n)
	}
	// Another model's latest does not matter.
	mustSetPrice(t, s, "model-b", "2026-12-14", priceA, usageNow)
}

// TestSameDayPriceAffectsOnlyLaterLocks checks that a second row for the latest day is allowed, the
// higher id wins for a lock made after it, and a task already locked keeps its price.
func TestSameDayPriceAffectsOnlyLaterLocks(t *testing.T) {
	s := openTemp(t)
	seedProjects(t, s, "acme-api")
	first := mustSetPrice(t, s, "model-a", "2026-12-15", priceA, usageNow)
	task1 := activeTask(t, s, "task-20261215-01", "acme-api", usageNow.Add(-2*time.Hour))
	record(t, s, mkRec("m1", "model-a", 10, usageNow))
	second := mustSetPrice(t, s, "model-a", "2026-12-15", priceB, usageNow.Add(time.Minute))
	if second.Price.ID <= first.Price.ID {
		t.Fatalf("second row id %d is not above the first %d", second.Price.ID, first.Price.ID)
	}
	if _, err := s.db.Exec(`UPDATE tasks SET status = 'done' WHERE id = ?`, task1); err != nil {
		t.Fatal(err)
	}
	task2 := activeTask(t, s, "task-20261215-02", "acme-api", usageNow.Add(time.Hour))
	record(t, s, mkRec("m2", "model-a", 10, usageNow))
	if got := lockOf(t, s, task1, "model-a"); got != first.Price.ID {
		t.Errorf("task locked before the second row = %d, want %d", got, first.Price.ID)
	}
	if got := lockOf(t, s, task2, "model-a"); got != second.Price.ID {
		t.Errorf("task locked after the second row = %d, want %d", got, second.Price.ID)
	}
}

// TestRefusedPriceWritesNothing checks that a refused AddModelPrice leaves unpriced tasks with no
// lock, no-task rows with no price_id, and the price table empty: the date rules run before any
// write (CONTRACT §8). The backdated refusal is checked on a model that has a price.
func TestRefusedPriceWritesNothing(t *testing.T) {
	s := openTemp(t)
	seedProjects(t, s, "acme-api")
	task := activeTask(t, s, "task-20261215-01", "acme-api", usageNow.Add(-2*time.Hour))
	record(t, s, mkRec("t1", "model-x", 10, usageNow))
	if _, err := s.db.Exec(`UPDATE tasks SET status = 'done' WHERE id = ?`, task); err != nil {
		t.Fatal(err)
	}
	record(t, s, mkRec("n1", "model-x", 10, usageNow)) // no active task

	if _, err := setPrice(s, "model-x", "2026-12-16", priceA, usageNow); !errors.Is(err, ErrPriceInFuture) {
		t.Fatalf("future day: err = %v, want ErrPriceInFuture", err)
	}
	for name, q := range map[string]string{
		"price rows": `SELECT COUNT(*) FROM model_prices`,
		"locks":      `SELECT COUNT(*) FROM task_price_locks`,
		"price_ids":  `SELECT COUNT(*) FROM token_usage WHERE price_id IS NOT NULL`,
	} {
		if n := countRows(t, s, q); n != 0 {
			t.Errorf("after a refused future price: %s = %d, want 0", name, n)
		}
	}

	// Priced model: an older day is refused, and nothing it would have touched changes. A priced
	// model has no unpriced work through RecordUsage, so two rows are inserted directly: a row
	// with no task and no price_id, and a row of a task that has no lock. An accepted backdated
	// price would price the first and lock the second, so this branch can fail.
	mustSetPrice(t, s, "model-x", "2026-12-10", priceA, usageNow)
	task2 := activeTask(t, s, "task-20261215-02", "acme-api", usageNow.Add(-time.Hour))
	for id, taskID := range map[string]any{"raw-n": nil, "raw-t": task2} {
		if _, err := s.db.Exec(`INSERT INTO token_usage (project, session_id, message_id, model, harness, task_id,
			input_tokens, output_tokens, cache_read_tokens, cache_write_5m_tokens, cache_write_1h_tokens,
			occurred_at, recorded_at, recorded_by)
			VALUES ('acme-api', 's', ?, 'model-x', 'claude-code', ?, 1, 1, 0, 0, 0, ?, ?, 'acme-api:main')`,
			id, taskID, formatTime(usageNow), formatTime(usageNow)); err != nil {
			t.Fatalf("insert %s: %v", id, err)
		}
	}
	locks := countRows(t, s, `SELECT COUNT(*) FROM task_price_locks`)
	if _, err := setPrice(s, "model-x", "2026-12-01", priceB, usageNow); !errors.Is(err, ErrPriceBackdated) {
		t.Fatalf("older day: err = %v, want ErrPriceBackdated", err)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM model_prices`); n != 1 {
		t.Errorf("price rows after the backdated refusal = %d, want 1", n)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM task_price_locks`); n != locks {
		t.Errorf("locks changed by a refused price: %d, want %d", n, locks)
	}
	if got := lockOf(t, s, task2, "model-x"); got != 0 {
		t.Errorf("task with no lock was locked by a refused price: %d", got)
	}
	if r := readUsage(t, s, "raw-n"); r.price.Valid {
		t.Errorf("no-task row was priced by a refused price: %+v", r)
	}
}

// TestRecordUsageNoTaskRowTakesPriceInForce checks that a row with no task stores the price in force
// when it was first recorded (and keeps it through a later larger-output update and a later price),
// while a row of a model with no price waits for AddModelPrice.
func TestRecordUsageNoTaskRowTakesPriceInForce(t *testing.T) {
	s := openTemp(t)
	seedProjects(t, s, "acme-api")
	a := mustSetPrice(t, s, "model-a", "2026-12-01", priceA, usageNow)
	record(t, s, mkRec("n1", "model-a", 10, usageNow))
	if r := readUsage(t, s, "n1"); r.price.Int64 != a.Price.ID || r.task.Valid {
		t.Fatalf("no-task row = %+v, want price %d and no task", r, a.Price.ID)
	}
	b := mustSetPrice(t, s, "model-a", "2026-12-15", priceB, usageNow)
	record(t, s, mkRec("n1", "model-a", 500, usageNow)) // larger output, after a new price
	if r := readUsage(t, s, "n1"); r.price.Int64 != a.Price.ID || r.counts.Output != 500 {
		t.Errorf("row after an update and a later price = %+v, want price kept at %d and output 500 (not %d)", r, a.Price.ID, b.Price.ID)
	}
}

// TestRacingReportsMakeOneLock runs concurrent reports for one task and model: they serialise on the
// store's write lock, every one is accepted, and exactly one lock results (the second finds the first).
func TestRacingReportsMakeOneLock(t *testing.T) {
	s := openTemp(t)
	seedProjects(t, s, "acme-api")
	mustSetPrice(t, s, "model-a", "2026-12-01", priceA, usageNow)
	task := activeTask(t, s, "task-20261215-01", "acme-api", usageNow.Add(-time.Hour))

	const racers = 8
	var wg sync.WaitGroup
	errs := make(chan error, racers)
	for i := 0; i < racers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs <- s.WithTx(context.Background(), func(q Querier) error {
				res, err := RecordUsage(context.Background(), q, UsageReport{
					Project: "acme-api", Harness: "claude-code", RecordedBy: "acme-api:main", Clock: fixedClock(usageNow),
					Records: []UsageRecord{mkRec(fmt.Sprintf("race-%d", i), "model-a", 10, usageNow)},
				})
				if err == nil && res.Accepted != 1 {
					err = fmt.Errorf("racer %d: %+v, want one accepted", i, res)
				}
				return err
			})
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Error(err)
		}
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM task_price_locks WHERE task_id = ? AND model = 'model-a'`, task); n != 1 {
		t.Errorf("locks after %d racing reports = %d, want exactly 1", racers, n)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM token_usage`); n != racers {
		t.Errorf("rows = %d, want %d", n, racers)
	}
}

// TestClockIsReadInsideTheWriteLock holds the write lock in one transaction, which adds the first
// price of a model, while a second transaction starts a report (and, in a second pass, a price).
// The second one's clock must not be read until the first has committed, so the report sees the
// price and the no-task row is priced. The clock's reading is logged with the order of events.
func TestClockIsReadInsideTheWriteLock(t *testing.T) {
	for _, withPrice := range []bool{false, true} {
		name := "RecordUsage"
		if withPrice {
			name = "AddModelPrice"
		}
		t.Run(name, func(t *testing.T) {
			s := openTemp(t)
			seedProjects(t, s, "acme-api")
			var mu sync.Mutex
			var events []string
			note := func(e string) {
				mu.Lock()
				defer mu.Unlock()
				events = append(events, e)
			}
			clock := Clock(func() time.Time {
				note("clock")
				return usageNow
			})

			holding, release := make(chan struct{}), make(chan struct{})
			holderDone := make(chan error, 1)
			go func() {
				holderDone <- s.WithTx(context.Background(), func(q Querier) error {
					if _, err := AddModelPrice(context.Background(), q, ModelPriceRow{
						Model: "model-a", EffectiveFrom: "2026-12-15", Price: priceA, SetBy: "ops",
					}, fixedClock(usageNow)); err != nil {
						return err
					}
					close(holding)
					<-release
					note("holder done")
					return nil
				})
			}()
			// A holder that fails before it holds the lock must fail the test now, not hang it.
			select {
			case <-holding:
			case err := <-holderDone:
				t.Fatalf("holder ended before it held the lock: %v", err)
			}

			waiterDone := make(chan error, 1)
			go func() {
				waiterDone <- s.WithTx(context.Background(), func(q Querier) error {
					if withPrice {
						_, err := AddModelPrice(context.Background(), q, ModelPriceRow{
							Model: "model-a", EffectiveFrom: "2026-12-15", Price: priceB, SetBy: "ops",
						}, clock)
						return err
					}
					_, err := RecordUsage(context.Background(), q, UsageReport{
						Project: "acme-api", Harness: "claude-code", RecordedBy: "acme-api:main", Clock: clock,
						Records: []UsageRecord{mkRec("n1", "model-a", 10, usageNow)},
					})
					return err
				})
			}()
			// Let the waiter reach the lock, unless it ends first, which is a failure: the lock is
			// still held, so it cannot have finished.
			select {
			case err := <-waiterDone:
				close(release)
				t.Fatalf("waiter finished while the lock was held (error %v): it did not wait for the lock", err)
			case <-time.After(200 * time.Millisecond):
			}
			note("release")
			close(release)
			if err := <-holderDone; err != nil {
				t.Fatalf("holder: %v", err)
			}
			if err := <-waiterDone; err != nil {
				t.Fatalf("waiter: %v", err)
			}
			if got := strings.Join(events, ","); got != "release,holder done,clock" {
				t.Errorf("events = %s, want release,holder done,clock: the clock was read before the lock was held", got)
			}
			if !withPrice {
				if r := readUsage(t, s, "n1"); !r.price.Valid {
					t.Errorf("no-task row has no price_id; the report did not see the price committed before it took the lock")
				}
			}
		})
	}
}

// TestNilClockIsAnError checks that RecordUsage and AddModelPrice refuse a call with no clock.
func TestNilClockIsAnError(t *testing.T) {
	s := openTemp(t)
	seedProjects(t, s, "acme-api")
	err := s.WithTx(context.Background(), func(q Querier) error {
		_, err := RecordUsage(context.Background(), q, UsageReport{Project: "acme-api"})
		return err
	})
	if err == nil {
		t.Error("RecordUsage with no clock: no error")
	}
	err = s.WithTx(context.Background(), func(q Querier) error {
		_, err := AddModelPrice(context.Background(), q, ModelPriceRow{Model: "m", EffectiveFrom: "2026-12-01", SetBy: "ops"}, nil)
		return err
	})
	if err == nil {
		t.Error("AddModelPrice with no clock: no error")
	}
}

// TestPriceTablesAreAppendOnly checks that the database refuses to update or delete a price row or a
// lock, whatever the code does (migration 0011).
func TestPriceTablesAreAppendOnly(t *testing.T) {
	s := openTemp(t)
	seedProjects(t, s, "acme-api")
	mustSetPrice(t, s, "model-a", "2026-12-01", priceA, usageNow)
	activeTask(t, s, "task-20261215-01", "acme-api", usageNow.Add(-time.Hour))
	record(t, s, mkRec("m1", "model-a", 10, usageNow))

	for name, stmt := range map[string]string{
		"update of a price": `UPDATE model_prices SET input_price = 1`,
		"delete of a price": `DELETE FROM model_prices`,
		"update of a lock":  `UPDATE task_price_locks SET locked_by = 'x'`,
		"delete of a lock":  `DELETE FROM task_price_locks`,
	} {
		if _, err := s.db.Exec(stmt); err == nil || !strings.Contains(err.Error(), "append-only") {
			t.Errorf("%s: err = %v, want the append-only refusal", name, err)
		}
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM model_prices`) + countRows(t, s, `SELECT COUNT(*) FROM task_price_locks`); n != 2 {
		t.Errorf("rows after the refused changes = %d, want 2", n)
	}
}

// TestTokenUsageTriggers checks the guards of migration 0011 on token_usage: attribution and identity
// never change, price_id is set once and only on a row with no task, the counts change only when the
// output grows, a task must be in the row's project and a step must be the task's own.
func TestTokenUsageTriggers(t *testing.T) {
	s := openTemp(t)
	seedProjects(t, s, "acme-api", "other")
	p := mustSetPrice(t, s, "model-a", "2026-12-01", priceA, usageNow)
	task := activeTask(t, s, "task-20261215-01", "acme-api", usageNow.Add(-time.Hour))
	step := insertStepAt(t, s, task, "work", "active")
	otherTask := activeTask(t, s, "task-20261215-02", "other", usageNow.Add(-time.Hour))
	otherStep := insertStepAt(t, s, otherTask, "work", "active")
	record(t, s, mkRec("attr", "model-a", 100, usageNow))
	if _, err := s.db.Exec(`UPDATE tasks SET status = 'done' WHERE id = ?`, task); err != nil {
		t.Fatal(err)
	}
	record(t, s, mkRec("free", "model-a", 100, usageNow)) // no task, so price_id is set

	refused := func(name, stmt, want string, args ...any) {
		t.Helper()
		if _, err := s.db.Exec(stmt, args...); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want it to contain %q", name, err, want)
		}
	}
	refused("move the task", `UPDATE token_usage SET task_id = ? WHERE message_id = 'attr'`, "never change", otherTask)
	refused("move the step", `UPDATE token_usage SET step_id = NULL WHERE message_id = 'attr'`, "never change")
	refused("change the model", `UPDATE token_usage SET model = 'model-b' WHERE message_id = 'attr'`, "never change")
	refused("change recorded_at", `UPDATE token_usage SET recorded_at = 'x' WHERE message_id = 'attr'`, "never change")
	refused("change a set price_id", `UPDATE token_usage SET price_id = ? WHERE message_id = 'free'`, "never changes once set", p.Price.ID+1)
	refused("clear a set price_id", `UPDATE token_usage SET price_id = NULL WHERE message_id = 'free'`, "never changes once set")
	refused("price an attributed row", `UPDATE token_usage SET price_id = ? WHERE message_id = 'attr'`, "CHECK", p.Price.ID)
	refused("lower the output", `UPDATE token_usage SET output_tokens = 5 WHERE message_id = 'attr'`, "only when output_tokens grows")
	refused("change input with the same output", `UPDATE token_usage SET input_tokens = 5 WHERE message_id = 'attr'`, "only when output_tokens grows")
	if _, err := s.db.Exec(`UPDATE token_usage SET output_tokens = 101, input_tokens = 5 WHERE message_id = 'attr'`); err != nil {
		t.Errorf("a larger output with other counts changing: %v", err)
	}

	insert := func(project, taskID, stepID any) error {
		_, err := s.db.Exec(`INSERT INTO token_usage (project, session_id, message_id, model, harness, task_id, step_id,
			input_tokens, output_tokens, cache_read_tokens, cache_write_5m_tokens, cache_write_1h_tokens,
			occurred_at, recorded_at, recorded_by) VALUES (?, 's', ?, 'model-a', 'h', ?, ?, 0, 0, 0, 0, 0, 'x', 'x', 'r')`,
			project, fmt.Sprintf("ins-%v-%v-%v", project, taskID, stepID), taskID, stepID)
		return err
	}
	if err := insert("acme-api", otherTask, nil); err == nil || !strings.Contains(err.Error(), "project differs") {
		t.Errorf("task of another project: err = %v, want the project refusal", err)
	}
	if err := insert("other", otherTask, step); err == nil || !strings.Contains(err.Error(), "does not belong") {
		t.Errorf("step of another task: err = %v, want the step refusal", err)
	}
	if err := insert("other", nil, otherStep); err == nil || !strings.Contains(err.Error(), "does not belong") {
		t.Errorf("a step with no task: err = %v, want the step refusal", err)
	}
	if err := insert("other", otherTask, otherStep); err != nil {
		t.Errorf("a task and its own step: %v", err)
	}
}

// TestMigration0011AppliesOnV10WithData upgrades a database at version 10 that already holds a
// project, a task, a step and an event, and checks that migration 0011 adds its three tables, their
// indexes and triggers, leaves the existing rows as they were, and records version 11.
func TestMigration0011AppliesOnV10WithData(t *testing.T) {
	ctx := context.Background()
	list, err := loadMigrations(migrationFiles)
	if err != nil {
		t.Fatalf("loadMigrations: %v", err)
	}
	if len(list) < 11 || list[10].name != "token_usage" {
		t.Fatalf("migration 11 = %+v, want token_usage", list)
	}
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "cairnbook.db")+"?"+dsnOptions)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	defer db.Close()
	if err := migrate(db, list[:10]); err != nil {
		t.Fatalf("migrate to v10: %v", err)
	}
	const stamp = "2026-12-01T10:00:00.000000000Z"
	for _, q := range []string{
		`INSERT INTO projects (name, created_at, last_seen_at) VALUES ('acme-api', '` + stamp + `', '` + stamp + `')`,
		`INSERT INTO tasks (id, project, title, goal, status, priority, opened_at, updated_at)
			VALUES ('task-20261201-01', 'acme-api', 't', 'g', 'active', 'normal', '` + stamp + `', '` + stamp + `')`,
		`INSERT INTO steps (task_id, position, title, status) VALUES ('task-20261201-01', 1, 's', 'active')`,
		`INSERT INTO events (task_id, project, agent, kind, text, occurred_at)
			VALUES ('task-20261201-01', 'acme-api', 'main', 'note', 'n', '` + stamp + `')`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("seed v10: %v\n%s", err, q)
		}
	}
	for _, name := range []string{"token_usage", "model_prices", "task_price_locks"} {
		if tableExists(t, db, name) {
			t.Fatalf("%s exists at version 10", name)
		}
	}

	if err := migrate(db, list[:11]); err != nil {
		t.Fatalf("migrate to v11: %v", err)
	}
	if v, err := currentVersion(ctx, db); err != nil || v != 11 {
		t.Errorf("version = %d, err %v; want 11", v, err)
	}
	for _, name := range []string{"token_usage", "model_prices", "task_price_locks"} {
		if !tableExists(t, db, name) {
			t.Errorf("%s missing after migration 0011", name)
		}
	}
	var triggers int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'trigger'
		AND tbl_name IN ('token_usage', 'model_prices', 'task_price_locks')`).Scan(&triggers); err != nil || triggers != 9 {
		t.Errorf("triggers on the new tables = %d, err %v; want 9", triggers, err)
	}
	var indexes int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND (name LIKE 'idx_token_usage_%'
		OR name LIKE 'idx_model_prices_%' OR name LIKE 'idx_task_price_locks_%')`).Scan(&indexes); err != nil || indexes != 6 {
		t.Errorf("named indexes of the new tables = %d, err %v; want 6", indexes, err)
	}
	// The existing rows are as they were, and the old tables still take writes.
	var title, step string
	if err := db.QueryRow(`SELECT t.title, s.title FROM tasks t JOIN steps s ON s.task_id = t.id`).Scan(&title, &step); err != nil || title != "t" || step != "s" {
		t.Errorf("existing task and step = %q, %q, err %v; want them untouched", title, step, err)
	}
	if n := countRowsDB(t, db, `SELECT COUNT(*) FROM events`); n != 1 {
		t.Errorf("events = %d, want 1", n)
	}
	if _, err := db.Exec(`INSERT INTO model_prices (model, effective_from, input_price, output_price, cache_read_price,
		cache_write_5m_price, cache_write_1h_price, set_by, set_at) VALUES ('m', '2026-12-01', 1, 1, 1, 1, 1, 'ops', 'x')`); err != nil {
		t.Errorf("a price row on the upgraded database: %v", err)
	}
}

// countRowsDB is countRows for a bare *sql.DB.
func countRowsDB(t *testing.T, db *sql.DB, query string) int {
	t.Helper()
	var n int
	if err := db.QueryRow(query).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

// seedSummary builds the data of the summary tests: model-a priced at A from 12-01, model-b with no
// price, task T1 active with one active step, and five messages:
//
//	u1 model-a, T1/S1, 12-14, out 100          main session
//	u2 model-a, T1/S1, 12-15, out 200          agent type reviewer
//	u3 model-b, T1/S1, 12-15, out 100          no price
//	u4 model-a, no task, 12-13, out 100        harness opencode, priced by its own price_id
//	u5 model-b, no task, 12-13, out 100        harness opencode, no price
//
// It returns the task id, the step id and the id of price A.
func seedSummary(t *testing.T, s *Store) (string, int64, int64) {
	t.Helper()
	seedProjects(t, s, "acme-api", "other")
	a := mustSetPrice(t, s, "model-a", "2026-12-01", priceA, usageNow)
	task := activeTask(t, s, "task-20261214-01", "acme-api", usageNow.Add(-time.Hour))
	step := insertStepAt(t, s, task, "build", "active")
	day := func(d, h int) time.Time { return time.Date(2026, 12, d, h, 0, 0, 0, time.UTC) }
	u2 := mkRec("u2", "model-a", 200, day(15, 9))
	u2.AgentID, u2.AgentType = "ag-1", "reviewer"
	record(t, s, mkRec("u1", "model-a", 100, day(14, 10)), u2, mkRec("u3", "model-b", 100, day(15, 9)))
	if _, err := s.db.Exec(`UPDATE tasks SET status = 'done' WHERE id = ?`, task); err != nil {
		t.Fatal(err)
	}
	recordAs(t, s, "acme-api", "opencode", usageNow, mkRec("u4", "model-a", 100, day(13, 8)), mkRec("u5", "model-b", 100, day(13, 8)))
	return task, step, a.Price.ID
}

// keyStr returns the text behind a key pointer, or "<null>" when the key is null.
func keyStr(p *string) string {
	if p == nil {
		return "<null>"
	}
	return *p
}

// TestUsageSummaryGroupings checks every grouping of CONTRACT §8.1, usage_summary on one data set:
// the order (ascending, day newest first, null last), the cost from the lock or the row's own
// price_id, "no price" as a missing cost and never a zero, the unpriced count, the totals over
// every match, the step's number and title, and the price object only on a model-and-task row.
func TestUsageSummaryGroupings(t *testing.T) {
	s := openTemp(t)
	task, step, priceID := seedSummary(t, s)

	byModel := summary(t, s, UsageFilter{GroupBy: []string{GroupModel}, Limit: 20})
	if byModel.Total != 2 || len(byModel.Rows) != 2 {
		t.Fatalf("by model: total %d rows %d, want 2 and 2", byModel.Total, len(byModel.Rows))
	}
	a, b := byModel.Rows[0], byModel.Rows[1]
	if keyStr(a.Key.Model) != "model-a" || keyStr(b.Key.Model) != "model-b" {
		t.Fatalf("by model order = %s, %s", keyStr(a.Key.Model), keyStr(b.Key.Model))
	}
	if a.Messages != 3 || a.Counts != (UsageCounts{Input: 30, Output: 400, CacheRead: 3000, CacheWrite5m: 300, CacheWrite1h: 150}) {
		t.Errorf("model-a figures = %+v", a.UsageFigures)
	}
	wantCost(t, "model-a", a.UsageFigures, 2*msgCost(100)+msgCost(200)) // u1, u4, u2
	if a.UnpricedMessages != 0 || a.Price != nil {
		t.Errorf("model-a unpriced %d price %+v; want 0 and no price object on a model-only grouping", a.UnpricedMessages, a.Price)
	}
	wantNoCost(t, "model-b", b.UsageFigures)
	if b.UnpricedMessages != 2 || b.Messages != 2 {
		t.Errorf("model-b messages %d unpriced %d, want 2 and 2", b.Messages, b.UnpricedMessages)
	}
	if byModel.Totals.Messages != 5 || byModel.Totals.UnpricedMessages != 2 || byModel.Totals.Counts.Output != 600 {
		t.Errorf("totals = %+v", byModel.Totals)
	}
	wantCost(t, "totals", byModel.Totals, 2*msgCost(100)+msgCost(200))

	// Paging: one group per page, and Total never changes.
	page := summary(t, s, UsageFilter{GroupBy: []string{GroupModel}, Limit: 1, Offset: 1})
	if len(page.Rows) != 1 || keyStr(page.Rows[0].Key.Model) != "model-b" || page.Total != 2 || page.Totals.Messages != 5 {
		t.Errorf("page 2 = %+v total %d totals %d messages", page.Rows, page.Total, page.Totals.Messages)
	}
	if past := summary(t, s, UsageFilter{GroupBy: []string{GroupModel}, Limit: 5, Offset: 9}); len(past.Rows) != 0 || past.Total != 2 {
		t.Errorf("past the end = %d rows, total %d; want none and 2", len(past.Rows), past.Total)
	}

	// Task: the task, then the group with no task last.
	byTask := summary(t, s, UsageFilter{GroupBy: []string{GroupTask}, Limit: 20})
	if len(byTask.Rows) != 2 || keyStr(byTask.Rows[0].Key.TaskID) != task || byTask.Rows[1].Key.TaskID != nil {
		t.Fatalf("by task rows = %+v", byTask.Rows)
	}
	wantCost(t, "task", byTask.Rows[0].UsageFigures, msgCost(100)+msgCost(200)) // u3 has no price
	if byTask.Rows[0].UnpricedMessages != 1 || byTask.Rows[0].Messages != 3 {
		t.Errorf("task row = %+v, want 3 messages, 1 unpriced", byTask.Rows[0].UsageFigures)
	}
	wantCost(t, "no task", byTask.Rows[1].UsageFigures, msgCost(100)) // u4 by its own price_id
	if byTask.Rows[1].UnpricedMessages != 1 {
		t.Errorf("no-task unpriced = %d, want 1", byTask.Rows[1].UnpricedMessages)
	}

	// Task and model: the price object is the task's lock, and absent without one.
	tm := summary(t, s, UsageFilter{GroupBy: []string{GroupTask, GroupModel}, Limit: 20})
	if tm.Total != 4 {
		t.Fatalf("task and model groups = %d, want 4", tm.Total)
	}
	if p := tm.Rows[0].Price; p == nil || p.PriceID != priceID || p.Price != priceA || p.LockedAt.IsZero() {
		t.Errorf("task and model-a price object = %+v, want price %d at A", p, priceID)
	}
	for i := 1; i < 4; i++ {
		if tm.Rows[i].Price != nil {
			t.Errorf("row %d (%s / %s) has a price object %+v, want none", i, keyStr(tm.Rows[i].Key.TaskID), keyStr(tm.Rows[i].Key.Model), tm.Rows[i].Price)
		}
	}
	// A task filter with model grouping carries it too.
	filtered := summary(t, s, UsageFilter{TaskID: task, GroupBy: []string{GroupModel}, Limit: 20})
	if len(filtered.Rows) != 2 || filtered.Rows[0].Price == nil || filtered.Rows[1].Price != nil {
		t.Errorf("task filter by model rows = %+v, want a price on model-a only", filtered.Rows)
	}

	// Step: the step with its number and title and its task, then the rows with no step.
	byStep := summary(t, s, UsageFilter{GroupBy: []string{GroupStep}, Limit: 20})
	if len(byStep.Rows) != 2 {
		t.Fatalf("by step rows = %d, want 2", len(byStep.Rows))
	}
	k := byStep.Rows[0].Key
	if k.StepID == nil || *k.StepID != step || k.StepNumber == nil || *k.StepNumber != 1 || keyStr(k.StepTitle) != "build" || keyStr(k.TaskID) != task {
		t.Errorf("step key = %+v, want step %d, number 1, title build, task %s", k, step, task)
	}
	if nk := byStep.Rows[1].Key; nk.StepID != nil || nk.TaskID != nil || byStep.Rows[1].Messages != 2 {
		t.Errorf("rows with no step = %+v messages %d, want a null step, no task and 2 messages", nk, byStep.Rows[1].Messages)
	}
	// The group with no step has no step number and no title: nil, never zero or empty.
	if nk := byStep.Rows[1].Key; nk.StepNumber != nil || nk.StepTitle != nil {
		t.Errorf("no-step group has step number %v and title %v, want both nil", nk.StepNumber, nk.StepTitle)
	}

	// Day: newest first.
	byDay := summary(t, s, UsageFilter{GroupBy: []string{GroupDay}, Limit: 20})
	var days []string
	for _, r := range byDay.Rows {
		days = append(days, keyStr(r.Key.Day))
	}
	if strings.Join(days, ",") != "2026-12-15,2026-12-14,2026-12-13" {
		t.Errorf("days = %v, want newest first", days)
	}
	wantCost(t, "12-15", byDay.Rows[0].UsageFigures, msgCost(200)) // u2 priced; u3 not
	if p := summary(t, s, UsageFilter{GroupBy: []string{GroupDay}, Limit: 2, Offset: 1}); len(p.Rows) != 2 || keyStr(p.Rows[0].Key.Day) != "2026-12-14" {
		t.Errorf("day page 2 = %+v", p.Rows)
	}

	// Agent type: reviewer, then the main session (null) last. Harness: ascending.
	byAgent := summary(t, s, UsageFilter{GroupBy: []string{GroupAgentType}, Limit: 20})
	if len(byAgent.Rows) != 2 || keyStr(byAgent.Rows[0].Key.AgentType) != "reviewer" || byAgent.Rows[1].Key.AgentType != nil {
		t.Errorf("by agent type = %+v", byAgent.Rows)
	}
	byHarness := summary(t, s, UsageFilter{GroupBy: []string{GroupHarness}, Limit: 20})
	if len(byHarness.Rows) != 2 || keyStr(byHarness.Rows[0].Key.Harness) != "claude-code" || byHarness.Rows[0].Messages != 3 ||
		keyStr(byHarness.Rows[1].Key.Harness) != "opencode" || byHarness.Rows[1].Messages != 2 {
		t.Errorf("by harness = %+v", byHarness.Rows)
	}

	// Filters: the day range is inclusive and by the UTC day of occurred_at.
	if got := summary(t, s, UsageFilter{From: "2026-12-14", GroupBy: []string{GroupModel}, Limit: 20}); got.Totals.Messages != 3 {
		t.Errorf("from 12-14: %d messages, want 3", got.Totals.Messages)
	}
	if got := summary(t, s, UsageFilter{To: "2026-12-14", GroupBy: []string{GroupModel}, Limit: 20}); got.Totals.Messages != 3 {
		t.Errorf("to 12-14: %d messages, want 3", got.Totals.Messages)
	}
	if got := summary(t, s, UsageFilter{From: "2026-12-14", To: "2026-12-14", GroupBy: []string{GroupModel}, Limit: 20}); got.Totals.Messages != 1 {
		t.Errorf("12-14 only: %d messages, want 1", got.Totals.Messages)
	}
	none := summary(t, s, UsageFilter{Project: "other", GroupBy: []string{GroupModel}, Limit: 20})
	if len(none.Rows) != 0 || none.Total != 0 || none.Totals.Messages != 0 {
		t.Errorf("another project = %+v, want nothing", none)
	}
	wantNoCost(t, "empty totals", none.Totals)
	if got := summary(t, s, UsageFilter{Project: "acme-api", GroupBy: []string{GroupModel}, Limit: 20}); got.Totals.Messages != 5 {
		t.Errorf("project filter: %d messages, want 5", got.Totals.Messages)
	}
}

// insertStepBefore writes a step at a position before every step of task, and returns its id. The new
// step has a higher id than the steps already there but a lower position, so it displays first.
func insertStepBefore(t *testing.T, s *Store, task, title, status string) int64 {
	t.Helper()
	var id int64
	err := s.WithTx(context.Background(), func(q Querier) error {
		pos, err := StepPositionBetween(context.Background(), q, task, nil)
		if err != nil {
			return err
		}
		id, err = InsertStep(context.Background(), q, StepRow{TaskID: task, Position: pos, Title: title, Status: status})
		return err
	})
	if err != nil {
		t.Fatalf("insert step %q before the others: %v", title, err)
	}
	return id
}

// insertStepUsage writes one usage row of task and step for project, with no price, as the report
// would have attributed it. It is a plain insert, so the case can name a step that is not active.
func insertStepUsage(t *testing.T, s *Store, project, message, task string, step int64) {
	t.Helper()
	if _, err := s.db.Exec(`INSERT INTO token_usage (project, session_id, message_id, model, harness, task_id, step_id,
		input_tokens, output_tokens, cache_read_tokens, cache_write_5m_tokens, cache_write_1h_tokens,
		occurred_at, recorded_at, recorded_by)
		VALUES (?, 's', ?, 'model-a', 'claude-code', ?, ?, 1, 1, 0, 0, 0, ?, ?, ?)`,
		project, message, task, step, formatTime(usageNow), formatTime(usageNow), project+":main"); err != nil {
		t.Fatalf("insert %s: %v", message, err)
	}
}

// TestUsageSummaryStepNumbers checks that each step group shows its place among its own task's
// steps, counting from 1 in (position, id) order, with its title, whichever step has usage. Task one
// has a step inserted before the others, so its place is 1 though its id is the highest; a second
// task has its own steps numbered from 1; and the task filter, with step and task grouping, gives
// the same numbers. A no-step group beside them has a nil step, number and title.
func TestUsageSummaryStepNumbers(t *testing.T) {
	s := openTemp(t)
	seedProjects(t, s, "acme-api", "acme-web")
	mustSetPrice(t, s, "model-a", "2026-12-01", priceA, usageNow)
	task := activeTask(t, s, "task-20261215-01", "acme-api", usageNow.Add(-time.Hour))
	first := insertStepAt(t, s, task, "first", "done")
	second := insertStepAt(t, s, task, "second", "done")
	third := insertStepAt(t, s, task, "third", "active")
	early := insertStepBefore(t, s, task, "early", "done") // the lowest position, the highest id
	other := activeTask(t, s, "task-20261215-02", "acme-web", usageNow.Add(-time.Hour))
	alpha := insertStepAt(t, s, other, "alpha", "done")
	beta := insertStepAt(t, s, other, "beta", "done")
	record(t, s, mkRec("on-third", "model-a", 10, usageNow)) // the active step is the third
	if r := readUsage(t, s, "on-third"); !r.step.Valid || r.step.Int64 != third {
		t.Fatalf("on-third step = %+v, want %d", r.step, third)
	}
	for id, step := range map[string]int64{"on-first": first, "on-second": second, "on-early": early} {
		insertStepUsage(t, s, "acme-api", id, task, step)
	}
	for id, step := range map[string]int64{"on-alpha": alpha, "on-beta": beta} {
		insertStepUsage(t, s, "acme-web", id, other, step)
	}
	if _, err := s.db.Exec(`INSERT INTO token_usage (project, session_id, message_id, model, harness,
			input_tokens, output_tokens, cache_read_tokens, cache_write_5m_tokens, cache_write_1h_tokens,
			occurred_at, recorded_at, recorded_by)
			VALUES ('acme-api', 's', 'no-step', 'model-a', 'claude-code', 1, 1, 0, 0, 0, ?, ?, 'acme-api:main')`,
		formatTime(usageNow), formatTime(usageNow)); err != nil {
		t.Fatalf("insert no-step: %v", err)
	}

	want := map[int64]stepWant{
		early: {1, "early"}, first: {2, "first"}, second: {3, "second"}, third: {4, "third"},
		alpha: {1, "alpha"}, beta: {2, "beta"},
	}
	for name, f := range map[string]UsageFilter{
		"step":           {GroupBy: []string{GroupStep}, Limit: 20},
		"step and task":  {GroupBy: []string{GroupStep, GroupTask}, Limit: 20},
		"step and model": {GroupBy: []string{GroupStep, GroupModel}, Limit: 20},
	} {
		got := summary(t, s, f)
		if len(got.Rows) != 7 {
			t.Fatalf("%s: %d rows, want 7 (six steps and the no-step group)", name, len(got.Rows))
		}
		checkStepNumbers(t, name, got.Rows, want, 1)
	}

	// The task filter gives the same numbers, and only its task's steps.
	mine := summary(t, s, UsageFilter{TaskID: task, GroupBy: []string{GroupStep, GroupTask}, Limit: 20})
	checkStepNumbers(t, "task one", mine.Rows, want, 0)
	if len(mine.Rows) != 4 {
		t.Errorf("task one: %d rows, want its 4 steps", len(mine.Rows))
	}
	theirs := summary(t, s, UsageFilter{TaskID: other, GroupBy: []string{GroupStep, GroupTask}, Limit: 20})
	checkStepNumbers(t, "task two", theirs.Rows, want, 0)
	if len(theirs.Rows) != 2 {
		t.Errorf("task two: %d rows, want its 2 steps", len(theirs.Rows))
	}
}

// stepWant is the number and title a step group must show.
type stepWant struct {
	number int64
	title  string
}

// checkStepNumbers fails the test unless every row with a step shows the number and title want gives
// for its step id, and every other row has a nil step, number and title. It also checks that exactly
// noStep rows have no step.
func checkStepNumbers(t *testing.T, name string, rows []UsageRow, want map[int64]stepWant, noStep int) {
	t.Helper()
	seen := 0
	for _, r := range rows {
		k := r.Key
		if k.StepID == nil {
			seen++
			if k.StepNumber != nil || k.StepTitle != nil {
				t.Errorf("%s: no-step row has %+v, want a nil number and title", name, k)
			}
			continue
		}
		w := want[*k.StepID]
		if k.StepNumber == nil || *k.StepNumber != w.number || keyStr(k.StepTitle) != w.title {
			t.Errorf("%s: step %d shows number %v title %s, want %d %s", name, *k.StepID, k.StepNumber, keyStr(k.StepTitle), w.number, w.title)
		}
	}
	if seen != noStep {
		t.Errorf("%s: %d no-step rows, want %d", name, seen, noStep)
	}
}

// TestFillStepsEmptyPage checks that a page with no step groups, or no rows at all, runs no query and
// changes nothing.
func TestFillStepsEmptyPage(t *testing.T) {
	s := openTemp(t)
	model := "model-a"
	for name, rows := range map[string][]UsageRow{
		"no rows":      nil,
		"no step keys": {{Key: UsageKey{}}, {Key: UsageKey{Model: &model}}},
	} {
		if err := fillSteps(context.Background(), s, rows); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		for _, r := range rows {
			if r.Key.StepNumber != nil || r.Key.StepTitle != nil {
				t.Errorf("%s: a row was given a step: %+v", name, r.Key)
			}
		}
	}
}

// TestFillStepsMissingStepIsAnError checks that a step id the database does not hold is an error, and
// that no row is left with a blank title and number 0.
func TestFillStepsMissingStepIsAnError(t *testing.T) {
	s := openTemp(t)
	id := int64(987654)
	rows := []UsageRow{{Key: UsageKey{StepID: &id}}}
	if err := fillSteps(context.Background(), s, rows); err == nil {
		t.Error("a missing step: no error")
	}
	if rows[0].Key.StepNumber != nil || rows[0].Key.StepTitle != nil {
		t.Errorf("a missing step left %+v, want a nil number and title", rows[0].Key)
	}
}

// TestUsageSummaryRejectsBadArguments checks the group, limit and offset checks.
func TestUsageSummaryRejectsBadArguments(t *testing.T) {
	s := openTemp(t)
	for name, f := range map[string]UsageFilter{
		"no keys":      {Limit: 1},
		"four keys":    {GroupBy: []string{"task", "step", "model", "day"}, Limit: 1},
		"repeated key": {GroupBy: []string{"model", "model"}, Limit: 1},
		"unknown key":  {GroupBy: []string{"colour"}, Limit: 1},
		"zero limit":   {GroupBy: []string{"model"}},
		"negative off": {GroupBy: []string{"model"}, Limit: 1, Offset: -1},
	} {
		err := s.WithReadTx(context.Background(), func(q Querier) error {
			_, err := UsageSummary(context.Background(), q, f)
			return err
		})
		if err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// TestUsageCostDoesNotOverflow checks that a summary whose total cost passes int64 is exact: SQL
// sums only counts, and the products are added with math/big. 200 messages at the largest counts
// and prices cost 1e19 nano-dollars, above the 9.2e18 an int64 holds.
func TestUsageCostDoesNotOverflow(t *testing.T) {
	s := openTemp(t)
	seedProjects(t, s, "acme-api")
	top := PriceNano{MaxPriceNano, MaxPriceNano, MaxPriceNano, MaxPriceNano, MaxPriceNano}
	mustSetPrice(t, s, "model-a", "2026-12-01", top, usageNow)
	recs := make([]UsageRecord, 200)
	for i := range recs {
		recs[i] = UsageRecord{MessageID: fmt.Sprintf("big-%d", i), Model: "model-a", SessionID: "s", OccurredAt: usageNow,
			Counts: UsageCounts{MaxUsageCount, MaxUsageCount, MaxUsageCount, MaxUsageCount, MaxUsageCount}}
	}
	if res := record(t, s, recs...); res.Accepted != 200 {
		t.Fatalf("accepted = %d, want 200", res.Accepted)
	}
	got := summary(t, s, UsageFilter{GroupBy: []string{GroupModel}, Limit: 5})
	want, _ := new(big.Int).SetString("10000000000000000000", 10) // 200 * 5 * 1e9 * 1e7
	if got.Rows[0].CostNano == nil || got.Rows[0].CostNano.Cmp(want) != 0 || got.Totals.CostNano.Cmp(want) != 0 {
		t.Errorf("cost = %v, totals %v, want %v", got.Rows[0].CostNano, got.Totals.CostNano, want)
	}
}

// TestListModelPricesAndUnpricedModels checks the price list (newest first by set_at then id, the
// model filter, keyset paging) and the unpriced models (most messages first, priced models left out,
// the model filter, the limit).
func TestListModelPricesAndUnpricedModels(t *testing.T) {
	s := openTemp(t)
	seedProjects(t, s, "acme-api")
	p1 := mustSetPrice(t, s, "model-a", "2026-12-01", priceA, usageNow)
	p2 := mustSetPrice(t, s, "model-b", "2026-12-01", priceA, usageNow.Add(time.Minute))
	p3 := mustSetPrice(t, s, "model-a", "2026-12-02", priceB, usageNow.Add(time.Minute)) // same set_at as p2: higher id first

	ctx := context.Background()
	all, more, err := ListModelPrices(ctx, s, "", nil, 10)
	if err != nil || more || len(all) != 3 || all[0].ID != p3.Price.ID || all[1].ID != p2.Price.ID || all[2].ID != p1.Price.ID {
		t.Fatalf("list = %+v more %v err %v, want newest first", all, more, err)
	}
	if all[0].Price != priceB || all[0].SetBy != "ops" || all[0].EffectiveFrom != "2026-12-02" || !all[0].SetAt.Equal(usageNow.Add(time.Minute)) {
		t.Errorf("first row = %+v", all[0])
	}
	first, more, err := ListModelPrices(ctx, s, "", nil, 2)
	if err != nil || !more || len(first) != 2 {
		t.Fatalf("page 1 = %+v more %v err %v", first, more, err)
	}
	rest, more, err := ListModelPrices(ctx, s, "", &ModelPriceKey{SetAt: first[1].SetAt, ID: first[1].ID}, 2)
	if err != nil || more || len(rest) != 1 || rest[0].ID != p1.Price.ID {
		t.Errorf("page 2 = %+v more %v err %v", rest, more, err)
	}
	onlyA, _, _ := ListModelPrices(ctx, s, "model-a", nil, 10)
	if len(onlyA) != 2 {
		t.Errorf("model filter = %d rows, want 2", len(onlyA))
	}

	// model-x: 3 unpriced messages, model-y: 1; model-a is priced and left out.
	record(t, s, mkRec("x1", "model-x", 10, usageNow), mkRec("x2", "model-x", 10, usageNow),
		mkRec("x3", "model-x", 10, usageNow), mkRec("y1", "model-y", 10, usageNow), mkRec("a1", "model-a", 10, usageNow))
	un, err := UnpricedModels(ctx, s, "", 50)
	if err != nil || len(un) != 2 || un[0].Model != "model-x" || un[0].Messages != 3 || un[1].Model != "model-y" {
		t.Fatalf("unpriced = %+v err %v", un, err)
	}
	if want := int64(3 * (10 + 10 + 1000 + 100 + 50)); un[0].Tokens != want {
		t.Errorf("model-x tokens = %d, want %d", un[0].Tokens, want)
	}
	if one, _ := UnpricedModels(ctx, s, "model-y", 50); len(one) != 1 || one[0].Model != "model-y" {
		t.Errorf("model filter = %+v", one)
	}
	if capped, _ := UnpricedModels(ctx, s, "", 1); len(capped) != 1 {
		t.Errorf("limit 1 gave %d rows", len(capped))
	}
	// Pricing a model removes it from the list.
	mustSetPrice(t, s, "model-x", "2026-12-15", priceA, usageNow)
	if un, _ = UnpricedModels(ctx, s, "", 50); len(un) != 1 || un[0].Model != "model-y" {
		t.Errorf("unpriced after pricing model-x = %+v", un)
	}
}
