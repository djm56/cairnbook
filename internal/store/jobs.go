package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// The results a job run is recorded with (migration 0016). The scheduler (internal/server) decides which
// applies; the store only holds them to the set its CHECK constraints allow.
const (
	// JobRunning is a run that has started and not ended.
	JobRunning = "running"
	// JobOK is a run that returned no error.
	JobOK = "ok"
	// JobError is a run that returned an error, panicked or ran past its time.
	JobError = "error"
	// JobCanceled is a run stopped from outside: its add-on was turned off, or the server stopped. It is
	// not a failure.
	JobCanceled = "canceled"
	// JobAbandoned is a run found still running by the next claim: its process died. Only a run row has it.
	JobAbandoned = "abandoned"
)

// ErrJobLockLost is returned, wrapped, by FinishJob when the job is no longer locked by the caller: another
// scheduler took the lock over after it lapsed. The run it was finishing has been recorded as abandoned by
// that claim, so the caller writes nothing more for it.
var ErrJobLockLost = errors.New("the job lock is held by another scheduler")

// JobRow is one row of the jobs table (migration 0016): the schedule and the lock of one add-on job. Times
// that are NULL are nil. Failures counts the runs in a row that failed. LastResult is "" for a job that has
// never run.
type JobRow struct {
	Key            string
	NextRunAt      time.Time
	Paused         bool
	PausedAt       *time.Time
	Failures       int
	LockedBy       string
	LockedUntil    *time.Time
	LastStartedAt  *time.Time
	LastFinishedAt *time.Time
	LastResult     string
	LastError      string
}

// JobRunRow is one row of the job_runs table: one run of a job. FinishedAt and DurationMS are nil while the
// run is under way. Detail is a JSON object, "{}" until a job reports something (M6.8 item 6).
type JobRunRow struct {
	ID         int64
	JobKey     string
	StartedAt  time.Time
	FinishedAt *time.Time
	Result     string
	Error      string
	DurationMS *int64
	RunBy      string
	Detail     string
}

// JobClaim is what ClaimJob returns for a run it started: the id of the run row, and the schedule the
// job had before the claim, which a run canceled by a server shutdown puts back (one canceled by its add-on
// being turned off is due an interval after its end instead).
type JobClaim struct {
	RunID     int64
	NextRunAt time.Time
	Failures  int
}

// JobOutcome is how a run ended, as FinishJob records it. Result is JobOK, JobError or JobCanceled. Error
// is the failure's text ("" for none). NextRunAt, Failures and Paused are the schedule the job has from now
// on; Paused true pauses the job. Duration is how long the run took. Detail is the JSON object the job reported
// about its run (counts, tokens, cost); "" stores {}. It must be a JSON object, which the table checks, so the
// caller (the scheduler) validates it first: a value the table refuses fails the end-of-run write.
type JobOutcome struct {
	Result    string
	Error     string
	NextRunAt time.Time
	Failures  int
	Paused    bool
	Duration  time.Duration
	Detail    string
}

// jobColumns is the column list every jobs read selects, in the order scanJob reads it.
const jobColumns = `key, next_run_at, paused, paused_at, failures, locked_by, locked_until,
	last_started_at, last_finished_at, last_result, last_error`

// GetJob returns the row of the job with key, or ErrNotFound (wrapped) when the scheduler has never seen
// that add-on active.
//
// Read function: call it on s, or on q in a transaction.
func GetJob(ctx context.Context, q Querier, key string) (JobRow, error) {
	r, err := scanJob(q.QueryRowContext(ctx, `SELECT `+jobColumns+` FROM jobs WHERE key = ?`, key))
	if errors.Is(err, sql.ErrNoRows) {
		return JobRow{}, fmt.Errorf("store: job %s: %w", key, ErrNotFound)
	}
	return r, err
}

// ListJobRuns returns the newest limit runs of the job with key, newest first. A limit of 0 or less
// returns every run.
//
// Read function: call it on s, or on q in a transaction.
func ListJobRuns(ctx context.Context, q Querier, key string, limit int) ([]JobRunRow, error) {
	return listJobRuns(ctx, q, key, limit, 0)
}

// ListJobRunsPage returns up to limit runs of the job with key, newest first, after skipping the newest
// offset of them: one page of a numbered list. A limit of 0 or less returns none (a page has a size), and a
// negative offset is read as 0.
//
// Read function: call it on s, or on q in a transaction.
func ListJobRunsPage(ctx context.Context, q Querier, key string, limit, offset int) ([]JobRunRow, error) {
	if limit <= 0 {
		return nil, nil
	}
	return listJobRuns(ctx, q, key, limit, max(offset, 0))
}

// CountJobRuns returns how many run rows the job with key holds (the scheduler keeps the newest 100 of a job
// and those under 90 days old, see PruneJobRuns).
//
// Read function: call it on s, or on q in a transaction.
func CountJobRuns(ctx context.Context, q Querier, key string) (int, error) {
	var n int
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM job_runs WHERE job_key = ?`, key).Scan(&n); err != nil {
		return 0, fmt.Errorf("store: count runs of job %s: %w", key, err)
	}
	return n, nil
}

// listJobRuns is the body of ListJobRuns and ListJobRunsPage. A limit of 0 or less has no LIMIT clause, and
// then offset is not used.
func listJobRuns(ctx context.Context, q Querier, key string, limit, offset int) ([]JobRunRow, error) {
	query := `SELECT id, job_key, started_at, finished_at, result, error, duration_ms, run_by, detail
		FROM job_runs WHERE job_key = ? ORDER BY id DESC`
	args := []any{key}
	if limit > 0 {
		query += ` LIMIT ? OFFSET ?`
		args = append(args, limit, offset)
	}
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("store: list runs of job %s: %w", key, err)
	}
	defer rows.Close()
	var out []JobRunRow
	for rows.Next() {
		var r JobRunRow
		var started string
		var finished sql.NullString
		var dur sql.NullInt64
		if err := rows.Scan(&r.ID, &r.JobKey, &started, &finished, &r.Result, &r.Error, &dur, &r.RunBy, &r.Detail); err != nil {
			return nil, fmt.Errorf("store: read a run of job %s: %w", key, err)
		}
		if r.StartedAt, err = parseTime(started); err != nil {
			return nil, fmt.Errorf("store: run %d started_at: %w", r.ID, err)
		}
		if r.FinishedAt, err = nullTime(finished); err != nil {
			return nil, fmt.Errorf("store: run %d finished_at: %w", r.ID, err)
		}
		if dur.Valid {
			r.DurationMS = &dur.Int64
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list runs of job %s: %w", key, err)
	}
	return out, nil
}

// ClaimJob starts a run of the job with key for the scheduler owner, if the job is due, and says whether it
// did. It makes the job's row first when there is none, due at firstRun (so a job seen for the first time
// is not due now unless firstRun is). The job is claimed when its row is not paused, next_run_at is not
// after now, and it is not locked, or its lock lapsed by now. A claim sets the lock until lockUntil, marks
// any run of the job still 'running' as 'abandoned' (its process died, or it outlived its lock), and writes
// a new run row, 'running'. When the job is not claimed nothing but the first row is written.
//
// Write function: call it through WithTx. The write lock of that transaction is what makes two schedulers,
// in two processes or in one, unable both to claim the same run.
func ClaimJob(ctx context.Context, q Querier, key, owner string, firstRun, now, lockUntil time.Time) (JobClaim, bool, error) {
	if _, err := q.ExecContext(ctx, `INSERT INTO jobs (key, next_run_at) VALUES (?, ?) ON CONFLICT(key) DO NOTHING`,
		key, formatTime(firstRun)); err != nil {
		return JobClaim{}, false, fmt.Errorf("store: make job %s: %w", key, err)
	}
	cur, err := GetJob(ctx, q, key)
	if err != nil {
		return JobClaim{}, false, err
	}
	res, err := q.ExecContext(ctx, `UPDATE jobs SET locked_by = ?, locked_until = ?, last_started_at = ?, last_result = ?
		WHERE key = ? AND paused = 0 AND next_run_at <= ? AND (locked_until IS NULL OR locked_until <= ?)`,
		owner, formatTime(lockUntil), formatTime(now), JobRunning, key, formatTime(now), formatTime(now))
	if err != nil {
		return JobClaim{}, false, fmt.Errorf("store: claim job %s: %w", key, err)
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return JobClaim{}, false, err
	}
	if _, err := q.ExecContext(ctx, `UPDATE job_runs SET result = ?, finished_at = ?, error = ?
		WHERE job_key = ? AND result = ?`,
		JobAbandoned, formatTime(now), "the run did not finish: its process stopped or it ran past its lock", key, JobRunning); err != nil {
		return JobClaim{}, false, fmt.Errorf("store: abandon the old runs of job %s: %w", key, err)
	}
	ins, err := q.ExecContext(ctx, `INSERT INTO job_runs (job_key, started_at, result, run_by) VALUES (?, ?, ?, ?)`,
		key, formatTime(now), JobRunning, owner)
	if err != nil {
		return JobClaim{}, false, fmt.Errorf("store: start a run of job %s: %w", key, err)
	}
	id, err := ins.LastInsertId()
	if err != nil {
		return JobClaim{}, false, fmt.Errorf("store: start a run of job %s: %w", key, err)
	}
	return JobClaim{RunID: id, NextRunAt: cur.NextRunAt, Failures: cur.Failures}, true, nil
}

// DeferIdleJob moves the next run of the job with key to next when the job's row exists, is due (next_run_at
// is not after now) and is not locked, and says whether it did. The scheduler calls it for an add-on that is
// not active, so a job that is turned back on waits for next and does not start on the first look. A locked
// job (a run still ending), a job not yet due and a key with no row are left alone. It takes no lock and
// writes no run row: it is one conditional UPDATE.
//
// Write function: call it through WithTx.
func DeferIdleJob(ctx context.Context, q Querier, key string, now, next time.Time) (bool, error) {
	res, err := q.ExecContext(ctx, `UPDATE jobs SET next_run_at = ?
		WHERE key = ? AND next_run_at <= ? AND (locked_until IS NULL OR locked_until <= ?)`,
		formatTime(next), key, formatTime(now), formatTime(now))
	if err != nil {
		return false, fmt.Errorf("store: defer job %s: %w", key, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("store: defer job %s: %w", key, err)
	}
	return n > 0, nil
}

// PullInJob moves the next run of the job with key to latest when the job's row exists, is not paused, has no
// failures (a failing job's due time is a back-off, which must stand), is not locked, and is due after latest
// (next_run_at is after it). It says whether it did. The scheduler calls it with the due time the schedule now in
// force gives for this moment: a stored due time later than that could not have been set by this schedule, so it
// was set by an older one, and is brought forward. A due time that is not after latest is left alone, as are a
// key with no row, a paused or locked job and a job with failures. It writes no run row: it is one conditional
// UPDATE.
//
// The write is lasting: later ticks never push the due time back. So the scheduler calls it only when latest came
// from the schedule stored in the add-on's settings (Cadence.Stored of Job.CadenceNow), and never when that read
// failed and the declared schedule stood in; a declaration is not what the admin set, and could pull a long
// schedule earlier. The scheduler starts nothing at a tick whose read failed, so neither this nor ClaimJob is
// called then. The other writes of a due time are given theirs by the scheduler: DeferIdleJob a due time from a
// good read (none is written on a failed one), and the end of a run the reading at its end, else the one at its
// start. The admin's resume (ResumeJob) takes the declaration when the read fails, since it is the admin's own act.
//
// Write function: call it through WithTx.
func PullInJob(ctx context.Context, q Querier, key string, now, latest time.Time) (bool, error) {
	res, err := q.ExecContext(ctx, `UPDATE jobs SET next_run_at = ?
		WHERE key = ? AND paused = 0 AND failures = 0 AND next_run_at > ? AND (locked_until IS NULL OR locked_until <= ?)`,
		formatTime(latest), key, formatTime(latest), formatTime(now))
	if err != nil {
		return false, fmt.Errorf("store: pull in job %s: %w", key, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("store: pull in job %s: %w", key, err)
	}
	return n > 0, nil
}

// FinishJob records the end of the run runID of the job with key, which owner claimed. It completes the
// run row (result, error, time ended and duration), releases the lock and sets the schedule o gives: the
// next run time, the failure count and whether the job is paused (paused_at is now when it is). It returns
// ErrJobLockLost, wrapped, and writes nothing when the job is not locked by owner: another scheduler
// took it over, and that claim already recorded this run as abandoned. The text of o.Error is stored
// as given, so the caller redacts and shortens it first.
//
// Write function: call it through WithTx.
func FinishJob(ctx context.Context, q Querier, key string, runID int64, owner string, now time.Time, o JobOutcome) error {
	var pausedAt any
	paused := 0
	if o.Paused {
		paused, pausedAt = 1, formatTime(now)
	}
	res, err := q.ExecContext(ctx, `UPDATE jobs SET locked_by = NULL, locked_until = NULL, next_run_at = ?, failures = ?,
		paused = ?, paused_at = ?, last_finished_at = ?, last_result = ?, last_error = ?
		WHERE key = ? AND locked_by = ?`,
		formatTime(o.NextRunAt), o.Failures, paused, pausedAt, formatTime(now), o.Result, o.Error, key, owner)
	if err != nil {
		return fmt.Errorf("store: finish job %s: %w", key, err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("store: finish job %s: %w", key, err)
	} else if n == 0 {
		return fmt.Errorf("store: finish job %s: %w", key, ErrJobLockLost)
	}
	detail := o.Detail
	if detail == "" {
		detail = "{}"
	}
	if _, err := q.ExecContext(ctx, `UPDATE job_runs SET finished_at = ?, result = ?, error = ?, duration_ms = ?, detail = ?
		WHERE id = ? AND result = ?`,
		formatTime(now), o.Result, o.Error, o.Duration.Milliseconds(), detail, runID, JobRunning); err != nil {
		return fmt.Errorf("store: finish run %d of job %s: %w", runID, key, err)
	}
	return nil
}

// ListPausedJobs returns the jobs that are paused, in key order. A key no build registers is returned too;
// the caller decides what to do with it.
//
// Read function: call it on s, or on q in a transaction.
func ListPausedJobs(ctx context.Context, q Querier) ([]JobRow, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+jobColumns+` FROM jobs WHERE paused = 1 ORDER BY key`)
	if err != nil {
		return nil, fmt.Errorf("store: list paused jobs: %w", err)
	}
	defer rows.Close()
	var out []JobRow
	for rows.Next() {
		r, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list paused jobs: %w", err)
	}
	return out, nil
}

// ResumeJob resumes the paused job with key: it clears paused and paused_at and the failure count, and sets
// the next run to next. It says whether it did; false means the job has no row or is not paused, and
// nothing was written. The last run's result and error are kept, so the page still says why it paused.
// A paused job is never locked (FinishJob releases the lock as it pauses), so the lock is left alone.
//
// Write function: call it through WithTx.
func ResumeJob(ctx context.Context, q Querier, key string, next time.Time) (bool, error) {
	res, err := q.ExecContext(ctx, `UPDATE jobs SET paused = 0, paused_at = NULL, failures = 0, next_run_at = ?
		WHERE key = ? AND paused = 1`, formatTime(next), key)
	if err != nil {
		return false, fmt.Errorf("store: resume job %s: %w", key, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("store: resume job %s: %w", key, err)
	}
	return n > 0, nil
}

// PruneJobRuns deletes old finished run rows and returns how many it deleted, at most limit. A run is
// deleted when it started before cutoff, or when it is not among the newest keep runs of its job (by id).
// A run that is still 'running' is never deleted, however old: the next claim abandons it. The jobs rows
// are not touched. keep must be above 0 and limit above 0; otherwise nothing is deleted.
//
// Write function: call it through WithTx.
func PruneJobRuns(ctx context.Context, q Querier, keep int, cutoff time.Time, limit int) (int64, error) {
	if keep <= 0 || limit <= 0 {
		return 0, nil
	}
	res, err := q.ExecContext(ctx, `DELETE FROM job_runs WHERE id IN (
			SELECT r.id FROM job_runs AS r
			WHERE r.result <> ? AND (r.started_at < ? OR r.id NOT IN (
				SELECT n.id FROM job_runs AS n WHERE n.job_key = r.job_key ORDER BY n.id DESC LIMIT ?))
			ORDER BY r.id LIMIT ?)`,
		JobRunning, formatTime(cutoff), keep, limit)
	if err != nil {
		return 0, fmt.Errorf("store: prune job runs: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("store: prune job runs: %w", err)
	}
	return n, nil
}

// scanJob reads one jobs row, in the column order of jobColumns, from a *sql.Row.
func scanJob(sc rowScanner) (JobRow, error) {
	var r JobRow
	var next string
	var paused int
	var pausedAt, lockedBy, lockedUntil, started, finished, result sql.NullString
	if err := sc.Scan(&r.Key, &next, &paused, &pausedAt, &r.Failures, &lockedBy, &lockedUntil,
		&started, &finished, &result, &r.LastError); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return r, err
		}
		return r, fmt.Errorf("store: read job: %w", err)
	}
	var err error
	if r.NextRunAt, err = parseTime(next); err != nil {
		return r, fmt.Errorf("store: job %s next_run_at: %w", r.Key, err)
	}
	for _, f := range []struct {
		dst  **time.Time
		src  sql.NullString
		name string
	}{
		{&r.PausedAt, pausedAt, "paused_at"}, {&r.LockedUntil, lockedUntil, "locked_until"},
		{&r.LastStartedAt, started, "last_started_at"}, {&r.LastFinishedAt, finished, "last_finished_at"},
	} {
		if *f.dst, err = nullTime(f.src); err != nil {
			return r, fmt.Errorf("store: job %s %s: %w", r.Key, f.name, err)
		}
	}
	r.Paused, r.LockedBy, r.LastResult = paused == 1, nullString(lockedBy), nullString(result)
	return r, nil
}
