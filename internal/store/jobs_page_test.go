package store

import (
	"context"
	"testing"
	"time"
)

// TestListJobRunsPageAndCountJobRuns: a job with five finished runs is counted, and read two to a page,
// newest first, with no run on a page past the end. A job with no run is counted as 0, and another job's
// runs are never in the count or the pages.
func TestListJobRunsPageAndCountJobRuns(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()
	var ids []int64
	for i := range 5 {
		at := acct0.Add(time.Duration(i) * time.Hour)
		c, ok := claimAt(t, st, "demo", "a", at, at)
		if !ok {
			t.Fatalf("run %d was not claimed", i)
		}
		if err := finishAt(st, "demo", c.RunID, "a", at.Add(time.Minute), JobOutcome{Result: JobOK, NextRunAt: at.Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, c.RunID)
	}
	other, _ := claimAt(t, st, "other", "a", acct0, acct0)
	if err := finishAt(st, "other", other.RunID, "a", acct0.Add(time.Minute), JobOutcome{Result: JobOK, NextRunAt: acct0.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}

	if n, err := CountJobRuns(ctx, st, "demo"); err != nil || n != 5 {
		t.Fatalf("count = %d, %v; want 5", n, err)
	}
	if n, err := CountJobRuns(ctx, st, "nothing"); err != nil || n != 0 {
		t.Fatalf("count of a job with no run = %d, %v; want 0", n, err)
	}
	for _, c := range []struct {
		offset int
		want   []int64
	}{
		{0, []int64{ids[4], ids[3]}},
		{2, []int64{ids[2], ids[1]}},
		{4, []int64{ids[0]}},
		{6, nil},
		{-3, []int64{ids[4], ids[3]}}, // a negative offset is read as 0
	} {
		runs, err := ListJobRunsPage(ctx, st, "demo", 2, c.offset)
		if err != nil || len(runs) != len(c.want) {
			t.Fatalf("offset %d: %d runs, %v; want %d", c.offset, len(runs), err, len(c.want))
		}
		for i, r := range runs {
			if r.ID != c.want[i] || r.JobKey != "demo" {
				t.Errorf("offset %d: run %d = %d of job %s, want %d of demo", c.offset, i, r.ID, r.JobKey, c.want[i])
			}
		}
	}
	if runs, err := ListJobRunsPage(ctx, st, "demo", 0, 0); err != nil || len(runs) != 0 {
		t.Errorf("a page of size 0 = %v, %v; want none", runs, err)
	}
}
