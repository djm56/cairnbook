package core

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/auth"
	"github.com/djm56/cairnbook/internal/store"
)

// Tests of the forced-change state and of the session rules of a password change (DESIGN §5.6.5,
// §5.6.7, §5.6.8, CONTRACT §9 items 84 and 87): who may skip the current password, what a
// session in that state reaches, which sessions a change may keep, and the failure rows of a wrong
// current password.

// touch moves last_seen_at of the session with the token to the fake clock's now.
func (r *siRig) touch(token string) {
	r.t.Helper()
	r.tx(func(q store.Querier) error {
		return store.TouchUISession(context.Background(), q, auth.HashToken(token), r.clk.now())
	})
}

// forcedUser makes a user by the server command with a generated one-time password and signs in
// with it, so the user holds the one session that proved the password, in the forced-change
// state.
func forcedUser(t *testing.T, r *siRig, name, role string) (*UserCreated, *UserSignInResult) {
	t.Helper()
	made, err := r.l.ServerUserCreate(context.Background(), ServerUserCreateRequest{Username: name, Role: role, Generate: true})
	if err != nil {
		t.Fatal(err)
	}
	return made, r.signInOK(name, made.OneTimePassword)
}

// wantChangeRefusedWhole fails the test unless the forced change by token was refused as
// PasswordRefused and left the account as it was: the same hash, still in the forced-change
// state, no counter moved, no password.change event, and no signin.failure row (the operator's
// decision of 2026-12-19: a refused forced change is silent).
func wantChangeRefusedWhole(t *testing.T, r *siRig, id int64, token, what string) {
	t.Helper()
	before := r.user(id)
	_, err := r.l.PasswordChange(passwordCtx(id, RoleOperator), PasswordChangeRequest{NewPassword: newPassphrase, SessionToken: token})
	wantPasswordRefused(t, err, what)
	after := r.user(id)
	if after.PasswordHash != before.PasswordHash || !after.MustChange || after.FailedCount != 0 || after.RunFailedCount != 0 {
		t.Fatalf("%s: user = %+v, want the account left as it was", what, after)
	}
	if n := len(r.acctEvents("password.change")); n != 0 {
		t.Fatalf("%s: %d password.change events", what, n)
	}
	if n := len(r.events("signin.failure")); n != 0 {
		t.Fatalf("%s: %d signin.failure rows, want none for a refused forced change", what, n)
	}
}

// TestForcedChangeNeedsTheSessionThatProvedTheOneTimePassword checks the C1 rule of DESIGN §5.6.7
// (CONTRACT §9 item 87: the session opened by the one-time sign-in is the only one that may set a
// new password without a current one). The right belongs to that session, not to the account's
// must_change flag, so an empty, unknown, deleted, other-user, expired or pre-reset token is
// refused, the account keeps its one-time password, and the genuine session then still succeeds.
func TestForcedChangeNeedsTheSessionThatProvedTheOneTimePassword(t *testing.T) {
	cases := []struct {
		name string
		// arrange runs after the one-time sign-in and returns the token the change presents.
		arrange func(r *siRig, id int64, in *UserSignInResult) string
	}{
		{"an empty token", func(r *siRig, id int64, in *UserSignInResult) string { return "" }},
		{"an unknown token", func(r *siRig, id int64, in *UserSignInResult) string { return "no-such-token" }},
		{"a deleted session", func(r *siRig, id int64, in *UserSignInResult) string {
			// The genuine token is the one presented, but its row has gone.
			r.tx(func(q store.Querier) error {
				return store.DeleteUISession(context.Background(), q, auth.HashToken(in.Token))
			})
			return in.Token
		}},
		{"another user's session", func(r *siRig, id int64, in *UserSignInResult) string {
			other := r.addUser("bob", "operator")
			r.session(other, "tok-bob")
			return "tok-bob"
		}},
		{"a session older than the one-time sign-in", func(r *siRig, id int64, in *UserSignInResult) string {
			// "tok-pre" is a live session of the same user made before the sign-in (see the
			// loop below), so it is older than the moment the password was consumed.
			return "tok-pre"
		}},
		{"an idle-expired session", func(r *siRig, id int64, in *UserSignInResult) string {
			r.after(auth.SessionIdle)
			return in.Token
		}},
		{"an absolutely expired session", func(r *siRig, id int64, in *UserSignInResult) string {
			for i := 0; i < 12; i++ {
				r.after(time.Hour)
				r.touch(in.Token)
			}
			return in.Token
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newSiRig(t, 0)
			made, err := r.l.ServerUserCreate(context.Background(), ServerUserCreateRequest{Username: "newbie", Role: "operator", Generate: true})
			if err != nil {
				t.Fatal(err)
			}
			// A live session of the user from before the one-time sign-in, for the case that
			// presents it; harmless to the others (a normal change keeps only the presented one).
			r.session(made.ID, "tok-pre")
			r.after(time.Minute)
			in := r.signInOK("newbie", made.OneTimePassword)
			token := tc.arrange(r, made.ID, in)
			wantChangeRefusedWhole(t, r, made.ID, token, tc.name)
		})
	}

	// The refusal is the session's, not a broken change: the genuine session still succeeds on
	// the same account after a refused attempt with the pre-reset session's token.
	r := newSiRig(t, 0)
	made, in := forcedUser(t, r, "newbie", "operator")
	wantChangeRefusedWhole(t, r, made.ID, "", "an empty token before the genuine one")
	if _, err := r.l.PasswordChange(passwordCtx(made.ID, RoleOperator), PasswordChangeRequest{NewPassword: newPassphrase, SessionToken: in.Token}); err != nil {
		t.Fatalf("the genuine session after a refused attempt: %v", err)
	}
	r.signInOK("newbie", newPassphrase)
}

// TestResetLandingBeforeTheForcedChangeIsNotOvertaken is the sequence of the C1 finding: a session
// that existed (a stolen cookie) is validated by the adapter, an admin resets the account to
// evict it, and the change then reaches core. The reset's must_change must not unlock the change
// for the evicted session: it is refused, and the account keeps the one-time password, which then
// signs in. The same holds for a genuine one-time session that a second reset overtakes.
func TestResetLandingBeforeTheForcedChangeIsNotOvertaken(t *testing.T) {
	t.Run("a stolen session of a normal account", func(t *testing.T) {
		r := newSiRig(t, 0)
		id := r.addUser("ana", "operator")
		r.session(id, "stolen")
		reset, err := r.l.ServerPasswordReset(context.Background(), "ana")
		if err != nil {
			t.Fatal(err)
		}
		if r.hasSession("stolen") {
			t.Fatal("the reset left the session in place")
		}
		wantChangeRefusedWhole(t, r, id, "stolen", "a stolen session after the reset")
		r.signInOK("ana", reset.OneTimePassword)
	})
	t.Run("a genuine one-time session overtaken by a second reset", func(t *testing.T) {
		r := newSiRig(t, 0)
		made, in := forcedUser(t, r, "newbie", "operator")
		reset, err := r.l.ServerPasswordReset(context.Background(), "newbie")
		if err != nil {
			t.Fatal(err)
		}
		wantChangeRefusedWhole(t, r, made.ID, in.Token, "the earlier one-time session after a second reset")
		r.signInOK("newbie", reset.OneTimePassword)
	})
	t.Run("a genuine one-time session overtaken by a reset inside the change", func(t *testing.T) {
		// The race itself: the reset commits after the forced change has read the row under the
		// gate and hashed, before its write transaction opens (the hook of DESIGN §5.6.4).
		r := newSiRig(t, 0)
		made, in := forcedUser(t, r, "newbie", "operator")
		before := r.user(made.ID)
		var reset *PasswordResetResult
		r.a.afterVerify = func() {
			r.a.afterVerify = nil
			var err error
			if reset, err = r.l.ServerPasswordReset(context.Background(), "newbie"); err != nil {
				t.Error(err)
			}
		}
		_, err := r.l.PasswordChange(passwordCtx(made.ID, RoleOperator), PasswordChangeRequest{NewPassword: newPassphrase, SessionToken: in.Token})
		wantPasswordRefused(t, err, "a forced change overtaken by a reset")
		if reset == nil {
			t.Fatal("the hook did not run on the forced path")
		}
		after := r.user(made.ID)
		if after.PasswordHash == before.PasswordHash || !after.MustChange || after.TempConsumedAt != nil || after.RunFailedCount != 0 {
			t.Fatalf("user = %+v, want the second reset's one-time password left whole", after)
		}
		if n := len(r.acctEvents("password.change")); n != 0 {
			t.Fatalf("%d password.change events", n)
		}
		r.signInOK("newbie", reset.OneTimePassword)
	})
	t.Run("a session while the one-time password is unconsumed", func(t *testing.T) {
		r := newSiRig(t, 0)
		id := r.addUser("ana", "operator")
		if _, err := r.l.ServerPasswordReset(context.Background(), "ana"); err != nil {
			t.Fatal(err)
		}
		// Whatever made this session, it was not the sign-in that consumed the password.
		r.session(id, "late")
		wantChangeRefusedWhole(t, r, id, "late", "a session with the one-time password unconsumed")
	})
}

// TestForcedSessionReachesOnlyThePasswordChange checks CONTRACT §9 item 84: while the row says
// must_change, every call but the password change is refused, an admin's admin calls included,
// and writes nothing; once the password is changed the same calls work.
func TestForcedSessionReachesOnlyThePasswordChange(t *testing.T) {
	t.Run("own keys", func(t *testing.T) {
		r := newSiRig(t, 0)
		made, in := forcedUser(t, r, "newbie", "operator")
		kid := r.addKey(made.ID, "newbie-old", "viewer")
		ctx := passwordCtx(made.ID, RoleOperator)

		_, err := r.l.OwnKeyCreate(ctx, OwnKeyCreateRequest{Label: "new", Scope: "viewer"})
		wantKind(t, err, KindRefused, "OwnKeyCreate in the forced state")
		wantKind(t, r.l.OwnKeyRevoke(ctx, OwnKeyRevokeRequest{KeyID: kid}), KindRefused, "OwnKeyRevoke in the forced state")
		if r.key(kid).RevokedAt != nil || len(r.acctEvents("key.create")) != 0 || len(r.acctEvents("key.revoke")) != 0 {
			t.Fatal("a refused call wrote a key or an event")
		}

		if _, err := r.l.PasswordChange(ctx, PasswordChangeRequest{NewPassword: newPassphrase, SessionToken: in.Token}); err != nil {
			t.Fatal(err)
		}
		if _, err := r.l.OwnKeyCreate(ctx, OwnKeyCreateRequest{Label: "new", Scope: "viewer"}); err != nil {
			t.Fatalf("OwnKeyCreate after the change: %v", err)
		}
	})
	t.Run("an admin's calls", func(t *testing.T) {
		r := newSiRig(t, 0)
		made, in := forcedUser(t, r, "newadmin", "admin")
		other := r.addUser("bob", "operator")
		ctx := adminCtx(made.ID)

		_, err := r.l.UserCreate(ctx, UserCreateRequest{Username: "somebody", Role: "viewer"})
		wantKind(t, err, KindRefused, "UserCreate in the forced state")
		_, err = r.l.UserDisable(ctx, UserDisableRequest{UserID: other})
		wantKind(t, err, KindRefused, "UserDisable in the forced state")
		wantKind(t, r.l.UserEnable(ctx, UserEnableRequest{UserID: other}), KindRefused, "UserEnable in the forced state")
		_, err = r.l.UserRoleSet(ctx, UserRoleSetRequest{UserID: other, Role: "viewer"})
		wantKind(t, err, KindRefused, "UserRoleSet in the forced state")
		_, err = r.l.UserPasswordReset(ctx, UserPasswordResetRequest{UserID: other})
		wantKind(t, err, KindRefused, "UserPasswordReset in the forced state")
		_, err = r.l.OwnKeyCreate(ctx, OwnKeyCreateRequest{Label: "k", Scope: "viewer"})
		wantKind(t, err, KindRefused, "OwnKeyCreate in the forced state")

		if u := r.user(other); u.DisabledAt != nil || u.Role != "operator" || u.MustChange {
			t.Fatalf("a refused admin call changed the target: %+v", u)
		}
		for _, action := range []string{"user.create", "user.disable", "user.enable", "user.role_set", "user.password_reset", "key.create"} {
			// The only user.create is the server command's, made before the forced sign-in.
			want := 0
			if action == "user.create" {
				want = 1
			}
			if n := len(r.acctEvents(action)); n != want {
				t.Errorf("%d %s events after the refused calls, want %d", n, action, want)
			}
		}

		if _, err := r.l.PasswordChange(ctx, PasswordChangeRequest{NewPassword: newPassphrase, SessionToken: in.Token}); err != nil {
			t.Fatal(err)
		}
		if _, err := r.l.UserCreate(ctx, UserCreateRequest{Username: "somebody", Role: "viewer"}); err != nil {
			t.Fatalf("UserCreate after the change: %v", err)
		}
	})
}

// TestChangeDoesNotReviveAnExpiredSession checks DESIGN §5.6.5 for the session a change
// rotates: a session past its idle end (2 hours) or its absolute end (12 hours) that the cleanup
// has not yet deleted is not given a new token. The change still goes through on the current
// password, every session of the user ends, and no token is returned; just inside each lifetime
// the session is rotated.
func TestChangeDoesNotReviveAnExpiredSession(t *testing.T) {
	change := func(r *siRig, id int64, token string) *PasswordChangeResult {
		t.Helper()
		res, err := r.l.PasswordChange(passwordCtx(id, RoleOperator), PasswordChangeRequest{
			CurrentPassword: siPassword, NewPassword: newPassphrase, SessionToken: token,
		})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	t.Run("idle", func(t *testing.T) {
		r := newSiRig(t, 0)
		id := r.addUser("ana", "operator")
		r.session(id, "tok")
		r.after(auth.SessionIdle - time.Nanosecond)
		if res := change(r, id, "tok"); res.Token == "" || !r.hasSession(res.Token) {
			t.Fatalf("a session just inside its idle lifetime was not rotated: %+v", res)
		}

		r = newSiRig(t, 0)
		id = r.addUser("ana", "operator")
		r.session(id, "tok")
		r.after(auth.SessionIdle)
		res := change(r, id, "tok")
		if res.Token != "" || r.sessions(id) != 0 || r.hasSession("tok") {
			t.Fatalf("an idle-expired session was revived: token %q, %d sessions", res.Token, r.sessions(id))
		}
		r.signInOK("ana", newPassphrase)
	})
	t.Run("absolute", func(t *testing.T) {
		keepAlive := func(r *siRig, token string, hours int) {
			for i := 0; i < hours; i++ {
				r.after(time.Hour)
				r.touch(token)
			}
		}
		r := newSiRig(t, 0)
		id := r.addUser("ana", "operator")
		r.session(id, "tok")
		keepAlive(r, "tok", 11)
		r.after(59 * time.Minute)
		r.touch("tok")
		if res := change(r, id, "tok"); res.Token == "" || !r.hasSession(res.Token) {
			t.Fatalf("a session inside its absolute lifetime was not rotated: %+v", res)
		}

		r = newSiRig(t, 0)
		id = r.addUser("ana", "operator")
		r.session(id, "tok")
		keepAlive(r, "tok", 12) // last seen just now, so only the absolute end has passed
		res := change(r, id, "tok")
		if res.Token != "" || r.sessions(id) != 0 || r.hasSession("tok") {
			t.Fatalf("an absolutely expired session was revived: token %q, %d sessions", res.Token, r.sessions(id))
		}
	})
}

// TestFailureRowsOfWrongCurrentPasswordsShareTheBudget checks DESIGN §5.6.8 and §5.6.9 (the
// operator's decision of 2026-12-19): the refusals of a password change take the same per-minute
// budget of 30 rows for an existing account as sign-in failures do, and the overflow is counted
// into the minute's signin.failures_suppressed summary, which names the target. Here 25 sign-in
// failures and 10 wrong-password changes make 35 attempts at one account in one minute: 30 rows
// are written, 5 are summarised. The lock the sign-ins set is cleared before each change, so
// every change is a real check of the hash (a locked refusal writes no row, see the next test).
func TestFailureRowsOfWrongCurrentPasswordsShareTheBudget(t *testing.T) {
	r := newSiRig(t, 0)
	id := r.addUser("ana", "operator")
	for i := 0; i < 25; i++ {
		_, err := r.signInFresh("ana", "wrong password!!")
		wantRefused(t, err, "a sign-in")
	}
	for i := 0; i < 10; i++ {
		r.setLock(id, store.UserLockState{})
		_, err := r.l.PasswordChange(passwordCtx(id, RoleOperator), PasswordChangeRequest{CurrentPassword: "not the password!!", NewPassword: newPassphrase})
		wantPasswordRefused(t, err, "a wrong current password")
	}
	rows := r.events("signin.failure")
	if len(rows) != 30 {
		t.Fatalf("%d signin.failure rows, want the budget of 30 shared with sign-in", len(rows))
	}
	changes := 0
	for _, e := range rows {
		if strings.Contains(e.Detail, "password_change") {
			changes++
		}
	}
	if changes != 5 {
		t.Errorf("%d of the rows are password changes, want the 5 that fit in the budget", changes)
	}
	if len(summaries(t, r)) != 0 {
		t.Fatal("a summary was written before the minute ended")
	}
	r.after(time.Minute)
	if _, err := r.signInFresh("ghost", "wrong password!!"); KindOf(err) != KindUnauthenticated {
		t.Fatal(err)
	}
	var account *summary
	for _, s := range summaries(t, r) {
		if s.Kind == "account" {
			s := s
			account = &s
		}
	}
	if account == nil || account.Suppressed != 5 || len(account.Targets) != 1 || account.Targets[0].UserID != id || account.Targets[0].Count != 5 {
		t.Fatalf("account summary = %+v, want 5 suppressed, all for the target", account)
	}
	if u := r.user(id); u.FailedCount != 1 || u.RunFailedCount != 1 {
		t.Errorf("counters %d/%d, want the one wrong change since the last clear", u.FailedCount, u.RunFailedCount)
	}
}

// TestRefusedChangeOfLockedOrHeldAccountWritesNoRow checks the operator's decision of 2026-12-19
// (answer (a)): a refused change during a lock or a hold is answered from the dummy hash, writes
// no signin.failure row, moves no counter and does not touch the budget, so a signed-in user
// cannot push other accounts' failure rows out of the audit log by repeating it.
func TestRefusedChangeOfLockedOrHeldAccountWritesNoRow(t *testing.T) {
	now := siT0
	lockedUntil, heldAt := now.Add(10*time.Minute), now
	for _, tc := range []struct {
		name  string
		state store.UserLockState
	}{
		{"a timed lock", store.UserLockState{FailedCount: 5, LastFailedAt: &now, LockedUntil: &lockedUntil, RunFailedCount: 5}},
		{"a hold", store.UserLockState{FailedCount: 7, LastFailedAt: &now, RunFailedCount: 100, HeldAt: &heldAt}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newSiRig(t, 0)
			id := r.addUser("ana", "operator")
			r.setLock(id, tc.state)
			for i := 0; i < 40; i++ { // past the budget of 30, to show it is not drawn on
				_, err := r.l.PasswordChange(passwordCtx(id, RoleOperator), PasswordChangeRequest{CurrentPassword: siPassword, NewPassword: newPassphrase})
				wantPasswordRefused(t, err, tc.name)
			}
			if n := len(r.events("signin.failure")); n != 0 {
				t.Fatalf("%d signin.failure rows, want none", n)
			}
			if u := r.user(id); u.FailedCount != tc.state.FailedCount || u.RunFailedCount != tc.state.RunFailedCount {
				t.Fatalf("user = %+v: a counter moved", u)
			}
			// The budget is untouched: 30 sign-in failures against another account are all
			// written, and nothing is left to summarise.
			r.addUser("bob", "operator")
			for i := 0; i < 30; i++ {
				_, err := r.signInFresh("bob", "wrong password!!")
				wantRefused(t, err, "a sign-in")
			}
			if n := len(r.events("signin.failure")); n != 30 {
				t.Fatalf("%d signin.failure rows, want all 30 sign-in failures written", n)
			}
			r.after(time.Minute)
			if _, err := r.signInFresh("ghost", "wrong password!!"); KindOf(err) != KindUnauthenticated {
				t.Fatal(err)
			}
			for _, s := range summaries(t, r) {
				if s.Kind == "account" {
					t.Fatalf("account summary = %+v, want none", s)
				}
			}
		})
	}
}
