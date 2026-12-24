package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// AddonRow is one row of the addons table (migration 0015): what an admin chose about an add-on that is
// compiled into the binary. Settings is a JSON object of non-secret settings. UpdatedBy is the admin's
// user id, 0 for none, and UpdatedByName is that user's name as stored now, joined for a reader ("" for
// none); a write ignores it.
type AddonRow struct {
	Key           string
	Enabled       bool
	Settings      string
	UpdatedBy     int64
	UpdatedByName string
	UpdatedAt     time.Time
}

// ListAddons returns every row of the addons table in key order, with the name of the admin who last
// changed each. It does not know which keys the binary registers: core compares them.
//
// Read function: call it on s, or on q in a read transaction.
func ListAddons(ctx context.Context, q Querier) ([]AddonRow, error) {
	rows, err := q.QueryContext(ctx, `SELECT a.key, a.enabled, a.settings, a.updated_by, u.username, a.updated_at
		FROM addons a LEFT JOIN users u ON u.id = a.updated_by ORDER BY a.key`)
	if err != nil {
		return nil, fmt.Errorf("store: list add-ons: %w", err)
	}
	defer rows.Close()
	var out []AddonRow
	for rows.Next() {
		r, err := scanAddon(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list add-ons: %w", err)
	}
	return out, nil
}

// GetAddon returns the row of the add-on with key, or ErrNotFound (wrapped) when the add-on has none,
// which for a registered add-on means it is off with no settings saved.
//
// Read function: call it on s, or on q in a transaction.
func GetAddon(ctx context.Context, q Querier, key string) (AddonRow, error) {
	r, err := scanAddon(q.QueryRowContext(ctx, `SELECT a.key, a.enabled, a.settings, a.updated_by, u.username, a.updated_at
		FROM addons a LEFT JOIN users u ON u.id = a.updated_by WHERE a.key = ?`, key))
	if errors.Is(err, sql.ErrNoRows) {
		return AddonRow{}, fmt.Errorf("store: add-on %s: %w", key, ErrNotFound)
	}
	return r, err
}

// SetAddon writes the row for r.Key: it inserts the row, or replaces enabled, settings, updated_by and
// updated_at of the one there. Turning an add-on off is a call with Enabled false and the settings it
// had, so its data is kept. UpdatedBy must name an existing user (0 stores none).
//
// Write function: call it through WithTx, in the transaction of the account event that records the change.
func SetAddon(ctx context.Context, q Querier, r AddonRow) error {
	settings := r.Settings
	if settings == "" {
		settings = "{}"
	}
	enabled := 0
	if r.Enabled {
		enabled = 1
	}
	_, err := q.ExecContext(ctx, `INSERT INTO addons (key, enabled, settings, updated_by, updated_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET enabled = excluded.enabled, settings = excluded.settings,
			updated_by = excluded.updated_by, updated_at = excluded.updated_at`,
		r.Key, enabled, settings, idOrNil(r.UpdatedBy), formatTime(r.UpdatedAt))
	if err != nil {
		return fmt.Errorf("store: set add-on %s: %w", r.Key, err)
	}
	return nil
}

// scanAddon reads one addons row, with the joined user name, from a *sql.Row or *sql.Rows.
func scanAddon(sc rowScanner) (AddonRow, error) {
	var r AddonRow
	var enabled int
	var by sql.NullInt64
	var name sql.NullString
	var at string
	if err := sc.Scan(&r.Key, &enabled, &r.Settings, &by, &name, &at); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return r, err
		}
		return r, fmt.Errorf("store: read add-on: %w", err)
	}
	t, err := parseTime(at)
	if err != nil {
		return r, fmt.Errorf("store: add-on %s updated_at: %w", r.Key, err)
	}
	r.Enabled, r.UpdatedBy, r.UpdatedByName, r.UpdatedAt = enabled == 1, by.Int64, name.String, t
	return r, nil
}
