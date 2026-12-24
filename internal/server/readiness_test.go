package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/auth"
	"github.com/djm56/cairnbook/internal/store"
	"github.com/djm56/cairnbook/internal/ui"
)

// readyNow is the fixed time the readiness tests run at, so an age is exact.
var readyNow = time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)

// goodFree is a fake statfs that always reports 10 GiB free.
func goodFree(string) (uint64, bool, error) { return 10 << 30, true, nil }

// newReadiness builds the checks over a fresh store with a fixed clock and a fake disk, for the
// backup folder dir ("" for none). The limit is the default and the floor is 1 GiB.
func newReadiness(t *testing.T, dir string) *Readiness {
	t.Helper()
	return newReadinessOver(t, openStore(t), dir)
}

// newReadinessOver is newReadiness over a store the test already holds.
func newReadinessOver(t *testing.T, st *store.Store, dir string) *Readiness {
	t.Helper()
	r := NewReadiness(st, ReadinessConfig{
		DB: filepath.Join(t.TempDir(), "cairnbook.db"), BackupDir: dir, BackupMaxAge: DefaultBackupMaxAge,
		DiskMinFree: DefaultDiskMinFree, Version: "v9.9.9-test",
	})
	r.now = func() time.Time { return readyNow }
	r.free = goodFree
	return r
}

// copyAt writes a backup copy named for stamp into dir and sets its modification time to mod.
func copyAt(t *testing.T, dir string, stamp time.Time, mod time.Time) string {
	t.Helper()
	name := copyNamePrefix + stamp.UTC().Format(backupStamp) + copyNameSuffix
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("not a real database"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, mod, mod); err != nil {
		t.Fatal(err)
	}
	return name
}

// checkOf returns the check named name from a snapshot.
func checkOf(t *testing.T, s ui.HealthSnapshot, name string) ui.HealthCheck {
	t.Helper()
	for _, c := range s.Checks {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("the snapshot has no %s check: %+v", name, s.Checks)
	return ui.HealthCheck{}
}

// TestBackupCheckStates checks the backup check against fake folders: no flag, a new copy, an old one,
// no matching file (only names the prune pattern refuses, a folder and a link among them), a folder
// that cannot be read, and a path that is a file. Only the last four and the old copy fail.
func TestBackupCheckStates(t *testing.T) {
	newest := readyNow.Add(-2 * time.Hour)
	cases := []struct {
		what   string
		setup  func(t *testing.T) string
		state  string
		reason string
	}{
		{"no flag", func(*testing.T) string { return "" }, ui.StateNotConfigured, ""},
		{"a new copy", func(t *testing.T) string {
			d := t.TempDir()
			copyAt(t, d, newest, newest)
			return d
		}, ui.StateOK, ""},
		{"a copy just inside the limit", func(t *testing.T) string {
			d := t.TempDir()
			m := readyNow.Add(-DefaultBackupMaxAge + time.Minute)
			copyAt(t, d, m, m)
			return d
		}, ui.StateOK, ""},
		{"an old copy", func(t *testing.T) string {
			d := t.TempDir()
			old := readyNow.Add(-50 * time.Hour)
			copyAt(t, d, old, old)
			return d
		}, ui.StateFail, "over the limit of 36 hours"},
		{"an old newest copy beside older ones", func(t *testing.T) string {
			d := t.TempDir()
			for _, h := range []time.Duration{100, 80, 60} {
				m := readyNow.Add(-h * time.Hour)
				copyAt(t, d, m, m)
			}
			return d
		}, ui.StateFail, "is 2 days 12 hours old"},
		{"an empty folder", func(t *testing.T) string { return t.TempDir() }, ui.StateFail, "no backup copy"},
		{"names the pattern does not match", func(t *testing.T) string {
			d := t.TempDir()
			for _, n := range []string{"pre-upgrade-20261223T020000Z.db", "cairnbook-20261223T020000Z.db-wal", "cairnbook-20261340T020000Z.db", "notes.txt"} {
				if err := os.WriteFile(filepath.Join(d, n), []byte("x"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			return d
		}, ui.StateFail, "no backup copy"},
		{"a folder and a link with a copy's name", func(t *testing.T) string {
			d := t.TempDir()
			name := copyNamePrefix + newest.Format(backupStamp) + copyNameSuffix
			if err := os.Mkdir(filepath.Join(d, name), 0o700); err != nil {
				t.Fatal(err)
			}
			other := copyNamePrefix + newest.Add(-time.Hour).Format(backupStamp) + copyNameSuffix
			target := filepath.Join(t.TempDir(), "real.db")
			if err := os.WriteFile(target, []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, filepath.Join(d, other)); err != nil {
				t.Skipf("no symbolic links here: %v", err)
			}
			return d
		}, ui.StateFail, "no backup copy"},
		{"a folder that does not exist", func(t *testing.T) string { return filepath.Join(t.TempDir(), "absent") }, ui.StateFail, "could not be read"},
		{"a path that is a file", func(t *testing.T) string {
			f := filepath.Join(t.TempDir(), "file")
			if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
			return f
		}, ui.StateFail, "could not be read"},
	}
	for _, c := range cases {
		r := newReadiness(t, c.setup(t))
		got := checkOf(t, r.Snapshot(context.Background()), ui.CheckBackup)
		if got.State != c.state || !strings.Contains(got.Reason, c.reason) {
			t.Errorf("%s: state %q reason %q; want state %q, reason holding %q", c.what, got.State, got.Reason, c.state, c.reason)
		}
	}
}

// TestBackupCheckReadsOnly: the check writes nothing to the backup folder and never lists its reason
// with the folder's path.
func TestBackupCheckReadsOnly(t *testing.T) {
	d := t.TempDir()
	m := readyNow.Add(-1 * time.Hour)
	name := copyAt(t, d, m, m)
	before, err := os.Stat(filepath.Join(d, name))
	if err != nil {
		t.Fatal(err)
	}
	r := newReadiness(t, d)
	r.Snapshot(context.Background())
	entries, err := os.ReadDir(d)
	if err != nil || len(entries) != 1 {
		t.Fatalf("the folder holds %d entries after the check, %v; want the one copy", len(entries), err)
	}
	after, _ := os.Stat(filepath.Join(d, name))
	if !after.ModTime().Equal(before.ModTime()) {
		t.Error("the check changed the copy's modification time")
	}
	gone := newReadiness(t, filepath.Join(d, "absent"))
	if reason := checkOf(t, gone.Snapshot(context.Background()), ui.CheckBackup).Reason; strings.Contains(reason, d) {
		t.Errorf("the reason names the folder path: %q", reason)
	}
}

// TestDiskCheckStates: below the floor fails, at or above passes, an unreadable disk fails, and a
// system that cannot read free space is "unknown", which does not fail readiness.
func TestDiskCheckStates(t *testing.T) {
	cases := []struct {
		what  string
		free  func(string) (uint64, bool, error)
		state string
		ready bool
	}{
		{"plenty", func(string) (uint64, bool, error) { return 5 << 30, true, nil }, ui.StateOK, true},
		{"exactly the floor", func(string) (uint64, bool, error) { return DefaultDiskMinFree, true, nil }, ui.StateOK, true},
		{"under the floor", func(string) (uint64, bool, error) { return DefaultDiskMinFree - 1, true, nil }, ui.StateFail, false},
		{"statfs fails", func(string) (uint64, bool, error) { return 0, true, errors.New("input/output error") }, ui.StateFail, false},
		{"not readable on this system", func(string) (uint64, bool, error) { return 0, false, nil }, ui.StateUnknown, true},
	}
	for _, c := range cases {
		r := newReadiness(t, "")
		r.free = c.free
		snap := r.Snapshot(context.Background())
		if got := checkOf(t, snap, ui.CheckDisk); got.State != c.state {
			t.Errorf("%s: disk state %q, want %q", c.what, got.State, c.state)
		}
		if Ready(snap) != c.ready {
			t.Errorf("%s: Ready = %v, want %v", c.what, Ready(snap), c.ready)
		}
	}
}

// TestDiskCheckReadsTheRealDisk: the platform's own statfs, on the folder of a real file, answers.
// Off the supported systems it is unknown.
func TestDiskCheckReadsTheRealDisk(t *testing.T) {
	free, known, err := diskFree(t.TempDir())
	if err != nil {
		t.Fatalf("diskFree: %v", err)
	}
	if known && free == 0 {
		t.Error("diskFree reported a known disk with no free space for a temp folder")
	}
}

// TestDatabaseCheckFailsOnAClosedStore: a database that cannot be read fails readiness.
func TestDatabaseCheckFailsOnAClosedStore(t *testing.T) {
	st := openStore(t)
	r := NewReadiness(st, ReadinessConfig{DB: filepath.Join(t.TempDir(), "x.db"), BackupMaxAge: DefaultBackupMaxAge})
	r.free = goodFree
	if got := checkOf(t, r.Snapshot(context.Background()), ui.CheckDatabase); got.State != ui.StateOK {
		t.Fatalf("an open store: database state %q (%s), want ok", got.State, got.Reason)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	r.ttl = 0 // read again
	snap := r.Snapshot(context.Background())
	if got := checkOf(t, snap, ui.CheckDatabase); got.State != ui.StateFail || got.Reason == "" {
		t.Errorf("a closed store: database check %+v, want fail with a reason", got)
	}
	if Ready(snap) {
		t.Error("a closed store is ready")
	}
}

// TestReadinessCache: the checks run once for the cache time and again after it. A clock that goes
// back counts as stale.
func TestReadinessCache(t *testing.T) {
	r := newReadiness(t, "")
	calls := 0
	r.free = func(string) (uint64, bool, error) { calls++; return 10 << 30, true, nil }
	now := readyNow
	r.now = func() time.Time { return now }
	ctx := context.Background()

	for range 5 {
		r.Snapshot(ctx)
	}
	if calls != 1 {
		t.Errorf("five snapshots inside the cache time ran the disk check %d times, want 1", calls)
	}
	now = readyNow.Add(readinessTTL - time.Second)
	r.Snapshot(ctx)
	if calls != 1 {
		t.Errorf("a snapshot just inside the cache time ran the checks again (%d)", calls)
	}
	now = readyNow.Add(readinessTTL)
	r.Snapshot(ctx)
	if calls != 2 {
		t.Errorf("a snapshot at the cache time ran the disk check %d times in all, want 2", calls)
	}
	now = readyNow // the clock went back
	r.Snapshot(ctx)
	if calls != 3 {
		t.Errorf("a clock that went back was served from the cache (%d calls)", calls)
	}
	if readinessTTL != 30*time.Second {
		t.Errorf("the cache time is %v, want 30s", readinessTTL)
	}
}

// TestReadinessCacheSurvivesACancelledCaller: a caller that hangs up does not cache a failed
// database read for the others.
func TestReadinessCacheSurvivesACancelledCaller(t *testing.T) {
	r := newReadiness(t, "")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := checkOf(t, r.Snapshot(ctx), ui.CheckDatabase); got.State != ui.StateOK {
		t.Errorf("a cancelled first caller cached database state %q (%s)", got.State, got.Reason)
	}
}

// TestHungProbesFailOnceAndStartNoMore: a backup folder and a disk that never answer fail their checks
// at the timeout, and while the first probe of each is still out, a later run starts no other: it
// reports the earlier look as not returned. So a dead mount holds one goroutine for each probe, not
// one for each cache expiry.
func TestHungProbesFailOnceAndStartNoMore(t *testing.T) {
	release := make(chan struct{})
	var once sync.Once
	free := func() { once.Do(func() { close(release) }) }
	t.Cleanup(free)

	d := t.TempDir()
	m := readyNow.Add(-time.Hour)
	copyAt(t, d, m, m)
	r := newReadiness(t, d)
	r.timeout, r.ttl = 200*time.Millisecond, 0
	var dirCalls, diskCalls atomic.Int32
	r.readDir = func(string) ([]os.DirEntry, error) { dirCalls.Add(1); <-release; return nil, nil }
	r.free = func(string) (uint64, bool, error) { diskCalls.Add(1); <-release; return 10 << 30, true, nil }

	ctx := context.Background()
	first := r.Snapshot(ctx)
	for _, name := range []string{ui.CheckBackup, ui.CheckDisk} {
		if c := checkOf(t, first, name); c.State != ui.StateFail || !strings.Contains(c.Reason, "did not answer within 200ms") {
			t.Errorf("%s after a hang: %+v, want fail at the timeout", name, c)
		}
	}
	if Ready(first) {
		t.Error("a hung backup folder and disk left the server ready")
	}
	second := r.Snapshot(ctx)
	for _, name := range []string{ui.CheckBackup, ui.CheckDisk} {
		if c := checkOf(t, second, name); c.State != ui.StateFail || !strings.Contains(c.Reason, "has not returned") {
			t.Errorf("%s on the next run: %+v, want fail with the earlier look not returned", name, c)
		}
	}
	if dirCalls.Load() != 1 || diskCalls.Load() != 1 {
		t.Errorf("probes started: folder %d, disk %d; want 1 and 1 while the first is out", dirCalls.Load(), diskCalls.Load())
	}
	free()
	deadline := time.Now().Add(5 * time.Second)
	for r.backupBusy.Load() || r.diskBusy.Load() {
		if time.Now().After(deadline) {
			t.Fatal("the probes' flags were not cleared after they returned")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if c := checkOf(t, r.Snapshot(ctx), ui.CheckDisk); c.State != ui.StateOK {
		t.Errorf("disk after the hang ended: %+v, want ok", c)
	}
}

// TestHungDatabaseProbeTurnsReadyzTo503: a database read that never returns (stalled storage that
// the query's context cannot free) must not freeze the answer on the last "ready". The run ends at
// the timeout with the database check failed, so /readyz is 503, and it stays 503 while the first
// read is still out, without starting another.
func TestHungDatabaseProbeTurnsReadyzTo503(t *testing.T) {
	st := openStore(t)
	r := newReadinessOver(t, st, "")
	r.timeout, r.ttl = 200*time.Millisecond, 0
	release := make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }) })
	var calls atomic.Int32
	r.probeDB = func(context.Context) error { calls.Add(1); <-release; return nil }
	base := serveReady(t, st, r)

	const want = `{"status":"not_ready"}` + "\n"
	for i := 0; i < 2; i++ {
		resp, body := send(t, noRedirect(), http.MethodGet, base+"/readyz", "", nil)
		if resp.StatusCode != http.StatusServiceUnavailable || string(body) != want {
			t.Errorf("call %d with a hung database read: status %d, body %q; want 503 and %q", i, resp.StatusCode, body, want)
		}
	}
	if calls.Load() != 1 {
		t.Errorf("%d database probes were started while the first was out, want 1", calls.Load())
	}
	if c := checkOf(t, r.Snapshot(context.Background()), ui.CheckDatabase); !strings.Contains(c.Reason, "has not returned") {
		t.Errorf("database reason %q, want the earlier read named as not returned", c.Reason)
	}
}

// TestHungStatDoesNotHoldTheRun: a stat of the database file that never returns leaves the sizes
// unknown and does not hold the run or fail readiness.
func TestHungStatDoesNotHoldTheRun(t *testing.T) {
	r := newReadiness(t, "")
	r.timeout = 200 * time.Millisecond
	release := make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }) })
	r.stat = func(string) (os.FileInfo, error) { <-release; return nil, os.ErrNotExist }
	start := time.Now()
	snap := r.Snapshot(context.Background())
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("the run took %v with a hung stat", took)
	}
	if snap.SizeKnown || !Ready(snap) {
		t.Errorf("a hung stat: SizeKnown %v, Ready %v; want sizes unknown and still ready", snap.SizeKnown, Ready(snap))
	}
}

// TestAnOverdueRunIsNotServedAsReady: while a run is going, the last result is served only while it
// is younger than the cache time plus two timeouts. Past that, the answer is not ready, whatever the
// old result said. A first caller whose request ends before any result exists is not ready either.
func TestAnOverdueRunIsNotServedAsReady(t *testing.T) {
	r := newReadiness(t, "")
	good := r.Snapshot(context.Background())
	if !Ready(good) {
		t.Fatal("the first snapshot is not ready")
	}
	r.mu.Lock()
	r.inflight = make(chan struct{}) // a run that has not ended
	r.at = readyNow.Add(-(r.ttl + r.timeout))
	r.mu.Unlock()
	if !Ready(r.Snapshot(context.Background())) {
		t.Error("a result within the cache time plus a timeout was refused during a run")
	}
	r.mu.Lock()
	r.at = readyNow.Add(-(r.ttl + 3*r.timeout))
	r.mu.Unlock()
	if over := r.Snapshot(context.Background()); Ready(over) || checkOf(t, over, ui.CheckDatabase).Reason == "" {
		t.Errorf("an overdue result was served as ready: %+v", over.Checks)
	}

	fresh := newReadiness(t, "")
	fresh.inflight = make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if Ready(fresh.Snapshot(ctx)) {
		t.Error("a first caller whose request ended got a ready answer")
	}
}

// TestOverdueKeepsNotConfiguredAndUnknown: an overdue answer fails the database and the checks that
// were measured, and leaves a check that is not configured or unknown as it was, so a server with no
// backup folder, a disk check turned off, or a system that does not read free space never shows a
// warning for them. With no earlier result the states come from the configuration.
func TestOverdueKeepsNotConfiguredAndUnknown(t *testing.T) {
	state := func(s ui.HealthSnapshot, name string) string { return checkOf(t, s, name).State }

	// Earlier result held: no backup folder, disk unknown.
	r := newReadiness(t, "")
	r.free = func(string) (uint64, bool, error) { return 0, false, nil }
	r.Snapshot(context.Background())
	r.mu.Lock()
	r.inflight = make(chan struct{})
	r.at = readyNow.Add(-time.Hour)
	r.mu.Unlock()
	over := r.Snapshot(context.Background())
	if Ready(over) || state(over, ui.CheckDatabase) != ui.StateFail || state(over, ui.CheckBackup) != ui.StateNotConfigured || state(over, ui.CheckDisk) != ui.StateUnknown {
		t.Errorf("overdue with no backup folder and an unknown disk: %+v", over.Checks)
	}
	if w := checkOf(t, over, ui.CheckBackup).Reason; w != "" {
		t.Errorf("the kept backup check carries the reason %q", w)
	}

	// Measured checks fail: a configured backup folder and a disk with a floor.
	d := t.TempDir()
	m := readyNow.Add(-time.Hour)
	copyAt(t, d, m, m)
	r = newReadiness(t, d)
	r.Snapshot(context.Background())
	r.mu.Lock()
	r.inflight = make(chan struct{})
	r.at = readyNow.Add(-time.Hour)
	r.mu.Unlock()
	over = r.Snapshot(context.Background())
	if state(over, ui.CheckBackup) != ui.StateFail || state(over, ui.CheckDisk) != ui.StateFail {
		t.Errorf("overdue with a backup folder and a disk floor: %+v", over.Checks)
	}

	// No earlier result: the states come from the configuration.
	for _, c := range []struct {
		dir          string
		floor        uint64
		backup, disk string
	}{
		{"", 0, ui.StateNotConfigured, ui.StateNotConfigured},
		{"", 1 << 30, ui.StateNotConfigured, ui.StateFail},
		{"somewhere", 0, ui.StateFail, ui.StateNotConfigured},
	} {
		r := newReadiness(t, c.dir)
		r.cfg.DiskMinFree = c.floor
		r.inflight = make(chan struct{})
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		first := r.Snapshot(ctx)
		if Ready(first) || state(first, ui.CheckBackup) != c.backup || state(first, ui.CheckDisk) != c.disk {
			t.Errorf("first caller, dir %q floor %d: %+v, want backup %s and disk %s", c.dir, c.floor, first.Checks, c.backup, c.disk)
		}
	}

	// A clock that went back while a run is going is overdue too.
	r = newReadiness(t, "")
	r.Snapshot(context.Background())
	r.mu.Lock()
	r.inflight = make(chan struct{})
	r.at = readyNow.Add(time.Hour)
	r.mu.Unlock()
	if Ready(r.Snapshot(context.Background())) {
		t.Error("a result dated in the future was served as ready during a run")
	}
}

// TestAPanickingProbeFailsItsCheck: a probe that panics is recovered in its goroutine, fails its check
// with a fixed reason that holds no panic text, clears its flag, and does not end the process; the
// next run works once the probe does.
func TestAPanickingProbeFailsItsCheck(t *testing.T) {
	d := t.TempDir()
	m := readyNow.Add(-time.Hour)
	copyAt(t, d, m, m)
	r := newReadiness(t, d)
	logs := &syncBuffer{}
	r.cfg.Logger = testLogger(logs)
	r.ttl = 0
	const secret = "secret-path-in-a-panic"
	r.probeDB = func(context.Context) error { panic(secret) }
	r.readDir = func(string) ([]os.DirEntry, error) { panic(secret) }
	r.free = func(string) (uint64, bool, error) { panic(secret) }
	r.stat = func(string) (os.FileInfo, error) { panic(secret) }

	snap := r.Snapshot(context.Background())
	for _, name := range []string{ui.CheckDatabase, ui.CheckBackup, ui.CheckDisk} {
		c := checkOf(t, snap, name)
		if c.State != ui.StateFail || c.Reason != reasonPanicked || strings.Contains(c.Reason, secret) {
			t.Errorf("%s after a panic: %+v, want fail with the fixed reason", name, c)
		}
	}
	if snap.SizeKnown {
		t.Error("a panicking stat left the sizes known")
	}
	// Each recovered panic wrote one line naming its probe and the recovered value, in the log only.
	lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
	if len(lines) != 4 {
		t.Errorf("%d log lines after four panics, want 4:\n%s", len(lines), logs.String())
	}
	for _, name := range []string{ui.CheckDatabase, ui.CheckBackup, ui.CheckDisk, "file_sizes"} {
		found := false
		for _, l := range lines {
			if strings.Contains(l, "check="+name) && strings.Contains(l, "panic="+secret) && strings.Contains(l, "recovered") {
				found = true
			}
		}
		if !found {
			t.Errorf("no log line names the %s probe and its panic:\n%s", name, logs.String())
		}
	}
	if r.dbBusy.Load() || r.backupBusy.Load() || r.diskBusy.Load() || r.statBusy.Load() {
		t.Error("a panic left a probe flag set")
	}

	r.probeDB, r.readDir, r.free, r.stat = r.readDatabase, os.ReadDir, goodFree, os.Stat
	if after := r.Snapshot(context.Background()); !Ready(after) {
		t.Errorf("the probes work again but the next run is not ready: %+v", after.Checks)
	}
}

// TestAPanickingHookDoesNotEndTheProcess: when the onPanic hook itself panics (a faulty logger, say),
// that second panic is recovered too. The process survives, the outcome is probePanicked, and the
// busy flag is cleared so the next run is not refused as stuck.
func TestAPanickingHookDoesNotEndTheProcess(t *testing.T) {
	var busy atomic.Bool
	hookRan := false
	_, out := guarded(&busy, time.Second, func(any) {
		hookRan = true
		panic("the hook failed too")
	}, func() int { panic("the probe failed") })
	if out != probePanicked {
		t.Errorf("outcome %v, want probePanicked", out)
	}
	if !hookRan {
		t.Error("the hook was not called")
	}
	if busy.Load() {
		t.Error("a panicking hook left the busy flag set")
	}
	if v, out := guarded(&busy, time.Second, nil, func() int { return 7 }); out != probeDone || v != 7 {
		t.Errorf("the next run gave %d, %v, want 7, probeDone", v, out)
	}
}

// TestSlowRefreshDoesNotHoldCallers: while one caller is refreshing a stale result, another is given
// the last result at once, so a slow probe never holds up a dashboard.
func TestSlowRefreshDoesNotHoldCallers(t *testing.T) {
	r := newReadiness(t, "")
	r.ttl = 0
	ctx := context.Background()
	if !Ready(r.Snapshot(ctx)) {
		t.Fatal("the first snapshot is not ready")
	}
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }) })
	r.free = func(string) (uint64, bool, error) { close(entered); <-release; return 1 << 20, true, nil }
	done := make(chan ui.HealthSnapshot, 1)
	go func() { done <- r.Snapshot(ctx) }()
	<-entered

	start := time.Now()
	during := r.Snapshot(ctx)
	if took := time.Since(start); took > time.Second {
		t.Errorf("a caller during a refresh waited %v", took)
	}
	if !Ready(during) {
		t.Error("a caller during a refresh was not given the last result")
	}
	once.Do(func() { close(release) })
	if after := <-done; Ready(after) {
		t.Error("the refresh did not see the low disk")
	}
}

// TestDiskFloorOfZeroTurnsTheCheckOff: --disk-min-free 0 reads nothing and is not_configured.
func TestDiskFloorOfZeroTurnsTheCheckOff(t *testing.T) {
	r := newReadiness(t, "")
	r.cfg.DiskMinFree = 0
	called := false
	r.free = func(string) (uint64, bool, error) { called = true; return 0, true, nil }
	if c := checkOf(t, r.Snapshot(context.Background()), ui.CheckDisk); c.State != ui.StateNotConfigured || called {
		t.Errorf("disk check %+v, probe called %v; want not_configured and no probe", c, called)
	}
}

// TestRoundHours checks the singular and plural of an age in a reason.
func TestRoundHours(t *testing.T) {
	for in, want := range map[time.Duration]string{time.Hour: "1 hour", 5 * time.Hour: "5 hours", 49 * time.Hour: "2 days 1 hour", 60 * time.Hour: "2 days 12 hours"} {
		if got := roundHours(in); got != want {
			t.Errorf("roundHours(%v) = %q, want %q", in, got, want)
		}
	}
}

// TestParseByteSize checks the reader of --disk-min-free.
func TestParseByteSize(t *testing.T) {
	good := map[string]uint64{
		"0": 0, "4096": 4096, "1GiB": 1 << 30, "1gib": 1 << 30, "1G": 1 << 30, "512MiB": 512 << 20, "100m": 100 << 20,
		"2 KiB": 2048, "1TiB": 1 << 40, "10b": 10,
	}
	for in, want := range good {
		if got, err := ParseByteSize(in); err != nil || got != want {
			t.Errorf("ParseByteSize(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"", "GiB", "-1", "1.5GiB", "ten", "99999999999TiB", "1 2"} {
		if _, err := ParseByteSize(in); err == nil {
			t.Errorf("ParseByteSize(%q) was accepted", in)
		}
	}
}

// serveReady serves the production-shaped handler (password sign-in on) over st and the readiness
// checks r, and returns its base address.
func serveReady(t *testing.T, st *store.Store, r *Readiness) string {
	t.Helper()
	h, stop := buildHandler(st, testLogger(io.Discard), Transport{}, true, r, AddonSetup{})
	t.Cleanup(stop)
	return startServer(t, h, nil)
}

// failingBackup is the readiness checks with a backup folder that holds one copy, two days old.
func failingBackup(t *testing.T, st *store.Store) *Readiness {
	t.Helper()
	d := t.TempDir()
	old := readyNow.Add(-48 * time.Hour)
	copyAt(t, d, old, old)
	return newReadinessOver(t, st, d)
}

// TestReadyzAnswers: /readyz is open without a key, answers 200 with {"status":"ready"} when every
// check passes and 503 with {"status":"not_ready"} when one does not, whichever check it is. The
// anonymous body is the status alone: no check name or state, path, size, time, version or reason. It
// is never cached. A POST is 405. /healthz is unchanged.
func TestReadyzAnswers(t *testing.T) {
	t.Run("all pass, no backup folder", func(t *testing.T) {
		st := openStore(t)
		base := serveReady(t, st, newReadinessOver(t, st, ""))
		resp, body := send(t, noRedirect(), http.MethodGet, base+"/readyz", "", nil)
		const want = `{"status":"ready"}` + "\n"
		if resp.StatusCode != http.StatusOK || string(body) != want {
			t.Errorf("status %d, body %q; want 200 and %q", resp.StatusCode, body, want)
		}
		if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("Content-Type %q, want application/json", ct)
		}
		if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
			t.Errorf("Cache-Control %q, want no-store", cc)
		}
	})
	t.Run("all pass, a new backup", func(t *testing.T) {
		st := openStore(t)
		d := t.TempDir()
		m := readyNow.Add(-time.Hour)
		copyAt(t, d, m, m)
		base := serveReady(t, st, newReadinessOver(t, st, d))
		resp, body := send(t, noRedirect(), http.MethodGet, base+"/readyz", "", nil)
		const want = `{"status":"ready"}` + "\n"
		if resp.StatusCode != http.StatusOK || string(body) != want {
			t.Errorf("status %d, body %q; want 200 and %q", resp.StatusCode, body, want)
		}
	})
	t.Run("an old backup and a low disk", func(t *testing.T) {
		st := openStore(t)
		r := failingBackup(t, st)
		r.free = func(string) (uint64, bool, error) { return 1 << 20, true, nil }
		base := serveReady(t, st, r)
		resp, body := send(t, noRedirect(), http.MethodGet, base+"/readyz", "", nil)
		const want = `{"status":"not_ready"}` + "\n"
		if resp.StatusCode != http.StatusServiceUnavailable || string(body) != want {
			t.Errorf("status %d, body %q; want 503 and %q", resp.StatusCode, body, want)
		}
		// The anonymous body holds no check name or state, reason, path, size, time or version.
		for _, leak := range []string{"/", "2026", "MiB", "hours", ".db", "v9.9.9", "cairnbook-", "check", ui.CheckDatabase, ui.CheckBackup, ui.CheckDisk, ui.StateFail, ui.StateOK, ui.StateNotConfigured} {
			if strings.Contains(string(body), leak) {
				t.Errorf("the anonymous body holds %q: %s", leak, body)
			}
		}
	})
	t.Run("an unreadable database", func(t *testing.T) {
		st := openStore(t)
		r := newReadinessOver(t, st, "")
		base := serveReady(t, st, r)
		if err := st.Close(); err != nil {
			t.Fatal(err)
		}
		resp, body := send(t, noRedirect(), http.MethodGet, base+"/readyz", "", nil)
		const want = `{"status":"not_ready"}` + "\n"
		if resp.StatusCode != http.StatusServiceUnavailable || string(body) != want {
			t.Errorf("status %d, body %q; want 503 and %q", resp.StatusCode, body, want)
		}
	})
	t.Run("methods and healthz", func(t *testing.T) {
		st := openStore(t)
		base := serveReady(t, st, newReadinessOver(t, st, ""))
		resp, _ := send(t, noRedirect(), http.MethodPost, base+"/readyz", "", nil)
		if resp.StatusCode != http.StatusMethodNotAllowed || resp.Header.Get("Allow") != http.MethodGet {
			t.Errorf("POST /readyz: status %d, Allow %q; want 405 and GET", resp.StatusCode, resp.Header.Get("Allow"))
		}
		resp, body := send(t, noRedirect(), http.MethodGet, base+"/healthz", "", nil)
		if resp.StatusCode != http.StatusOK || string(body) != "{\"status\":\"ok\"}\n" {
			t.Errorf("/healthz: status %d, body %q; it must stay as it was", resp.StatusCode, body)
		}
	})
	t.Run("no readiness leaves the address unrouted", func(t *testing.T) {
		base := startServer(t, Handler(openStore(t), testLogger(io.Discard)), nil)
		resp, _ := send(t, noRedirect(), http.MethodGet, base+"/readyz", "", nil)
		if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusServiceUnavailable {
			t.Errorf("a handler with no readiness answered /readyz with %d", resp.StatusCode)
		}
	})
}

// TestReadyzStatusFollowsEachCheck: each check on its own drives the code of /readyz. A failed
// database, backup or disk gives 503; a passing, not_configured or unknown check gives 200. The body is
// the status word alone in every case.
func TestReadyzStatusFollowsEachCheck(t *testing.T) {
	old := readyNow.Add(-48 * time.Hour)
	cases := []struct {
		what  string
		setup func(t *testing.T, r *Readiness)
		code  int
		body  string
	}{
		{"all pass", func(*testing.T, *Readiness) {}, http.StatusOK, `{"status":"ready"}`},
		{"database fails", func(_ *testing.T, r *Readiness) {
			r.probeDB = func(context.Context) error { return errors.New("boom") }
		}, http.StatusServiceUnavailable, `{"status":"not_ready"}`},
		{"backup fails", func(t *testing.T, r *Readiness) {
			d := t.TempDir()
			copyAt(t, d, old, old)
			r.cfg.BackupDir = d
		}, http.StatusServiceUnavailable, `{"status":"not_ready"}`},
		{"backup not configured", func(*testing.T, *Readiness) {}, http.StatusOK, `{"status":"ready"}`},
		{"disk fails", func(_ *testing.T, r *Readiness) {
			r.free = func(string) (uint64, bool, error) { return 1 << 20, true, nil }
		}, http.StatusServiceUnavailable, `{"status":"not_ready"}`},
		{"disk unknown", func(_ *testing.T, r *Readiness) {
			r.free = func(string) (uint64, bool, error) { return 0, false, nil }
		}, http.StatusOK, `{"status":"ready"}`},
		{"disk not configured", func(_ *testing.T, r *Readiness) { r.cfg.DiskMinFree = 0 }, http.StatusOK, `{"status":"ready"}`},
	}
	for _, c := range cases {
		t.Run(c.what, func(t *testing.T) {
			r := newReadiness(t, "")
			c.setup(t, r)
			rec := httptest.NewRecorder()
			readyz(r)(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
			if got := strings.TrimSpace(rec.Body.String()); rec.Code != c.code || got != c.body {
				t.Errorf("status %d, body %q; want %d and %q", rec.Code, got, c.code, c.body)
			}
		})
	}
}

// TestSystemPageAndWarnings runs the Admin > System page and the dashboard warnings over a real
// listener: the page is an admin password session's alone (an operator, a viewer and a key session
// are refused), it shows the facts, and the dashboard shows one warning per failed check, with the
// reason for an admin and the title alone for anyone else, and none when every check passes.
func TestSystemPageAndWarnings(t *testing.T) {
	const adminCheck = "the newest backup copy"
	st := openStore(t)
	addPasswordUser(t, st, "boss", "admin", adminPW)
	addPasswordUser(t, st, "ana", "operator", adminPW)
	addPasswordUser(t, st, "vic", "viewer", adminPW)
	opKey := addKey(t, st, "ops", auth.ScopeOperator)

	r := failingBackup(t, st)
	r.free = func(string) (uint64, bool, error) { return 100 << 20, true, nil }
	base := serveReady(t, st, r)
	c := noRedirect()
	admin := signedIn(t, c, base, "boss", adminPW)
	op := signedIn(t, c, base, "ana", adminPW)
	view := signedIn(t, c, base, "vic", adminPW)
	keyResp, _ := keySignInBody(t, c, base, opKey, "")
	keySession := uiCookie(keyResp, "cairnbook_ui")
	if keySession == nil {
		t.Fatal("the operator key did not sign in")
	}

	resp, body := page(t, c, base, "/ui/admin/system", admin)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the System page for an admin: status %d: %s", resp.StatusCode, body)
	}
	for _, want := range []string{
		"cairnbook v9.9.9-test", "sqlite", "Database file", "WAL file", "Last backup", "(2 days 0 hours ago)", "Disk free", "100.0 MiB",
		"fails below 1.0 GiB", "database", "backup", "disk", adminCheck, "over the limit of 36 hours", "MiB are free, under the floor",
		`href="/ui/admin/system" aria-current="page"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the System page lacks %q", want)
		}
	}
	for name, cookie := range map[string]*http.Cookie{"operator": op, "viewer": view, "key session": keySession} {
		if resp, body := page(t, c, base, "/ui/admin/system", cookie); resp.StatusCode != http.StatusForbidden || strings.Contains(body, "sqlite") {
			t.Errorf("the System page for a %s: status %d; want 403 with no page", name, resp.StatusCode)
		}
	}
	if resp, _ := page(t, c, base, "/ui/admin/system", nil); resp.StatusCode != http.StatusSeeOther {
		t.Errorf("the System page with no session: status %d, want the 303 to sign-in", resp.StatusCode)
	}

	// The dashboard: two warnings for everyone, the reason and the link for the admin only.
	_, dash := page(t, c, base, "/ui/", admin)
	for _, want := range []string{"The last good backup is too old or missing.", "Disk space is low.", adminCheck, `href="/ui/admin/system"`} {
		if !strings.Contains(dash, want) {
			t.Errorf("the admin's dashboard lacks %q", want)
		}
	}
	if strings.Contains(dash, "The database could not be read.") {
		t.Error("the dashboard warns of an unreadable database that reads fine")
	}
	for name, cookie := range map[string]*http.Cookie{"operator": op, "viewer": view, "key session": keySession} {
		_, d := page(t, c, base, "/ui/", cookie)
		for _, want := range []string{"The last good backup is too old or missing.", "Disk space is low."} {
			if !strings.Contains(d, want) {
				t.Errorf("the dashboard of a %s lacks the warning %q", name, want)
			}
		}
		for _, leak := range []string{adminCheck, "MiB are free", "/ui/admin/system", "36 hours"} {
			if strings.Contains(d, leak) {
				t.Errorf("the dashboard of a %s shows %q, which is for an admin", name, leak)
			}
		}
	}
}

// TestDashboardHasNoWarningWhenAllPass: with every check passing, or a check that is not configured
// or unknown, the dashboard shows no warning.
func TestDashboardHasNoWarningWhenAllPass(t *testing.T) {
	st := openStore(t)
	addPasswordUser(t, st, "boss", "admin", adminPW)
	r := newReadinessOver(t, st, "")
	r.free = func(string) (uint64, bool, error) { return 0, false, nil } // unknown
	base := serveReady(t, st, r)
	c := noRedirect()
	admin := signedIn(t, c, base, "boss", adminPW)
	resp, dash := page(t, c, base, "/ui/", admin)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("dashboard: status %d", resp.StatusCode)
	}
	for _, absent := range []string{"The last good backup", "Disk space is low", "The database could not be read", `id="warnings"`} {
		if strings.Contains(dash, absent) {
			t.Errorf("the dashboard shows %q though no check failed", absent)
		}
	}
	// The System page still shows the not configured and unknown states, with no failure.
	_, sys := page(t, c, base, "/ui/admin/system", admin)
	for _, want := range []string{"not configured", "not_configured", "unknown"} {
		if !strings.Contains(sys, want) {
			t.Errorf("the System page lacks %q", want)
		}
	}
}

// TestDashboardWarnsOfAnUnreadableDatabase: a database check that fails is a warning of its own.
func TestDashboardWarnsOfAnUnreadableDatabase(t *testing.T) {
	st := openStore(t)
	addPasswordUser(t, st, "boss", "admin", adminPW)
	r := newReadinessOver(t, st, "")
	base := serveReady(t, st, r)
	c := noRedirect()
	admin := signedIn(t, c, base, "boss", adminPW)
	// Seed a failed snapshot into the cache: reading the dashboard itself needs the database.
	r.mu.Lock()
	r.snap = ui.HealthSnapshot{Taken: readyNow, Checks: []ui.HealthCheck{{Name: ui.CheckDatabase, State: ui.StateFail, Reason: "the database could not be read: disk I/O error"}}}
	r.at, r.have = readyNow, true
	r.mu.Unlock()
	r.now = func() time.Time { return readyNow }
	_, dash := page(t, c, base, "/ui/", admin)
	if !strings.Contains(dash, "The database could not be read.") || !strings.Contains(dash, "disk I/O error") {
		t.Errorf("the dashboard lacks the database warning with its reason")
	}
}
