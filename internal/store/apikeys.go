package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// AddAPIKey writes a new key row and returns its id. A name or a hash that is
// already taken is a constraint error from the schema, which the caller sees
// wrapped. The hash is written as given; the plaintext never reaches this layer.
// A zero OwnerID writes no owner; any other must be the id of a user, which the
// schema's foreign key checks.
//
// Write function: call it through WithTx.
func AddAPIKey(ctx context.Context, q Querier, k APIKeyNew) (int64, error) {
	res, err := q.ExecContext(ctx, `INSERT INTO api_keys
		(name, hash, scope, owner_id, created_at)
		VALUES (?, ?, ?, ?, ?)`,
		k.Name, k.Hash, k.Scope, idOrNil(k.OwnerID), formatTime(k.CreatedAt))
	if err != nil {
		return 0, fmt.Errorf("store: add api key %s: %w", k.Name, err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("store: add api key %s: last id: %w", k.Name, err)
	}
	return id, nil
}

// apiKeyColumns is the select list of every api_keys read, in the order scanAPIKey
// reads it, with the owner's disabled state taken from a left join on users (alias
// u) so a key with no owner reads as not disabled.
const apiKeyColumns = `k.id, k.name, k.scope, k.owner_id, u.disabled_at IS NOT NULL,
	k.created_at, k.last_used_at, k.revoked_at`

// ListAPIKeys returns every key, revoked ones included, in id order. The hash is
// not in the result.
//
// Read function: call it on s, outside a transaction.
func ListAPIKeys(ctx context.Context, q Querier) ([]APIKeyInfo, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+apiKeyColumns+`
		FROM api_keys k LEFT JOIN users u ON u.id = k.owner_id ORDER BY k.id`)
	if err != nil {
		return nil, fmt.Errorf("store: list api keys: %w", err)
	}
	defer rows.Close()
	var out []APIKeyInfo
	for rows.Next() {
		k, err := scanAPIKey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list api keys: %w", err)
	}
	return out, nil
}

// ListOwnerKeys returns every key the user ownerID owns, revoked ones included, in id order. A
// key of another owner, or of none, is never in the result. The hash is not in the result.
//
// Read function: call it on s, outside a transaction.
func ListOwnerKeys(ctx context.Context, q Querier, ownerID int64) ([]APIKeyInfo, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+apiKeyColumns+`
		FROM api_keys k LEFT JOIN users u ON u.id = k.owner_id WHERE k.owner_id = ? ORDER BY k.id`, ownerID)
	if err != nil {
		return nil, fmt.Errorf("store: list owner keys: %w", err)
	}
	defer rows.Close()
	var out []APIKeyInfo
	for rows.Next() {
		k, err := scanAPIKey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list owner keys: %w", err)
	}
	return out, nil
}

// RevokeAPIKey sets revoked_at on the active key named name. A key with no such
// name, or one already revoked, returns ErrNotFound (wrapped): the first
// revocation stands, and a second one changes nothing. The row is kept, so the
// name stays taken. A database error is returned without the name, since a caller
// may pass a whole key as the name and the error may reach an operator's terminal.
//
// Write function: call it through WithTx.
func RevokeAPIKey(ctx context.Context, q Querier, name string, at time.Time) error {
	res, err := q.ExecContext(ctx, `UPDATE api_keys SET revoked_at = ?
		WHERE name = ? AND revoked_at IS NULL`, formatTime(at), name)
	if err != nil {
		return fmt.Errorf("store: revoke api key: %w", err)
	}
	// The name is left out of the not-found error: a caller may pass a whole key as the name (#245).
	return requireOneRow(res, "active api key")
}

// GetAPIKeyByID returns the key with id, revoked or not, with its owner's disabled state.
// It returns ErrNotFound (wrapped) when no row has that id. The hash is not in the result.
//
// Read function: call it on s, or on q inside the transaction of the write that depends on it.
func GetAPIKeyByID(ctx context.Context, q Querier, id int64) (APIKeyInfo, error) {
	row := q.QueryRowContext(ctx, `SELECT `+apiKeyColumns+`
		FROM api_keys k LEFT JOIN users u ON u.id = k.owner_id WHERE k.id = ?`, id)
	k, err := scanAPIKey(row)
	if errors.Is(err, sql.ErrNoRows) {
		return k, fmt.Errorf("store: api key %d: %w", id, ErrNotFound)
	}
	return k, err
}

// GetAPIKeyByName returns the key named name, revoked or not (a name is never reused, so
// there is at most one). It returns ErrNotFound (wrapped, with no part of the name) when there
// is none.
//
// Read function: as GetAPIKeyByID.
func GetAPIKeyByName(ctx context.Context, q Querier, name string) (APIKeyInfo, error) {
	row := q.QueryRowContext(ctx, `SELECT `+apiKeyColumns+`
		FROM api_keys k LEFT JOIN users u ON u.id = k.owner_id WHERE k.name = ?`, name)
	k, err := scanAPIKey(row)
	if errors.Is(err, sql.ErrNoRows) {
		return k, fmt.Errorf("store: api key: %w", ErrNotFound)
	}
	return k, err
}

// RevokeAPIKeyByID sets revoked_at on the active key with id. A key that does not exist, or is
// already revoked, returns ErrNotFound (wrapped): the first revocation stands.
//
// Write function: call it through WithTx.
func RevokeAPIKeyByID(ctx context.Context, q Querier, id int64, at time.Time) error {
	res, err := q.ExecContext(ctx, `UPDATE api_keys SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL`,
		formatTime(at), id)
	if err != nil {
		return fmt.Errorf("store: revoke api key: %w", err)
	}
	return requireOneRow(res, "active api key")
}

// SetAPIKeyOwner makes ownerID the owner of the key with id, whatever the key's state, and
// returns ErrNotFound (wrapped) when no row has that id. The creation matrix of DESIGN §5.6.3
// and the new owner's state are the caller's to check in the same transaction: the store holds no
// policy. ownerID must be the id of a user, which the schema's foreign key checks.
//
// Write function: call it through WithTx, in the transaction that read the key and the new owner.
func SetAPIKeyOwner(ctx context.Context, q Querier, id, ownerID int64) error {
	res, err := q.ExecContext(ctx, `UPDATE api_keys SET owner_id = ? WHERE id = ?`, ownerID, id)
	if err != nil {
		return fmt.Errorf("store: set api key owner: %w", err)
	}
	return requireOneRow(res, "api key")
}

// RevokeOwnerKeys sets revoked_at on every active key of the user ownerID whose scope is not
// one of keepScopes, and returns how many it revoked (DESIGN §5.6.3: a disable revokes all, with
// no scope kept; a role change revokes the keys the new role's row of the matrix does not
// allow). Revoked keys keep their first time.
//
// Write function: call it through WithTx, in the transaction of the disable or the role change.
func RevokeOwnerKeys(ctx context.Context, q Querier, ownerID int64, keepScopes []string, at time.Time) (int64, error) {
	query := `UPDATE api_keys SET revoked_at = ? WHERE owner_id = ? AND revoked_at IS NULL`
	args := []any{formatTime(at), ownerID}
	for _, s := range keepScopes {
		query += ` AND scope <> ?`
		args = append(args, s)
	}
	res, err := q.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, fmt.Errorf("store: revoke owner keys: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("store: revoke owner keys: rows affected: %w", err)
	}
	return n, nil
}

// CountActiveOwnerKeys returns how many unrevoked keys the user ownerID owns, for the cap of
// 25 active keys a user may hold (DESIGN §5.6.3).
//
// Read function: call it on q inside the WithTx that makes the key, so the count and the
// insert share one transaction.
func CountActiveOwnerKeys(ctx context.Context, q Querier, ownerID int64) (int, error) {
	var n int
	if err := q.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM api_keys WHERE owner_id = ? AND revoked_at IS NULL`, ownerID).Scan(&n); err != nil {
		return 0, fmt.Errorf("store: count active owner keys: %w", err)
	}
	return n, nil
}

// FindActiveAPIKey returns the unrevoked key whose hash is hash. It returns
// ErrNotFound (wrapped) when no active key has that hash, which covers a revoked
// key and an unknown one alike. A key whose owner is disabled is still returned,
// with OwnerDisabled set: the store reports the state and the resolver refuses the
// key (DESIGN §5.6.3).
//
// Read function: call it on s, outside a transaction.
func FindActiveAPIKey(ctx context.Context, q Querier, hash string) (APIKeyInfo, error) {
	row := q.QueryRowContext(ctx, `SELECT `+apiKeyColumns+`
		FROM api_keys k LEFT JOIN users u ON u.id = k.owner_id
		WHERE k.hash = ? AND k.revoked_at IS NULL`, hash)
	k, err := scanAPIKey(row)
	if errors.Is(err, sql.ErrNoRows) {
		return k, fmt.Errorf("store: active api key: %w", ErrNotFound)
	}
	return k, err
}

// TouchAPIKey sets last_used_at on the key with id, unconditionally. It is for tests that need a
// known stamp; production writes go through TouchAPIKeyIfStale, which keeps the once-a-minute rule.
// It returns ErrNotFound (wrapped) when no row has that id.
//
// Write function: call it through WithTx.
func TouchAPIKey(ctx context.Context, q Querier, id int64, at time.Time) error {
	res, err := q.ExecContext(ctx, `UPDATE api_keys SET last_used_at = ? WHERE id = ?`,
		formatTime(at), id)
	if err != nil {
		return fmt.Errorf("store: touch api key %d: %w", id, err)
	}
	return requireOneRow(res, fmt.Sprintf("api key %d", id))
}

// TouchAPIKeyIfStale sets last_used_at on the key with id to at, but only when it is empty or at
// or before staleBefore, and reports whether it wrote. The test and the write are one UPDATE, so
// every writer of the stamp (the API path, a session's request, a key sign-in) makes the same
// decision from the stored value: a stamp newer than staleBefore is left alone, whichever
// process wrote it (DESIGN §5.5, §8: at most once a minute per key). The caller passes
// at - auth.TouchEvery as staleBefore; the store holds no policy. An id with no row writes
// nothing and is not an error, as a stamp that is already fresh is not.
//
// Write function: call it through WithTx.
func TouchAPIKeyIfStale(ctx context.Context, q Querier, id int64, at, staleBefore time.Time) (bool, error) {
	res, err := q.ExecContext(ctx, `UPDATE api_keys SET last_used_at = ?
		WHERE id = ? AND (last_used_at IS NULL OR last_used_at <= ?)`,
		formatTime(at), id, formatTime(staleBefore))
	if err != nil {
		return false, fmt.Errorf("store: touch api key %d if stale: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("store: touch api key %d if stale: rows affected: %w", id, err)
	}
	return n > 0, nil
}

// DeleteKeySessions deletes every UI session of the key with id keyID and returns how many went
// (DESIGN §5.6.3: a reassigned key's open sessions end with the move). Sessions of other keys
// and of users are never touched.
//
// Write function: call it through WithTx, in the transaction of the cause.
func DeleteKeySessions(ctx context.Context, q Querier, keyID int64) (int64, error) {
	res, err := q.ExecContext(ctx, `DELETE FROM ui_sessions WHERE key_id = ?`, keyID)
	if err != nil {
		return 0, fmt.Errorf("store: delete key sessions: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("store: delete key sessions: rows affected: %w", err)
	}
	return n, nil
}

// ClaimOwnerlessAPIKeys assigns every key whose owner_id is NULL to the user
// ownerID, revoked keys included, and returns how many it changed (DESIGN §5.6.11,
// for `user add --admin`). A second call finds none and returns 0. The matrix of
// §5.6.3 is not applied: the owner is an admin, for whom every scope is allowed.
//
// Write function: call it through WithTx, in the transaction that makes the user,
// so no ownerless key exists once the admin does.
func ClaimOwnerlessAPIKeys(ctx context.Context, q Querier, ownerID int64) (int64, error) {
	res, err := q.ExecContext(ctx, `UPDATE api_keys SET owner_id = ? WHERE owner_id IS NULL`, ownerID)
	if err != nil {
		return 0, fmt.Errorf("store: claim ownerless api keys: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("store: claim ownerless api keys: rows affected: %w", err)
	}
	return n, nil
}

// scanAPIKey reads one api_keys row, in the column order of apiKeyColumns. It
// returns the error of the scan unwrapped, so a caller can test for sql.ErrNoRows.
func scanAPIKey(s rowScanner) (APIKeyInfo, error) {
	var k APIKeyInfo
	var created string
	var owner sql.NullInt64
	var lastUsed, revoked sql.NullString
	if err := s.Scan(&k.ID, &k.Name, &k.Scope, &owner, &k.OwnerDisabled, &created, &lastUsed, &revoked); err != nil {
		return k, err
	}
	k.OwnerID = owner.Int64 // NULL reads as 0: no owner
	var err error
	if k.CreatedAt, err = parseTime(created); err != nil {
		return k, fmt.Errorf("store: api key %d created_at: %w", k.ID, err)
	}
	if k.LastUsedAt, err = nullTime(lastUsed); err != nil {
		return k, fmt.Errorf("store: api key %d last_used_at: %w", k.ID, err)
	}
	if k.RevokedAt, err = nullTime(revoked); err != nil {
		return k, fmt.Errorf("store: api key %d revoked_at: %w", k.ID, err)
	}
	return k, nil
}
