package main

import (
	"context"
	"database/sql"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/auth"
	"github.com/djm56/cairnbook/internal/server"
	"github.com/djm56/cairnbook/internal/store"
)

// This file is the automated half of the exit check of PLAN row M6.6 phase E: an upgrade across
// migration 0012, with the first admin, the keys, the sessions and the rollback, in the order an
// operator does them (docs/DESIGN.md §5.6.11, §5.6.14 item 1, §5.6.10).
//
// It lives in the command package because that is the only place that reaches every real path of
// the operator's steps: `cairnbook backup`, `cairnbook restore`, `cairnbook user add` and the
// serve listener that resolves a key. The store package cannot import the server package that
// holds Backup and Restore, so a store test could only use the lower-level calls.

// storedKey is one key of the pre-upgrade database: its name, scope, the plaintext a client.env
// would hold, and whether it is revoked.
type storedKey struct {
	name, scope, plain string
	revoked            bool
}

// preUpgradeStamp is the stored form of a timestamp (fixed width, UTC, store/codec.go). The
// migrations compare text, so a hand-written row must use the same width.
func preUpgradeStamp(at time.Time) string {
	return at.UTC().Format("2006-01-02T15:04:05.000000000Z")
}

// buildPreAccountsDB makes a database at path that holds migrations 0001 to 0011 and no more, the
// shape of a server before Accounts. The store's runner has no stop-at-version entry point outside
// package store, and adding one would be a production change, so this applies the numbered files
// from the source tree, each in a transaction with its schema_migrations row, as the runner does
// (store/migrate.go applyOne). It fails the test when the files are not 0001..0014 in a run, so a
// new migration cannot slip in unnoticed: the upgrade this test describes would then be another.
func buildPreAccountsDB(t *testing.T, path string) {
	t.Helper()
	dir := filepath.Join("..", "..", "internal", "store", "migrations")
	files, err := filepath.Glob(filepath.Join(dir, "*.sql"))
	if err != nil || len(files) < 12 {
		t.Fatalf("migration files in %s = %d (%v), want at least 12", dir, len(files), err)
	}
	name := regexp.MustCompile(`^(\d{4})_([a-z0-9_]+)\.sql$`)
	db, err := sql.Open("sqlite", path+"?_busy_timeout=5000&_foreign_keys=1&_journal_mode=WAL&_txlock=immediate")
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at TEXT NOT NULL)`); err != nil {
		t.Fatalf("create schema_migrations: %v", err)
	}
	for i, f := range files {
		m := name.FindStringSubmatch(filepath.Base(f))
		if m == nil {
			t.Fatalf("migration file %s does not match NNNN_name.sql", f)
		}
		version, _ := strconv.Atoi(m[1])
		if version != i+1 {
			t.Fatalf("migration files run out of order at %s: version %d at position %d", f, version, i+1)
		}
		if version == 12 {
			if m[2] != "accounts" {
				t.Fatalf("migration 12 is %q, want accounts", m[2])
			}
			break // stop before 0012: this is the database of the old binary
		}
		text, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		tx, err := db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(string(text)); err != nil {
			tx.Rollback()
			t.Fatalf("apply %s: %v", f, err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations (version, name, applied_at) VALUES (?, ?, ?)`,
			version, m[2], preUpgradeStamp(time.Now())); err != nil {
			tx.Rollback()
			t.Fatalf("record %s: %v", f, err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	// 0013 (redact), 0014 (project archive), 0015 (add-ons), 0016 (jobs), 0017 (add-on secrets), 0018 (review
	// inputs), 0019 (review run state) and 0020 (directive review) were checked when they were added: the test
	// opens the old file with the current store, which now runs 0012 to 0020, and asserts "12 or more", so none of
	// them changes any of its steps.
	if len(files) != 20 {
		t.Fatalf("the migration directory holds %d files; this test describes the upgrade across 0012 and must be revisited when another is added", len(files))
	}
}

// seedPreAccounts writes the rows an operator's server holds before Accounts into the database at
// path: an agent key, an operator key and a viewer key, a revoked agent key, none with an owner
// (the column does not exist yet), and one UI session each for the operator and the viewer key,
// as the 0011 schema stores them. It returns the keys with their plaintext, which a client.env
// would hold, and the token hashes of the sessions.
func seedPreAccounts(t *testing.T, path string) (keys []storedKey, sessions []string) {
	t.Helper()
	db, err := sql.Open("sqlite", path+"?_busy_timeout=5000&_foreign_keys=1&_journal_mode=WAL")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now()
	keys = []storedKey{
		{name: "deploy-agent", scope: "agent"},
		{name: "ops-operator", scope: "operator"},
		{name: "watch-viewer", scope: "viewer"},
		{name: "retired-agent", scope: "agent", revoked: true},
	}
	for i := range keys {
		plain, err := auth.NewKey()
		if err != nil {
			t.Fatalf("NewKey: %v", err)
		}
		keys[i].plain = plain
		var revoked any
		if keys[i].revoked {
			revoked = preUpgradeStamp(now)
		}
		if _, err := db.Exec(`INSERT INTO api_keys (name, hash, scope, created_at, revoked_at) VALUES (?, ?, ?, ?, ?)`,
			keys[i].name, auth.HashKey(plain), keys[i].scope, preUpgradeStamp(now), revoked); err != nil {
			t.Fatalf("seed key %s: %v", keys[i].name, err)
		}
	}
	// Sessions are made with a key that signs in to the UI: the operator and the viewer key.
	for _, name := range []string{"ops-operator", "watch-viewer"} {
		token, err := auth.NewToken()
		if err != nil {
			t.Fatalf("NewToken: %v", err)
		}
		hash := auth.HashToken(token)
		if _, err := db.Exec(`INSERT INTO ui_sessions (token_hash, key_id, created_at, expires_at, last_seen_at)
			VALUES (?, (SELECT id FROM api_keys WHERE name = ?), ?, ?, ?)`,
			hash, name, preUpgradeStamp(now), preUpgradeStamp(now.Add(12*time.Hour)), preUpgradeStamp(now)); err != nil {
			t.Fatalf("seed a session of %s: %v", name, err)
		}
		sessions = append(sessions, hash)
	}
	return keys, sessions
}

// readOnlyDB opens the database at path read-only, with no migration: the store's Open would
// run 0012 on an old file, which is what a check of the old shape must not do.
func readOnlyDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro&_busy_timeout=5000")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

// countOf runs a query that returns one count and fails the test on an error.
func countOf(t *testing.T, db *sql.DB, query string, args ...any) int {
	t.Helper()
	var n int
	if err := db.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

// TestUpgradeAcrossAccountsKeepsKeysEndsSessionsAndRollsBack is the upgrade of an operator's
// server across migration 0012, in the operator's order: a database in the pre-Accounts shape
// with an agent, an operator and a viewer key and key sessions; a backup; the upgrade (the new
// binary opens the database); the first admin by `user add --admin`; then the checks of the exit
// check. It ends with the rollback: the backup is still the pre-0012 database, and the current
// binary's restore of it upgrades it again, which is why a rollback needs the old binary.
//
// Already covered elsewhere, and not repeated in depth: migration 0012's schema and its effect on
// a v11 database (store: TestMigration0012AppliesOnV11WithData), the claim of ownerless keys by
// store.ClaimOwnerlessAPIKeys (store: TestClaimOwnerlessAPIKeys) and by `user add --admin` on a
// database the CLI made (TestUserAddAdminTakesTheOwnerlessKeys), and the backup and restore
// commands on a current database (backup_test.go, restore_test.go). What is new here is the
// whole sequence on one pre-0012 file, with the key sessions, a key from before the upgrade
// answering a real listener, and the restored database being the pre-0012 one.
func TestUpgradeAcrossAccountsKeepsKeysEndsSessionsAndRollsBack(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db := filepath.Join(dir, "cairnbook.db")

	// 1 and 2. A pre-0012 database with the keys and key sessions in it.
	buildPreAccountsDB(t, db)
	keys, sessions := seedPreAccounts(t, db)
	{
		old := readOnlyDB(t, db)
		if v := countOf(t, old, `SELECT MAX(version) FROM schema_migrations`); v != 11 {
			t.Fatalf("seeded database is at version %d, want 11", v)
		}
		if countOf(t, old, `SELECT COUNT(*) FROM sqlite_master WHERE name IN ('users', 'account_events')`) != 0 ||
			countOf(t, old, `SELECT COUNT(*) FROM pragma_table_info('api_keys') WHERE name = 'owner_id'`) != 0 {
			t.Fatal("the seeded database already has the Accounts schema")
		}
		if n := countOf(t, old, `SELECT COUNT(*) FROM api_keys`); n != len(keys) {
			t.Fatalf("seeded keys = %d, want %d", n, len(keys))
		}
		if n := countOf(t, old, `SELECT COUNT(*) FROM ui_sessions`); n != len(sessions) {
			t.Fatalf("seeded sessions = %d, want %d", n, len(sessions))
		}
	}

	// 3. The backup an operator takes before upgrading, by the real command.
	backup := filepath.Join(dir, "before-upgrade.db")
	if code, _, errs := runCmd(t, "backup", "--db", db, backup); code != 0 {
		t.Fatalf("backup: exit %d, stderr %q", code, errs)
	}

	// 4. The new binary opens the database and runs 0012.
	st, err := store.Open(db)
	if err != nil {
		t.Fatalf("open the pre-0012 database with the current store: %v", err)
	}
	if v, err := st.Version(ctx); err != nil || v < 12 {
		t.Fatalf("version after the upgrade = %d (%v), want 12 or more", v, err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	{
		up := readOnlyDB(t, db)
		// The upgrade alone gives no key an owner: that is the first admin's work (0012's header).
		if n := countOf(t, up, `SELECT COUNT(*) FROM api_keys WHERE owner_id IS NULL`); n != len(keys) {
			t.Errorf("keys with no owner after the upgrade and before the admin = %d, want %d", n, len(keys))
		}
		// Checked here, straight after the open, so it pins the session purge to 0012 and not to
		// anything the admin step might do later.
		if n := countOf(t, up, `SELECT COUNT(*) FROM ui_sessions`); n != 0 {
			t.Errorf("UI sessions after the upgrade = %d, want 0: every session ends at the upgrade", n)
		}
		for _, h := range sessions {
			if n := countOf(t, up, `SELECT COUNT(*) FROM ui_sessions WHERE token_hash = ?`, h); n != 0 {
				t.Errorf("a session from before the upgrade is still there")
			}
		}
	}

	// 5. The first admin, by the command the guide names. PLAN and the guide say --admin, and the
	// CLI has --admin (it also takes --role admin), so there is no mismatch to note.
	withStdin(t, goodPassword+"\n")
	code, _, errs := runCmd(t, "user", "add", "root", "--db", db, "--admin", "--password-stdin")
	if code != 0 || !strings.Contains(errs, "owns "+strconv.Itoa(len(keys))+" key(s)") {
		t.Fatalf("user add --admin: exit %d, stderr %q; want it to say it took %d keys", code, errs, len(keys))
	}
	admin := storedUser(t, db, "root")
	if admin.Role != "admin" {
		t.Fatalf("the first user's role = %q, want admin", admin.Role)
	}

	// 6. No key has an empty owner; each belongs to the admin. (Sessions are checked at step 4.)
	{
		up := readOnlyDB(t, db)
		if n := countOf(t, up, `SELECT COUNT(*) FROM api_keys WHERE owner_id IS NULL`); n != 0 {
			t.Errorf("keys with an empty owner after the first admin = %d, want 0", n)
		}
		if n := countOf(t, up, `SELECT COUNT(*) FROM api_keys WHERE owner_id = ?`, admin.ID); n != len(keys) {
			t.Errorf("keys owned by the admin = %d, want all %d (the revoked one included)", n, len(keys))
		}
	}

	// A key made before the upgrade still resolves and answers a call of its scope: the
	// listener resolves the bearer as it does for a client.env key. Every active key is
	// accepted, and the revoked one stays refused.
	logs := &syncWriter{}
	runCtx, stop := context.WithCancel(ctx)
	defer stop()
	stopped := make(chan error, 1)
	go func() {
		stopped <- server.Run(runCtx, server.Options{Addr: "127.0.0.1:0", DB: db, Log: logs})
	}()
	base := waitForListener(t, logs)
	client := &http.Client{Timeout: 10 * time.Second}
	for _, k := range keys {
		want := http.StatusOK
		if k.revoked {
			want = http.StatusUnauthorized
		}
		if got := agentCall(t, client, base, k.plain); got != want {
			t.Errorf("%s key %s from before the upgrade: status %d, want %d", k.scope, k.name, got, want)
		}
	}
	stop()
	select {
	case err := <-stopped:
		if err != nil {
			t.Errorf("server stopped with %v, want nil", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the server did not stop within 15s of its stop signal")
	}

	// 7. Roll back. The rollback of docs/DEPLOY.md and wiki/Upgrade.md puts the old binary and the
	// pre-upgrade backup back. The old binary is not available to a test, and the CURRENT binary's
	// restore migrates the restored copy to its own schema (server/restore.go, openRestored), so
	// a restore run here ends at version 12 again. The test therefore checks the two halves it can:
	//   a. the backup, after the upgrade and the first admin, is still the pre-0012 database, the
	//      thing the old binary is given back;
	//   b. the real restore command, run with this binary to a separate path, places that backup
	//      and then upgrades it again, so the old binary is needed for a rollback.
	assertPreAccountsDB(t, backup, keys, sessions)

	restored := filepath.Join(dir, "restored-by-new-binary.db")
	restoreSeams(t, strings.NewReader(restored+"\n"), true)
	if code, out, errs := runCmd(t, "restore", "--db", restored, backup); code != 0 {
		t.Fatalf("restore: exit %d, stdout %q, stderr %q", code, out, errs)
	}
	again := readOnlyDB(t, restored)
	if v := countOf(t, again, `SELECT MAX(version) FROM schema_migrations`); v < 12 {
		t.Errorf("a restore by the current binary left version %d; it is documented to migrate the copy, want 12 or more", v)
	}
	if n := countOf(t, again, `SELECT COUNT(*) FROM api_keys WHERE owner_id IS NULL`); n != len(keys) {
		t.Errorf("restored keys with no owner = %d, want all %d: the restore brings back the old database, not the admin's claim", n, len(keys))
	}
	if n := countOf(t, again, `SELECT COUNT(*) FROM users`); n != 0 {
		t.Errorf("users in the restored database = %d, want 0: the admin was made after the backup", n)
	}
	if n := countOf(t, again, `SELECT COUNT(*) FROM ui_sessions`); n != 0 {
		t.Errorf("sessions in the restored database = %d, want 0", n)
	}
}

// assertPreAccountsDB fails the test unless the database at path is the one seedPreAccounts wrote:
// schema version 11, no Accounts tables and no owner column, each key as written (scope, hash
// of its plaintext, revoked or not) and each key session present. It never migrates the file.
func assertPreAccountsDB(t *testing.T, path string, keys []storedKey, sessions []string) {
	t.Helper()
	old, err := store.OpenExisting(path) // refuses to migrate, so the file is not changed by the check
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	v, err := old.Version(context.Background())
	old.Close()
	if err != nil || v != 11 {
		t.Errorf("%s: version = %d (%v), want 11, the version before 0012", path, v, err)
	}
	rb := readOnlyDB(t, path)
	if n := countOf(t, rb, `SELECT COUNT(*) FROM sqlite_master WHERE name IN ('users', 'account_events')`); n != 0 {
		t.Errorf("the restored database has %d Accounts tables, want none", n)
	}
	if n := countOf(t, rb, `SELECT COUNT(*) FROM pragma_table_info('api_keys') WHERE name = 'owner_id'`); n != 0 {
		t.Errorf("the restored api_keys has an owner_id column, want none")
	}
	for _, k := range keys {
		var revoked sql.NullString
		var scope string
		if err := rb.QueryRow(`SELECT scope, revoked_at FROM api_keys WHERE name = ? AND hash = ?`,
			k.name, auth.HashKey(k.plain)).Scan(&scope, &revoked); err != nil {
			t.Errorf("restored database: key %s as written: %v", k.name, err)
			continue
		}
		if scope != k.scope || revoked.Valid != k.revoked {
			t.Errorf("restored key %s: scope %q revoked %v; want %q and %v", k.name, scope, revoked.Valid, k.scope, k.revoked)
		}
	}
	if n := countOf(t, rb, `SELECT COUNT(*) FROM api_keys`); n != len(keys) {
		t.Errorf("restored keys = %d, want %d", n, len(keys))
	}
	for _, h := range sessions {
		if n := countOf(t, rb, `SELECT COUNT(*) FROM ui_sessions WHERE token_hash = ? AND key_id IS NOT NULL`, h); n != 1 {
			t.Errorf("a session written before the upgrade is not in the restored database")
		}
	}
}
