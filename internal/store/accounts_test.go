package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// acct0 is the fixed "now" of the accounts tests. The store takes every time as an
// argument, so a test moves time by passing another value.
var acct0 = time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)

// userAt returns a user to create with the hash "hash-<name>" and the DESIGN §5.6.2
// parameters, made at acct0 by a server command.
func userAt(name, role string) UserNew {
	return UserNew{
		Username: name, PasswordHash: "hash-" + name,
		HashMemoryKiB: 19456, HashIterations: 2, HashParallelism: 1,
		Role: role, CreatedAt: acct0,
	}
}

// addUser creates u in its own write transaction and returns its id.
func addUser(t *testing.T, st *Store, u UserNew) int64 {
	t.Helper()
	var id int64
	if err := st.WithTx(context.Background(), func(q Querier) error {
		var err error
		id, err = CreateUser(context.Background(), q, u)
		return err
	}); err != nil {
		t.Fatalf("CreateUser %s: %v", u.Username, err)
	}
	return id
}

// getUser reads a user by id.
func getUser(t *testing.T, st *Store, id int64) UserInfo {
	t.Helper()
	u, err := GetUserByID(context.Background(), st, id)
	if err != nil {
		t.Fatalf("GetUserByID %d: %v", id, err)
	}
	return u
}

// inTx runs fn in one write transaction and returns its error unwrapped.
func inTx(st *Store, fn func(q Querier) error) error {
	return st.WithTx(context.Background(), fn)
}

// mustTx runs fn in one write transaction and fails the test on an error.
func mustTx(t *testing.T, st *Store, fn func(q Querier) error) {
	t.Helper()
	if err := inTx(st, fn); err != nil {
		t.Fatal(err)
	}
}

// userSessionAttempt is a sign-in of user id that verified hash, with a session row
// "tok" made at acct0.
func userSessionAttempt(id int64, hash string) UserSessionAttempt {
	return UserSessionAttempt{
		UserID: id, VerifiedHash: hash, Now: acct0,
		Session: UISessionNew{TokenHash: "tok", CreatedAt: acct0, ExpiresAt: acct0.Add(12 * time.Hour), LastSeenAt: acct0},
	}
}

// TestMigration0012AppliesOnV11WithData upgrades a database at version 11 that holds
// keys (one revoked) and a key session, and checks that migration 0012 adds its tables,
// indexes and triggers, keeps every key with no owner, ends the old session, and records
// version 12.
func TestMigration0012AppliesOnV11WithData(t *testing.T) {
	ctx := context.Background()
	list, err := loadMigrations(migrationFiles)
	if err != nil {
		t.Fatalf("loadMigrations: %v", err)
	}
	if len(list) < 12 || list[11].name != "accounts" {
		t.Fatalf("migration 12 = %+v, want accounts", list)
	}
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "cairnbook.db")+"?"+dsnOptions)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	defer db.Close()
	if err := migrate(db, list[:11]); err != nil {
		t.Fatalf("migrate to v11: %v", err)
	}
	const stamp = "2026-12-01T10:00:00.000000000Z"
	for _, q := range []string{
		`INSERT INTO api_keys (name, hash, scope, created_at) VALUES ('agent-1', 'h1', 'agent', '` + stamp + `')`,
		`INSERT INTO api_keys (name, hash, scope, created_at, revoked_at) VALUES ('old', 'h2', 'viewer', '` + stamp + `', '` + stamp + `')`,
		`INSERT INTO ui_sessions (token_hash, key_id, created_at, expires_at, last_seen_at)
			VALUES ('tok-old', 1, '` + stamp + `', '` + stamp + `', '` + stamp + `')`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("seed v11: %v\n%s", err, q)
		}
	}
	for _, name := range []string{"users", "account_events"} {
		if tableExists(t, db, name) {
			t.Fatalf("%s exists at version 11", name)
		}
	}

	if err := migrate(db, list[:12]); err != nil {
		t.Fatalf("migrate to v12: %v", err)
	}
	if v, err := currentVersion(ctx, db); err != nil || v != 12 {
		t.Errorf("version = %d, err %v; want 12", v, err)
	}
	for _, name := range []string{"users", "account_events", "ui_sessions"} {
		if !tableExists(t, db, name) {
			t.Errorf("%s missing after migration 0012", name)
		}
	}
	for _, name := range []string{"api_keys_owner_id", "ui_sessions_expires_at", "ui_sessions_last_seen_at",
		"ui_sessions_key_id", "ui_sessions_user_id", "account_events_occurred_at"} {
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = ?`, name).Scan(&n); err != nil || n != 1 {
			t.Errorf("index %s: count %d (%v), want 1", name, n, err)
		}
	}
	if n := countRowsDB(t, db, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'trigger' AND tbl_name = 'account_events'`); n != 2 {
		t.Errorf("triggers on account_events = %d, want 2", n)
	}
	// The keys are kept, revoked one included, and none has an owner yet.
	if n := countRowsDB(t, db, `SELECT COUNT(*) FROM api_keys`); n != 2 {
		t.Errorf("api_keys = %d, want 2", n)
	}
	if n := countRowsDB(t, db, `SELECT COUNT(*) FROM api_keys WHERE owner_id IS NOT NULL`); n != 0 {
		t.Errorf("keys with an owner after the migration = %d, want 0", n)
	}
	// Every session ends at the upgrade.
	if n := countRowsDB(t, db, `SELECT COUNT(*) FROM ui_sessions`); n != 0 {
		t.Errorf("ui_sessions after the migration = %d, want 0", n)
	}
	// A key session is still accepted, and a user session now is too.
	if _, err := db.Exec(`INSERT INTO ui_sessions (token_hash, key_id, created_at, expires_at, last_seen_at)
		VALUES ('tok-new', 1, 'x', 'x', 'x')`); err != nil {
		t.Errorf("key session on the upgraded database: %v", err)
	}
	if n := countRowsDB(t, db, `SELECT COUNT(*) FROM pragma_foreign_key_check`); n != 0 {
		t.Errorf("foreign key violations after the migration = %d, want 0", n)
	}
}

// TestAccountEventsAreAppendOnly checks that the database refuses UPDATE and DELETE on
// account_events, by the triggers of migration 0012, and that the row is unchanged.
func TestAccountEventsAreAppendOnly(t *testing.T) {
	st := openTemp(t)
	mustTx(t, st, func(q Querier) error {
		return InsertAccountEvent(context.Background(), q, AccountEventNew{
			OccurredAt: acct0, ActorKind: "server", Action: "user.create"})
	})
	for _, stmt := range []string{
		`UPDATE account_events SET action = 'x'`,
		`DELETE FROM account_events`,
	} {
		_, err := st.db.Exec(stmt)
		if err == nil || !strings.Contains(err.Error(), "append-only") {
			t.Errorf("%s: err = %v, want the append-only refusal", stmt, err)
		}
	}
	var action, detail string
	if err := st.db.QueryRow(`SELECT action, detail FROM account_events`).Scan(&action, &detail); err != nil ||
		action != "user.create" || detail != "{}" {
		t.Errorf("row after the refused writes = %q, %q, err %v; want user.create and {}", action, detail, err)
	}
}

// TestInsertAccountEventFields checks what the insert function stores: ids as NULL when
// zero, the address cut to 64 bytes, the detail kept, and the refusals (bad JSON, an
// actor kind outside the three, an actor id that names no user).
func TestInsertAccountEventFields(t *testing.T) {
	st := openTemp(t)
	admin := addUser(t, st, userAt("root", "admin"))
	keyID := addKey(t, st, keyAt("k", "hash-k", "agent", acct0))
	long := strings.Repeat("a", 100)
	mustTx(t, st, func(q Querier) error {
		return InsertAccountEvent(context.Background(), q, AccountEventNew{
			OccurredAt: acct0, ActorKind: "user", ActorUserID: admin, ViaKeyID: keyID,
			Action: "key.revoke", TargetKeyID: keyID, RemoteAddr: long, Detail: `{"scope":"agent"}`})
	})
	var actor, via, targetUser, targetKey sql.NullInt64
	var addr, detail, at string
	if err := st.db.QueryRow(`SELECT actor_user_id, via_key_id, target_user_id, target_key_id, remote_addr, detail, occurred_at
		FROM account_events`).Scan(&actor, &via, &targetUser, &targetKey, &addr, &detail, &at); err != nil {
		t.Fatal(err)
	}
	if actor.Int64 != admin || via.Int64 != keyID || targetUser.Valid || targetKey.Int64 != keyID {
		t.Errorf("ids = actor %v via %v target user %v target key %v; want %d, %d, NULL, %d",
			actor, via, targetUser, targetKey, admin, keyID, keyID)
	}
	if len(addr) != 64 || detail != `{"scope":"agent"}` || at != formatTime(acct0) {
		t.Errorf("addr len %d, detail %q, at %q; want 64, the JSON, %q", len(addr), detail, at, formatTime(acct0))
	}
	for name, e := range map[string]AccountEventNew{
		"detail that is not JSON": {OccurredAt: acct0, ActorKind: "server", Action: "a", Detail: "not json"},
		"actor kind outside":      {OccurredAt: acct0, ActorKind: "robot", Action: "a"},
		"actor user that is none": {OccurredAt: acct0, ActorKind: "user", ActorUserID: 999, Action: "a"},
	} {
		if err := inTx(st, func(q Querier) error { return InsertAccountEvent(context.Background(), q, e) }); err == nil {
			t.Errorf("%s: the insert was accepted", name)
		}
	}
}

// TestUsernamesFoldToAsciiLowerCase checks that FoldUsername lowers only ASCII, and that
// two names with one folded form collide in the schema while the name is kept as typed.
func TestUsernamesFoldToAsciiLowerCase(t *testing.T) {
	for in, want := range map[string]string{"Ana": "ana", "ANA": "ana", "a.b-C_9": "a.b-c_9", "Ñandú": "Ñandú"} {
		if got := FoldUsername(in); got != want {
			t.Errorf("FoldUsername(%q) = %q, want %q", in, got, want)
		}
	}
	st := openTemp(t)
	id := addUser(t, st, userAt("Ana", "viewer"))
	err := inTx(st, func(q Querier) error {
		_, err := CreateUser(context.Background(), q, userAt("ana", "operator"))
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "UNIQUE constraint failed") {
		t.Fatalf("CreateUser of a name that folds to a taken one = %v, want a UNIQUE refusal", err)
	}
	if strings.Contains(err.Error(), "ana") {
		t.Errorf("the refusal repeats the name: %v", err)
	}
	u, err := GetUserByName(context.Background(), st, "ANA")
	if err != nil || u.ID != id || u.Username != "Ana" {
		t.Errorf("GetUserByName(ANA) = %+v, %v; want the user made as Ana", u, err)
	}
	if _, err := GetUserByName(context.Background(), st, "nobody"); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetUserByName of an unknown name = %v, want ErrNotFound", err)
	}
	if _, err := GetUserByID(context.Background(), st, 999); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetUserByID of an unknown id = %v, want ErrNotFound", err)
	}
}

// TestUserCreateAndReadRoundTrip checks every column of a user written and read back,
// for a one-time password made by an admin, and the role CHECK.
func TestUserCreateAndReadRoundTrip(t *testing.T) {
	st := openTemp(t)
	admin := addUser(t, st, userAt("root", "admin"))
	expires := acct0.Add(24 * time.Hour)
	n := userAt("ana", "operator")
	n.MustChange, n.TempExpiresAt, n.CreatedBy = true, &expires, admin
	id := addUser(t, st, n)

	u := getUser(t, st, id)
	if u.Username != "ana" || u.PasswordHash != "hash-ana" || u.HashMemoryKiB != 19456 || u.HashIterations != 2 ||
		u.HashParallelism != 1 || u.Role != "operator" || !u.MustChange || u.CreatedBy != admin {
		t.Errorf("user = %+v", u)
	}
	if u.TempExpiresAt == nil || !u.TempExpiresAt.Equal(expires) || u.TempConsumedAt != nil || u.DisabledAt != nil ||
		u.LockedUntil != nil || u.HeldAt != nil || u.LastFailedAt != nil || u.FailedCount != 0 || u.RunFailedCount != 0 {
		t.Errorf("time and counter fields = %+v", u)
	}
	if !u.CreatedAt.Equal(acct0) || !u.UpdatedAt.Equal(acct0) || !u.PasswordChangedAt.Equal(acct0) {
		t.Errorf("times = %v %v %v, want acct0 for all three", u.CreatedAt, u.UpdatedAt, u.PasswordChangedAt)
	}
	if first := getUser(t, st, admin); first.CreatedBy != 0 {
		t.Errorf("a server-made user has CreatedBy %d, want 0", first.CreatedBy)
	}
	list, err := ListUsers(context.Background(), st)
	if err != nil || len(list) != 2 || list[0].ID != admin || list[1].ID != id {
		t.Errorf("ListUsers = %v, %v; want the two users in id order", list, err)
	}
	err = inTx(st, func(q Querier) error {
		_, err := CreateUser(context.Background(), q, userAt("eve", "agent"))
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "CHECK constraint failed") {
		t.Errorf("CreateUser with the role agent = %v, want a CHECK refusal", err)
	}
}

// TestUserLifecycleWrites checks the single-purpose writes: the last-admin count, disable
// and enable, a role change, the lock state, unlock leaving a hold, and ErrNotFound for a
// missing user.
func TestUserLifecycleWrites(t *testing.T) {
	ctx := context.Background()
	st := openTemp(t)
	addUser(t, st, userAt("root", "admin"))
	second := addUser(t, st, userAt("boss", "admin"))
	viewer := addUser(t, st, userAt("vee", "viewer"))
	count := func() int {
		n, err := CountEnabledAdmins(ctx, st)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if got := count(); got != 2 {
		t.Fatalf("enabled admins = %d, want 2", got)
	}

	later := acct0.Add(time.Hour)
	mustTx(t, st, func(q Querier) error { return DisableUser(ctx, q, second, later) })
	mustTx(t, st, func(q Querier) error { return DisableUser(ctx, q, second, later.Add(time.Hour)) }) // again: first time stands
	if got := count(); got != 1 {
		t.Errorf("enabled admins after a disable = %d, want 1", got)
	}
	if u := getUser(t, st, second); u.DisabledAt == nil || !u.DisabledAt.Equal(later) || !u.UpdatedAt.Equal(later.Add(time.Hour)) {
		t.Errorf("disabled user = %+v, want disabled_at %v", u, later)
	}
	mustTx(t, st, func(q Querier) error { return EnableUser(ctx, q, second, later) })
	if got := count(); got != 2 {
		t.Errorf("enabled admins after enable = %d, want 2", got)
	}
	mustTx(t, st, func(q Querier) error { return SetUserRole(ctx, q, second, "viewer", later) })
	if got := count(); got != 1 {
		t.Errorf("enabled admins after a demotion = %d, want 1", got)
	}
	if err := inTx(st, func(q Querier) error { return SetUserRole(ctx, q, second, "owner", later) }); err == nil {
		t.Error("a role outside the three was accepted")
	}

	// The lock and the hold: set, round-trip, unlock clears the lock only.
	failed, locked, held := later, later.Add(15*time.Minute), later.Add(-time.Hour)
	state := UserLockState{FailedCount: 10, LastFailedAt: &failed, LockedUntil: &locked, RunFailedCount: 100, HeldAt: &held}
	mustTx(t, st, func(q Querier) error { return SetUserLockState(ctx, q, viewer, state) })
	u := getUser(t, st, viewer)
	if u.FailedCount != 10 || u.RunFailedCount != 100 || u.LastFailedAt == nil || !u.LastFailedAt.Equal(failed) ||
		u.LockedUntil == nil || !u.LockedUntil.Equal(locked) || u.HeldAt == nil || !u.HeldAt.Equal(held) {
		t.Errorf("lock state read back = %+v", u)
	}
	if !u.UpdatedAt.Equal(acct0) {
		t.Errorf("a counter write moved updated_at to %v; it must not", u.UpdatedAt)
	}
	mustTx(t, st, func(q Querier) error { return ClearUserLock(ctx, q, viewer) })
	u = getUser(t, st, viewer)
	if u.FailedCount != 0 || u.LastFailedAt != nil || u.LockedUntil != nil || u.RunFailedCount != 100 || u.HeldAt == nil {
		t.Errorf("after unlock = %+v; want the lock cleared and the hold and its count left", u)
	}

	for name, fn := range map[string]func(q Querier) error{
		"lock state": func(q Querier) error { return SetUserLockState(ctx, q, 999, UserLockState{}) },
		"unlock":     func(q Querier) error { return ClearUserLock(ctx, q, 999) },
		"disable":    func(q Querier) error { return DisableUser(ctx, q, 999, later) },
		"enable":     func(q Querier) error { return EnableUser(ctx, q, 999, later) },
		"role":       func(q Querier) error { return SetUserRole(ctx, q, 999, "viewer", later) },
	} {
		if err := inTx(st, fn); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s of a missing user = %v, want ErrNotFound", name, err)
		}
	}
}

// TestSetUserPassword checks the password writes: a change that clears the one-time
// columns, the condition on the stored hash, a reset that sets a one-time password and
// lifts a hold, and the re-hash that leaves everything else alone.
func TestSetUserPassword(t *testing.T) {
	ctx := context.Background()
	st := openTemp(t)
	id := addUser(t, st, userAt("ana", "operator"))
	held := acct0
	mustTx(t, st, func(q Querier) error {
		return SetUserLockState(ctx, q, id, UserLockState{FailedCount: 7, RunFailedCount: 100, HeldAt: &held})
	})

	// A reset: a one-time password, the lock and the hold cleared, no condition.
	expires := acct0.Add(24 * time.Hour)
	var ok bool
	mustTx(t, st, func(q Querier) (err error) {
		ok, err = SetUserPassword(ctx, q, id, UserPasswordSet{PasswordHash: "otp-1", HashMemoryKiB: 19456, HashIterations: 2,
			HashParallelism: 1, MustChange: true, TempExpiresAt: &expires, ClearLockout: true, At: acct0.Add(time.Minute)})
		return
	})
	u := getUser(t, st, id)
	if !ok || u.PasswordHash != "otp-1" || !u.MustChange || u.TempExpiresAt == nil || u.TempConsumedAt != nil ||
		u.FailedCount != 0 || u.RunFailedCount != 0 || u.HeldAt != nil || !u.PasswordChangedAt.Equal(acct0.Add(time.Minute)) {
		t.Errorf("after a reset ok=%v user=%+v", ok, u)
	}

	// A change that expects the wrong hash writes nothing.
	mustTx(t, st, func(q Querier) (err error) {
		ok, err = SetUserPassword(ctx, q, id, UserPasswordSet{PasswordHash: "mine", ExpectHash: "stale", At: acct0.Add(time.Hour)})
		return
	})
	if ok || getUser(t, st, id).PasswordHash != "otp-1" {
		t.Errorf("a change expecting a stale hash: ok=%v hash=%q; want false and the hash unchanged", ok, getUser(t, st, id).PasswordHash)
	}
	// With the right hash it writes, clears must_change and the one-time columns, and leaves the lock alone.
	mustTx(t, st, func(q Querier) error {
		return SetUserLockState(ctx, q, id, UserLockState{FailedCount: 2, RunFailedCount: 3})
	})
	mustTx(t, st, func(q Querier) (err error) {
		ok, err = SetUserPassword(ctx, q, id, UserPasswordSet{PasswordHash: "mine", HashMemoryKiB: 19456, HashIterations: 2,
			HashParallelism: 1, ExpectHash: "otp-1", At: acct0.Add(time.Hour)})
		return
	})
	u = getUser(t, st, id)
	if !ok || u.PasswordHash != "mine" || u.MustChange || u.TempExpiresAt != nil || u.TempConsumedAt != nil ||
		u.FailedCount != 2 || u.RunFailedCount != 3 {
		t.Errorf("after a change ok=%v user=%+v", ok, u)
	}

	// The re-hash: new hash and parameters under the same password; nothing else moves.
	mustTx(t, st, func(q Querier) (err error) {
		ok, err = RehashUserPassword(ctx, q, id, "mine", "mine-2", 32768, 3, 1, acct0.Add(2*time.Hour))
		return
	})
	u = getUser(t, st, id)
	if !ok || u.PasswordHash != "mine-2" || u.HashMemoryKiB != 32768 || u.HashIterations != 3 ||
		!u.PasswordChangedAt.Equal(acct0.Add(time.Hour)) || u.FailedCount != 2 {
		t.Errorf("after a re-hash ok=%v user=%+v", ok, u)
	}
	mustTx(t, st, func(q Querier) (err error) {
		ok, err = RehashUserPassword(ctx, q, id, "mine", "mine-3", 1, 1, 1, acct0)
		return
	})
	if ok || getUser(t, st, id).PasswordHash != "mine-2" {
		t.Errorf("a re-hash expecting a stale hash: ok=%v; want false and nothing written", ok)
	}
}

// TestUISessionCheckRefusesBothAndNeither checks the CHECK of the rebuilt ui_sessions
// table: a row with a key and a user, and a row with neither, are refused; a row with
// one is accepted.
func TestUISessionCheckRefusesBothAndNeither(t *testing.T) {
	st := openTemp(t)
	userID := addUser(t, st, userAt("ana", "viewer"))
	keyID := addKey(t, st, keyAt("k", "hash-k", "viewer", acct0))
	row := func(hash string, key, user int64) UISessionNew {
		return UISessionNew{TokenHash: hash, KeyID: key, UserID: user, CreatedAt: acct0,
			ExpiresAt: acct0.Add(time.Hour), LastSeenAt: acct0}
	}
	for name, s := range map[string]UISessionNew{"both": row("both", keyID, userID), "neither": row("neither", 0, 0)} {
		err := inTx(st, func(q Querier) error { return CreateUISession(context.Background(), q, s) })
		if err == nil || !strings.Contains(err.Error(), "CHECK constraint failed") {
			t.Errorf("a session with %s = %v, want a CHECK refusal", name, err)
		}
	}
	createSession(t, st, row("key-only", keyID, 0))
	createSession(t, st, row("user-only", 0, userID))
	if got := strings.Join(sessionHashes(t, st), ","); got != "key-only,user-only" {
		t.Errorf("sessions = %q, want key-only and user-only", got)
	}
}

// TestReadUISessionResolvesUserAndKeySessions checks the read of both kinds: a user
// session shows the user's current role and disabled state, and a key session shows its
// owner's disabled state.
func TestReadUISessionResolvesUserAndKeySessions(t *testing.T) {
	ctx := context.Background()
	st := openTemp(t)
	n := userAt("ana", "operator")
	n.MustChange = true
	userID := addUser(t, st, n)
	keyID := addKey(t, st, APIKeyNew{Name: "ana-laptop", Hash: "hash-l", Scope: "operator", OwnerID: userID, CreatedAt: acct0})
	createSession(t, st, UISessionNew{TokenHash: "u", UserID: userID, CreatedAt: acct0, ExpiresAt: acct0.Add(time.Hour), LastSeenAt: acct0})
	createSession(t, st, uiSession("k", keyID, acct0))
	read := func(hash string) UISessionInfo {
		var got UISessionInfo
		if err := st.WithReadTx(ctx, func(q Querier) error {
			var err error
			got, err = ReadUISession(ctx, q, hash)
			return err
		}); err != nil {
			t.Fatalf("ReadUISession %s: %v", hash, err)
		}
		return got
	}

	u := read("u")
	if u.UserID != userID || u.KeyID != 0 || u.Username != "ana" || u.UserRole != "operator" || !u.UserMustChange || u.UserDisabledAt != nil {
		t.Errorf("user session = %+v", u)
	}
	k := read("k")
	if k.KeyID != keyID || k.UserID != 0 || k.KeyName != "ana-laptop" || k.KeyScope != "operator" || k.KeyOwnerDisabled {
		t.Errorf("key session = %+v", k)
	}

	// A role change and a disable show at the next read; a key of a disabled owner too.
	mustTx(t, st, func(q Querier) error { return SetUserRole(ctx, q, userID, "viewer", acct0) })
	mustTx(t, st, func(q Querier) error { return DisableUser(ctx, q, userID, acct0.Add(time.Minute)) })
	u = read("u")
	if u.UserRole != "viewer" || u.UserDisabledAt == nil || !u.UserDisabledAt.Equal(acct0.Add(time.Minute)) {
		t.Errorf("user session after role change and disable = %+v", u)
	}
	if k = read("k"); !k.KeyOwnerDisabled {
		t.Errorf("key session of a disabled owner = %+v, want KeyOwnerDisabled", k)
	}
}

// TestCreateUserSessionRefusals checks that the session transaction refuses each of a
// changed hash, a disabled user, a locked user and a held user: no session is made, no
// counter moves and, for a one-time password, it is left unconsumed. Each case runs for a
// normal password and for a one-time one.
func TestCreateUserSessionRefusals(t *testing.T) {
	ctx := context.Background()
	future, past := acct0.Add(time.Hour), acct0.Add(-time.Hour)
	cases := []struct {
		name    string
		change  func(q Querier, id int64) error // the write that lands after the verification
		outcome string                          // the typed outcome the refusal carries
	}{
		{"hash changed", func(q Querier, id int64) error {
			_, err := SetUserPassword(ctx, q, id, UserPasswordSet{PasswordHash: "other", At: acct0})
			return err
		}, OutcomeWrong},
		{"disabled", func(q Querier, id int64) error { return DisableUser(ctx, q, id, acct0) }, OutcomeWrong},
		{"locked", func(q Querier, id int64) error {
			return SetUserLockState(ctx, q, id, UserLockState{FailedCount: 5, LockedUntil: &future})
		}, OutcomeLocked},
		{"held", func(q Querier, id int64) error {
			return SetUserLockState(ctx, q, id, UserLockState{FailedCount: 5, RunFailedCount: 100, HeldAt: &past})
		}, OutcomeHeld},
	}
	for _, oneTime := range []bool{false, true} {
		for _, c := range cases {
			name := c.name
			if oneTime {
				name += " (one-time)"
			}
			t.Run(name, func(t *testing.T) {
				st := openTemp(t)
				n := userAt("ana", "operator")
				if oneTime {
					exp := acct0.Add(24 * time.Hour)
					n.MustChange, n.TempExpiresAt = true, &exp
				}
				id := addUser(t, st, n)
				mustTx(t, st, func(q Querier) error { return c.change(q, id) })
				before := getUser(t, st, id)

				err := inTx(st, func(q Querier) error { return CreateUserSession(ctx, q, userSessionAttempt(id, "hash-ana")) })
				var refusal *SessionRefusal
				if !errors.Is(err, ErrSessionRefused) || !errors.As(err, &refusal) {
					t.Fatalf("CreateUserSession = %v, want a *SessionRefusal matching ErrSessionRefused", err)
				}
				// The refusal carries the row as read, for the failure write of step 6.
				if refusal.Outcome != c.outcome || !refusal.Found || refusal.User.ID != id ||
					refusal.User.PasswordHash != before.PasswordHash || refusal.User.FailedCount != before.FailedCount ||
					(refusal.User.DisabledAt == nil) != (before.DisabledAt == nil) {
					t.Fatalf("refusal = %+v, want outcome %q and the row as read %+v", refusal, c.outcome, before)
				}
				if got := sessionHashes(t, st); len(got) != 0 {
					t.Errorf("sessions after a refusal = %v, want none", got)
				}
				after := getUser(t, st, id)
				if after.TempConsumedAt != nil || after.FailedCount != before.FailedCount ||
					after.RunFailedCount != before.RunFailedCount {
					t.Errorf("a refusal changed the user: before %+v after %+v", before, after)
				}
			})
		}
	}
}

// TestCreateUserSessionOneTimeIsLeftForTheNewPassword checks the race of DESIGN §5.6.7: a
// reset that lands between the verification and the session transaction gives the old
// one-time password no session and leaves the new one unconsumed, which then signs in once.
func TestCreateUserSessionOneTimeIsLeftForTheNewPassword(t *testing.T) {
	ctx := context.Background()
	st := openTemp(t)
	exp := acct0.Add(24 * time.Hour)
	n := userAt("ana", "operator")
	n.PasswordHash, n.MustChange, n.TempExpiresAt = "otp-old", true, &exp
	id := addUser(t, st, n)
	// The reset lands after the old password was verified.
	mustTx(t, st, func(q Querier) error {
		_, err := SetUserPassword(ctx, q, id, UserPasswordSet{PasswordHash: "otp-new", MustChange: true,
			TempExpiresAt: &exp, ClearLockout: true, At: acct0})
		return err
	})
	err := inTx(st, func(q Querier) error { return CreateUserSession(ctx, q, userSessionAttempt(id, "otp-old")) })
	if !errors.Is(err, ErrSessionRefused) {
		t.Fatalf("sign-in with the old one-time password = %v, want a refusal", err)
	}
	if u := getUser(t, st, id); u.TempConsumedAt != nil || u.PasswordHash != "otp-new" {
		t.Fatalf("after the refusal: %+v; want the new one-time password unconsumed", u)
	}
	mustTx(t, st, func(q Querier) error { return CreateUserSession(ctx, q, userSessionAttempt(id, "otp-new")) })
	if u := getUser(t, st, id); u.TempConsumedAt == nil || !u.TempConsumedAt.Equal(acct0) {
		t.Errorf("TempConsumedAt after the sign-in = %v, want %v", u.TempConsumedAt, acct0)
	}
	// Used once: the same value signs in no more.
	again := userSessionAttempt(id, "otp-new")
	again.Session.TokenHash = "tok-2"
	if err := inTx(st, func(q Querier) error { return CreateUserSession(ctx, q, again) }); !errors.Is(err, ErrSessionRefused) {
		t.Errorf("second sign-in with a used one-time password = %v, want a refusal", err)
	}
}

// TestCreateUserSessionOneTimeExpires checks that an expired one-time password is
// refused at the conditional update, with nothing consumed.
func TestCreateUserSessionOneTimeExpires(t *testing.T) {
	ctx := context.Background()
	st := openTemp(t)
	exp := acct0.Add(24 * time.Hour)
	n := userAt("ana", "operator")
	n.MustChange, n.TempExpiresAt = true, &exp
	id := addUser(t, st, n)
	a := userSessionAttempt(id, "hash-ana")
	a.Now = exp // expiry is "temp_expires_at > now": at the instant it has gone
	err := inTx(st, func(q Querier) error { return CreateUserSession(ctx, q, a) })
	var refusal *SessionRefusal
	if !errors.As(err, &refusal) || refusal.Outcome != OutcomeExpired || !refusal.Found || refusal.User.ID != id {
		t.Fatalf("CreateUserSession at expiry = %v, want a *SessionRefusal with outcome %q", err, OutcomeExpired)
	}
	if u := getUser(t, st, id); u.TempConsumedAt != nil {
		t.Errorf("an expired password was consumed: %+v", u)
	}
}

// TestCreateUserSessionGoodSignIn checks the success path: the session is made as a user
// session, the lock counters are cleared (an expired lock does not refuse), the re-hash is
// written, and the previous session is deleted.
func TestCreateUserSessionGoodSignIn(t *testing.T) {
	ctx := context.Background()
	st := openTemp(t)
	id := addUser(t, st, userAt("ana", "operator"))
	expired := acct0.Add(-time.Minute)
	failed := acct0.Add(-time.Hour)
	mustTx(t, st, func(q Querier) error {
		return SetUserLockState(ctx, q, id, UserLockState{FailedCount: 6, LastFailedAt: &failed, LockedUntil: &expired, RunFailedCount: 6})
	})
	createSession(t, st, UISessionNew{TokenHash: "previous", UserID: id, CreatedAt: acct0, ExpiresAt: acct0.Add(time.Hour), LastSeenAt: acct0})

	a := userSessionAttempt(id, "hash-ana")
	a.PreviousTokenHash = "previous"
	a.Rehash = &UserRehash{PasswordHash: "hash-ana-2", HashMemoryKiB: 32768, HashIterations: 3, HashParallelism: 1}
	a.Session.KeyID = 77 // the function makes a user session whatever the row says
	mustTx(t, st, func(q Querier) error { return CreateUserSession(ctx, q, a) })

	if got := strings.Join(sessionHashes(t, st), ","); got != "tok" {
		t.Errorf("sessions = %q, want only the new one", got)
	}
	u := getUser(t, st, id)
	if u.FailedCount != 0 || u.RunFailedCount != 0 || u.LastFailedAt != nil || u.LockedUntil != nil {
		t.Errorf("counters after a good sign-in = %+v, want cleared", u)
	}
	if u.PasswordHash != "hash-ana-2" || u.HashMemoryKiB != 32768 || u.HashIterations != 3 {
		t.Errorf("re-hash = %q %d %d, want hash-ana-2 32768 3", u.PasswordHash, u.HashMemoryKiB, u.HashIterations)
	}
	var user, key sql.NullInt64
	if err := st.db.QueryRow(`SELECT user_id, key_id FROM ui_sessions WHERE token_hash = 'tok'`).Scan(&user, &key); err != nil ||
		user.Int64 != id || key.Valid {
		t.Errorf("session owner = user %v key %v, err %v; want user %d and no key", user, key, err, id)
	}
}

// TestOneTimeConsumeHasOneWinner starts several sign-ins with the same one-time password at
// once. The write lock serialises the transactions and the conditional update lets one
// through: exactly one session, and the rest refused.
func TestOneTimeConsumeHasOneWinner(t *testing.T) {
	ctx := context.Background()
	st := openTemp(t)
	exp := acct0.Add(24 * time.Hour)
	n := userAt("ana", "operator")
	n.MustChange, n.TempExpiresAt = true, &exp
	id := addUser(t, st, n)

	const racers = 8
	var wg sync.WaitGroup
	errs := make([]error, racers)
	for i := 0; i < racers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			a := userSessionAttempt(id, "hash-ana")
			a.Session.TokenHash = "tok-" + string(rune('a'+i))
			errs[i] = inTx(st, func(q Querier) error { return CreateUserSession(ctx, q, a) })
		}(i)
	}
	wg.Wait()
	wins, refused := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			wins++
		case errors.Is(err, ErrSessionRefused):
			refused++
		default:
			t.Errorf("unexpected error: %v", err)
		}
	}
	if wins != 1 || refused != racers-1 {
		t.Errorf("winners = %d, refused = %d; want 1 and %d", wins, refused, racers-1)
	}
	if got := sessionHashes(t, st); len(got) != 1 {
		t.Errorf("sessions = %v, want exactly one", got)
	}
}

// TestClaimOwnerlessAPIKeys checks that the claim assigns every ownerless key, a revoked
// one included, leaves an owned key with its owner, and that a second claim finds none.
func TestClaimOwnerlessAPIKeys(t *testing.T) {
	ctx := context.Background()
	st := openTemp(t)
	first := addUser(t, st, userAt("root", "admin"))
	other := addUser(t, st, userAt("boss", "admin"))
	addKey(t, st, keyAt("a", "ha", "agent", acct0))
	addKey(t, st, keyAt("b", "hb", "operator", acct0))
	revoked := addKey(t, st, keyAt("c", "hc", "viewer", acct0))
	owned := addKey(t, st, APIKeyNew{Name: "d", Hash: "hd", Scope: "agent", OwnerID: other, CreatedAt: acct0})
	mustTx(t, st, func(q Querier) error { return RevokeAPIKey(ctx, q, "c", acct0.Add(time.Minute)) })

	var n int64
	mustTx(t, st, func(q Querier) (err error) { n, err = ClaimOwnerlessAPIKeys(ctx, q, first); return })
	if n != 3 {
		t.Errorf("first claim changed %d keys, want 3 (two active and one revoked)", n)
	}
	keys, err := ListAPIKeys(ctx, st)
	if err != nil || len(keys) != 4 {
		t.Fatalf("ListAPIKeys = %v, %v", keys, err)
	}
	for _, k := range keys {
		want := first
		if k.ID == owned {
			want = other
		}
		if k.OwnerID != want {
			t.Errorf("key %s has owner %d, want %d", k.Name, k.OwnerID, want)
		}
		if k.ID == revoked && k.RevokedAt == nil {
			t.Errorf("the claim un-revoked key %s", k.Name)
		}
	}
	mustTx(t, st, func(q Querier) (err error) { n, err = ClaimOwnerlessAPIKeys(ctx, q, other); return })
	if n != 0 {
		t.Errorf("second claim changed %d keys, want 0", n)
	}
}

// TestDeleteUserSessionsKeepsTheExcepted checks DeleteUserSessions: it deletes the user's
// sessions but the excepted one, never another user's or a key session, and an empty
// exception deletes them all.
func TestDeleteUserSessionsKeepsTheExcepted(t *testing.T) {
	ctx := context.Background()
	st := openTemp(t)
	ana := addUser(t, st, userAt("ana", "viewer"))
	bob := addUser(t, st, userAt("bob", "viewer"))
	keyID := addKey(t, st, keyAt("k", "hash-k", "viewer", acct0))
	user := func(hash string, id int64) UISessionNew {
		return UISessionNew{TokenHash: hash, UserID: id, CreatedAt: acct0, ExpiresAt: acct0.Add(time.Hour), LastSeenAt: acct0}
	}
	for _, s := range []UISessionNew{user("a1", ana), user("a2", ana), user("a3", ana), user("b1", bob), uiSession("k1", keyID, acct0)} {
		createSession(t, st, s)
	}
	var n int64
	mustTx(t, st, func(q Querier) (err error) { n, err = DeleteUserSessions(ctx, q, ana, "a2"); return })
	if got := strings.Join(sessionHashes(t, st), ","); n != 2 || got != "a2,b1,k1" {
		t.Errorf("after keeping a2: deleted %d, left %q; want 2 and a2,b1,k1", n, got)
	}
	mustTx(t, st, func(q Querier) (err error) { n, err = DeleteUserSessions(ctx, q, ana, ""); return })
	if got := strings.Join(sessionHashes(t, st), ","); n != 1 || got != "b1,k1" {
		t.Errorf("after keeping none: deleted %d, left %q; want 1 and b1,k1", n, got)
	}
}

// TestFindActiveAPIKeyReportsDisabledOwner checks that the key lookup returns the owner
// and whether the owner is disabled, and that a key with no owner reads as not disabled.
func TestFindActiveAPIKeyReportsDisabledOwner(t *testing.T) {
	ctx := context.Background()
	st := openTemp(t)
	owner := addUser(t, st, userAt("ana", "operator"))
	addKey(t, st, APIKeyNew{Name: "ana-ci", Hash: "h-owned", Scope: "agent", OwnerID: owner, CreatedAt: acct0})
	addKey(t, st, keyAt("loose", "h-loose", "agent", acct0))
	find := func(hash string) APIKeyInfo {
		k, err := FindActiveAPIKey(ctx, st, hash)
		if err != nil {
			t.Fatalf("FindActiveAPIKey %s: %v", hash, err)
		}
		return k
	}
	if k := find("h-owned"); k.OwnerID != owner || k.OwnerDisabled {
		t.Errorf("owned key = owner %d disabled %v, want %d and false", k.OwnerID, k.OwnerDisabled, owner)
	}
	if k := find("h-loose"); k.OwnerID != 0 || k.OwnerDisabled {
		t.Errorf("ownerless key = owner %d disabled %v, want 0 and false", k.OwnerID, k.OwnerDisabled)
	}
	mustTx(t, st, func(q Querier) error { return DisableUser(ctx, q, owner, acct0) })
	if k := find("h-owned"); k.OwnerID != owner || !k.OwnerDisabled {
		t.Errorf("key of a disabled owner = owner %d disabled %v, want %d and true", k.OwnerID, k.OwnerDisabled, owner)
	}
	keys, err := ListAPIKeys(ctx, st)
	if err != nil || len(keys) != 2 || !keys[0].OwnerDisabled || keys[1].OwnerDisabled {
		t.Errorf("ListAPIKeys = %+v, %v; want the owned key disabled and the loose one not", keys, err)
	}
	// A key naming an owner that does not exist is refused by the foreign key.
	err = inTx(st, func(q Querier) error {
		_, err := AddAPIKey(ctx, q, APIKeyNew{Name: "x", Hash: "hx", Scope: "agent", OwnerID: 999, CreatedAt: acct0})
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "FOREIGN KEY") {
		t.Errorf("AddAPIKey with an unknown owner = %v, want a foreign key refusal", err)
	}
}

// TestSetUserLockStateIf checks the conditional lock write: it applies to a row that is
// still as read, and it does nothing, reporting false, once a reset or an unlock has
// landed since the read, so a stale count is never put back and a lifted hold is never
// re-imposed (DESIGN §5.6.4 step 5, §5.6.6, §5.6.7).
func TestSetUserLockStateIf(t *testing.T) {
	ctx := context.Background()
	failed, locked := acct0.Add(-time.Minute), acct0.Add(10*time.Minute)
	// write runs the conditional write built from a read of id, as step 6 does, and
	// reports whether it applied.
	write := func(t *testing.T, st *Store, id int64, read UserInfo, next UserLockState) bool {
		t.Helper()
		var ok bool
		mustTx(t, st, func(q Querier) (err error) {
			ok, err = SetUserLockStateIf(ctx, q, id, read.PasswordHash, LockStateOf(read), next)
			return
		})
		return ok
	}

	t.Run("unchanged row applies", func(t *testing.T) {
		st := openTemp(t)
		id := addUser(t, st, userAt("ana", "operator"))
		mustTx(t, st, func(q Querier) error {
			return SetUserLockState(ctx, q, id, UserLockState{FailedCount: 4, LastFailedAt: &failed, LockedUntil: &locked, RunFailedCount: 4})
		})
		read := getUser(t, st, id)
		held, now := acct0, acct0
		next := UserLockState{FailedCount: 5, LastFailedAt: &now, LockedUntil: &locked, RunFailedCount: 100, HeldAt: &held}
		if !write(t, st, id, read, next) {
			t.Fatal("the write did not apply to a row that is as read")
		}
		u := getUser(t, st, id)
		if u.FailedCount != 5 || u.RunFailedCount != 100 || u.HeldAt == nil || !u.HeldAt.Equal(held) || !u.UpdatedAt.Equal(acct0) {
			t.Errorf("after the write = %+v", u)
		}
	})

	t.Run("a reset after the read leaves the hold lifted", func(t *testing.T) {
		st := openTemp(t)
		id := addUser(t, st, userAt("ana", "operator"))
		mustTx(t, st, func(q Querier) error {
			return SetUserLockState(ctx, q, id, UserLockState{FailedCount: 20, LastFailedAt: &failed, LockedUntil: &locked, RunFailedCount: 99})
		})
		read := getUser(t, st, id) // the stale read: 99 in a row, one short of a hold
		mustTx(t, st, func(q Querier) error {
			_, err := SetUserPassword(ctx, q, id, UserPasswordSet{PasswordHash: "otp-new", MustChange: true, ClearLockout: true, At: acct0})
			return err
		})
		held, now := acct0, acct0
		if write(t, st, id, read, UserLockState{FailedCount: 21, LastFailedAt: &now, RunFailedCount: 100, HeldAt: &held}) {
			t.Fatal("the write applied over a reset that landed after the read")
		}
		if u := getUser(t, st, id); u.FailedCount != 0 || u.RunFailedCount != 0 || u.HeldAt != nil || u.LockedUntil != nil {
			t.Errorf("after the refused write = %+v; want the reset's cleared counters and no hold", u)
		}
	})

	t.Run("a password change that left the counters alone still changes the hash", func(t *testing.T) {
		st := openTemp(t)
		id := addUser(t, st, userAt("ana", "operator"))
		read := getUser(t, st, id)
		mustTx(t, st, func(q Querier) error {
			_, err := SetUserPassword(ctx, q, id, UserPasswordSet{PasswordHash: "other", At: acct0}) // counters untouched
			return err
		})
		now := acct0
		if write(t, st, id, read, UserLockState{FailedCount: 1, LastFailedAt: &now}) {
			t.Error("the write applied although the stored hash is no longer the one read")
		}
	})

	t.Run("an unlock after the read leaves the lock cleared", func(t *testing.T) {
		st := openTemp(t)
		id := addUser(t, st, userAt("ana", "operator"))
		mustTx(t, st, func(q Querier) error {
			return SetUserLockState(ctx, q, id, UserLockState{FailedCount: 8, LastFailedAt: &failed, LockedUntil: &locked, RunFailedCount: 8})
		})
		read := getUser(t, st, id)
		mustTx(t, st, func(q Querier) error { return ClearUserLock(ctx, q, id) })
		now := acct0
		if write(t, st, id, read, UserLockState{FailedCount: 9, LastFailedAt: &now, LockedUntil: &locked, RunFailedCount: 9}) {
			t.Fatal("the write applied over an unlock that landed after the read")
		}
		if u := getUser(t, st, id); u.FailedCount != 0 || u.LockedUntil != nil || u.LastFailedAt != nil {
			t.Errorf("after the refused write = %+v; want the lock still cleared", u)
		}
	})

	t.Run("a missing user is not written", func(t *testing.T) {
		st := openTemp(t)
		if write(t, st, 999, UserInfo{PasswordHash: "x"}, UserLockState{FailedCount: 1}) {
			t.Error("the write reported applying to a user that does not exist")
		}
	})
}

// TestAnyUserExists checks the cheap existence read: false on an empty table, true after
// a user is made, and true for a table whose only user is disabled.
func TestAnyUserExists(t *testing.T) {
	ctx := context.Background()
	st := openTemp(t)
	if has, err := AnyUserExists(ctx, st); err != nil || has {
		t.Fatalf("AnyUserExists on an empty table = %v, %v; want false", has, err)
	}
	id := addUser(t, st, userAt("ana", "admin"))
	if has, err := AnyUserExists(ctx, st); err != nil || !has {
		t.Fatalf("AnyUserExists with a user = %v, %v; want true", has, err)
	}
	mustTx(t, st, func(q Querier) error { return DisableUser(ctx, q, id, acct0) })
	if has, err := AnyUserExists(ctx, st); err != nil || !has {
		t.Errorf("AnyUserExists with only a disabled user = %v, %v; want true", has, err)
	}
}

// TestNameInUse checks the username and key-name collision read in both directions: a
// proposed key name that is a username (folded), a proposed username that is a key name
// (folded, a revoked key included), a free name, and that it runs inside the write
// transaction that creates the row.
func TestNameInUse(t *testing.T) {
	ctx := context.Background()
	st := openTemp(t)
	addUser(t, st, userAt("Ana", "operator"))
	addKey(t, st, keyAt("Agent-1", "h1", "agent", acct0))
	addKey(t, st, keyAt("old-key", "h2", "viewer", acct0))
	mustTx(t, st, func(q Querier) error { return RevokeAPIKey(ctx, q, "old-key", acct0) })

	for _, c := range []struct{ name, want string }{
		{"ana", NameIsUser},    // a key named like a user
		{"ANA", NameIsUser},    // folded
		{"agent-1", NameIsKey}, // a user named like a key, folded
		{"Agent-1", NameIsKey}, // exact
		{"old-key", NameIsKey}, // a revoked key still holds its name
		{"someone", NameFree},
	} {
		var got string
		mustTx(t, st, func(q Querier) (err error) { got, err = NameInUse(ctx, q, c.name); return })
		if got != c.want {
			t.Errorf("NameInUse(%q) = %q, want %q", c.name, got, c.want)
		}
	}

	// Inside one transaction: the check passes, the insert follows, and the next check sees it.
	mustTx(t, st, func(q Querier) error {
		if got, err := NameInUse(ctx, q, "newbie"); err != nil || got != NameFree {
			t.Fatalf("NameInUse before the insert = %q, %v", got, err)
		}
		if _, err := CreateUser(ctx, q, userAt("newbie", "viewer")); err != nil {
			return err
		}
		if got, err := NameInUse(ctx, q, "newbie"); err != nil || got != NameIsUser {
			t.Errorf("NameInUse after the insert = %q, %v; want %q", got, err, NameIsUser)
		}
		return nil
	})
}

// TestCreateUserSessionRefusalOfMissingUser checks that a user who is gone is refused
// with the wrong outcome and Found false.
func TestCreateUserSessionRefusalOfMissingUser(t *testing.T) {
	st := openTemp(t)
	err := inTx(st, func(q Querier) error { return CreateUserSession(context.Background(), q, userSessionAttempt(999, "x")) })
	var refusal *SessionRefusal
	if !errors.Is(err, ErrSessionRefused) || !errors.As(err, &refusal) || refusal.Found || refusal.Outcome != OutcomeWrong {
		t.Fatalf("CreateUserSession of a missing user = %v, want a *SessionRefusal, Found false, outcome %q", err, OutcomeWrong)
	}
}

// TestOwnerKeyWrites checks the key reads and writes the account actions use: a key is read by
// id and by name whatever its state, revoked by id once, revoked in bulk by owner with some
// scopes kept, and counted while active.
func TestOwnerKeyWrites(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()
	ana := addUser(t, st, userAt("ana", "operator"))
	bob := addUser(t, st, userAt("bob", "operator"))
	var ids [4]int64
	mustTx(t, st, func(q Querier) error {
		for i, k := range []APIKeyNew{
			{Name: "ana-a", Hash: "h1", Scope: "agent", OwnerID: ana, CreatedAt: acct0},
			{Name: "ana-o", Hash: "h2", Scope: "operator", OwnerID: ana, CreatedAt: acct0},
			{Name: "ana-v", Hash: "h3", Scope: "viewer", OwnerID: ana, CreatedAt: acct0},
			{Name: "bob-a", Hash: "h4", Scope: "agent", OwnerID: bob, CreatedAt: acct0},
		} {
			id, err := AddAPIKey(ctx, q, k)
			if err != nil {
				return err
			}
			ids[i] = id
		}
		return nil
	})
	byID, err := GetAPIKeyByID(ctx, st, ids[1])
	if err != nil || byID.Name != "ana-o" || byID.OwnerID != ana {
		t.Fatalf("GetAPIKeyByID = %+v, %v", byID, err)
	}
	byName, err := GetAPIKeyByName(ctx, st, "bob-a")
	if err != nil || byName.ID != ids[3] {
		t.Fatalf("GetAPIKeyByName = %+v, %v", byName, err)
	}
	if _, err := GetAPIKeyByName(ctx, st, "nobody"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetAPIKeyByName of a missing name = %v, want ErrNotFound", err)
	}
	if _, err := GetAPIKeyByID(ctx, st, 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetAPIKeyByID of a missing id = %v, want ErrNotFound", err)
	}
	if n, err := CountActiveOwnerKeys(ctx, st, ana); err != nil || n != 3 {
		t.Fatalf("CountActiveOwnerKeys(ana) = %d, %v, want 3", n, err)
	}
	mustTx(t, st, func(q Querier) error { return RevokeAPIKeyByID(ctx, q, ids[0], acct0) })
	if err := inTx(st, func(q Querier) error { return RevokeAPIKeyByID(ctx, q, ids[0], acct0.Add(time.Hour)) }); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a second RevokeAPIKeyByID = %v, want ErrNotFound", err)
	}
	// Keep the viewer scope: the operator key goes, the viewer key stays, the already revoked
	// key is not counted again, and bob's key is not touched.
	var n int64
	mustTx(t, st, func(q Querier) error {
		var err error
		n, err = RevokeOwnerKeys(ctx, q, ana, []string{"viewer"}, acct0.Add(time.Minute))
		return err
	})
	if n != 1 {
		t.Fatalf("RevokeOwnerKeys revoked %d, want 1", n)
	}
	if k, _ := GetAPIKeyByID(ctx, st, ids[1]); k.RevokedAt == nil {
		t.Error("the operator key was not revoked")
	}
	if k, _ := GetAPIKeyByID(ctx, st, ids[2]); k.RevokedAt != nil {
		t.Error("the viewer key was revoked though its scope was kept")
	}
	if k, _ := GetAPIKeyByID(ctx, st, ids[3]); k.RevokedAt != nil {
		t.Error("another owner's key was revoked")
	}
	mustTx(t, st, func(q Querier) error {
		var err error
		n, err = RevokeOwnerKeys(ctx, q, ana, nil, acct0.Add(2*time.Minute))
		return err
	})
	if n != 1 {
		t.Fatalf("RevokeOwnerKeys with no scope kept revoked %d, want the one left", n)
	}
	if c, _ := CountActiveOwnerKeys(ctx, st, ana); c != 0 {
		t.Fatalf("CountActiveOwnerKeys(ana) = %d after a full revoke, want 0", c)
	}
}
