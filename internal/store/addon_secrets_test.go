package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestMigration0017UpgradesACopyOfAV16Database: a v16 fixture database with rows (a user, a project, an add-on
// that is on and a job) is closed and copied as a file; opening the copy with the current store runs 0017 and
// every later migration. The copy ends at the newest version (0017 is the step this test describes) with an empty addon_secrets table and every row it had, and the
// original file is still at 16. The upgrade is one way, so this is what it is checked for.
func TestMigration0017UpgradesACopyOfAV16Database(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	fixture := filepath.Join(dir, "fixture.db")
	db, err := sql.Open("sqlite", fixture+"?"+dsnOptions)
	if err != nil {
		t.Fatal(err)
	}
	s := &Store{db: db}
	list, err := loadMigrations(migrationFiles)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) < 17 || list[16].name != "addon_secrets" {
		t.Fatalf("%d migrations, 0017 is %q: this test describes the step to v17", len(list), list[16].name)
	}
	if err := migrate(db, list[:16]); err != nil {
		t.Fatal(err)
	}
	boss := addUser(t, s, userAt("boss", "admin"))
	execT(t, s, `INSERT INTO projects (name, created_at, last_seen_at) VALUES ('p1', ?, ?)`, formatTime(acct0), formatTime(acct0))
	mustTx(t, s, func(q Querier) error {
		return SetAddon(ctx, q, AddonRow{Key: "demo", Enabled: true, Settings: `{"limit":5}`, UpdatedBy: boss, UpdatedAt: acct0})
	})
	if tableExists(t, db, "addon_secrets") {
		t.Fatal("an addon_secrets table exists before 0017")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// The copy is what the upgrade runs on; the fixture stays as it was.
	copyPath := filepath.Join(dir, "copy.db")
	raw, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(copyPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	up, err := Open(copyPath)
	if err != nil {
		t.Fatal(err)
	}
	defer up.Close()
	// The current store also runs every migration after 0017 (0018 at the time of writing), so the copy
	// ends at the newest version; the table checks below are what describe 0017.
	if v, err := currentVersion(ctx, up.db); err != nil || v != len(list) {
		t.Fatalf("version of the copy = %d, %v; want %d", v, err, len(list))
	}
	var n int
	if !tableExists(t, up.db, "addon_secrets") {
		t.Fatal("the addon_secrets table is missing after 0017")
	}
	if err := up.db.QueryRow(`SELECT COUNT(*) FROM addon_secrets`).Scan(&n); err != nil || n != 0 {
		t.Errorf("addon_secrets after the upgrade holds %d rows, %v; want none", n, err)
	}
	if u := getUser(t, up, boss); u.Username != "boss" {
		t.Errorf("a user changed: %+v", u)
	}
	if row, err := GetAddon(ctx, up, "demo"); err != nil || !row.Enabled || row.Settings != `{"limit":5}` {
		t.Errorf("the add-on row changed: %+v, %v", row, err)
	}
	if err := up.db.QueryRow(`SELECT COUNT(*) FROM projects WHERE name = 'p1'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("the project is gone: %d, %v", n, err)
	}

	old, err := sql.Open("sqlite", fixture+"?"+dsnOptions)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	if v, err := currentVersion(ctx, old); err != nil || v != 16 {
		t.Errorf("the fixture file is at version %d, %v; the upgrade ran on the copy, so it must stay at 16", v, err)
	}
}

// TestAddonSecretStoresBytesAndReplacesThem: the row is inserted, read back with the admin's name joined, replaced
// on a second set for the same key, and deleted; delete says whether a row was there. A key with no row is
// ErrNotFound. The store keeps the bytes it was given and nothing else.
func TestAddonSecretStoresBytesAndReplacesThem(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()
	boss := addUser(t, st, userAt("boss", "admin"))
	if _, err := GetAddonSecret(ctx, st, "demo"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a key with no row: err = %v, want ErrNotFound", err)
	}
	first := []byte{1, 2, 3, 4, 5}
	mustTx(t, st, func(q Querier) error {
		return SetAddonSecret(ctx, q, AddonSecretRow{AddonKey: "demo", Ciphertext: first, Last4: "wxyz", UpdatedBy: boss, UpdatedAt: acct0})
	})
	got, err := GetAddonSecret(ctx, st, "demo")
	if err != nil || !bytes.Equal(got.Ciphertext, first) || got.Last4 != "wxyz" || got.UpdatedByName != "boss" || !got.UpdatedAt.Equal(acct0) {
		t.Fatalf("read back = %+v, %v", got, err)
	}
	second := []byte{9, 9}
	mustTx(t, st, func(q Querier) error {
		return SetAddonSecret(ctx, q, AddonSecretRow{AddonKey: "demo", Ciphertext: second, UpdatedAt: acct0.Add(1)})
	})
	got, err = GetAddonSecret(ctx, st, "demo")
	if err != nil || !bytes.Equal(got.Ciphertext, second) || got.Last4 != "" || got.UpdatedBy != 0 || got.UpdatedByName != "" {
		t.Fatalf("after the replace = %+v, %v; want the new bytes, no last four and no admin", got, err)
	}
	var n int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM addon_secrets`).Scan(&n); err != nil || n != 1 {
		t.Errorf("%d rows after a replace, %v; want 1", n, err)
	}

	var had bool
	mustTx(t, st, func(q Querier) error {
		var err error
		had, err = DeleteAddonSecret(ctx, q, "demo")
		return err
	})
	if !had {
		t.Error("delete of a row that was there said there was none")
	}
	mustTx(t, st, func(q Querier) error {
		var err error
		had, err = DeleteAddonSecret(ctx, q, "demo")
		return err
	})
	if had {
		t.Error("delete of a row that was not there said there was one")
	}
	if _, err := GetAddonSecret(ctx, st, "demo"); !errors.Is(err, ErrNotFound) {
		t.Errorf("after the delete: err = %v, want ErrNotFound", err)
	}
}

// TestAddonSecretRowRefusesWhatItCannotHold: an empty ciphertext and a last-four of more than four characters
// are refused by the table itself, and a row prints without its bytes.
func TestAddonSecretRowRefusesWhatItCannotHold(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()
	err := inTx(st, func(q Querier) error {
		return SetAddonSecret(ctx, q, AddonSecretRow{AddonKey: "demo", Ciphertext: nil, UpdatedAt: acct0})
	})
	if err == nil {
		t.Error("an empty ciphertext was stored")
	}
	err = inTx(st, func(q Querier) error {
		return SetAddonSecret(ctx, q, AddonSecretRow{AddonKey: "demo", Ciphertext: []byte{1}, Last4: "12345", UpdatedAt: acct0})
	})
	if err == nil {
		t.Error("five characters were stored as the last four")
	}
	if s := (AddonSecretRow{AddonKey: "demo", Ciphertext: []byte("fake-bytes-0000")}).String(); strings.Contains(s, "0000") || strings.Contains(s, "fake") {
		t.Errorf("a row prints its bytes: %q", s)
	}
}
