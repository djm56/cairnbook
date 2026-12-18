package core

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/djm56/cairnbook/internal/store"
)

// keysOf makes one active key of each scope for the owner, named after it, and returns the ids
// in the order agent, operator, viewer.
func (r *siRig) keysOf(owner int64, prefix string) [3]int64 {
	r.t.Helper()
	return [3]int64{
		r.addKey(owner, prefix+"-agent", "agent"),
		r.addKey(owner, prefix+"-operator", "operator"),
		r.addKey(owner, prefix+"-viewer", "viewer"),
	}
}

// TestDisableEndsSessionsAndRevokesKeys checks DESIGN §5.6.3 and §5.6.5 for a disable: the user
// is disabled, every key the user owns is revoked, every session of the user ends (and no one
// else's, and no one else's key), and one user.disable event counts both.
func TestDisableEndsSessionsAndRevokesKeys(t *testing.T) {
	r := newSiRig(t, 0)
	admin := r.addUser("boss", "admin")
	user := r.addUser("ana", "operator")
	other := r.addUser("bob", "operator")
	mine := r.keysOf(user, "ana")
	theirs := r.addKey(other, "bob-agent", "agent")
	r.session(user, "tok-1")
	r.session(user, "tok-2")
	r.session(other, "tok-o")

	res, err := r.l.UserDisable(adminCtx(admin), UserDisableRequest{UserID: user, RemoteAddr: "192.0.2.3"})
	if err != nil {
		t.Fatal(err)
	}
	if res.KeysRevoked != 3 || res.SessionsEnded != 2 {
		t.Fatalf("result = %+v, want 3 keys and 2 sessions", res)
	}
	if r.user(user).DisabledAt == nil {
		t.Error("the user is not disabled")
	}
	for _, id := range mine {
		if r.key(id).RevokedAt == nil {
			t.Errorf("key %d of the disabled user is still active", id)
		}
	}
	if r.key(theirs).RevokedAt != nil || !r.hasSession("tok-o") {
		t.Error("another user's key or session was touched")
	}
	ev := r.oneEvent("user.disable")
	if ev.ActorKind != "user" || ev.ActorUser.Int64 != admin || ev.TargetUser.Int64 != user ||
		!strings.Contains(ev.Detail, `"keys_revoked":3`) || !strings.Contains(ev.Detail, `"sessions_ended":2`) {
		t.Fatalf("event = %+v", ev)
	}
	wantRefused(t, errOf(r.signInFresh("ana", siPassword)), "a disabled user's sign-in")
	wantKind(t, errOf2(r.l.UserDisable(adminCtx(admin), UserDisableRequest{UserID: user})), KindRefused, "a second disable")

	// Enabling restores no key and no session, and writes its event.
	if err := r.l.UserEnable(adminCtx(admin), UserEnableRequest{UserID: user}); err != nil {
		t.Fatal(err)
	}
	if r.user(user).DisabledAt != nil || r.key(mine[0]).RevokedAt == nil || r.sessions(user) != 0 {
		t.Error("enable did not enable alone: it must restore no key and no session")
	}
	if ev := r.oneEvent("user.enable"); ev.ActorUser.Int64 != admin || ev.TargetUser.Int64 != user {
		t.Fatalf("event = %+v", ev)
	}
	wantKind(t, r.l.UserEnable(adminCtx(admin), UserEnableRequest{UserID: user}), KindRefused, "an enable of an enabled user")
	r.signInOK("ana", siPassword)
}

// errOf2 returns the error of a call that returns a value and an error.
func errOf2[T any](_ T, err error) error { return err }

// TestRoleChangeEndsSessionsAndRevokesKeysOutsideTheRole checks DESIGN §5.6.3 for a role change:
// the user's sessions end, and every key whose scope the new role's row of the matrix does not
// allow is revoked while the allowed ones keep working.
func TestRoleChangeEndsSessionsAndRevokesKeysOutsideTheRole(t *testing.T) {
	r := newSiRig(t, 0)
	admin := r.addUser("boss", "admin")
	cases := []struct {
		from, to string
		kept     [3]bool // agent, operator, viewer keys still active after the change
	}{
		{"operator", "viewer", [3]bool{false, false, true}},
		{"admin", "viewer", [3]bool{false, false, true}},
		{"operator", "admin", [3]bool{true, true, true}},
		{"admin", "operator", [3]bool{true, true, true}},
		{"viewer", "operator", [3]bool{true, true, true}},
	}
	for i, tc := range cases {
		name := "user" + itoa(i)
		id := r.addUser(name, tc.from)
		keys := r.keysOf(id, name)
		r.session(id, "tok-"+name)
		res, err := r.l.UserRoleSet(adminCtx(admin), UserRoleSetRequest{UserID: id, Role: tc.to})
		if err != nil {
			t.Fatalf("%s to %s: %v", tc.from, tc.to, err)
		}
		if r.user(id).Role != tc.to || r.hasSession("tok-"+name) || res.SessionsEnded != 1 {
			t.Errorf("%s to %s: role %s, session live %v, result %+v", tc.from, tc.to, r.user(id).Role, r.hasSession("tok-"+name), res)
		}
		revoked := int64(0)
		for j, id := range keys {
			active := r.key(id).RevokedAt == nil
			if active != tc.kept[j] {
				t.Errorf("%s to %s: key %d active = %v, want %v", tc.from, tc.to, j, active, tc.kept[j])
			}
			if !active {
				revoked++
			}
		}
		if res.KeysRevoked != revoked {
			t.Errorf("%s to %s: KeysRevoked = %d, want %d", tc.from, tc.to, res.KeysRevoked, revoked)
		}
	}
	evs := r.acctEvents("user.role_set")
	if len(evs) != len(cases) || !strings.Contains(evs[0].Detail, `"old":"operator"`) || !strings.Contains(evs[0].Detail, `"new":"viewer"`) ||
		evs[0].ActorUser.Int64 != admin || !strings.Contains(evs[0].Detail, `"keys_revoked":2`) {
		t.Fatalf("user.role_set events = %+v", evs)
	}
	id := r.addUser("same", "operator")
	wantKind(t, errOf2(r.l.UserRoleSet(adminCtx(admin), UserRoleSetRequest{UserID: id, Role: "operator"})), KindRefused, "the same role")
	wantKind(t, errOf2(r.l.UserRoleSet(adminCtx(admin), UserRoleSetRequest{UserID: id, Role: "agent"})), KindInvalid, "the agent role")
	wantKind(t, errOf2(r.l.UserRoleSet(adminCtx(admin), UserRoleSetRequest{UserID: 9999, Role: "viewer"})), KindNotFound, "a missing user")
}

// TestLastEnabledAdminCannotBeDisabledOrDemoted checks DESIGN §5.6.8 and CONTRACT §9 item 88:
// the only enabled admin is refused on a disable and on a demotion, also when another admin
// exists but is disabled; an admin may disable or demote themselves when another enabled admin
// exists; a disabled admin may be demoted whatever the count; and a non-admin is changed freely.
func TestLastEnabledAdminCannotBeDisabledOrDemoted(t *testing.T) {
	r := newSiRig(t, 0)
	a := r.addUser("alpha", "admin")
	wantKind(t, errOf2(r.l.UserDisable(adminCtx(a), UserDisableRequest{UserID: a})), KindRefused, "the only admin disabling themselves")
	wantKind(t, errOf2(r.l.UserRoleSet(adminCtx(a), UserRoleSetRequest{UserID: a, Role: "viewer"})), KindRefused, "the only admin demoting themselves")

	// Two admins, one disabled: the enabled one is still the last.
	b := r.addUser("bravo", "admin")
	if _, err := r.l.UserDisable(adminCtx(a), UserDisableRequest{UserID: b}); err != nil {
		t.Fatal(err)
	}
	wantKind(t, errOf2(r.l.UserDisable(adminCtx(a), UserDisableRequest{UserID: a})), KindRefused, "the last enabled admin, with a disabled one beside")
	wantKind(t, errOf2(r.l.UserRoleSet(adminCtx(a), UserRoleSetRequest{UserID: a, Role: "operator"})), KindRefused, "the last enabled admin demoting, with a disabled one beside")
	if u := r.user(a); u.Role != "admin" || u.DisabledAt != nil {
		t.Fatalf("a refused change still changed the admin: %+v", u)
	}
	// A disabled admin is not counted, so demoting one changes nothing about the last.
	if _, err := r.l.UserRoleSet(adminCtx(a), UserRoleSetRequest{UserID: b, Role: "operator"}); err != nil {
		t.Fatalf("demoting a disabled admin: %v", err)
	}

	// Two enabled admins: either may demote the other or disable themselves.
	c := r.addUser("charlie", "admin")
	if _, err := r.l.UserRoleSet(adminCtx(a), UserRoleSetRequest{UserID: c, Role: "operator"}); err != nil {
		t.Fatalf("demoting one of two admins: %v", err)
	}
	wantKind(t, errOf2(r.l.UserDisable(adminCtx(a), UserDisableRequest{UserID: a})), KindRefused, "the last again")
	d := r.addUser("delta", "admin")
	if _, err := r.l.UserDisable(adminCtx(d), UserDisableRequest{UserID: d}); err != nil {
		t.Fatalf("an admin disabling themselves with another enabled: %v", err)
	}
	// d is disabled: its session is over, so its next admin call is refused as session_required.
	wantKind(t, errOf2(r.l.UserDisable(adminCtx(d), UserDisableRequest{UserID: a})), KindSessionRequired, "a disabled admin's next call")
}

// TestTwoAdminsDemotingEachOtherLeaveOne is the race of CONTRACT §9 item 88: two admins demote
// each other at once; the count and the write share one transaction, so one is demoted and the
// other call is refused, and one enabled admin remains.
func TestTwoAdminsDemotingEachOtherLeaveOne(t *testing.T) {
	for round := 0; round < 10; round++ {
		r := newSiRig(t, 0)
		a := r.addUser("alpha", "admin")
		b := r.addUser("bravo", "admin")
		var wg sync.WaitGroup
		errs := make([]error, 2)
		start := make(chan struct{})
		for i, pair := range [][2]int64{{a, b}, {b, a}} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				_, errs[i] = r.l.UserRoleSet(adminCtx(pair[0]), UserRoleSetRequest{UserID: pair[1], Role: "viewer"})
			}()
		}
		close(start)
		wg.Wait()
		n, err := store.CountEnabledAdmins(context.Background(), r.st)
		if err != nil {
			t.Fatal(err)
		}
		if n != 1 {
			t.Fatalf("round %d: %d enabled admins left, want exactly 1 (errors %v)", round, n, errs)
		}
		if (errs[0] == nil) == (errs[1] == nil) {
			t.Fatalf("round %d: errors %v, want exactly one call to succeed", round, errs)
		}
	}
}
