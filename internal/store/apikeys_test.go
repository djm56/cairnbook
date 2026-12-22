package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// keyAt is an API key row for the tests: a name, a hash and a scope, made at t0.
func keyAt(name, hash, scope string, t0 time.Time) APIKeyNew {
	return APIKeyNew{Name: name, Hash: hash, Scope: scope, CreatedAt: t0}
}

// addKey adds k in its own write transaction and returns its id.
func addKey(t *testing.T, s *Store, k APIKeyNew) int64 {
	t.Helper()
	var id int64
	err := s.WithTx(context.Background(), func(q Querier) error {
		var err error
		id, err = AddAPIKey(context.Background(), q, k)
		return err
	})
	if err != nil {
		t.Fatalf("AddAPIKey %s: %v", k.Name, err)
	}
	return id
}

// TestAPIKeyListHasNoHash checks that a key comes back from the store without its
// hash. The type has no hash field, and the listed rows are printed to be sure no
// hash text is in them.
func TestAPIKeyListHasNoHash(t *testing.T) {
	if _, has := reflect.TypeOf(APIKeyInfo{}).FieldByName("Hash"); has {
		t.Fatal("APIKeyInfo has a Hash field: the store must not return a hash")
	}
	s := openTemp(t)
	t0 := time.Date(2026, 10, 31, 9, 0, 0, 0, time.UTC)
	addKey(t, s, keyAt("laptop", "deadbeefhash", "agent", t0))
	var list []APIKeyInfo
	if err := s.WithReadTx(context.Background(), func(q Querier) error {
		var err error
		list, err = ListAPIKeys(context.Background(), q)
		return err
	}); err != nil {
		t.Fatalf("ListAPIKeys: %v", err)
	}
	if len(list) != 1 || list[0].Name != "laptop" || list[0].Scope != "agent" || !list[0].CreatedAt.Equal(t0) {
		t.Fatalf("list = %+v, want one agent key laptop made at %v", list, t0)
	}
	if strings.Contains(reflect.ValueOf(list).String(), "deadbeefhash") {
		t.Error("the listed rows carry the hash")
	}
}

// TestAPIKeyScopeIsChecked checks that the schema refuses a scope outside the three
// the design names, so a bad scope cannot be stored and then read as a role.
func TestAPIKeyScopeIsChecked(t *testing.T) {
	s := openTemp(t)
	err := s.WithTx(context.Background(), func(q Querier) error {
		_, err := AddAPIKey(context.Background(), q, keyAt("root", "h1", "admin", time.Now()))
		return err
	})
	if err == nil {
		t.Fatal("scope admin was stored: the CHECK constraint must refuse it")
	}
}

// TestAPIKeyNameAndHashAreUnique checks that a second key with a taken name or a
// taken hash is refused, and that a revoked key keeps its name taken.
func TestAPIKeyNameAndHashAreUnique(t *testing.T) {
	s := openTemp(t)
	t0 := time.Now()
	addKey(t, s, keyAt("ci", "h-ci", "agent", t0))
	add := func(k APIKeyNew) error {
		return s.WithTx(context.Background(), func(q Querier) error {
			_, err := AddAPIKey(context.Background(), q, k)
			return err
		})
	}
	if err := add(keyAt("ci", "h-other", "agent", t0)); err == nil {
		t.Error("a second key named ci was stored")
	}
	if err := add(keyAt("other", "h-ci", "agent", t0)); err == nil {
		t.Error("a second key with the same hash was stored")
	}
	if err := s.WithTx(context.Background(), func(q Querier) error {
		return RevokeAPIKey(context.Background(), q, "ci", t0)
	}); err != nil {
		t.Fatalf("RevokeAPIKey: %v", err)
	}
	if err := add(keyAt("ci", "h-again", "agent", t0)); err == nil {
		t.Error("a name of a revoked key was reused: the row must keep the name")
	}
}

// TestFindActiveAPIKey checks that the active key with a hash is found, and that a
// revoked key and an unknown hash are both not found.
func TestFindActiveAPIKey(t *testing.T) {
	s := openTemp(t)
	t0 := time.Now()
	id := addKey(t, s, keyAt("ops", "h-ops", "operator", t0))
	find := func(hash string) (APIKeyInfo, error) {
		var k APIKeyInfo
		err := s.WithReadTx(context.Background(), func(q Querier) error {
			var err error
			k, err = FindActiveAPIKey(context.Background(), q, hash)
			return err
		})
		return k, err
	}
	k, err := find("h-ops")
	if err != nil || k.ID != id || k.Scope != "operator" {
		t.Fatalf("find active = %+v, %v; want id %d, operator", k, err, id)
	}
	if _, err := find("nobody"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown hash: err = %v, want ErrNotFound", err)
	}
	if err := s.WithTx(context.Background(), func(q Querier) error {
		return RevokeAPIKey(context.Background(), q, "ops", t0)
	}); err != nil {
		t.Fatalf("RevokeAPIKey: %v", err)
	}
	if _, err := find("h-ops"); !errors.Is(err, ErrNotFound) {
		t.Errorf("revoked key: err = %v, want ErrNotFound", err)
	}
}

// TestRevokeAPIKeyOnce checks that a revocation sets revoked_at on the active key,
// and that a second revocation of the same name is not found: the first time stands.
func TestRevokeAPIKeyOnce(t *testing.T) {
	s := openTemp(t)
	t0 := time.Date(2026, 10, 31, 9, 0, 0, 0, time.UTC)
	addKey(t, s, keyAt("ci", "h-ci", "agent", t0))
	first := t0.Add(time.Hour)
	revoke := func(at time.Time) error {
		return s.WithTx(context.Background(), func(q Querier) error {
			return RevokeAPIKey(context.Background(), q, "ci", at)
		})
	}
	if err := revoke(first); err != nil {
		t.Fatalf("first revoke: %v", err)
	}
	if err := revoke(first.Add(time.Hour)); !errors.Is(err, ErrNotFound) {
		t.Errorf("second revoke: err = %v, want ErrNotFound", err)
	}
	var list []APIKeyInfo
	_ = s.WithReadTx(context.Background(), func(q Querier) error {
		var err error
		list, err = ListAPIKeys(context.Background(), q)
		return err
	})
	if len(list) != 1 || list[0].RevokedAt == nil || !list[0].RevokedAt.Equal(first) {
		t.Errorf("revoked_at = %+v, want %v", list, first)
	}
}

// TestTouchAPIKey checks that touch sets last_used_at, and that a touch of an id
// with no row is not found.
func TestTouchAPIKey(t *testing.T) {
	s := openTemp(t)
	t0 := time.Date(2026, 10, 31, 9, 0, 0, 0, time.UTC)
	id := addKey(t, s, keyAt("ci", "h-ci", "agent", t0))
	used := t0.Add(5 * time.Minute)
	if err := s.WithTx(context.Background(), func(q Querier) error {
		return TouchAPIKey(context.Background(), q, id, used)
	}); err != nil {
		t.Fatalf("TouchAPIKey: %v", err)
	}
	var list []APIKeyInfo
	_ = s.WithReadTx(context.Background(), func(q Querier) error {
		var err error
		list, err = ListAPIKeys(context.Background(), q)
		return err
	})
	if len(list) != 1 || list[0].LastUsedAt == nil || !list[0].LastUsedAt.Equal(used) {
		t.Errorf("last_used_at = %+v, want %v", list, used)
	}
	err := s.WithTx(context.Background(), func(q Querier) error {
		return TouchAPIKey(context.Background(), q, id+99, used)
	})
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("touch of a missing id: err = %v, want ErrNotFound", err)
	}
}

// TestTouchAPIKeyIfStale checks the conditional stamp: an empty stamp is written, a stamp newer
// than the cutoff is left alone, one at or before it is written, and an id with no row is
// neither written nor an error.
func TestTouchAPIKeyIfStale(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	t0 := time.Date(2026, 10, 31, 9, 0, 0, 0, time.UTC)
	id := addKey(t, s, keyAt("ci", "h-ci", "agent", t0))
	touch := func(id int64, at time.Time) bool {
		t.Helper()
		var wrote bool
		if err := s.WithTx(ctx, func(q Querier) error {
			var err error
			wrote, err = TouchAPIKeyIfStale(ctx, q, id, at, at.Add(-time.Minute))
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return wrote
	}
	stamp := func() time.Time {
		t.Helper()
		var k APIKeyInfo
		if err := s.WithReadTx(ctx, func(q Querier) error {
			var err error
			k, err = GetAPIKeyByID(ctx, q, id)
			return err
		}); err != nil || k.LastUsedAt == nil {
			t.Fatalf("read stamp: %v, %+v", err, k)
		}
		return *k.LastUsedAt
	}

	if !touch(id, t0) || !stamp().Equal(t0) {
		t.Fatalf("an empty stamp was not written")
	}
	if touch(id, t0.Add(59*time.Second)) || !stamp().Equal(t0) {
		t.Errorf("a stamp 59s old was written over")
	}
	if !touch(id, t0.Add(time.Minute)) || !stamp().Equal(t0.Add(time.Minute)) {
		t.Errorf("a stamp a full minute old was not written")
	}
	if touch(id+99, t0) {
		t.Errorf("an id with no row reported a write")
	}
}

// TestDeleteKeySessions checks that only the sessions of the named key go.
func TestDeleteKeySessions(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	t0 := time.Date(2026, 10, 31, 9, 0, 0, 0, time.UTC)
	a := addKey(t, s, keyAt("a", "h-a", "operator", t0))
	b := addKey(t, s, keyAt("b", "h-b", "operator", t0))
	if err := s.WithTx(ctx, func(q Querier) error {
		for _, n := range []struct {
			hash string
			key  int64
		}{{"s1", a}, {"s2", a}, {"s3", b}} {
			if err := CreateUISession(ctx, q, UISessionNew{
				TokenHash: n.hash, KeyID: n.key, CreatedAt: t0, ExpiresAt: t0.Add(time.Hour), LastSeenAt: t0,
			}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var n int64
	if err := s.WithTx(ctx, func(q Querier) error {
		var err error
		n, err = DeleteKeySessions(ctx, q, a)
		return err
	}); err != nil || n != 2 {
		t.Fatalf("DeleteKeySessions = %d, %v; want 2", n, err)
	}
	var left int
	if err := s.QueryRowContext(ctx, `SELECT COUNT(*) FROM ui_sessions WHERE key_id = ?`, b).Scan(&left); err != nil || left != 1 {
		t.Errorf("the other key has %d sessions (%v), want 1", left, err)
	}
}

// TestAPIKeyMigrationRefusesARow checks the assert in migration 0004. A v1 database
// that holds an api_keys row is not migrated: the migration fails, and the row is
// still there. Replacing the table must never drop a key unseen.
func TestAPIKeyMigrationRefusesARow(t *testing.T) {
	list, err := loadMigrations(migrationFiles)
	if err != nil {
		t.Fatalf("loadMigrations: %v", err)
	}
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "cairnbook.db")+"?"+dsnOptions)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := migrate(db, list[:3]); err != nil {
		t.Fatalf("migrate to v3: %v", err)
	}
	// The v1 shape: scopes, not scope.
	if _, err := db.Exec(`INSERT INTO api_keys (name, hash, scopes, created_at)
		VALUES ('old', 'h-old', 'agent', '2026-10-30T09:00:00.000000000Z')`); err != nil {
		t.Fatalf("insert v1 key: %v", err)
	}
	err = migrate(db, list)
	// The refusal is the CHECK of the assert, and its column names the cause. A
	// failure of any other kind, such as a syntax error, must not pass this test.
	if err == nil || !strings.Contains(err.Error(), "CHECK constraint failed: api_keys_must_be_empty") {
		t.Fatalf("migrate with a key row: err = %v, want the assert's CHECK failure from migration 0004", err)
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM api_keys WHERE name = 'old'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("the v1 key row: count %d, err %v; want it kept", n, err)
	}
	var v int
	if err := db.QueryRow(`SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&v); err != nil || v != 3 {
		t.Fatalf("schema version = %d, err %v; want 3 after the refusal", v, err)
	}
}

// failingQuerier fails every statement, as a database that is locked or gone would.
type failingQuerier struct{}

func (failingQuerier) ExecContext(context.Context, string, ...any) (sql.Result, error) {
	return nil, errors.New("database is locked")
}

func (failingQuerier) QueryContext(context.Context, string, ...any) (*sql.Rows, error) {
	return nil, errors.New("database is locked")
}

func (failingQuerier) QueryRowContext(context.Context, string, ...any) *sql.Row {
	return nil
}

// TestRevokeAPIKeyDatabaseErrorDoesNotEchoTheName checks that a database error on revoke does not
// repeat the name it was given, since a name may be a whole key pasted into the name position.
func TestRevokeAPIKeyDatabaseErrorDoesNotEchoTheName(t *testing.T) {
	name := "cairnbook_" + strings.Repeat("Q", 43)
	err := RevokeAPIKey(context.Background(), failingQuerier{}, name, time.Now())
	if err == nil {
		t.Fatal("RevokeAPIKey on a failing database = nil, want the error")
	}
	if strings.Contains(err.Error(), name) {
		t.Errorf("the database error repeats the name: %v", err)
	}
}

// TestRevokeAPIKeyNotFoundDoesNotEchoTheName checks that a revoke of a name with no active key
// returns ErrNotFound without repeating the name, since the name may be a whole key pasted into
// the name position (#245, W3).
func TestRevokeAPIKeyNotFoundDoesNotEchoTheName(t *testing.T) {
	s := openTemp(t)
	name := "cairnbook_" + strings.Repeat("Q", 43)
	err := s.WithTx(context.Background(), func(q Querier) error {
		return RevokeAPIKey(context.Background(), q, name, time.Now())
	})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("RevokeAPIKey with no such key: err = %v, want ErrNotFound", err)
	}
	if strings.Contains(err.Error(), name) {
		t.Errorf("the not-found error repeats the name: %v", err)
	}
}
