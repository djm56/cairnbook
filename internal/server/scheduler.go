package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/djm56/cairnbook/internal/addons"
	"github.com/djm56/cairnbook/internal/secrets"
	"github.com/djm56/cairnbook/internal/store"
)

// The job scheduler (PLAN M6.8 item 2 cuts b and c, DESIGN §10.3, CONTRACT item 94: an add-on that is off
// makes no outbound call). Item 98 (a project's AI review) is not implemented here. cairnbook serve runs
// one Scheduler in the background. It wakes every Poll, and for each registered add-on that declares a
// job and is active (on, and not forced off by CAIRNBOOK_ADDONS=off) it starts the job if it is due.
// Nothing here runs inside a request: the write timeout of a request is 30 s, and a job may take longer.
//
// The schedule and the lock live in the database (migration 0016), not in memory:
//   - next_run_at is stored, so a restart does not lose a run, and after downtime a job runs once and does
//     not catch up on the runs it missed. A run is at least once, not exactly once: a crash, or an
//     end-of-run write that fails all its tries, leaves the run row running, and once the lock lapses the
//     next claim abandons it and runs the job again;
//   - the lock is a row update inside a write transaction, so two schedulers, in two processes or in one,
//     never run the same job at once, as long as the job returns when its context ends. The lock lapses after
//     MaxRun plus a minute and is not renewed (there is no heartbeat), and every run is given a context that
//     ends after MaxRun, so a job that obeys it ends before its lock can lapse. The processes' clocks must
//     agree to within that minute (lockSlack);
//   - while an add-on is not active, a due job that is not locked has its next_run_at moved to its next due
//     time from now at each tick (deferIdle), so turning the add-on back on waits for it, unless the schedule
//     could not be read at the ticks that saw the add-on off (see the next two bullets);
//   - the schedule is read at every tick (Job.CadenceNow), and a due time later than the schedule now in force
//     could set is pulled in (start, store.PullInJob), so a change to a sooner schedule applies within a tick;
//   - a job whose schedule cannot be read at a tick (Cadence.Unread: its Schedule returned an error; a Schedule that
//     gives no value without an error leaves the declaration in force, and is not unread) is not started or
//     claimed at that tick, and deferIdle writes nothing for it: the next tick with a good read decides. A row
//     left due by a failed read is claimed at the first good tick after the add-on is on, at once if it is still
//     due. A job whose settings stay unreadable never starts, and that is not silent: the first failed read of an
//     add-on's schedule is logged at Warn, and no more than one Warn an hour (unreadWarnEvery) is logged for an add-on,
//     however the reads alternate between failing and working; a good read after a Warn is logged once at Info,
//     one Info per Warn (noteSchedule). The log holds no error text, which could hold a stored setting;
//   - a due time can differ from the schedule the admin has saved in these cases, besides a back-off after a
//     failure. A change to a later schedule moves nothing: the job runs once at the old due time (start). A run
//     canceled by the server stopping keeps the due time it was claimed with (outcome). The admin's resume of a
//     paused job (core AddonJobResume, the admin's own act, the one reader of Job.NextAt) falls back on the
//     declaration when the read fails, which can be shorter than the saved schedule. And a run whose settings
//     were changed during it, when the read at its end fails: runJob uses the reading from its start, the old
//     schedule, so the due time can be sooner or later than what is saved now. A run whose reads at the start
//     and the end both fail does not occur, since a job is not claimed on a failed read;
//   - each run writes a job_runs row, completed when it ends.
//
// "One interval from" a moment is a Cadence.Next of it, from Job.CadenceNow: the moment plus the interval, or, for a
// job with a daily schedule, the next time of day in its zone. The schedule is read through Job.Schedule from the
// add-on's stored settings, else from the job's declaration (Every, Daily). The scheduler reads every due time
// through CadenceNow; Job.NextAt (CadenceNow and Next in one call) is used only by the admin's resume. A back-off
// after a failure is a plain wait.
//
// A failed run is backed off from, doubling from BackoffBase up to BackoffMax; a job that asks for a wait
// (addons.RetryAfter) waits at least that long, at most MaxRetryAfter; and after MaxFailures failures in a
// row the job is paused, which the table records and which only an admin resumes (core AddonJobResume, from
// the dashboard notice). A run is canceled, not failed, when its add-on is turned off while it is under way
// or the server stops.
//
// Old run rows are pruned from the tick, at most once an hour (pruneRuns, store.PruneJobRuns): a finished
// run is removed when it started more than KeepFor ago or is not among the newest KeepRuns of its job.

// The scheduler's defaults. A SchedulerConfig field that is zero takes the default.
const (
	// DefaultSchedulerPoll is how often the scheduler looks for a due job, and for a running job whose
	// add-on has been turned off.
	DefaultSchedulerPoll = 30 * time.Second
	// DefaultMaxFailures is the number of failed runs in a row after which a job is paused. Five gives the
	// default back-off (1, 2, 4 and 8 minutes) a fair try over about a quarter of an hour, which covers a
	// short outage of a provider, and stops a job that is broken for good from calling out all day.
	DefaultMaxFailures = 5
	// DefaultBackoffBase is the wait after the first failure, doubled after each next one.
	DefaultBackoffBase = time.Minute
	// DefaultBackoffMax is the longest the back-off alone grows to.
	DefaultBackoffMax = time.Hour
	// DefaultMaxRetryAfter is the longest a job's own Retry-After is honoured: a provider that asks for more
	// is waited on for this long, not for as long as it asks.
	DefaultMaxRetryAfter = 24 * time.Hour
	// DefaultMaxRun is the longest a run may take. Its context ends then, and the run is a failure.
	DefaultMaxRun = 30 * time.Minute
	// DefaultKeepRuns is how many of the newest finished runs of a job are kept: older ones are pruned. A
	// job that runs about daily gets 90 days of history from DefaultKeepFor first; one that runs every few
	// minutes is held to this many rows.
	DefaultKeepRuns = 100
	// DefaultKeepFor is how long a finished run row is kept, from its start: older ones are pruned, whatever
	// the count. 90 days is long enough to look back over a quarter and short enough that a table of a
	// daily job stays under a hundred rows.
	DefaultKeepFor = 90 * 24 * time.Hour

	// unreadWarnEvery is the shortest time between two Warns about an add-on's unreadable schedule: the first
	// failed read is logged at once, then at most once an hour, counted from the last Warn even across a good read.
	unreadWarnEvery = time.Hour

	// pruneEvery is how often the tick prunes. The prune scans the table, so once an hour is plenty.
	pruneEvery = time.Hour
	// pruneBatch bounds the rows one prune removes, so the write lock is held briefly; a backlog is
	// cleared over the next hours.
	pruneBatch = 1000

	// lockSlack is added to MaxRun for the lock, so a run's own deadline comes first.
	lockSlack = time.Minute
	// maxJobError is the longest failure text the scheduler stores.
	maxJobError = 500
	// finishTimeout bounds the write that records the end of a run, which is made after the run's context
	// has ended (at shutdown, for one).
	finishTimeout = 10 * time.Second
	// finishTries is how many times the end-of-run write is tried, finishRetryWait apart, all inside finishTimeout.
	finishTries     = 3
	finishRetryWait = 500 * time.Millisecond
)

// errAddonOff is the cause a run's context is canceled with when its add-on stops being active.
var errAddonOff = errors.New("the add-on was turned off")

// AddonGate says whether an add-on is active now. *core.Local is one (AddonActive); a test passes its own.
type AddonGate interface {
	AddonActive(ctx context.Context, key string) (bool, error)
}

// SchedulerConfig holds the scheduler's tunables. The zero value of each field means its default, so the
// server passes the zero config and a test sets only what it needs.
type SchedulerConfig struct {
	// Clock returns the time. A test sets it to step time by hand; nil means the wall clock. The stored
	// times and the lock follow it, so a test with a fake clock decides when a job is due.
	Clock func() time.Time
	// Poll is the interval of Run's loop.
	Poll time.Duration
	// MaxFailures is the number of failures in a row that pauses a job.
	MaxFailures int
	// BackoffBase and BackoffMax bound the back-off after a failure; MaxRetryAfter caps a job's own request.
	BackoffBase, BackoffMax, MaxRetryAfter time.Duration
	// MaxRun is the longest a run may take.
	MaxRun time.Duration
	// KeepRuns is how many of the newest finished runs of each job the prune keeps, and KeepFor how long a
	// finished run is kept; a run beyond either is pruned.
	KeepRuns int
	KeepFor  time.Duration
	// Owner names this scheduler in the lock and the run rows; empty makes a unique name.
	Owner string
}

// withDefaults returns c with every zero field set to its default.
func (c SchedulerConfig) withDefaults() SchedulerConfig {
	if c.Clock == nil {
		c.Clock = time.Now
	}
	if c.Poll <= 0 {
		c.Poll = DefaultSchedulerPoll
	}
	if c.MaxFailures <= 0 {
		c.MaxFailures = DefaultMaxFailures
	}
	if c.BackoffBase <= 0 {
		c.BackoffBase = DefaultBackoffBase
	}
	if c.BackoffMax <= 0 {
		c.BackoffMax = DefaultBackoffMax
	}
	if c.MaxRetryAfter <= 0 {
		c.MaxRetryAfter = DefaultMaxRetryAfter
	}
	if c.MaxRun <= 0 {
		c.MaxRun = DefaultMaxRun
	}
	if c.KeepRuns <= 0 {
		c.KeepRuns = DefaultKeepRuns
	}
	if c.KeepFor <= 0 {
		c.KeepFor = DefaultKeepFor
	}
	if c.Owner == "" {
		c.Owner = newSchedulerOwner()
	}
	return c
}

// newSchedulerOwner returns a name unique to this scheduler: the process id and eight random bytes.
func newSchedulerOwner() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		// Never expected: the process id alone still tells two processes apart.
		return fmt.Sprintf("pid-%d", os.Getpid())
	}
	return fmt.Sprintf("pid-%d-%s", os.Getpid(), hex.EncodeToString(b))
}

// Scheduler starts the jobs of the active add-ons when they are due. Make one with NewScheduler; run it
// with Start or Run. It is safe for use from several goroutines, and several Schedulers may share one
// database: the lock in the jobs table keeps them from running one job twice.
type Scheduler struct {
	st   *store.Store
	gate AddonGate
	reg  *addons.Registry
	log  *slog.Logger
	cfg  SchedulerConfig

	mu        sync.Mutex
	running   map[string]context.CancelCauseFunc // a job running in this scheduler, by add-on key
	lastPrune time.Time                          // when the tick last pruned; the zero time is never
	wg        sync.WaitGroup                     // every run in progress
	// unread holds, for each add-on key whose schedule has failed to read, the log state of that failure (see
	// unreadState). An entry is kept after a recovery, so the time of the last Warn survives it. The reads come
	// from the tick and from the run goroutines, so it is guarded by mu.
	unread map[string]unreadState
}

// unreadState is what noteSchedule remembers of one add-on's unreadable schedule.
type unreadState struct {
	// lastWarn is when the last Warn was logged. It is kept after a good read, so a failure that comes back
	// within unreadWarnEvery of it is not logged again.
	lastWarn time.Time
	// warned is true from a Warn until the Info that follows it: the Info is logged once per Warn, and only
	// after a Warn was logged.
	warned bool
}

// NewScheduler returns a scheduler over st for the jobs of the add-ons in reg, asking gate whether each is
// active. A nil reg has no job. Nothing runs until Start or Run.
func NewScheduler(st *store.Store, gate AddonGate, reg *addons.Registry, logger *slog.Logger, cfg SchedulerConfig) *Scheduler {
	return &Scheduler{st: st, gate: gate, reg: reg, log: logger, cfg: cfg.withDefaults(), running: map[string]context.CancelCauseFunc{}, unread: map[string]unreadState{}}
}

// noteSchedule records whether the schedule of the add-on key could be read just now (unread is Cadence.Unread)
// and logs the change, so a job that never starts because its settings cannot be read is not silent. A failed
// read is logged at Warn when no Warn was logged for the add-on in the last unreadWarnEvery (the first failure
// ever, or one after that time), whether or not the schedule read well in between: the time of the last Warn
// survives a recovery, so a schedule that fails on alternate reads logs one Warn an hour, not one per failure. A
// good read is logged once at Info when a Warn was logged since the last Info, so there is at most one Info per
// Warn. Any pattern of reads therefore logs about one Warn and one Info an hour per add-on. where says which
// decision made the read. The log holds no error text: the error comes from the stored settings (a bad JSON
// document, a database error), and may hold a value of them. Safe for use from several goroutines.
func (s *Scheduler) noteSchedule(key string, unread bool, where string) {
	now := s.cfg.Clock()
	s.mu.Lock()
	st, seen := s.unread[key]
	logWarn, logInfo := false, false
	switch {
	case unread && (!seen || now.Sub(st.lastWarn) >= unreadWarnEvery):
		st.lastWarn, st.warned = now, true
		s.unread[key] = st
		logWarn = true
	case !unread && st.warned:
		st.warned = false
		s.unread[key] = st
		logInfo = true
	}
	s.mu.Unlock()
	switch {
	case logWarn:
		s.log.Warn("the schedule of an add-on's job could not be read, so the job is not started until it can: check the add-on's settings",
			"addon", key, "at", where, "again_after", unreadWarnEvery.String())
	case logInfo:
		s.log.Info("the schedule of an add-on's job can be read again", "addon", key, "at", where)
	}
}

// Start runs the scheduler in a goroutine and returns the function that stops it: the function cancels
// every run under way, waits for them to record how they ended (at most shutdownTimeout) and returns. It
// may be called more than once. The server calls it before it returns, and before the store is closed.
func (s *Scheduler) Start(ctx context.Context) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.Run(ctx)
	}()
	return func() {
		cancel()
		<-done
	}
}

// Run looks for due jobs now and then every Poll until ctx ends. When it ends, the runs under way are
// canceled (their context comes from ctx) and Run waits for them to record it, for at most shutdownTimeout:
// a job that does not stop in that time is left, its run row still running, and the next claim marks it
// abandoned.
func (s *Scheduler) Run(ctx context.Context) {
	jobs := 0
	for _, a := range s.reg.All() {
		if a.Job != nil && a.Job.Run != nil {
			jobs++
		}
	}
	s.log.Info("job scheduler started", "jobs", jobs, "poll", s.cfg.Poll.String())
	t := time.NewTicker(s.cfg.Poll)
	defer t.Stop()
	s.tick(ctx)
	for {
		select {
		case <-ctx.Done():
			s.waitForRuns()
			return
		case <-t.C:
			s.tick(ctx)
		}
	}
}

// waitForRuns waits for the runs in progress to end, for at most shutdownTimeout.
func (s *Scheduler) waitForRuns() {
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(shutdownTimeout):
		s.log.Error("a job did not stop when the server stopped: it is left running", "wait", shutdownTimeout.String())
	}
}

// tick is one look at the jobs. It cancels the runs whose add-on is no longer active, then starts, in the
// background, every job that is active and due, and prunes old run rows when an hour has passed. It returns
// when the runs are started, not when they end.
func (s *Scheduler) tick(ctx context.Context) {
	s.cancelInactive(ctx)
	s.pruneRuns(ctx)
	for _, a := range s.reg.All() {
		if ctx.Err() != nil {
			return
		}
		if a.Job == nil || a.Job.Run == nil {
			continue
		}
		active, err := s.gate.AddonActive(ctx, a.Key)
		if err != nil {
			s.log.Error("the scheduler could not read whether an add-on is on", "addon", a.Key, "cause", redact(err.Error()))
			continue
		}
		if !active {
			s.deferIdle(ctx, a)
			continue
		}
		s.start(ctx, a)
	}
}

// deferIdle is what a tick does for an add-on that is not active: if its job row exists, is due and is not
// locked, the next run is moved to Cadence.Next(now) of Job.CadenceNow: one interval from now, or the next time of day for a daily
// job. Without it the due time of a job that was turned off would go stale, and turning the add-on back on would
// start the job on the next tick (within 30 seconds), when the first sighting waits for its due time. A run
// cancelled by the turn-off is already due at the schedule's next time after its end, so this matters for a job
// that was idle when the add-on went off. A failure is logged and the next tick tries again.
//
// When the job has a Schedule and it could not be read at this tick (Cadence.Unread), nothing is written: the
// declaration that would stand in says nothing about what the admin set, and a due time written from it, 24 hours
// on for the AI review, could be sooner than a long schedule and would not be corrected later. The row stays due
// and the next tick with a good read defers it. A read that fails because ctx was cancelled (the server is
// stopping) is not logged and writes nothing. The add-on is off, so nothing runs in the meantime. If the
// add-on is turned on before such a tick, the row is still due: start does nothing until a read succeeds, and
// then claims the row at once, as for an add-on turned off and on between two ticks.
func (s *Scheduler) deferIdle(ctx context.Context, a addons.Addon) {
	now := s.cfg.Clock()
	// Read before the transaction: the schedule is read from the add-on's settings, and a read does not belong
	// inside a write transaction.
	c := a.Job.CadenceNow(ctx)
	// A read that failed because the server is stopping (ctx cancelled part way through the tick) says nothing
	// about the add-on's settings: log nothing and write nothing. The next tick of the next start reads again.
	if ctx.Err() != nil {
		return
	}
	s.noteSchedule(a.Key, c.Unread, "a tick with the add-on off")
	if c.Unread {
		return
	}
	next := c.Next(now)
	err := s.st.WithTx(ctx, func(q store.Querier) error {
		_, err := store.DeferIdleJob(ctx, q, a.Key, now, next)
		return err
	})
	if err != nil && ctx.Err() == nil {
		s.log.Error("the scheduler could not move the due time of a job whose add-on is off", "addon", a.Key, "cause", redact(err.Error()))
	}
}

// pruneRuns removes old finished run rows when pruneEvery has passed since the last prune (the first tick
// prunes). A finished run goes when it started more than KeepFor ago, or when it is not among the newest
// KeepRuns of its job; a run still under way is never touched, and at most pruneBatch rows go each time. It
// does this for every job row, including one whose add-on is off or no longer built in, because the rows
// are the scheduler's own. A failure is logged and the next hour tries again.
func (s *Scheduler) pruneRuns(ctx context.Context) {
	now := s.cfg.Clock()
	s.mu.Lock()
	due := s.lastPrune.IsZero() || now.Sub(s.lastPrune) >= pruneEvery
	if due {
		s.lastPrune = now
	}
	s.mu.Unlock()
	if !due {
		return
	}
	var n int64
	err := s.st.WithTx(ctx, func(q store.Querier) error {
		var err error
		n, err = store.PruneJobRuns(ctx, q, s.cfg.KeepRuns, now.Add(-s.cfg.KeepFor), pruneBatch)
		return err
	})
	switch {
	case err != nil && ctx.Err() == nil:
		s.log.Error("the scheduler could not prune old job runs", "cause", redact(err.Error()))
	case err == nil && n > 0:
		s.log.Info("old job runs were pruned", "rows", n)
	}
}

// cancelInactive cancels each run under way whose add-on is no longer active (it was turned off, or the
// server is in recovery), so an add-on that is off makes no more calls (CONTRACT item 94). The run
// records itself as canceled, not as a failure. A read that fails leaves the run alone: the next tick asks again.
func (s *Scheduler) cancelInactive(ctx context.Context) {
	s.mu.Lock()
	keys := make([]string, 0, len(s.running))
	for k := range s.running {
		keys = append(keys, k)
	}
	s.mu.Unlock()
	for _, key := range keys {
		active, err := s.gate.AddonActive(ctx, key)
		if err != nil || active {
			continue
		}
		s.mu.Lock()
		cancel := s.running[key]
		s.mu.Unlock()
		if cancel != nil {
			cancel(errAddonOff)
		}
	}
}

// start claims the job of a if it is due and runs it in a goroutine. A job seen for the first time is made
// due at Cadence.Next(now) of a good read: one interval from now for an every-N-hours job, which leaves time to save settings
// after turning an add-on on. For a daily job it is the next time of day, which can be minutes away, so a daily
// job has no minimum wait before its first run.
//
// The schedule is read at every tick, and a due time that the schedule now in force could not have set is
// pulled in (store.PullInJob): when an admin changes the schedule to one whose next run is sooner than the due
// time stored (every 720 hours to daily 03:00, or to every 1 hour), the next run moves to match within a tick,
// and does not wait for the old due time. The reverse, a schedule whose next run is later than the one stored,
// is not moved: the job runs once at the old due time, and the run's end sets the next due time from the new
// schedule. A job that is failing (a back-off holds its due time) is not pulled in.
//
// A job whose schedule cannot be read at this tick (Cadence.Unread: its Schedule returned an error) is not started at
// all, and noteSchedule logs it (Warn at most once an hour, Info once when it can be read again after a Warn): no
// pull-in, no claim and no first-sight row. The declaration that would stand in says nothing about what the admin set, and each of those writes is lasting, so the next tick with a good read decides.
// A row left due by an earlier tick (deferIdle writes nothing on a failed read) is therefore claimed only after a
// good read, which is the first good tick: at once, if the row is still due then. A job whose settings stay
// unreadable never starts, which costs nothing: its run would fail on the same read.
func (s *Scheduler) start(ctx context.Context, a addons.Addon) {
	s.mu.Lock()
	_, busy := s.running[a.Key]
	s.mu.Unlock()
	if busy {
		return
	}
	now := s.cfg.Clock()
	// Read before the transaction, as in deferIdle.
	cadence := a.Job.CadenceNow(ctx)
	// As in deferIdle: a read that failed because the server is stopping (ctx cancelled part way through the tick)
	// says nothing about the add-on's settings, so log nothing and start nothing. Without this guard the failed
	// read would be logged as an unread schedule at every shutdown.
	if ctx.Err() != nil {
		return
	}
	s.noteSchedule(a.Key, cadence.Unread, "a tick with the add-on on")
	if cadence.Unread {
		return
	}
	firstRun, stored := cadence.Next(now), cadence.Stored
	var claim store.JobClaim
	var claimed bool
	err := s.st.WithTx(ctx, func(q store.Querier) error {
		if stored {
			if _, err := store.PullInJob(ctx, q, a.Key, now, firstRun); err != nil {
				return err
			}
		}
		var err error
		claim, claimed, err = store.ClaimJob(ctx, q, a.Key, s.cfg.Owner, firstRun, now, now.Add(s.cfg.MaxRun+lockSlack))
		return err
	})
	if err != nil {
		if ctx.Err() == nil {
			s.log.Error("the scheduler could not claim a job", "addon", a.Key, "cause", redact(err.Error()))
		}
		return
	}
	if !claimed {
		return
	}
	runCtx, cancel := context.WithCancelCause(ctx)
	s.mu.Lock()
	s.running[a.Key] = cancel
	s.mu.Unlock()
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer func() {
			s.mu.Lock()
			delete(s.running, a.Key)
			s.mu.Unlock()
			cancel(nil)
		}()
		s.runJob(ctx, runCtx, a, claim, now, cadence)
	}()
}

// runJob calls the job's Run with a context that ends after MaxRun, and records how it ended. parent is
// the scheduler's context and runCtx the run's own; the write that ends the run is made on a context that
// outlives both, so a run canceled at shutdown is still recorded. atStart is the schedule read when the run was
// claimed.
//
// The due time that follows a success (or a turn-off) is worked out from the schedule read at the end of the run.
// The claimed due time cannot guard it: a claim needs it to be at or before the start, so it is always in the
// past. When the end read fails (Cadence.Unread) and the start read was good, the start reading is used: it is
// the schedule the admin had set when the run began, and it keeps a long schedule from being cut to the declaration
// (24 hours for the AI review). That reading can be out of date: if the admin changed the schedule during the run
// (24 hours to 720, say) and the end read fails, the due time follows the old schedule, shorter or longer than
// the one now saved. The start reading is always a good one: start does not claim a job whose schedule it could not
// read (Cadence.Unread), so a run whose two reads both fail does not occur.
func (s *Scheduler) runJob(parent, runCtx context.Context, a addons.Addon, claim store.JobClaim, started time.Time, atStart addons.Cadence) {
	timed, stop := context.WithTimeout(runCtx, s.cfg.MaxRun)
	defer stop()
	jobCtx, reporter := addons.WithReporter(timed)
	err := callJob(jobCtx, a.Job.Run)
	end := s.cfg.Clock()
	// The next due time is read on a context that outlives the run, so a run canceled at shutdown still has
	// its due time worked out from the setting; it is bounded by the same limit as the write that follows.
	fctx, cancel := context.WithTimeout(context.WithoutCancel(parent), finishTimeout)
	defer cancel()
	cadence := a.Job.CadenceNow(fctx)
	s.noteSchedule(a.Key, cadence.Unread, "the end of a run")
	if cadence.Unread {
		// atStart is a good reading: start returns before the claim when its read fails.
		cadence = atStart
	}
	out := s.outcome(a, claim, runCtx, timed, err, end, cadence.Next(end))
	out.Duration = max(end.Sub(started), 0)
	out.Detail = reporter.Detail()

	// The write is tried up to finishTries times: a lost end-of-run write makes the run repeat once its lock
	// lapses. A lost lock is final and is not retried.
	var ferr error
	for try := 1; try <= finishTries; try++ {
		ferr = s.st.WithTx(fctx, func(q store.Querier) error {
			return store.FinishJob(fctx, q, a.Key, claim.RunID, s.cfg.Owner, end, out)
		})
		if ferr == nil || errors.Is(ferr, store.ErrJobLockLost) || try == finishTries {
			break
		}
		select {
		case <-fctx.Done():
		case <-time.After(finishRetryWait):
		}
	}
	switch {
	case errors.Is(ferr, store.ErrJobLockLost):
		s.log.Warn("a job run outlived its lock and was taken over: its end is not recorded", "addon", a.Key)
	case ferr != nil:
		s.log.Error("the end of a job run was not recorded", "addon", a.Key, "cause", redact(ferr.Error()))
	case out.Result == store.JobError:
		s.log.Warn("a job run failed", "addon", a.Key, "failures", out.Failures, "next_run_at", out.NextRunAt.UTC().Format(time.RFC3339), "cause", out.Error)
	}
	if ferr == nil && out.Paused {
		s.log.Error("a job is paused after repeated failures: it will not start again until it is resumed", "addon", a.Key, "failures", out.Failures)
	}
}

// outcome decides how a run ended and what schedule follows. err is what Run returned. runCtx is the run's
// context, canceled from outside (add-on off, shutdown); timed is that context with the time limit.
//   - no error: a success, due again at next (the schedule after end: one interval after end, or the next time of
//     day for a daily job; runJob says which reading of the schedule it is), with the failure count back at 0;
//   - an error and runCtx canceled: canceled, and the failure count is kept. When the server was stopping the
//     job keeps the due time it had (so a restart runs it once). When the add-on was turned off the job is due
//     at next, so turning it back on, even before the next tick, waits for it;
//   - any other error: a failure. The next run is after the back-off, or after the job's Retry-After when
//     that is longer, and the job is paused when this makes MaxFailures failures in a row.
func (s *Scheduler) outcome(a addons.Addon, claim store.JobClaim, runCtx, timed context.Context, err error, end, next time.Time) store.JobOutcome {
	switch {
	case err == nil:
		return store.JobOutcome{Result: store.JobOK, NextRunAt: next}
	case runCtx.Err() != nil:
		if errors.Is(context.Cause(runCtx), errAddonOff) {
			// Due at next, the schedule after the run's end, so turning the add-on back on before the next
			// tick waits for it too: with the old due time the job would start at once.
			return store.JobOutcome{Result: store.JobCanceled, Error: "the add-on was turned off during the run",
				NextRunAt: next, Failures: claim.Failures}
		}
		return store.JobOutcome{Result: store.JobCanceled, Error: "the server was stopping", NextRunAt: claim.NextRunAt, Failures: claim.Failures}
	}
	text := clipError(redactJobError(err.Error()))
	if timed.Err() != nil {
		text = fmt.Sprintf("the run took longer than %s and was stopped", s.cfg.MaxRun)
	}
	failures := claim.Failures + 1
	wait := s.backoff(failures)
	var ra *addons.RetryAfterError
	if errors.As(err, &ra) {
		wait = max(wait, min(max(ra.After, 0), s.cfg.MaxRetryAfter))
	}
	return store.JobOutcome{
		Result: store.JobError, Error: text, NextRunAt: end.Add(wait),
		Failures: failures, Paused: failures >= s.cfg.MaxFailures,
	}
}

// backoff returns the wait after the failures-th failure in a row: BackoffBase for the first, doubled for
// each next one, and never more than BackoffMax.
func (s *Scheduler) backoff(failures int) time.Duration {
	d := s.cfg.BackoffBase
	for i := 1; i < failures && d < s.cfg.BackoffMax; i++ {
		d *= 2
	}
	return min(d, s.cfg.BackoffMax)
}

// callJob calls run and turns a panic into an error, so a fault in one job fails its run and does not
// stop the server.
func callJob(ctx context.Context, run func(context.Context) error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("the job panicked: %v", r)
		}
	}()
	return run(ctx)
}

// redactJobError removes a credential from the text of a failed run before it is stored or logged: first
// what redact removes (a Cairnbook key of any length, a Bearer credential), then whatever the secret
// patterns of internal/secrets find (a provider key, a token, a private key header). It runs before
// clipError, so a secret cut in two by the clip cannot escape the patterns.
func redactJobError(text string) string {
	return secrets.Mask(redact(text))
}

// clipError cuts text to maxJobError bytes, on a character boundary, and marks the cut.
func clipError(text string) string {
	if len(text) <= maxJobError {
		return text
	}
	return strings.ToValidUTF8(text[:maxJobError], "") + "..."
}
