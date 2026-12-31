package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

// claimAt claims the job key for owner in its own transaction, with the lock lasting an hour.
func claimAt(t *testing.T, st *Store, key, owner string, firstRun, now time.Time) (JobClaim, bool) {
	t.Helper()
	var c JobClaim
	var ok bool
	mustTx(t, st, func(q Querier) error {
		var err error
		c, ok, err = ClaimJob(context.Background(), q, key, owner, firstRun, now, now.Add(time.Hour))
		return err
	})
	return c, ok
}

// finishAt finishes a run in its own transaction and returns the error of FinishJob.
func finishAt(st *Store, key string, runID int64, owner string, now time.Time, o JobOutcome) error {
	return inTx(st, func(q Querier) error { return FinishJob(context.Background(), q, key, runID, owner, now, o) })
}

// TestMigration0016AppliesOnV15WithData: a v15 database with rows (a user, a project and an add-on that is on)
// is upgraded to v16 in one step that adds the empty jobs and job_runs tables and changes none of the rows that
// were there. The upgrade is one way, so this is what it is checked for. The schema version becomes 16.
func TestMigration0016AppliesOnV15WithData(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "cairnbook.db")
	db, err := sql.Open("sqlite", path+"?"+dsnOptions)
	if err != nil {
		t.Fatal(err)
	}
	s := &Store{db: db}
	defer func() { s.Close() }()
	list, err := loadMigrations(migrationFiles)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) < 16 || list[15].name != "jobs" {
		t.Fatalf("%d migrations, 0016 is %q: this test describes the step to v16", len(list), list[15].name)
	}
	if err := migrate(db, list[:15]); err != nil {
		t.Fatal(err)
	}
	if v, err := currentVersion(ctx, db); err != nil || v != 15 {
		t.Fatalf("version before = %d, %v; want 15", v, err)
	}
	boss := addUser(t, s, userAt("boss", "admin"))
	execT(t, s, `INSERT INTO projects (name, created_at, last_seen_at) VALUES ('p1', ?, ?)`, formatTime(acct0), formatTime(acct0))
	mustTx(t, s, func(q Querier) error {
		return SetAddon(ctx, q, AddonRow{Key: "demo", Enabled: true, Settings: `{"limit":5}`, UpdatedBy: boss, UpdatedAt: acct0})
	})
	if tableExists(t, db, "jobs") || tableExists(t, db, "job_runs") {
		t.Fatal("a jobs table exists before 0016")
	}

	// Up to 0016 only: a later migration is checked by its own test, and does not change this step.
	if err := migrate(db, list[:16]); err != nil {
		t.Fatal(err)
	}
	if v, err := currentVersion(ctx, db); err != nil || v != 16 {
		t.Fatalf("version after = %d, %v; want 16", v, err)
	}
	for _, table := range []string{"jobs", "job_runs"} {
		var n int
		if !tableExists(t, db, table) {
			t.Fatalf("the %s table is missing after 0016", table)
		}
		if err := db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil || n != 0 {
			t.Errorf("%s after the upgrade holds %d rows, %v; want none", table, n, err)
		}
	}
	if u := getUser(t, s, boss); u.Username != "boss" {
		t.Errorf("a user changed: %+v", u)
	}
	if row, err := GetAddon(ctx, s, "demo"); err != nil || !row.Enabled || row.Settings != `{"limit":5}` {
		t.Errorf("the add-on row changed: %+v, %v", row, err)
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM projects WHERE name = 'p1'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("the project is gone: %d, %v", n, err)
	}
}

// TestClaimJobMakesTheRowNotDueThenClaimsWhenDue: a job seen for the first time gets a row due at firstRun
// and is not claimed before then. At that time it is claimed once, with a running run row and the lock set.
func TestClaimJobMakesTheRowNotDueThenClaimsWhenDue(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()
	due := acct0.Add(24 * time.Hour)
	if _, ok := claimAt(t, st, "demo", "a", due, acct0); ok {
		t.Fatal("a job seen for the first time was claimed before it was due")
	}
	row, err := GetJob(ctx, st, "demo")
	if err != nil || !row.NextRunAt.Equal(due) || row.LockedBy != "" || row.Failures != 0 || row.Paused {
		t.Fatalf("row after the first sight = %+v, %v; want due at %v and unlocked", row, err, due)
	}
	if runs, err := ListJobRuns(ctx, st, "demo", 0); err != nil || len(runs) != 0 {
		t.Fatalf("runs = %v, %v; want none", runs, err)
	}

	claim, ok := claimAt(t, st, "demo", "a", due.Add(time.Hour), due)
	if !ok || claim.RunID == 0 || !claim.NextRunAt.Equal(due) {
		t.Fatalf("claim at the due time = %+v, %v; want a run that remembers the due time", claim, ok)
	}
	row, _ = GetJob(ctx, st, "demo")
	if row.LockedBy != "a" || row.LockedUntil == nil || !row.LockedUntil.Equal(due.Add(time.Hour)) || row.LastResult != JobRunning {
		t.Fatalf("row while running = %+v", row)
	}
	runs, _ := ListJobRuns(ctx, st, "demo", 0)
	if len(runs) != 1 || runs[0].Result != JobRunning || runs[0].RunBy != "a" || runs[0].FinishedAt != nil || runs[0].Detail != "{}" {
		t.Fatalf("runs = %+v, want one running run by a", runs)
	}
}

// TestClaimJobRefusesAnotherOwnerWhileLockedAndTakesOverALapsedLock: while the lock holds, a second owner's
// claim is refused even though the job is due; once the lock has lapsed it is taken over, and the dead run
// is set to abandoned. The first owner's finish is then refused with ErrJobLockLost and writes nothing.
func TestClaimJobRefusesAnotherOwnerWhileLockedAndTakesOverALapsedLock(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()
	t0 := acct0
	first, ok := claimAt(t, st, "demo", "a", t0, t0) // due at once
	if !ok {
		t.Fatal("the first claim was refused")
	}
	if _, ok := claimAt(t, st, "demo", "b", t0, t0.Add(30*time.Minute)); ok {
		t.Fatal("a second owner claimed a job whose lock was held")
	}
	second, ok := claimAt(t, st, "demo", "b", t0, t0.Add(2*time.Hour))
	if !ok {
		t.Fatal("a lapsed lock was not taken over")
	}
	runs, _ := ListJobRuns(ctx, st, "demo", 0)
	if len(runs) != 2 || runs[1].ID != first.RunID || runs[1].Result != JobAbandoned || runs[1].FinishedAt == nil || runs[0].ID != second.RunID || runs[0].Result != JobRunning {
		t.Fatalf("runs = %+v, want the first abandoned and the second running", runs)
	}
	err := finishAt(st, "demo", first.RunID, "a", t0.Add(3*time.Hour), JobOutcome{Result: JobOK, NextRunAt: t0.Add(24 * time.Hour)})
	if !errors.Is(err, ErrJobLockLost) {
		t.Fatalf("finish by the owner that lost the lock: err = %v, want ErrJobLockLost", err)
	}
	if row, _ := GetJob(ctx, st, "demo"); row.LockedBy != "b" || row.LastResult != JobRunning {
		t.Fatalf("a refused finish changed the row: %+v", row)
	}
}

// TestFinishJobRecordsTheOutcomeAndReleasesTheLock: a finish completes the run row, clears the lock and sets
// the schedule it was given; a failure that pauses the job sets paused and its time, and a paused job is
// never claimed, however overdue.
func TestFinishJobRecordsTheOutcomeAndReleasesTheLock(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()
	t0 := acct0
	c, _ := claimAt(t, st, "demo", "a", t0, t0)
	end := t0.Add(90 * time.Second)
	next := end.Add(time.Minute)
	if err := finishAt(st, "demo", c.RunID, "a", end, JobOutcome{Result: JobError, Error: "boom", NextRunAt: next, Failures: 4, Paused: true, Duration: 90 * time.Second}); err != nil {
		t.Fatal(err)
	}
	row, _ := GetJob(ctx, st, "demo")
	if row.LockedBy != "" || row.LockedUntil != nil || !row.NextRunAt.Equal(next) || row.Failures != 4 || !row.Paused ||
		row.PausedAt == nil || !row.PausedAt.Equal(end) || row.LastResult != JobError || row.LastError != "boom" ||
		row.LastFinishedAt == nil || !row.LastFinishedAt.Equal(end) || row.LastStartedAt == nil || !row.LastStartedAt.Equal(t0) {
		t.Fatalf("row after the finish = %+v", row)
	}
	runs, _ := ListJobRuns(ctx, st, "demo", 1)
	if len(runs) != 1 || runs[0].Result != JobError || runs[0].Error != "boom" || runs[0].DurationMS == nil || *runs[0].DurationMS != 90000 ||
		runs[0].FinishedAt == nil || !runs[0].FinishedAt.Equal(end) {
		t.Fatalf("run after the finish = %+v", runs)
	}
	if _, ok := claimAt(t, st, "demo", "a", t0, next.Add(24*time.Hour)); ok {
		t.Fatal("a paused job was claimed")
	}
}

// TestJobTablesRefuseBadRows: the schema holds the shape. A result outside the set, a lock with no time, a
// pause with no time, a run that is running and finished (or ended and not finished), a detail that is not a
// JSON object and a run of a job that does not exist are each refused.
func TestJobTablesRefuseBadRows(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()
	stamp := formatTime(acct0)
	execT(t, st, `INSERT INTO jobs (key, next_run_at) VALUES ('j', '`+stamp+`')`)
	for name, q := range map[string]string{
		"last result outside the set": `INSERT INTO jobs (key, next_run_at, last_result) VALUES ('x', '` + stamp + `', 'weird')`,
		"locked with no time":         `INSERT INTO jobs (key, next_run_at, locked_by) VALUES ('x', '` + stamp + `', 'a')`,
		"paused with no time":         `INSERT INTO jobs (key, next_run_at, paused) VALUES ('x', '` + stamp + `', 1)`,
		"paused of 2":                 `INSERT INTO jobs (key, next_run_at, paused, paused_at) VALUES ('x', '` + stamp + `', 2, '` + stamp + `')`,
		"negative failures":           `INSERT INTO jobs (key, next_run_at, failures) VALUES ('x', '` + stamp + `', -1)`,
		"run result outside the set":  `INSERT INTO job_runs (job_key, started_at, result, run_by) VALUES ('j', '` + stamp + `', 'weird', 'a')`,
		"running and finished":        `INSERT INTO job_runs (job_key, started_at, finished_at, result, run_by) VALUES ('j', '` + stamp + `', '` + stamp + `', 'running', 'a')`,
		"ended and not finished":      `INSERT INTO job_runs (job_key, started_at, result, run_by) VALUES ('j', '` + stamp + `', 'ok', 'a')`,
		"detail not an object":        `INSERT INTO job_runs (job_key, started_at, result, run_by, detail) VALUES ('j', '` + stamp + `', 'running', 'a', '[1]')`,
		"run of no job":               `INSERT INTO job_runs (job_key, started_at, result, run_by) VALUES ('nope', '` + stamp + `', 'running', 'a')`,
	} {
		if _, err := st.ExecContext(ctx, q); err == nil {
			t.Errorf("%s: the insert was accepted", name)
		}
	}
}

// TestDeferIdleJob: DeferIdleJob moves next_run_at only for a row that exists, is due and is not locked.
// With no row, with a job not yet due, and with a job that is due but locked, it returns false and changes
// nothing (and makes no row). The due, unlocked case is the control: it moves the time and returns true.
func TestDeferIdleJob(t *testing.T) {
	ctx := context.Background()
	t0 := acct0
	next := t0.Add(48 * time.Hour)
	for _, c := range []struct {
		name  string
		setup func(t *testing.T, st *Store) // makes the row, if any
		now   time.Time
		moved bool
		want  time.Time // next_run_at afterwards; ignored when there is no row
		row   bool
	}{
		{"no row", func(t *testing.T, st *Store) {}, t0, false, time.Time{}, false},
		{"not due", func(t *testing.T, st *Store) { claimAt(t, st, "demo", "a", t0.Add(24*time.Hour), t0) },
			t0.Add(time.Hour), false, t0.Add(24 * time.Hour), true},
		{"locked", func(t *testing.T, st *Store) { claimAt(t, st, "demo", "a", t0, t0) }, // lock lasts an hour
			t0.Add(10 * time.Minute), false, t0, true},
		{"due and unlocked", func(t *testing.T, st *Store) { claimAt(t, st, "demo", "a", t0, t0.Add(-time.Hour)) },
			t0, true, next, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			st := openTemp(t)
			c.setup(t, st)
			var moved bool
			mustTx(t, st, func(q Querier) error {
				var err error
				moved, err = DeferIdleJob(ctx, q, "demo", c.now, next)
				return err
			})
			if moved != c.moved {
				t.Fatalf("DeferIdleJob returned %v, want %v", moved, c.moved)
			}
			row, err := GetJob(ctx, st, "demo")
			if !c.row {
				if !errors.Is(err, ErrNotFound) {
					t.Fatalf("a row was made: %+v, %v", row, err)
				}
				return
			}
			if err != nil || !row.NextRunAt.Equal(c.want) {
				t.Fatalf("next_run_at = %v, %v; want %v", row.NextRunAt, err, c.want)
			}
		})
	}
}

// TestPullInJob: PullInJob brings next_run_at forward to latest only for a row that exists, is not paused, has no
// failures, is not locked and is due after latest. A due time that is already at or before latest, a back-off
// (failures), a paused job, a locked job and a missing row are left alone, and no row is made.
func TestPullInJob(t *testing.T) {
	ctx := context.Background()
	t0 := acct0
	latest := t0.Add(2 * time.Hour)
	far := t0.Add(720 * time.Hour)
	// seed makes the row due at far, then applies set (raw SQL) to make the case.
	seed := func(set string) func(t *testing.T, st *Store) {
		return func(t *testing.T, st *Store) {
			claimAt(t, st, "demo", "a", far, t0.Add(-time.Hour)) // first run far off: not claimed, row made
			if set == "" {
				return
			}
			mustTx(t, st, func(q Querier) error {
				_, err := q.ExecContext(ctx, `UPDATE jobs SET `+set+` WHERE key = 'demo'`)
				return err
			})
		}
	}
	for _, c := range []struct {
		name  string
		setup func(t *testing.T, st *Store)
		moved bool
		want  time.Time
		row   bool
	}{
		{"no row", func(t *testing.T, st *Store) {}, false, time.Time{}, false},
		{"due later than latest", seed(""), true, latest, true},
		{"due at latest", func(t *testing.T, st *Store) { claimAt(t, st, "demo", "a", latest, t0.Add(-time.Hour)) }, false, latest, true},
		{"due before latest", func(t *testing.T, st *Store) { claimAt(t, st, "demo", "a", t0.Add(time.Hour), t0.Add(-time.Hour)) }, false, t0.Add(time.Hour), true},
		{"failing (a back-off)", seed(`failures = 2`), false, far, true},
		{"paused", seed(`paused = 1, paused_at = '2026-01-01T00:00:00.000000000Z'`), false, far, true},
		{"locked", seed(`locked_by = 'b', locked_until = '2999-01-01T00:00:00.000000000Z'`), false, far, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			st := openTemp(t)
			c.setup(t, st)
			var moved bool
			mustTx(t, st, func(q Querier) error {
				var err error
				moved, err = PullInJob(ctx, q, "demo", t0, latest)
				return err
			})
			if moved != c.moved {
				t.Fatalf("PullInJob returned %v, want %v", moved, c.moved)
			}
			row, err := GetJob(ctx, st, "demo")
			if !c.row {
				if !errors.Is(err, ErrNotFound) {
					t.Fatalf("a row was made: %+v, %v", row, err)
				}
				return
			}
			if err != nil || !row.NextRunAt.Equal(c.want) {
				t.Fatalf("next_run_at = %v, %v; want %v", row.NextRunAt, err, c.want)
			}
		})
	}
}

// TestGetJobIsNotFoundForAJobNeverSeen: reading a job with no row is ErrNotFound.
func TestGetJobIsNotFoundForAJobNeverSeen(t *testing.T) {
	if _, err := GetJob(context.Background(), openTemp(t), "demo"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetJob with no row: err = %v, want ErrNotFound", err)
	}
}
