package store

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// ErrSessionRefused is returned, wrapped, by CreateUserSession when the user row no
// longer allows the sign-in it was asked to complete. The wrapped message names which
// condition failed, for tests and logs; a caller must not show it to the person
// signing in, who gets the one error of DESIGN §5.6.4, step 6.
var ErrSessionRefused = errors.New("user session refused")

// The outcomes of a sign-in failure, as the `signin.failure` event names them
// (DESIGN §5.6.4 step 6, §5.6.9).
const (
	OutcomeWrong   = "wrong"
	OutcomeExpired = "expired"
	OutcomeLocked  = "locked"
	OutcomeHeld    = "held"
)

// SessionRefusal is the error CreateUserSession returns when it refuses. It matches
// ErrSessionRefused with errors.Is and is read with errors.As, so the caller learns the
// outcome with no string parsing. The failure it leads to (DESIGN §5.6.4 step 6) is written
// in a new transaction, which re-reads the user there and works the lock state out from
// that row with SetUserLockStateIf; User below is not what that write is made against.
//
// Outcome is one of the Outcome constants. Locked, held and expired (an expired or used
// one-time password) map to their own; a changed hash (the typed value was right for the
// hash that was read, typically the old password after a reset), a disabled user and a
// vanished user map to OutcomeWrong, since DESIGN names no other value for them. Core
// may choose differently. User is the row as the rolled-back transaction read it: use it
// for the user's id, not as the state a failure is written from. Found is false, and User
// is zero, when there is no such row. Reason is for tests and logs only.
type SessionRefusal struct {
	Outcome string
	User    UserInfo
	Found   bool
	Reason  string
}

// Error returns the reason wrapped in the ErrSessionRefused text.
func (e *SessionRefusal) Error() string {
	return fmt.Sprintf("store: %s: %s", e.Reason, ErrSessionRefused)
}

// Unwrap lets errors.Is(err, ErrSessionRefused) match.
func (e *SessionRefusal) Unwrap() error { return ErrSessionRefused }

// UserRehash is a new hash for the password a sign-in has just verified, computed
// before the session transaction opened (DESIGN §5.6.2).
type UserRehash struct {
	PasswordHash    string
	HashMemoryKiB   int
	HashIterations  int
	HashParallelism int
}

// UserSessionAttempt is the sign-in that CreateUserSession completes or refuses.
//
// UserID and VerifiedHash name the user and the exact stored hash string the
// verification ran against (step 4 of DESIGN §5.6.4). Now is the instant the lock,
// the one-time password's expiry and the session are judged at. Session is the new
// row, whose KeyID and UserID the function sets itself. Rehash, when not nil, is
// written if the stored hash is still VerifiedHash; no row changed is not a failure.
// PreviousTokenHash, when not empty, is the session the browser already held, which
// is deleted with the new one made (DESIGN §5.6.5, rotation).
type UserSessionAttempt struct {
	UserID            int64
	VerifiedHash      string
	Now               time.Time
	Session           UISessionNew
	Rehash            *UserRehash
	PreviousTokenHash string
}

// CreateUserSession is the session transaction of DESIGN §5.6.4, step 7. It reads the
// user row again and makes the session only if all of these hold in this transaction:
//
//   - the row still has the stored hash that was verified (a reset or a password
//     change writes a new salt, so even the same password typed again never matches);
//   - the user is enabled;
//   - the user is not locked (locked_until is not after Now);
//   - the user is not held;
//   - for a one-time password (temp_expires_at is set), the conditional update of
//     DESIGN §5.6.7 changes exactly one row: the hash is the verified one, the
//     password is unconsumed and has not expired at Now.
//
// Each check is read, and the one write that can fail, the one-time consume, comes
// after every read-only check, so a refusal has written nothing. When any condition
// fails it returns a *SessionRefusal (which matches ErrSessionRefused) carrying the row
// as read and the outcome; the caller then rolls the
// transaction back (returning the error from WithTx does that), so no session is made,
// nothing is consumed, and a new one-time password left by a reset stays unconsumed. A
// refusal does not move a counter: the failure's own writes are made in a separate
// transaction (DESIGN §5.6.4, step 6).
//
// On success, in the same transaction: the lock counters and the run count are
// cleared (a good sign-in sets them to 0); Rehash is written, conditional on the
// verified hash; the previous session is deleted; and the new user session is
// inserted. Writing the signin.success event is the caller's, with InsertAccountEvent
// on the same q, so it commits with the session.
//
// The test hook DESIGN names (called after the first decision and before this
// transaction opens, a no-op in the server) belongs to the sign-in in core, which
// opens the transaction; the store has none.
//
// Write function: call it through WithTx. Any other error is a failure of the store.
func CreateUserSession(ctx context.Context, q Querier, a UserSessionAttempt) error {
	u, err := GetUserByID(ctx, q, a.UserID)
	if errors.Is(err, ErrNotFound) {
		return &SessionRefusal{Outcome: OutcomeWrong, Reason: "the user is gone"}
	}
	if err != nil {
		return err
	}
	switch {
	case u.PasswordHash != a.VerifiedHash:
		return sessionRefused(u, OutcomeWrong, "the stored hash is not the one verified")
	case u.DisabledAt != nil:
		return sessionRefused(u, OutcomeWrong, "the user is disabled")
	case u.LockedUntil != nil && u.LockedUntil.After(a.Now):
		return sessionRefused(u, OutcomeLocked, "the user is locked")
	case u.HeldAt != nil:
		return sessionRefused(u, OutcomeHeld, "the user is held")
	}
	if u.TempExpiresAt != nil {
		// A one-time password: consume it, carrying the verified hash, so two sign-ins
		// with it cannot both win and a reset since the verification is not undone.
		res, err := q.ExecContext(ctx, `UPDATE users SET temp_consumed_at = ?
			WHERE id = ? AND password_hash = ? AND temp_consumed_at IS NULL AND temp_expires_at > ?`,
			formatTime(a.Now), a.UserID, a.VerifiedHash, formatTime(a.Now))
		if err != nil {
			return fmt.Errorf("store: consume one-time password: %w", err)
		}
		changed, err := oneRowChanged(res, "consume one-time password")
		if err != nil {
			return err
		}
		if !changed {
			return sessionRefused(u, OutcomeExpired, "the one-time password is used or expired")
		}
	}
	if _, err := q.ExecContext(ctx, `UPDATE users SET failed_count = 0, last_failed_at = NULL, locked_until = NULL,
		run_failed_count = 0 WHERE id = ?`, a.UserID); err != nil {
		return fmt.Errorf("store: clear lock counters: %w", err)
	}
	if a.Rehash != nil {
		// The sign-in stands whether or not this changes a row, so the result is ignored.
		if _, err := RehashUserPassword(ctx, q, a.UserID, a.VerifiedHash, a.Rehash.PasswordHash,
			a.Rehash.HashMemoryKiB, a.Rehash.HashIterations, a.Rehash.HashParallelism, a.Now); err != nil {
			return err
		}
	}
	if a.PreviousTokenHash != "" {
		if err := DeleteUISession(ctx, q, a.PreviousTokenHash); err != nil {
			return err
		}
	}
	s := a.Session
	s.KeyID, s.UserID = 0, a.UserID
	return CreateUISession(ctx, q, s)
}

// sessionRefused returns the refusal of CreateUserSession for the row u as read, with
// the outcome and the reason.
func sessionRefused(u UserInfo, outcome, reason string) error {
	return &SessionRefusal{Outcome: outcome, User: u, Found: true, Reason: reason}
}
