package core

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/auth"
	"github.com/djm56/cairnbook/internal/store"
)

// otpCanonical is a one-time password in its canonical form: 20 symbols of the alphabet.
const otpCanonical = "ABCDEFGHJKMNPQRSTUVW"

// otpTyped is otpCanonical as a person might type it: lower case, grouped, with a space.
const otpTyped = "abcde-fghjk mnpqr-stuvw"

// TestSignInRightAndWrongPassword is the basic pair: a wrong password is the one refusal and
// leaves no session; the right password, typed with the name in another case, makes a session
// that lives 12 hours, clears the counters and writes signin.success.
func TestSignInRightAndWrongPassword(t *testing.T) {
	r := newSiRig(t, 0)
	id := r.addUser("Ana", "operator")

	_, err := r.signInFresh("ana", "wrong password!!")
	wantRefused(t, err, "wrong password")
	u := r.user(id)
	if u.FailedCount != 1 || u.RunFailedCount != 1 || r.sessions(id) != 0 {
		t.Fatalf("after a wrong password: failed %d, run %d, sessions %d; want 1, 1, 0", u.FailedCount, u.RunFailedCount, r.sessions(id))
	}

	res, err := r.signInFresh("ANA", siPassword)
	if err != nil {
		t.Fatalf("the right password: %v", err)
	}
	if res.User.ID != id || res.User.Username != "Ana" || res.User.Role != "operator" || res.User.MustChange {
		t.Errorf("signed-in user = %+v", res.User)
	}
	if res.Token == "" || !res.ExpiresAt.Equal(siT0.Add(12*time.Hour)) {
		t.Errorf("token %q, expires %v; want a token and %v", res.Token, res.ExpiresAt, siT0.Add(12*time.Hour))
	}
	u = r.user(id)
	if u.FailedCount != 0 || u.RunFailedCount != 0 || r.sessions(id) != 1 {
		t.Errorf("after the right password: failed %d, run %d, sessions %d; want 0, 0, 1", u.FailedCount, u.RunFailedCount, r.sessions(id))
	}
	ok := r.events("signin.success")
	if len(ok) != 1 || ok[0].Actor != "user" || ok[0].Target.Int64 != id || ok[0].Detail != "{}" {
		t.Errorf("signin.success events = %+v", ok)
	}
	bad := r.events("signin.failure")
	if len(bad) != 1 || bad[0].Target.Int64 != id || bad[0].Detail != `{"outcome":"wrong"}` {
		t.Errorf("signin.failure events = %+v", bad)
	}
}

// TestUnknownAndWrongAreTheSameAndBothHash: an unknown name and a wrong password return the
// same error, and each runs one argon2id verification (CONTRACT §9 item 82).
func TestUnknownAndWrongAreTheSameAndBothHash(t *testing.T) {
	r := newSiRig(t, 0)
	r.addUser("ana", "operator")

	r.tr.take()
	_, unknown := r.signInFresh("nobody", "some password here")
	if n := r.tr.hashes(); n != 1 {
		t.Errorf("an unknown name ran %d hashes, want 1", n)
	}
	r.tr.take()
	_, wrong := r.signInFresh("ana", "some password here")
	if n := r.tr.hashes(); n != 1 {
		t.Errorf("a wrong password ran %d hashes, want 1", n)
	}
	wantRefused(t, unknown, "unknown")
	wantRefused(t, wrong, "wrong")
	if !reflect.DeepEqual(unknown, wrong) {
		t.Errorf("the two errors differ: %#v and %#v", unknown, wrong)
	}
}

// TestEveryRefusalRunsOneVerificationAtCurrentCost is the constant-work rule (DESIGN
// §5.6.2): each outcome runs one verification at the current cost or more. A stale hash that
// fails is followed by a dummy verification, and one that passes is followed by the re-hash.
func TestEveryRefusalRunsOneVerificationAtCurrentCost(t *testing.T) {
	r := newSiRig(t, 0)
	r.addUser("ana", "operator")
	dis := r.addUser("dis", "operator")
	r.tx(func(q store.Querier) error { return store.DisableUser(context.Background(), q, dis, siT0) })
	lck := r.addUser("lck", "operator")
	until := siT0.Add(10 * time.Minute)
	r.setLock(lck, store.UserLockState{FailedCount: 5, LockedUntil: &until})
	hld := r.addUser("hld", "operator")
	heldAt := siT0.Add(-time.Hour)
	r.setLock(hld, store.UserLockState{RunFailedCount: 100, HeldAt: &heldAt})
	past := siT0.Add(-time.Hour)
	r.addUserWith("exp", "operator", otpCanonical, siParams, &past)
	r.addUserWith("old", "operator", siPassword, siOldParams, nil)

	long := strings.Repeat("x", auth.MaxPasswordBytes+1)
	for _, c := range []struct {
		name, user, pw string
		want           []string
	}{
		{"unknown name", "nobody", siPassword, []string{"hash:dummy"}},
		{"bad shape of the name", "a!", siPassword, []string{"hash:dummy"}},
		{"empty password", "ana", "", []string{"hash:dummy"}},
		{"password over 128 bytes", "ana", long, []string{"hash:dummy"}},
		{"wrong password", "ana", "wrong password!!", []string{"hash:verify"}},
		{"right password of a disabled user", "dis", siPassword, []string{"hash:dummy"}},
		{"right password of a locked user", "lck", siPassword, []string{"hash:dummy"}},
		{"right password of a held user", "hld", siPassword, []string{"hash:dummy"}},
		{"expired one-time password", "exp", otpTyped, []string{"hash:dummy"}},
		{"wrong password, stale hash", "old", "wrong password!!", []string{"hash:verify", "hash:dummy"}},
	} {
		r.tr.take()
		_, err := r.signInFresh(c.user, c.pw)
		wantRefused(t, err, c.name)
		var got []string
		for _, e := range r.tr.take() {
			if strings.HasPrefix(e, "hash:") {
				got = append(got, e)
			}
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: hashes %v, want %v", c.name, got, c.want)
		}
	}
	r.tr.take()
	if _, err := r.signInFresh("old", siPassword); err != nil {
		t.Fatalf("right password, stale hash: %v", err)
	}
	if got := r.tr.take(); !slices.Equal(got[2:4], []string{"hash:verify", "hash:rehash"}) {
		t.Errorf("right password, stale hash: events %v, want a verification then the re-hash", got)
	}
}

// TestLockDelaySchedule checks delay(n) = 30 s x 2^(n-5) for n 5 to 9, then 15 minutes.
func TestLockDelaySchedule(t *testing.T) {
	want := map[int]time.Duration{
		1: 0, 4: 0, 5: 30 * time.Second, 6: time.Minute, 7: 2 * time.Minute, 8: 4 * time.Minute,
		9: 8 * time.Minute, 10: 15 * time.Minute, 11: 15 * time.Minute, 500: 15 * time.Minute,
	}
	for n, d := range want {
		if got := lockDelay(n); got != d {
			t.Errorf("lockDelay(%d) = %v, want %v", n, got, d)
		}
	}
}

// TestLockEngagesAndExpires uses the fake clock: the 5th failure locks for 30 seconds, a
// correct password during the lock is refused and moves nothing, the next failure after the
// lock locks for longer, and a right password signs in once the lock has passed.
func TestLockEngagesAndExpires(t *testing.T) {
	r := newSiRig(t, 0)
	id := r.addUser("ana", "operator")
	for i := 1; i <= 4; i++ {
		_, err := r.signInFresh("ana", "wrong password!!")
		wantRefused(t, err, "failure")
		if u := r.user(id); u.LockedUntil != nil || u.FailedCount != i {
			t.Fatalf("after failure %d: locked %v, failed %d", i, u.LockedUntil, u.FailedCount)
		}
	}
	_, err := r.signInFresh("ana", "wrong password!!")
	wantRefused(t, err, "fifth failure")
	u := r.user(id)
	if u.LockedUntil == nil || !u.LockedUntil.Equal(siT0.Add(30*time.Second)) || u.FailedCount != 5 {
		t.Fatalf("after the fifth failure: locked until %v, failed %d; want %v, 5", u.LockedUntil, u.FailedCount, siT0.Add(30*time.Second))
	}
	if ev := r.events("lockout.start"); len(ev) != 1 || ev[0].Detail != `{"delay_seconds":30,"failed_count":5}` || ev[0].Target.Int64 != id {
		t.Errorf("lockout.start events = %+v", ev)
	}

	// During the lock the right password is refused, and neither the count nor the end moves.
	before := r.user(id)
	r.clk.advance(10 * time.Second)
	_, err = r.signInFresh("ana", siPassword)
	wantRefused(t, err, "right password during a lock")
	after := r.user(id)
	if !reflect.DeepEqual(store.LockStateOf(before), store.LockStateOf(after)) {
		t.Errorf("a refusal during a lock moved the state: %+v -> %+v", store.LockStateOf(before), store.LockStateOf(after))
	}
	locked := r.events("signin.failure")
	if last := locked[len(locked)-1]; last.Detail != `{"outcome":"locked"}` {
		t.Errorf("the refusal during the lock was recorded as %q", last.Detail)
	}

	// The schedule goes on: a failure after the lock passes locks for a minute, then 2, 4, 8, 15.
	for i, d := range []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 15 * time.Minute, 15 * time.Minute} {
		r.clk.advance(time.Hour)
		_, err = r.signInFresh("ana", "wrong password!!")
		wantRefused(t, err, "failure after a lock")
		u = r.user(id)
		if got := u.LockedUntil.Sub(r.clk.now()); got != d || u.FailedCount != 6+i {
			t.Errorf("failure %d: lock %v, want %v", 6+i, got, d)
		}
	}

	// A right password signs in once the lock has passed, and clears the counters.
	r.clk.advance(16 * time.Minute)
	if _, err = r.signInFresh("ana", siPassword); err != nil {
		t.Fatalf("right password after the lock: %v", err)
	}
	if u = r.user(id); u.FailedCount != 0 || u.RunFailedCount != 0 || u.LockedUntil != nil {
		t.Errorf("after a good sign-in: %+v", store.LockStateOf(u))
	}
}

// TestHoldAtTheHundredthFailureInARow: 99 failed real verifications do not hold the account,
// the 100th does and writes lockout.hold, and from then on the right password is refused whatever
// the time and whatever unlock does, until a password reset.
func TestHoldAtTheHundredthFailureInARow(t *testing.T) {
	r := newSiRig(t, 0)
	id := r.addUser("ana", "operator")
	r.failMany("ana", 99)
	if u := r.user(id); u.HeldAt != nil || u.RunFailedCount != 99 {
		t.Fatalf("after 99 failures: held %v, run %d", u.HeldAt, u.RunFailedCount)
	}
	if len(r.events("lockout.hold")) != 0 {
		t.Fatal("lockout.hold was written before the 100th failure")
	}
	r.failMany("ana", 1)
	u := r.user(id)
	if u.HeldAt == nil || u.RunFailedCount != 100 {
		t.Fatalf("after 100 failures: held %v, run %d", u.HeldAt, u.RunFailedCount)
	}
	if ev := r.events("lockout.hold"); len(ev) != 1 || ev[0].Detail != `{"count":100}` || ev[0].Target.Int64 != id {
		t.Fatalf("lockout.hold events = %+v", ev)
	}

	// A correct password is refused, as a wrong one is, in the time of any failure: one hash.
	frozen := store.LockStateOf(r.user(id))
	for _, wait := range []time.Duration{0, 48 * time.Hour, 24 * 365 * time.Hour} {
		r.clk.advance(wait)
		r.tr.take()
		_, err := r.signInFresh("ana", siPassword)
		wantRefused(t, err, "right password while held")
		if n := r.tr.hashes(); n != 1 {
			t.Errorf("a held account's refusal ran %d hashes, want 1", n)
		}
		if got := store.LockStateOf(r.user(id)); !reflect.DeepEqual(got, frozen) {
			t.Errorf("a refusal while held moved the state: %+v -> %+v", frozen, got)
		}
	}
	held := r.events("signin.failure")
	if last := held[len(held)-1]; last.Detail != `{"outcome":"held"}` {
		t.Errorf("the refusal while held was recorded as %q", last.Detail)
	}

	// What unlock does (ClearUserLock) clears the timed lock and leaves the hold.
	r.tx(func(q store.Querier) error { return store.ClearUserLock(context.Background(), q, id) })
	if u = r.user(id); u.HeldAt == nil || u.RunFailedCount != 100 || u.FailedCount != 0 {
		t.Errorf("unlock changed the hold: held %v, run %d, failed %d", u.HeldAt, u.RunFailedCount, u.FailedCount)
	}
	if _, err := r.signInFresh("ana", siPassword); KindOf(err) != KindUnauthenticated {
		t.Fatalf("after unlock the right password was not refused: %v", err)
	}

	// A password reset lifts it: the new password signs in, and the old one is gone.
	fresh := "brand new password 1"
	r.tx(func(q store.Querier) error {
		ok, err := store.SetUserPassword(context.Background(), q, id, store.UserPasswordSet{
			PasswordHash: siHash(t, fresh, siParams), HashMemoryKiB: siParams.MemoryKiB,
			HashIterations: siParams.Iterations, HashParallelism: siParams.Parallelism,
			ClearLockout: true, At: r.clk.now(),
		})
		if err != nil || !ok {
			t.Fatalf("reset: %v %v", ok, err)
		}
		return nil
	})
	if _, err := r.signInFresh("ana", siPassword); KindOf(err) != KindUnauthenticated {
		t.Fatalf("the old password after a reset: %v", err)
	}
	if _, err := r.signInFresh("ana", fresh); err != nil {
		t.Fatalf("the new password after a reset: %v", err)
	}
}

// TestNinetyNineGoodNinetyNineDoesNotHold: a good sign-in resets the count in a row.
func TestNinetyNineGoodNinetyNineDoesNotHold(t *testing.T) {
	r := newSiRig(t, 0)
	id := r.addUser("ana", "operator")
	r.failMany("ana", 99)
	if _, err := r.signInFresh("ana", siPassword); err != nil {
		t.Fatal(err)
	}
	if u := r.user(id); u.RunFailedCount != 0 {
		t.Fatalf("a good sign-in left run_failed_count %d", u.RunFailedCount)
	}
	r.failMany("ana", 99)
	if u := r.user(id); u.HeldAt != nil || u.RunFailedCount != 99 {
		t.Errorf("99 + good + 99: held %v, run %d; want not held, 99", u.HeldAt, u.RunFailedCount)
	}
}

// TestTimeRestartsTheLockAndNeverTheRunCount: 24 hours without a failure restarts
// failed_count's schedule and leaves run_failed_count where it was.
func TestTimeRestartsTheLockAndNeverTheRunCount(t *testing.T) {
	r := newSiRig(t, 0)
	id := r.addUser("ana", "operator")
	for i := 0; i < 4; i++ {
		_, _ = r.signInFresh("ana", "wrong password!!")
	}
	r.clk.advance(25 * time.Hour)
	_, err := r.signInFresh("ana", "wrong password!!")
	wantRefused(t, err, "failure after 25 hours")
	u := r.user(id)
	if u.FailedCount != 1 || u.RunFailedCount != 5 || u.LockedUntil != nil {
		t.Errorf("after 25 quiet hours: failed %d, run %d, locked %v; want 1, 5, none", u.FailedCount, u.RunFailedCount, u.LockedUntil)
	}
}

// TestRefusalsWithoutAVerificationMoveNoRunCount covers the table of §5.6.4 step 6: a
// refusal made without checking the password never adds to run_failed_count; a disabled
// account's and an expired one-time password's still move failed_count; a locked or held
// account's moves neither; an unknown name touches no account.
func TestRefusalsWithoutAVerificationMoveNoRunCount(t *testing.T) {
	r := newSiRig(t, 0)
	dis := r.addUser("dis", "operator")
	r.tx(func(q store.Querier) error { return store.DisableUser(context.Background(), q, dis, siT0) })
	past := siT0.Add(-time.Hour)
	exp := r.addUserWith("exp", "operator", otpCanonical, siParams, &past)
	lck := r.addUser("lck", "operator")
	until := siT0.Add(10 * time.Minute)
	r.setLock(lck, store.UserLockState{FailedCount: 5, RunFailedCount: 5, LockedUntil: &until})
	hld := r.addUser("hld", "operator")
	heldAt := siT0.Add(-time.Hour)
	r.setLock(hld, store.UserLockState{FailedCount: 3, RunFailedCount: 100, HeldAt: &heldAt})

	for _, c := range []struct {
		name                string
		id                  int64
		user, pw            string
		wantFailed, wantRun int
		wantOutcome         string
	}{
		{"disabled", dis, "dis", siPassword, 1, 0, "wrong"},
		{"expired one-time password", exp, "exp", otpTyped, 1, 0, "expired"},
		{"locked", lck, "lck", siPassword, 5, 5, "locked"},
		{"held", hld, "hld", siPassword, 3, 100, "held"},
	} {
		_, err := r.signInFresh(c.user, c.pw)
		wantRefused(t, err, c.name)
		u := r.user(c.id)
		if u.FailedCount != c.wantFailed || u.RunFailedCount != c.wantRun {
			t.Errorf("%s: failed %d, run %d; want %d, %d", c.name, u.FailedCount, u.RunFailedCount, c.wantFailed, c.wantRun)
		}
		var found bool
		for _, e := range r.events("signin.failure") {
			if e.Target.Int64 == c.id && e.Detail == `{"outcome":"`+c.wantOutcome+`"}` {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: no signin.failure event with outcome %q", c.name, c.wantOutcome)
		}
	}

	// An unknown name writes one event that names nobody, and no account moves.
	_, err := r.signInFresh("Nobody.Here", "a password to type")
	wantRefused(t, err, "unknown")
	last := r.events("signin.failure")
	e := last[len(last)-1]
	if e.Target.Valid || e.Detail != "{}" || e.Actor != "anonymous" {
		t.Errorf("an unknown name's event = %+v, want no target and no detail", e)
	}
}

// TestNoCleanAddressPass: a correct password from an address with no recent failures is
// refused during a lock and during a hold (question 7, answered NO).
func TestNoCleanAddressPass(t *testing.T) {
	r := newSiRig(t, 0)
	id := r.addUser("ana", "operator")
	for i := 0; i < 5; i++ {
		_, _ = r.signInFresh("ana", "wrong password!!")
	}
	_, err := r.signIn("ana", siPassword, "192.0.2.77")
	wantRefused(t, err, "clean address during a lock")
	if r.sessions(id) != 0 {
		t.Fatal("a session was made during a lock")
	}
	r.clk.advance(time.Hour)
	heldAt := r.clk.now()
	r.setLock(id, store.UserLockState{RunFailedCount: 100, HeldAt: &heldAt})
	_, err = r.signIn("ana", siPassword, "192.0.2.78")
	wantRefused(t, err, "clean address during a hold")
	if r.sessions(id) != 0 {
		t.Fatal("a session was made during a hold")
	}
}

// TestHeldLockedAndWrongLookAlike: the three answers are equal, byte for byte, and cost one
// hash each. (Wall time is not compared: one code path and one hash count is the stable form
// of "the same time".)
func TestHeldLockedAndWrongLookAlike(t *testing.T) {
	r := newSiRig(t, 0)
	r.addUser("wrg", "operator")
	lck := r.addUser("lck", "operator")
	until := siT0.Add(time.Hour)
	r.setLock(lck, store.UserLockState{FailedCount: 5, LockedUntil: &until})
	hld := r.addUser("hld", "operator")
	heldAt := siT0
	r.setLock(hld, store.UserLockState{RunFailedCount: 100, HeldAt: &heldAt})

	var errs []error
	for _, name := range []string{"wrg", "lck", "hld", "nobody"} {
		r.tr.take()
		_, err := r.signInFresh(name, "wrong password!!")
		errs = append(errs, err)
		if n := r.tr.hashes(); n != 1 {
			t.Errorf("%s ran %d hashes, want 1", name, n)
		}
	}
	for i := 1; i < len(errs); i++ {
		if !reflect.DeepEqual(errs[0], errs[i]) {
			t.Errorf("answer %d differs from the first: %#v and %#v", i, errs[i], errs[0])
		}
	}
}

// TestStaleHashIsRehashedAfterAGoodSignIn: after a good sign-in with a hash made under lower
// parameters, the stored hash and its parameter columns are the current ones, the password
// still works, and password_changed_at is untouched.
func TestStaleHashIsRehashedAfterAGoodSignIn(t *testing.T) {
	r := newSiRig(t, 0)
	id := r.addUserWith("ana", "operator", siPassword, siOldParams, nil)
	before := r.user(id)
	r.clk.advance(time.Hour)
	if _, err := r.signInFresh("ana", siPassword); err != nil {
		t.Fatal(err)
	}
	after := r.user(id)
	if after.PasswordHash == before.PasswordHash || after.HashMemoryKiB != siParams.MemoryKiB ||
		after.HashIterations != siParams.Iterations || after.HashParallelism != siParams.Parallelism {
		t.Errorf("not re-hashed: hash changed %v, params %d/%d/%d", after.PasswordHash != before.PasswordHash,
			after.HashMemoryKiB, after.HashIterations, after.HashParallelism)
	}
	if !strings.HasPrefix(after.PasswordHash, "$argon2id$v=19$m=64,t=1,p=1$") {
		t.Errorf("the new hash = %q", after.PasswordHash)
	}
	if !after.PasswordChangedAt.Equal(before.PasswordChangedAt) {
		t.Errorf("a re-hash moved password_changed_at")
	}
	if ok, p, err := auth.VerifyPassword(siPassword, after.PasswordHash); !ok || err != nil || auth.Stale(p, siParams) {
		t.Errorf("the new hash does not verify the password under the current parameters: %v %v %v", ok, p, err)
	}
	// A second sign-in finds it current: one verification and no re-hash.
	r.tr.take()
	if _, err := r.signInFresh("ana", siPassword); err != nil {
		t.Fatal(err)
	}
	if n := r.tr.hashes(); n != 1 {
		t.Errorf("a current hash ran %d hashes, want 1", n)
	}
}

// TestEachSignInMakesANewSessionAndEndsTheBrowsersOldOne: every sign-in has a new token; the
// session the browser presented is deleted, and without one both stay.
func TestEachSignInMakesANewSessionAndEndsTheBrowsersOldOne(t *testing.T) {
	r := newSiRig(t, 0)
	id := r.addUser("ana", "operator")
	first, err := r.signInFresh("ana", siPassword)
	if err != nil {
		t.Fatal(err)
	}
	second, err := r.signInFresh("ana", siPassword)
	if err != nil {
		t.Fatal(err)
	}
	if first.Token == second.Token || r.sessions(id) != 2 {
		t.Fatalf("tokens equal %v, sessions %d; want different tokens and 2 sessions", first.Token == second.Token, r.sessions(id))
	}
	third, err := r.l.UserSignIn(context.Background(), UserSignInRequest{
		Username: "ana", Password: siPassword, RemoteAddr: r.freshAddr(), PreviousToken: first.Token})
	if err != nil {
		t.Fatal(err)
	}
	if third.Token == first.Token || third.Token == second.Token {
		t.Error("a sign-in adopted an earlier token")
	}
	if r.sessions(id) != 2 {
		t.Errorf("sessions = %d, want 2 (the presented one replaced)", r.sessions(id))
	}
	var n int
	if err := r.st.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM ui_sessions WHERE token_hash = ?`, auth.HashToken(first.Token)).Scan(&n); err != nil || n != 0 {
		t.Errorf("the presented session is still there: %d %v", n, err)
	}
}

// TestOneTimePasswordSignsInOnceAndExpires: the typed value is brought to its canonical form
// for a live one-time password only; the sign-in consumes it and puts the session in the
// forced-change state; a second sign-in, and one after 24 hours, are refused without moving
// run_failed_count; a normal password is never normalised.
func TestOneTimePasswordSignsInOnceAndExpires(t *testing.T) {
	r := newSiRig(t, 0)
	exp := siT0.Add(24 * time.Hour)
	id := r.addUserWith("ana", "operator", otpCanonical, siParams, &exp)
	res, err := r.signInFresh("ana", otpTyped)
	if err != nil {
		t.Fatalf("the one-time password: %v", err)
	}
	if !res.User.MustChange {
		t.Error("a one-time password's session is not in the forced-change state")
	}
	if u := r.user(id); u.TempConsumedAt == nil {
		t.Error("the one-time password was not consumed")
	}
	_, err = r.signInFresh("ana", otpTyped)
	wantRefused(t, err, "second use")
	if u := r.user(id); u.RunFailedCount != 0 || u.FailedCount != 1 {
		t.Errorf("a used one-time password: failed %d, run %d; want 1, 0", u.FailedCount, u.RunFailedCount)
	}

	id2 := r.addUserWith("bob", "operator", otpCanonical, siParams, &exp)
	r.clk.advance(25 * time.Hour)
	_, err = r.signInFresh("bob", otpTyped)
	wantRefused(t, err, "after 24 hours")
	if u := r.user(id2); u.RunFailedCount != 0 || u.FailedCount != 1 || u.TempConsumedAt != nil {
		t.Errorf("an expired one-time password: failed %d, run %d, consumed %v", u.FailedCount, u.RunFailedCount, u.TempConsumedAt)
	}

	r.addUserWith("cyd", "operator", "Abcdefghijkl", siParams, nil)
	_, err = r.signInFresh("cyd", "abcdefghijkl")
	wantRefused(t, err, "a normal password typed in another case")
	if _, err := r.signInFresh("cyd", "Abcdefghijkl"); err != nil {
		t.Errorf("the normal password as set: %v", err)
	}
}

// TestTwoSignInsWithOneOneTimePasswordGiveOneSession: two sign-ins sent together with one
// one-time password make exactly one session (the gate runs them one after the other), and a
// sign-in that was verified when another process consumed the password, which the gate does
// not order, gets no session and writes its failure (the conditional update of §5.6.7).
func TestTwoSignInsWithOneOneTimePasswordGiveOneSession(t *testing.T) {
	r := newSiRig(t, 0)
	exp := siT0.Add(24 * time.Hour)
	id := r.addUserWith("ana", "operator", otpCanonical, siParams, &exp)
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() { _, err := r.signInFresh("ana", otpTyped); results <- err }()
	}
	var won, refused int
	for i := 0; i < 2; i++ {
		if err := <-results; err == nil {
			won++
		} else if KindOf(err) == KindUnauthenticated {
			refused++
		} else {
			t.Fatal(err)
		}
	}
	if won != 1 || refused != 1 || r.sessions(id) != 1 {
		t.Fatalf("won %d, refused %d, sessions %d; want 1, 1, 1", won, refused, r.sessions(id))
	}

	// The other process: another writer consumes the password between this sign-in's
	// verification and its session transaction.
	id2 := r.addUserWith("bob", "operator", otpCanonical, siParams, &exp)
	r.a.afterVerify = func() {
		r.a.afterVerify = nil
		u := r.user(id2)
		r.tx(func(q store.Querier) error {
			return store.CreateUserSession(context.Background(), q, store.UserSessionAttempt{
				UserID: id2, VerifiedHash: u.PasswordHash, Now: r.clk.now(),
				Session: store.UISessionNew{TokenHash: "other-process", CreatedAt: r.clk.now(),
					ExpiresAt: r.clk.now().Add(time.Hour), LastSeenAt: r.clk.now()},
			})
		})
	}
	_, err := r.signInFresh("bob", otpTyped)
	wantRefused(t, err, "a one-time password consumed between verification and session")
	if r.sessions(id2) != 1 {
		t.Errorf("sessions = %d, want only the other process's", r.sessions(id2))
	}
	if u := r.user(id2); u.RunFailedCount != 0 || u.FailedCount != 1 {
		t.Errorf("failed %d, run %d; want 1, 0", u.FailedCount, u.RunFailedCount)
	}
}

// TestNoPasswordUsernameOrHashInAnyEvent: no audit row holds a typed username, a password or
// a hash, an unknown name's included.
func TestNoPasswordUsernameOrHashInAnyEvent(t *testing.T) {
	r := newSiRig(t, 0)
	r.addUser("ana", "operator")
	typedPW := "Sup3r-secret-typed-value"
	_, _ = r.signInFresh("Ghost.Typed.Name", typedPW)
	_, _ = r.signInFresh("ana", typedPW)
	_, _ = r.signInFresh("ana", siPassword)
	events := r.events("")
	if len(events) == 0 {
		t.Fatal("no events were written")
	}
	for _, e := range events {
		b, _ := json.Marshal(e)
		text := strings.ToLower(string(b))
		for _, bad := range []string{"ghost.typed.name", strings.ToLower(typedPW), "$argon2id", strings.ToLower(siPassword)} {
			if strings.Contains(text, bad) {
				t.Errorf("event %s holds %q", e.Action, bad)
			}
		}
	}
}
