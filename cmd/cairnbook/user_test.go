package main

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/auth"
	"github.com/djm56/cairnbook/internal/store"
)

// goodPassword is a password that passes the policy: 12 or more characters, not the username.
const goodPassword = "correct horse battery"

// oneTimeLine is the one line a one-time password is printed as: four groups of five symbols of
// the 31-symbol alphabet, joined by hyphens (DESIGN §5.6.7).
var oneTimeLine = regexp.MustCompile(`^[2-9A-HJKMNP-Z]{5}(-[2-9A-HJKMNP-Z]{5}){3}\n$`)

// withStdin makes the next --password-stdin read s, and restores the real stdin after the test.
func withStdin(t *testing.T, s string) {
	t.Helper()
	prev, prevTerminal := userInput, stdinIsTerminal
	userInput = strings.NewReader(s)
	// A pipe, as --password-stdin needs: a test run from a terminal must not make stdin one.
	stdinIsTerminal = func() bool { return false }
	t.Cleanup(func() { userInput, stdinIsTerminal = prev, prevTerminal })
}

// userDB returns the path of a database that does not exist yet, in a fresh folder.
func userDB(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "cairnbook.db")
}

// addUserStdin runs `user add` with the password on standard input and returns its exit code and
// both streams.
func addUserStdin(t *testing.T, db, name, role, password string) (int, string, string) {
	t.Helper()
	withStdin(t, password)
	return runCmd(t, "user", "add", name, "--db", db, "--role", role, "--password-stdin")
}

// mustAddUser makes a user by `user add --password-stdin` and fails the test unless it works.
func mustAddUser(t *testing.T, db, name, role string) {
	t.Helper()
	if code, _, errs := addUserStdin(t, db, name, role, goodPassword+"\n"); code != 0 {
		t.Fatalf("user add %s: exit %d, stderr %q", role, code, errs)
	}
}

// openUserStore opens the database the commands wrote, for a test to read or to set up state.
func openUserStore(t *testing.T, db string) *store.Store {
	t.Helper()
	st, err := store.Open(db)
	if err != nil {
		t.Fatalf("open the store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

// storedUser reads the user the name folds to.
func storedUser(t *testing.T, db, name string) store.UserInfo {
	t.Helper()
	st, err := store.Open(db)
	if err != nil {
		t.Fatalf("open the store: %v", err)
	}
	defer st.Close()
	u, err := store.GetUserByName(context.Background(), st, name)
	if err != nil {
		t.Fatalf("read user %s: %v", name, err)
	}
	return u
}

// dbText returns the bytes of the database and its -wal and -shm files that exist, together, so a
// test can look for text that must never be stored.
func dbText(t *testing.T, db string) string {
	t.Helper()
	var all strings.Builder
	for _, f := range []string{db, db + "-wal", db + "-shm"} {
		if b, err := os.ReadFile(f); err == nil {
			all.Write(b)
		}
	}
	return all.String()
}

// TestUserAddPasswordStdinStoresOnlyAHash checks the --password-stdin path: one line is read, the
// line ending (\n or \r\n) is dropped and nothing else is trimmed, the user is made with that
// password, nothing is printed on stdout, the password is on neither stream, and no database file
// holds it. A user made this way has no forced change.
func TestUserAddPasswordStdinStoresOnlyAHash(t *testing.T) {
	db := userDB(t)
	code, out, errs := addUserStdin(t, db, "ana", "operator", goodPassword+"\n")
	if code != 0 {
		t.Fatalf("user add: exit %d, stderr %q", code, errs)
	}
	if out != "" {
		t.Errorf("stdout %q, want nothing: no password is printed for a password the person chose", out)
	}
	if !strings.Contains(errs, "created "+db) {
		t.Errorf("stderr %q does not name the database it created", errs)
	}
	u := storedUser(t, db, "ana")
	if ok, _, err := auth.VerifyPassword(goodPassword, u.PasswordHash); !ok || err != nil {
		t.Errorf("the stored hash does not verify the password: ok %v, err %v", ok, err)
	}
	if u.Role != "operator" || u.MustChange || u.TempExpiresAt != nil {
		t.Errorf("user = role %s, must_change %v, temp %v; want an operator with no forced change", u.Role, u.MustChange, u.TempExpiresAt)
	}
	if strings.Contains(errs+out, goodPassword) || strings.Contains(dbText(t, db), goodPassword) {
		t.Error("the password is on a stream or in a database file")
	}

	// A CRLF line ends the same way, and a space inside the password is kept as typed.
	const spaced = "  two spaces kept  "
	if code, _, errs := addUserStdin(t, db, "ben", "viewer", spaced+"\r\n"); code != 0 {
		t.Fatalf("user add with CRLF: exit %d, stderr %q", code, errs)
	}
	if ok, _, _ := auth.VerifyPassword(spaced, storedUser(t, db, "ben").PasswordHash); !ok {
		t.Error("the password was trimmed or its line ending kept: it does not verify as typed")
	}

	// Only the first line is read.
	if code, _, errs := addUserStdin(t, db, "cat", "viewer", goodPassword+"\nsecond line\n"); code != 0 {
		t.Fatalf("user add with two lines: exit %d, stderr %q", code, errs)
	}
	if ok, _, _ := auth.VerifyPassword(goodPassword, storedUser(t, db, "cat").PasswordHash); !ok {
		t.Error("the first line was not the password")
	}
}

// TestUserAddEmptyStdinIsRefused checks that an empty read, no input at all or a bare line ending,
// is refused by the password policy and never turned into a generated password or an account with
// no password: exit 1, the fixed reason, no user.
func TestUserAddEmptyStdinIsRefused(t *testing.T) {
	for _, input := range []string{"", "\n", "\r\n"} {
		db := userDB(t)
		code, out, errs := addUserStdin(t, db, "ana", "admin", input)
		if code != 1 || !strings.Contains(errs, "at least 12 characters") {
			t.Errorf("input %q: exit %d, stderr %q; want 1 and the length rule", input, code, errs)
		}
		if out != "" {
			t.Errorf("input %q: stdout %q, want nothing", input, out)
		}
		_, listOut, _ := runCmd(t, "user", "list", "--db", db)
		if strings.Contains(listOut, "ana") {
			t.Errorf("input %q: a user was made with no password: %s", input, listOut)
		}
	}
}

// TestUserAddRefusesABadPasswordWithoutEchoingIt checks the policy refusals through the command: a
// short password, the username as the password (folded) and one over 128 bytes are exit 1 with a
// fixed reason, and the password is on neither stream.
func TestUserAddRefusesABadPasswordWithoutEchoingIt(t *testing.T) {
	cases := []struct{ what, password, want string }{
		{"a short password", "short-pw-1", "at least 12 characters"},
		{"the username", "ANA-the-user", "not the username"},
		{"over 128 bytes", strings.Repeat("x", 129), "at most 128 bytes"},
	}
	for _, c := range cases {
		db := userDB(t)
		name := "ana"
		if c.what == "the username" {
			name = "ana-the-user"
		}
		code, out, errs := addUserStdin(t, db, name, "operator", c.password+"\n")
		if code != 1 || !strings.Contains(errs, c.want) {
			t.Errorf("%s: exit %d, stderr %q; want 1 and %q", c.what, code, errs, c.want)
		}
		if strings.Contains(out+errs, c.password) {
			t.Errorf("%s: the password is on a stream: %q %q", c.what, out, errs)
		}
	}
}

// TestUserAddPasswordStdinRefusesATerminal checks operator decision 2026-12-19: with stdin a
// terminal, --password-stdin is refused with a message that points to piping or --generate, the
// line waiting on the reader is not read, no database is made, and nothing typed is echoed. The
// terminal is faked through the stdinIsTerminal seam, as restore's tests do.
func TestUserAddPasswordStdinRefusesATerminal(t *testing.T) {
	db := userDB(t)
	typed := goodPassword + "\n"
	rd := strings.NewReader(typed)
	prev, prevTerminal := userInput, stdinIsTerminal
	userInput = rd
	stdinIsTerminal = func() bool { return true }
	t.Cleanup(func() { userInput, stdinIsTerminal = prev, prevTerminal })

	code, out, errs := runCmd(t, "user", "add", "ana", "--db", db, "--role", "viewer", "--password-stdin")
	if code != 1 || out != "" || !strings.Contains(errs, "pipe it in, or use --generate") {
		t.Errorf("exit %d, stdout %q, stderr %q; want 1, no stdout and the pipe-or-generate pointer", code, out, errs)
	}
	if strings.Contains(errs, goodPassword) {
		t.Errorf("stderr echoes the password: %q", errs)
	}
	if rd.Len() != len(typed) {
		t.Errorf("the terminal's input was read: %d of %d bytes left", rd.Len(), len(typed))
	}
	if _, err := os.Stat(db); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a refused add made the database (stat error %v)", err)
	}
}

// TestUserAddRefusedNameOrPasswordMakesNoDatabase checks that a username or a password the
// rules refuse is refused before the database is opened, so a mistyped path stays absent.
func TestUserAddRefusedNameOrPasswordMakesNoDatabase(t *testing.T) {
	cases := []struct{ what, name, password, want string }{
		{"a short name", "ab", goodPassword, "3 to 32 letters"},
		{"the reserved name", "usage-collector", goodPassword, "reserved"},
		{"the AI review's reserved name", "ai-review", goodPassword, "reserved"},
		{"the AI review's reserved name in capitals", "AI-REVIEW", goodPassword, "reserved"},
		{"a key-prefix name", "cairn_bob", goodPassword, "must not begin with"},
		{"a short password", "ana", "short-pw-1", "at least 12 characters"},
		{"an empty password", "ana", "", "at least 12 characters"},
	}
	for _, c := range cases {
		db := userDB(t)
		code, _, errs := addUserStdin(t, db, c.name, "viewer", c.password+"\n")
		if code != 1 || !strings.Contains(errs, c.want) {
			t.Errorf("%s: exit %d, stderr %q; want 1 and %q", c.what, code, errs, c.want)
		}
		if strings.Contains(errs, "created") {
			t.Errorf("%s: stderr says a database was created: %q", c.what, errs)
		}
		if _, err := os.Stat(db); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: a refused add made the database (stat error %v)", c.what, err)
		}
	}
}

// TestKeyAddRefusedAfterTheFileWasMadeSaysSo checks the key add refusals only the database can
// judge (an unknown owner here) on a path that does not exist: the file is made, the command
// exits 1, and stderr names it as created, as the function's docblock promises.
func TestKeyAddRefusedAfterTheFileWasMadeSaysSo(t *testing.T) {
	db := userDB(t)
	code, out, errs := runCmd(t, "key", "add", "--db", db, "--owner", "bob", "--name", "bob-key", "--scope", "agent")
	if code != 1 || out != "" || !strings.Contains(errs, "no user with that name") {
		t.Fatalf("exit %d, stdout %q, stderr %q; want 1, no key and the unknown-owner refusal", code, out, errs)
	}
	if !strings.Contains(errs, "cairnbook key add: created "+db) {
		t.Errorf("stderr %q does not name the database the refused add created", errs)
	}
	if _, err := os.Stat(db); err != nil {
		t.Errorf("expected the empty database to exist: %v", err)
	}
}

// TestUserAddGeneratePrintsTheOneTimePasswordOnce checks --generate: stdout is exactly the one-time
// password in its display form, stderr warns that it is shown once and does not repeat it, the
// stored hash verifies the canonical form (the display form with the hyphens removed), the user
// must change it at the first sign-in, and no database file holds the password.
func TestUserAddGeneratePrintsTheOneTimePasswordOnce(t *testing.T) {
	db := userDB(t)
	code, out, errs := runCmd(t, "user", "add", "ana", "--db", db, "--role", "viewer", "--generate")
	if code != 0 {
		t.Fatalf("user add --generate: exit %d, stderr %q", code, errs)
	}
	if !oneTimeLine.MatchString(out) {
		t.Fatalf("stdout %q is not one one-time password line", out)
	}
	pw := strings.TrimSpace(out)
	if !strings.Contains(errs, "shown once") || strings.Contains(errs, pw) {
		t.Errorf("stderr %q must warn that it is shown once and not repeat it", errs)
	}
	u := storedUser(t, db, "ana")
	canonical := strings.ReplaceAll(pw, "-", "")
	if ok, _, err := auth.VerifyPassword(canonical, u.PasswordHash); !ok || err != nil {
		t.Errorf("the stored hash does not verify the canonical password: ok %v, err %v", ok, err)
	}
	if !u.MustChange || u.TempExpiresAt == nil {
		t.Errorf("user = must_change %v, temp_expires_at %v; want a forced change with an end", u.MustChange, u.TempExpiresAt)
	}
	if text := dbText(t, db); strings.Contains(text, pw) || strings.Contains(text, canonical) {
		t.Error("a database file holds the one-time password")
	}
	// A second run makes a different password.
	_, out2, _ := runCmd(t, "user", "add", "ben", "--db", db, "--role", "viewer", "--generate")
	if out2 == out {
		t.Error("two generated passwords are equal")
	}
}

// TestUserAddCannotShowTheOneTimePassword checks that a stdout that refuses the write ends in exit 1
// with the way to recover, and that no password reaches stderr.
func TestUserAddCannotShowTheOneTimePassword(t *testing.T) {
	db := userDB(t)
	var stderr bytes.Buffer
	code := runUser([]string{"add", "ana", "--db", db, "--role", "viewer", "--generate"}, failWriter{}, &stderr)
	if code != 1 || !strings.Contains(stderr.String(), "reset-password") {
		t.Errorf("exit %d, stderr %q; want 1 and a pointer to reset-password", code, stderr.String())
	}
	if oneTimeFind.MatchString(stderr.String()) {
		t.Errorf("stderr holds a one-time password: %q", stderr.String())
	}
}

// oneTimeFind finds a one-time password anywhere in a text.
var oneTimeFind = regexp.MustCompile(`[2-9A-HJKMNP-Z]{5}(-[2-9A-HJKMNP-Z]{5}){3}`)

// TestUserAddUsageRefusals checks each misuse is a usage error (exit 2) with a message that names
// what is wrong, that none repeats an argument, and that a password given as a flag or an
// argument is refused and not echoed. Help goes to stdout.
func TestUserAddUsageRefusals(t *testing.T) {
	db := userDB(t)
	const secret = "pasted-secret-value-1"
	cases := []struct {
		what string
		args []string
		want string
	}{
		{"no action", []string{"user"}, "Usage: cairnbook user"},
		{"an unknown action", []string{"user", secret}, "unknown action"},
		{"no username", []string{"user", "add", "--db", db, "--admin", "--generate"}, "needs a username"},
		{"two usernames", []string{"user", "add", "ana", "ben", "--db", db, "--admin", "--generate"}, "takes one username"},
		{"no --db", []string{"user", "add", "ana", "--admin", "--generate"}, "needs --db"},
		{"no role", []string{"user", "add", "ana", "--db", db, "--generate"}, "needs --admin or --role"},
		{"no password mode", []string{"user", "add", "ana", "--db", db, "--admin"}, "exactly one of --password-stdin and --generate"},
		{"both password modes", []string{"user", "add", "ana", "--db", db, "--admin", "--generate", "--password-stdin"}, "exactly one of --password-stdin and --generate"},
		{"--admin with another role", []string{"user", "add", "ana", "--db", db, "--admin", "--role", "viewer", "--generate"}, "different roles"},
		{"a role that is none of three", []string{"user", "add", "ana", "--db", db, "--role", "root", "--generate"}, "must be admin, operator or viewer"},
		{"a password as a flag", []string{"user", "add", "ana", "--db", db, "--admin", "--password", secret}, "a flag is not recognised"},
		{"a secret as a stray argument", []string{"user", "add", "ana", secret, "--db", db, "--admin", "--generate"}, "takes one username"},
		{"list with no --db", []string{"user", "list"}, "needs --db"},
		{"list with a username", []string{"user", "list", "--db", db, "ana"}, "takes one username"},
		{"unlock with no username", []string{"user", "unlock", "--db", db}, "needs a username"},
		{"reset-password with no username", []string{"user", "reset-password", "--db", db}, "needs a username"},
		{"reset-password with no --db", []string{"user", "reset-password", "ana"}, "needs --db"},
	}
	for _, c := range cases {
		code, out, errs := runCmd(t, c.args...)
		if code != 2 || !strings.Contains(errs, c.want) {
			t.Errorf("%s: exit %d, stderr %q; want 2 and %q", c.what, code, errs, c.want)
		}
		if strings.Contains(errs, secret) || strings.Contains(out, secret) {
			t.Errorf("%s: the secret is printed: stdout %q, stderr %q", c.what, out, errs)
		}
	}
	if code, out, _ := runCmd(t, "user", "--help"); code != 0 || !strings.Contains(out, "cairnbook user add") || !strings.Contains(out, "/var/lib/cairnbook/cairnbook.db") {
		t.Errorf("user --help: exit %d, stdout %q", code, out)
	}
	if code, out, _ := runCmd(t, "user", "add", "--help"); code != 0 || !strings.Contains(out, "--password-stdin") {
		t.Errorf("user add --help: exit %d, stdout %q", code, out)
	}
	if _, err := os.Stat(db); !os.IsNotExist(err) {
		t.Errorf("a usage error created the database: stat err %v", err)
	}
}

// TestUserAddRefusals checks the rule refusals of core through the command: exit 1, the fixed
// message, and no name repeated. Names fold, so Ana and ana collide; a key name blocks a user
// name; the collector's name and a key prefix are refused.
func TestUserAddRefusals(t *testing.T) {
	db := userDB(t)
	mustAddUser(t, db, "ana", "admin")
	if code, _, errs := runCmd(t, "key", "add", "--db", db, "--owner", "ana", "--name", "ci-runner", "--scope", "agent"); code != 0 {
		t.Fatalf("key add: exit %d, stderr %q", code, errs)
	}
	cases := []struct {
		what, name, want string
	}{
		{"a name that folds to a user", "Ana", "already a username or a key name"},
		{"a name equal to a key name, folded", "CI-Runner", "already a username or a key name"},
		{"the collector's name", "Usage-Collector", "reserved"},
		{"a name that begins with a key prefix", "cairn_bob", "must not begin with cairnbook_ or cairn_"},
		{"a name that is too short", "ab", "3 to 32 letters"},
	}
	for _, c := range cases {
		code, _, errs := addUserStdin(t, db, c.name, "operator", goodPassword+"\n")
		if code != 1 || !strings.Contains(errs, c.want) {
			t.Errorf("%s: exit %d, stderr %q; want 1 and %q", c.what, code, errs, c.want)
		}
		if strings.Contains(errs, c.name) {
			t.Errorf("%s: stderr repeats the name: %q", c.what, errs)
		}
	}
	_, list, _ := runCmd(t, "user", "list", "--db", db)
	if strings.Count(list, "\n") != 2 {
		t.Errorf("a refused add made a user:\n%s", list)
	}
}

// TestUserAddAdminTakesTheOwnerlessKeys checks the migration path of DESIGN §5.6.11: keys made
// before any user have no owner and `key list` shows none; the first `user add --admin` takes every
// one of them, revoked ones too, and says how many; a later one finds none; and `key add` with no
// owner is refused once a user exists.
func TestUserAddAdminTakesTheOwnerlessKeys(t *testing.T) {
	db := userDB(t)
	for _, name := range []string{"agent-1", "agent-2"} {
		if code, _, errs := runCmd(t, "key", "add", "--db", db, "--name", name, "--scope", "agent"); code != 0 {
			t.Fatalf("key add %s: exit %d, stderr %q", name, code, errs)
		}
	}
	if code, _, errs := runCmd(t, "key", "revoke", "--db", db, "--name", "agent-2"); code != 0 {
		t.Fatalf("key revoke: exit %d, stderr %q", code, errs)
	}
	_, list, _ := runCmd(t, "key", "list", "--db", db)
	if !strings.Contains(list, "OWNER") || strings.Contains(list, "ana") {
		t.Fatalf("key list before any user:\n%s", list)
	}

	withStdin(t, goodPassword+"\n")
	code, _, errs := runCmd(t, "user", "add", "ana", "--db", db, "--admin", "--password-stdin")
	if code != 0 || !strings.Contains(errs, "owns 2 key(s)") {
		t.Fatalf("user add --admin: exit %d, stderr %q; want it to say it took 2 keys", code, errs)
	}
	_, list, _ = runCmd(t, "key", "list", "--db", db)
	if strings.Count(list, "ana") != 2 {
		t.Errorf("both keys should show ana as owner:\n%s", list)
	}
	withStdin(t, goodPassword+"\n")
	if code, _, errs := runCmd(t, "user", "add", "ben", "--db", db, "--admin", "--password-stdin"); code != 0 || !strings.Contains(errs, "owns 0 key(s)") {
		t.Errorf("a later user add --admin: exit %d, stderr %q; want it to find none", code, errs)
	}
	code, out, errs := runCmd(t, "key", "add", "--db", db, "--name", "late", "--scope", "agent")
	if code != 1 || !strings.Contains(errs, "needs an owner") || out != "" {
		t.Errorf("key add with no owner once a user exists: exit %d, stdout %q, stderr %q", code, out, errs)
	}
}

// TestKeyAddOwnerAppliesTheMatrix checks `key add --owner`: an owner's key is made and listed
// under them; a viewer owner may have a viewer key only; an unknown or disabled owner is refused;
// a name that differs from a user's only in case is refused (folded names, operator decision
// 2026-12-19); and no refusal repeats the name or the owner.
func TestKeyAddOwnerAppliesTheMatrix(t *testing.T) {
	db := userDB(t)
	mustAddUser(t, db, "ana", "operator")
	mustAddUser(t, db, "vic", "viewer")
	add := func(owner, name, scope string) (int, string, string) {
		return runCmd(t, "key", "add", "--db", db, "--owner", owner, "--name", name, "--scope", scope)
	}
	code, out, errs := add("ana", "ana-laptop", "agent")
	if code != 0 || !strings.HasPrefix(strings.TrimSpace(out), auth.KeyPrefix) {
		t.Fatalf("an operator's agent key: exit %d, stdout %q, stderr %q", code, out, errs)
	}
	if code, _, errs := add("vic", "vic-view", "viewer"); code != 0 {
		t.Fatalf("a viewer's viewer key: exit %d, stderr %q", code, errs)
	}
	cases := []struct {
		what, owner, name, scope, want string
	}{
		{"a viewer owner with an agent key", "vic", "vic-agent", "agent", "may not have a key of that scope"},
		{"an owner who is no user", "nobody", "x-key", "agent", "no user with that name"},
		{"a key named for a user, folded", "ana", "VIC", "viewer", "already a username or a key name"},
		{"a key named like another key, folded", "ana", "ANA-Laptop", "agent", "already a username or a key name"},
	}
	for _, c := range cases {
		code, out, errs := add(c.owner, c.name, c.scope)
		if code != 1 || !strings.Contains(errs, c.want) || out != "" {
			t.Errorf("%s: exit %d, stdout %q, stderr %q; want 1, no key and %q", c.what, code, out, errs, c.want)
		}
		if strings.Contains(errs, c.name) || strings.Contains(errs, c.owner) {
			t.Errorf("%s: stderr repeats an argument: %q", c.what, errs)
		}
	}
	_, list, _ := runCmd(t, "key", "list", "--db", db)
	for _, want := range []string{"ana-laptop", "vic-view"} {
		if !strings.Contains(list, want) {
			t.Errorf("key list lacks %s:\n%s", want, list)
		}
	}
	if strings.Count(list, "ana") != 2 { // the key's name and its owner
		t.Errorf("key list should name ana as the owner of ana-laptop:\n%s", list)
	}
}

// TestKeyAddNamesCompareFolded checks that two keys whose names differ only in case clash on the
// command, revoked ones included (the store keeps a revoked row, so its name stays taken), and that
// revoke is by the exact stored name.
func TestKeyAddNamesCompareFolded(t *testing.T) {
	db := userDB(t)
	if code, _, errs := runCmd(t, "key", "add", "--db", db, "--name", "Alpha", "--scope", "agent"); code != 0 {
		t.Fatalf("key add Alpha: exit %d, stderr %q", code, errs)
	}
	if code, _, errs := runCmd(t, "key", "add", "--db", db, "--name", "alpha", "--scope", "agent"); code != 1 || !strings.Contains(errs, "already a username or a key name") {
		t.Errorf("key add alpha beside Alpha: exit %d, stderr %q; want a clash", code, errs)
	}
	if code, _, errs := runCmd(t, "key", "revoke", "--db", db, "--name", "Alpha"); code != 0 {
		t.Fatalf("key revoke Alpha: exit %d, stderr %q", code, errs)
	}
	if code, _, errs := runCmd(t, "key", "add", "--db", db, "--name", "ALPHA", "--scope", "agent"); code != 1 || !strings.Contains(errs, "already a username or a key name") {
		t.Errorf("key add ALPHA after Alpha was revoked: exit %d, stderr %q; want the name still taken", code, errs)
	}
}

// TestUserListShowsStateAndNoSecret checks `user list`: every user, role, enabled or disabled, the
// end of a lock still in force, held, and a forced change; an expired lock is not shown; and no hash
// or one-time password appears.
func TestUserListShowsStateAndNoSecret(t *testing.T) {
	db := userDB(t)
	mustAddUser(t, db, "ana", "admin")
	mustAddUser(t, db, "ben", "operator")
	mustAddUser(t, db, "cat", "viewer")
	mustAddUser(t, db, "dan", "viewer")
	_, gen, _ := runCmd(t, "user", "add", "eve", "--db", db, "--role", "viewer", "--generate")

	ctx := context.Background()
	st := openUserStore(t, db)
	ids := map[string]int64{}
	for _, n := range []string{"ana", "ben", "cat", "dan"} {
		ids[n] = storedUser(t, db, n).ID
	}
	id := func(name string) int64 { return ids[name] }
	until := time.Now().UTC().Add(10 * time.Minute)
	past := time.Now().UTC().Add(-10 * time.Minute)
	held := time.Now().UTC()
	if err := st.WithTx(ctx, func(q store.Querier) error {
		if err := store.SetUserLockState(ctx, q, id("ben"), store.UserLockState{FailedCount: 5, LockedUntil: &until}); err != nil {
			return err
		}
		if err := store.SetUserLockState(ctx, q, id("cat"), store.UserLockState{HeldAt: &held}); err != nil {
			return err
		}
		if err := store.SetUserLockState(ctx, q, id("ana"), store.UserLockState{FailedCount: 5, LockedUntil: &past}); err != nil {
			return err
		}
		return store.DisableUser(ctx, q, id("dan"), held)
	}); err != nil {
		t.Fatal(err)
	}

	code, out, errs := runCmd(t, "user", "list", "--db", db)
	if code != 0 {
		t.Fatalf("user list: exit %d, stderr %q", code, errs)
	}
	rows := map[string][]string{}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n")[1:] {
		f := strings.Fields(line)
		rows[f[0]] = f
	}
	want := map[string]string{
		"ana": "ana admin enabled - no no",
		"ben": "ben operator enabled " + keyTime(&until) + " no no",
		"cat": "cat viewer enabled - yes no",
		"dan": "dan viewer disabled - no no",
		"eve": "eve viewer enabled - no yes",
	}
	for name, line := range want {
		if got := strings.Join(rows[name], " "); got != line {
			t.Errorf("row %s = %q, want %q\n%s", name, got, line, out)
		}
	}
	if !strings.HasPrefix(out, "USERNAME") {
		t.Errorf("no header:\n%s", out)
	}
	pw := strings.TrimSpace(gen)
	for _, bad := range []string{"argon2", "$", goodPassword, pw, strings.ReplaceAll(pw, "-", "")} {
		if strings.Contains(out, bad) || strings.Contains(errs, bad) {
			t.Errorf("the list prints %q", bad)
		}
	}
}

// TestUserCommandsNeedAnExistingDatabase checks that list, unlock and reset-password on a database
// that does not exist are exit 1 and do not create it, so a mistyped path is an error and not a new
// empty database. Only `user add` creates one, as `key add` does.
func TestUserCommandsNeedAnExistingDatabase(t *testing.T) {
	for _, args := range [][]string{
		{"user", "list", "--db", filepath.Join(t.TempDir(), "absent.db")},
		{"user", "unlock", "ana", "--db", filepath.Join(t.TempDir(), "absent.db")},
		{"user", "reset-password", "ana", "--db", filepath.Join(t.TempDir(), "absent.db")},
	} {
		code, _, errs := runCmd(t, args...)
		if code != 1 || !strings.Contains(errs, "no database at") {
			t.Errorf("%v: exit %d, stderr %q; want 1 and no database at", args[1], code, errs)
		}
		if _, err := os.Stat(args[len(args)-1]); !os.IsNotExist(err) {
			t.Errorf("%v made the file: stat err %v", args[1], err)
		}
	}
}

// TestUserUnlockClearsTheTimedLockOnly checks `user unlock`: the timed lock is cleared; a hold is
// left, and the command says so and names reset-password; an unknown user is exit 1 and the name is
// not repeated.
func TestUserUnlockClearsTheTimedLockOnly(t *testing.T) {
	db := userDB(t)
	mustAddUser(t, db, "ben", "operator")
	mustAddUser(t, db, "cat", "viewer")
	ctx := context.Background()
	benID, catID := storedUser(t, db, "ben").ID, storedUser(t, db, "cat").ID
	st := openUserStore(t, db)
	until := time.Now().UTC().Add(10 * time.Minute)
	held := time.Now().UTC()
	if err := st.WithTx(ctx, func(q store.Querier) error {
		if err := store.SetUserLockState(ctx, q, benID, store.UserLockState{FailedCount: 6, LockedUntil: &until, RunFailedCount: 6}); err != nil {
			return err
		}
		return store.SetUserLockState(ctx, q, catID, store.UserLockState{FailedCount: 7, LockedUntil: &until, RunFailedCount: 100, HeldAt: &held})
	}); err != nil {
		t.Fatal(err)
	}

	code, out, errs := runCmd(t, "user", "unlock", "ben", "--db", db)
	if code != 0 || !strings.Contains(out, "unlocked") || strings.Contains(errs, "hold") {
		t.Errorf("unlock ben: exit %d, stdout %q, stderr %q", code, out, errs)
	}
	b := storedUser(t, db, "ben")
	if b.FailedCount != 0 || b.LockedUntil != nil || b.RunFailedCount != 6 {
		t.Errorf("ben = failed %d, locked %v, run %d; want the lock cleared and the run count left", b.FailedCount, b.LockedUntil, b.RunFailedCount)
	}

	code, _, errs = runCmd(t, "user", "unlock", "cat", "--db", db)
	if code != 0 || !strings.Contains(errs, "on hold") || !strings.Contains(errs, "reset-password") {
		t.Errorf("unlock cat: exit %d, stderr %q; want it to say the hold stays and name reset-password", code, errs)
	}
	c := storedUser(t, db, "cat")
	if c.HeldAt == nil || c.RunFailedCount != 100 || c.LockedUntil != nil {
		t.Errorf("cat = held %v, run %d, locked %v; want the hold and the run count kept and the lock cleared", c.HeldAt, c.RunFailedCount, c.LockedUntil)
	}

	code, out, errs = runCmd(t, "user", "unlock", "nobody", "--db", db)
	if code != 1 || !strings.Contains(errs, "no user with that name") || out != "" {
		t.Errorf("unlock nobody: exit %d, stdout %q, stderr %q", code, out, errs)
	}
	if strings.Contains(errs, "nobody") {
		t.Errorf("stderr repeats the name: %q", errs)
	}
}

// TestUserResetPasswordMakesAOneTimePassword checks `user reset-password`: it prints a new
// one-time password once on stdout and warns on stderr; the old password stops verifying and the new
// canonical one does; a change is forced; the user's sessions end and a hold is lifted, and the
// command says both; an unknown user is exit 1 with no name repeated.
func TestUserResetPasswordMakesAOneTimePassword(t *testing.T) {
	db := userDB(t)
	mustAddUser(t, db, "ben", "operator")
	ctx := context.Background()
	st := openUserStore(t, db)
	ben := storedUser(t, db, "ben")
	held := time.Now().UTC()
	now := time.Now().UTC()
	if err := st.WithTx(ctx, func(q store.Querier) error {
		if err := store.SetUserLockState(ctx, q, ben.ID, store.UserLockState{FailedCount: 7, RunFailedCount: 100, HeldAt: &held}); err != nil {
			return err
		}
		return store.CreateUISession(ctx, q, store.UISessionNew{
			TokenHash: auth.HashToken("a-token"), UserID: ben.ID, CreatedAt: now,
			ExpiresAt: now.Add(auth.SessionAbsolute), LastSeenAt: now,
		})
	}); err != nil {
		t.Fatal(err)
	}

	code, out, errs := runCmd(t, "user", "reset-password", "ben", "--db", db)
	if code != 0 {
		t.Fatalf("reset-password: exit %d, stderr %q", code, errs)
	}
	if !oneTimeLine.MatchString(out) {
		t.Fatalf("stdout %q is not one one-time password line", out)
	}
	pw := strings.TrimSpace(out)
	for _, want := range []string{"shown once", "sessions ended (1)", "hold was lifted"} {
		if !strings.Contains(errs, want) {
			t.Errorf("stderr %q lacks %q", errs, want)
		}
	}
	if strings.Contains(errs, pw) {
		t.Errorf("stderr repeats the password: %q", errs)
	}
	u := storedUser(t, db, "ben")
	if ok, _, _ := auth.VerifyPassword(goodPassword, u.PasswordHash); ok {
		t.Error("the old password still verifies")
	}
	if ok, _, _ := auth.VerifyPassword(strings.ReplaceAll(pw, "-", ""), u.PasswordHash); !ok {
		t.Error("the new one-time password does not verify")
	}
	if !u.MustChange || u.TempExpiresAt == nil || u.HeldAt != nil || u.FailedCount != 0 || u.RunFailedCount != 0 {
		t.Errorf("ben = must_change %v, temp %v, held %v, failed %d, run %d; want a forced change and every counter and the hold cleared",
			u.MustChange, u.TempExpiresAt, u.HeldAt, u.FailedCount, u.RunFailedCount)
	}
	if text := dbText(t, db); strings.Contains(text, pw) || strings.Contains(text, strings.ReplaceAll(pw, "-", "")) {
		t.Error("a database file holds the one-time password")
	}

	code, out, errs = runCmd(t, "user", "reset-password", "nobody", "--db", db)
	if code != 1 || !strings.Contains(errs, "no such user") || out != "" || strings.Contains(errs, "nobody") {
		t.Errorf("reset of nobody: exit %d, stdout %q, stderr %q", code, out, errs)
	}
}

// TestUserResetPasswordCannotShowThePassword checks that a stdout that refuses the write ends in
// exit 1 with the way to recover, and that no password reaches stderr.
func TestUserResetPasswordCannotShowThePassword(t *testing.T) {
	db := userDB(t)
	mustAddUser(t, db, "ben", "operator")
	var stderr bytes.Buffer
	code := runUser([]string{"reset-password", "ben", "--db", db}, failWriter{}, &stderr)
	if code != 1 || !strings.Contains(stderr.String(), "run the command again") {
		t.Errorf("exit %d, stderr %q; want 1 and the way to recover", code, stderr.String())
	}
	if oneTimeFind.MatchString(stderr.String()) {
		t.Errorf("stderr holds a one-time password: %q", stderr.String())
	}
}

// TestUserCommandsWriteServerEvents checks that every command that writes records its event as the
// actor `server` (CONTRACT §9 item 89, 90): user.create and keys.claim, key.create and key.revoke,
// user.unlock and user.password_reset. A list writes none. No event detail holds a password, a key
// or a name typed on the command line.
func TestUserCommandsWriteServerEvents(t *testing.T) {
	db := userDB(t)
	mustAddUser(t, db, "ana", "admin")
	_, keyOut, _ := runCmd(t, "key", "add", "--db", db, "--owner", "ana", "--name", "ana-key", "--scope", "agent")
	runCmd(t, "key", "revoke", "--db", db, "--name", "ana-key")
	runCmd(t, "user", "unlock", "ana", "--db", db)
	_, pwOut, _ := runCmd(t, "user", "reset-password", "ana", "--db", db)
	runCmd(t, "user", "list", "--db", db)

	rows, err := openUserStore(t, db).QueryContext(context.Background(), `SELECT actor_kind, action, detail FROM account_events ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var kind, action, detail string
		if err := rows.Scan(&kind, &action, &detail); err != nil {
			t.Fatal(err)
		}
		got = append(got, kind+" "+action)
		for _, bad := range []string{goodPassword, strings.TrimSpace(keyOut), strings.TrimSpace(pwOut)} {
			if bad != "" && strings.Contains(detail, bad) {
				t.Errorf("event %s detail %q holds %q", action, detail, bad)
			}
		}
	}
	want := []string{
		"server user.create", "server keys.claim", "server key.create", "server key.revoke",
		"server user.unlock", "server user.password_reset",
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("events = %v, want %v", got, want)
	}
}
