package core

import (
	"context"
	"errors"
	"time"

	"github.com/djm56/cairnbook/internal/auth"
	"github.com/djm56/cairnbook/internal/store"
)

// The user actions of DESIGN §5.6: create, reset a password, unlock, disable, enable and
// change a role. Local implements them; they join Service with the UI that uses them (M6.6
// phases C and D), as UserSignIn does, so the adapters of Service are not changed here.
//
// The admin calls (UserCreate, UserPasswordReset, UserDisable, UserEnable, UserRoleSet) need a
// password session whose user is an admin (rule 13). The server calls (the Server... methods)
// are what the commands of DESIGN §5.6.11 run: they act on the host's database, have no
// caller, and write their events with the actor `server`. Every call that hashes follows the
// one lock order: a hash slot, every hash, the slot given back, and only then the write
// transaction (DESIGN §5.6.2).

// oneTimeLifetime is how long a one-time password lasts (DESIGN §5.6.7).
const oneTimeLifetime = 24 * time.Hour

// UserCreateRequest is an admin's create of a user (DESIGN §5.6.8). The admin supplies no
// password: the server makes a one-time one, and the user's first sign-in forces a change
// (DESIGN §5.6.7). Role is admin, operator or viewer.
type UserCreateRequest struct {
	Username   string
	Role       string
	RemoteAddr string
}

// ServerUserCreateRequest is `cairnbook user add` (DESIGN §5.6.11). Role is admin (the
// command's --admin: the new admin claims every ownerless key), operator or viewer. Password
// is the password the person chose, read by the command from the terminal or standard input,
// and is checked against the policy, an empty one included (so an empty read from standard input
// is refused, never turned into a generated password). Generate asks for a one-time password
// instead (--generate), which the first sign-in forces a change of; it must come with no
// Password. No path makes an account with no password.
type ServerUserCreateRequest struct {
	Username string
	Role     string
	Password string
	Generate bool
}

// UserCreated is the user a create made. OneTimePassword is set only when the server made the
// password, in its display form (four groups of five), and is returned this once, never stored
// and never logged; OneTimeExpiresAt is its end. KeysClaimed is how many ownerless keys the new
// admin took, for `user add --admin`.
type UserCreated struct {
	ID               int64
	Username         string
	Role             string
	OneTimePassword  string
	OneTimeExpiresAt time.Time
	KeysClaimed      int64
}

// userSpec is what createUser makes. caller is the admin of an admin create, nil for a server
// command. claimKeys is set for a server command that makes an admin. generate asks for a
// one-time password made now; otherwise password is the one supplied and must pass the policy.
type userSpec struct {
	username, role, password string
	generate                 bool
	claimKeys                bool
	caller                   *Caller
}

// UserCreate makes a user for an admin (admin call, rule 13). The password is a one-time one
// that the server makes and returns once. It writes the user and a user.create event in one
// transaction, after the hash is computed. Errors: session_required or admin_only before
// anything; invalid for a username that does not fit DESIGN §5.6.1, the reserved name or a
// role that is none of the three; refused when the name is already a username or a key name.
func (l *Local) UserCreate(ctx context.Context, req UserCreateRequest) (*UserCreated, error) {
	c, err := adminFor(ctx)
	if err != nil {
		return nil, err
	}
	return l.createUser(ctx, actorOf(c, req.RemoteAddr), userSpec{username: req.Username, role: req.Role, generate: true, caller: &c})
}

// ServerUserCreate makes a user for `cairnbook user add`. With role admin it also claims every
// key with no owner, revoked ones too, in the same transaction, and writes one keys.claim
// event with the count, so no key without an owner exists afterwards (DESIGN §5.6.11). It
// writes user.create as the actor `server`. Errors are as UserCreate's, and invalid for a
// supplied password that breaks the policy (CheckPassword, an empty one included) and for a
// request that sets both Generate and Password.
func (l *Local) ServerUserCreate(ctx context.Context, req ServerUserCreateRequest) (*UserCreated, error) {
	if req.Generate && req.Password != "" {
		return nil, Invalid("ask for a generated one-time password or supply a password, not both")
	}
	return l.createUser(ctx, serverActor(), userSpec{
		username: req.Username, role: req.Role, password: req.Password, generate: req.Generate,
		claimKeys: req.Role == userRoleAdmin,
	})
}

// createUser is the one creation path: the shape and policy checks, the password (supplied, or
// a one-time one made now), its hash computed in a slot, and then one write transaction that
// checks the name against users and keys, inserts the user, claims keys for a new admin of a
// server command, and writes the events.
func (l *Local) createUser(ctx context.Context, who actor, sp userSpec) (*UserCreated, error) {
	if err := checkNewUsername(sp.username); err != nil {
		return nil, err
	}
	if err := CheckNewUserRole(sp.role); err != nil {
		return nil, err
	}
	oneTime := sp.generate
	if !oneTime {
		if err := CheckPassword(sp.password, sp.username); err != nil {
			return nil, err
		}
	}
	a, err := l.accounts()
	if err != nil {
		return nil, err
	}
	secret, display := sp.password, ""
	if oneTime {
		// The canonical form is what is hashed; the display form is what the admin is shown.
		if secret, display, err = auth.NewOneTimePassword(); err != nil {
			return nil, err
		}
	}
	h, err := a.hashNew(ctx, secret)
	if err != nil {
		return nil, err
	}
	out := &UserCreated{Username: sp.username, Role: sp.role, OneTimePassword: display}
	err = l.st.WithTx(ctx, func(q store.Querier) error {
		a.tr("tx-begin")
		now := l.now()
		var createdBy int64
		if sp.caller != nil {
			if _, err := requireActor(ctx, q, *sp.caller, true); err != nil {
				return err
			}
			createdBy = sp.caller.UserID
		}
		if err := nameFree(ctx, q, sp.username); err != nil {
			return err
		}
		un := store.UserNew{
			Username: sp.username, PasswordHash: h.PasswordHash, HashMemoryKiB: h.HashMemoryKiB,
			HashIterations: h.HashIterations, HashParallelism: h.HashParallelism,
			Role: sp.role, CreatedBy: createdBy, CreatedAt: now,
		}
		if oneTime {
			exp := now.Add(oneTimeLifetime)
			un.MustChange, un.TempExpiresAt = true, &exp
			out.OneTimeExpiresAt = exp
		}
		id, err := store.CreateUser(ctx, q, un)
		if err != nil {
			return err
		}
		out.ID = id
		if err := who.emit(ctx, q, now, "user.create", id, 0, map[string]any{"role": sp.role}); err != nil {
			return err
		}
		if sp.claimKeys {
			n, err := store.ClaimOwnerlessAPIKeys(ctx, q, id)
			if err != nil {
				return err
			}
			out.KeysClaimed = n
			return who.emit(ctx, q, now, "keys.claim", id, 0, map[string]any{"count": n})
		}
		return nil
	})
	a.tr("tx-end")
	if err != nil {
		return nil, err
	}
	return out, nil
}

// UserPasswordResetRequest is an admin's reset of the password of the user UserID.
type UserPasswordResetRequest struct {
	UserID     int64
	RemoteAddr string
}

// PasswordResetResult is a reset's answer: the new one-time password in its display form,
// returned once and never stored or logged, its end, whether the reset lifted a hold, and how
// many of the user's sessions it ended.
type PasswordResetResult struct {
	OneTimePassword string
	ExpiresAt       time.Time
	HoldLifted      bool
	SessionsEnded   int64
}

// UserPasswordReset makes a new one-time password for the user UserID (admin call, rule 13).
// In one transaction, after the hash is computed in a slot and with no gate taken: the new hash,
// the forced change, the end 24 hours ahead, every lockout counter cleared and a hold lifted,
// every session of the user deleted, and a user.password_reset event. It revokes no key. An
// admin cannot do this to themselves (refused): they change their password with the current
// one. Errors: session_required, admin_only, refused, not_found.
func (l *Local) UserPasswordReset(ctx context.Context, req UserPasswordResetRequest) (*PasswordResetResult, error) {
	c, err := adminFor(ctx)
	if err != nil {
		return nil, err
	}
	if req.UserID == c.UserID {
		return nil, Refused("an admin cannot make a one-time password for themselves: change it on the account page with the current one")
	}
	return l.resetPassword(ctx, actorOf(c, req.RemoteAddr), &c, req.UserID, "")
}

// ServerPasswordReset is `cairnbook user reset-password <username>`: the same reset as
// UserPasswordReset for the user with that name, written as the actor `server`. The command
// can reset anyone, an admin included. It is the reset that works when every admin is held
// (DESIGN §5.6.6). Errors: not_found.
func (l *Local) ServerPasswordReset(ctx context.Context, username string) (*PasswordResetResult, error) {
	return l.resetPassword(ctx, serverActor(), nil, 0, username)
}

// resetPassword is the one reset. The target is named by id (an admin) or by name (a server
// command). The one-time password is made and hashed before the transaction opens.
func (l *Local) resetPassword(ctx context.Context, who actor, caller *Caller, id int64, name string) (*PasswordResetResult, error) {
	a, err := l.accounts()
	if err != nil {
		return nil, err
	}
	canonical, display, err := auth.NewOneTimePassword()
	if err != nil {
		return nil, err
	}
	h, err := a.hashNew(ctx, canonical)
	if err != nil {
		return nil, err
	}
	out := &PasswordResetResult{OneTimePassword: display}
	err = l.st.WithTx(ctx, func(q store.Querier) error {
		a.tr("tx-begin")
		now := l.now()
		if caller != nil {
			if _, err := requireActor(ctx, q, *caller, true); err != nil {
				return err
			}
		}
		var u store.UserInfo
		var err error
		if name != "" {
			u, err = store.GetUserByName(ctx, q, name)
		} else {
			u, err = store.GetUserByID(ctx, q, id)
		}
		if errors.Is(err, store.ErrNotFound) {
			return NotFound("there is no such user")
		}
		if err != nil {
			return err
		}
		exp := now.Add(oneTimeLifetime)
		ok, err := store.SetUserPassword(ctx, q, u.ID, store.UserPasswordSet{
			PasswordHash: h.PasswordHash, HashMemoryKiB: h.HashMemoryKiB, HashIterations: h.HashIterations,
			HashParallelism: h.HashParallelism, MustChange: true, TempExpiresAt: &exp, ClearLockout: true, At: now,
		})
		if err != nil {
			return err
		}
		if !ok {
			return NotFound("there is no such user")
		}
		if out.SessionsEnded, err = store.DeleteUserSessions(ctx, q, u.ID, ""); err != nil {
			return err
		}
		out.ExpiresAt, out.HoldLifted = exp, u.HeldAt != nil
		return who.emit(ctx, q, now, "user.password_reset", u.ID, 0, map[string]any{
			"forced_change": true, "hold_lifted": out.HoldLifted, "sessions_ended": out.SessionsEnded,
		})
	})
	a.tr("tx-end")
	if err != nil {
		return nil, err
	}
	return out, nil
}

// UserUnlocked is what `user unlock` found: Held is true when the account is on hold, which
// the unlock leaves in place.
type UserUnlocked struct {
	Held bool
}

// ServerUserUnlock is `cairnbook user unlock <username>` (DESIGN §5.6.6, §5.6.11). It clears
// the timed lock only: failed_count, last_failed_at and locked_until. It does not lift a hold
// and leaves run_failed_count alone: only a reset lifts a hold. It takes no gate and writes a
// user.unlock event as the actor `server`. Errors: not_found.
func (l *Local) ServerUserUnlock(ctx context.Context, username string) (*UserUnlocked, error) {
	out := &UserUnlocked{}
	err := l.st.WithTx(ctx, func(q store.Querier) error {
		u, err := store.GetUserByName(ctx, q, username)
		if errors.Is(err, store.ErrNotFound) {
			return NotFound("there is no user with that name")
		}
		if err != nil {
			return err
		}
		if err := store.ClearUserLock(ctx, q, u.ID); err != nil {
			return err
		}
		out.Held = u.HeldAt != nil
		return serverActor().emit(ctx, q, l.now(), "user.unlock", u.ID, 0, nil)
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// UserSummary is one row of `cairnbook user list` (DESIGN §5.6.11): who a user is and the state of
// the account. It carries no hash, no one-time password and no counter.
type UserSummary struct {
	ID       int64
	Username string
	Role     string
	// Disabled is true for a disabled user.
	Disabled bool
	// LockedUntil is the end of the timed lock, set only while the lock is in force now.
	LockedUntil *time.Time
	// Held is true while the account is on hold (DESIGN §5.6.6): only a password reset lifts it.
	Held bool
	// MustChange is true while the user must set a new password (a one-time password is in force).
	MustChange bool
	CreatedAt  time.Time
	// CreatedBy is the id of the admin who made the user, or 0 for a user a server command made.
	CreatedBy int64
}

// ServerUserList is `cairnbook user list`: every user, disabled ones included, in the order they
// were made. It is a read: it writes no event and takes no gate. A timed lock that has ended is
// not reported as locked. Errors: none a caller can act on.
func (l *Local) ServerUserList(ctx context.Context) ([]UserSummary, error) {
	var rows []store.UserInfo
	err := l.st.WithReadTx(ctx, func(q store.Querier) error {
		var err error
		rows, err = store.ListUsers(ctx, q)
		return err
	})
	if err != nil {
		return nil, err
	}
	return summarizeUsers(rows, l.now()), nil
}

// summarizeUsers turns store rows into the summaries of the user lists, as of now: a timed lock
// that has ended is not reported. It drops the hash, the one-time password and every counter.
func summarizeUsers(rows []store.UserInfo, now time.Time) []UserSummary {
	out := make([]UserSummary, 0, len(rows))
	for _, u := range rows {
		s := UserSummary{
			ID: u.ID, Username: u.Username, Role: u.Role, Disabled: u.DisabledAt != nil,
			Held: u.HeldAt != nil, MustChange: u.MustChange, CreatedAt: u.CreatedAt, CreatedBy: u.CreatedBy,
		}
		if u.LockedUntil != nil && u.LockedUntil.After(now) {
			until := *u.LockedUntil
			s.LockedUntil = &until
		}
		out = append(out, s)
	}
	return out
}

// UserList is the admin page's list (admin call, rule 13): every user, disabled ones included,
// in the order they were made, with the same summary as `user list`. The caller is read again
// inside the read transaction, so a user who is gone, disabled or no longer an admin is refused.
// It writes nothing. Errors: session_required, admin_only.
func (l *Local) UserList(ctx context.Context) ([]UserSummary, error) {
	c, err := adminFor(ctx)
	if err != nil {
		return nil, err
	}
	var rows []store.UserInfo
	err = l.st.WithReadTx(ctx, func(q store.Querier) error {
		if _, err := requireActor(ctx, q, c, true); err != nil {
			return err
		}
		rows, err = store.ListUsers(ctx, q)
		return err
	})
	if err != nil {
		return nil, err
	}
	return summarizeUsers(rows, l.now()), nil
}

// UserDisableRequest is an admin's disable of the user UserID.
type UserDisableRequest struct {
	UserID     int64
	RemoteAddr string
}

// UserEnableRequest is an admin's enable of the user UserID.
type UserEnableRequest struct {
	UserID     int64
	RemoteAddr string
}

// UserRoleSetRequest is an admin's role change of the user UserID to Role.
type UserRoleSetRequest struct {
	UserID     int64
	Role       string
	RemoteAddr string
}

// UserChanged counts what a disable or a role change ended in the same transaction: the keys it
// revoked and the sessions of the user it deleted.
type UserChanged struct {
	KeysRevoked   int64
	SessionsEnded int64
}

// refuseLastAdmin refuses, inside the write transaction of a disable or a demotion, a change
// that would leave no enabled admin. The count and the write share one BEGIN IMMEDIATE
// transaction, so two admins cannot disable or demote each other at once (DESIGN §5.6.8,
// CONTRACT §9 item 88). It applies only to an enabled admin: a disabled admin is not counted,
// and changing a non-admin never matters. An admin may disable or demote themselves when
// another enabled admin exists.
func refuseLastAdmin(ctx context.Context, q store.Querier, target store.UserInfo) error {
	if target.Role != userRoleAdmin || target.DisabledAt != nil {
		return nil
	}
	n, err := store.CountEnabledAdmins(ctx, q)
	if err != nil {
		return err
	}
	if n <= 1 {
		return Refused("the last enabled admin cannot be disabled or demoted: make another admin first")
	}
	return nil
}

// UserDisable disables the user UserID (admin call, rule 13). In one transaction: the last
// enabled admin is refused, the user is disabled, every key the user owns is revoked, every
// session of the user is deleted, and a user.disable event is written (DESIGN §5.6.3,
// §5.6.5, §5.6.8). A disabled user is never deleted, and enabling again restores
// no key. Errors: session_required, admin_only, not_found, and refused for a user already
// disabled or the last enabled admin.
func (l *Local) UserDisable(ctx context.Context, req UserDisableRequest) (*UserChanged, error) {
	c, err := adminFor(ctx)
	if err != nil {
		return nil, err
	}
	out := &UserChanged{}
	err = l.st.WithTx(ctx, func(q store.Querier) error {
		now := l.now()
		u, err := l.adminTarget(ctx, q, c, req.UserID)
		if err != nil {
			return err
		}
		if u.DisabledAt != nil {
			return Refused("this user is already disabled")
		}
		if err := refuseLastAdmin(ctx, q, u); err != nil {
			return err
		}
		if err := store.DisableUser(ctx, q, u.ID, now); err != nil {
			return err
		}
		if out.KeysRevoked, err = store.RevokeOwnerKeys(ctx, q, u.ID, nil, now); err != nil {
			return err
		}
		if out.SessionsEnded, err = store.DeleteUserSessions(ctx, q, u.ID, ""); err != nil {
			return err
		}
		return actorOf(c, req.RemoteAddr).emit(ctx, q, now, "user.disable", u.ID, 0, map[string]any{
			"keys_revoked": out.KeysRevoked, "sessions_ended": out.SessionsEnded,
		})
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// UserEnable enables the user UserID again (admin call, rule 13). It restores no key and no
// session: the user signs in and makes new keys. It writes a user.enable event. Errors:
// session_required, admin_only, not_found, and refused for a user who is not disabled.
func (l *Local) UserEnable(ctx context.Context, req UserEnableRequest) error {
	c, err := adminFor(ctx)
	if err != nil {
		return err
	}
	return l.st.WithTx(ctx, func(q store.Querier) error {
		now := l.now()
		u, err := l.adminTarget(ctx, q, c, req.UserID)
		if err != nil {
			return err
		}
		if u.DisabledAt == nil {
			return Refused("this user is not disabled")
		}
		if err := store.EnableUser(ctx, q, u.ID, now); err != nil {
			return err
		}
		return actorOf(c, req.RemoteAddr).emit(ctx, q, now, "user.enable", u.ID, 0, nil)
	})
}

// UserRoleSet changes the role of the user UserID (admin call, rule 13). In one transaction: a
// demotion of the last enabled admin is refused, the role is set, every key whose scope the new
// role's row of the creation matrix does not allow is revoked (keys it allows keep working),
// every session of the user is deleted, and a user.role_set event is written. Errors:
// session_required, admin_only, invalid for a role that is none of the three, not_found, and
// refused for the role the user already has or the last enabled admin.
func (l *Local) UserRoleSet(ctx context.Context, req UserRoleSetRequest) (*UserChanged, error) {
	c, err := adminFor(ctx)
	if err != nil {
		return nil, err
	}
	if !validUserRole(req.Role) {
		return nil, Invalid("the role must be admin, operator or viewer")
	}
	out := &UserChanged{}
	err = l.st.WithTx(ctx, func(q store.Querier) error {
		now := l.now()
		u, err := l.adminTarget(ctx, q, c, req.UserID)
		if err != nil {
			return err
		}
		if u.Role == req.Role {
			return Refused("the user already has that role")
		}
		if req.Role != userRoleAdmin {
			if err := refuseLastAdmin(ctx, q, u); err != nil {
				return err
			}
		}
		if err := store.SetUserRole(ctx, q, u.ID, req.Role, now); err != nil {
			return err
		}
		if out.KeysRevoked, err = store.RevokeOwnerKeys(ctx, q, u.ID, keptScopes(req.Role), now); err != nil {
			return err
		}
		if out.SessionsEnded, err = store.DeleteUserSessions(ctx, q, u.ID, ""); err != nil {
			return err
		}
		return actorOf(c, req.RemoteAddr).emit(ctx, q, now, "user.role_set", u.ID, 0, map[string]any{
			"old": u.Role, "new": req.Role, "keys_revoked": out.KeysRevoked, "sessions_ended": out.SessionsEnded,
		})
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// adminTarget runs the checks every admin change of one user starts its transaction with: the
// caller is still an enabled admin (requireActor), and the user the call names exists.
func (l *Local) adminTarget(ctx context.Context, q store.Querier, c Caller, id int64) (store.UserInfo, error) {
	if _, err := requireActor(ctx, q, c, true); err != nil {
		return store.UserInfo{}, err
	}
	u, err := store.GetUserByID(ctx, q, id)
	if errors.Is(err, store.ErrNotFound) {
		return u, NotFound("there is no such user")
	}
	return u, err
}
