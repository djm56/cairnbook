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
// fails it returns an error that wraps ErrSessionRefused; the caller then rolls the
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
		return sessionRefused("the user is gone")
	}
	if err != nil {
		return err
	}
	switch {
	case u.PasswordHash != a.VerifiedHash:
		return sessionRefused("the stored hash is not the one verified")
	case u.DisabledAt != nil:
		return sessionRefused("the user is disabled")
	case u.LockedUntil != nil && u.LockedUntil.After(a.Now):
		return sessionRefused("the user is locked")
	case u.HeldAt != nil:
		return sessionRefused("the user is held")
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
			return sessionRefused("the one-time password is used or expired")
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

// sessionRefused returns the refusal of CreateUserSession for reason.
func sessionRefused(reason string) error {
	return fmt.Errorf("store: %s: %w", reason, ErrSessionRefused)
}
