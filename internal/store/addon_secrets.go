package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// AddonSecretRow is one row of the addon_secrets table (migration 0017): the sealed provider key of an
// add-on. Ciphertext is what internal/secretbox made; the store neither seals nor opens it and never holds
// the key in clear. Last4 is the last four characters of the key in clear text ("" for a short key).
// UpdatedBy is the admin's user id, 0 for none, and UpdatedByName is that user's name as stored now, joined
// for a reader ("" for none); a write ignores it.
type AddonSecretRow struct {
	AddonKey      string
	Ciphertext    []byte
	Last4         string
	UpdatedBy     int64
	UpdatedByName string
	UpdatedAt     time.Time
}

// String describes the row without its bytes, so a row handed to a log or an error by mistake shows no
// ciphertext.
func (r AddonSecretRow) String() string {
	return fmt.Sprintf("addon_secrets row for %s", r.AddonKey)
}

// GetAddonSecret returns the secret row of the add-on with key, or ErrNotFound (wrapped) when none is stored.
//
// Read function: call it on s, or on q in a transaction.
func GetAddonSecret(ctx context.Context, q Querier, key string) (AddonSecretRow, error) {
	var r AddonSecretRow
	var by sql.NullInt64
	var name sql.NullString
	var at string
	err := q.QueryRowContext(ctx, `SELECT s.addon_key, s.ciphertext, s.last4, s.updated_by, u.username, s.updated_at
		FROM addon_secrets s LEFT JOIN users u ON u.id = s.updated_by WHERE s.addon_key = ?`, key).
		Scan(&r.AddonKey, &r.Ciphertext, &r.Last4, &by, &name, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return AddonSecretRow{}, fmt.Errorf("store: secret of add-on %s: %w", key, ErrNotFound)
	}
	if err != nil {
		return AddonSecretRow{}, fmt.Errorf("store: read secret of add-on %s: %w", key, err)
	}
	t, err := parseTime(at)
	if err != nil {
		return AddonSecretRow{}, fmt.Errorf("store: secret of add-on %s updated_at: %w", key, err)
	}
	r.UpdatedBy, r.UpdatedByName, r.UpdatedAt = by.Int64, name.String, t
	return r, nil
}

// SetAddonSecret inserts the secret row for r.AddonKey, or replaces the one there. UpdatedBy must name an
// existing user (0 stores none).
//
// Write function: call it through WithTx, in the transaction of the account event that records the change.
func SetAddonSecret(ctx context.Context, q Querier, r AddonSecretRow) error {
	_, err := q.ExecContext(ctx, `INSERT INTO addon_secrets (addon_key, ciphertext, last4, updated_by, updated_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(addon_key) DO UPDATE SET ciphertext = excluded.ciphertext, last4 = excluded.last4,
			updated_by = excluded.updated_by, updated_at = excluded.updated_at`,
		r.AddonKey, r.Ciphertext, r.Last4, idOrNil(r.UpdatedBy), formatTime(r.UpdatedAt))
	if err != nil {
		return fmt.Errorf("store: set secret of add-on %s: %w", r.AddonKey, err)
	}
	return nil
}

// DeleteAddonSecret removes the secret row of the add-on with key and reports whether there was one.
//
// Write function: call it through WithTx, in the transaction of the account event that records the change.
func DeleteAddonSecret(ctx context.Context, q Querier, key string) (bool, error) {
	res, err := q.ExecContext(ctx, `DELETE FROM addon_secrets WHERE addon_key = ?`, key)
	if err != nil {
		return false, fmt.Errorf("store: delete secret of add-on %s: %w", key, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("store: delete secret of add-on %s: %w", key, err)
	}
	return n > 0, nil
}
