package core

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/auth"
	"github.com/djm56/cairnbook/internal/store"
)

// weakPasswords is the short fixed list of common defaults no creation path may leave an
// account signing in with (PLAN row B, CONTRACT §9 item 83), besides the empty password and
// the username.
var weakPasswords = []string{
	"", "password", "Password1234", "password1234", "123456789012", "changeme1234", "admin", "administrator",
	"qwertyuiop12", "letmein12345", "cairnbook", "welcome12345", "iloveyou1234",
}

// assertNoWeakSignIn checks that name signs in with none of the empty password, the username in
// several cases and the fixed list of defaults. The clock moves on past any lock after each, so a
// refusal is the password's and not a lock's; the account is left as it was.
func assertNoWeakSignIn(t *testing.T, r *siRig, name string) {
	t.Helper()
	tries := append([]string{name, strings.ToUpper(name), strings.ToLower(name)}, weakPasswords...)
	for _, pw := range tries {
		if _, err := r.signInFresh(name, pw); err == nil {
			t.Errorf("%s signed in with %q", name, pw)
		}
		r.after(16 * time.Minute)
	}
}

// TestEveryCreationPathLeavesNoWeakAccount creates a user by each path (the first admin command
// with a supplied password, the same with --generate, an admin's create, and a reset) and finds
// no account that signs in with an empty password, the username or a fixed list of defaults. The
// real credential then does sign in, so the refusals are not a broken sign-in (PLAN row B,
// CONTRACT §9 item 83).
func TestEveryCreationPathLeavesNoWeakAccount(t *testing.T) {
	ctx := context.Background()
	r := newSiRig(t, 0)

	// Path 1: the first admin command, with a password the person chose.
	root, err := r.l.ServerUserCreate(ctx, ServerUserCreateRequest{Username: "rootadmin", Role: "admin", Password: "chosen by a person"})
	if err != nil {
		t.Fatal(err)
	}
	if root.OneTimePassword != "" {
		t.Error("a supplied password was answered with a one-time one")
	}
	assertNoWeakSignIn(t, r, "rootadmin")
	r.signInOK("rootadmin", "chosen by a person")

	// Path 2: the same command with no password (--generate): a one-time password is made.
	gen, err := r.l.ServerUserCreate(ctx, ServerUserCreateRequest{Username: "generated", Role: "operator", Generate: true})
	if err != nil {
		t.Fatal(err)
	}
	if gen.OneTimePassword == "" || len(strings.ReplaceAll(gen.OneTimePassword, "-", "")) != auth.OneTimeLength {
		t.Fatalf("generated password = %q, want a one-time password", gen.OneTimePassword)
	}
	assertNoWeakSignIn(t, r, "generated")
	if got := r.signInOK("generated", gen.OneTimePassword); !got.User.MustChange {
		t.Error("a one-time password's sign-in did not force a change")
	}

	// Path 3: an admin's create, which supplies no password.
	created, err := r.l.UserCreate(adminCtx(root.ID), UserCreateRequest{Username: "madebyadmin", Role: "viewer"})
	if err != nil {
		t.Fatal(err)
	}
	if created.OneTimePassword == "" {
		t.Fatal("an admin's create made no one-time password")
	}
	assertNoWeakSignIn(t, r, "madebyadmin")
	r.signInOK("madebyadmin", created.OneTimePassword)

	// Path 4: a reset, of a user whose password was a person's choice.
	reset, err := r.l.ServerPasswordReset(ctx, "rootadmin")
	if err != nil {
		t.Fatal(err)
	}
	assertNoWeakSignIn(t, r, "rootadmin")
	r.signInOK("rootadmin", reset.OneTimePassword)
}

// TestCreateRefusesWeakSuppliedPasswords checks that a supplied password goes through the
// policy on the creation path too: empty (an empty read from standard input is refused, not
// turned into a generated password), too short, too long, and the username each refuse the
// create and leave no user behind. Asking for both a generated password and a supplied one is
// invalid too.
func TestCreateRefusesWeakSuppliedPasswords(t *testing.T) {
	r := newSiRig(t, 0)
	for _, pw := range []string{"", "short", strings.Repeat("a", 11), strings.Repeat("a", 129), "alexander.smith", "ALEXANDER.SMITH"} {
		_, err := r.l.ServerUserCreate(context.Background(), ServerUserCreateRequest{Username: "alexander.smith", Role: "viewer", Password: pw})
		wantKind(t, err, KindInvalid, "password "+itoa(len(pw))+" bytes")
	}
	_, err := r.l.ServerUserCreate(context.Background(), ServerUserCreateRequest{
		Username: "alexander.smith", Role: "viewer", Password: siPassword, Generate: true,
	})
	wantKind(t, err, KindInvalid, "Generate with a supplied password")
	if has, _ := store.AnyUserExists(context.Background(), r.st); has {
		t.Error("a refused create left a user")
	}
	if n := r.tr.hashes(); n != 0 {
		t.Errorf("%d hashes ran for passwords the policy refuses: nothing may be hashed", n)
	}
}

// TestPasswordPolicyEdges checks DESIGN §5.6.2 on the length edges: 12 code points, not bytes,
// at least; 128 bytes at most, checked first; no trimming and no normalisation; the username
// case-folded.
func TestPasswordPolicyEdges(t *testing.T) {
	cases := []struct {
		name     string
		pw, user string
		want     string // a fragment of the reason, or "" for accepted
	}{
		{"11 characters", "abcdefghijk", "ana", "at least 12 characters"},
		{"12 characters", "abcdefghijkl", "ana", ""},
		{"12 code points of 2 bytes", strings.Repeat("é", 12), "ana", ""},
		{"11 code points of 2 bytes", strings.Repeat("é", 11), "ana", "at least 12 characters"},
		{"128 bytes", strings.Repeat("a", 128), "ana", ""},
		{"129 bytes", strings.Repeat("a", 129), "ana", "at most 128 bytes"},
		{"129 bytes that are 12 characters too", strings.Repeat("é", 65), "ana", "at most 128 bytes"},
		{"11 characters and a space is 12, not trimmed", "abcdefghijk ", "ana", ""},
		{"twelve spaces", strings.Repeat(" ", 12), "ana", ""},
		{"the username", "alexander.smith", "alexander.smith", "not the username"},
		{"the username in another case", "Alexander.Smith", "alexander.smith", "not the username"},
	}
	for _, tc := range cases {
		err := CheckPassword(tc.pw, tc.user)
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s: refused: %v", tc.name, err)
		case tc.want != "":
			wantKind(t, err, KindInvalid, tc.name)
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("%s: err = %v, want the reason %q", tc.name, err, tc.want)
			}
		}
	}
}

// TestUsernameRules checks DESIGN §5.6.1 on creation: the shape, the reserved name in any
// case, a case-folded collision with a user, and a collision with a key name both ways,
// revoked keys included.
func TestUsernameRules(t *testing.T) {
	ctx := context.Background()
	r := newSiRig(t, 0)
	create := func(name string) error {
		_, err := r.l.ServerUserCreate(ctx, ServerUserCreateRequest{Username: name, Role: "operator", Password: siPassword})
		return err
	}
	for _, bad := range []string{"", "ab", strings.Repeat("a", 33), ".ana", "-ana", "_ana", "ana smith", "anä", "ana@x", "ana/b"} {
		wantKind(t, create(bad), KindInvalid, "username "+bad)
	}
	// A name that begins with a key prefix (in any case, as names fold) is refused, as the key-name
	// rule refuses it, since a user's own keys are named <username>-<label>.
	for _, prefixed := range []string{"cairnbook_x", "cairn_x", "Cairnbook_X", "CAIRN_x"} {
		wantKind(t, create(prefixed), KindInvalid, "username "+prefixed)
	}
	// The key-name rule is the same list of prefixes, on the folded name (operator decision, 2026-12-19).
	for _, prefixed := range []string{"cairnbook_x", "cairn_x", "Cairnbook_X", "CAIRN_x"} {
		wantKind(t, CheckKeyName(prefixed), KindInvalid, "key name "+prefixed)
	}
	for _, ok := range []string{"abc", strings.Repeat("a", 32), "9lives", "a.b-c_d", "cairn-ok", "cairnbookx"} {
		if err := create(ok); err != nil {
			t.Errorf("username %q refused: %v", ok, err)
		}
	}
	for _, reserved := range []string{"usage-collector", "Usage-Collector", "USAGE-COLLECTOR"} {
		wantKind(t, create(reserved), KindInvalid, "reserved "+reserved)
	}
	wantKind(t, create("ABC"), KindRefused, "a name that folds to a user")

	// A key name blocks a username, revoked or not; a username blocks a key name.
	r.addKey(0, "ci-runner", "agent")
	wantKind(t, create("CI-Runner"), KindRefused, "a username equal to a key name")
	if err := r.l.ServerKeyRevoke(ctx, "ci-runner"); err != nil {
		t.Fatal(err)
	}
	wantKind(t, create("ci-runner"), KindRefused, "a username equal to a revoked key's name")
	_, err := r.l.ServerKeyCreate(ctx, ServerKeyCreateRequest{Name: "abc", Scope: "agent", Owner: "9lives"})
	wantKind(t, err, KindRefused, "a key name equal to a username")
	_, err = r.l.ServerKeyCreate(ctx, ServerKeyCreateRequest{Name: "A.B-C_D", Scope: "agent", Owner: "9lives"})
	wantKind(t, err, KindRefused, "a key name equal to a username, folded")
}

// TestAdminCreateWritesTheUser checks the admin's create: the user is made with the role asked,
// a one-time password that expires 24 hours on and forces a change, created_by the admin, and one
// user.create event naming the admin and the user.
func TestAdminCreateWritesTheUser(t *testing.T) {
	r := newSiRig(t, 0)
	admin := r.addUser("boss", "admin")
	res, err := r.l.UserCreate(adminCtx(admin), UserCreateRequest{Username: "newcomer", Role: "operator", RemoteAddr: "192.0.2.7"})
	if err != nil {
		t.Fatal(err)
	}
	u := r.user(res.ID)
	if u.Role != "operator" || !u.MustChange || u.CreatedBy != admin || u.TempExpiresAt == nil || !u.TempExpiresAt.Equal(siT0.Add(24*time.Hour)) {
		t.Fatalf("user = %+v, want an operator with a forced change, 24 hours, created by the admin", u)
	}
	ev := r.oneEvent("user.create")
	if ev.ActorKind != "user" || ev.ActorUser.Int64 != admin || ev.TargetUser.Int64 != res.ID || !strings.Contains(ev.Detail, `"operator"`) {
		t.Fatalf("event = %+v", ev)
	}
	if strings.Contains(ev.Detail, res.OneTimePassword) {
		t.Error("the event holds the one-time password")
	}
	_, err = r.l.UserCreate(adminCtx(admin), UserCreateRequest{Username: "x", Role: "operator"})
	wantKind(t, err, KindInvalid, "a short username")
	_, err = r.l.UserCreate(adminCtx(admin), UserCreateRequest{Username: "somebody", Role: "agent"})
	wantKind(t, err, KindInvalid, "the agent role, which a user does not have")
}

// TestUserAddAdminClaimsOwnerlessKeys checks `user add --admin` (DESIGN §5.6.11, CONTRACT §9
// item 91): every key with no owner, revoked ones too, goes to the new admin in the same
// transaction, one keys.claim event carries the count, a later admin finds none to claim, and a
// user made without --admin claims nothing.
func TestUserAddAdminClaimsOwnerlessKeys(t *testing.T) {
	ctx := context.Background()
	r := newSiRig(t, 0)
	// Keys made before the first user: with no owner, one revoked.
	if _, err := r.l.ServerKeyCreate(ctx, ServerKeyCreateRequest{Name: "agent-one", Scope: "agent"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.l.ServerKeyCreate(ctx, ServerKeyCreateRequest{Name: "old-viewer", Scope: "viewer"}); err != nil {
		t.Fatal(err)
	}
	if err := r.l.ServerKeyRevoke(ctx, "old-viewer"); err != nil {
		t.Fatal(err)
	}
	first, err := r.l.ServerUserCreate(ctx, ServerUserCreateRequest{Username: "first", Role: "admin", Password: siPassword})
	if err != nil {
		t.Fatal(err)
	}
	if first.KeysClaimed != 2 {
		t.Fatalf("KeysClaimed = %d, want 2 (the active key and the revoked one)", first.KeysClaimed)
	}
	for _, name := range []string{"agent-one", "old-viewer"} {
		k, err := store.GetAPIKeyByName(ctx, r.st, name)
		if err != nil || k.OwnerID != first.ID {
			t.Fatalf("key %s = %+v, %v, want the new admin as owner", name, k, err)
		}
	}
	if k, _ := store.GetAPIKeyByName(ctx, r.st, "old-viewer"); k.RevokedAt == nil {
		t.Error("the claim un-revoked a key")
	}
	ev := r.oneEvent("keys.claim")
	if ev.ActorKind != "server" || ev.TargetUser.Int64 != first.ID || ev.Detail != `{"count":2}` {
		t.Fatalf("keys.claim = %+v", ev)
	}
	// A key made by hand now would be refused for want of an owner, so the store makes the stray
	// one: a later `user add --admin` finds it, and one after that finds none.
	r.addKey(0, "stray", "agent")
	second, err := r.l.ServerUserCreate(ctx, ServerUserCreateRequest{Username: "second", Role: "admin", Password: siPassword})
	if err != nil {
		t.Fatal(err)
	}
	if second.KeysClaimed != 1 {
		t.Errorf("a later admin claimed %d, want the 1 stray key", second.KeysClaimed)
	}
	third, err := r.l.ServerUserCreate(ctx, ServerUserCreateRequest{Username: "third", Role: "admin", Password: siPassword})
	if err != nil || third.KeysClaimed != 0 {
		t.Fatalf("a third admin = %+v, %v, want 0 claimed", third, err)
	}
	if got := r.acctEvents("keys.claim"); len(got) != 3 || got[2].Detail != `{"count":0}` {
		t.Errorf("keys.claim events = %+v, want one for each --admin, the last with count 0", got)
	}
	// A user without --admin, and an admin made on an admin's page, claim nothing.
	r.addKey(0, "stray-two", "agent")
	op, err := r.l.ServerUserCreate(ctx, ServerUserCreateRequest{Username: "plainop", Role: "operator", Password: siPassword})
	if err != nil || op.KeysClaimed != 0 {
		t.Fatalf("an operator = %+v, %v, want 0 claimed", op, err)
	}
	if k, _ := store.GetAPIKeyByName(ctx, r.st, "stray-two"); k.OwnerID != 0 {
		t.Error("a user made without --admin claimed a key")
	}
	if _, err := r.l.UserCreate(adminCtx(first.ID), UserCreateRequest{Username: "page-admin", Role: "admin"}); err != nil {
		t.Fatal(err)
	}
	if k, _ := store.GetAPIKeyByName(ctx, r.st, "stray-two"); k.OwnerID != 0 {
		t.Error("an admin made on the admin's page claimed a key")
	}
}

// TestCreateHashesBeforeTheTransaction checks the lock order for a create (DESIGN §5.6.2): a
// slot, the one hash, the slot given back, and only then the transaction, with no gate.
func TestCreateHashesBeforeTheTransaction(t *testing.T) {
	r := newSiRig(t, 0)
	if _, err := r.l.ServerUserCreate(context.Background(), ServerUserCreateRequest{Username: "ordered", Role: "viewer", Generate: true}); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(r.tr.take(), ",")
	if want := "slot,hash:new,slot-done,tx-begin,tx-end"; got != want {
		t.Fatalf("trace = %s, want %s", got, want)
	}
}
