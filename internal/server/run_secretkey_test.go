package server

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/store"
)

// The encryption key of the add-ons' provider keys at server start (PLAN M6.8 item 3, DESIGN §8.1). The keys
// are obviously fake.
const fakeEncryptionKeyHex = "3333333333333333333333333333333333333333333333333333333333333333"

// keyFileAt writes text to name in a new folder with exactly the given mode and returns the path.
func keyFileAt(t *testing.T, name, text string, mode os.FileMode) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		t.Fatal(err)
	}
	return p
}

// TestLoadSecretBox: nothing configured is no box and no warning; a good file is a box; a file or credential
// that is named and missing is no box and a warning (the restore without the key) that names no path; a loose
// file, a directory and a file that holds no key are errors. No message holds a path or any text of the file.
func TestLoadSecretBox(t *testing.T) {
	good := keyFileAt(t, "good-key-file", fakeEncryptionKeyHex+"\n", 0o600)
	missing := filepath.Join(t.TempDir(), "missing-key-file")

	if box, warn, err := loadSecretBox("", ""); box != nil || warn != "" || err != nil {
		t.Errorf("nothing configured: %v, %q, %v", box, warn, err)
	}
	if box, warn, err := loadSecretBox(good, ""); box == nil || warn != "" || err != nil {
		t.Errorf("a good file: %v, %q, %v", box, warn, err)
	}
	for name, args := range map[string][2]string{"a key file": {missing, ""}, "a credentials directory": {"", filepath.Dir(missing)}} {
		box, warn, err := loadSecretBox(args[0], args[1])
		if box != nil || err != nil || warn == "" {
			t.Errorf("missing %s: %v, %q, %v; want no box, a warning and no error", name, box, warn, err)
		}
		if strings.Contains(warn, "missing-key-file") || strings.Contains(warn, filepath.Dir(missing)) {
			t.Errorf("the warning names the path: %q", warn)
		}
	}

	bad := map[string]string{
		"not a key": keyFileAt(t, "words", "FAKE-NOT-A-KEY words", 0o600),
		"directory": t.TempDir(),
	}
	if runtime.GOOS != "windows" {
		bad["group readable"] = keyFileAt(t, "loose-key-file", fakeEncryptionKeyHex, 0o640)
		bad["world readable"] = keyFileAt(t, "world-key-file", fakeEncryptionKeyHex, 0o644)
	}
	for name, path := range bad {
		box, warn, err := loadSecretBox(path, "")
		if box != nil || warn != "" || err == nil {
			t.Errorf("%s: %v, %q, %v; want an error and nothing else", name, box, warn, err)
			continue
		}
		for _, leak := range []string{fakeEncryptionKeyHex[:8], "FAKE", filepath.Base(path), filepath.Dir(path)} {
			if strings.Contains(err.Error(), leak) {
				t.Errorf("%s: the error holds %q: %v", name, leak, err)
			}
		}
	}
}

// TestRunRefusesAKeyFileThatOthersCanRead: a server started with an encryption key file that group or others
// can read does not start, says so, and has not made the database yet.
func TestRunRefusesAKeyFileThatOthersCanRead(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no group and other mode bits")
	}
	db := filepath.Join(t.TempDir(), "cairnbook.db")
	var out syncBuffer
	// A deadline, so a server that wrongly starts ends the test with a failure and not a hang.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := Run(ctx, Options{Addr: "127.0.0.1:0", DB: db, Log: &out,
		SecretKeyFile: keyFileAt(t, "loose-key-file", fakeEncryptionKeyHex, 0o644)})
	if err == nil || !strings.Contains(err.Error(), "group or others") {
		t.Fatalf("Run = %v, want a refusal that names group or others", err)
	}
	if strings.Contains(err.Error(), fakeEncryptionKeyHex[:8]) {
		t.Errorf("the error holds the key: %v", err)
	}
	if _, statErr := os.Stat(db); !os.IsNotExist(statErr) {
		t.Errorf("the database was made before the key file was refused: %v", statErr)
	}
}

// TestStartLogsAStoredKeyThatCannotBeOpened: a provider key is stored and the server has no encryption key
// (none configured), so the add-on is held off and nothing else would show it. The start logs one warning that
// names the add-on and holds neither a path, the sealed bytes nor any text of a key. With no key stored there
// is no such line.
func TestStartLogsAStoredKeyThatCannotBeOpened(t *testing.T) {
	r := newSchedRig(t)
	logAddonStart(context.Background(), r.local, testLogger(r.log), false)
	if strings.Contains(r.log.String(), "provider key") {
		t.Fatalf("a line about a provider key with none stored: %q", r.log.String())
	}

	ctx := context.Background()
	err := r.st.WithTx(ctx, func(q store.Querier) error {
		return store.SetAddonSecret(ctx, q, store.AddonSecretRow{
			AddonKey: "fake", Ciphertext: []byte("FAKE-SEALED-BYTES-not-openable"), Last4: "7654", UpdatedAt: r.clock.Now()})
	})
	if err != nil {
		t.Fatal(err)
	}
	logAddonStart(ctx, r.local, testLogger(r.log), false) // r.local has no encryption key
	logs := r.log.String()
	if n := strings.Count(logs, "level=WARN"); n != 1 || !strings.Contains(logs, "cannot be opened") || !strings.Contains(logs, "addon=fake") {
		t.Errorf("want one warning that names add-on fake, got %q", logs)
	}
	for _, leak := range []string{"FAKE-SEALED", "7654", r.path} {
		if strings.Contains(logs, leak) {
			t.Errorf("the log holds %q: %q", leak, logs)
		}
	}
}

// TestStartChecksKeysWhenTheAddonsTableCannotBeRead: the unknown-rows check fails (the addons table cannot be
// read), and the needs_key check still runs, because with no encryption key that warning is the only sign of
// the state. The failure itself is logged as an error that holds none of the key.
func TestStartChecksKeysWhenTheAddonsTableCannotBeRead(t *testing.T) {
	r := newSchedRig(t)
	ctx := context.Background()
	err := r.st.WithTx(ctx, func(q store.Querier) error {
		if err := store.SetAddonSecret(ctx, q, store.AddonSecretRow{
			AddonKey: "fake", Ciphertext: []byte("FAKE-SEALED-BYTES-not-openable"), Last4: "7654", UpdatedAt: r.clock.Now()}); err != nil {
			return err
		}
		// Renaming the table makes ListAddons fail; addon_secrets has no foreign key to it.
		_, err := q.ExecContext(ctx, "ALTER TABLE addons RENAME TO addons_gone")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	logAddonStart(ctx, r.local, testLogger(r.log), false)
	logs := r.log.String()
	if !strings.Contains(logs, "the add-ons table was not read at start") {
		t.Errorf("the failed read is not logged: %q", logs)
	}
	if !strings.Contains(logs, "cannot be opened") || !strings.Contains(logs, "addon=fake") {
		t.Errorf("the needs_key warning was skipped after the failed read: %q", logs)
	}
	for _, leak := range []string{"FAKE-SEALED", "7654"} {
		if strings.Contains(logs, leak) {
			t.Errorf("the log holds %q: %q", leak, logs)
		}
	}
}

// runUntilListening starts Run with o, waits for its "listening" line, stops it, and returns what it logged.
func runUntilListening(t *testing.T, o Options) string {
	t.Helper()
	var out syncBuffer
	o.Log = &out
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- Run(ctx, o) }()
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(out.String(), "listening") {
		select {
		case err := <-done:
			t.Fatalf("Run returned before it listened: %v; output %q", err, out.String())
		default:
		}
		if time.Now().After(deadline) {
			cancel()
			t.Fatalf("no listening line after 10s: %q", out.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Run returned %v after the stop, want nil", err)
		}
	case <-time.After(15 * time.Second):
		t.Error("Run did not return within 15s of the stop")
	}
	return out.String()
}

// TestRunStartsWithAMissingKeyFileAndLogsNoKey: a key file that is named and missing is what a restore without
// the key looks like. The server starts, logs one warning that names no path, and never crashes. With a good
// key file it starts and the log holds neither the key nor any part of it.
func TestRunStartsWithAMissingKeyFileAndLogsNoKey(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing-key-file")
	logs := runUntilListening(t, Options{Addr: "127.0.0.1:0", DB: filepath.Join(t.TempDir(), "cairnbook.db"), SecretKeyFile: missing})
	if !strings.Contains(logs, "level=WARN") || !strings.Contains(logs, "does not exist") {
		t.Errorf("no warning for the missing key file: %q", logs)
	}
	if strings.Contains(logs, "missing-key-file") {
		t.Errorf("the warning names the path: %q", logs)
	}

	good := keyFileAt(t, "good-key-file", fakeEncryptionKeyHex+"\n", 0o600)
	logs = runUntilListening(t, Options{Addr: "127.0.0.1:0", DB: filepath.Join(t.TempDir(), "cairnbook.db"), SecretKeyFile: good})
	for _, leak := range []string{fakeEncryptionKeyHex, fakeEncryptionKeyHex[:8], "33333333", "good-key-file"} {
		if strings.Contains(logs, leak) {
			t.Errorf("the log holds %q: %q", leak, logs)
		}
	}
	if strings.Contains(logs, "level=WARN") {
		t.Errorf("a good key file logged a warning: %q", logs)
	}
}
