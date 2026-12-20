package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// UISessionNew is a web UI session row to insert: the hash of its token, the key
// or the user it belongs to, and its three times. The token itself never reaches
// this layer. Exactly one of KeyID and UserID is set, the other being 0 (stored as
// NULL): a key session or a user session (DESIGN §5.6.5). The schema's CHECK refuses
// both and neither.
type UISessionNew struct {
	TokenHash  string
	KeyID      int64
	UserID     int64
	CreatedAt  time.Time
	ExpiresAt  time.Time
	LastSeenAt time.Time
}

// UISessionInfo is a web UI session row, joined with its key (a key session) or its
// user (a user session), as the session check needs them (DESIGN §5.5, §5.6.5).
// Exactly one of KeyID and UserID is non-zero.
//
// For a key session the Key fields are set: the key's name, scope and revocation,
// KeyOwnerID, the key's owner (0 for a key with none), and KeyOwnerDisabled, true when
// the key has an owner who is disabled. The role is the key's scope, read here, not
// stored on the session. For a user session the
// User fields are set: the username, role, disabled time and forced-change flag as
// they are now, so a role change or a disable shows at the next request.
type UISessionInfo struct {
	TokenHash        string
	KeyID            int64
	KeyName          string
	KeyScope         string
	KeyRevokedAt     *time.Time
	KeyOwnerID       int64
	KeyOwnerDisabled bool
	UserID           int64
	Username         string
	UserRole         string
	UserDisabledAt   *time.Time
	UserMustChange   bool
	CreatedAt        time.Time
	ExpiresAt        time.Time
	LastSeenAt       time.Time
}

// CreateUISession inserts a session row. A token hash already taken is a
// constraint error from the schema, which the caller sees wrapped, and so is a row
// with both a key and a user, or neither.
//
// Write function: call it through WithTx.
func CreateUISession(ctx context.Context, q Querier, s UISessionNew) error {
	_, err := q.ExecContext(ctx, `INSERT INTO ui_sessions
		(token_hash, key_id, user_id, created_at, expires_at, last_seen_at)
		VALUES (?, ?, ?, ?, ?, ?)`,
		s.TokenHash, idOrNil(s.KeyID), idOrNil(s.UserID),
		formatTime(s.CreatedAt), formatTime(s.ExpiresAt), formatTime(s.LastSeenAt))
	if err != nil {
		return fmt.Errorf("store: create ui session: %w", err)
	}
	return nil
}

// ReadUISession returns the session row with token hash hash, joined with its key
// and the key's owner for a key session, or with its user for a user session. It
// returns ErrNotFound (wrapped) when no row has that hash. The joins are left joins
// because each session has one of the two; the foreign keys keep the named row from
// being deleted while a session names it.
//
// Read function: call it on s, outside a transaction.
func ReadUISession(ctx context.Context, q Querier, hash string) (UISessionInfo, error) {
	row := q.QueryRowContext(ctx, `SELECT s.token_hash, s.key_id, s.user_id,
			k.name, k.scope, k.revoked_at, k.owner_id, ko.disabled_at IS NOT NULL,
			u.username, u.role, u.disabled_at, u.must_change,
			s.created_at, s.expires_at, s.last_seen_at
		FROM ui_sessions s
		LEFT JOIN api_keys k ON k.id = s.key_id
		LEFT JOIN users ko ON ko.id = k.owner_id
		LEFT JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = ?`, hash)
	s, err := scanUISession(row)
	if errors.Is(err, sql.ErrNoRows) {
		return s, fmt.Errorf("store: ui session: %w", ErrNotFound)
	}
	return s, err
}

// TouchUISession sets last_seen_at of the session with token hash hash. It
// returns ErrNotFound (wrapped) when the row has gone.
//
// Write function: call it through WithTx.
func TouchUISession(ctx context.Context, q Querier, hash string, at time.Time) error {
	res, err := q.ExecContext(ctx, `UPDATE ui_sessions SET last_seen_at = ? WHERE token_hash = ?`,
		formatTime(at), hash)
	if err != nil {
		return fmt.Errorf("store: touch ui session: %w", err)
	}
	return requireOneRow(res, "ui session")
}

// DeleteUISession deletes the session with token hash hash. A hash with no row
// deletes nothing and is not an error: signing out twice is the same as once.
//
// Write function: call it through WithTx.
func DeleteUISession(ctx context.Context, q Querier, hash string) error {
	if _, err := q.ExecContext(ctx, `DELETE FROM ui_sessions WHERE token_hash = ?`, hash); err != nil {
		return fmt.Errorf("store: delete ui session: %w", err)
	}
	return nil
}

// DeleteUserSessions deletes every session of the user userID except the one with
// token hash exceptTokenHash, and returns how many went (DESIGN §5.6.5: a password
// change ends the user's other sessions and keeps the one that made it). An empty
// exceptTokenHash keeps none, which is what a reset, a disable and a role change
// want. Key sessions are never touched.
//
// Write function: call it through WithTx, in the transaction of the cause.
func DeleteUserSessions(ctx context.Context, q Querier, userID int64, exceptTokenHash string) (int64, error) {
	res, err := q.ExecContext(ctx, `DELETE FROM ui_sessions WHERE user_id = ? AND token_hash <> ?`,
		userID, exceptTokenHash)
	if err != nil {
		return 0, fmt.Errorf("store: delete user sessions: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("store: delete user sessions: rows affected: %w", err)
	}
	return n, nil
}

// DeleteExpiredUISessions deletes every session past either lifetime, and returns
// how many went. A row is past its absolute lifetime when expires_at is at or
// before expiredBy, and past its idle lifetime when last_seen_at is at or before
// idleBefore. The caller computes both cutoffs, because the lifetimes are auth's
// (DESIGN §5.5), and the store holds no policy.
//
// Write function: call it through WithTx.
func DeleteExpiredUISessions(ctx context.Context, q Querier, expiredBy, idleBefore time.Time) (int64, error) {
	res, err := q.ExecContext(ctx, `DELETE FROM ui_sessions WHERE expires_at <= ? OR last_seen_at <= ?`,
		formatTime(expiredBy), formatTime(idleBefore))
	if err != nil {
		return 0, fmt.Errorf("store: delete expired ui sessions: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("store: rows affected: %w", err)
	}
	return n, nil
}

// scanUISession reads one row of ReadUISession, in its column order. It returns the
// scan error unwrapped, so a caller can test for sql.ErrNoRows.
func scanUISession(s rowScanner) (UISessionInfo, error) {
	var u UISessionInfo
	var keyID, userID, ownerID sql.NullInt64
	var keyName, keyScope, revoked, username, role, userDisabled sql.NullString
	var ownerDisabled, mustChange sql.NullBool
	var created, expires, seen string
	if err := s.Scan(&u.TokenHash, &keyID, &userID,
		&keyName, &keyScope, &revoked, &ownerID, &ownerDisabled,
		&username, &role, &userDisabled, &mustChange,
		&created, &expires, &seen); err != nil {
		return u, err
	}
	// A column of the side the session is not on is NULL and reads as its zero value.
	u.KeyID, u.UserID = keyID.Int64, userID.Int64
	u.KeyName, u.KeyScope = keyName.String, keyScope.String
	u.KeyOwnerID, u.KeyOwnerDisabled = ownerID.Int64, ownerDisabled.Bool
	u.Username, u.UserRole, u.UserMustChange = username.String, role.String, mustChange.Bool
	var err error
	if u.KeyRevokedAt, err = nullTime(revoked); err != nil {
		return u, fmt.Errorf("store: ui session key revoked_at: %w", err)
	}
	if u.UserDisabledAt, err = nullTime(userDisabled); err != nil {
		return u, fmt.Errorf("store: ui session user disabled_at: %w", err)
	}
	if u.CreatedAt, err = parseTime(created); err != nil {
		return u, fmt.Errorf("store: ui session created_at: %w", err)
	}
	if u.ExpiresAt, err = parseTime(expires); err != nil {
		return u, fmt.Errorf("store: ui session expires_at: %w", err)
	}
	if u.LastSeenAt, err = parseTime(seen); err != nil {
		return u, fmt.Errorf("store: ui session last_seen_at: %w", err)
	}
	return u, nil
}
