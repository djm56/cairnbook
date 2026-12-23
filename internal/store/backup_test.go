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

// TestAcquireExclusiveRefusesAnIdleOpenDatabase checks the probe the restore uses: a database that
// another connection has open is ErrInUse, even when that connection is idle, and once it closes the
// lock is taken.
func TestAcquireExclusiveRefusesAnIdleOpenDatabase(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "cairnbook.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := AcquireExclusive(ctx, path); !errors.Is(err, ErrInUse) {
		t.Fatalf("AcquireExclusive with an open store: err = %v, want ErrInUse", err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	lock, err := AcquireExclusive(ctx, path)
	if err != nil {
		t.Fatalf("AcquireExclusive after the store closed: %v", err)
	}
	if err := lock.Release(); err != nil {
		t.Fatalf("Release: %v", err)
	}
	again, err := Open(path)
	if err != nil {
		t.Fatalf("Open after Release: %v", err)
	}
	again.Close()
}

// TestOpenExistingRefusesWhatIsNotACairnbookDatabase checks that a file with no schema, and one whose
// schema is newer than this build, are refused, and that neither is migrated.
func TestOpenExistingRefusesWhatIsNotACairnbookDatabase(t *testing.T) {
	dir := t.TempDir()
	plain := filepath.Join(dir, "plain.db")
	raw, err := sql.Open("sqlite", plain)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`CREATE TABLE notes (id INTEGER PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	raw.Close()
	if _, err := OpenExisting(plain); err == nil || !strings.Contains(err.Error(), "not a Cairnbook database") {
		t.Errorf("OpenExisting of a file with no schema: err = %v, want not a Cairnbook database", err)
	}

	newer := filepath.Join(dir, "newer.db")
	st, err := Open(newer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`INSERT INTO schema_migrations (version, name, applied_at) VALUES (99, 'future', 'x')`); err != nil {
		t.Fatal(err)
	}
	st.Close()
	if _, err := OpenExisting(newer); err == nil || !strings.Contains(err.Error(), "newer than this build") {
		t.Errorf("OpenExisting of a newer schema: err = %v, want the newer-than-this-build refusal", err)
	}
}

// TestOpenExistingDoesNotMigrate checks that a database at an older schema is opened as it is:
// OpenExisting does not apply the migrations Open would.
func TestOpenExistingDoesNotMigrate(t *testing.T) {
	list, err := loadMigrations(migrationFiles)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite", path+"?"+dsnOptions)
	if err != nil {
		t.Fatal(err)
	}
	if err := migrate(db, list[:4]); err != nil {
		t.Fatal(err)
	}
	db.Close()

	st, err := OpenExisting(path)
	if err != nil {
		t.Fatalf("OpenExisting of a version 4 database: %v", err)
	}
	defer st.Close()
	if v, err := st.Version(context.Background()); err != nil || v != 4 {
		t.Errorf("Version after OpenExisting = %d (%v), want 4: it must not migrate", v, err)
	}
}

// TestOpenExistingReadOnlyWritesNothing checks the read-only open of a WAL-mode file: it reads the
// schema version, refuses a write, leaves no side file beside the file, and does not change the file.
// The path holds "?" and "#", which a plain DSN would cut off at the first "?".
func TestOpenExistingReadOnlyWritesNothing(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a?x#y")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	// Open reads a plain DSN up to the first "?", so the file is made in a plain folder and copied in.
	made := filepath.Join(t.TempDir(), "made.db")
	st, err := Open(made)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(made)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "copy.db")
	if err := os.WriteFile(path, before, 0o600); err != nil {
		t.Fatal(err)
	}
	ro, err := OpenExistingReadOnly(path)
	if err != nil {
		t.Fatalf("OpenExistingReadOnly: %v", err)
	}
	if v, err := ro.Version(context.Background()); err != nil || v == 0 {
		t.Errorf("Version = %d (%v)", v, err)
	}
	if err := ro.IntegrityCheck(context.Background()); err != nil {
		t.Errorf("IntegrityCheck: %v", err)
	}
	if _, err := ro.db.Exec(`CREATE TABLE nope (id INTEGER)`); err == nil {
		t.Error("a write on a read-only open succeeded")
	}
	if err := ro.Close(); err != nil {
		t.Fatal(err)
	}
	ents, err := os.ReadDir(dir)
	if err != nil || len(ents) != 1 {
		t.Errorf("the folder holds %d entries (%v), want only copy.db", len(ents), err)
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Error("the file changed")
	}
	if _, err := OpenExistingReadOnly(filepath.Join(dir, "missing.db")); err == nil {
		t.Error("a missing file was opened")
	}
}

// TestIntegrityCheckPassesAFreshDatabase checks the integrity check on a database the store made.
func TestIntegrityCheckPassesAFreshDatabase(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "cairnbook.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.IntegrityCheck(context.Background()); err != nil {
		t.Errorf("IntegrityCheck of a fresh database: %v", err)
	}
}
