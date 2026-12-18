package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// FoldUsername returns the form of a username that the store compares: the ASCII
// lower case of name (DESIGN §5.6.1). Only A to Z change; every other byte is kept,
// so no Unicode folding or look-alike letter arises, and `Ana` and `ana` collide.
// It is the one place a username is folded: every function below that takes a name
// calls it, and a caller that builds its own query must too.
func FoldUsername(name string) string {
	b := []byte(name)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}

// UserNew is a user to create (DESIGN §5.6.10). PasswordHash is the PHC string of an
// argon2id hash and the three Hash fields are the parameters it was made with, kept
// beside it so a stale hash is found with a query; the plaintext never reaches this
// layer. Username is stored as typed and folded for the unique column. Role is one
// of admin, operator or viewer, which the schema checks. MustChange is set, with
// TempExpiresAt, for a one-time password (DESIGN §5.6.7); both are zero for a
// password the person chose. CreatedBy is the id of the admin who made the user, or
// 0 for a server command (stored as NULL). CreatedAt also sets updated_at and
// password_changed_at.
type UserNew struct {
	Username        string
	PasswordHash    string
	HashMemoryKiB   int
	HashIterations  int
	HashParallelism int
	Role            string
	MustChange      bool
	TempExpiresAt   *time.Time
	CreatedBy       int64
	CreatedAt       time.Time
}

// UserInfo is one row of users as the store returns it. Unlike APIKeyInfo it
// carries the password hash and its parameters, because sign-in must verify against
// them and compare the hash it verified with the one in the session transaction
// (DESIGN §5.6.4). No caller shows it. A nil time is NULL; a zero CreatedBy is NULL,
// a user made by a server command.
type UserInfo struct {
	ID                int64
	Username          string
	PasswordHash      string
	HashMemoryKiB     int
	HashIterations    int
	HashParallelism   int
	Role              string
	DisabledAt        *time.Time
	MustChange        bool
	TempExpiresAt     *time.Time
	TempConsumedAt    *time.Time
	FailedCount       int
	LastFailedAt      *time.Time
	LockedUntil       *time.Time
	RunFailedCount    int
	HeldAt            *time.Time
	CreatedBy         int64
	CreatedAt         time.Time
	UpdatedAt         time.Time
	PasswordChangedAt time.Time
}

// UserLockState is the five columns of the timed lock and the hold (DESIGN §5.6.6):
// the lock's failed_count, last_failed_at and locked_until, and the hold's
// run_failed_count and held_at. The store writes them as given and holds no policy:
// the schedule, the 24-hour restart and the 100-in-a-row hold are core's.
type UserLockState struct {
	FailedCount    int
	LastFailedAt   *time.Time
	LockedUntil    *time.Time
	RunFailedCount int
	HeldAt         *time.Time
}

// UserPasswordSet is a new password for a user (DESIGN §5.6.7, §5.6.8).
//
// PasswordHash and the Hash fields are the new hash and its parameters. TempExpiresAt
// is non-nil for a one-time password (a reset or a user made by an admin) and then
// MustChange should be true; it is nil for a password the person chose, which clears
// the one-time columns. temp_consumed_at is always cleared: a new password has not
// been used. At is the time of the change, written to password_changed_at and
// updated_at.
//
// ExpectHash, when not empty, makes the write conditional on the stored hash still
// being that string, so a password change that verified the current password does
// not overwrite a reset that landed since (DESIGN §5.6.8). It is empty for a reset.
//
// ClearLockout also zeroes the lock and the hold, which a reset does (DESIGN §5.6.6)
// and a user's own password change does not.
type UserPasswordSet struct {
	PasswordHash    string
	HashMemoryKiB   int
	HashIterations  int
	HashParallelism int
	MustChange      bool
	TempExpiresAt   *time.Time
	ExpectHash      string
	ClearLockout    bool
	At              time.Time
}

// userColumns is the select list of every users read, in the order scanUser reads it.
const userColumns = `id, username, password_hash, hash_memory_kib, hash_iterations, hash_parallelism,
	role, disabled_at, must_change, temp_expires_at, temp_consumed_at,
	failed_count, last_failed_at, locked_until, run_failed_count, held_at,
	created_by, created_at, updated_at, password_changed_at`

// CreateUser inserts a user and returns its id. A username whose folded form is taken
// is a constraint error from the schema's UNIQUE on username_fold, which the caller
// sees wrapped; so is a role outside the three. The error never repeats the name.
//
// Write function: call it through WithTx.
func CreateUser(ctx context.Context, q Querier, u UserNew) (int64, error) {
	res, err := q.ExecContext(ctx, `INSERT INTO users
		(username, username_fold, password_hash, hash_memory_kib, hash_iterations, hash_parallelism,
		 role, must_change, temp_expires_at, created_by, created_at, updated_at, password_changed_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		u.Username, FoldUsername(u.Username), u.PasswordHash, u.HashMemoryKiB, u.HashIterations, u.HashParallelism,
		u.Role, boolInt(u.MustChange), timeOrNil(u.TempExpiresAt), idOrNil(u.CreatedBy),
		formatTime(u.CreatedAt), formatTime(u.CreatedAt), formatTime(u.CreatedAt))
	if err != nil {
		// The name is left out: a username is not secret, but it is what an attacker types.
		return 0, fmt.Errorf("store: create user: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("store: create user: last id: %w", err)
	}
	return id, nil
}

// GetUserByName returns the user whose folded name equals the folded name. It
// returns ErrNotFound (wrapped) when there is none.
//
// Read function: call it on s, outside a transaction, or on q inside the transaction
// that must read the row it writes.
func GetUserByName(ctx context.Context, q Querier, name string) (UserInfo, error) {
	row := q.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE username_fold = ?`, FoldUsername(name))
	u, err := scanUser(row)
	if errors.Is(err, sql.ErrNoRows) {
		return u, fmt.Errorf("store: user: %w", ErrNotFound)
	}
	return u, err
}

// GetUserByID returns the user with id. It returns ErrNotFound (wrapped) when no row
// has that id.
//
// Read function: as GetUserByName.
func GetUserByID(ctx context.Context, q Querier, id int64) (UserInfo, error) {
	row := q.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE id = ?`, id)
	u, err := scanUser(row)
	if errors.Is(err, sql.ErrNoRows) {
		return u, fmt.Errorf("store: user %d: %w", id, ErrNotFound)
	}
	return u, err
}

// ListUsers returns every user, disabled ones included, in id order.
//
// Read function: call it on s, outside a transaction.
func ListUsers(ctx context.Context, q Querier) ([]UserInfo, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+userColumns+` FROM users ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("store: list users: %w", err)
	}
	defer rows.Close()
	var out []UserInfo
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list users: %w", err)
	}
	return out, nil
}

// CountEnabledAdmins returns how many users have the admin role and are not
// disabled, for the last-admin rule (DESIGN §5.6.8).
//
// Read function: call it on q inside the WithTx that makes the disable or the role
// change, so the count and the write share one transaction and two demotions at once
// cannot both pass (CONTRACT §9 item 88).
func CountEnabledAdmins(ctx context.Context, q Querier) (int, error) {
	var n int
	if err := q.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM users WHERE role = 'admin' AND disabled_at IS NULL`).Scan(&n); err != nil {
		return 0, fmt.Errorf("store: count enabled admins: %w", err)
	}
	return n, nil
}

// AnyUserExists reports whether the users table holds at least one row, disabled users
// included. It reads no column, so no hash leaves the database. `key add` without
// `--owner` is refused once it is true (DESIGN §5.6.3).
//
// Read function: call it on s, or on q inside the transaction of the write that
// depends on the answer.
func AnyUserExists(ctx context.Context, q Querier) (bool, error) {
	var has int
	if err := q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM users)`).Scan(&has); err != nil {
		return false, fmt.Errorf("store: any user exists: %w", err)
	}
	return has == 1, nil
}

// What NameInUse reports a name is taken as.
const (
	NameFree   = ""     // no user and no key has the name
	NameIsUser = "user" // a user's folded name equals the folded name
	NameIsKey  = "key"  // a key's name, revoked or not, equals the name once folded
)

// NameInUse says whether name is already a username or a key name, for the rule that a
// username may not equal a key name and a key name may not equal a username (DESIGN
// §5.6.1, CONTRACT §9 item 80). It returns NameIsUser, NameIsKey or NameFree; a name
// that is both, which the rule should have prevented, reports NameIsUser.
//
// The comparison folds both sides with FoldUsername's rule (ASCII lower case), so a
// username `Ana` and a key `ana` collide. DESIGN does not say whether "equal" is
// folded for key names, which are stored as typed; folding is the stricter reading and
// keeps `decided_by` naming one thing whichever case is typed. Revoked keys count: the
// name stays in the key table and in the records it made.
//
// Read function: call it on q inside the WithTx that creates the user or the key, so
// the check and the insert share one transaction and two creations at once cannot
// both pass. It does not check the reserved name or the username shape, which are the
// caller's.
func NameInUse(ctx context.Context, q Querier, name string) (string, error) {
	fold := FoldUsername(name)
	var n int
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE username_fold = ?`, fold).Scan(&n); err != nil {
		return "", fmt.Errorf("store: name in use: %w", err)
	}
	if n > 0 {
		return NameIsUser, nil
	}
	// SQLite's lower() folds ASCII only, the same rule as FoldUsername.
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM api_keys WHERE lower(name) = ?`, fold).Scan(&n); err != nil {
		return "", fmt.Errorf("store: name in use: %w", err)
	}
	if n > 0 {
		return NameIsKey, nil
	}
	return NameFree, nil
}

// SetUserLockStateIf writes the five lock and hold columns of the user with id as s
// says, only if the row still is what the caller read: the stored password_hash is
// expectHash and the five columns equal expect. A reset (new hash, lock and hold
// cleared), a `user unlock` (lock cleared) or another write to the counters that landed
// since the read therefore changes nothing, so a stale count is never put back over it
// and a hold an admin lifted is never re-imposed (DESIGN §5.6.4 step 5, §5.6.6,
// §5.6.7). It does not touch updated_at: a counter moves on every failed sign-in and is
// not an edit of the account.
//
// It reports whether the row was written. False means the row changed (or is gone);
// the caller then re-reads and recomputes. Times are compared as stored text, so expect
// must hold the values as GetUserByID returned them.
//
// Write function: call it through WithTx. A sign-in failure is written in its own write
// transaction (DESIGN §5.6.4 step 6): re-read the user with GetUserByID on that
// transaction's q, work the new state out from that row, and pass its hash and LockStateOf
// as expect. A failure is never written with SetUserLockState, and never against the
// earlier step-4 read or against the User of a SessionRefusal, which is the row as the
// session transaction read it.
func SetUserLockStateIf(ctx context.Context, q Querier, id int64, expectHash string, expect, s UserLockState) (bool, error) {
	res, err := q.ExecContext(ctx, `UPDATE users SET failed_count = ?, last_failed_at = ?, locked_until = ?,
		run_failed_count = ?, held_at = ?
		WHERE id = ? AND password_hash = ? AND failed_count = ? AND last_failed_at IS ? AND locked_until IS ?
		AND run_failed_count = ? AND held_at IS ?`,
		s.FailedCount, timeOrNil(s.LastFailedAt), timeOrNil(s.LockedUntil), s.RunFailedCount, timeOrNil(s.HeldAt),
		id, expectHash, expect.FailedCount, timeOrNil(expect.LastFailedAt), timeOrNil(expect.LockedUntil),
		expect.RunFailedCount, timeOrNil(expect.HeldAt))
	if err != nil {
		return false, fmt.Errorf("store: set user lock state if: %w", err)
	}
	return oneRowChanged(res, "set user lock state if")
}

// LockStateOf returns the five lock and hold columns of u, in the form
// SetUserLockStateIf takes as its expected state.
func LockStateOf(u UserInfo) UserLockState {
	return UserLockState{FailedCount: u.FailedCount, LastFailedAt: u.LastFailedAt, LockedUntil: u.LockedUntil,
		RunFailedCount: u.RunFailedCount, HeldAt: u.HeldAt}
}

// SetUserLockState writes the five lock and hold columns of the user with id as
// given, with no condition. It does not touch updated_at: a counter moves on every
// failed sign-in and is not an edit of the account. It returns ErrNotFound (wrapped)
// when no row has that id.
//
// It is for a write that has no earlier read to go stale (setting up a row, a server
// command). A sign-in failure must use SetUserLockStateIf: this function would put
// pre-reset counters back over a reset that landed after the caller's read.
//
// Write function: call it through WithTx.
func SetUserLockState(ctx context.Context, q Querier, id int64, s UserLockState) error {
	res, err := q.ExecContext(ctx, `UPDATE users SET failed_count = ?, last_failed_at = ?, locked_until = ?,
		run_failed_count = ?, held_at = ? WHERE id = ?`,
		s.FailedCount, timeOrNil(s.LastFailedAt), timeOrNil(s.LockedUntil), s.RunFailedCount, timeOrNil(s.HeldAt), id)
	if err != nil {
		return fmt.Errorf("store: set user lock state: %w", err)
	}
	return requireOneRow(res, fmt.Sprintf("user %d", id))
}

// ClearUserLock clears the timed lock of the user with id: failed_count,
// last_failed_at and locked_until. It leaves run_failed_count and held_at alone, so
// it never lifts a hold (DESIGN §5.6.6: `user unlock`). It returns ErrNotFound
// (wrapped) when no row has that id.
//
// Write function: call it through WithTx.
func ClearUserLock(ctx context.Context, q Querier, id int64) error {
	res, err := q.ExecContext(ctx, `UPDATE users SET failed_count = 0, last_failed_at = NULL, locked_until = NULL
		WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("store: clear user lock: %w", err)
	}
	return requireOneRow(res, fmt.Sprintf("user %d", id))
}

// DisableUser sets disabled_at of the user with id to at, and updated_at. A user
// already disabled keeps the first time. It returns ErrNotFound (wrapped) when no row
// has that id. It revokes no key and ends no session; those are the caller's, in the
// same transaction (DESIGN §5.6.3, §5.6.5).
//
// Write function: call it through WithTx.
func DisableUser(ctx context.Context, q Querier, id int64, at time.Time) error {
	res, err := q.ExecContext(ctx, `UPDATE users SET disabled_at = COALESCE(disabled_at, ?), updated_at = ?
		WHERE id = ?`, formatTime(at), formatTime(at), id)
	if err != nil {
		return fmt.Errorf("store: disable user: %w", err)
	}
	return requireOneRow(res, fmt.Sprintf("user %d", id))
}

// EnableUser clears disabled_at of the user with id and sets updated_at to at. It
// restores no key (DESIGN §5.6.3). It returns ErrNotFound (wrapped) when no row has
// that id.
//
// Write function: call it through WithTx.
func EnableUser(ctx context.Context, q Querier, id int64, at time.Time) error {
	res, err := q.ExecContext(ctx, `UPDATE users SET disabled_at = NULL, updated_at = ? WHERE id = ?`,
		formatTime(at), id)
	if err != nil {
		return fmt.Errorf("store: enable user: %w", err)
	}
	return requireOneRow(res, fmt.Sprintf("user %d", id))
}

// SetUserRole sets the role of the user with id and updated_at. A role outside
// admin, operator and viewer is a CHECK error from the schema. It returns ErrNotFound
// (wrapped) when no row has that id. The keys and sessions a role change ends are the
// caller's, in the same transaction (DESIGN §5.6.3).
//
// Write function: call it through WithTx.
func SetUserRole(ctx context.Context, q Querier, id int64, role string, at time.Time) error {
	res, err := q.ExecContext(ctx, `UPDATE users SET role = ?, updated_at = ? WHERE id = ?`,
		role, formatTime(at), id)
	if err != nil {
		return fmt.Errorf("store: set user role: %w", err)
	}
	return requireOneRow(res, fmt.Sprintf("user %d", id))
}

// SetUserPassword stores a new password for the user with id, as p says: the hash and
// its parameters, the forced-change flag, the one-time columns, password_changed_at
// and updated_at. The sessions it ends are the caller's, in the same transaction.
//
// It reports whether a row was written. With p.ExpectHash set, false means the stored
// hash was no longer that string (a reset or another change landed since the caller
// verified it) and nothing was written; the caller then refuses the change as a wrong
// password (DESIGN §5.6.8). With no ExpectHash, false means there is no such user.
//
// Write function: call it through WithTx.
func SetUserPassword(ctx context.Context, q Querier, id int64, p UserPasswordSet) (bool, error) {
	query := `UPDATE users SET password_hash = ?, hash_memory_kib = ?, hash_iterations = ?, hash_parallelism = ?,
		must_change = ?, temp_expires_at = ?, temp_consumed_at = NULL,
		password_changed_at = ?, updated_at = ?`
	if p.ClearLockout {
		query += `, failed_count = 0, last_failed_at = NULL, locked_until = NULL, run_failed_count = 0, held_at = NULL`
	}
	query += ` WHERE id = ?`
	args := []any{p.PasswordHash, p.HashMemoryKiB, p.HashIterations, p.HashParallelism,
		boolInt(p.MustChange), timeOrNil(p.TempExpiresAt), formatTime(p.At), formatTime(p.At), id}
	if p.ExpectHash != "" {
		query += ` AND password_hash = ?`
		args = append(args, p.ExpectHash)
	}
	res, err := q.ExecContext(ctx, query, args...)
	if err != nil {
		return false, fmt.Errorf("store: set user password: %w", err)
	}
	return oneRowChanged(res, "set user password")
}

// RehashUserPassword replaces the stored hash and parameters of the user with id by
// newHash and the given parameters, only if the stored hash is still expectHash
// (DESIGN §5.6.2, the re-hash rule). It is the same password under newer parameters,
// so it leaves password_changed_at, the one-time columns and every counter alone. It
// reports whether a row changed; false is not a failure of the sign-in that asked.
//
// Write function: call it through WithTx.
func RehashUserPassword(ctx context.Context, q Querier, id int64, expectHash, newHash string,
	memoryKiB, iterations, parallelism int, at time.Time) (bool, error) {
	res, err := q.ExecContext(ctx, `UPDATE users SET password_hash = ?, hash_memory_kib = ?, hash_iterations = ?,
		hash_parallelism = ?, updated_at = ? WHERE id = ? AND password_hash = ?`,
		newHash, memoryKiB, iterations, parallelism, formatTime(at), id, expectHash)
	if err != nil {
		return false, fmt.Errorf("store: rehash user password: %w", err)
	}
	return oneRowChanged(res, "rehash user password")
}

// oneRowChanged reports whether res changed exactly one row, and returns an error if
// the driver cannot say. what names the call for the error.
func oneRowChanged(res sql.Result, what string) (bool, error) {
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("store: %s: rows affected: %w", what, err)
	}
	return n == 1, nil
}

// boolInt stores a bool as 0 or 1, as the schema's must_change column holds it.
func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// scanUser reads one users row, in the column order of userColumns. It returns the
// scan error unwrapped, so a caller can test for sql.ErrNoRows.
func scanUser(s rowScanner) (UserInfo, error) {
	var u UserInfo
	var mustChange int
	var createdBy sql.NullInt64
	var disabled, tempExpires, tempConsumed, lastFailed, lockedUntil, held sql.NullString
	var created, updated, changed string
	if err := s.Scan(&u.ID, &u.Username, &u.PasswordHash, &u.HashMemoryKiB, &u.HashIterations, &u.HashParallelism,
		&u.Role, &disabled, &mustChange, &tempExpires, &tempConsumed,
		&u.FailedCount, &lastFailed, &lockedUntil, &u.RunFailedCount, &held,
		&createdBy, &created, &updated, &changed); err != nil {
		return u, err
	}
	u.MustChange = mustChange == 1
	u.CreatedBy = createdBy.Int64
	var err error
	for _, f := range []struct {
		dst  **time.Time
		src  sql.NullString
		name string
	}{
		{&u.DisabledAt, disabled, "disabled_at"},
		{&u.TempExpiresAt, tempExpires, "temp_expires_at"},
		{&u.TempConsumedAt, tempConsumed, "temp_consumed_at"},
		{&u.LastFailedAt, lastFailed, "last_failed_at"},
		{&u.LockedUntil, lockedUntil, "locked_until"},
		{&u.HeldAt, held, "held_at"},
	} {
		if *f.dst, err = nullTime(f.src); err != nil {
			return u, fmt.Errorf("store: user %d %s: %w", u.ID, f.name, err)
		}
	}
	if u.CreatedAt, err = parseTime(created); err != nil {
		return u, fmt.Errorf("store: user %d created_at: %w", u.ID, err)
	}
	if u.UpdatedAt, err = parseTime(updated); err != nil {
		return u, fmt.Errorf("store: user %d updated_at: %w", u.ID, err)
	}
	if u.PasswordChangedAt, err = parseTime(changed); err != nil {
		return u, fmt.Errorf("store: user %d password_changed_at: %w", u.ID, err)
	}
	return u, nil
}
