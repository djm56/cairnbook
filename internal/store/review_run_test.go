package store

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestMigration0019UpgradesACopyOfAV18Database: a v18 fixture database with a project and a learning is closed
// and copied as a file; opening the copy with the current store runs 0019. The copy ends at the newest version
// with two empty new tables and every row it had, and the original file is still at 18. The upgrade is one
// way, so this is what it is checked for.
func TestMigration0019UpgradesACopyOfAV18Database(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	fixture := filepath.Join(dir, "fixture.db")
	db, err := sql.Open("sqlite", fixture+"?"+dsnOptions)
	if err != nil {
		t.Fatal(err)
	}
	s := &Store{db: db}
	list, err := loadMigrations(migrationFiles)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) < 19 || list[18].name != "review_run" {
		t.Fatalf("%d migrations: 0019 must be review_run; this test describes the step to v19", len(list))
	}
	if err := migrate(db, list[:18]); err != nil {
		t.Fatal(err)
	}
	execT(t, s, `INSERT INTO projects (name, created_at, last_seen_at) VALUES ('p1', ?, ?)`, formatTime(acct0), formatTime(acct0))
	mustTx(t, s, func(q Querier) error {
		_, err := InsertLearning(ctx, q, LearningRow{Project: "p1", Agent: "main", Kind: "finding", Title: "t", Body: "b", Status: "proposed", CreatedAt: acct0})
		return err
	})
	for _, table := range []string{"review_failures", "review_spend"} {
		if tableExists(t, db, table) {
			t.Fatalf("a %s table exists before 0019", table)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	copyPath := filepath.Join(dir, "copy.db")
	raw, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(copyPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	up, err := Open(copyPath)
	if err != nil {
		t.Fatal(err)
	}
	defer up.Close()
	if v, err := currentVersion(ctx, up.db); err != nil || v != len(list) {
		t.Fatalf("version of the copy = %d, %v; want %d", v, err, len(list))
	}
	var n int
	for _, table := range []string{"review_failures", "review_spend"} {
		if !tableExists(t, up.db, table) {
			t.Fatalf("the %s table is missing after 0019", table)
		}
		if err := up.db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil || n != 0 {
			t.Errorf("%s after the upgrade holds %d rows, %v; want none", table, n, err)
		}
	}
	if err := up.db.QueryRow(`SELECT COUNT(*) FROM learnings`).Scan(&n); err != nil || n != 1 {
		t.Errorf("learnings after the upgrade holds %d rows, %v; want the 1 it had", n, err)
	}

	old, err := sql.Open("sqlite", fixture+"?"+dsnOptions)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	if v, err := currentVersion(ctx, old); err != nil || v != 18 {
		t.Errorf("the fixture file is at version %d, %v; the upgrade ran on the copy, so it must stay at 18", v, err)
	}
}

// TestReviewFailuresTable: a failure row is stored and read back by learning id, a second write replaces it,
// a learning with none is absent, a clear removes the rows asked for and no other, and the table refuses a
// zero count and a learning that does not exist.
func TestReviewFailuresTable(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	seedProjects(t, s, "acme-api")
	var l1, l2 int64
	if err := s.WithTx(ctx, func(q Querier) error {
		var err error
		row := LearningRow{Project: "acme-api", Agent: "main", Kind: "finding", Title: "t", Body: "b", Status: "proposed", CreatedAt: t0}
		if l1, err = InsertLearning(ctx, q, row); err != nil {
			return err
		}
		l2, err = InsertLearning(ctx, q, row)
		return err
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	set := func(id int64, n int) error {
		return s.WithTx(ctx, func(q Querier) error {
			return SetReviewFailure(ctx, q, ReviewFailureRow{LearningID: id, Failures: n, LastFailedAt: t0, RetryAfter: t0.Add(time.Duration(n) * time.Hour)})
		})
	}
	if err := set(l1, 1); err != nil {
		t.Fatal(err)
	}
	if err := set(l1, 2); err != nil {
		t.Fatal(err)
	}
	if err := set(l2, 1); err != nil {
		t.Fatal(err)
	}
	got, err := ReviewFailures(ctx, s, []int64{l1, l2, 9999})
	if err != nil || len(got) != 2 || got[l1].Failures != 2 || !got[l1].RetryAfter.Equal(t0.Add(2*time.Hour)) {
		t.Fatalf("ReviewFailures = %+v, %v; want two rows, learning %d at 2 failures retrying after two hours", got, err, l1)
	}
	if err := s.WithTx(ctx, func(q Querier) error { return ClearReviewFailures(ctx, q, []int64{l1}) }); err != nil {
		t.Fatal(err)
	}
	got, err = ReviewFailures(ctx, s, []int64{l1, l2})
	if err != nil || len(got) != 1 || got[l2].Failures != 1 {
		t.Errorf("after a clear of learning %d, ReviewFailures = %+v, %v; want only learning %d", l1, got, err, l2)
	}
	if got, err := ReviewFailures(ctx, s, nil); err != nil || len(got) != 0 {
		t.Errorf("ReviewFailures(nil) = %v, %v; want an empty map", got, err)
	}
	if err := set(l2, 0); err == nil {
		t.Error("a failure count of 0 was accepted")
	}
	if err := set(9999, 1); err == nil {
		t.Error("a failure row for a learning that does not exist was accepted")
	}
}

// TestReviewSpendAddsPerDayAndSumsARange: spend added twice on one day is one row of the sum, days outside
// the range are left out of its sum, a range with no row is zero, and a bad day is refused.
func TestReviewSpendAddsPerDayAndSumsARange(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	add := func(day string, sp ReviewSpend) {
		t.Helper()
		if err := s.WithTx(ctx, func(q Querier) error { return AddReviewSpend(ctx, q, day, sp) }); err != nil {
			t.Fatal(err)
		}
	}
	add("2026-12-01", ReviewSpend{InputTokens: 100, OutputTokens: 10, CostNano: 5})
	add("2026-12-01", ReviewSpend{InputTokens: 50, OutputTokens: 5, CostNano: 2, UnpricedTokens: 7})
	add("2026-12-15", ReviewSpend{InputTokens: 1, OutputTokens: 1, CostNano: 1})
	add("2027-01-01", ReviewSpend{InputTokens: 1000, OutputTokens: 1000, CostNano: 1000})

	got, err := ReviewSpendBetween(ctx, s, "2026-12-01", "2026-12-31")
	want := ReviewSpend{InputTokens: 151, OutputTokens: 16, CostNano: 8, UnpricedTokens: 7}
	if err != nil || got != want {
		t.Errorf("December = %+v, %v; want %+v", got, err, want)
	}
	if got, err := ReviewSpendBetween(ctx, s, "2026-12-02", "2026-12-14"); err != nil || got != (ReviewSpend{}) {
		t.Errorf("an empty range = %+v, %v; want zero", got, err)
	}
	for _, day := range []string{"", "2026-12-1", "20261201", "2026-13-01", "2026-12-01x"} {
		if err := s.WithTx(ctx, func(q Querier) error { return AddReviewSpend(ctx, q, day, ReviewSpend{InputTokens: 1}) }); err == nil {
			t.Errorf("AddReviewSpend accepted the day %q", day)
		}
	}
}

// TestAdjustReviewSpend: a negative delta takes back part of an earlier add, a positive one adds, a day with no
// row, a sum that would go below zero and a bad day are errors that change nothing.
func TestAdjustReviewSpend(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	adjust := func(day string, d ReviewSpend) error {
		return s.WithTx(ctx, func(q Querier) error { return AdjustReviewSpend(ctx, q, day, d) })
	}
	if err := s.WithTx(ctx, func(q Querier) error {
		return AddReviewSpend(ctx, q, "2026-12-01", ReviewSpend{InputTokens: 1000, OutputTokens: 500, CostNano: 90, UnpricedTokens: 3})
	}); err != nil {
		t.Fatal(err)
	}
	if err := adjust("2026-12-01", ReviewSpend{InputTokens: -400, OutputTokens: -450, CostNano: -50, UnpricedTokens: 4}); err != nil {
		t.Fatal(err)
	}
	want := ReviewSpend{InputTokens: 600, OutputTokens: 50, CostNano: 40, UnpricedTokens: 7}
	if got, err := ReviewSpendBetween(ctx, s, "2026-12-01", "2026-12-01"); err != nil || got != want {
		t.Errorf("after adjusting = %+v, %v; want %+v", got, err, want)
	}
	for name, c := range map[string]struct {
		day   string
		delta ReviewSpend
	}{
		"a day with no row":       {"2026-12-02", ReviewSpend{InputTokens: 1}},
		"a sum below zero":        {"2026-12-01", ReviewSpend{CostNano: -41}},
		"a day that is not a day": {"2026-12-1", ReviewSpend{InputTokens: 1}},
		"a sum below zero, mixed": {"2026-12-01", ReviewSpend{InputTokens: 10, OutputTokens: -51}},
	} {
		if err := adjust(c.day, c.delta); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if got, _ := ReviewSpendBetween(ctx, s, "2026-12-01", "2026-12-31"); got != want {
		t.Errorf("a refused adjustment changed the spend to %+v, want %+v", got, want)
	}
}

// TestModelPriceInForce: the price on a day is the row with the latest effective day on or before it, the
// later id on a tie; a day before the first price, and a model with none, have no price.
func TestModelPriceInForce(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	add := func(model, day string, in, out int64) {
		t.Helper()
		execT(t, s, `INSERT INTO model_prices (model, effective_from, input_price, output_price, cache_read_price,
			cache_write_5m_price, cache_write_1h_price, set_by, set_at) VALUES (?, ?, ?, ?, 0, 0, 0, 'op', ?)`,
			model, day, in, out, formatTime(t0))
	}
	add("m1", "2026-12-10", 100, 500)
	add("m1", "2026-12-20", 200, 900)
	add("m1", "2026-12-20", 300, 1000) // the same day again: the later id wins
	for _, c := range []struct {
		model, day string
		in, out    int64
		found      bool
	}{
		{"m1", "2026-12-09", 0, 0, false},
		{"m1", "2026-12-10", 100, 500, true},
		{"m1", "2026-12-19", 100, 500, true},
		{"m1", "2026-12-20", 300, 1000, true},
		{"m1", "2027-02-01", 300, 1000, true},
		{"nope", "2026-12-20", 0, 0, false},
	} {
		p, ok, err := ModelPriceInForce(ctx, s, c.model, c.day)
		if err != nil || ok != c.found || p.Input != c.in || p.Output != c.out {
			t.Errorf("ModelPriceInForce(%s, %s) = %+v, %v, %v; want %d/%d found=%v", c.model, c.day, p, ok, err, c.in, c.out, c.found)
		}
	}
}
