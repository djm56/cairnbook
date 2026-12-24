package ui

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
)

// fakeHealth is the readiness source of these tests: it answers the snapshot a test sets and counts
// the calls.
type fakeHealth struct {
	snap  HealthSnapshot
	calls int
}

// Snapshot answers as set.
func (f *fakeHealth) Snapshot(context.Context) HealthSnapshot {
	f.calls++
	return f.snap
}

// healthyCheck, failedBackup and so on build the checks a test mixes.
func check(name, state, reason string) HealthCheck {
	return HealthCheck{Name: name, State: state, Reason: reason}
}

// healthHarness is the admin harness with a readiness source over a fake.
func healthHarness(t *testing.T, snap HealthSnapshot) (*harness, *fakeHealth) {
	t.Helper()
	hr, _ := adminHarness(t)
	fh := &fakeHealth{snap: snap}
	hr.cfg.Health = fh
	hr.h = New(hr.cfg)
	hr.u = newUI(hr.cfg)
	return hr, fh
}

// allGood is a snapshot with every check passing.
func allGood() HealthSnapshot {
	at := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	return HealthSnapshot{
		Version: "v1.2.3", Backend: "sqlite", Taken: at, DBSize: 3 << 20, WALSize: 512, HasWAL: true, SizeKnown: true,
		BackupConfigured: true, LastBackup: at.Add(-5 * time.Hour), BackupMaxAge: 36 * time.Hour,
		DiskFree: 20 << 30, DiskFreeKnown: true, DiskMinFree: 1 << 30,
		Checks: []HealthCheck{check(CheckDatabase, StateOK, ""), check(CheckBackup, StateOK, ""), check(CheckDisk, StateOK, "")},
	}
}

// TestSystemRouteNeedsHealthAndAnAdmin: the System page is routed only with a Health, and it is an
// admin password session's alone, in the order of the other admin pages: no session is the 303 to
// sign-in, a key session is 403 session_required, an operator or a viewer is 403 admin_only, and a
// forced-change session goes to the password page. The admin reads the snapshot and nothing else.
func TestSystemRouteNeedsHealthAndAnAdmin(t *testing.T) {
	bare, _ := adminHarness(t)
	bare.cfg.Health = nil
	bare.h = New(bare.cfg)
	bare.u = newUI(bare.cfg)
	c, _ := bare.userSession("boss", "admin", false)
	if rec := bare.do(http.MethodGet, pathAdminSystem, "", c, nil); rec.status() != http.StatusNotFound {
		t.Errorf("a UI with no Health answers the System page with %d, want 404", rec.status())
	}

	hr, fh := healthHarness(t, allGood())
	keyCookies := map[string]*http.Cookie{"operator key": hr.keySession(hr.opID), "viewer key": hr.keySession(hr.viewID)}
	admin := adminSession(hr)
	op, _ := hr.userSession("ops-user", "operator", false)
	view, _ := hr.userSession("view-user", "viewer", false)
	forced, _ := hr.userSession("forced", "admin", true)

	if rec := hr.do(http.MethodGet, pathAdminSystem, "", nil, nil); rec.status() != http.StatusSeeOther || rec.Header().Get("Location") != pathSignin {
		t.Errorf("no session: status %d, location %q; want 303 to sign-in", rec.status(), rec.Header().Get("Location"))
	}
	for name, ck := range keyCookies {
		if rec := hr.do(http.MethodGet, pathAdminSystem, "", ck, nil); rec.status() != http.StatusForbidden || !strings.Contains(rec.body.String(), msgSessionRequired) {
			t.Errorf("%s: status %d, want 403 session_required", name, rec.status())
		}
	}
	for name, ck := range map[string]*http.Cookie{"operator": op, "viewer": view} {
		if rec := hr.do(http.MethodGet, pathAdminSystem, "", ck, nil); rec.status() != http.StatusForbidden || !strings.Contains(rec.body.String(), msgAdminOnly) {
			t.Errorf("%s session: status %d, want 403 admin_only", name, rec.status())
		}
	}
	if rec := hr.do(http.MethodGet, pathAdminSystem, "", forced, nil); rec.status() != http.StatusSeeOther || rec.Header().Get("Location") != pathAccountPassword {
		t.Errorf("forced-change session: status %d, location %q; want 303 to the password page", rec.status(), rec.Header().Get("Location"))
	}
	if fh.calls != 0 {
		t.Fatalf("a refused request read the snapshot %d times", fh.calls)
	}
	rec := hr.do(http.MethodGet, pathAdminSystem, "", admin, nil)
	if rec.status() != http.StatusOK {
		t.Fatalf("an admin: status %d: %s", rec.status(), rec.body.String())
	}
	if rec := hr.do(http.MethodPost, pathAdminSystem, "", admin, nil); rec.status() != http.StatusMethodNotAllowed {
		t.Errorf("POST to the System page: status %d, want 405 (the page is read-only)", rec.status())
	}
	body := rec.body.String()
	for _, want := range []string{
		"cairnbook v1.2.3", "sqlite", "3.0 MiB", "512 bytes", "5 hours 0 minutes ago", "20.0 GiB", "fails below 1.0 GiB",
		`<span class="pill pill-on">ok</span>`, `href="/ui/admin/system" aria-current="page"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the System page lacks %q", want)
		}
	}
	if strings.Contains(body, "<form") {
		t.Error("the System page holds a form")
	}
}

// TestSystemPageStates: a backup that is not configured, a disk that is unknown, a failed check with
// its reason, and a database whose files could not be looked at.
func TestSystemPageStates(t *testing.T) {
	snap := allGood()
	snap.BackupConfigured, snap.LastBackup, snap.DiskFreeKnown, snap.SizeKnown = false, time.Time{}, false, false
	snap.Checks = []HealthCheck{
		check(CheckDatabase, StateFail, "the database could not be read: <b>locked</b>"),
		check(CheckBackup, StateNotConfigured, ""), check(CheckDisk, StateUnknown, "free space is not read on this system"),
	}
	hr, _ := healthHarness(t, snap)
	body := hr.do(http.MethodGet, pathAdminSystem, "", adminSession(hr), nil).body.String()
	for _, want := range []string{"not configured", `pill-blocked">fail`, `pill-off">not_configured`, `pill-off">unknown`, "free space is not read on this system", "&lt;b&gt;locked&lt;/b&gt;"} {
		if !strings.Contains(body, want) {
			t.Errorf("the System page lacks %q", want)
		}
	}
	if strings.Contains(body, "<b>locked</b>") {
		t.Error("a reason was written unescaped")
	}
	snap.BackupConfigured = true
	hr2, _ := healthHarness(t, snap)
	if body := hr2.do(http.MethodGet, pathAdminSystem, "", adminSession(hr2), nil).body.String(); !strings.Contains(body, "none found") {
		t.Error("a configured backup folder with no copy does not say none was found")
	}
}

// TestDashboardWarnings: one warning for each failed check, with the reason and a link to the System
// page for an admin and the title alone for an operator, a viewer and a key session; no warning when
// every check passes or a check is not configured or unknown; and none when the UI has no Health.
func TestDashboardWarnings(t *testing.T) {
	failed := allGood()
	failed.Checks = []HealthCheck{
		check(CheckDatabase, StateOK, ""),
		check(CheckBackup, StateFail, "the newest backup copy, cairnbook-20261221T000000Z.db, is old"),
		check(CheckDisk, StateFail, "12 MiB are free, under the floor of 1024 MiB"),
	}
	hr, _ := healthHarness(t, failed)
	titles := []string{"The last good backup is too old or missing.", "Disk space is low."}
	reasons := []string{"cairnbook-20261221T000000Z.db", "12 MiB are free"}

	admin := adminSession(hr)
	op, _ := hr.userSession("ops-user", "operator", false)
	view, _ := hr.userSession("view-user", "viewer", false)
	d := hr.do(http.MethodGet, pathRoot, "", admin, nil).body.String()
	for _, want := range append(append([]string{`href="/ui/admin/system"`}, titles...), reasons...) {
		if !strings.Contains(d, want) {
			t.Errorf("the admin's dashboard lacks %q", want)
		}
	}
	if strings.Contains(d, "The database could not be read.") {
		t.Error("a passing check drew a warning")
	}
	if n := strings.Count(d, `class="card blocked" role="note"`); n != 2 {
		t.Errorf("the dashboard draws %d warnings, want 2", n)
	}
	for name, ck := range map[string]*http.Cookie{"operator": op, "viewer": view, "key session": hr.keySession(hr.opID)} {
		d := hr.do(http.MethodGet, pathRoot, "", ck, nil).body.String()
		for _, want := range titles {
			if !strings.Contains(d, want) {
				t.Errorf("the dashboard of a %s lacks %q", name, want)
			}
		}
		for _, leak := range append(reasons, "/ui/admin/system", "MiB") {
			if strings.Contains(d, leak) {
				t.Errorf("the dashboard of a %s shows %q", name, leak)
			}
		}
	}

	quiet := allGood()
	quiet.Checks = []HealthCheck{check(CheckDatabase, StateOK, ""), check(CheckBackup, StateNotConfigured, ""), check(CheckDisk, StateUnknown, "unknown here")}
	hq, _ := healthHarness(t, quiet)
	if d := hq.do(http.MethodGet, pathRoot, "", adminSession(hq), nil).body.String(); strings.Contains(d, `id="warnings"`) || strings.Contains(d, "unknown here") {
		t.Error("a snapshot with no failed check drew a warning")
	}
	none, _ := adminHarness(t)
	none.cfg.Health = nil
	none.h = New(none.cfg)
	none.u = newUI(none.cfg)
	if d := none.do(http.MethodGet, pathRoot, "", adminSession(none), nil).body.String(); strings.Contains(d, `id="warnings"`) {
		t.Error("a UI with no Health drew a warning")
	}
}

// TestByteSizeAndAge checks the two small formatters.
func TestByteSizeAndAge(t *testing.T) {
	for in, want := range map[uint64]string{0: "0 bytes", 1023: "1023 bytes", 1024: "1.0 KiB", 1536: "1.5 KiB", 3 << 20: "3.0 MiB", 1 << 30: "1.0 GiB", 5 << 40: "5.0 TiB"} {
		if got := byteSize(in); got != want {
			t.Errorf("byteSize(%d) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[time.Duration]string{
		-time.Hour: "just now", 30 * time.Second: "just now", 5 * time.Minute: "5 minutes ago", 90 * time.Minute: "1 hour 30 minutes ago",
		49 * time.Hour: "2 days 1 hour ago", 61 * time.Minute: "1 hour 1 minute ago", 24 * time.Hour: "1 day 0 hours ago",
	} {
		if got := ageOf(in); got != want {
			t.Errorf("ageOf(%v) = %q, want %q", in, got, want)
		}
	}
}
