package core

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/store"
)

// TestUserListShowsEveryUserToAnAdmin checks the admin page's list: every user, disabled ones
// included, in the order made, with the role, the disabled, locked, held and must-change states,
// the time made and who made the user (an admin's id, or 0 for a server command).
func TestUserListShowsEveryUserToAnAdmin(t *testing.T) {
	r := newSiRig(t, 0)
	admin := r.addUser("boss", "admin")
	locked := r.addUser("locked", "operator")
	held := r.addUser("held", "viewer")
	gone := r.addUser("gone", "viewer")
	exp := siT0.Add(24 * time.Hour)
	temp := r.addUserWith("temp", "viewer", otpCanonical, siParams, &exp)
	until := siT0.Add(10 * time.Minute)
	r.setLock(locked, store.UserLockState{FailedCount: 5, LockedUntil: &until})
	at := siT0
	r.setLock(held, store.UserLockState{RunFailedCount: 100, HeldAt: &at})
	r.tx(func(q store.Querier) error { return store.DisableUser(context.Background(), q, gone, siT0) })
	made, err := r.l.UserCreate(adminCtx(admin), UserCreateRequest{Username: "made", Role: "viewer"})
	if err != nil {
		t.Fatal(err)
	}

	got, err := r.l.UserList(adminCtx(admin))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 6 {
		t.Fatalf("%d users, want 6: %+v", len(got), got)
	}
	by := map[string]UserSummary{}
	for i, u := range got {
		by[u.Username] = u
		if i > 0 && got[i-1].ID >= u.ID {
			t.Errorf("users are not in the order made: %+v", got)
		}
	}
	if u := by["boss"]; u.Role != "admin" || u.Disabled || u.Held || u.LockedUntil != nil || u.MustChange || u.CreatedBy != 0 || !u.CreatedAt.Equal(siT0) {
		t.Errorf("boss = %+v", u)
	}
	if u := by["locked"]; u.LockedUntil == nil || !u.LockedUntil.Equal(until) || u.Held {
		t.Errorf("locked = %+v", u)
	}
	if u := by["held"]; !u.Held || u.LockedUntil != nil {
		t.Errorf("held = %+v", u)
	}
	if u := by["gone"]; !u.Disabled {
		t.Errorf("gone = %+v", u)
	}
	if u := by["temp"]; !u.MustChange || u.ID != temp {
		t.Errorf("temp = %+v", u)
	}
	if u := by["made"]; u.ID != made.ID || u.CreatedBy != admin || !u.MustChange {
		t.Errorf("made = %+v, want made by the admin with a forced change", u)
	}
	// A lock that has ended is not reported.
	r.after(11 * time.Minute)
	got, err = r.l.UserList(adminCtx(admin))
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range got {
		if u.Username == "locked" && u.LockedUntil != nil {
			t.Errorf("an ended lock is reported: %+v", u)
		}
	}
	if n := len(r.acctEvents("")); n != 1 { // the user.create above, and nothing from the reads
		t.Errorf("%d account events, want only the create's", n)
	}
}

// TestAdminCallsReadTheCallerAgain checks that an admin whose session outlives their disable, or
// whose role has been lowered, is refused by every read and write of this phase: the role in the
// context is the adapter's word, and the row decides.
func TestAdminCallsReadTheCallerAgain(t *testing.T) {
	r := newSiRig(t, 0)
	r.addUser("boss", "admin")
	demoted := r.addUser("demoted", "operator") // the session below still says admin
	key := r.addKey(demoted, "demoted-viewer", "viewer")
	ctx := adminCtx(demoted)
	for _, call := range accountCalls {
		if !call.admin {
			continue
		}
		switch call.name {
		case "UserCreate", "UserDisable", "UserEnable", "UserRoleSet", "UserPasswordReset":
			continue // checked by the tests of those calls
		}
		wantKind(t, call.run(r, ctx, demoted, key), KindAdminOnly, call.name+" by a user who is no longer an admin")
	}
}

// TestKeyListAllShowsEveryKeyWithItsOwner checks the admin key list: every key, revoked ones and
// a key with no owner included, in id order, each with the owner's id and username and the times.
func TestKeyListAllShowsEveryKeyWithItsOwner(t *testing.T) {
	r := newSiRig(t, 0)
	admin := r.addUser("boss", "admin")
	ana := r.addUser("ana", "operator")
	bob := r.addUser("bob", "viewer")
	a := r.addKey(ana, "ana-ci", "operator")
	b := r.addKey(bob, "bob-ro", "viewer")
	orphan := r.addKey(0, "old-key", "agent")
	r.tx(func(q store.Querier) error {
		if err := store.TouchAPIKey(context.Background(), q, a, siT0.Add(time.Hour)); err != nil {
			return err
		}
		if err := store.RevokeAPIKeyByID(context.Background(), q, b, siT0.Add(2*time.Hour)); err != nil {
			return err
		}
		return store.DisableUser(context.Background(), q, bob, siT0.Add(2*time.Hour))
	})

	got, err := r.l.KeyListAll(adminCtx(admin))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].ID != a || got[1].ID != b || got[2].ID != orphan {
		t.Fatalf("keys = %+v, want %d, %d, %d in id order", got, a, b, orphan)
	}
	if k := got[0]; k.Name != "ana-ci" || k.Scope != "operator" || k.OwnerID != ana || k.OwnerUsername != "ana" || k.OwnerDisabled ||
		!k.CreatedAt.Equal(siT0) || k.LastUsedAt == nil || !k.LastUsedAt.Equal(siT0.Add(time.Hour)) || k.RevokedAt != nil {
		t.Errorf("ana's key = %+v", k)
	}
	if k := got[1]; k.OwnerUsername != "bob" || !k.OwnerDisabled || k.RevokedAt == nil || k.LastUsedAt != nil {
		t.Errorf("bob's key = %+v", k)
	}
	if k := got[2]; k.OwnerID != 0 || k.OwnerUsername != "" {
		t.Errorf("the key with no owner = %+v", k)
	}
	if n := len(r.acctEvents("")); n != 0 {
		t.Errorf("a read wrote %d events", n)
	}
}

// TestKeyRevokeAnyRevokesAnotherUsersKey checks the admin revoke: any active key by id, the
// key.revoke_other event naming the admin, the key and its owner, and one not_found for a key
// that is missing or already revoked (the first revocation stands).
func TestKeyRevokeAnyRevokesAnotherUsersKey(t *testing.T) {
	r := newSiRig(t, 0)
	admin := r.addUser("boss", "admin")
	ana := r.addUser("ana", "operator")
	key := r.addKey(ana, "ana-ci", "operator")
	orphan := r.addKey(0, "old-key", "agent")

	if err := r.l.KeyRevokeAny(adminCtx(admin), KeyRevokeAnyRequest{KeyID: key, RemoteAddr: "192.0.2.9"}); err != nil {
		t.Fatal(err)
	}
	if k := r.key(key); k.RevokedAt == nil || !k.RevokedAt.Equal(siT0) {
		t.Fatalf("key after revoke = %+v", k)
	}
	e := r.oneEvent("key.revoke_other")
	if e.ActorKind != "user" || e.ActorUser.Int64 != admin || e.ViaKey.Valid || e.TargetUser.Int64 != ana || e.TargetKey.Int64 != key ||
		e.Detail != `{"name":"ana-ci","scope":"operator"}` {
		t.Errorf("event = %+v", e)
	}
	r.after(time.Hour)
	wantKind(t, r.l.KeyRevokeAny(adminCtx(admin), KeyRevokeAnyRequest{KeyID: key}), KindNotFound, "a second revoke")
	if k := r.key(key); !k.RevokedAt.Equal(siT0) {
		t.Errorf("the second revoke moved revoked_at to %v", k.RevokedAt)
	}
	wantKind(t, r.l.KeyRevokeAny(adminCtx(admin), KeyRevokeAnyRequest{KeyID: 9999}), KindNotFound, "a key that does not exist")
	// A key with no owner can be revoked too, and its event names no target user.
	if err := r.l.KeyRevokeAny(adminCtx(admin), KeyRevokeAnyRequest{KeyID: orphan}); err != nil {
		t.Fatal(err)
	}
	if evs := r.acctEvents("key.revoke_other"); len(evs) != 2 || evs[1].TargetUser.Valid || evs[1].TargetKey.Int64 != orphan {
		t.Errorf("events = %+v", evs)
	}
}

// TestKeyReassignAppliesTheMatrixToTheNewOwner checks the admin move of a key: a good move sets
// the owner and writes key.reassign with the old and new owner; a new owner whose role does not
// allow the key's scope, a disabled one, a missing one, the present owner, a revoked key, a key
// that does not exist, and a new owner at the cap of 25 are each refused and change nothing.
func TestKeyReassignAppliesTheMatrixToTheNewOwner(t *testing.T) {
	r := newSiRig(t, 0)
	admin := r.addUser("boss", "admin")
	ana := r.addUser("ana", "operator")
	bob := r.addUser("bob", "operator")
	viewer := r.addUser("vic", "viewer")
	gone := r.addUser("gone", "operator")
	r.tx(func(q store.Querier) error { return store.DisableUser(context.Background(), q, gone, siT0) })
	opKey := r.addKey(ana, "ana-op", "operator")
	viewKey := r.addKey(ana, "ana-view", "viewer")
	dead := r.addKey(ana, "ana-dead", "viewer")
	r.tx(func(q store.Querier) error { return store.RevokeAPIKeyByID(context.Background(), q, dead, siT0) })
	reassign := func(key, to int64) error {
		return r.l.KeyReassign(adminCtx(admin), KeyReassignRequest{KeyID: key, NewOwnerID: to, RemoteAddr: "192.0.2.4"})
	}

	for name, tc := range map[string]struct {
		key, to int64
		kind    Kind
	}{
		"an operator key to a viewer": {opKey, viewer, KindRefused},
		"a key to a disabled user":    {opKey, gone, KindRefused},
		"a key to a user who is none": {opKey, 9999, KindNotFound},
		"a key to its present owner":  {opKey, ana, KindRefused},
		"a revoked key":               {dead, bob, KindRefused},
		"a key that does not exist":   {9999, bob, KindNotFound},
	} {
		wantKind(t, reassign(tc.key, tc.to), tc.kind, name)
	}
	if k := r.key(opKey); k.OwnerID != ana {
		t.Errorf("a refused move changed the owner to %d", k.OwnerID)
	}
	if n := len(r.acctEvents("key.reassign")); n != 0 {
		t.Fatalf("refused moves wrote %d events", n)
	}

	// A viewer key may go to a viewer, and an operator key to an operator.
	if err := reassign(viewKey, viewer); err != nil {
		t.Fatal(err)
	}
	if err := reassign(opKey, bob); err != nil {
		t.Fatal(err)
	}
	if k := r.key(viewKey); k.OwnerID != viewer || k.Name != "ana-view" || k.Scope != "viewer" {
		t.Errorf("moved viewer key = %+v", k)
	}
	if k := r.key(opKey); k.OwnerID != bob || k.RevokedAt != nil {
		t.Errorf("moved operator key = %+v", k)
	}
	evs := r.acctEvents("key.reassign")
	if len(evs) != 2 {
		t.Fatalf("%d key.reassign events, want 2", len(evs))
	}
	if e := evs[1]; e.ActorUser.Int64 != admin || e.TargetUser.Int64 != bob || e.TargetKey.Int64 != opKey ||
		!strings.Contains(e.Detail, `"old_owner":`+itoa(int(ana))) || !strings.Contains(e.Detail, `"new_owner":`+itoa(int(bob))) {
		t.Errorf("event = %+v", e)
	}

	// The cap: bob holds 25 active keys, one of them the key just moved.
	for i := 0; i < 24; i++ {
		r.addKey(bob, "bob-k"+itoa(i), "viewer")
	}
	wantKind(t, reassign(viewKey, bob), KindRefused, "a move that takes the new owner past 25 active keys")
	if r.key(viewKey).OwnerID != viewer {
		t.Error("a move past the cap changed the owner")
	}
}

// TestKeyReassignEndsTheKeysOpenSessions checks that a move ends the UI sessions of the key moved,
// in the transaction of the move (DESIGN §5.6.3): the previous holder's browser is signed out, the
// sessions of another key and of a user stay, and the key itself is still active (its value is
// unchanged, so revoking is how the previous holder is cut off). A refused move ends nothing.
func TestKeyReassignEndsTheKeysOpenSessions(t *testing.T) {
	r := newSiRig(t, 0)
	admin := r.addUser("boss", "admin")
	ana := r.addUser("ana", "operator")
	bob := r.addUser("bob", "operator")
	moved := r.addKey(ana, "ana-op", "operator")
	r.addKey(ana, "ana-other", "operator")
	r.session(ana, "user-token")
	first, err := r.keySignIn("ana-op", "203.0.113.5", "")
	if err != nil {
		t.Fatal(err)
	}
	second, err := r.keySignIn("ana-op", "203.0.113.6", "")
	if err != nil {
		t.Fatal(err)
	}
	other, err := r.keySignIn("ana-other", "203.0.113.7", "")
	if err != nil {
		t.Fatal(err)
	}
	reassign := func(to int64) error {
		return r.l.KeyReassign(adminCtx(admin), KeyReassignRequest{KeyID: moved, NewOwnerID: to, RemoteAddr: "192.0.2.4"})
	}

	wantKind(t, reassign(ana), KindRefused, "a move to the present owner")
	if r.keySessions(moved) != 2 {
		t.Fatalf("a refused move left %d sessions of the key, want 2", r.keySessions(moved))
	}

	if err := reassign(bob); err != nil {
		t.Fatal(err)
	}
	if r.keySessions(moved) != 0 || r.hasSession(first.Token) || r.hasSession(second.Token) {
		t.Errorf("after the move the key has %d sessions; want none", r.keySessions(moved))
	}
	if !r.hasSession(other.Token) || !r.hasSession("user-token") {
		t.Errorf("another key's session %v, a user's session %v; want both kept", r.hasSession(other.Token), r.hasSession("user-token"))
	}
	if k := r.key(moved); k.OwnerID != bob || k.RevokedAt != nil {
		t.Errorf("moved key = %+v, want owned by bob and still active", k)
	}
}

// TestAccountEventListPagesByNumber checks the audit trail read: 20 to a page, newest first, page
// 0 the same as page 1, a page past the end empty with the total still given, a negative page
// invalid, and the page number never an offset that overflows.
func TestAccountEventListPagesByNumber(t *testing.T) {
	r := newSiRig(t, 0)
	admin := r.addUser("boss", "admin")
	ana := r.addUser("ana", "operator")
	r.tx(func(q store.Querier) error {
		for i := 0; i < 45; i++ {
			if err := serverActor().emit(context.Background(), q, siT0.Add(time.Duration(i)*time.Second), "probe", ana, 0,
				map[string]any{"n": i}); err != nil {
				return err
			}
		}
		return nil
	})
	list := func(page int) *AccountEventPage {
		t.Helper()
		p, err := r.l.AccountEventList(adminCtx(admin), AccountEventListRequest{Page: page})
		if err != nil {
			t.Fatalf("page %d: %v", page, err)
		}
		return p
	}
	p1, p0 := list(1), list(0)
	if p1.Page != 1 || p0.Page != 1 || p1.PerPage != 20 || p1.Total != 45 || len(p1.Events) != 20 || len(p0.Events) != 20 {
		t.Fatalf("page 1 = %d events of %d, page %d; page 0 = %d events", len(p1.Events), p1.Total, p1.Page, len(p0.Events))
	}
	if p1.Events[0].Detail != `{"n":44}` || p1.Events[19].Detail != `{"n":25}` || p0.Events[0].ID != p1.Events[0].ID {
		t.Errorf("page 1 is not the newest 20: first %q last %q", p1.Events[0].Detail, p1.Events[19].Detail)
	}
	if e := p1.Events[0]; e.ActorKind != "server" || e.TargetUserID != ana || e.TargetUsername != "ana" || !e.OccurredAt.Equal(siT0.Add(44*time.Second)) {
		t.Errorf("event = %+v", e)
	}
	if p3 := list(3); len(p3.Events) != 5 || p3.Events[4].Detail != `{"n":0}` {
		t.Errorf("page 3 = %d events, want the oldest 5", len(p3.Events))
	}
	for _, page := range []int{4, 1 << 40} {
		if p := list(page); len(p.Events) != 0 || p.Total != 45 || p.Page != page {
			t.Errorf("page %d = %d events, total %d, page %d; want none, 45", page, len(p.Events), p.Total, p.Page)
		}
	}
	_, err := r.l.AccountEventList(adminCtx(admin), AccountEventListRequest{Page: -1})
	wantKind(t, err, KindInvalid, "a negative page")
}
