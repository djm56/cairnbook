package core

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/store"
)

const newPassphrase = "a brand new passphrase"

// wantPasswordRefused fails the test unless err is the one error of a refused password change.
func wantPasswordRefused(t *testing.T, err error, what string) {
	t.Helper()
	if want := PasswordRefused(); err == nil || err.Error() != want.Error() || KindOf(err) != KindRefused {
		t.Fatalf("%s: err = %v, want %v", what, err, want)
	}
}

// TestPasswordChangeEndsOtherSessions checks DESIGN §5.6.5 and §5.6.8: a good change stores the
// new hash, ends the user's other sessions and keeps the one that made it under a new token,
// leaves another user's sessions alone, writes one password.change event naming the user, and
// does not touch the counters (a good check does not clear run_failed_count).
func TestPasswordChangeEndsOtherSessions(t *testing.T) {
	r := newSiRig(t, 0)
	id := r.addUser("ana", "operator")
	other := r.addUser("bob", "operator")
	r.session(id, "tok-a")
	r.session(id, "tok-b")
	r.session(other, "tok-o")
	r.setLock(id, store.UserLockState{FailedCount: 3, RunFailedCount: 3})

	res, err := r.l.PasswordChange(passwordCtx(id, RoleOperator), PasswordChangeRequest{
		CurrentPassword: siPassword, NewPassword: newPassphrase, SessionToken: "tok-a", RemoteAddr: "192.0.2.1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Token == "" || res.Token == "tok-a" || !r.hasSession(res.Token) {
		t.Fatalf("token = %q, want a new token with a live session", res.Token)
	}
	if r.hasSession("tok-a") || r.hasSession("tok-b") {
		t.Error("the old token or the user's other session is still live")
	}
	if !r.hasSession("tok-o") {
		t.Error("another user's session was ended")
	}
	if got := r.sessions(id); got != 1 {
		t.Errorf("the user has %d sessions, want only the rotated one", got)
	}
	if u := r.user(id); u.FailedCount != 3 || u.RunFailedCount != 3 || u.MustChange {
		t.Errorf("user = %+v: a good change must leave the counters alone", u)
	}
	ev := r.oneEvent("password.change")
	if ev.ActorKind != "user" || ev.ActorUser.Int64 != id || ev.TargetUser.Int64 != id || strings.Contains(ev.Detail, newPassphrase) {
		t.Fatalf("event = %+v", ev)
	}
	r.setLock(id, store.UserLockState{})
	wantRefused(t, errOf(r.signInFresh("ana", siPassword)), "the old password after the change")
	r.signInOK("ana", newPassphrase)
}

// errOf returns the error of a sign-in result, for a test that wants only the refusal.
func errOf(_ *UserSignInResult, err error) error { return err }

// TestPasswordChangeWithNoTokenEndsEverySession checks that a change that names no session keeps
// none, and that a token that is another user's is not kept either.
func TestPasswordChangeWithNoTokenEndsEverySession(t *testing.T) {
	r := newSiRig(t, 0)
	id := r.addUser("ana", "viewer")
	other := r.addUser("bob", "viewer")
	r.session(id, "tok-a")
	r.session(other, "tok-o")
	res, err := r.l.PasswordChange(passwordCtx(id, RoleViewer), PasswordChangeRequest{
		CurrentPassword: siPassword, NewPassword: newPassphrase, SessionToken: "tok-o",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Token != "" || r.sessions(id) != 0 {
		t.Fatalf("token = %q, sessions = %d: another user's token must not be rotated, and no session is kept", res.Token, r.sessions(id))
	}
	if !r.hasSession("tok-o") {
		t.Error("another user's session was ended")
	}
}

// TestWrongCurrentPasswordCountsAndLocks checks DESIGN §5.6.8 and §5.6.6: a wrong current
// password is the one refused error and adds to failed_count and run_failed_count, the fifth
// locks the account and writes lockout.start as the user, each failure writes a signin.failure
// row naming the user, the password is unchanged, and the real hash was verified (not the
// dummy).
func TestWrongCurrentPasswordCountsAndLocks(t *testing.T) {
	r := newSiRig(t, 0)
	id := r.addUser("ana", "operator")
	ctx := passwordCtx(id, RoleOperator)
	before := r.user(id).PasswordHash
	r.tr.take()
	_, err := r.l.PasswordChange(ctx, PasswordChangeRequest{CurrentPassword: "not the password!!", NewPassword: newPassphrase})
	wantPasswordRefused(t, err, "a wrong current password")
	ev := strings.Join(r.tr.take(), ",")
	if want := "gate,slot,hash:verify,slot-done,tx-begin,tx-end,gate-release"; ev != want {
		t.Fatalf("trace = %s, want %s (the check is real, the new password is not hashed)", ev, want)
	}
	if u := r.user(id); u.FailedCount != 1 || u.RunFailedCount != 1 || u.PasswordHash != before {
		t.Fatalf("user = %+v, want one failure on both counters and the hash unchanged", u)
	}
	for i := 0; i < 4; i++ {
		_, err = r.l.PasswordChange(ctx, PasswordChangeRequest{CurrentPassword: "not the password!!", NewPassword: newPassphrase})
		wantPasswordRefused(t, err, "a wrong current password")
		r.after(time.Minute) // a lock of the schedule would otherwise refuse without a count
	}
	u := r.user(id)
	if u.FailedCount != 5 || u.RunFailedCount != 5 || u.LockedUntil == nil {
		t.Fatalf("user = %+v, want 5 failures and a lock", u)
	}
	if ev := r.acctEvents("lockout.start"); len(ev) != 1 || ev[0].ActorKind != "user" || ev[0].ActorUser.Int64 != id || ev[0].TargetUser.Int64 != id {
		t.Fatalf("lockout.start = %+v, want one, by the user", ev)
	}
	// Each wrong current password wrote a failure row naming the user (DESIGN §5.6.8, step 6 of
	// §5.6.4), the first four included, with no password in it.
	rows := r.acctEvents("signin.failure")
	if len(rows) != 5 {
		t.Fatalf("%d signin.failure rows, want one for each of the 5 wrong current passwords", len(rows))
	}
	for i, e := range rows {
		if e.ActorKind != "user" || e.ActorUser.Int64 != id || e.TargetUser.Int64 != id ||
			e.Detail != `{"outcome":"wrong","via":"password_change"}` {
			t.Errorf("signin.failure row %d = %+v", i, e)
		}
	}
}

// TestChangeDuringLockOrHoldRunsTheDummy checks the operator's answer (a) to question 9 (DESIGN
// §5.6.8): during a timed lock and during a hold, a password change with the CORRECT current
// password is refused with the same answer as a wrong one, the check is made against the dummy
// hash (never the real one), no counter moves, and the password is unchanged. A bad-shaped
// current password reads the same.
func TestChangeDuringLockOrHoldRunsTheDummy(t *testing.T) {
	now := siT0
	lockedUntil, heldAt := now.Add(10*time.Minute), now
	states := []struct {
		name  string
		state store.UserLockState
	}{
		{"a timed lock", store.UserLockState{FailedCount: 5, LastFailedAt: &now, LockedUntil: &lockedUntil, RunFailedCount: 5}},
		{"a hold", store.UserLockState{FailedCount: 7, LastFailedAt: &now, RunFailedCount: 100, HeldAt: &heldAt}},
	}
	for _, tc := range states {
		t.Run(tc.name, func(t *testing.T) {
			r := newSiRig(t, 0)
			id := r.addUser("ana", "operator")
			r.setLock(id, tc.state)
			hash := r.user(id).PasswordHash
			wrong := PasswordRefused().Error()
			for _, cur := range []string{siPassword, "not the password!!", "", strings.Repeat("x", 129)} {
				r.tr.take()
				_, err := r.l.PasswordChange(passwordCtx(id, RoleOperator), PasswordChangeRequest{CurrentPassword: cur, NewPassword: newPassphrase})
				wantPasswordRefused(t, err, tc.name+" with current "+itoa(len(cur))+" bytes")
				if err.Error() != wrong {
					t.Fatalf("answer %q differs from the wrong-password answer %q", err, wrong)
				}
				tr := strings.Join(r.tr.take(), ",")
				if !strings.Contains(tr, "hash:dummy") || strings.Contains(tr, "hash:verify") || strings.Contains(tr, "hash:new") {
					t.Fatalf("trace = %s: want the dummy hash and neither the real check nor the new hash", tr)
				}
			}
			u := r.user(id)
			if u.PasswordHash != hash || u.FailedCount != tc.state.FailedCount || u.RunFailedCount != tc.state.RunFailedCount {
				t.Fatalf("user = %+v: the password or a counter moved", u)
			}
			// The "no row" half of the rule (also pinned, with the budget, by
			// TestRefusedChangeOfLockedOrHeldAccountWritesNoRow in account_forced_test.go).
			if n := len(r.events("signin.failure")); n != 0 {
				t.Fatalf("%d signin.failure rows, want none for a locked or held account", n)
			}
		})
	}
}

// TestHundredthWrongCurrentPasswordHolds checks that a wrong current password counts toward the
// hold (DESIGN §5.6.6): the 100th failed real verification sets held_at and writes lockout.hold.
func TestHundredthWrongCurrentPasswordHolds(t *testing.T) {
	r := newSiRig(t, 0)
	id := r.addUser("ana", "operator")
	r.setLock(id, store.UserLockState{RunFailedCount: 99})
	_, err := r.l.PasswordChange(passwordCtx(id, RoleOperator), PasswordChangeRequest{CurrentPassword: "not the password!!", NewPassword: newPassphrase})
	wantPasswordRefused(t, err, "the 100th wrong current password")
	if u := r.user(id); u.HeldAt == nil || u.RunFailedCount != 100 {
		t.Fatalf("user = %+v, want held at 100", u)
	}
	if ev := r.acctEvents("lockout.hold"); len(ev) != 1 || ev[0].ActorKind != "user" {
		t.Fatalf("lockout.hold = %+v", ev)
	}
}

// TestForcedChangeAsksForNoCurrentPassword checks DESIGN §5.6.7: a user who signed in with a
// one-time password changes it without giving a current one; must_change and the one-time
// columns clear, the session's token rotates, the event says forced, and the one-time password
// signs in no more.
func TestForcedChangeAsksForNoCurrentPassword(t *testing.T) {
	r := newSiRig(t, 0)
	made, err := r.l.ServerUserCreate(context.Background(), ServerUserCreateRequest{Username: "newbie", Role: "operator", Generate: true})
	if err != nil {
		t.Fatal(err)
	}
	in := r.signInOK("newbie", made.OneTimePassword)
	res, err := r.l.PasswordChange(passwordCtx(made.ID, RoleOperator), PasswordChangeRequest{
		NewPassword: newPassphrase, SessionToken: in.Token,
	})
	if err != nil {
		t.Fatal(err)
	}
	if u := r.user(made.ID); u.MustChange || u.TempExpiresAt != nil || u.TempConsumedAt != nil {
		t.Fatalf("user = %+v, want the forced change and the one-time columns cleared", u)
	}
	if res.Token == "" || res.Token == in.Token || !r.hasSession(res.Token) || r.hasSession(in.Token) {
		t.Fatal("the session's token did not rotate")
	}
	if ev := r.oneEvent("password.change"); !strings.Contains(ev.Detail, `"forced"`) {
		t.Fatalf("event = %+v, want mode forced", ev)
	}
	wantRefused(t, errOf(r.signInFresh("newbie", made.OneTimePassword)), "the one-time password after the change")
	r.signInOK("newbie", newPassphrase)
}

// TestChangeHashesBeforeItsTransaction checks the one lock order for a password change (DESIGN
// §5.6.2, PLAN row B): the user's gate, then one slot in which the current password is verified
// and the new one hashed, the slot given back, and only then the transaction; the gate is given
// back after the commit.
func TestChangeHashesBeforeItsTransaction(t *testing.T) {
	r := newSiRig(t, 0)
	id := r.addUser("ana", "operator")
	r.tr.take()
	if _, err := r.l.PasswordChange(passwordCtx(id, RoleOperator), PasswordChangeRequest{CurrentPassword: siPassword, NewPassword: newPassphrase}); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(r.tr.take(), ",")
	if want := "gate,slot,hash:verify,hash:new,slot-done,tx-begin,tx-end,gate-release"; got != want {
		t.Fatalf("trace = %s, want %s", got, want)
	}
}

// TestChangeRefusesAPolicyBreakBeforeHashing checks that a new password that breaks the policy
// is invalid before the gate, a slot or any hash.
func TestChangeRefusesAPolicyBreakBeforeHashing(t *testing.T) {
	r := newSiRig(t, 0)
	id := r.addUser("alexander.smith", "operator")
	r.tr.take()
	for _, pw := range []string{"too short", strings.Repeat("a", 129), "alexander.smith"} {
		_, err := r.l.PasswordChange(passwordCtx(id, RoleOperator), PasswordChangeRequest{CurrentPassword: siPassword, NewPassword: pw})
		wantKind(t, err, KindInvalid, "new password "+itoa(len(pw))+" bytes")
	}
	if tr := r.tr.take(); len(tr) != 0 {
		t.Fatalf("trace = %v: a refused policy must take no gate, slot or hash", tr)
	}
}

// TestChangeIsRefusedWhenAResetLandsAfterTheCheck is the race of DESIGN §5.6.8: a reset that
// commits between the verification of the current password and the write transaction leaves the
// change refused as a wrong password, with nothing written over the reset (the conditional update
// carries the verified hash), and the new one-time password still works. It adds to
// failed_count and never to run_failed_count.
func TestChangeIsRefusedWhenAResetLandsAfterTheCheck(t *testing.T) {
	r := newSiRig(t, 0)
	id := r.addUser("ana", "operator")
	var reset *PasswordResetResult
	r.a.afterVerify = func() {
		var err error
		if reset, err = r.l.ServerPasswordReset(context.Background(), "ana"); err != nil {
			t.Error(err)
		}
	}
	_, err := r.l.PasswordChange(passwordCtx(id, RoleOperator), PasswordChangeRequest{CurrentPassword: siPassword, NewPassword: newPassphrase})
	wantPasswordRefused(t, err, "a change after a reset")
	r.a.afterVerify = nil
	if u := r.user(id); u.RunFailedCount != 0 || u.FailedCount != 1 || !u.MustChange || u.TempConsumedAt != nil {
		t.Fatalf("user = %+v, want the reset left whole and one failed_count", u)
	}
	// The account was neither locked nor held, so the refusal writes its one row, as the
	// session-transaction refusal of a sign-in does.
	rows := r.events("signin.failure")
	if len(rows) != 1 || !strings.Contains(rows[0].Detail, "password_change") || !strings.Contains(rows[0].Detail, `"wrong"`) {
		t.Fatalf("signin.failure rows = %+v, want one wrong via password_change", rows)
	}
	r.signInOK("ana", reset.OneTimePassword)
	if len(r.acctEvents("password.change")) != 0 {
		t.Error("a refused change wrote a password.change event")
	}
}

// TestBadlyShapedCurrentPasswordWritesARow checks the operator's decision of 2026-12-19: a
// current password that is empty or over 128 bytes is refused without a hash check, yet on an
// account that is neither locked nor held it writes one signin.failure row (outcome wrong, via
// password_change) and moves failed_count, never run_failed_count (DESIGN line 2669: only a
// failed check of the real hash adds to the run). A badly shaped sign-in password is a different
// case (never looked up, so no counter), and this test does not model it.
func TestBadlyShapedCurrentPasswordWritesARow(t *testing.T) {
	for _, typed := range []string{"", strings.Repeat("a", 129)} {
		r := newSiRig(t, 0)
		id := r.addUser("ana", "operator")
		_, err := r.l.PasswordChange(passwordCtx(id, RoleOperator), PasswordChangeRequest{CurrentPassword: typed, NewPassword: newPassphrase})
		wantPasswordRefused(t, err, "a badly shaped current password of "+itoa(len(typed))+" bytes")
		rows := r.events("signin.failure")
		if len(rows) != 1 || !strings.Contains(rows[0].Detail, "password_change") || !strings.Contains(rows[0].Detail, `"wrong"`) {
			t.Fatalf("signin.failure rows = %+v, want one wrong via password_change", rows)
		}
		if u := r.user(id); u.FailedCount != 1 || u.RunFailedCount != 0 {
			t.Fatalf("user = %+v, want failed_count 1 and run_failed_count 0", u)
		}
	}
}
