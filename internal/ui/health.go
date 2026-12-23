package ui

import (
	"context"
	"fmt"
	"net/http"
	"time"
)

// The readiness warnings of the dashboard and the Admin > System page (DESIGN §10.1, M6.7 items 4
// and 5). The UI imports no store and no server, so the checks themselves are the server's: it
// passes a Health, and the UI only draws what the snapshot says.

// The names of the readiness checks, as a snapshot carries them and as /readyz names them.
const (
	CheckDatabase = "database"
	CheckBackup   = "backup"
	CheckDisk     = "disk"
)

// The states a readiness check can be in. Only CheckFail fails readiness and draws a warning.
const (
	StateOK            = "ok"
	StateFail          = "fail"
	StateNotConfigured = "not_configured"
	StateUnknown       = "unknown"
)

// HealthCheck is the result of one readiness check. Reason says why a check is not "ok", in words
// for an admin; it is "" for an "ok" check. A reason may name a file or a folder, so only an admin's
// page shows it.
type HealthCheck struct {
	Name   string
	State  string
	Reason string
}

// HealthSnapshot is what the server knows about its own health at one moment (it may be up to a
// short cache time old). Checks holds one entry per check, in a fixed order. The sizes and times
// are for the Admin > System page and never reach the dashboard's warnings of a non-admin.
type HealthSnapshot struct {
	Checks []HealthCheck
	// Version is the build's version string, as cairnbook version prints it after the name. Backend
	// is the storage backend, which is server configuration ("sqlite"), never a switch.
	Version string
	Backend string
	// DBSize is the size of the database file and WALSize that of its -wal, in bytes. HasWAL says
	// whether a -wal exists. SizeKnown is false when the files could not be looked at.
	DBSize    int64
	WALSize   int64
	HasWAL    bool
	SizeKnown bool
	// BackupConfigured says --backup-dir was given. LastBackup is the modification time of the newest
	// matching copy, and the zero time when none was found.
	BackupConfigured bool
	LastBackup       time.Time
	BackupMaxAge     time.Duration
	// DiskFree is the free space on the file system of the database, in bytes, and DiskFreeKnown says
	// whether it could be read (it cannot be off Unix). DiskMinFree is the floor under which the disk
	// check fails.
	DiskFree      uint64
	DiskFreeKnown bool
	DiskMinFree   uint64
	// Taken is when the checks ran.
	Taken time.Time
}

// Health is the server's readiness source. Snapshot answers from a cache, so a page costs no more
// than a lookup however often it is loaded.
type Health interface {
	Snapshot(ctx context.Context) HealthSnapshot
}

// warningTitles are the fixed titles of the dashboard's warnings, one for each check. A non-admin
// sees the title and nothing else, so no title holds a path, a size or a time.
var warningTitles = map[string]string{
	CheckDatabase: "The database could not be read.",
	CheckBackup:   "The last good backup is too old or missing.",
	CheckDisk:     "Disk space is low.",
}

// healthWarning is one warning of the dashboard. Reason is set for an admin only.
type healthWarning struct {
	Title  string
	Reason string
}

// warningsFor returns one warning for each failed check of snap. The reason is kept only when
// admin is true.
func warningsFor(snap HealthSnapshot, admin bool) []healthWarning {
	var out []healthWarning
	for _, c := range snap.Checks {
		if c.State != StateFail {
			continue
		}
		title, ok := warningTitles[c.Name]
		if !ok {
			title = "A server check failed."
		}
		w := healthWarning{Title: title}
		if admin {
			w.Reason = c.Reason
		}
		out = append(out, w)
	}
	return out
}

// pathAdminSystem is the Admin > System page.
const pathAdminSystem = "/ui/admin/system"

// systemRoutes is the route of the System page: GET /ui/admin/system, an admin password session's
// alone, and present only when the server has a Health (the admin routes are present only with Admin,
// and the caller adds this inside that case). It is built here, not written in the route table of
// ui.go, because the server's admin-route test reads that table's source for every /ui/admin route
// and walks each over a server that has no readiness checks; this route has its own tests
// (health_test.go, and the server's readiness_test.go).
func (u *ui) systemRoutes() []route {
	if u.cfg.Health == nil {
		return nil
	}
	return []route{{http.MethodGet, pathAdminSystem, u.adminPage(u.adminSystem)}}
}

// checkRow is one readiness check as the System page shows it.
type checkRow struct {
	Name   string
	State  string
	Reason string
}

// adminSystemPage is the data of GET /ui/admin/system. Every field is text, so the template holds
// no logic about sizes or times.
type adminSystemPage struct {
	Version    string
	Backend    string
	DBSize     string
	WALSize    string
	LastBackup string
	BackupAge  string
	DiskFree   string
	DiskMin    string
	Checks     []checkRow
	Taken      string
}

// adminSystem is GET /ui/admin/system: the version, the backend, the sizes of the database and its
// WAL, the last backup, the free disk space, and each readiness check with its reason. It reads the
// server's snapshot and changes nothing.
func (u *ui) adminSystem(w http.ResponseWriter, r *http.Request, s signedIn) {
	snap := u.cfg.Health.Snapshot(r.Context())
	page := adminSystemPage{
		Version: "cairnbook " + snap.Version, Backend: snap.Backend,
		DBSize: "unknown", WALSize: "unknown", LastBackup: "not configured", BackupAge: "",
		DiskFree: "unknown", DiskMin: byteSize(snap.DiskMinFree), Taken: stampSeconds(snap.Taken),
	}
	if snap.SizeKnown {
		page.DBSize = byteSize(uint64(max(snap.DBSize, 0)))
		page.WALSize = "none"
		if snap.HasWAL {
			page.WALSize = byteSize(uint64(max(snap.WALSize, 0)))
		}
	}
	if snap.BackupConfigured {
		page.LastBackup = "none found"
		if !snap.LastBackup.IsZero() {
			page.LastBackup = stamp(snap.LastBackup)
			page.BackupAge = ageOf(snap.Taken.Sub(snap.LastBackup))
		}
	}
	if snap.DiskFreeKnown {
		page.DiskFree = byteSize(snap.DiskFree)
	}
	for _, c := range snap.Checks {
		page.Checks = append(page.Checks, checkRow{Name: c.Name, State: c.State, Reason: c.Reason})
	}
	u.render(w, http.StatusOK, "admin_system", view{Title: "System", Nav: u.navFor(readerCtx(r, s, ""), s), Page: page})
}

// byteSize writes n bytes in binary units, with one decimal above a kilobyte: "512 bytes",
// "1.5 MiB". The exact byte count is not shown, so the page stays readable.
func byteSize(n uint64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d bytes", n)
	}
	value, suffix := float64(n), ""
	for _, s := range []string{"KiB", "MiB", "GiB", "TiB", "PiB"} {
		value /= unit
		suffix = s
		if value < unit {
			break
		}
	}
	return fmt.Sprintf("%.1f %s", value, suffix)
}

// ageOf writes how long ago something was, in whole hours and minutes below a day and in days and
// hours above it. A negative age (a copy dated in the future, from a clock that is off) reads as
// "just now".
func ageOf(d time.Duration) string {
	if d < time.Minute {
		return "just now"
	}
	hours := int(d.Hours())
	switch {
	case hours >= 24:
		return fmt.Sprintf("%d days %d hours ago", hours/24, hours%24)
	case hours >= 1:
		return fmt.Sprintf("%d hours %d minutes ago", hours, int(d.Minutes())%60)
	}
	return fmt.Sprintf("%d minutes ago", int(d.Minutes()))
}
