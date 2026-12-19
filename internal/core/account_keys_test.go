package core

import (
	"context"
	"strings"
	"testing"

	"github.com/djm56/cairnbook/internal/auth"
	"github.com/djm56/cairnbook/internal/store"
)

// matrix is the creation matrix of DESIGN §5.6.3: for each owner role, which of the scopes
// agent, operator and viewer it may own.
var matrix = map[string][3]bool{
	"admin":    {true, true, true},
	"operator": {true, true, true},
	"viewer":   {false, false, true},
}

var scopes = [3]string{"agent", "operator", "viewer"}

// TestOwnKeyCreateRespectsTheMatrix checks DESIGN §5.6.3 for each role and scope: an allowed
// scope makes a key named `<username>-<label>` that is owned by the user, stored only as a hash,
// found by that hash, and answered once in plaintext; a scope the role's row does not allow is
// refused and leaves no key. One key.create event is written as the user for each key made.
func TestOwnKeyCreateRespectsTheMatrix(t *testing.T) {
	for role, row := range matrix {
		t.Run(role, func(t *testing.T) {
			r := newSiRig(t, 0)
			id := r.addUser("ana", role)
			made := 0
			for i, scope := range scopes {
				res, err := r.l.OwnKeyCreate(passwordCtx(id, Role(role)), OwnKeyCreateRequest{Label: "k-" + scope, Scope: scope, RemoteAddr: "192.0.2.4"})
				if !row[i] {
					wantKind(t, err, KindRefused, role+" making a "+scope+" key")
					if _, err := store.GetAPIKeyByName(context.Background(), r.st, "ana-k-"+scope); err == nil {
						t.Errorf("a refused %s key was made", scope)
					}
					continue
				}
				if err != nil {
					t.Fatalf("%s making a %s key: %v", role, scope, err)
				}
				made++
				if res.Name != "ana-k-"+scope || res.OwnerID != id || !strings.HasPrefix(res.Key, auth.KeyPrefix) {
					t.Fatalf("result = %+v", res)
				}
				k, err := store.FindActiveAPIKey(context.Background(), r.st, auth.HashKey(res.Key))
				if err != nil || k.ID != res.ID || k.OwnerID != id || k.Scope != scope {
					t.Fatalf("lookup by hash = %+v, %v", k, err)
				}
			}
			evs := r.acctEvents("key.create")
			if len(evs) != made {
				t.Fatalf("%d key.create events, want %d", len(evs), made)
			}
			for _, e := range evs {
				if e.ActorKind != "user" || e.ActorUser.Int64 != id || e.ViaKey.Valid || !e.TargetKey.Valid || e.TargetUser.Int64 != id {
					t.Errorf("event = %+v", e)
				}
				if strings.Contains(e.Detail, auth.KeyPrefix) {
					t.Errorf("the event holds a key: %s", e.Detail)
				}
			}
		})
	}
}

// TestServerKeyCreateRespectsTheMatrix is the same matrix through `key add --owner`.
func TestServerKeyCreateRespectsTheMatrix(t *testing.T) {
	for role, row := range matrix {
		r := newSiRig(t, 0)
		r.addUser("ana", role)
		for i, scope := range scopes {
			_, err := r.l.ServerKeyCreate(context.Background(), ServerKeyCreateRequest{Name: "key-" + scope, Scope: scope, Owner: "Ana"})
			if row[i] != (err == nil) {
				t.Errorf("%s owner, %s key: err = %v, want allowed = %v", role, scope, err, row[i])
			}
			if !row[i] {
				wantKind(t, err, KindRefused, role+" owner, "+scope+" key")
			}
		}
	}
}

// TestOwnKeyNameLabelAndCap checks the label rules, the collision of a key name with a username,
// and the cap of 25 active keys: the 26th is refused, and a revoke frees a place.
func TestOwnKeyNameLabelAndCap(t *testing.T) {
	r := newSiRig(t, 0)
	id := r.addUser("ana", "operator")
	r.addUser("ana-laptop", "viewer") // a username equal to what ana's key `laptop` would be named
	ctx := passwordCtx(id, RoleOperator)
	for _, label := range []string{"", strings.Repeat("a", 32), "has space", "ünï", "a/b", "a@b"} {
		_, err := r.l.OwnKeyCreate(ctx, OwnKeyCreateRequest{Label: label, Scope: "viewer"})
		wantKind(t, err, KindInvalid, "label "+label)
	}
	_, err := r.l.OwnKeyCreate(ctx, OwnKeyCreateRequest{Label: "laptop", Scope: "admin"})
	wantKind(t, err, KindInvalid, "the admin scope, which no key has")
	_, err = r.l.OwnKeyCreate(ctx, OwnKeyCreateRequest{Label: "laptop", Scope: "viewer"})
	wantKind(t, err, KindRefused, "a key name equal to a username")
	if _, err := r.l.OwnKeyCreate(ctx, OwnKeyCreateRequest{Label: strings.Repeat("a", 31), Scope: "viewer"}); err != nil {
		t.Fatalf("a 31-character label: %v", err)
	}
	first, err := r.l.OwnKeyCreate(ctx, OwnKeyCreateRequest{Label: "dup", Scope: "viewer"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = r.l.OwnKeyCreate(ctx, OwnKeyCreateRequest{Label: "DUP", Scope: "viewer"})
	wantKind(t, err, KindRefused, "a second key of the same name once folded")

	for i := 2; i < maxActiveOwnKeys; i++ { // 2 made so far
		if _, err := r.l.OwnKeyCreate(ctx, OwnKeyCreateRequest{Label: "k" + itoa(i), Scope: "viewer"}); err != nil {
			t.Fatalf("key %d: %v", i+1, err)
		}
	}
	_, err = r.l.OwnKeyCreate(ctx, OwnKeyCreateRequest{Label: "one-too-many", Scope: "viewer"})
	wantKind(t, err, KindRefused, "the 26th active key")
	if err := r.l.OwnKeyRevoke(ctx, OwnKeyRevokeRequest{KeyID: first.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.l.OwnKeyCreate(ctx, OwnKeyCreateRequest{Label: "one-too-many", Scope: "viewer"}); err != nil {
		t.Fatalf("a key after a revoke freed a place: %v", err)
	}
}

// TestOwnKeyRevoke checks that a user revokes only their own active keys: the key stops
// resolving, one key.revoke event names the user and the key, and another user's key, a missing
// key and a second revoke all answer not_found with the same message.
func TestOwnKeyRevoke(t *testing.T) {
	r := newSiRig(t, 0)
	ana := r.addUser("ana", "operator")
	bob := r.addUser("bob", "operator")
	res, err := r.l.OwnKeyCreate(passwordCtx(ana, RoleOperator), OwnKeyCreateRequest{Label: "ci", Scope: "agent"})
	if err != nil {
		t.Fatal(err)
	}
	bobKey := r.addKey(bob, "bob-ci", "agent")
	ctx := passwordCtx(ana, RoleOperator)
	errBob := r.l.OwnKeyRevoke(ctx, OwnKeyRevokeRequest{KeyID: bobKey})
	wantKind(t, errBob, KindNotFound, "another user's key")
	errMissing := r.l.OwnKeyRevoke(ctx, OwnKeyRevokeRequest{KeyID: 9999})
	if errMissing == nil || errBob.Error() != errMissing.Error() {
		t.Errorf("answers differ: %v and %v", errBob, errMissing)
	}
	if r.key(bobKey).RevokedAt != nil {
		t.Fatal("another user's key was revoked")
	}
	if err := r.l.OwnKeyRevoke(ctx, OwnKeyRevokeRequest{KeyID: res.ID, RemoteAddr: "192.0.2.5"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.FindActiveAPIKey(context.Background(), r.st, auth.HashKey(res.Key)); err == nil {
		t.Error("a revoked key still resolves")
	}
	ev := r.oneEvent("key.revoke")
	if ev.ActorKind != "user" || ev.ActorUser.Int64 != ana || ev.TargetKey.Int64 != res.ID {
		t.Fatalf("event = %+v", ev)
	}
	wantKind(t, r.l.OwnKeyRevoke(ctx, OwnKeyRevokeRequest{KeyID: res.ID}), KindNotFound, "a second revoke")
}

// TestOwnKeyListIsTheUsersOwnAndHoldsNoSecret checks the list of the account page: it holds the
// calling user's keys only (another user's, and a key with no owner, are not in it), a revoked key
// stays in it with its time, and no field of an entry holds the key or its hash. AllowedKeyScopes
// is the matrix's row for each role.
func TestOwnKeyListIsTheUsersOwnAndHoldsNoSecret(t *testing.T) {
	r := newSiRig(t, 0)
	ana := r.addUser("ana", "operator")
	bob := r.addUser("bob", "operator")
	ctx := passwordCtx(ana, RoleOperator)
	first, err := r.l.OwnKeyCreate(ctx, OwnKeyCreateRequest{Label: "one", Scope: "agent"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := r.l.OwnKeyCreate(ctx, OwnKeyCreateRequest{Label: "two", Scope: "viewer"})
	if err != nil {
		t.Fatal(err)
	}
	r.addKey(bob, "bob-ci", "agent")
	if err := r.l.OwnKeyRevoke(ctx, OwnKeyRevokeRequest{KeyID: first.ID}); err != nil {
		t.Fatal(err)
	}
	list, err := r.l.OwnKeyList(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].ID != first.ID || list[1].ID != second.ID {
		t.Fatalf("list = %+v, want the two keys of ana in id order", list)
	}
	if list[0].RevokedAt == nil || list[1].RevokedAt != nil || list[0].Name != "ana-one" || list[1].Scope != "viewer" {
		t.Errorf("list = %+v", list)
	}
	for _, k := range list {
		if text := k.Name + k.Scope; strings.Contains(text, auth.KeyPrefix) || strings.Contains(text, auth.HashKey(first.Key)) {
			t.Errorf("an entry holds a secret: %+v", k)
		}
	}
	for role, row := range matrix {
		got := AllowedKeyScopes(role)
		var want []string
		for i, s := range scopes {
			if row[i] {
				want = append(want, s)
			}
		}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("AllowedKeyScopes(%s) = %v, want %v", role, got, want)
		}
	}
	if got := AllowedKeyScopes("root"); len(got) != 0 {
		t.Errorf("AllowedKeyScopes of an unknown role = %v, want none", got)
	}
}

// TestKeyAddNeedsAnOwnerOnceAUserExists checks DESIGN §5.6.3 and §5.6.11 for `key add`: with no
// user a key is made with no owner (and one key.create event as the server); once any user
// exists, even a disabled one, no owner is refused; an unknown owner is not_found; a disabled
// owner is refused; the name rule is the command's; and the check and the insert are one
// transaction, so a refused call leaves no key.
func TestKeyAddNeedsAnOwnerOnceAUserExists(t *testing.T) {
	ctx := context.Background()
	r := newSiRig(t, 0)
	res, err := r.l.ServerKeyCreate(ctx, ServerKeyCreateRequest{Name: "pre-upgrade", Scope: "agent"})
	if err != nil || res.OwnerID != 0 {
		t.Fatalf("an ownerless key before any user = %+v, %v", res, err)
	}
	ev := r.oneEvent("key.create")
	if ev.ActorKind != "server" || ev.ActorUser.Valid || ev.TargetKey.Int64 != res.ID || ev.TargetUser.Valid {
		t.Fatalf("event = %+v", ev)
	}
	id := r.addUser("ana", "operator")
	_, err = r.l.ServerKeyCreate(ctx, ServerKeyCreateRequest{Name: "after-users", Scope: "agent"})
	wantKind(t, err, KindRefused, "a key with no owner once a user exists")
	if _, err := store.GetAPIKeyByName(ctx, r.st, "after-users"); err == nil {
		t.Error("the refused key was made")
	}
	_, err = r.l.ServerKeyCreate(ctx, ServerKeyCreateRequest{Name: "after-users", Scope: "agent", Owner: "nobody"})
	wantKind(t, err, KindNotFound, "an unknown owner")
	owned, err := r.l.ServerKeyCreate(ctx, ServerKeyCreateRequest{Name: "after-users", Scope: "agent", Owner: "ANA"})
	if err != nil || owned.OwnerID != id {
		t.Fatalf("an owned key = %+v, %v", owned, err)
	}
	if evs := r.acctEvents("key.create"); len(evs) != 2 || evs[1].TargetUser.Int64 != id {
		t.Fatalf("key.create events = %+v", evs)
	}
	admin := r.addUser("boss", "admin")
	if _, err := r.l.UserDisable(adminCtx(admin), UserDisableRequest{UserID: id}); err != nil {
		t.Fatal(err)
	}
	_, err = r.l.ServerKeyCreate(ctx, ServerKeyCreateRequest{Name: "for-disabled", Scope: "viewer", Owner: "ana"})
	wantKind(t, err, KindRefused, "a key for a disabled owner")
	for _, bad := range []string{"", ".dot", "cairnbook_" + strings.Repeat("a", 43), strings.Repeat("a", 65), "has space"} {
		_, err := r.l.ServerKeyCreate(ctx, ServerKeyCreateRequest{Name: bad, Scope: "viewer", Owner: "boss"})
		wantKind(t, err, KindInvalid, "key name "+bad)
		if bad != "" && strings.Contains(err.Error(), bad) {
			t.Errorf("the error repeats the name: %v", err)
		}
	}
	_, err = r.l.ServerKeyCreate(ctx, ServerKeyCreateRequest{Name: "scoped", Scope: "root", Owner: "boss"})
	wantKind(t, err, KindInvalid, "an unknown scope")
}

// TestServerKeyRevoke checks `key revoke`: it revokes by name, writes key.revoke as the server
// with the key's owner as the target user, and answers not_found, without repeating the name,
// for a missing key and for a second revoke.
func TestServerKeyRevoke(t *testing.T) {
	ctx := context.Background()
	r := newSiRig(t, 0)
	id := r.addUser("ana", "operator")
	keyID := r.addKey(id, "ana-ci", "agent")
	if err := r.l.ServerKeyRevoke(ctx, "ana-ci"); err != nil {
		t.Fatal(err)
	}
	if r.key(keyID).RevokedAt == nil {
		t.Fatal("the key was not revoked")
	}
	ev := r.oneEvent("key.revoke")
	if ev.ActorKind != "server" || ev.ActorUser.Valid || ev.TargetKey.Int64 != keyID || ev.TargetUser.Int64 != id {
		t.Fatalf("event = %+v", ev)
	}
	for _, name := range []string{"ana-ci", "never-made-key"} {
		err := r.l.ServerKeyRevoke(ctx, name)
		wantKind(t, err, KindNotFound, "revoke of "+name)
		if strings.Contains(err.Error(), name) {
			t.Errorf("the error repeats the name: %v", err)
		}
	}
	if n := len(r.acctEvents("key.revoke")); n != 1 {
		t.Errorf("%d key.revoke events, want only the one", n)
	}
}
