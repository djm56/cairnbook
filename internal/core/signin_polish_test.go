package core

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/auth"
	"github.com/djm56/cairnbook/internal/store"
)

// TestCancelledRequestStillWritesTheFailure: a client that disconnects after its password was
// verified cancels the request's context, and the failure is still written in full: the
// account's counters move, the signin.failure row is there, and the answer is the one refusal,
// not a store error. A good sign-in whose client is gone after the verification still gets its
// session, since the work was done.
func TestCancelledRequestStillWritesTheFailure(t *testing.T) {
	r := newSiRig(t, 0)
	id := r.addUser("ana", "operator")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// "slot-done" is the last step of the hash phase: the verification has run, no transaction
	// has opened, and the client goes away here.
	r.tr.onEvent = func(ev string) {
		if ev == "slot-done" {
			cancel()
		}
	}
	_, err := r.l.UserSignIn(ctx, UserSignInRequest{Username: "ana", Password: "wrong password!!", RemoteAddr: r.freshAddr()})
	wantRefused(t, err, "a wrong password whose client went away")
	if u := r.user(id); u.FailedCount != 1 || u.RunFailedCount != 1 {
		t.Errorf("counters %d/%d, want 1/1: a cancelled request erased its failure", u.FailedCount, u.RunFailedCount)
	}
	if rows := r.events("signin.failure"); len(rows) != 1 || rows[0].Target.Int64 != id {
		t.Errorf("signin.failure rows = %+v, want one against the account", rows)
	}

	// An unknown name is recorded the same way.
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	r.tr.onEvent = func(ev string) {
		if ev == "slot-done" {
			cancel2()
		}
	}
	_, err = r.l.UserSignIn(ctx2, UserSignInRequest{Username: "nobody", Password: "wrong password!!", RemoteAddr: r.freshAddr()})
	wantRefused(t, err, "an unknown name whose client went away")
	if rows := r.events("signin.failure"); len(rows) != 2 {
		t.Errorf("signin.failure rows = %d, want 2", len(rows))
	}

	// A good sign-in: the client goes away between the verification and the session.
	r.tr.onEvent = nil
	ctx3, cancel3 := context.WithCancel(context.Background())
	defer cancel3()
	r.a.afterVerify = cancel3
	res, err := r.l.UserSignIn(ctx3, UserSignInRequest{Username: "ana", Password: siPassword, RemoteAddr: r.freshAddr()})
	r.a.afterVerify = nil
	if err != nil || res == nil {
		t.Fatalf("a good sign-in whose client went away: %v", err)
	}
	if r.sessions(id) != 1 || len(r.events("signin.success")) != 1 {
		t.Errorf("sessions %d, success rows %d; want 1 and 1", r.sessions(id), len(r.events("signin.success")))
	}
}

// fillTable reserves one slot at each of n distinct IPv4 addresses at now.
func fillTable(t *testing.T, th *throttle, from, n int, now time.Time) {
	t.Helper()
	for i := from; i < from+n; i++ {
		addr := "10." + strconv.Itoa(i/65536) + "." + strconv.Itoa(i/256%256) + "." + strconv.Itoa(i%256)
		if _, err := th.reserve(addr, now); err != nil {
			t.Fatalf("entry %d: %v", i, err)
		}
	}
}

// TestFullTableRefusalDoesNotScan: with the table full of live entries, a refusal of a new
// address is answered from the tracked expiry and makes no pass over the table, however many
// come. A scan happens only once an entry can have expired, and then once: the next refusals
// are cheap again, with an exact Retry-After.
func TestFullTableRefusalDoesNotScan(t *testing.T) {
	th := newThrottle()
	// Half the table fails at T0 and half ten minutes later.
	fillTable(t, th, 0, throttleMaxEntries/2, siT0)
	fillTable(t, th, throttleMaxEntries/2, throttleMaxEntries/2, siT0.Add(10*time.Minute))
	if th.purges != 0 {
		t.Fatalf("filling the table made %d scans, want none", th.purges)
	}

	// No entry can have expired before T0+15m: a thousand refusals, no scan.
	now := siT0.Add(14 * time.Minute)
	for i := 0; i < 1000; i++ {
		_, err := th.reserve("192.0.2."+strconv.Itoa(i%250), now)
		wantThrottled(t, err, "a new address with the table full")
	}
	if th.purges != 0 {
		t.Errorf("1000 refusals made %d scans, want none", th.purges)
	}

	// At T0+16m the first half has expired: one scan removes it and the new address is let in.
	now = siT0.Add(16 * time.Minute)
	if _, err := th.reserve("192.0.2.1", now); err != nil {
		t.Fatalf("after the first half expired: %v", err)
	}
	if th.purges != 1 || th.size() != throttleMaxEntries/2+1 {
		t.Fatalf("scans %d, entries %d; want 1 and %d", th.purges, th.size(), throttleMaxEntries/2+1)
	}

	// Full again, with every entry live: the refusals scan nothing, and the Retry-After is the
	// exact time to the first expiry (the second half, T0+10m, leaves at T0+25m).
	fillTable(t, th, 20000, throttleMaxEntries/2-1, now)
	now = siT0.Add(17 * time.Minute)
	for i := 0; i < 1000; i++ {
		_, err := th.reserve("198.51.100."+strconv.Itoa(i%250), now)
		var te *ThrottledError
		if !errors.As(err, &te) || te.RetryAfter != 8*time.Minute {
			t.Fatalf("refusal %d: %v, want a Retry-After of 8m", i, err)
		}
	}
	if th.purges != 1 {
		t.Errorf("scans = %d after the second set of refusals, want still 1", th.purges)
	}
	// An address already in the table is unaffected.
	if _, err := th.reserve("10.0.78.40", now); err != nil {
		t.Errorf("an address already in the table: %v", err)
	}
}

// summaryRig is a rig with the summary timer driven by the test: tick sends a tick and returns
// once the timer has finished the one before it.
type summaryRig struct {
	*siRig
	tickc chan time.Time
	stop  func()
}

// newSummaryRig starts the summary timer on a rig, on a channel the test controls.
func newSummaryRig(t *testing.T) *summaryRig {
	t.Helper()
	r := newSiRig(t, 0)
	sr := &summaryRig{siRig: r, tickc: make(chan time.Time)}
	r.a.summaryTicker = func() (<-chan time.Time, func()) { return sr.tickc, func() {} }
	var errs []error
	stop, err := r.l.StartSignIn(func(err error) { errs = append(errs, err) })
	if err != nil {
		t.Fatal(err)
	}
	sr.stop = stop
	t.Cleanup(func() {
		stop()
		if len(errs) > 0 {
			t.Errorf("the summary timer reported %v", errs)
		}
	})
	return sr
}

// tick wakes the timer and waits until it has finished: the channel is unbuffered, so the
// second send is taken only once the first tick's work is done.
func (sr *summaryRig) tick() {
	sr.tickc <- sr.clk.now()
	sr.tickc <- sr.clk.now()
}

// overflowUnknown makes n failures of unknown names in the minute of the clock: the first 10
// are written and the rest are left out.
func (sr *summaryRig) overflowUnknown(t *testing.T, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		_, err := sr.signInFresh("ghost"+strconv.Itoa(i), "wrong password!!")
		wantRefused(t, err, "unknown")
	}
}

// TestSuppressedSummaryIsWrittenWhenTheMinuteEnds: with no sign-in after the overflow, the
// timer writes the summary as the minute ends, once, and not before.
func TestSuppressedSummaryIsWrittenWhenTheMinuteEnds(t *testing.T) {
	sr := newSummaryRig(t)
	sr.overflowUnknown(t, 12)

	sr.clk.advance(30 * time.Second)
	sr.tick()
	if got := summaries(t, sr.siRig); len(got) != 0 {
		t.Fatalf("a summary was written inside the minute: %+v", got)
	}

	sr.clk.advance(30 * time.Second) // 09:01:00, the minute has ended
	sr.tick()
	got := summaries(t, sr.siRig)
	if len(got) != 1 || got[0].Kind != kindUnknown || got[0].Suppressed != 2 || got[0].Minute != "2026-12-18T09:00:00Z" {
		t.Fatalf("summaries = %+v, want one for unknown, 2 suppressed, minute 09:00", got)
	}
	sr.tick()
	sr.stop()
	if got := summaries(t, sr.siRig); len(got) != 1 {
		t.Errorf("summaries = %d after more ticks and a stop, want the one", len(got))
	}
}

// TestSuppressedSummarySurvivesARolledBackWrite: a transaction that rolls back leaves the
// counts as they were. A failure row it counted as written is not counted, and a summary it
// wrote is not lost: the next attempt writes it, with every count.
func TestSuppressedSummarySurvivesARolledBackWrite(t *testing.T) {
	r := newSiRig(t, 0)
	for i := 0; i < 12; i++ {
		_, err := r.signInFresh("ghost"+strconv.Itoa(i), "wrong password!!")
		wantRefused(t, err, "unknown")
	}
	b := &r.a.budget
	boom := errors.New("boom")

	// A failure row admitted in a transaction that then rolls back is not counted.
	err := b.run(context.Background(), r.st, func(q store.Querier, bt *budgetTx) error {
		if _, err := bt.admit(context.Background(), q, r.clk.now(), kindUnknown, 0); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("run: %v", err)
	}
	if b.unknownWritten != 10 || b.unknownSuppressed != 2 {
		t.Errorf("after a rolled-back admit: written %d, suppressed %d; want 10 and 2", b.unknownWritten, b.unknownSuppressed)
	}

	// A summary written in a transaction that rolls back is written, and its counts kept.
	r.clk.advance(time.Minute)
	err = b.run(context.Background(), r.st, func(q store.Querier, bt *budgetTx) error {
		if err := bt.roll(context.Background(), q, r.clk.now()); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("run: %v", err)
	}
	if got := summaries(t, r); len(got) != 0 {
		t.Fatalf("a rolled-back summary is in the table: %+v", got)
	}
	if !b.due(r.clk.now(), false) || b.unknownSuppressed != 2 {
		t.Fatalf("the counts were cleared by a rolled-back write: suppressed %d", b.unknownSuppressed)
	}
	if err := r.a.flushSummaries(false); err != nil {
		t.Fatal(err)
	}
	if got := summaries(t, r); len(got) != 1 || got[0].Suppressed != 2 {
		t.Errorf("summaries after the next attempt = %+v, want one with 2 suppressed", got)
	}
	if b.due(r.clk.now(), false) {
		t.Error("the summary is still due after it was written")
	}
}

// TestSuppressedSummaryIsFlushedAtShutdown: stopping the timer writes the summary of the minute
// in progress, once, so a clean stop loses no counts.
func TestSuppressedSummaryIsFlushedAtShutdown(t *testing.T) {
	sr := newSummaryRig(t)
	sr.overflowUnknown(t, 13)
	sr.clk.advance(20 * time.Second) // still inside the minute
	if got := summaries(t, sr.siRig); len(got) != 0 {
		t.Fatalf("a summary before the stop: %+v", got)
	}
	sr.stop()
	got := summaries(t, sr.siRig)
	if len(got) != 1 || got[0].Suppressed != 3 || got[0].Minute != "2026-12-18T09:00:00Z" {
		t.Fatalf("summaries after the stop = %+v, want one with 3 suppressed for 09:00", got)
	}
	sr.stop()
	if got := summaries(t, sr.siRig); len(got) != 1 {
		t.Errorf("a second stop wrote %d summaries in all, want 1", len(got))
	}
}

// The timing test (DESIGN §5.6.4, CONTRACT item 85, PLAN row B): every refusal costs the same
// time within noise, and a refusal that checks no password is no quicker than one that does.
// The hash counts of the other tests say the work is the same; this one says the time is.
var (
	// timingParams make a verification take tens of milliseconds, so it dominates the rest of
	// a refusal (a few reads and one small write) and a refusal that skipped it would show.
	timingParams = auth.HashParams{MemoryKiB: 16384, Iterations: 1, Parallelism: 1}
	// timingOldParams are lower, so a hash made under them is stale.
	timingOldParams = auth.HashParams{MemoryKiB: 8192, Iterations: 1, Parallelism: 1}
)

const (
	// timingRounds is how many times each case is timed. The cases are interleaved, round by
	// round and in a rotating order, so a slow stretch of the machine falls on all of them.
	timingRounds = 11
	// timingLow and timingHigh bound a case's median as a multiple of the wrong password's
	// median. A refusal that skipped its hash is a fraction of it, far under timingLow; the
	// margin is generous because a busy runner moves a median, and this is a coarse check.
	timingLow, timingHigh = 0.5, 2.0
)

// median returns the middle of ds, the mean of the two middle values for an even count.
func median(ds []time.Duration) time.Duration {
	s := append([]time.Duration(nil), ds...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	if n := len(s); n%2 == 0 {
		return (s[n/2-1] + s[n/2]) / 2
	}
	return s[len(s)/2]
}

// TestRefusalsTakeTheSameTime times each kind of refusal over many runs and compares the
// medians: wrong password, unknown name, a malformed name, locked, held, disabled, and an
// expired one-time password must all be within timingLow and timingHigh of the wrong password's
// median, and a stale hash that fails must be no quicker than an unknown name. It is skipped
// with -short; CI's `make test` (go test -race ./...) does not use -short, so it runs there.
func TestRefusalsTakeTheSameTime(t *testing.T) {
	if testing.Short() {
		t.Skip("timing test: skipped with -short")
	}
	r := newSiRigParams(t, 0, timingParams)
	noLock := store.UserLockState{}
	until := siT0.Add(24 * time.Hour)
	heldAt := siT0
	past := siT0.Add(-time.Hour)

	wrongID := r.addUserWith("wrg", "operator", siPassword, timingParams, nil)
	lckID := r.addUserWith("lck", "operator", siPassword, timingParams, nil)
	r.setLock(lckID, store.UserLockState{FailedCount: 5, LockedUntil: &until})
	hldID := r.addUserWith("hld", "operator", siPassword, timingParams, nil)
	r.setLock(hldID, store.UserLockState{RunFailedCount: 100, HeldAt: &heldAt})
	disID := r.addUserWith("dis", "operator", siPassword, timingParams, nil)
	r.tx(func(q store.Querier) error { return store.DisableUser(context.Background(), q, disID, siT0) })
	r.addUserWith("exp", "operator", otpCanonical, timingParams, &past)
	oldID := r.addUserWith("old", "operator", siPassword, timingOldParams, nil)

	// reset puts back the lock state a failure moved, so the case runs the same way each round.
	reset := func(id int64) func() { return func() { r.setLock(id, noLock) } }
	cases := []struct {
		name, user, pw string
		reset          func()
	}{
		{"wrong password", "wrg", "wrong password!!", reset(wrongID)},
		{"unknown name", "nobody", "wrong password!!", nil},
		{"malformed name", "a!", "wrong password!!", nil},
		{"locked", "lck", siPassword, nil},
		{"held", "hld", siPassword, nil},
		{"disabled", "dis", siPassword, reset(disID)},
		{"expired one-time password", "exp", otpTyped, nil},
		{"wrong password, stale hash", "old", "wrong password!!", reset(oldID)},
	}
	times := make([][]time.Duration, len(cases))
	run := func(i int, record bool) {
		c := cases[i]
		if c.reset != nil {
			c.reset()
		}
		addr := r.freshAddr()
		start := time.Now()
		_, err := r.signIn(c.user, c.pw, addr)
		d := time.Since(start)
		wantRefused(t, err, c.name)
		if record {
			times[i] = append(times[i], d)
		}
	}
	for i := range cases { // one untimed pass: the dummy hash, the allocator, the caches
		run(i, false)
	}
	began := time.Now()
	for round := 0; round < timingRounds; round++ {
		for k := range cases {
			run((k+round)%len(cases), true)
		}
	}
	t.Logf("%d rounds of %d cases took %v", timingRounds, len(cases), time.Since(began).Round(time.Millisecond))

	ref := median(times[0])
	for i, c := range cases {
		m := median(times[i])
		ratio := float64(m) / float64(ref)
		t.Logf("%-28s median %v (%.2f of the wrong password's)", c.name, m.Round(time.Microsecond), ratio)
		if i == len(cases)-1 {
			continue // the stale hash does more work than the others by design; checked below
		}
		if ratio < timingLow || ratio > timingHigh {
			t.Errorf("%s: median %v is %.2f times the wrong password's %v, want %.1f to %.1f", c.name, m, ratio, ref, timingLow, timingHigh)
		}
	}
	// The stale case checks the old hash and then makes a dummy at the current cost: it may be
	// slower than an unknown name, never quicker.
	unknown, stale := median(times[1]), median(times[len(cases)-1])
	if float64(stale) < 0.7*float64(unknown) {
		t.Errorf("a stale hash that fails took %v, quicker than an unknown name's %v", stale, unknown)
	}
}
