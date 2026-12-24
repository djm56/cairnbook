package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestAddonsTableStartsEmptyAndGetIsNotFound: a fresh database has the addons table (migration 0015) with
// no row, so no add-on is on by default, and reading an add-on with no row is ErrNotFound.
func TestAddonsTableStartsEmptyAndGetIsNotFound(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()
	rows, err := ListAddons(ctx, st)
	if err != nil || len(rows) != 0 {
		t.Fatalf("ListAddons on a fresh database = %v, %v; want none", rows, err)
	}
	if _, err := GetAddon(ctx, st, "ai-review"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetAddon with no row: err = %v, want ErrNotFound", err)
	}
}

// TestMigration0015AppliesOnV14WithData: a v14 database with rows is upgraded to v15 in one step that adds
// the empty addons table and changes none of the rows that were there (the upgrade is one way, so this is
// what it is checked for). The schema version a database reports becomes 15.
func TestMigration0015AppliesOnV14WithData(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "cairnbook.db")
	db, err := sql.Open("sqlite", path+"?"+dsnOptions)
	if err != nil {
		t.Fatal(err)
	}
	s := &Store{db: db}
	defer func() { s.Close() }()
	list, err := loadMigrations(migrationFiles)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) < 15 || list[14].name != "addons" {
		t.Fatalf("%d migrations, 0015 is %q: this test describes the step to v15", len(list), list[14].name)
	}
	if err := migrate(db, list[:14]); err != nil {
		t.Fatal(err)
	}
	if v, err := currentVersion(ctx, db); err != nil || v != 14 {
		t.Fatalf("version before = %d, %v; want 14", v, err)
	}
	boss := addUser(t, s, userAt("boss", "admin"))
	execT(t, s, `INSERT INTO projects (name, created_at, last_seen_at) VALUES ('p1', ?, ?)`, formatTime(acct0), formatTime(acct0))
	var hasTable int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'addons'`).Scan(&hasTable); err != nil || hasTable != 0 {
		t.Fatalf("the addons table exists before 0015: %d, %v", hasTable, err)
	}

	// Up to 0015 only: a later migration is checked by its own test, and does not change this step.
	if err := migrate(db, list[:15]); err != nil {
		t.Fatal(err)
	}
	if v, err := currentVersion(ctx, db); err != nil || v != 15 {
		t.Fatalf("version after = %d, %v; want 15", v, err)
	}
	if rows, err := ListAddons(ctx, s); err != nil || len(rows) != 0 {
		t.Fatalf("addons after the upgrade = %v, %v; want none (off by default)", rows, err)
	}
	if u := getUser(t, s, boss); u.Username != "boss" {
		t.Errorf("a user changed: %+v", u)
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM projects WHERE name = 'p1'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("the project is gone: %d, %v", n, err)
	}
}

// TestSetAddonInsertsThenReplacesAndKeepsSettings: the first SetAddon inserts the row, a second for the same
// key replaces it, and turning an add-on off (Enabled false with the settings it had) keeps its settings. The
// admin's name is joined for the reader.
func TestSetAddonInsertsThenReplacesAndKeepsSettings(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()
	boss := addUser(t, st, userAt("boss", "admin"))
	first := acct0.Add(time.Hour)
	mustTx(t, st, func(q Querier) error {
		return SetAddon(ctx, q, AddonRow{Key: "demo", Enabled: true, Settings: `{"limit":5}`, UpdatedBy: boss, UpdatedAt: first})
	})
	got, err := GetAddon(ctx, st, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if !got.Enabled || got.Settings != `{"limit":5}` || got.UpdatedBy != boss || got.UpdatedByName != "boss" || !got.UpdatedAt.Equal(first) {
		t.Fatalf("stored row = %+v", got)
	}

	second := first.Add(time.Hour)
	mustTx(t, st, func(q Querier) error {
		got.Enabled, got.UpdatedAt = false, second
		return SetAddon(ctx, q, got)
	})
	rows, err := ListAddons(ctx, st)
	if err != nil || len(rows) != 1 {
		t.Fatalf("ListAddons = %v, %v; want the one row, replaced and not added", rows, err)
	}
	if rows[0].Enabled || rows[0].Settings != `{"limit":5}` || !rows[0].UpdatedAt.Equal(second) {
		t.Fatalf("row after turning off = %+v, want off with its settings kept", rows[0])
	}
}

// TestSetAddonWithoutSettingsStoresAnEmptyObject: an empty Settings is written as {} (the column is a JSON
// object), and an updater of 0 is stored as NULL, which reads back as no name.
func TestSetAddonWithoutSettingsStoresAnEmptyObject(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()
	mustTx(t, st, func(q Querier) error {
		return SetAddon(ctx, q, AddonRow{Key: "demo", UpdatedAt: acct0})
	})
	got, err := GetAddon(ctx, st, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if got.Enabled || got.Settings != "{}" || got.UpdatedBy != 0 || got.UpdatedByName != "" {
		t.Fatalf("row = %+v, want off, {} and no updater", got)
	}
}

// TestAddonsTableRefusesBadRows: the schema holds the shape. A settings value that is not a JSON object, an
// enabled value other than 0 or 1, and an updater that is no user are each refused.
func TestAddonsTableRefusesBadRows(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()
	stamp := formatTime(acct0)
	for name, q := range map[string]string{
		"settings not JSON":      `INSERT INTO addons (key, settings, updated_at) VALUES ('a', 'nope', '` + stamp + `')`,
		"settings not an object": `INSERT INTO addons (key, settings, updated_at) VALUES ('a', '[1]', '` + stamp + `')`,
		"enabled of 2":           `INSERT INTO addons (key, enabled, updated_at) VALUES ('a', 2, '` + stamp + `')`,
		"updater is no user":     `INSERT INTO addons (key, updated_by, updated_at) VALUES ('a', 999, '` + stamp + `')`,
	} {
		if _, err := st.ExecContext(ctx, q); err == nil {
			t.Errorf("%s: the insert was accepted", name)
		}
	}
	if err := inTx(st, func(q Querier) error {
		return SetAddon(ctx, q, AddonRow{Key: "demo", UpdatedBy: 999, UpdatedAt: acct0})
	}); err == nil || !strings.Contains(err.Error(), "set add-on demo") {
		t.Errorf("SetAddon with an updater that is no user: err = %v, want a wrapped refusal", err)
	}
}

// TestListAddonsIsInKeyOrder: the rows come back by key, whatever order they were written in.
func TestListAddonsIsInKeyOrder(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()
	for _, k := range []string{"zed", "alpha", "mid"} {
		mustTx(t, st, func(q Querier) error { return SetAddon(ctx, q, AddonRow{Key: k, UpdatedAt: acct0}) })
	}
	rows, err := ListAddons(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, r := range rows {
		keys = append(keys, r.Key)
	}
	if strings.Join(keys, ",") != "alpha,mid,zed" {
		t.Fatalf("keys = %v, want alpha, mid, zed", keys)
	}
}
