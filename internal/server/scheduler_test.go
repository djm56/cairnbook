package server

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/addons"
	"github.com/djm56/cairnbook/internal/auth"
	"github.com/djm56/cairnbook/internal/core"
	"github.com/djm56/cairnbook/internal/store"
)

// The job scheduler (PLAN M6.8 item 2 cut b). Production registers no add-on, so every test registers a fake
// add-on, "fake", whose job counts its calls and does what the test says, over a fake clock the test moves.
// A scheduler's tick starts the due jobs and returns; runDue also waits for them to end.

// fakeClock is a clock the test sets by hand. It is safe for use from the scheduler's goroutines.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

// Now returns the fake time.
func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

// Advance moves the fake time on by d.
func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// AdvanceTo sets the fake time to t.
func (c *fakeClock) AdvanceTo(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = t
}

// fakeJob is the Run of the fake add-on. calls counts its calls; started gets a value as each call begins;
// run, when set, is what the call does, given the context and the number of the call (1 for the first).
type fakeJob struct {
	calls   atomic.Int32
	started chan struct{}
	run     func(ctx context.Context, n int) error
}

// Run is the job's hook: it counts the call, announces it and does what run says.
func (j *fakeJob) Run(ctx context.Context) error {
	n := int(j.calls.Add(1))
	j.started <- struct{}{}
	if j.run == nil {
		return nil
	}
	return j.run(ctx, n)
}

// t0 is the fake time every scheduler test starts at.
var schedT0 = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

// schedRig is a database, a registry with the fake add-on and a core over them, with the fake clock at
// schedT0. The fake add-on's job runs every hour.
type schedRig struct {
	t     *testing.T
	path  string
	st    *store.Store
	local *core.Local
	reg   *addons.Registry
	clock *fakeClock
	job   *fakeJob
	log   *syncBuffer
}

// newSchedRig builds the rig with the fake add-on registered, off (no row).
func newSchedRig(t *testing.T) *schedRig {
	t.Helper()
	r := &schedRig{t: t, clock: &fakeClock{t: schedT0}, log: &syncBuffer{},
		job: &fakeJob{started: make(chan struct{}, 64)}, path: filepath.Join(t.TempDir(), "cairnbook.db")}
	r.st = r.open()
	r.reg = addons.NewRegistry()
	if err := r.reg.Register(addons.Addon{
		Key: "fake", Name: "Fake", Description: "A test add-on with a job.", Network: true,
		Job: &addons.Job{Name: "fake", Description: "Counts its calls.", Every: time.Hour, Run: r.job.Run},
	}); err != nil {
		t.Fatal(err)
	}
	r.local = core.NewLocal(r.st)
	r.local.SetAddons(r.reg, false)
	return r
}

// open opens the rig's database file (a new handle on the same file each time, as a second process would).
func (r *schedRig) open() *store.Store {
	r.t.Helper()
	st, err := store.Open(r.path)
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { st.Close() })
	return st
}

// scheduler returns a scheduler over the rig, on the fake clock, with the owner name given. mut may change
// its config.
func (r *schedRig) scheduler(owner string, mut func(*SchedulerConfig)) *Scheduler {
	cfg := SchedulerConfig{Clock: r.clock.Now, Owner: owner}
	if mut != nil {
		mut(&cfg)
	}
	return NewScheduler(r.st, r.local, r.reg, testLogger(r.log), cfg)
}

// setAddon writes the stored switch of the fake add-on.
func (r *schedRig) setAddon(on bool) {
	r.t.Helper()
	ctx := context.Background()
	err := r.st.WithTx(ctx, func(q store.Querier) error {
		return store.SetAddon(ctx, q, store.AddonRow{Key: "fake", Enabled: on, UpdatedAt: r.clock.Now()})
	})
	if err != nil {
		r.t.Fatal(err)
	}
}

// runDue is one tick of s, then a wait for the runs it started.
func runDue(s *Scheduler) {
	s.tick(context.Background())
	s.wg.Wait()
}

// jobRow reads the fake job's row.
func (r *schedRig) jobRow() store.JobRow {
	r.t.Helper()
	row, err := store.GetJob(context.Background(), r.st, "fake")
	if err != nil {
		r.t.Fatal(err)
	}
	return row
}

// runs reads the fake job's runs, newest first.
func (r *schedRig) runs() []store.JobRunRow {
	r.t.Helper()
	runs, err := store.ListJobRuns(context.Background(), r.st, "fake", 0)
	if err != nil {
		r.t.Fatal(err)
	}
	return runs
}

// wantCalls fails the test unless the job has been called want times.
func (r *schedRig) wantCalls(want int, why string) {
	r.t.Helper()
	if got := int(r.job.calls.Load()); got != want {
		r.t.Fatalf("%s: the job was called %d times, want %d", why, got, want)
	}
}

// waitStarted waits for a call of the job to begin.
func (r *schedRig) waitStarted() {
	r.t.Helper()
	select {
	case <-r.job.started:
	case <-time.After(10 * time.Second):
		r.t.Fatal("the job was not started")
	}
}

// TestSchedulerRunsAJobAtItsNextRunTime: an add-on that is switched on gets a job row due one interval
// later, and nothing runs before that time. At next_run_at the job runs once, writes a run row that is
// completed, and is due again one interval after it ended.
func TestSchedulerRunsAJobAtItsNextRunTime(t *testing.T) {
	r := newSchedRig(t)
	s := r.scheduler("a", nil)
	r.setAddon(true)

	runDue(s)
	r.wantCalls(0, "first sight")
	if row := r.jobRow(); !row.NextRunAt.Equal(schedT0.Add(time.Hour)) {
		t.Fatalf("first run is due %v, want one interval after the first sight", row.NextRunAt)
	}
	r.clock.Advance(59 * time.Minute)
	runDue(s)
	r.wantCalls(0, "a minute early")

	r.clock.Advance(time.Minute)
	runDue(s)
	r.wantCalls(1, "at next_run_at")
	row := r.jobRow()
	if row.LastResult != store.JobOK || row.Failures != 0 || row.LockedBy != "" || !row.NextRunAt.Equal(schedT0.Add(2*time.Hour)) {
		t.Fatalf("row after the run = %+v, want ok, unlocked and due an hour later", row)
	}
	runs := r.runs()
	if len(runs) != 1 || runs[0].Result != store.JobOK || runs[0].RunBy != "a" || runs[0].FinishedAt == nil || runs[0].DurationMS == nil || runs[0].Error != "" {
		t.Fatalf("runs = %+v, want one ok run by a, with its end and duration", runs)
	}
	runDue(s)
	r.wantCalls(1, "straight after the run")
}

// TestSchedulerRunsADailyJobAtItsTimeOfDay: a job with a daily schedule (04:00 in UTC) is first due at the next
// 04:00, not one interval after the first sight, runs then, and is due again at 04:00 the next day.
func TestSchedulerRunsADailyJobAtItsTimeOfDay(t *testing.T) {
	r := newSchedRig(t)
	r.reg = addons.NewRegistry()
	if err := r.reg.Register(addons.Addon{
		Key: "fake", Name: "Fake", Description: "A test add-on with a daily job.", Network: true,
		Job: &addons.Job{Name: "fake", Description: "Counts its calls.", Run: r.job.Run,
			Daily: &addons.DailyAt{Minute: 4 * 60, Zone: time.UTC}},
	}); err != nil {
		t.Fatal(err)
	}
	r.local.SetAddons(r.reg, false)
	s := r.scheduler("a", nil)
	r.setAddon(true)

	runDue(s)
	r.wantCalls(0, "first sight")
	want := time.Date(2026, 1, 2, 4, 0, 0, 0, time.UTC)
	if row := r.jobRow(); !row.NextRunAt.Equal(want) {
		t.Fatalf("first run is due %v, want %v", row.NextRunAt, want)
	}
	r.clock.AdvanceTo(want.Add(-time.Minute))
	runDue(s)
	r.wantCalls(0, "a minute early")
	r.clock.AdvanceTo(want)
	runDue(s)
	r.wantCalls(1, "at the time of day")
	if row := r.jobRow(); !row.NextRunAt.Equal(want.AddDate(0, 0, 1)) {
		t.Fatalf("after the run the job is due %v, want %v", row.NextRunAt, want.AddDate(0, 0, 1))
	}
}

// liveSchedule is a Job.Schedule the test changes between ticks, as an admin saving the settings would.
type liveSchedule struct {
	mu    sync.Mutex
	every time.Duration
	daily *addons.DailyAt
	fail  bool // when true, read returns an error, as an unreadable settings store would
}

// setFailing makes the next reads fail (or succeed again).
func (l *liveSchedule) setFailing(fail bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.fail = fail
}

// set changes the schedule the job reports from the next read.
func (l *liveSchedule) set(every time.Duration, daily *addons.DailyAt) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.every, l.daily = every, daily
}

// read is the job's Schedule.
func (l *liveSchedule) read(context.Context) (time.Duration, *addons.DailyAt, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.fail {
		return 0, nil, errors.New("settings unreadable")
	}
	return l.every, l.daily, nil
}

// useSchedule re-registers the fake add-on with a job that reports sched as its schedule, with a declared
// interval of one hour that the schedule must override.
func (r *schedRig) useSchedule(sched *liveSchedule) {
	r.t.Helper()
	r.reg = addons.NewRegistry()
	if err := r.reg.Register(addons.Addon{
		Key: "fake", Name: "Fake", Description: "A test add-on whose schedule is read from its settings.", Network: true,
		Job: &addons.Job{Name: "fake", Description: "Counts its calls.", Every: time.Hour, Run: r.job.Run, Schedule: sched.read},
	}); err != nil {
		r.t.Fatal(err)
	}
	r.local.SetAddons(r.reg, false)
}

// TestSchedulerReadsTheSavedScheduleAtEveryDecision: the due time at first sight, after a run and after a
// cancelled run is read from the schedule the job reports now (every 6 hours, then daily at 04:00), not from
// the declared hour, so the one CadenceNow serves both models of the schedule.
func TestSchedulerReadsTheSavedScheduleAtEveryDecision(t *testing.T) {
	r := newSchedRig(t)
	sched := &liveSchedule{every: 6 * time.Hour}
	r.useSchedule(sched)
	s := r.scheduler("a", nil)
	r.setAddon(true)

	runDue(s)
	if row := r.jobRow(); !row.NextRunAt.Equal(schedT0.Add(6 * time.Hour)) {
		t.Fatalf("first sight: due %v, want 6 hours on", row.NextRunAt)
	}
	r.clock.Advance(6 * time.Hour)
	end := r.clock.Now()
	runDue(s)
	r.wantCalls(1, "at the saved interval")
	if row := r.jobRow(); !row.NextRunAt.Equal(end.Add(6 * time.Hour)) {
		t.Fatalf("after a run: due %v, want 6 hours after its end", row.NextRunAt)
	}

	// Now the admin saves a daily schedule. The next run ends with a due time at 04:00.
	daily := &addons.DailyAt{Minute: 4 * 60, Zone: time.UTC}
	sched.set(0, daily)
	r.clock.Advance(6 * time.Hour)
	runDue(s)
	r.wantCalls(2, "on the daily schedule's first due run")
	if row, want := r.jobRow(), daily.Next(r.clock.Now()); !row.NextRunAt.Equal(want) {
		t.Fatalf("after a run on a daily schedule: due %v, want %v", row.NextRunAt, want)
	}
}

// TestSchedulerMovesTheDueTimeWhenTheScheduleChangesToASoonerOne: a job due 720 hours on that is changed to a
// daily 04:00 schedule is due at the next 04:00 at the next tick, without a run and without waiting for the old
// time, and runs then. A change to a later schedule moves nothing (the run due at the old time comes first), and
// neither does a change while the job is failing: its back-off stands.
func TestSchedulerMovesTheDueTimeWhenTheScheduleChangesToASoonerOne(t *testing.T) {
	r := newSchedRig(t)
	sched := &liveSchedule{every: 720 * time.Hour}
	r.useSchedule(sched)
	s := r.scheduler("a", nil)
	r.setAddon(true)

	runDue(s)
	if row := r.jobRow(); !row.NextRunAt.Equal(schedT0.Add(720 * time.Hour)) {
		t.Fatalf("first sight: due %v, want 720 hours on", row.NextRunAt)
	}
	daily := &addons.DailyAt{Minute: 4 * 60, Zone: time.UTC}
	sched.set(0, daily)
	runDue(s)
	r.wantCalls(0, "the tick that sees the change")
	want := daily.Next(schedT0)
	if row := r.jobRow(); !row.NextRunAt.Equal(want) {
		t.Fatalf("after the change to daily: due %v, want %v", row.NextRunAt, want)
	}
	r.clock.AdvanceTo(want)
	runDue(s)
	r.wantCalls(1, "at the new due time")

	// A later schedule moves nothing: the job is due at the old time, and runs then.
	due := r.jobRow().NextRunAt
	sched.set(720*time.Hour, nil)
	runDue(s)
	if row := r.jobRow(); !row.NextRunAt.Equal(due) {
		t.Fatalf("after a change to a later schedule: due %v, want it left at %v", row.NextRunAt, due)
	}

	// A failing job keeps its back-off, however far it is from the new schedule.
	r.clock.AdvanceTo(due)
	r.job.run = func(context.Context, int) error { return errors.New("boom") }
	runDue(s)
	failing := r.jobRow()
	if failing.Failures != 1 || !failing.NextRunAt.Equal(r.clock.Now().Add(DefaultBackoffBase)) {
		t.Fatalf("after a failure: %+v, want one failure and the back-off due time", failing)
	}
	sched.set(30*time.Second, nil) // sooner than the back-off, so only the failure count keeps it where it is
	runDue(s)
	if row := r.jobRow(); !row.NextRunAt.Equal(failing.NextRunAt) {
		t.Fatalf("a failing job's due time was moved to %v, want the back-off %v kept", row.NextRunAt, failing.NextRunAt)
	}
}

// TestSchedulerDoesNotPullInOnAFailedScheduleRead: a job stored as due 720 hours on keeps that due time at a tick
// where the Schedule read fails (the declared hour stands in, and must not move a long schedule earlier), and a
// later tick whose read succeeds, and gives a sooner schedule, still pulls it in.
func TestSchedulerDoesNotPullInOnAFailedScheduleRead(t *testing.T) {
	r := newSchedRig(t)
	sched := &liveSchedule{every: 720 * time.Hour}
	r.useSchedule(sched)
	s := r.scheduler("a", nil)
	r.setAddon(true)

	runDue(s)
	long := schedT0.Add(720 * time.Hour)
	if row := r.jobRow(); !row.NextRunAt.Equal(long) {
		t.Fatalf("first sight: due %v, want 720 hours on", row.NextRunAt)
	}

	sched.setFailing(true)
	runDue(s)
	r.wantCalls(0, "the tick whose schedule read failed")
	if row := r.jobRow(); !row.NextRunAt.Equal(long) {
		t.Fatalf("after a failed read: due %v, want it left at %v", row.NextRunAt, long)
	}

	sched.setFailing(false)
	sched.set(6*time.Hour, nil)
	runDue(s)
	if row, want := r.jobRow(), schedT0.Add(6*time.Hour); !row.NextRunAt.Equal(want) {
		t.Fatalf("after a good read of a sooner schedule: due %v, want %v", row.NextRunAt, want)
	}
}

// TestSchedulerKeepsTheStartScheduleWhenTheReadFailsAtTheEndOfARun: a job on a stored 720 hour schedule whose
// settings read fails as the run ends is due 720 hours after its end (the schedule read when it started), not one
// declared hour after it. When the read fails at the start, the job is not claimed at all, so a run whose two reads
// both fail does not occur, and the row keeps its due time. With good reads, the due time is the schedule after
// the end, as before.
func TestSchedulerKeepsTheStartScheduleWhenTheReadFailsAtTheEndOfARun(t *testing.T) {
	r := newSchedRig(t)
	sched := &liveSchedule{every: 720 * time.Hour}
	r.useSchedule(sched)
	s := r.scheduler("a", nil)
	r.setAddon(true)
	runDue(s) // first sight: due 720 hours on

	// Good reads: unchanged.
	r.clock.Advance(720 * time.Hour)
	runDue(s)
	r.wantCalls(1, "the first due run")
	if row := r.jobRow(); !row.NextRunAt.Equal(r.clock.Now().Add(720 * time.Hour)) {
		t.Fatalf("after a run with good reads: due %v, want 720 hours after its end", row.NextRunAt)
	}

	// The read works when the run starts and fails while it runs, so it fails at the end.
	r.job.run = func(context.Context, int) error {
		sched.setFailing(true)
		return nil
	}
	r.clock.Advance(720 * time.Hour)
	end := r.clock.Now()
	runDue(s)
	r.wantCalls(2, "the second due run")
	if row := r.jobRow(); !row.NextRunAt.Equal(end.Add(720 * time.Hour)) {
		t.Fatalf("after a run whose end read failed: due %v, want %v (the schedule read at its start)", row.NextRunAt, end.Add(720*time.Hour))
	}
	// The failed read at the end of the run is logged at Warn (every read before it was good).
	if got := strings.Count(r.log.String(), "could not be read"); got != 1 || !strings.Contains(r.log.String(), "the end of a run") {
		t.Fatalf("%d Warn lines after a failed end-of-run read, want 1 naming the end of a run\n%s", got, r.log.String())
	}

	// The read is still failing (the run above left it so) when the next run is due: nothing starts, and the due
	// time is left as it was.
	r.job.run = nil
	before := r.jobRow().NextRunAt
	r.clock.Advance(720 * time.Hour)
	runDue(s)
	r.wantCalls(2, "a due job whose read fails at the start")
	if row := r.jobRow(); !row.NextRunAt.Equal(before) || row.LockedBy != "" {
		t.Fatalf("after a tick whose read failed: %+v, want due %v and unlocked", row, before)
	}
}

// TestSchedulerStartsNothingOnAFailedReadWhileAnAddonIsOffThenOn: the add-on is off while the schedule read fails,
// so deferIdle leaves the row due in the past; when it is turned on during the failing reads, nothing starts. At
// the first tick with a good read the job is claimed at once, since the row is still due (the documented exception
// to "turning it back on waits"), and its next run is set from the saved schedule. A row that was deferred by a
// good read before the turn-on waits for its due time instead.
func TestSchedulerStartsNothingOnAFailedReadWhileAnAddonIsOffThenOn(t *testing.T) {
	r := newSchedRig(t)
	sched := &liveSchedule{every: 720 * time.Hour}
	r.useSchedule(sched)
	s := r.scheduler("a", nil)
	r.setAddon(true)
	runDue(s)
	due := r.jobRow().NextRunAt
	r.setAddon(false)
	r.clock.Advance(721 * time.Hour) // past the due time, while it is off

	sched.setFailing(true)
	runDue(s) // deferIdle writes nothing on a failed read
	r.setAddon(true)
	runDue(s)
	runDue(s)
	r.wantCalls(0, "the turn-on during failing reads")
	if row := r.jobRow(); !row.NextRunAt.Equal(due) || row.LockedBy != "" {
		t.Fatalf("after failing ticks: %+v, want due %v left and unlocked", row, due)
	}

	sched.setFailing(false)
	runDue(s)
	r.wantCalls(1, "the first tick with a good read")
	if row, want := r.jobRow(), r.clock.Now().Add(720*time.Hour); !row.NextRunAt.Equal(want) {
		t.Fatalf("after the run: due %v, want %v from the saved schedule", row.NextRunAt, want)
	}

	// With a good read while it is off, the row is deferred, and a turn-on after that waits.
	r.setAddon(false)
	r.clock.Advance(721 * time.Hour)
	runDue(s) // good read: deferIdle moves the due time on
	r.setAddon(true)
	runDue(s)
	r.wantCalls(1, "a turn-on after a good read deferred the row")
}

// TestSchedulerMakesNoRowForAJobFirstSeenOnAFailedRead: a job with no row, whose schedule cannot be read at the
// tick that first sees it, gets no row (no insert from the declaration); the first tick with a good read makes
// the row from the saved schedule.
func TestSchedulerMakesNoRowForAJobFirstSeenOnAFailedRead(t *testing.T) {
	r := newSchedRig(t)
	sched := &liveSchedule{every: 720 * time.Hour}
	sched.setFailing(true)
	r.useSchedule(sched)
	s := r.scheduler("a", nil)
	r.setAddon(true)
	runDue(s)
	r.clock.Advance(48 * time.Hour)
	runDue(s)
	r.wantCalls(0, "first sight during a failed read")
	if _, err := store.GetJob(context.Background(), r.st, "fake"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("a job row was made on a failed read: %v", err)
	}

	sched.setFailing(false)
	runDue(s)
	r.wantCalls(0, "first sight on a good read")
	if row, want := r.jobRow(), r.clock.Now().Add(720*time.Hour); !row.NextRunAt.Equal(want) {
		t.Fatalf("first sight: due %v, want %v from the saved schedule", row.NextRunAt, want)
	}
}

// TestSchedulerWarnsOnceAnHourWhileAScheduleStaysUnreadable: the first failed read of a job's schedule is logged at
// Warn, a failed read within the hour after it is not logged again, one after the hour is (and then the hour
// counts from that one), and the first good read after the failures is logged once at Info. The time of the last
// Warn survives that recovery, so a new failure within an hour of the last Warn is not logged, and one an hour
// after it is. The log never holds the error's text.
func TestSchedulerWarnsOnceAnHourWhileAScheduleStaysUnreadable(t *testing.T) {
	r := newSchedRig(t)
	sched := &liveSchedule{every: 720 * time.Hour}
	r.useSchedule(sched)
	s := r.scheduler("a", nil)
	r.setAddon(true)
	runDue(s) // first sight, with a good read: no log about the schedule
	warns := func() int { return strings.Count(r.log.String(), "could not be read") }
	infos := func() int { return strings.Count(r.log.String(), "can be read again") }
	want := func(w, i int, why string) {
		t.Helper()
		if warns() != w || infos() != i {
			t.Fatalf("%s: %d Warn and %d Info lines, want %d and %d\n%s", why, warns(), infos(), w, i, r.log.String())
		}
	}
	want(0, 0, "a good read")

	sched.setFailing(true)
	runDue(s)
	want(1, 0, "the first failed read")
	if !strings.Contains(r.log.String(), "level=WARN") {
		t.Fatalf("the first failed read was not logged at Warn:\n%s", r.log.String())
	}
	r.clock.Advance(30 * time.Second)
	runDue(s)
	r.clock.Advance(59 * time.Minute)
	runDue(s)
	want(1, 0, "failed reads inside the hour")
	r.clock.Advance(time.Minute)
	runDue(s)
	want(2, 0, "a failed read after the hour")
	r.clock.Advance(59 * time.Minute)
	runDue(s)
	want(2, 0, "a failed read inside the hour after the second Warn")

	sched.setFailing(false)
	runDue(s)
	want(2, 1, "the first good read")
	if !strings.Contains(r.log.String(), "level=INFO msg=\"the schedule of an add-on's job can be read again\"") {
		t.Fatalf("recovery was not logged at Info:\n%s", r.log.String())
	}
	runDue(s)
	want(2, 1, "a second good read")

	// The last Warn was 59 minutes ago, so a failure now is inside the hour and is not logged, even after a recovery.
	sched.setFailing(true)
	runDue(s)
	want(2, 1, "a failure within the hour of the last Warn, after a recovery")
	r.clock.Advance(time.Minute)
	runDue(s)
	want(3, 1, "a failure an hour after the last Warn")
	sched.setFailing(false)
	runDue(s)
	want(3, 2, "the recovery after the third Warn")
	if strings.Contains(r.log.String(), "settings unreadable") {
		t.Fatalf("the error's text reached the log:\n%s", r.log.String())
	}
}

// TestSchedulerLogsAnAlternatingScheduleReadOncePerHour: a schedule that fails on every other read logs one Warn and
// one Info for the hour, not a pair per failure, because the time of the last Warn survives a good read and an
// Info is logged only after a Warn. The hour counts from that Warn: the first failure after it logs a second pair.
func TestSchedulerLogsAnAlternatingScheduleReadOncePerHour(t *testing.T) {
	r := newSchedRig(t)
	sched := &liveSchedule{every: 720 * time.Hour}
	r.useSchedule(sched)
	s := r.scheduler("a", nil)
	r.setAddon(true)
	runDue(s) // first sight, with a good read
	warns := func() int { return strings.Count(r.log.String(), "could not be read") }
	infos := func() int { return strings.Count(r.log.String(), "can be read again") }

	// 119 ticks of 30 seconds (59.5 minutes): fail, ok, fail, ok, ...
	for i := 0; i < 119; i++ {
		sched.setFailing(i%2 == 0)
		runDue(s)
		r.clock.Advance(30 * time.Second)
	}
	if warns() != 1 || infos() != 1 {
		t.Fatalf("alternating reads for an hour: %d Warn and %d Info lines, want 1 and 1\n%s", warns(), infos(), r.log.String())
	}

	// Past the hour from the Warn, the next failure is logged again, and so is the recovery after it.
	r.clock.Advance(time.Hour)
	sched.setFailing(true)
	runDue(s)
	sched.setFailing(false)
	runDue(s)
	if warns() != 2 || infos() != 2 {
		t.Fatalf("a failure an hour on: %d Warn and %d Info lines, want 2 and 2\n%s", warns(), infos(), r.log.String())
	}
}

// TestSchedulerRunsAJobWhoseScheduleReturnsNoValueOnItsDeclaration: a Schedule that returns no interval, no daily time and no
// error leaves the declaration in force. The job is not unread: it gets a row due one declared interval after
// the first sight, runs when that time comes, and nothing is logged about its schedule.
func TestSchedulerRunsAJobWhoseScheduleReturnsNoValueOnItsDeclaration(t *testing.T) {
	r := newSchedRig(t)
	r.reg = addons.NewRegistry()
	if err := r.reg.Register(addons.Addon{
		Key: "fake", Name: "Fake", Description: "A test add-on whose schedule gives no value.", Network: true,
		Job: &addons.Job{Name: "fake", Description: "Counts its calls.", Every: 2 * time.Hour, Run: r.job.Run,
			Schedule: func(context.Context) (time.Duration, *addons.DailyAt, error) { return 0, nil, nil }},
	}); err != nil {
		t.Fatal(err)
	}
	r.local.SetAddons(r.reg, false)
	s := r.scheduler("a", nil)
	r.setAddon(true)

	runDue(s)
	r.wantCalls(0, "first sight")
	if row := r.jobRow(); !row.NextRunAt.Equal(schedT0.Add(2 * time.Hour)) {
		t.Fatalf("first run is due %v, want the declared two hours after the first sight", row.NextRunAt)
	}
	r.clock.Advance(119 * time.Minute)
	runDue(s)
	r.wantCalls(0, "a minute early")
	r.clock.Advance(time.Minute)
	runDue(s)
	r.wantCalls(1, "at the declared interval")
	if row := r.jobRow(); !row.NextRunAt.Equal(r.clock.Now().Add(2 * time.Hour)) {
		t.Fatalf("after the run: due %v, want two declared hours after its end", row.NextRunAt)
	}
	if strings.Contains(r.log.String(), "level=WARN") || strings.Contains(r.log.String(), "could not be read") {
		t.Fatalf("a schedule with no value logged a warning:\n%s", r.log.String())
	}
}

// TestSchedulerSharesTheUnreadableStateAcrossAnAddonOnAndOff: a failed read while the add-on is off (deferIdle) and
// one after it is turned on (start) are one state of the add-on, so the switch does not log a second Warn inside
// the hour, and a good read on either side ends it.
func TestSchedulerSharesTheUnreadableStateAcrossAnAddonOnAndOff(t *testing.T) {
	r := newSchedRig(t)
	sched := &liveSchedule{every: 720 * time.Hour}
	r.useSchedule(sched)
	s := r.scheduler("a", nil)
	r.setAddon(false)
	sched.setFailing(true)
	runDue(s)
	r.setAddon(true)
	r.clock.Advance(time.Minute)
	runDue(s)
	if got := strings.Count(r.log.String(), "could not be read"); got != 1 {
		t.Fatalf("%d Warn lines across a turn-on, want 1\n%s", got, r.log.String())
	}
	r.setAddon(false)
	sched.setFailing(false)
	runDue(s)
	if got := strings.Count(r.log.String(), "can be read again"); got != 1 {
		t.Fatalf("%d Info lines after a good read while off, want 1\n%s", got, r.log.String())
	}
}

// TestSchedulerLogsNothingWhenTheReadFailsBecauseTheServerIsStopping: a schedule read that fails because the
// tick's context was cancelled part way (as at shutdown) is not an unreadable schedule, whether the add-on is off
// (deferIdle) or on (start): the tick logs no Warn, and no job is called. It checks the log and the job's calls,
// not the job row (a row that was never made cannot be read back). The same failure with a live context still
// warns (TestSchedulerWarnsOnceAnHourWhileAScheduleStaysUnreadable), so the warning stays a real signal.
func TestSchedulerLogsNothingWhenTheReadFailsBecauseTheServerIsStopping(t *testing.T) {
	for _, on := range []bool{false, true} {
		name := "the add-on off"
		if on {
			name = "the add-on on"
		}
		t.Run(name, func(t *testing.T) {
			r := newSchedRig(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			r.reg = addons.NewRegistry()
			if err := r.reg.Register(addons.Addon{
				Key: "fake", Name: "Fake", Description: "A test add-on whose schedule read is cut off by a shutdown.", Network: true,
				Job: &addons.Job{Name: "fake", Description: "Counts its calls.", Every: time.Hour, Run: r.job.Run,
					Schedule: func(context.Context) (time.Duration, *addons.DailyAt, error) {
						cancel() // the server stops while the settings are being read
						return 0, nil, context.Canceled
					}},
			}); err != nil {
				t.Fatal(err)
			}
			r.local.SetAddons(r.reg, false)
			s := r.scheduler("a", nil)
			r.setAddon(on)

			s.tick(ctx)
			s.wg.Wait()
			if strings.Contains(r.log.String(), "level=WARN") || strings.Contains(r.log.String(), "could not be read") {
				t.Fatalf("a read cut off by shutdown logged a warning:\n%s", r.log.String())
			}
			r.wantCalls(0, "a tick whose read was cut off by shutdown")
		})
	}
}

// TestSchedulerKeepsTheStartScheduleWhenAnAddonIsTurnedOffAndTheReadFails: the run-end rule holds on the add-on-off
// branch too: a run cancelled by the turn-off, with the read failing at its end, is due 720 hours on.
func TestSchedulerKeepsTheStartScheduleWhenAnAddonIsTurnedOffAndTheReadFails(t *testing.T) {
	r := newSchedRig(t)
	sched := &liveSchedule{every: 720 * time.Hour}
	r.useSchedule(sched)
	r.job.run = func(ctx context.Context, n int) error {
		<-ctx.Done()
		sched.setFailing(true)
		return ctx.Err()
	}
	s := r.scheduler("a", nil)
	r.setAddon(true)
	runDue(s)
	r.clock.Advance(720 * time.Hour)
	end := r.clock.Now()
	s.tick(context.Background())
	r.waitStarted()
	r.setAddon(false)
	s.tick(context.Background()) // cancelInactive ends the run; the loop sees the add-on off, the row is locked
	s.wg.Wait()
	if row := r.jobRow(); row.LastResult != store.JobCanceled || !row.NextRunAt.Equal(end.Add(720*time.Hour)) {
		t.Fatalf("row after the cancel = %+v, want canceled and due %v", row, end.Add(720*time.Hour))
	}
}

// TestSchedulerDefersNothingWhenTheScheduleReadFailsWhileAnAddonIsOff: a due job whose add-on is off keeps its due
// time at a tick whose settings read fails (the declared hour must not stand in), and the next tick with a good
// read defers it by the stored schedule.
func TestSchedulerDefersNothingWhenTheScheduleReadFailsWhileAnAddonIsOff(t *testing.T) {
	r := newSchedRig(t)
	sched := &liveSchedule{every: 720 * time.Hour}
	r.useSchedule(sched)
	s := r.scheduler("a", nil)
	r.setAddon(true)
	runDue(s)
	due := r.jobRow().NextRunAt
	r.setAddon(false)
	r.clock.Advance(721 * time.Hour) // the due time has passed while it is off

	sched.setFailing(true)
	runDue(s)
	if row := r.jobRow(); !row.NextRunAt.Equal(due) {
		t.Fatalf("after a failed read while off: due %v, want it left at %v", row.NextRunAt, due)
	}
	sched.setFailing(false)
	runDue(s)
	if row, want := r.jobRow(), r.clock.Now().Add(720*time.Hour); !row.NextRunAt.Equal(want) {
		t.Fatalf("after a good read while off: due %v, want %v", row.NextRunAt, want)
	}
	r.wantCalls(0, "while it is off")
}

// TestSchedulerNeverOverlapsAcrossSchedulersAndTicks: two schedulers on one database (two handles on the
// file, as two processes would be), ticking at the same moment, run a due job once; while that slow run is
// under way, further ticks of either start nothing, even after the clock has moved on within the lock.
func TestSchedulerNeverOverlapsAcrossSchedulersAndTicks(t *testing.T) {
	r := newSchedRig(t)
	release := make(chan struct{})
	r.job.run = func(ctx context.Context, n int) error {
		select {
		case <-release:
		case <-ctx.Done():
		}
		return nil
	}
	a := r.scheduler("a", nil)
	other := core.NewLocal(r.open())
	other.SetAddons(r.reg, false)
	b := NewScheduler(r.open(), other, r.reg, testLogger(r.log), SchedulerConfig{Clock: r.clock.Now, Owner: "b"})
	r.setAddon(true)
	runDue(a)
	r.clock.Advance(time.Hour)

	var wg sync.WaitGroup
	for _, s := range []*Scheduler{a, b} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.tick(context.Background())
		}()
	}
	wg.Wait()
	r.waitStarted()
	r.clock.Advance(10 * time.Minute) // inside the lock, which lasts MaxRun and a minute
	a.tick(context.Background())
	b.tick(context.Background())
	r.wantCalls(1, "two schedulers and later ticks while the run is under way")
	if row := r.jobRow(); row.LockedBy != "a" && row.LockedBy != "b" {
		t.Fatalf("the lock is held by %q, want one of the schedulers", row.LockedBy)
	}

	close(release)
	a.wg.Wait()
	b.wg.Wait()
	r.wantCalls(1, "after the run ended")
	if runs := r.runs(); len(runs) != 1 || runs[0].Result != store.JobOK {
		t.Fatalf("runs = %+v, want the one ok run", runs)
	}
}

// TestSchedulerRestartKeepsTheScheduleAndDoesNotRepeat: next_run_at is in the database, so a new scheduler (a
// restart) does not run the job early, runs it when it is due, and does not run it a second time for the same
// due time.
func TestSchedulerRestartKeepsTheScheduleAndDoesNotRepeat(t *testing.T) {
	r := newSchedRig(t)
	r.setAddon(true)
	runDue(r.scheduler("before", nil)) // first sight: due in an hour

	r.clock.Advance(30 * time.Minute)
	restarted := r.scheduler("after", nil)
	runDue(restarted)
	r.wantCalls(0, "a restart halfway to the due time")

	r.clock.Advance(30 * time.Minute)
	runDue(restarted)
	r.wantCalls(1, "the restarted scheduler at the due time")

	runDue(r.scheduler("again", nil)) // another restart, the same moment
	r.wantCalls(1, "a second restart after the run")
}

// TestSchedulerDoesNotCatchUpAfterALongGap: after ten days with no scheduler running, the job runs once and is
// due one interval from then, not ten days' worth of runs.
func TestSchedulerDoesNotCatchUpAfterALongGap(t *testing.T) {
	r := newSchedRig(t)
	r.setAddon(true)
	s := r.scheduler("a", nil)
	runDue(s)
	r.clock.Advance(time.Hour)
	runDue(s)
	r.wantCalls(1, "the first due time")

	r.clock.Advance(10 * 24 * time.Hour)
	restarted := r.scheduler("b", nil)
	for i := 0; i < 5; i++ {
		runDue(restarted)
	}
	r.wantCalls(2, "after ten days of downtime, five ticks")
	if row := r.jobRow(); !row.NextRunAt.Equal(r.clock.Now().Add(time.Hour)) {
		t.Fatalf("next_run_at = %v, want one interval after now (%v)", row.NextRunAt, r.clock.Now())
	}
}

// TestSchedulerBacksOffThenPausesAfterFiveFailures: a job that always fails is retried after 1, 2, 4 and 8
// minutes (the wait doubles), is never started earlier, and is paused by the fifth failure in a row. A paused
// job stays paused: no later tick starts it, nor does a new scheduler (a restart).
func TestSchedulerBacksOffThenPausesAfterFiveFailures(t *testing.T) {
	r := newSchedRig(t)
	r.job.run = func(ctx context.Context, n int) error { return errors.New("provider unreachable") }
	s := r.scheduler("a", nil)
	r.setAddon(true)
	runDue(s)
	r.clock.Advance(time.Hour)

	wait := []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute}
	for i := 1; i <= 5; i++ {
		runDue(s)
		r.wantCalls(i, fmt.Sprintf("failure %d", i))
		row := r.jobRow()
		if row.Failures != i || row.LastResult != store.JobError || !strings.Contains(row.LastError, "provider unreachable") {
			t.Fatalf("after failure %d the row = %+v", i, row)
		}
		if i == 5 {
			break
		}
		if row.Paused || !row.NextRunAt.Equal(r.clock.Now().Add(wait[i-1])) {
			t.Fatalf("after failure %d: paused = %v, next_run_at = %v, want %v from now", i, row.Paused, row.NextRunAt, wait[i-1])
		}
		r.clock.AdvanceTo(row.NextRunAt.Add(-time.Second))
		runDue(s)
		r.wantCalls(i, fmt.Sprintf("a second before the back-off of failure %d ends", i))
		r.clock.Advance(time.Second)
	}
	row := r.jobRow()
	if !row.Paused || row.PausedAt == nil || !row.PausedAt.Equal(r.clock.Now()) || row.Failures != 5 {
		t.Fatalf("after the fifth failure the row = %+v, want it paused now", row)
	}
	if !strings.Contains(r.log.String(), "paused after repeated failures") {
		t.Error("the pause was not logged")
	}
	r.clock.Advance(1000 * time.Hour)
	runDue(s)
	runDue(r.scheduler("restarted", nil))
	r.wantCalls(5, "a paused job, long after")
	if row := r.jobRow(); !row.Paused {
		t.Fatal("the pause did not survive")
	}
}

// TestSchedulerASuccessSetsTheFailuresBackToZero: failures count the runs in a row that failed, so a run
// that succeeds in between starts the count again and the job is not paused by failures that are far apart.
func TestSchedulerASuccessSetsTheFailuresBackToZero(t *testing.T) {
	r := newSchedRig(t)
	r.job.run = func(ctx context.Context, n int) error {
		if n == 3 {
			return nil
		}
		return errors.New("failed")
	}
	s := r.scheduler("a", nil)
	r.setAddon(true)
	runDue(s)
	for i := 1; i <= 3; i++ {
		r.clock.AdvanceTo(r.jobRow().NextRunAt)
		runDue(s)
	}
	row := r.jobRow()
	if row.Failures != 0 || row.LastResult != store.JobOK || row.Paused || row.LastError != "" {
		t.Fatalf("after two failures and a success the row = %+v, want failures back at 0", row)
	}
}

// TestSchedulerHonoursRetryAfter: a job that returns addons.RetryAfter is not started before that time when it
// is longer than the back-off, the back-off holds when the job asks for less, a request past the ceiling is cut
// to 24 hours, and a negative one counts as none. It is still a failure and counts toward the pause.
func TestSchedulerHonoursRetryAfter(t *testing.T) {
	for _, c := range []struct {
		name  string
		after time.Duration
		want  time.Duration // from the end of the run
	}{
		{"longer than the back-off", 10 * time.Minute, 10 * time.Minute},
		{"shorter than the back-off", 10 * time.Second, time.Minute},
		{"past the ceiling", 1000 * time.Hour, 24 * time.Hour},
		{"negative", -time.Hour, time.Minute},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newSchedRig(t)
			r.job.run = func(ctx context.Context, n int) error {
				return fmt.Errorf("call: %w", addons.RetryAfter(c.after, errors.New("rate limited")))
			}
			s := r.scheduler("a", nil)
			r.setAddon(true)
			runDue(s)
			r.clock.Advance(time.Hour)
			runDue(s)
			row := r.jobRow()
			if want := r.clock.Now().Add(c.want); !row.NextRunAt.Equal(want) || row.Failures != 1 {
				t.Fatalf("next_run_at = %v, failures = %d; want %v and 1", row.NextRunAt, row.Failures, want)
			}
			r.clock.AdvanceTo(row.NextRunAt.Add(-time.Second))
			runDue(s)
			r.wantCalls(1, "a second before the Retry-After ends")
			r.clock.Advance(time.Second)
			runDue(s)
			r.wantCalls(2, "when the Retry-After ends")
		})
	}
}

// TestSchedulerStartsNothingForAnAddonThatIsOffOrForcedOff: the job of an add-on with no row, one that is
// switched off, and one that is on but forced off by CAIRNBOOK_ADDONS=off never starts, however long the
// clock runs on, and the scheduler does not even make its job row. Switched on and no longer forced off, it
// is scheduled as one seen for the first time.
func TestSchedulerStartsNothingForAnAddonThatIsOffOrForcedOff(t *testing.T) {
	r := newSchedRig(t)
	s := r.scheduler("a", nil)
	tickLong := func(why string) {
		t.Helper()
		for i := 0; i < 3; i++ {
			r.clock.Advance(48 * time.Hour)
			runDue(s)
		}
		r.wantCalls(0, why)
		if _, err := store.GetJob(context.Background(), r.st, "fake"); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("%s: a job row was made: %v", why, err)
		}
	}
	tickLong("no row")
	r.setAddon(false)
	tickLong("switched off")
	r.setAddon(true)
	r.local.SetAddons(r.reg, true)
	tickLong("on but forced off")

	r.local.SetAddons(r.reg, false)
	runDue(s)
	r.wantCalls(0, "just switched on")
	r.clock.Advance(time.Hour)
	runDue(s)
	r.wantCalls(1, "an hour after it was switched on")
}

// TestSchedulerSkipsAJobThatIsNotRunnable: an add-on whose job has no Run, and one with no job at all, are
// never started and leave no row, even when they are on.
func TestSchedulerSkipsAJobThatIsNotRunnable(t *testing.T) {
	r := newSchedRig(t)
	reg := addons.NewRegistry()
	for _, a := range []addons.Addon{
		{Key: "declared", Name: "D", Description: "A job with no Run.", Job: &addons.Job{Name: "j"}},
		{Key: "plain", Name: "P", Description: "No job."},
	} {
		if err := reg.Register(a); err != nil {
			t.Fatal(err)
		}
	}
	r.local.SetAddons(reg, false)
	ctx := context.Background()
	for _, k := range []string{"declared", "plain"} {
		if err := r.st.WithTx(ctx, func(q store.Querier) error {
			return store.SetAddon(ctx, q, store.AddonRow{Key: k, Enabled: true, UpdatedAt: schedT0})
		}); err != nil {
			t.Fatal(err)
		}
	}
	s := NewScheduler(r.st, r.local, reg, testLogger(r.log), SchedulerConfig{Clock: r.clock.Now})
	r.clock.Advance(100 * time.Hour)
	runDue(s)
	var n int
	if err := r.st.QueryRowContext(ctx, `SELECT COUNT(*) FROM jobs`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("job rows = %d, %v; want none", n, err)
	}
}

// TestSchedulerCancelsARunWhenItsAddonIsTurnedOff: a run under way when the add-on is switched off has its
// context ended at the next tick, so it makes no more calls (CONTRACT item 94). It is recorded as canceled, not
// failed, and the job is due an interval after the run's end, so nothing starts while it is off and, switched
// on again, it first runs one interval after the cancel.
func TestSchedulerCancelsARunWhenItsAddonIsTurnedOff(t *testing.T) {
	r := newSchedRig(t)
	r.job.run = func(ctx context.Context, n int) error {
		if n == 1 {
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	}
	s := r.scheduler("a", nil)
	r.setAddon(true)
	runDue(s)
	r.clock.Advance(time.Hour)
	s.tick(context.Background())
	r.waitStarted()

	r.setAddon(false)
	s.tick(context.Background())
	s.wg.Wait()
	runs := r.runs()
	if len(runs) != 1 || runs[0].Result != store.JobCanceled || !strings.Contains(runs[0].Error, "turned off") || runs[0].FinishedAt == nil {
		t.Fatalf("runs = %+v, want one canceled run that says the add-on was turned off", runs)
	}
	// The run ended at schedT0+1h (the fake clock did not move during it), so it is due again at schedT0+2h,
	// whether or not a later tick of deferIdle looked at the row: that tick finds it not due and leaves it.
	row := r.jobRow()
	if row.Failures != 0 || row.Paused || row.LockedBy != "" || row.LastResult != store.JobCanceled || !row.NextRunAt.Equal(schedT0.Add(2*time.Hour)) {
		t.Fatalf("row after the cancel = %+v, want no failure, unlocked and next_run_at %v", row, schedT0.Add(2*time.Hour))
	}
	runDue(s)
	r.wantCalls(1, "while it is off")

	// Turned back on, the job waits one interval from the cancel, and then runs once.
	r.setAddon(true)
	runDue(s)
	r.wantCalls(1, "switched on again, before an interval")
	r.clock.Advance(time.Hour)
	runDue(s)
	r.wantCalls(2, "an interval after the cancel")
	runDue(s)
	r.wantCalls(2, "once only")
}

// flickerGate is an AddonGate over a real core that, once armed, answers "off" to the next read only and
// the real answer to every other. The next read is cancelInactive's, so the run is cancelled, while the
// tick's own read of the same tick sees the add-on on and deferIdle never runs.
type flickerGate struct {
	local *core.Local
	off   atomic.Bool
}

// AddonActive answers false once after off is set, and otherwise what the core says.
func (g *flickerGate) AddonActive(ctx context.Context, key string) (bool, error) {
	if g.off.CompareAndSwap(true, false) {
		return false, nil
	}
	return g.local.AddonActive(ctx, key)
}

// TestSchedulerWaitsAnIntervalWhenAnAddonIsTurnedBackOnBeforeTheNextTick: a run is cancelled because its add-on
// went off, and the add-on is on again by the time the tick reads it for its own loop, so deferIdle never
// runs for it. The job still waits one interval from the end of the cancelled run: it is the cancelled run's
// own outcome that sets the due time. Without that, the job would be due at the run's start time and would
// either keep that due time or start again at once. The gate makes this independent of goroutine order: with
// the fix reverted, either the row keeps the earlier due time or the job is called a second time.
func TestSchedulerWaitsAnIntervalWhenAnAddonIsTurnedBackOnBeforeTheNextTick(t *testing.T) {
	r := newSchedRig(t)
	r.job.run = func(ctx context.Context, n int) error {
		if n == 1 {
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	}
	gate := &flickerGate{local: r.local}
	s := NewScheduler(r.st, gate, r.reg, testLogger(r.log), SchedulerConfig{Clock: r.clock.Now, Owner: "a"})
	r.setAddon(true)
	runDue(s)
	r.clock.Advance(time.Hour)
	s.tick(context.Background())
	r.waitStarted()

	gate.off.Store(true)
	s.tick(context.Background()) // cancelInactive reads it off and cancels the run; the loop reads it on
	s.wg.Wait()
	r.wantCalls(1, "the tick that cancelled the run")
	if row := r.jobRow(); row.LastResult != store.JobCanceled || !row.NextRunAt.Equal(schedT0.Add(2*time.Hour)) {
		t.Fatalf("row after the cancel = %+v, want canceled and next_run_at %v", row, schedT0.Add(2*time.Hour))
	}

	runDue(s)
	r.wantCalls(1, "the next tick, add-on on again, before an interval")
	r.clock.Advance(59 * time.Minute)
	runDue(s)
	r.wantCalls(1, "a minute before the interval ends")
	r.clock.Advance(time.Minute)
	runDue(s)
	r.wantCalls(2, "an interval after the cancel")
}

// TestSchedulerWaitsAnIntervalAfterAnAddonIsTurnedBackOn: turn on, run, turn off, let the job's due time pass
// while it is off, turn on again: nothing runs until one interval after the tick that saw it off, not at
// once. A job that is not yet due when seen off is left alone.
func TestSchedulerWaitsAnIntervalAfterAnAddonIsTurnedBackOn(t *testing.T) {
	r := newSchedRig(t)
	s := r.scheduler("a", nil)
	r.setAddon(true)
	runDue(s)
	r.clock.Advance(time.Hour)
	runDue(s)
	r.wantCalls(1, "the first run")

	r.setAddon(false)
	r.clock.Advance(30 * time.Minute)
	runDue(s) // not yet due: left alone
	if row := r.jobRow(); !row.NextRunAt.Equal(schedT0.Add(2 * time.Hour)) {
		t.Fatalf("next_run_at = %v, want it unchanged while the job is not yet due", row.NextRunAt)
	}
	r.clock.Advance(10 * time.Hour) // the due time passes while it is off
	runDue(s)
	if row := r.jobRow(); !row.NextRunAt.Equal(r.clock.Now().Add(time.Hour)) {
		t.Fatalf("next_run_at = %v, want one interval from the tick that saw it off (%v)", row.NextRunAt, r.clock.Now())
	}
	r.wantCalls(1, "while it is off")

	r.setAddon(true)
	runDue(s)
	r.wantCalls(1, "turned back on")
	r.clock.Advance(59 * time.Minute)
	runDue(s)
	r.wantCalls(1, "a minute before the interval ends")
	r.clock.Advance(time.Minute)
	runDue(s)
	r.wantCalls(2, "an interval after it was seen off")
}

// TestSchedulerStopsCleanlyAndRecordsTheCancel: stopping a started scheduler ends the run under way, waits for
// it to be recorded, and returns well inside the shutdown time. The run is canceled, the lock is released and
// the due time is kept, so the next start runs it.
func TestSchedulerStopsCleanlyAndRecordsTheCancel(t *testing.T) {
	r := newSchedRig(t)
	r.job.run = func(ctx context.Context, n int) error {
		if n == 1 {
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	}
	r.setAddon(true)
	s := r.scheduler("a", func(c *SchedulerConfig) { c.Poll = 5 * time.Millisecond })
	stop := s.Start(context.Background())
	defer stop()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := store.GetJob(context.Background(), r.st, "fake"); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the scheduler did not see the add-on")
		}
		time.Sleep(5 * time.Millisecond)
	}
	r.clock.Advance(time.Hour)
	r.waitStarted()

	began := time.Now()
	stop()
	if took := time.Since(began); took > shutdownTimeout/2 {
		t.Fatalf("stop took %v", took)
	}
	runs := r.runs()
	if len(runs) != 1 || runs[0].Result != store.JobCanceled || !strings.Contains(runs[0].Error, "server was stopping") {
		t.Fatalf("runs = %+v, want one run canceled by the stop", runs)
	}
	row := r.jobRow()
	if row.LockedBy != "" || row.Failures != 0 || !row.NextRunAt.Equal(schedT0.Add(time.Hour)) {
		t.Fatalf("row after the stop = %+v, want unlocked, no failure and the due time kept", row)
	}
	// The next start runs it once.
	runDue(r.scheduler("b", nil))
	r.wantCalls(2, "the next start")
	stop() // a second stop is harmless
}

// TestSchedulerTakesOverALapsedLockAndAbandonsTheDeadRun: a scheduler that died mid-run leaves its lock. While
// the lock holds nothing else starts the job; once it has lapsed the job runs, and the dead run is recorded as
// abandoned.
func TestSchedulerTakesOverALapsedLockAndAbandonsTheDeadRun(t *testing.T) {
	r := newSchedRig(t)
	r.setAddon(true)
	ctx := context.Background()
	err := r.st.WithTx(ctx, func(q store.Querier) error {
		_, ok, err := store.ClaimJob(ctx, q, "fake", "dead", schedT0, schedT0, schedT0.Add(31*time.Minute))
		if err == nil && !ok {
			err = errors.New("the setup claim was refused")
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	s := r.scheduler("a", nil)
	r.clock.Advance(10 * time.Minute)
	runDue(s)
	r.wantCalls(0, "while the dead scheduler's lock holds")
	r.clock.Advance(22 * time.Minute)
	runDue(s)
	r.wantCalls(1, "after the lock lapsed")
	runs := r.runs()
	if len(runs) != 2 || runs[0].Result != store.JobOK || runs[1].Result != store.JobAbandoned || runs[1].RunBy != "dead" {
		t.Fatalf("runs = %+v, want the new run ok and the dead one abandoned", runs)
	}
}

// TestSchedulerFailsARunThatTakesTooLong: a run that outlasts MaxRun has its context ended and is a failure
// whose text says so.
func TestSchedulerFailsARunThatTakesTooLong(t *testing.T) {
	r := newSchedRig(t)
	r.job.run = func(ctx context.Context, n int) error {
		<-ctx.Done()
		return ctx.Err()
	}
	s := r.scheduler("a", func(c *SchedulerConfig) { c.MaxRun = 30 * time.Millisecond })
	r.setAddon(true)
	runDue(s)
	r.clock.Advance(time.Hour)
	runDue(s)
	row := r.jobRow()
	if row.LastResult != store.JobError || row.Failures != 1 || !strings.Contains(row.LastError, "took longer") {
		t.Fatalf("row = %+v, want a failure that says the run took too long", row)
	}
}

// TestSchedulerTurnsAPanicIntoAFailure: a job that panics fails its run, and the scheduler goes on.
func TestSchedulerTurnsAPanicIntoAFailure(t *testing.T) {
	r := newSchedRig(t)
	r.job.run = func(ctx context.Context, n int) error { panic("kaboom") }
	s := r.scheduler("a", nil)
	r.setAddon(true)
	runDue(s)
	r.clock.Advance(time.Hour)
	runDue(s)
	row := r.jobRow()
	if row.LastResult != store.JobError || !strings.Contains(row.LastError, "panicked") || row.LockedBy != "" {
		t.Fatalf("row = %+v, want a failed, unlocked run", row)
	}
}

// TestSchedulerStoresARedactedShortErrorText: the failure text that is stored has an API key removed and is cut
// to a fixed length, so neither a key in a provider's message nor a long body is kept.
func TestSchedulerStoresARedactedShortErrorText(t *testing.T) {
	key := auth.KeyPrefix + "abcdefghijklmnopqrstuvwxyz0123456789"
	for name, text := range map[string]string{
		"a key":     "provider said no to " + key,
		"too long":  strings.Repeat("x", 5000),
		"multibyte": strings.Repeat("é", 2000),
	} {
		t.Run(name, func(t *testing.T) {
			r := newSchedRig(t)
			r.job.run = func(ctx context.Context, n int) error { return errors.New(text) }
			s := r.scheduler("a", nil)
			r.setAddon(true)
			runDue(s)
			r.clock.Advance(time.Hour)
			runDue(s)
			got := r.jobRow().LastError
			if strings.Contains(got, key) || len(got) > maxJobError+3 || got == "" {
				t.Fatalf("stored error text = %q (%d bytes)", got, len(got))
			}
			if name == "a key" && !strings.Contains(got, "<redacted>") {
				t.Errorf("stored error text = %q, want the key marked as removed", got)
			}
			if runs := r.runs(); len(runs) != 1 || runs[0].Error != got {
				t.Errorf("the run row's error differs from the job's: %+v", runs)
			}
		})
	}
}

// TestBuiltinJobsAreDeclaredButNotBound: the production registry holds one job, the AI review's, and it has no
// Run until the server binds it, so a scheduler over the bare registry starts nothing.
func TestBuiltinJobsAreDeclaredButNotBound(t *testing.T) {
	jobs := 0
	for _, a := range addons.Builtin().All() {
		if a.Job == nil {
			continue
		}
		jobs++
		if a.Key != addons.AIReviewKey || a.Job.Run != nil {
			t.Errorf("the production registry holds a job that is not the AI review's, or is already bound: %s", a.Key)
		}
	}
	if jobs != 1 {
		t.Errorf("the production registry declares %d jobs, want 1", jobs)
	}
}
