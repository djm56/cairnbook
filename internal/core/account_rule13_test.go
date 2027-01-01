package core

import (
	"context"
	"testing"

	"github.com/djm56/cairnbook/internal/store"
)

// accountCall is one call of the two lists of CONTRACT §9 item 81, run with a context.
type accountCall struct {
	name  string
	admin bool // an admin action; false is an own-account action
	run   func(r *siRig, ctx context.Context, target, key int64) error
}

// accountCalls is every core call of DESIGN §5.6.8's two lists: the five admin calls of phase D
// (UserList, KeyListAll, KeyRevokeAny, KeyReassign, AccountEventList) are at the end of the admin
// calls, so a new call of either list is added here and the rule-13 test covers it.
var accountCalls = []accountCall{
	{"UserCreate", true, func(r *siRig, ctx context.Context, _, _ int64) error {
		_, err := r.l.UserCreate(ctx, UserCreateRequest{Username: "fresh-user", Role: "viewer"})
		return err
	}},
	{"UserDisable", true, func(r *siRig, ctx context.Context, target, _ int64) error {
		_, err := r.l.UserDisable(ctx, UserDisableRequest{UserID: target})
		return err
	}},
	{"UserEnable", true, func(r *siRig, ctx context.Context, target, _ int64) error {
		return r.l.UserEnable(ctx, UserEnableRequest{UserID: target})
	}},
	{"UserRoleSet", true, func(r *siRig, ctx context.Context, target, _ int64) error {
		_, err := r.l.UserRoleSet(ctx, UserRoleSetRequest{UserID: target, Role: "viewer"})
		return err
	}},
	{"UserPasswordReset", true, func(r *siRig, ctx context.Context, target, _ int64) error {
		_, err := r.l.UserPasswordReset(ctx, UserPasswordResetRequest{UserID: target})
		return err
	}},
	{"UserList", true, func(r *siRig, ctx context.Context, _, _ int64) error {
		_, err := r.l.UserList(ctx)
		return err
	}},
	{"KeyListAll", true, func(r *siRig, ctx context.Context, _, _ int64) error {
		_, err := r.l.KeyListAll(ctx)
		return err
	}},
	{"KeyRevokeAny", true, func(r *siRig, ctx context.Context, _, key int64) error {
		return r.l.KeyRevokeAny(ctx, KeyRevokeAnyRequest{KeyID: key})
	}},
	{"KeyReassign", true, func(r *siRig, ctx context.Context, target, key int64) error {
		return r.l.KeyReassign(ctx, KeyReassignRequest{KeyID: key, NewOwnerID: target})
	}},
	{"AccountEventList", true, func(r *siRig, ctx context.Context, _, _ int64) error {
		_, err := r.l.AccountEventList(ctx, AccountEventListRequest{})
		return err
	}},
	{"RedactFind", true, func(r *siRig, ctx context.Context, _, _ int64) error {
		_, err := r.l.RedactFind(ctx, RedactFindRequest{Text: "no such text anywhere"})
		return err
	}},
	{"RedactApply", true, func(r *siRig, ctx context.Context, _, _ int64) error {
		_, err := r.l.RedactApply(ctx, RedactApplyRequest{Text: "no such text anywhere",
			Targets: []RedactTarget{{Table: "notes", Row: "1", Column: "body"}}})
		return err
	}},
	{"RedactCheckpoint", true, func(r *siRig, ctx context.Context, _, _ int64) error {
		_, err := r.l.RedactCheckpoint(ctx)
		return err
	}},
	{"ProjectAdminList", true, func(r *siRig, ctx context.Context, _, _ int64) error {
		_, err := r.l.ProjectAdminList(ctx)
		return err
	}},
	{"ProjectArchive", true, func(r *siRig, ctx context.Context, _, _ int64) error {
		return r.l.ProjectArchive(ctx, ProjectArchiveRequest{Project: "no-such-project"})
	}},
	{"ProjectUnarchive", true, func(r *siRig, ctx context.Context, _, _ int64) error {
		return r.l.ProjectUnarchive(ctx, ProjectArchiveRequest{Project: "no-such-project"})
	}},
	{"AddonList", true, func(r *siRig, ctx context.Context, _, _ int64) error {
		_, err := r.l.AddonList(ctx)
		return err
	}},
	{"AddonSet", true, func(r *siRig, ctx context.Context, _, _ int64) error {
		return r.l.AddonSet(ctx, AddonSetRequest{Key: "no-such-addon", Enabled: true})
	}},
	{"AddonSettingsSet", true, func(r *siRig, ctx context.Context, _, _ int64) error {
		return r.l.AddonSettingsSet(ctx, AddonSettingsRequest{Key: "no-such-addon"})
	}},
	{"AddonJobsPaused", true, func(r *siRig, ctx context.Context, _, _ int64) error {
		_, err := r.l.AddonJobsPaused(ctx)
		return err
	}},
	{"AddonJobResume", true, func(r *siRig, ctx context.Context, _, _ int64) error {
		return r.l.AddonJobResume(ctx, AddonJobResumeRequest{Key: "no-such-addon"})
	}},
	{"ReviewRunList", true, func(r *siRig, ctx context.Context, _, _ int64) error {
		_, err := r.l.ReviewRunList(ctx, ReviewRunListRequest{})
		return err
	}},
	{"AddonKeySet", true, func(r *siRig, ctx context.Context, _, _ int64) error {
		_, err := r.l.AddonKeySet(ctx, AddonKeySetRequest{Key: "no-such-addon", Secret: "fake-provider-key-0000"})
		return err
	}},
	{"AddonKeyClear", true, func(r *siRig, ctx context.Context, _, _ int64) error {
		return r.l.AddonKeyClear(ctx, AddonKeyClearRequest{Key: "no-such-addon"})
	}},
	{"AddonKeyStatus", true, func(r *siRig, ctx context.Context, _, _ int64) error {
		_, err := r.l.AddonKeyStatus(ctx, "no-such-addon")
		return err
	}},
	{"PasswordChange", false, func(r *siRig, ctx context.Context, _, _ int64) error {
		_, err := r.l.PasswordChange(ctx, PasswordChangeRequest{CurrentPassword: "wrong current!!", NewPassword: newPassphrase})
		return err
	}},
	{"OwnKeyCreate", false, func(r *siRig, ctx context.Context, _, _ int64) error {
		_, err := r.l.OwnKeyCreate(ctx, OwnKeyCreateRequest{Label: "table", Scope: "viewer"})
		return err
	}},
	{"OwnKeyRevoke", false, func(r *siRig, ctx context.Context, _, key int64) error {
		return r.l.OwnKeyRevoke(ctx, OwnKeyRevokeRequest{KeyID: key})
	}},
	{"OwnKeyList", false, func(r *siRig, ctx context.Context, _, _ int64) error {
		_, err := r.l.OwnKeyList(ctx)
		return err
	}},
}

// TestAPIKeyIsRefusedOnEveryAdminAndOwnAccountAction is rule 13 (CONTRACT §9 item 81, DESIGN
// §5.6.8), as a table: every call of both lists, run by a key of each scope whose owner is an
// admin, by a key with no owner, by a caller whose way in is not known and by no caller at all,
// is session_required and writes nothing. An operator session and a viewer session are admin_only
// on an admin action. The own-account actions are open to a password session of any role, and an
// admin session reaches every action. The check comes before every other: the same calls with
// requests that are otherwise wrong still answer session_required.
func TestAPIKeyIsRefusedOnEveryAdminAndOwnAccountAction(t *testing.T) {
	r := newSiRig(t, 0)
	admin := r.addUser("boss", "admin")
	operator := r.addUser("opuser", "operator")
	viewer := r.addUser("vwuser", "viewer")
	target := r.addUser("target", "operator")
	ownKey := r.addKey(viewer, "vwuser-mine", "viewer")
	adminKeys := r.keysOf(admin, "boss")

	keyCallers := []struct {
		name string
		ctx  context.Context
	}{
		{"an agent key of an admin", keyCtx(admin, adminKeys[0], RoleAgent)},
		{"an operator key of an admin", keyCtx(admin, adminKeys[1], RoleOperator)},
		{"a viewer key of an admin", keyCtx(admin, adminKeys[2], RoleViewer)},
		{"a key with no owner", keyCtx(0, 99, RoleOperator)},
		{"a key claiming the admin role", WithCaller(context.Background(), Caller{Role: RoleAdmin, Auth: AuthKey, UserID: admin, KeyID: adminKeys[0]})},
		{"a caller of no known way in", WithCaller(context.Background(), Caller{Role: RoleAdmin, UserID: admin})},
		{"a password session of no user", WithCaller(context.Background(), Caller{Role: RoleAdmin, Auth: AuthPasswordSession})},
		{"no caller", context.Background()},
	}
	for _, kc := range keyCallers {
		for _, call := range accountCalls {
			wantKind(t, call.run(r, kc.ctx, target, ownKey), KindSessionRequired, kc.name+" calling "+call.name)
		}
	}
	// Before every other check: a missing username and a missing target change nothing.
	_, err := r.l.UserCreate(keyCtx(admin, adminKeys[1], RoleOperator), UserCreateRequest{})
	wantKind(t, err, KindSessionRequired, "a key with an empty create")
	_, err = r.l.UserRoleSet(keyCtx(admin, adminKeys[1], RoleOperator), UserRoleSetRequest{UserID: 9999, Role: "nonsense"})
	wantKind(t, err, KindSessionRequired, "a key with a role and a user that do not exist")

	for _, sc := range []struct {
		name string
		ctx  context.Context
	}{{"an operator session", passwordCtx(operator, RoleOperator)}, {"a viewer session", passwordCtx(viewer, RoleViewer)}} {
		for _, call := range accountCalls {
			err := call.run(r, sc.ctx, target, ownKey)
			if call.admin {
				wantKind(t, err, KindAdminOnly, sc.name+" calling "+call.name)
			} else if k := KindOf(err); k == KindSessionRequired || k == KindAdminOnly {
				t.Errorf("%s calling %s: kind %s: an own-account action is open to a password session of any role", sc.name, call.name, k)
			}
		}
	}
	// None of the refusals above wrote an event: the only rows are the own-account actions of
	// the operator and the viewer sessions, which are allowed to (their wrong current password
	// writes a signin.failure row, and a lockout row when it locks).
	for _, e := range r.acctEvents("") {
		switch e.Action {
		case "key.create", "key.revoke", "lockout.start", "lockout.hold", "signin.failure":
		default:
			t.Errorf("a refused call wrote the event %+v", e)
		}
	}

	// An admin session reaches every one of them.
	for _, call := range accountCalls {
		if k := KindOf(call.run(r, adminCtx(admin), target, ownKey)); k == KindSessionRequired || k == KindAdminOnly {
			t.Errorf("an admin session calling %s: kind %s", call.name, k)
		}
	}
}

// TestAdminHoldsEveryOperatorPower checks CONTRACT §9 item 80: a call that requires operator
// admits admin, a key of agent scope still does not, and an admin may make the web UI reads.
func TestAdminHoldsEveryOperatorPower(t *testing.T) {
	admin := WithCaller(context.Background(), Caller{Role: RoleAdmin, Auth: AuthPasswordSession, UserID: 1, Agent: "boss"})
	if _, err := operatorFor(admin); err != nil {
		t.Fatalf("an admin was refused an operator call: %v", err)
	}
	agent := WithCaller(context.Background(), Caller{Role: RoleAgent, Agent: "main"})
	wantKind(t, errOf2(operatorFor(agent)), KindOperatorOnly, "an agent on an operator call")
	if _, err := readerFor(admin); err != nil {
		t.Fatalf("an admin was refused a web UI read: %v", err)
	}
	if !isReader(RoleAdmin) || isReader(RoleAgent) {
		t.Error("isReader must admit the admin and refuse the agent")
	}
}

// TestAKeyCallIsAttributedToTheKeysOwner checks DESIGN §5.6.9 and CONTRACT §9 item 89: an event
// written for a call made with a key names the key's owner as the acting user and the key as
// via_key_id; a password session names the user and no key; a server command names neither.
// Rule 13 keeps a key from every account action built so far, so this is checked on the actor
// every event is written through; the key sign-in of phase C writes through the same one.
func TestAKeyCallIsAttributedToTheKeysOwner(t *testing.T) {
	r := newSiRig(t, 0)
	owner := r.addUser("ana", "operator")
	key := r.addKey(owner, "ana-ci", "agent")
	keyCaller, _ := CallerFrom(keyCtx(owner, key, RoleAgent))
	sessCaller, _ := CallerFrom(passwordCtx(owner, RoleOperator))
	r.tx(func(q store.Querier) error {
		for _, a := range []actor{actorOf(keyCaller, "192.0.2.1"), actorOf(sessCaller, "192.0.2.2"), serverActor()} {
			if err := a.emit(context.Background(), q, siT0, "probe", owner, key, nil); err != nil {
				return err
			}
		}
		return nil
	})
	evs := r.acctEvents("probe")
	if len(evs) != 3 {
		t.Fatalf("%d events, want 3", len(evs))
	}
	if e := evs[0]; e.ActorKind != "user" || e.ActorUser.Int64 != owner || e.ViaKey.Int64 != key {
		t.Errorf("a key call = %+v, want the owner as actor and the key as via_key_id", e)
	}
	if e := evs[1]; e.ActorKind != "user" || e.ActorUser.Int64 != owner || e.ViaKey.Valid {
		t.Errorf("a password session = %+v, want the user and no key", e)
	}
	if e := evs[2]; e.ActorKind != "server" || e.ActorUser.Valid || e.ViaKey.Valid {
		t.Errorf("a server command = %+v, want no user and no key", e)
	}
}
