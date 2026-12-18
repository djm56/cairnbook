package core

import (
	"time"

	"github.com/djm56/cairnbook/internal/store"
)

// The lock and the hold (DESIGN §5.6.6). They are two different things: the lock is
// time-based and ends by itself; the hold never ends by itself and only a password reset
// lifts it.
const (
	// lockFromFailure is the failure from which an account is locked: the 5th in a row.
	lockFromFailure = 5
	// holdAtRun is the failed real verifications in a row that put an account on hold.
	holdAtRun = 100
	// failedCountRestart is how long without a failure restarts failed_count's schedule.
	// It never clears run_failed_count.
	failedCountRestart = 24 * time.Hour
)

// lockDelay returns how long the account locks for at its nth consecutive failure:
// 30 s x 2^(n-5) for n from 5 to 9 (30 s, 1, 2, 4 and 8 minutes), then 15 minutes for the
// 10th and every one after. It returns 0 for n below 5.
func lockDelay(n int) time.Duration {
	switch {
	case n < lockFromFailure:
		return 0
	case n >= 10:
		return 15 * time.Minute
	}
	return 30 * time.Second << (n - lockFromFailure)
}

// locked reports whether u is inside a timed lock at now.
func locked(u store.UserInfo, now time.Time) bool {
	return u.LockedUntil != nil && u.LockedUntil.After(now)
}

// held reports whether u is on hold.
func held(u store.UserInfo) bool { return u.HeldAt != nil }

// failureMove is what one failure does to an account that is neither locked nor held.
type failureMove struct {
	next store.UserLockState
	// lockDelay is the lock this failure starts, or 0 when it starts none.
	lockDelay time.Duration
	// heldNow is set when this failure is the 100th in a row and puts the account on hold.
	heldNow bool
}

// nextLockState works out the five lock and hold columns after one failure of u at now. The
// caller has checked that u is neither locked nor held, and passes the row as read in the
// transaction that will write the result.
//
// failed_count counts every failure and restarts after 24 hours without one, so the schedule
// starts again. run_failed_count counts only a failed real verification (real is true: a
// verification against the account's own hash that did not pass), and time never clears it.
// The 5th failure and each after sets locked_until; the 100th failed real verification in a
// row sets held_at.
func nextLockState(u store.UserInfo, real bool, now time.Time) failureMove {
	next := store.LockStateOf(u)
	failed := u.FailedCount
	if u.LastFailedAt != nil && now.Sub(*u.LastFailedAt) >= failedCountRestart {
		failed = 0
	}
	failed++
	t := now
	next.FailedCount = failed
	next.LastFailedAt = &t
	m := failureMove{}
	if d := lockDelay(failed); d > 0 {
		until := now.Add(d)
		next.LockedUntil = &until
		m.lockDelay = d
	}
	if real {
		next.RunFailedCount++
		if next.RunFailedCount >= holdAtRun {
			h := now
			next.HeldAt = &h
			m.heldNow = true
		}
	}
	m.next = next
	return m
}
