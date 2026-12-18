package core

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/auth"
	"github.com/djm56/cairnbook/internal/store"
)

// Helpers of the account action tests, on top of the sign-in rig (signin_rig_test.go).

// passwordCtx is the context of a signed-in password session for user id with the given role.
func passwordCtx(id int64, role Role) context.Context {
	return WithCaller(context.Background(), Caller{Role: role, Auth: AuthPasswordSession, UserID: id, Agent: "someone"})
}

// adminCtx is the context of an admin's password session.
func adminCtx(id int64) context.Context { return passwordCtx(id, RoleAdmin) }

// keyCtx is the context of a call made with a key of the given scope, owned by ownerID (0 for no
// owner) and with id keyID. The role is the key's scope, as the resolver gives it.
func keyCtx(ownerID, keyID int64, scope Role) context.Context {
	return WithCaller(context.Background(), Caller{Role: scope, Auth: AuthKey, UserID: ownerID, KeyID: keyID, Agent: "a-key"})
}

// session makes a UI session for user id with the given token, as a sign-in would.
func (r *siRig) session(id int64, token string) {
	r.t.Helper()
	now := r.clk.now()
	r.tx(func(q store.Querier) error {
		return store.CreateUISession(context.Background(), q, store.UISessionNew{
			TokenHash: auth.HashToken(token), UserID: id, CreatedAt: now,
			ExpiresAt: now.Add(auth.SessionAbsolute), LastSeenAt: now,
		})
	})
}

// hasSession reports whether a session with the token exists.
func (r *siRig) hasSession(token string) bool {
	r.t.Helper()
	var n int
	if err := r.st.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM ui_sessions WHERE token_hash = ?`,
		auth.HashToken(token)).Scan(&n); err != nil {
		r.t.Fatal(err)
	}
	return n == 1
}

// addKey makes a key for the owner (0 for none) and returns its id.
func (r *siRig) addKey(owner int64, name, scope string) int64 {
	r.t.Helper()
	var id int64
	r.tx(func(q store.Querier) error {
		var err error
		id, err = store.AddAPIKey(context.Background(), q, store.APIKeyNew{
			Name: name, Hash: auth.HashKey(name), Scope: scope, OwnerID: owner, CreatedAt: r.clk.now(),
		})
		return err
	})
	return id
}

// key reads a key by id.
func (r *siRig) key(id int64) store.APIKeyInfo {
	r.t.Helper()
	k, err := store.GetAPIKeyByID(context.Background(), r.st, id)
	if err != nil {
		r.t.Fatal(err)
	}
	return k
}

// acctEvent is one account_events row with every column the action tests check.
type acctEvent struct {
	Action     string
	ActorKind  string
	ActorUser  sql.NullInt64
	ViaKey     sql.NullInt64
	TargetUser sql.NullInt64
	TargetKey  sql.NullInt64
	Detail     string
}

// acctEvents returns the account events of the action, in order ("" for every event).
func (r *siRig) acctEvents(action string) []acctEvent {
	r.t.Helper()
	q := `SELECT action, actor_kind, actor_user_id, via_key_id, target_user_id, target_key_id, detail FROM account_events`
	var args []any
	if action != "" {
		q += ` WHERE action = ?`
		args = append(args, action)
	}
	rows, err := r.st.QueryContext(context.Background(), q+` ORDER BY id`, args...)
	if err != nil {
		r.t.Fatal(err)
	}
	defer rows.Close()
	var out []acctEvent
	for rows.Next() {
		var e acctEvent
		if err := rows.Scan(&e.Action, &e.ActorKind, &e.ActorUser, &e.ViaKey, &e.TargetUser, &e.TargetKey, &e.Detail); err != nil {
			r.t.Fatal(err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		r.t.Fatal(err)
	}
	return out
}

// oneEvent returns the only event of the action, failing the test unless there is exactly one.
func (r *siRig) oneEvent(action string) acctEvent {
	r.t.Helper()
	ev := r.acctEvents(action)
	if len(ev) != 1 {
		r.t.Fatalf("%d %s events, want exactly one: %+v", len(ev), action, ev)
	}
	return ev[0]
}

// wantKind fails the test unless err is an *Error of the kind.
func wantKind(t *testing.T, err error, kind Kind, what string) {
	t.Helper()
	if KindOf(err) != kind {
		t.Fatalf("%s: err = %v, want kind %s", what, err, kind)
	}
}

// signInOK signs name in with pw from a fresh address and fails the test unless it works.
func (r *siRig) signInOK(name, pw string) *UserSignInResult {
	r.t.Helper()
	res, err := r.signInFresh(name, pw)
	if err != nil {
		r.t.Fatalf("sign-in of %s: %v", name, err)
	}
	return res
}

// after moves the fake clock on by d.
func (r *siRig) after(d time.Duration) { r.clk.advance(d) }
