package core

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/djm56/cairnbook/internal/auth"
	"github.com/djm56/cairnbook/internal/store"
)

// This file holds what every account action shares: who the caller is (rule 13), the actor an
// audit event names, and the one place a new password is hashed (DESIGN §5.6.2, §5.6.8,
// §5.6.9).

// sessionFor returns the caller of an own-account action: a user who signed in with a
// password, of any role. This check comes before every other check of the call (CONTRACT
// §1.2). An API key of any scope, an admin owner's key included, and a caller whose way in is
// not known are session_required, so a missing value never opens an action (rule 13).
func sessionFor(ctx context.Context) (Caller, error) {
	c, ok := CallerFrom(ctx)
	if !ok || c.Auth != AuthPasswordSession || c.UserID == 0 {
		return c, SessionRequired("this action needs a signed-in password session: an API key cannot make it")
	}
	return c, nil
}

// adminFor returns the caller of an admin action: a password session whose role is admin.
// session_required is checked first, then admin_only, both before every other check (CONTRACT
// §1.2). The role here is the adapter's; the action reads the user again inside its
// transaction (requireActor), so a role that has changed since the session was read does not
// stand.
func adminFor(ctx context.Context) (Caller, error) {
	c, err := sessionFor(ctx)
	if err != nil {
		return c, err
	}
	if c.Role != RoleAdmin {
		return c, AdminOnly("this action is for an admin")
	}
	return c, nil
}

// requireActor reads the user who makes the call, inside the write transaction of the action,
// and refuses the call when that user is gone or disabled (session_required: the session has
// ended) or, for an admin action, is no longer an admin (admin_only). It is the second half of
// rule 13's third place: the adapter's word about the role is checked against the row.
//
// A user whose row still says must_change is in the forced-change state, which reaches only the
// password change (DESIGN §5.6.5, CONTRACT §9 item 84): every call that goes through here is
// refused for that user, an admin's included. PasswordChange does not call this, so it is the
// one call that stays open.
func requireActor(ctx context.Context, q store.Querier, c Caller, admin bool) (store.UserInfo, error) {
	u, err := store.GetUserByID(ctx, q, c.UserID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && u.DisabledAt != nil) {
		return u, SessionRequired("the session has ended: sign in again")
	}
	if err != nil {
		return u, err
	}
	if u.MustChange {
		return u, Refused("this session can only set a new password: change it first")
	}
	if admin && u.Role != string(RoleAdmin) {
		return u, AdminOnly("this action is for an admin")
	}
	return u, nil
}

// actor is who an account event names (DESIGN §5.6.9): its kind (user, server for a server
// command, anonymous for a failed sign-in), the acting user, the key the call was made with,
// and the client address.
type actor struct {
	kind   string
	userID int64
	keyID  int64
	addr   string
}

// actorOf returns the actor of a call made by c. A password session is the user. A call made
// with a key is attributed to the key's owner, with the key's id beside it, so the event names
// a person and the key that carried the call (DESIGN §5.6.9, CONTRACT §9 item 89).
func actorOf(c Caller, addr string) actor {
	a := actor{kind: "user", userID: c.UserID, addr: addr}
	if c.Auth == AuthKey {
		a.keyID = c.KeyID
	}
	return a
}

// serverActor is the actor of a server command, which runs on the host with no caller.
func serverActor() actor { return actor{kind: "server"} }

// emit appends one account event as a, at the given time, in the transaction of q. detail is a
// small map that must never hold a password, a key, a hash or a typed username; nil writes
// none. targetUser and targetKey are ids, 0 for none.
func (a actor) emit(ctx context.Context, q store.Querier, at time.Time, action string, targetUser, targetKey int64, detail map[string]any) error {
	text := ""
	if detail != nil {
		b, err := json.Marshal(detail)
		if err != nil {
			return err
		}
		text = string(b)
	}
	return store.InsertAccountEvent(ctx, q, store.AccountEventNew{
		OccurredAt: at, ActorKind: a.kind, ActorUserID: a.userID, ViaKeyID: a.keyID, Action: action,
		TargetUserID: targetUser, TargetKeyID: targetKey, RemoteAddr: a.addr, Detail: text,
	})
}

// hashNewLocked hashes password under the current parameters and returns the hash with its
// parameters. The caller holds a hash slot: this is the hash a creation, a reset or a password
// change computes before its transaction opens. The trace event is "hash:new".
func (a *accounts) hashNewLocked(password string) (*store.UserRehash, error) {
	a.tr("hash:new")
	h, err := auth.HashPassword(password, a.params)
	if err != nil {
		return nil, err
	}
	return &store.UserRehash{PasswordHash: h, HashMemoryKiB: a.params.MemoryKiB,
		HashIterations: a.params.Iterations, HashParallelism: a.params.Parallelism}, nil
}

// hashNew takes a hash slot, hashes password in it, and gives the slot back, so the caller opens
// its transaction after the last hash and with no slot held (DESIGN §5.6.2). It takes no gate:
// a creation and a reset take none (DESIGN §5.6.8). It returns ErrSignInBusy when too many
// wait, and the context's error when ctx ends first.
func (a *accounts) hashNew(ctx context.Context, password string) (*store.UserRehash, error) {
	release, err := a.adm.acquireSlot(ctx)
	if err != nil {
		return nil, err
	}
	a.tr("slot")
	defer func() {
		a.tr("slot-done")
		release()
	}()
	return a.hashNewLocked(password)
}
