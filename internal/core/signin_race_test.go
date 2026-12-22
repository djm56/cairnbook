package core

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/store"
)

// waitFor polls cond for up to five seconds and fails the test if it never holds.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

// txEvents returns the transaction events of a trace, in order.
func txEvents(events []string) []string {
	var out []string
	for _, e := range events {
		if strings.HasPrefix(e, "tx-") {
			out = append(out, e)
		}
	}
	return out
}

// TestSessionTransactionDecides runs DESIGN §5.6.4 step 7's race through the test hook: a
// reset, a password change, a disable, or a write of the lock or the hold commits between
// the verification and the session transaction. Each gives that sign-in no session, for a
// normal and for a one-time password, consumes nothing, leaves a new one-time password
// unconsumed, adds nothing to run_failed_count, and still writes the failure in a separate
// transaction.
func TestSessionTransactionDecides(t *testing.T) {
	newOTP := "ZYXWVUTSRQPNMKJHGFED"
	type hook func(r *siRig, id int64)
	reset := func(r *siRig, id int64) {
		exp := r.clk.now().Add(24 * time.Hour)
		r.tx(func(q store.Querier) error {
			ok, err := store.SetUserPassword(context.Background(), q, id, store.UserPasswordSet{
				PasswordHash: siHash(r.t, newOTP, siParams), HashMemoryKiB: siParams.MemoryKiB,
				HashIterations: siParams.Iterations, HashParallelism: siParams.Parallelism,
				MustChange: true, TempExpiresAt: &exp, ClearLockout: true, At: r.clk.now(),
			})
			if err != nil || !ok {
				r.t.Errorf("reset in the hook: %v %v", ok, err)
			}
			return nil
		})
	}
	change := func(r *siRig, id int64) {
		r.tx(func(q store.Querier) error {
			_, err := store.SetUserPassword(context.Background(), q, id, store.UserPasswordSet{
				PasswordHash: siHash(r.t, "a changed password 42", siParams), HashMemoryKiB: siParams.MemoryKiB,
				HashIterations: siParams.Iterations, HashParallelism: siParams.Parallelism, At: r.clk.now(),
			})
			return err
		})
	}
	disable := func(r *siRig, id int64) {
		r.tx(func(q store.Querier) error { return store.DisableUser(context.Background(), q, id, r.clk.now()) })
	}
	lock := func(r *siRig, id int64) {
		until := r.clk.now().Add(10 * time.Minute)
		r.setLock(id, store.UserLockState{FailedCount: 5, LockedUntil: &until})
	}
	hold := func(r *siRig, id int64) {
		at := r.clk.now()
		r.setLock(id, store.UserLockState{RunFailedCount: 100, HeldAt: &at})
	}

	for _, c := range []struct {
		name                string
		otp                 bool
		hook                hook
		outcome             string
		wantFailed, wantRun int
	}{
		{"reset, normal password", false, reset, "wrong", 1, 0},
		{"password change, normal password", false, change, "wrong", 1, 0},
		{"disable, normal password", false, disable, "wrong", 1, 0},
		{"lock written, normal password", false, lock, "locked", 5, 0},
		{"hold written, normal password", false, hold, "held", 0, 100},
		{"reset, one-time password", true, reset, "wrong", 1, 0},
		{"password change, one-time password", true, change, "wrong", 1, 0},
		{"disable, one-time password", true, disable, "wrong", 1, 0},
		{"lock written, one-time password", true, lock, "locked", 5, 0},
		{"hold written, one-time password", true, hold, "held", 0, 100},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newSiRig(t, 0)
			var id int64
			typed := siPassword
			if c.otp {
				exp := siT0.Add(24 * time.Hour)
				id = r.addUserWith("ana", "operator", otpCanonical, siParams, &exp)
				typed = otpTyped
			} else {
				id = r.addUser("ana", "operator")
			}
			called := 0
			r.a.afterVerify = func() { called++; c.hook(r, id) }
			r.tr.take()
			_, err := r.signInFresh("ana", typed)
			wantRefused(t, err, c.name)
			if called != 1 {
				t.Fatalf("the hook ran %d times, want 1", called)
			}
			if r.sessions(id) != 0 || len(r.events("signin.success")) != 0 {
				t.Error("a session or a success event was made")
			}
			u := r.user(id)
			if c.otp && c.name != "reset, one-time password" && u.TempConsumedAt != nil {
				t.Error("the one-time password was consumed by a refused sign-in")
			}
			if u.FailedCount != c.wantFailed || u.RunFailedCount != c.wantRun {
				t.Errorf("failed %d, run %d; want %d, %d (a refusal at the session transaction adds nothing to the run)",
					u.FailedCount, u.RunFailedCount, c.wantFailed, c.wantRun)
			}
			fails := r.events("signin.failure")
			if len(fails) != 1 || fails[0].Target.Int64 != id || fails[0].Detail != `{"outcome":"`+c.outcome+`"}` {
				t.Errorf("failure events = %+v, want one with outcome %q", fails, c.outcome)
			}
			// The session transaction was rolled back and the failure written in a new one.
			if got := txEvents(r.tr.take()); !slices.Equal(got, []string{"tx-begin", "tx-end", "tx-begin", "tx-end"}) {
				t.Errorf("transactions = %v, want the session transaction and then the failure's own", got)
			}
			if c.name == "reset, one-time password" {
				// The new one-time password is unconsumed, so it signs in, once.
				if u.TempConsumedAt != nil || u.TempExpiresAt == nil {
					t.Fatalf("the new one-time password: consumed %v, expires %v", u.TempConsumedAt, u.TempExpiresAt)
				}
				r.a.afterVerify = nil
				if _, err := r.signInFresh("ana", "zyxwv-utsrq pnmkj-hgfed"); err != nil {
					t.Errorf("the new one-time password after the race: %v", err)
				}
				// ... and only once: that sign-in consumed it (CONTRACT §9 item 87).
				_, err := r.signInFresh("ana", "zyxwv-utsrq pnmkj-hgfed")
				wantRefused(t, err, "a second sign-in with the new one-time password")
			}
		})
	}
}

// TestGateLetsOneAttemptPassALocksExpiry: requests for one name sent together at a lock's
// expiry make one real guess. The first, held inside its verification, fails and locks the
// account again; the four behind it find it locked, even with the right password.
func TestGateLetsOneAttemptPassALocksExpiry(t *testing.T) {
	r := newSiRig(t, 0)
	id := r.addUser("ana", "operator")
	last, until := siT0, siT0.Add(30*time.Second)
	r.setLock(id, store.UserLockState{FailedCount: 5, LastFailedAt: &last, LockedUntil: &until, RunFailedCount: 5})
	r.clk.advance(31 * time.Second)

	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	r.tr.onEvent = func(ev string) {
		if ev == "hash:verify" {
			once.Do(func() { close(entered); <-release })
		}
	}
	results := make(chan error, 5)
	go func() { _, err := r.signInFresh("ana", "wrong password!!"); results <- err }()
	<-entered
	for i := 0; i < 4; i++ {
		go func() { _, err := r.signInFresh("ana", siPassword); results <- err }()
	}
	waitFor(t, "four waiters", func() bool { return r.a.adm.waitingNow() == 4 })
	close(release)
	for i := 0; i < 5; i++ {
		wantRefused(t, <-results, "request at the expiry")
	}
	if v, d := r.tr.count("hash:verify"), r.tr.count("hash:dummy"); v != 1 || d != 4 {
		t.Errorf("real verifications %d and dummy %d; want exactly one real guess and four dummies", v, d)
	}
	u := r.user(id)
	if u.FailedCount != 6 || u.RunFailedCount != 6 || u.LockedUntil == nil || u.LockedUntil.Sub(r.clk.now()) != time.Minute {
		t.Errorf("after the burst: failed %d, run %d, locked until %v", u.FailedCount, u.RunFailedCount, u.LockedUntil)
	}
}

// TestFifthWaiterForOneGateIsBusy: a fifth request for one gate is ErrSignInBusy, and an
// unknown name and a malformed one wait exactly as a known one does, so the wait tells
// nothing about the name. The busy request keeps its per-address slot as a failure.
func TestFifthWaiterForOneGateIsBusy(t *testing.T) {
	for _, name := range []string{"ana", "ghost", "not a name!"} {
		t.Run(name, func(t *testing.T) {
			r := newSiRig(t, 0)
			r.addUser("ana", "operator")
			entered, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			r.tr.onEvent = func(ev string) {
				if ev == "slot" {
					once.Do(func() { close(entered); <-release })
				}
			}
			results := make(chan error, 5)
			go func() { _, err := r.signInFresh(name, "wrong password!!"); results <- err }()
			<-entered
			for i := 0; i < 4; i++ {
				go func() { _, err := r.signInFresh(name, "wrong password!!"); results <- err }()
			}
			waitFor(t, "four waiters", func() bool { return r.a.adm.waitingNow() == 4 })
			_, err := r.signIn(name, "wrong password!!", "192.0.2.200")
			if !errors.Is(err, ErrSignInBusy) {
				t.Fatalf("the fifth waiter: err = %v, want ErrSignInBusy", err)
			}
			r.a.thr.mu.Lock()
			e := r.a.thr.entries["v4:192.0.2.200"]
			kept := e != nil && len(e.slots) == 1
			r.a.thr.mu.Unlock()
			if !kept {
				t.Error("the busy request did not keep its per-address slot as a failure")
			}
			close(release)
			for i := 0; i < 5; i++ {
				wantRefused(t, <-results, "queued request")
			}
		})
	}
}

// TestThirtyThirdWaiterIsBusy: at most 32 requests wait, for a gate or a slot taken
// together. With one slot held, 32 requests on 32 different gates wait for it and the 33rd is
// ErrSignInBusy.
func TestThirtyThirdWaiterIsBusy(t *testing.T) {
	r := newSiRig(t, 1)
	// 34 names that select 34 different gates, so only the global limit is in play.
	var names []string
	seen := map[int]bool{}
	for i := 0; len(names) < 34; i++ {
		n := "user" + itoa(i)
		if g := r.a.adm.gateIndex(n); !seen[g] {
			seen[g] = true
			names = append(names, n)
		}
	}
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	r.tr.onEvent = func(ev string) {
		if ev == "slot" {
			once.Do(func() { close(entered); <-release })
		}
	}
	results := make(chan error, 33)
	go func() { _, err := r.signInFresh(names[0], "wrong password!!"); results <- err }()
	<-entered
	for _, n := range names[1:33] {
		go func() { _, err := r.signInFresh(n, "wrong password!!"); results <- err }()
	}
	waitFor(t, "32 waiters", func() bool { return r.a.adm.waitingNow() == 32 })
	if _, err := r.signInFresh(names[33], "wrong password!!"); !errors.Is(err, ErrSignInBusy) {
		t.Fatalf("the 33rd waiter: err = %v, want ErrSignInBusy", err)
	}
	close(release)
	for i := 0; i < 33; i++ {
		wantRefused(t, <-results, "queued request")
	}
}

// TestHashesRunAtMostSlotsAtOnce: with two slots, eight sign-ins at once never run more than
// two hashes at the same time.
func TestHashesRunAtMostSlotsAtOnce(t *testing.T) {
	r := newSiRig(t, 2)
	var cur, peak atomic.Int32
	r.tr.onEvent = func(ev string) {
		switch ev {
		case "slot":
			c := cur.Add(1)
			for {
				p := peak.Load()
				if c <= p || peak.CompareAndSwap(p, c) {
					break
				}
			}
		case "hash:dummy":
			time.Sleep(5 * time.Millisecond) // so that two slots overlap in time
		case "slot-done":
			cur.Add(-1)
		}
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = r.signInFresh("user"+itoa(i), "wrong password!!")
		}()
	}
	wg.Wait()
	if got := peak.Load(); got != 2 {
		t.Errorf("at most %d hashes at once, want exactly the 2 slots", got)
	}
}

// TestLockOrder checks the one global order (DESIGN §5.6.2): gate, then hash slot, then the
// database write transaction. Every hash (the verification, the follow-up dummy, the re-hash)
// falls inside the slot, the slot is given back before any transaction opens, and the gate
// is held until the outcome is committed.
func TestLockOrder(t *testing.T) {
	r := newSiRig(t, 0)
	r.addUser("ana", "operator")
	r.addUserWith("old", "operator", siPassword, siOldParams, nil)
	r.addUser("dis", "operator")

	disableOnce := func() {
		r.a.afterVerify = func() {
			r.a.afterVerify = nil
			id, err := store.GetUserByName(context.Background(), r.st, "dis")
			if err != nil {
				t.Error(err)
			}
			r.tx(func(q store.Querier) error { return store.DisableUser(context.Background(), q, id.ID, r.clk.now()) })
		}
	}
	for _, c := range []struct {
		name, user, pw string
		before         func()
		want           []string
	}{
		{"a good sign-in", "ana", siPassword, nil,
			[]string{"gate", "slot", "hash:verify", "slot-done", "tx-begin", "tx-end", "gate-release"}},
		{"a wrong password", "ana", "wrong password!!", nil,
			[]string{"gate", "slot", "hash:verify", "slot-done", "tx-begin", "tx-end", "gate-release"}},
		{"an unknown name", "nobody", "wrong password!!", nil,
			[]string{"gate", "slot", "hash:dummy", "slot-done", "tx-begin", "tx-end", "gate-release"}},
		{"a failed sign-in with a stale hash", "old", "wrong password!!", nil,
			[]string{"gate", "slot", "hash:verify", "hash:dummy", "slot-done", "tx-begin", "tx-end", "gate-release"}},
		{"a good sign-in with a stale hash", "old", siPassword, nil,
			[]string{"gate", "slot", "hash:verify", "hash:rehash", "slot-done", "tx-begin", "tx-end", "gate-release"}},
		{"a refusal at the session transaction", "dis", siPassword, disableOnce,
			[]string{"gate", "slot", "hash:verify", "slot-done", "tx-begin", "tx-end", "tx-begin", "tx-end", "gate-release"}},
	} {
		if c.before != nil {
			c.before()
		}
		r.tr.take()
		_, _ = r.signInFresh(c.user, c.pw)
		if got := r.tr.take(); !slices.Equal(got, c.want) {
			t.Errorf("%s: order %v, want %v", c.name, got, c.want)
		}
	}
}
