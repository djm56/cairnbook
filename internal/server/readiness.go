package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/djm56/cairnbook/internal/store"
	"github.com/djm56/cairnbook/internal/ui"
)

// Readiness (DESIGN §10.1, M6.7 items 4 and 5). /healthz answers whether the process is alive and
// touches nothing. /readyz answers whether the server can do its job: the database reads, the newest
// backup is recent, and the disk has room. The same checks feed the dashboard's warnings and the
// Admin > System page.

const (
	// DefaultBackupMaxAge is how old the newest backup copy may be before the backup check fails. The
	// DEPLOY cron line makes one copy a day, so a healthy copy is at most about 24 hours old. 36
	// hours leaves half a day of slack for a late run, and a night that is missed fails the check by
	// the middle of the next day.
	DefaultBackupMaxAge = 36 * time.Hour
	// DefaultDiskMinFree is the free space under which the disk check fails: 1 GiB. A flat floor is
	// easy to explain and to monitor. The database is small, and a full disk stops SQLite writing its
	// WAL and a backup writing its copy, so the alarm should come while there is still room to act.
	DefaultDiskMinFree uint64 = 1 << 30

	// readinessTTL is how long a set of results is reused. A monitor that polls every few seconds, or
	// a page that is loaded often, then costs one database read, one folder listing and one statfs
	// each half minute, however often the address is called.
	readinessTTL = 30 * time.Second
	// checkTimeout bounds each check, so a stuck database or a dead network mount fails the check
	// rather than holding every caller.
	checkTimeout = 5 * time.Second
)

// ReadinessConfig is what the readiness checks are set up with. BackupDir empty means the backup is
// not monitored. DB is the database file, whose file system the disk check reads.
type ReadinessConfig struct {
	DB           string
	BackupDir    string
	BackupMaxAge time.Duration
	DiskMinFree  uint64
	// Version is the build's version string, shown on Admin > System.
	Version string
	// Logger receives a line when a probe panics and is recovered. Nil drops the line.
	Logger *slog.Logger
}

// logPanic returns the onPanic hook of guarded for the probe named check. It writes one line to the
// server log with the check and the recovered value. The value is whatever the probe panicked with: a
// runtime error text, or an error that may name a path (the database file or the backup folder), so
// the line belongs in the server log only and never in a check's reason, which an admin sees. No
// secret is passed to a probe, so none should be in it.
func (r *Readiness) logPanic(check string) func(any) {
	return func(v any) {
		if r.cfg.Logger != nil {
			r.cfg.Logger.Error("readiness probe panicked and was recovered", "check", check, "panic", fmt.Sprint(v))
		}
	}
}

// Readiness runs the checks and caches their results for readinessTTL. It is safe for concurrent
// use. It writes nothing: the backup folder and the database are only read.
type Readiness struct {
	cfg ReadinessConfig
	st  store.Querier

	// now, free, readDir, stat, probeDB, ttl and timeout are seams: a test sets them to move the
	// clock, to fake the disk, the backup folder, the file sizes and the database read, and to shorten
	// the cache and the probe limit.
	now     func() time.Time
	free    func(path string) (uint64, bool, error)
	readDir func(string) ([]os.DirEntry, error)
	stat    func(string) (os.FileInfo, error)
	probeDB func(context.Context) error
	ttl     time.Duration
	timeout time.Duration

	// The busy flags are set while a probe of the backup folder, the disk, the database or the file
	// sizes is running. A probe stuck in a system call (a dead network mount, stalled storage) cannot
	// be cancelled and holds an OS thread, so while one is still out no other is started: the check
	// reports a failure instead, and the threads held stay at one for each probe however long it
	// hangs.
	backupBusy atomic.Bool
	diskBusy   atomic.Bool
	dbBusy     atomic.Bool
	statBusy   atomic.Bool

	mu       sync.Mutex
	snap     ui.HealthSnapshot
	at       time.Time
	have     bool
	inflight chan struct{} // non-nil while a run is going; closed when it ends
}

// NewReadiness returns the checks over st. A zero BackupMaxAge or DiskMinFree is not defaulted: the
// command passes the flag values, which carry the defaults.
func NewReadiness(st store.Querier, cfg ReadinessConfig) *Readiness {
	r := &Readiness{cfg: cfg, st: st, now: time.Now, free: diskFree, readDir: os.ReadDir, stat: os.Stat, ttl: readinessTTL, timeout: checkTimeout}
	r.probeDB = r.readDatabase
	return r
}

// Snapshot returns the results of the checks, from the cache when they are younger than the cache
// time and otherwise by running them in the caller's goroutine. The lock is never held while the
// checks run.
//
// Every probe is bounded by the timeout (see guarded), so a run ends within about one timeout. The
// caller that starts a run waits for it, up to that long. A caller who arrives during a run is given
// the last result at once, so a slow probe does not hold up a dashboard. That last result is only
// served while it is no older than the cache time plus two timeouts: past that, a run that should
// have ended has not, and the answer is "not ready" rather than an old "ready". The very first
// caller, who has no earlier result, waits for the run or for its own request to end, and a request
// that ends first is given a "not ready" answer it will not read.
func (r *Readiness) Snapshot(ctx context.Context) ui.HealthSnapshot {
	r.mu.Lock()
	now := r.now()
	// A clock that went back counts as stale, so a bad step cannot pin an old result.
	if r.have && !now.Before(r.at) && now.Sub(r.at) < r.ttl {
		s := r.snap
		r.mu.Unlock()
		return s
	}
	if done := r.inflight; done != nil {
		if r.have {
			s := r.snap
			age := now.Sub(r.at)
			r.mu.Unlock()
			if age < 0 || age > r.ttl+2*r.timeout {
				return r.overdue(s, age)
			}
			return s
		}
		r.mu.Unlock()
		select {
		case <-done:
		case <-ctx.Done():
			return r.overdue(ui.HealthSnapshot{}, 0)
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.snap
	}
	done := make(chan struct{})
	r.inflight = done
	r.mu.Unlock()

	var snap ui.HealthSnapshot
	ran := false
	// Cleared in a defer, so a panic in the run's own code cannot leave it marked as going for ever.
	// A panic inside a probe never gets here: guarded recovers it in the probe's goroutine and the
	// check fails.
	defer func() {
		r.mu.Lock()
		if ran {
			// The cache time counts from the end of the run, so a slow run does not eat into it.
			r.snap, r.at, r.have = snap, r.now(), true
		}
		r.inflight = nil
		r.mu.Unlock()
		close(done)
	}()
	// The result is shared by every caller for the cache time, so it must not depend on this
	// caller's request: a browser that hangs up would otherwise cache a failed database read.
	snap = r.run(context.WithoutCancel(ctx))
	ran = true
	return snap
}

// overdue is the answer when the results are too old to trust and no fresh ones have come: the last
// figures, with the database check failed, and every other check failed too, since nothing is known
// of it now. The exception is a check that is not a measurement: one that was `not_configured` or
// `unknown` stays so, so a server with no backup folder never shows a backup warning. With no earlier
// result, `not_configured` is read from the configuration. The reason says why. A negative age (the
// clock went back) counts as overdue, since the last result cannot be placed in time.
func (r *Readiness) overdue(last ui.HealthSnapshot, age time.Duration) ui.HealthSnapshot {
	reason := "the checks have not finished and no recent result is held"
	if age > 0 {
		reason = fmt.Sprintf("the checks have not finished, and the last result is %s old", age.Round(time.Second))
	} else if age < 0 {
		reason = "the checks have not finished, and the clock went back, so the last result cannot be dated"
	}
	kept := func(name, configured string) ui.HealthCheck {
		for _, c := range last.Checks {
			if c.Name == name && (c.State == ui.StateNotConfigured || c.State == ui.StateUnknown) {
				return c
			}
		}
		if configured != "" {
			return ui.HealthCheck{Name: name, State: configured}
		}
		return ui.HealthCheck{Name: name, State: ui.StateFail, Reason: reason}
	}
	backup, disk := "", ""
	if r.cfg.BackupDir == "" {
		backup = ui.StateNotConfigured
	}
	if r.cfg.DiskMinFree == 0 {
		disk = ui.StateNotConfigured
	}
	last.Checks = []ui.HealthCheck{
		{Name: ui.CheckDatabase, State: ui.StateFail, Reason: reason},
		kept(ui.CheckBackup, backup),
		kept(ui.CheckDisk, disk),
	}
	return last
}

// Ready reports whether no check failed.
func Ready(s ui.HealthSnapshot) bool {
	for _, c := range s.Checks {
		if c.State == ui.StateFail {
			return false
		}
	}
	return true
}

// run runs every check once and builds the snapshot.
func (r *Readiness) run(ctx context.Context) ui.HealthSnapshot {
	now := r.now()
	snap := ui.HealthSnapshot{
		Version: r.cfg.Version, Backend: "sqlite", Taken: now,
		BackupConfigured: r.cfg.BackupDir != "", BackupMaxAge: r.cfg.BackupMaxAge, DiskMinFree: r.cfg.DiskMinFree,
	}
	// The probes run together, so a run takes as long as the slowest, at most the timeout. Each is
	// guarded (see guarded), so none can hold the run past it.
	var (
		wg       sync.WaitGroup
		database ui.HealthCheck
		backup   ui.HealthCheck
		last     time.Time
		disk     ui.HealthCheck
		free     uint64
		known    bool
	)
	wg.Add(4)
	go func() { defer wg.Done(); database = r.databaseCheck(ctx) }()
	go func() { defer wg.Done(); backup, last = r.backupCheck(now) }()
	go func() { defer wg.Done(); disk, free, known = r.diskCheck() }()
	// The sizes are for the System page. A file that cannot be looked at, or does not answer, only
	// leaves them unknown: the database check is the one that says the database is unreadable.
	go func() { defer wg.Done(); r.fileSizes(&snap) }()
	wg.Wait()
	snap.Checks = []ui.HealthCheck{database, backup, disk}
	snap.LastBackup = last
	snap.DiskFree, snap.DiskFreeKnown = free, known
	return snap
}

// fileSizes sets the sizes of the database file and its -wal in snap, under the guard of the other
// probes: a stat on a stalled disk cannot be cancelled, so it is not allowed to hold the run.
func (r *Readiness) fileSizes(snap *ui.HealthSnapshot) {
	type sizes struct {
		db, wal       int64
		known, hasWAL bool
	}
	res, out := guarded(&r.statBusy, r.timeout, r.logPanic("file_sizes"), func() sizes {
		var s sizes
		if fi, err := r.stat(r.cfg.DB); err == nil {
			s.db, s.known = fi.Size(), true
			if wi, err := r.stat(r.cfg.DB + "-wal"); err == nil {
				s.wal, s.hasWAL = wi.Size(), true
			}
		}
		return s
	})
	if out == probeDone && res.known {
		snap.DBSize, snap.SizeKnown, snap.WALSize, snap.HasWAL = res.db, true, res.wal, res.hasWAL
	}
}

// databaseCheck reads one row, under a timeout and under the guard of the other probes. The read goes
// through the pool like any request, so it fails when the file is unreadable, locked past the busy
// timeout or corrupt in the pages it touches. The context ends the query, but SQLite's interrupt does
// not free a thread blocked in a read of stalled storage, so the guard is what bounds the run.
func (r *Readiness) databaseCheck(ctx context.Context) ui.HealthCheck {
	check := ui.HealthCheck{Name: ui.CheckDatabase, State: ui.StateFail}
	err, out := guarded(&r.dbBusy, r.timeout, r.logPanic(ui.CheckDatabase), func() error {
		ctx, cancel := context.WithTimeout(ctx, r.timeout)
		defer cancel()
		return r.probeDB(ctx)
	})
	switch {
	case out == probeTimedOut:
		check.Reason = "the database did not answer within " + r.timeout.String()
	case out == probeStuck:
		check.Reason = "the database did not answer, and the earlier read of it has not returned"
	case out == probePanicked:
		check.Reason = reasonPanicked
	// The query's own deadline is the timeout too, so it can end just before the guard does: it is the
	// same answer, and gets the same words.
	case errors.Is(err, context.DeadlineExceeded):
		check.Reason = "the database did not answer within " + r.timeout.String()
	case err != nil:
		check.Reason = "the database could not be read: " + reasonOf(err)
	default:
		check.State = ui.StateOK
	}
	return check
}

// readDatabase is the database probe: one row from schema_migrations.
func (r *Readiness) readDatabase(ctx context.Context) error {
	var n int
	return r.st.QueryRowContext(ctx, "SELECT count(*) FROM schema_migrations").Scan(&n)
}

// backupCheck finds the newest backup copy in the backup folder and compares its modification time
// with the limit. A copy is a regular file whose name ParseCopyName accepts, the matcher cairnbook
// backup prune uses, so the two agree on what a copy is. The newest is the one with the latest stamp
// in its name, as prune and restore choose it; its age is read from its modification time, which is
// when the copy was finished. last is that time, or the zero time when none was found. The folder is
// only read.
func (r *Readiness) backupCheck(now time.Time) (check ui.HealthCheck, last time.Time) {
	check = ui.HealthCheck{Name: ui.CheckBackup, State: ui.StateNotConfigured}
	if r.cfg.BackupDir == "" {
		return check, time.Time{}
	}
	type found struct {
		stamp time.Time
		mod   time.Time
		name  string
		err   error
	}
	res, out := guarded(&r.backupBusy, r.timeout, r.logPanic(ui.CheckBackup), func() found {
		entries, err := r.readDir(r.cfg.BackupDir)
		if err != nil {
			return found{err: err}
		}
		var best found
		for _, e := range entries {
			stamp, match := ParseCopyName(e.Name())
			if !match {
				continue
			}
			// DirEntry.Info is an Lstat: a link or a folder with a copy's name is not a copy.
			fi, err := e.Info()
			if err != nil || !fi.Mode().IsRegular() {
				continue
			}
			if best.name == "" || stamp.After(best.stamp) || (stamp.Equal(best.stamp) && e.Name() > best.name) {
				best = found{stamp: stamp, mod: fi.ModTime(), name: e.Name()}
			}
		}
		return best
	})
	switch {
	case out == probeTimedOut:
		check.State, check.Reason = ui.StateFail, "the backup folder did not answer within "+r.timeout.String()
	case out == probeStuck:
		check.State, check.Reason = ui.StateFail, "the backup folder did not answer, and the earlier look at it has not returned"
	case out == probePanicked:
		check.State, check.Reason = ui.StateFail, reasonPanicked
	case res.err != nil:
		check.State, check.Reason = ui.StateFail, "the backup folder could not be read: "+reasonOf(res.err)
	case res.name == "":
		check.State, check.Reason = ui.StateFail, "no backup copy (cairnbook-<UTC stamp>.db) was found in the backup folder"
	default:
		last = res.mod
		if age := now.Sub(res.mod); age > r.cfg.BackupMaxAge {
			check.State = ui.StateFail
			check.Reason = fmt.Sprintf("the newest backup copy, %s, is %s old, over the limit of %s", res.name, roundHours(age), roundHours(r.cfg.BackupMaxAge))
		} else {
			check.State = ui.StateOK
		}
	}
	return check, last
}

// diskCheck reads the free space on the database's file system and fails below the floor. Where the
// space cannot be read at all (diskFree reports it unknown) the state is "unknown", which does not
// fail readiness.
func (r *Readiness) diskCheck() (check ui.HealthCheck, free uint64, known bool) {
	check = ui.HealthCheck{Name: ui.CheckDisk, State: ui.StateUnknown}
	// A floor of 0 is the operator turning the check off: nothing is read.
	if r.cfg.DiskMinFree == 0 {
		check.State = ui.StateNotConfigured
		return check, 0, false
	}
	type space struct {
		free  uint64
		known bool
		err   error
	}
	res, out := guarded(&r.diskBusy, r.timeout, r.logPanic(ui.CheckDisk), func() space {
		f, k, err := r.free(r.cfg.DB)
		return space{f, k, err}
	})
	switch {
	case out == probeTimedOut:
		check.State, check.Reason = ui.StateFail, "the disk did not answer within "+r.timeout.String()
	case out == probeStuck:
		check.State, check.Reason = ui.StateFail, "the disk did not answer, and the earlier look at it has not returned"
	case out == probePanicked:
		check.State, check.Reason = ui.StateFail, reasonPanicked
	case res.err != nil:
		check.State, check.Reason = ui.StateFail, "the free space could not be read: "+reasonOf(res.err)
	case !res.known:
		check.Reason = "free space is not read on this system"
	case res.free < r.cfg.DiskMinFree:
		check.State = ui.StateFail
		check.Reason = fmt.Sprintf("%d MiB are free, under the floor of %d MiB", res.free>>20, r.cfg.DiskMinFree>>20)
		free, known = res.free, true
	default:
		check.State = ui.StateOK
		free, known = res.free, true
	}
	return check, free, known
}

// probeOutcome is how a guarded probe ended.
type probeOutcome int

const (
	probeDone     probeOutcome = iota // it returned in time
	probeTimedOut                     // it did not return within the timeout, and is still running
	probeStuck                        // an earlier probe has still not returned, so none was started
	probePanicked                     // it panicked; the panic was recovered and its value went to the log
)

// reasonPanicked is the reason of a check whose probe panicked. The panic value is not kept in the
// check: it could name a path or other text, and the reason is shown to an admin. It goes to the
// server log only (see logPanic).
const reasonPanicked = "the check failed unexpectedly (a panic in its probe was recovered)"

// guarded runs f in its own goroutine and waits up to d for it. busy is the flag of the probe: while
// an earlier run of it has not returned, f is not started and the outcome is probeStuck. A call that
// never returns (a dead network mount) is left in its goroutine, which holds an OS thread, so this
// bounds the threads held to one for each probe: the next run is refused until it ends, and clears
// the flag when it does. A panic in f is recovered in that goroutine, since nothing above it could
// recover one: it clears the flag and gives probePanicked, so a bug in a probe fails its check and
// does not end the process. onPanic, when not nil, is called in that goroutine with the recovered
// value, so the caller can log it: the value is otherwise dropped. A panic in onPanic is itself
// recovered and dropped, so a faulty hook or logger cannot end the process either, and the flag is
// still cleared and probePanicked still given.
func guarded[T any](busy *atomic.Bool, d time.Duration, onPanic func(recovered any), f func() T) (res T, out probeOutcome) {
	if !busy.CompareAndSwap(false, true) {
		return res, probeStuck
	}
	type result struct {
		v        T
		panicked bool
	}
	done := make(chan result, 1)
	go func() {
		var r result
		func() {
			defer func() {
				if v := recover(); v != nil {
					r.panicked = true
					if onPanic != nil {
						// onPanic runs after recover has returned, so a panic in it would have
						// nothing above it to catch it and would end the process. This inner
						// recover drops that second panic, so the flag below is still cleared
						// and the result is still sent.
						func() {
							defer func() { _ = recover() }()
							onPanic(v)
						}()
					}
				}
			}()
			r.v = f()
		}()
		// The flag is cleared before the result is sent, so a caller who gets the result and starts
		// the next run at once never finds the probe still marked as out.
		busy.Store(false)
		done <- r
	}()
	select {
	case r := <-done:
		if r.panicked {
			return res, probePanicked
		}
		return r.v, probeDone
	case <-time.After(d):
		return res, probeTimedOut
	}
}

// reasonOf is the text of err for an admin: a file error is cut to its cause, so the path (already
// known to the admin) is not repeated and no more of the system than needed is named.
func reasonOf(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		err = pe.Err
	}
	return err.Error()
}

// roundHours writes d in whole hours, or in whole days and hours above two days.
func roundHours(d time.Duration) string {
	h := int(d.Round(time.Hour) / time.Hour)
	if h >= 48 {
		return fmt.Sprintf("%d days %s", h/24, plural(h%24, "hour"))
	}
	return plural(h, "hour")
}

// plural writes n and unit, with an s when n is not 1: "1 hour", "5 hours".
func plural(n int, unit string) string {
	if n == 1 {
		return strconv.Itoa(n) + " " + unit
	}
	return strconv.Itoa(n) + " " + unit + "s"
}

// readyBody is the answer of /readyz. It carries the status and nothing else: no check name or state,
// path, size, time, version or error text, since the address is open to anyone who can reach the
// server. The state of each check is on the dashboard and Admin > System, for a signed-in user.
type readyBody struct {
	Status string `json:"status"`
}

// readyz answers the readiness probe: 200 with {"status":"ready"} when no check failed, 503 with
// {"status":"not_ready"} when one did. It is GET only and needs no key, like /healthz, so a monitor can
// poll it. The answer is never cached by a client or a proxy.
func readyz(ready *Readiness) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		snap := ready.Snapshot(r.Context())
		body := readyBody{Status: "ready"}
		status := http.StatusOK
		if !Ready(snap) {
			body.Status, status = "not_ready", http.StatusServiceUnavailable
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}
}

// ParseByteSize reads a size such as 1GiB, 512MiB, 100M or 4096. A bare number is bytes. The units
// are binary (K, M, G, T, with or without iB), and the case does not matter. It is the reader of
// --disk-min-free.
func ParseByteSize(s string) (uint64, error) {
	t := strings.ToLower(strings.TrimSpace(s))
	if t == "" {
		return 0, errors.New("empty size")
	}
	units := []struct {
		suffix string
		mult   uint64
	}{{"tib", 1 << 40}, {"gib", 1 << 30}, {"mib", 1 << 20}, {"kib", 1 << 10}, {"t", 1 << 40}, {"g", 1 << 30}, {"m", 1 << 20}, {"k", 1 << 10}, {"b", 1}}
	mult := uint64(1)
	for _, u := range units {
		if strings.HasSuffix(t, u.suffix) {
			t, mult = strings.TrimSpace(strings.TrimSuffix(t, u.suffix)), u.mult
			break
		}
	}
	n, err := strconv.ParseUint(t, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%q is not a size: use a whole number with an optional unit, such as 1GiB or 512MiB", s)
	}
	if n > ^uint64(0)/mult {
		return 0, fmt.Errorf("%q is too large", s)
	}
	return n * mult, nil
}
