package core

import (
	"context"
	"errors"
	"time"

	"github.com/djm56/cairnbook/internal/auth"
	"github.com/djm56/cairnbook/internal/store"
)

// PasswordChangeRequest is a user's change of their own password (DESIGN §5.6.8).
//
// CurrentPassword is the password now; it is checked on a normal change and ignored in the
// forced-change state (a session that has just proved a one-time password asks for no current
// one, DESIGN §5.6.7). NewPassword must pass the policy (CheckPassword). SessionToken is the
// token of the session that makes the change, which is kept and given a new token; empty keeps
// no session, so every session of the user ends. RemoteAddr is the client's address, for the
// audit row.
type PasswordChangeRequest struct {
	CurrentPassword string
	NewPassword     string
	SessionToken    string
	RemoteAddr      string
}

// PasswordChangeResult is a good change: the new token of the session that made it, to set in
// the browser's cookie (empty when the request named no session), and its absolute end, which a
// change does not move.
type PasswordChangeResult struct {
	Token     string
	ExpiresAt time.Time
}

// errChangeRefused is what the write transaction of a password change returns when the row is
// no longer what the verification read; the change then answers as a wrong password.
var errChangeRefused = errors.New("core: the account changed under the password change")

// PasswordChange changes the password of the signed-in user (own-account action, password
// session of any role; an API key of any scope is session_required). The order is the one lock
// order of DESIGN §5.6.2:
//
//  1. The user's gate, then one hash slot. In the slot the current password is verified (against
//     the user's own hash, or against the dummy hash when the account is locked, held or
//     disabled, or the typed value is empty or over 128 bytes) and, only if it passed, the new
//     password is hashed. The slot is given back; only then does the write transaction open.
//  2. A wrong current password, and a locked or held account (answered from the dummy, the
//     operator's answer (a) to question 9), are the one error PasswordRefused. A wrong current
//     password against an account that is neither locked nor held moves failed_count and
//     run_failed_count and writes lockout.start or lockout.hold as a sign-in failure does, in a
//     transaction of its own. A locked or held account's refusal moves neither. A good check does
//     not clear run_failed_count: only a sign-in does.
//  3. The transaction re-reads the row. The change is written only if the stored hash is still
//     the verified one, the user is enabled, and (normal change) neither locked nor held;
//     otherwise nothing is written and the answer is PasswordRefused, with failed_count moved
//     as a sign-in refusal at the session transaction moves it (run_failed_count never).
//  4. On success, in that transaction: the new hash, must_change and the one-time columns
//     cleared, the user's other sessions deleted, the presented session's token rotated, and a
//     password.change event. Lock and hold counters are left alone.
//
// Errors: session_required; invalid for a new password that breaks the policy (checked before
// anything is hashed); PasswordRefused; ErrSignInBusy when too many wait.
func (l *Local) PasswordChange(ctx context.Context, req PasswordChangeRequest) (*PasswordChangeResult, error) {
	c, err := sessionFor(ctx)
	if err != nil {
		return nil, err
	}
	// The username is needed for the policy and the gate, and it never changes. The row is read
	// again below, holding the gate.
	named, err := store.GetUserByID(ctx, l.st, c.UserID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && named.DisabledAt != nil) {
		return nil, SessionRequired("the session has ended: sign in again")
	}
	if err != nil {
		return nil, err
	}
	if err := CheckPassword(req.NewPassword, named.Username); err != nil {
		return nil, err
	}
	a, err := l.accounts()
	if err != nil {
		return nil, err
	}
	releaseGate, err := a.adm.acquireGate(ctx, a.adm.gateIndex(named.Username))
	if err != nil {
		return nil, err
	}
	a.tr("gate")
	defer func() {
		a.tr("gate-release")
		releaseGate()
	}()
	u, err := store.GetUserByID(ctx, l.st, c.UserID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && u.DisabledAt != nil) {
		return nil, SessionRequired("the session has ended: sign in again")
	}
	if err != nil {
		return nil, err
	}
	forced := u.MustChange

	var fresh *store.UserRehash
	if forced {
		// No current password is asked for, so there is nothing to verify: one hash, in a slot.
		if fresh, err = a.hashNew(ctx, req.NewPassword); err != nil {
			return nil, err
		}
	} else {
		plan := changePlan(u, l.now(), req.CurrentPassword)
		h, err := a.hashPhaseFor(ctx, plan, u, req.NewPassword)
		if err != nil {
			return nil, err
		}
		if !plan.real || !h.ok {
			wctx, cancel := writeContext(ctx)
			defer cancel()
			return nil, a.refuseChange(wctx, c, req.RemoteAddr, u.ID, plan.real)
		}
		fresh = h.fresh
		if a.afterVerify != nil {
			a.afterVerify()
		}
	}

	wctx, cancel := writeContext(ctx)
	defer cancel()
	newToken, err := auth.NewToken()
	if err != nil {
		return nil, err
	}
	out := &PasswordChangeResult{}
	err = l.st.WithTx(wctx, func(q store.Querier) error {
		a.tr("tx-begin")
		now := l.now()
		cur, err := store.GetUserByID(wctx, q, u.ID)
		if errors.Is(err, store.ErrNotFound) {
			return errChangeRefused
		}
		if err != nil {
			return err
		}
		if cur.PasswordHash != u.PasswordHash || cur.DisabledAt != nil || (!forced && (locked(cur, now) || held(cur))) {
			return errChangeRefused
		}
		ok, err := store.SetUserPassword(wctx, q, u.ID, store.UserPasswordSet{
			PasswordHash: fresh.PasswordHash, HashMemoryKiB: fresh.HashMemoryKiB, HashIterations: fresh.HashIterations,
			HashParallelism: fresh.HashParallelism, ExpectHash: u.PasswordHash, At: now,
		})
		if err != nil {
			return err
		}
		if !ok {
			return errChangeRefused
		}
		ended, err := l.rotateSession(wctx, q, u.ID, req.SessionToken, newToken, now, out)
		if err != nil {
			return err
		}
		mode := "normal"
		if forced {
			mode = "forced"
		}
		return actorOf(c, req.RemoteAddr).emit(wctx, q, now, "password.change", u.ID, 0, map[string]any{
			"mode": mode, "sessions_ended": ended,
		})
	})
	a.tr("tx-end")
	if errors.Is(err, errChangeRefused) {
		if forced {
			return nil, PasswordRefused()
		}
		return nil, a.refuseChange(wctx, c, req.RemoteAddr, u.ID, false)
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}

// changePlan decides what the one verification of a password change runs against: the user's own
// hash when the account is enabled, not locked and not held and the typed current password has a
// usable shape (not empty, at most 128 bytes), the dummy hash otherwise. real says whether it is
// a check of the account's own hash, the only one whose failure adds to run_failed_count.
func changePlan(u store.UserInfo, now time.Time, typed string) verification {
	shapeOK := typed != "" && len(typed) <= auth.MaxPasswordBytes
	plan := planVerification(u, true, now, typed, shapeOK)
	if !shapeOK {
		plan.real = false
	}
	return plan
}

// refuseChange writes the failure of a refused password change in a transaction of its own and
// returns PasswordRefused. real is set for a failed check of the account's own hash. The
// counters move as a sign-in failure moves them (moveCounters), and the lockout events are
// written as the user; no signin.failure row is written, since this is not a sign-in. A failure
// of the write itself is returned instead.
func (a *accounts) refuseChange(ctx context.Context, c Caller, addr string, userID int64, real bool) error {
	err := a.l.st.WithTx(ctx, func(q store.Querier) error {
		a.tr("tx-begin")
		_, err := a.moveCounters(ctx, q, a.l.now(), userID, real, actorOf(c, addr))
		return err
	})
	a.tr("tx-end")
	if err != nil {
		return err
	}
	return PasswordRefused()
}

// rotateSession ends the user's other sessions and gives the session that made the change a new
// token, in the transaction of the change (DESIGN §5.6.5). The presented token is kept only if
// it is a session of this user; any other value, or none, keeps no session and every session of
// the user ends. A rotated session keeps its created and absolute end times. It sets out.Token
// and out.ExpiresAt, and returns how many sessions it deleted.
func (l *Local) rotateSession(ctx context.Context, q store.Querier, userID int64, presented, newToken string, now time.Time, out *PasswordChangeResult) (int64, error) {
	keep := ""
	var rotate *store.UISessionInfo
	if presented != "" {
		hash := auth.HashToken(presented)
		s, err := store.ReadUISession(ctx, q, hash)
		switch {
		case err == nil && s.UserID == userID:
			keep, rotate = hash, &s
		case err != nil && !errors.Is(err, store.ErrNotFound):
			return 0, err
		}
	}
	ended, err := store.DeleteUserSessions(ctx, q, userID, keep)
	if err != nil {
		return 0, err
	}
	if rotate == nil {
		return ended, nil
	}
	if err := store.DeleteUISession(ctx, q, keep); err != nil {
		return 0, err
	}
	if err := store.CreateUISession(ctx, q, store.UISessionNew{
		TokenHash: auth.HashToken(newToken), UserID: userID, CreatedAt: rotate.CreatedAt,
		ExpiresAt: rotate.ExpiresAt, LastSeenAt: now,
	}); err != nil {
		return 0, err
	}
	out.Token, out.ExpiresAt = newToken, rotate.ExpiresAt
	return ended, nil
}
