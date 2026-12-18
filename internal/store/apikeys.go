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

// TouchAPIKey sets last_used_at on the key with id. It returns ErrNotFound
// (wrapped) when no row has that id.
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
