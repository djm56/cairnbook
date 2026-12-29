package store

import (
	"context"
	"testing"
	"time"
)

// runJobOnce claims the job key at now and finishes the run with outcome o (NextRunAt is set to now so the
// next call can claim it again). It returns the run's id.
func runJobOnce(t *testing.T, st *Store, key string, now time.Time, o JobOutcome) int64 {
	t.Helper()
	claim, ok := claimAt(t, st, key, "a", now, now)
	if !ok {
		t.Fatalf("job %s was not claimed at %v", key, now)
	}
	o.NextRunAt = now
	if err := finishAt(st, key, claim.RunID, "a", now, o); err != nil {
		t.Fatal(err)
	}
	return claim.RunID
}

// runIDs returns the ids of the runs of key, oldest first.
func runIDs(t *testing.T, st *Store, key string) []int64 {
	t.Helper()
	runs, err := ListJobRuns(context.Background(), st, key, 0)
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for i := len(runs) - 1; i >= 0; i-- {
		ids = append(ids, runs[i].ID)
	}
	return ids
}

// TestListPausedJobsAndResumeJob: only a paused job is listed. Resuming it clears paused, paused_at and the
// failure count, sets the next run, keeps the last error and result, and says so; a second resume, and a
// key with no row, change nothing and say false.
func TestListPausedJobsAndResumeJob(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()
	runJobOnce(t, st, "fine", acct0, JobOutcome{Result: JobOK})
	runJobOnce(t, st, "broken", acct0, JobOutcome{Result: JobError, Error: "boom", Failures: 5, Paused: true})

	got, err := ListPausedJobs(ctx, st)
	if err != nil || len(got) != 1 || got[0].Key != "broken" || !got[0].Paused || got[0].PausedAt == nil || got[0].Failures != 5 {
		t.Fatalf("paused jobs = %+v, %v; want only broken", got, err)
	}

	next := acct0.Add(24 * time.Hour)
	var did bool
	mustTx(t, st, func(q Querier) error {
		var err error
		did, err = ResumeJob(ctx, q, "broken", next)
		return err
	})
	row, err := GetJob(ctx, st, "broken")
	if err != nil || !did || row.Paused || row.PausedAt != nil || row.Failures != 0 || !row.NextRunAt.Equal(next) ||
		row.LastError != "boom" || row.LastResult != JobError {
		t.Fatalf("after resume: did=%v row=%+v err=%v", did, row, err)
	}
	for _, key := range []string{"broken", "fine", "no-row"} {
		mustTx(t, st, func(q Querier) error {
			var err error
			did, err = ResumeJob(ctx, q, key, next.Add(time.Hour))
			return err
		})
		if did {
			t.Errorf("ResumeJob(%s) = true for a job that is not paused", key)
		}
	}
	if row, _ := GetJob(ctx, st, "broken"); !row.NextRunAt.Equal(next) {
		t.Errorf("a refused resume moved the next run to %v", row.NextRunAt)
	}
	if got, err := ListPausedJobs(ctx, st); err != nil || len(got) != 0 {
		t.Errorf("paused jobs after the resume = %+v, %v; want none", got, err)
	}
}

// TestPruneJobRunsKeepsTheNewestAndTheRecent: with keep 3, runs beyond the newest three of a job go, whatever
// their age; with a cutoff, a run that started before it goes, whatever its rank. Another job's rows are
// ranked on their own, and a run still running is never removed.
func TestPruneJobRunsKeepsTheNewestAndTheRecent(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()
	day := 24 * time.Hour
	var busy []int64
	for i := 0; i < 6; i++ { // six recent runs of "a": hours 0 to 5 of day 100
		busy = append(busy, runJobOnce(t, st, "a", acct0.Add(100*day+time.Duration(i)*time.Hour), JobOutcome{Result: JobOK}))
	}
	for i := 0; i < 2; i++ { // two runs of "b", also recent
		runJobOnce(t, st, "b", acct0.Add(100*day+time.Duration(i)*time.Hour), JobOutcome{Result: JobError, Error: "x", Failures: 1})
	}
	old := runJobOnce(t, st, "c", acct0, JobOutcome{Result: JobOK}) // day 0, old by the cutoff below
	// A run of "c" left running at day 1, as a crash leaves it: older than the cutoff and never removed.
	if _, ok := claimAt(t, st, "c", "a", acct0.Add(day), acct0.Add(day)); !ok {
		t.Fatal("c was not claimed for the running row")
	}
	before := len(runIDs(t, st, "c"))

	prune := func(keep int, cutoff time.Time, limit int) int64 {
		var n int64
		mustTx(t, st, func(q Querier) error {
			var err error
			n, err = PruneJobRuns(ctx, q, keep, cutoff, limit)
			return err
		})
		return n
	}
	if n := prune(0, acct0, 10); n != 0 {
		t.Errorf("keep 0 removed %d rows, want none", n)
	}
	if n := prune(3, acct0.Add(50*day), 2); n != 2 { // limit 2: a batch
		t.Errorf("limit 2 removed %d rows", n)
	}
	// Everything now beyond the limit is cleared by a second pass: three of a, and the old finished run of c.
	if n := prune(3, acct0.Add(50*day), 100); n != 2 { // 6-3=3 of a, minus the 2 gone, plus old c
		t.Errorf("second pass removed %d rows, want 2", n)
	}
	gotA := runIDs(t, st, "a")
	if len(gotA) != 3 || gotA[0] != busy[3] || gotA[2] != busy[5] {
		t.Errorf("runs of a = %v, want the newest three %v", gotA, busy[3:])
	}
	if n := len(runIDs(t, st, "b")); n != 2 {
		t.Errorf("b has %d runs, want its 2 (fewer than keep)", n)
	}
	gotC := runIDs(t, st, "c")
	if len(gotC) != before-1 {
		t.Errorf("c has %d runs, want %d: the old finished one gone, the running one kept", len(gotC), before-1)
	}
	for _, id := range gotC {
		if id == old {
			t.Error("the old finished run of c was kept")
		}
	}
	runs, _ := ListJobRuns(ctx, st, "c", 0)
	if len(runs) != 1 || runs[0].Result != JobRunning {
		t.Errorf("c's remaining runs = %+v, want the one running", runs)
	}
	if _, err := GetJob(ctx, st, "c"); err != nil {
		t.Errorf("pruning removed a jobs row: %v", err)
	}
	if n := prune(3, acct0.Add(50*day), 100); n != 0 {
		t.Errorf("a third pass removed %d rows, want none", n)
	}
}
