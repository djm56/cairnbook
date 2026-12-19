package core

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/store"
)

// heldState is the lock state of an account on hold after a run of failures, with a timed lock
// still running.
func heldState(now time.Time) store.UserLockState {
	until := now.Add(10 * time.Minute)
	return store.UserLockState{FailedCount: 12, LastFailedAt: &now, LockedUntil: &until, RunFailedCount: 100, HeldAt: &now}
}

// TestResetLiftsAHoldAndClearsEveryCounter checks DESIGN §5.6.6 and §5.6.7: a reset of a held
// and locked account clears failed_count, last_failed_at, locked_until, run_failed_count and
// held_at, sets must_change and the 24-hour end, ends every session of the user (and no one
// else's), revokes no key, and writes one user.password_reset event as the server. The old
// password is refused, and the one-time password signs in.
func TestResetLiftsAHoldAndClearsEveryCounter(t *testing.T) {
	r := newSiRig(t, 0)
	id := r.addUser("ana", "operator")
	other := r.addUser("bob", "operator")
	keyID := r.addKey(id, "ana-laptop", "agent")
	r.session(id, "tok-1")
	r.session(id, "tok-2")
	r.session(other, "tok-o")
	r.setLock(id, heldState(siT0))
	wantRefused(t, errOf(r.signInFresh("ana", siPassword)), "a correct password while held")

	res, err := r.l.ServerPasswordReset(context.Background(), "ana")
	if err != nil {
		t.Fatal(err)
	}
	if !res.HoldLifted || res.SessionsEnded != 2 || !res.ExpiresAt.Equal(siT0.Add(24*time.Hour)) {
		t.Fatalf("result = %+v", res)
	}
	u := r.user(id)
	if u.HeldAt != nil || u.LockedUntil != nil || u.LastFailedAt != nil || u.FailedCount != 0 || u.RunFailedCount != 0 {
		t.Fatalf("user = %+v: the reset must clear the hold and every counter", u)
	}
	if !u.MustChange || u.TempExpiresAt == nil || u.TempConsumedAt != nil {
		t.Fatalf("user = %+v: the reset must force a change with an unconsumed one-time password", u)
	}
	if r.sessions(id) != 0 || !r.hasSession("tok-o") {
		t.Error("the reset did not end exactly the user's sessions")
	}
	if r.key(keyID).RevokedAt != nil {
		t.Error("a reset revoked a key")
	}
	ev := r.oneEvent("user.password_reset")
	if ev.ActorKind != "server" || ev.TargetUser.Int64 != id || !strings.Contains(ev.Detail, `"hold_lifted":true`) || strings.Contains(ev.Detail, res.OneTimePassword) {
		t.Fatalf("event = %+v", ev)
	}
	wantRefused(t, errOf(r.signInFresh("ana", siPassword)), "the old password after a reset")
	r.signInOK("ana", res.OneTimePassword)
}

// TestOneTimePasswordWorksOnceAndInEveryForm checks DESIGN §5.6.7: it signs in once and then
// verifies no more, and the typed value may be in lower case, with spaces, or with or without
// the hyphens of its display form.
func TestOneTimePasswordWorksOnceAndInEveryForm(t *testing.T) {
	r := newSiRig(t, 0)
	r.addUser("ana", "operator")
	forms := map[string]func(string) string{
		"as shown":      func(s string) string { return s },
		"lower case":    strings.ToLower,
		"with spaces":   func(s string) string { return strings.ReplaceAll(s, "-", " ") },
		"no separators": func(s string) string { return strings.ReplaceAll(s, "-", "") },
		"padded":        func(s string) string { return "  " + strings.ToLower(strings.ReplaceAll(s, "-", " - ")) + " " },
	}
	for name, form := range forms {
		res, err := r.l.ServerPasswordReset(context.Background(), "ana")
		if err != nil {
			t.Fatal(err)
		}
		in := r.signInOK("ana", form(res.OneTimePassword))
		if !in.User.MustChange {
			t.Errorf("%s: the one-time sign-in did not force a change", name)
		}
		wantRefused(t, errOf(r.signInFresh("ana", form(res.OneTimePassword))), name+": the same value a second time")
		r.after(16 * time.Minute) // clear the lock the refusal may have started
	}
}

// TestOneTimePasswordExpiresAfter24Hours checks the end of DESIGN §5.6.7 with the fake clock:
// the last second before 24 hours signs in, and 24 hours exactly does not.
func TestOneTimePasswordExpiresAfter24Hours(t *testing.T) {
	r := newSiRig(t, 0)
	r.addUser("ana", "operator")
	res, err := r.l.ServerPasswordReset(context.Background(), "ana")
	if err != nil {
		t.Fatal(err)
	}
	r.after(24*time.Hour - time.Second)
	r.signInOK("ana", res.OneTimePassword)

	res, err = r.l.ServerPasswordReset(context.Background(), "ana")
	if err != nil {
		t.Fatal(err)
	}
	r.after(24 * time.Hour)
	wantRefused(t, errOf(r.signInFresh("ana", res.OneTimePassword)), "a one-time password at 24 hours")
}

// TestResetHashesBeforeItsTransaction checks the lock order for a reset (DESIGN §5.6.2): a slot,
// the one hash, the slot given back, then the transaction, and no gate.
func TestResetHashesBeforeItsTransaction(t *testing.T) {
	r := newSiRig(t, 0)
	r.addUser("ana", "operator")
	r.tr.take()
	if _, err := r.l.ServerPasswordReset(context.Background(), "ana"); err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(r.tr.take(), ","), "slot,hash:new,slot-done,tx-begin,tx-end"; got != want {
		t.Fatalf("trace = %s, want %s", got, want)
	}
}

// TestAdminResetRules checks the admin's reset (rule 13, CONTRACT §9 item 87): it works on
// another user and writes the event as the admin, an admin cannot reset themselves, the server
// command can reset anyone, and a missing user is not_found.
func TestAdminResetRules(t *testing.T) {
	r := newSiRig(t, 0)
	admin := r.addUser("boss", "admin")
	user := r.addUser("ana", "viewer")
	res, err := r.l.UserPasswordReset(adminCtx(admin), UserPasswordResetRequest{UserID: user, RemoteAddr: "192.0.2.9"})
	if err != nil {
		t.Fatal(err)
	}
	if ev := r.oneEvent("user.password_reset"); ev.ActorKind != "user" || ev.ActorUser.Int64 != admin || ev.TargetUser.Int64 != user {
		t.Fatalf("event = %+v", ev)
	}
	r.signInOK("ana", res.OneTimePassword)

	_, err = r.l.UserPasswordReset(adminCtx(admin), UserPasswordResetRequest{UserID: admin})
	wantKind(t, err, KindRefused, "an admin's reset of themselves")
	if r.user(admin).MustChange {
		t.Error("the refused self-reset changed the admin")
	}
	_, err = r.l.UserPasswordReset(adminCtx(admin), UserPasswordResetRequest{UserID: 9999})
	wantKind(t, err, KindNotFound, "a reset of a missing user")
	_, err = r.l.ServerPasswordReset(context.Background(), "nobody")
	wantKind(t, err, KindNotFound, "a server reset of a missing user")
	// Last, because the reset puts the admin in the forced-change state, in which no admin call
	// is open (CONTRACT §9 item 84).
	if _, err := r.l.ServerPasswordReset(context.Background(), "boss"); err != nil {
		t.Errorf("the server command could not reset an admin: %v", err)
	}
}

// TestUnlockClearsOnlyTheTimedLock checks DESIGN §5.6.6 and §5.6.11: unlock clears failed_count,
// last_failed_at and locked_until and nothing else, so a hold and run_failed_count stay, a held
// account still refuses its correct password after an unlock (only a reset lifts a hold), a
// merely locked account signs in at once, and the event is written as the server.
func TestUnlockClearsOnlyTheTimedLock(t *testing.T) {
	ctx := context.Background()
	r := newSiRig(t, 0)
	held := r.addUser("held", "operator")
	locked := r.addUser("locked", "operator")
	r.setLock(held, heldState(siT0))
	until := siT0.Add(10 * time.Minute)
	r.setLock(locked, store.UserLockState{FailedCount: 5, LastFailedAt: &siT0, LockedUntil: &until, RunFailedCount: 5})
	wantRefused(t, errOf(r.signInFresh("locked", siPassword)), "a correct password while locked")

	un, err := r.l.ServerUserUnlock(ctx, "held")
	if err != nil || !un.Held {
		t.Fatalf("unlock of a held account = %+v, %v, want Held", un, err)
	}
	u := r.user(held)
	if u.FailedCount != 0 || u.LastFailedAt != nil || u.LockedUntil != nil {
		t.Fatalf("user = %+v: unlock must clear the timed lock", u)
	}
	if u.HeldAt == nil || u.RunFailedCount != 100 {
		t.Fatalf("user = %+v: unlock must leave the hold and run_failed_count", u)
	}
	wantRefused(t, errOf(r.signInFresh("held", siPassword)), "a correct password while held, after an unlock")
	if u := r.user(held); u.HeldAt == nil {
		t.Fatal("the hold went")
	}
	res, err := r.l.ServerPasswordReset(ctx, "held")
	if err != nil {
		t.Fatal(err)
	}
	r.signInOK("held", res.OneTimePassword) // only the reset lifted the hold

	un, err = r.l.ServerUserUnlock(ctx, "locked")
	if err != nil || un.Held {
		t.Fatalf("unlock of a locked account = %+v, %v", un, err)
	}
	r.signInOK("locked", siPassword)
	evs := r.acctEvents("user.unlock")
	if len(evs) != 2 || evs[0].ActorKind != "server" || evs[0].TargetUser.Int64 != held || evs[1].TargetUser.Int64 != locked {
		t.Fatalf("user.unlock events = %+v", evs)
	}
	_, err = r.l.ServerUserUnlock(ctx, "nobody")
	wantKind(t, err, KindNotFound, "an unlock of a missing user")
}
