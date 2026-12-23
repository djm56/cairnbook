package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// backupStamp is the UTC time in a backup copy's name, the form the DEPLOY cron line makes with
// date -u +%Y%m%dT%H%M%SZ: 20261031T023000Z. It is the same layout as preRestoreStamp.
const backupStamp = "20060102T150405Z"

const (
	copyNamePrefix = "cairnbook-"
	copyNameSuffix = ".db"
)

// PruneOptions is what cairnbook backup prune starts with. Dir is the folder that holds the copies.
// KeepDaily, KeepWeekly and KeepMonthly are how many of the most recent UTC days, ISO weeks and
// months that have a copy keep their newest copy; each is 0 or more, and not all three may be 0.
// Without Apply nothing is deleted.
type PruneOptions struct {
	Dir         string
	KeepDaily   int
	KeepWeekly  int
	KeepMonthly int
	Apply       bool
}

// PruneEntry is one backup copy and what the policy says about it. Entries come newest first.
// Reason is why a copy is kept ("newest", "daily", "weekly", "monthly", joined by commas) or, for
// a copy to delete, that no rule keeps it. Outcome is empty in a dry run, "deleted" after a
// delete, and "left alone: ..." for a copy that changed after it was listed.
type PruneEntry struct {
	Name    string
	Stamp   time.Time
	Keep    bool
	Reason  string
	Outcome string
}

// PruneReport is what Prune found. Skipped counts the entries of the folder that are not backup
// copies by name or kind, which are never touched. Deleted counts the files removed.
type PruneReport struct {
	Entries []PruneEntry
	Skipped int
	Deleted int
}

// beforePruneDelete runs with the path of a copy about to be deleted, before the fresh Lstat that
// guards the delete. It does nothing. A test replaces it to swap the copy for a link at that
// moment, so the guard can be shown to leave it alone, and puts it back when it ends.
var beforePruneDelete = func(path string) {}

// beforePruneVerify runs with the path of the newest copy just before the folder and the copy are
// compared with what Prune listed and the copy is opened. It does nothing. A test replaces it to swap
// the folder for another at that moment, so the check can be shown to refuse it.
var beforePruneVerify = func(path string) {}

// ParseCopyName reads the time out of a backup copy's name. It accepts only
// cairnbook-YYYYMMDDTHHMMSSZ.db with a real UTC date and time, and reports false for any other
// name: pre-upgrade copies, -wal and -shm files and a name with an impossible date included.
func ParseCopyName(name string) (time.Time, bool) {
	if !strings.HasPrefix(name, copyNamePrefix) || !strings.HasSuffix(name, copyNameSuffix) {
		return time.Time{}, false
	}
	stamp := strings.TrimSuffix(strings.TrimPrefix(name, copyNamePrefix), copyNameSuffix)
	t, err := time.Parse(backupStamp, stamp)
	// The round trip refuses a stamp the parser read loosely.
	if err != nil || t.Format(backupStamp) != stamp {
		return time.Time{}, false
	}
	return t.UTC(), true
}

// Prune applies the keep policy to the backup copies in o.Dir and, with o.Apply, deletes the
// copies it does not keep. The policy is grandfather-father-son: it keeps the union of the newest
// copy of each of the KeepDaily most recent UTC days that have copies, of each of the KeepWeekly
// most recent ISO weeks that have copies, and of each of the KeepMonthly most recent months that
// have copies. The newest copy is always kept.
//
// Only a regular file named exactly as ParseCopyName reads is a copy. The time comes from the name,
// never from the file's modification time. A symbolic link, a directory (the .cairnbook-backup-*
// staging directories included) and any other name is counted in Skipped and never touched.
//
// Before any delete, in a dry run too:
//   - the folder, as opened through the root, must belong to the user running the command and must
//     not be writable by group or others, since a delete by name in a folder others can write to can
//     be redirected (see docs/DEPLOY.md, Backup);
//   - the newest copy must open as a Cairnbook database and pass PRAGMA integrity_check. The copy
//     is opened read-only and immutable, so the check writes nothing beside it, and it is bound to
//     the opened folder (see verifyNewest). If it fails, nothing is deleted and the error names the
//     file.
//
// Each delete is made through a root bound to the folder, after a fresh Lstat: a copy that is no
// longer the regular file listed is left alone. A delete that fails does not stop the others; the
// error returned then joins every failure, and the report still says what was done.
func Prune(ctx context.Context, o PruneOptions) (PruneReport, error) {
	var rep PruneReport
	if o.KeepDaily < 0 || o.KeepWeekly < 0 || o.KeepMonthly < 0 {
		return rep, errors.New("the keep counts must be 0 or more")
	}
	if o.KeepDaily == 0 && o.KeepWeekly == 0 && o.KeepMonthly == 0 {
		return rep, errors.New("all three keep counts are 0, which would delete every copy: keep at least one day, week or month")
	}
	if o.Dir == "" {
		return rep, errors.New("needs a backup folder: cairnbook backup prune <dir>")
	}
	// The folder is opened once, and every later look at it goes through that open root: the owner
	// and mode check, the listing, each Lstat and each delete. A separate os.Stat of the path could
	// be about a different folder than the one that is then opened.
	root, err := os.OpenRoot(o.Dir)
	if err != nil {
		if fi, serr := os.Stat(o.Dir); serr == nil && !fi.IsDir() {
			return rep, fmt.Errorf("%s is not a folder", o.Dir)
		}
		return rep, fmt.Errorf("the backup folder %s: %w", o.Dir, err)
	}
	defer root.Close()
	di, err := root.Stat(".")
	if err != nil {
		return rep, fmt.Errorf("the backup folder %s: %w", o.Dir, err)
	}
	if err := checkPruneDirSafe(o.Dir, di); err != nil {
		return rep, err
	}

	infos := map[string]os.FileInfo{}
	dir, err := root.Open(".")
	if err != nil {
		return rep, fmt.Errorf("read the backup folder %s: %w", o.Dir, err)
	}
	names, err := dir.Readdirnames(-1)
	cerr := dir.Close()
	if err != nil || cerr != nil {
		return rep, fmt.Errorf("read the backup folder %s: %w", o.Dir, errors.Join(err, cerr))
	}
	for _, name := range names {
		stamp, ok := ParseCopyName(name)
		if !ok {
			rep.Skipped++
			continue
		}
		fi, err := root.Lstat(name)
		if err != nil || !fi.Mode().IsRegular() {
			// A link, a directory or anything else that carries a copy's name is not a copy.
			rep.Skipped++
			continue
		}
		infos[name] = fi
		rep.Entries = append(rep.Entries, PruneEntry{Name: name, Stamp: stamp})
	}
	if len(rep.Entries) == 0 {
		return rep, nil
	}
	// Newest first. The name breaks a tie, so the order is the same on every run.
	sort.Slice(rep.Entries, func(i, j int) bool {
		a, b := rep.Entries[i], rep.Entries[j]
		if !a.Stamp.Equal(b.Stamp) {
			return a.Stamp.After(b.Stamp)
		}
		return a.Name > b.Name
	})
	applyKeepPolicy(rep.Entries, o)

	// The newest copy is the one the others are deleted on the strength of, so it is opened and
	// checked first. It is the only one checked: a restore uses the newest.
	if err := verifyNewest(ctx, o.Dir, rep.Entries[0].Name, di, infos[rep.Entries[0].Name]); err != nil {
		// The plan is not returned: it would list copies to delete on the strength of a copy that is not good.
		return PruneReport{Skipped: rep.Skipped}, fmt.Errorf("%w; nothing was deleted: the newest copy is not good, so no older copy is removed", err)
	}
	if !o.Apply {
		return rep, nil
	}

	var errs []error
	for i := range rep.Entries {
		e := &rep.Entries[i]
		if e.Keep {
			continue
		}
		beforePruneDelete(filepath.Join(o.Dir, e.Name))
		// A fresh look just before the delete: the name must still be the regular file listed.
		now, err := root.Lstat(e.Name)
		if err != nil || !now.Mode().IsRegular() || !os.SameFile(now, infos[e.Name]) {
			e.Outcome = "left alone: it changed after it was listed"
			continue
		}
		if err := root.Remove(e.Name); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				e.Outcome = "left alone: it was already gone"
				continue
			}
			errs = append(errs, fmt.Errorf("delete %s: %w", filepath.Join(o.Dir, e.Name), err))
			e.Outcome = "not deleted: " + err.Error()
			continue
		}
		e.Outcome = "deleted"
		rep.Deleted++
	}
	return rep, errors.Join(errs...)
}

// verifyNewest opens the newest copy, name in dir, and checks it: it must open as a Cairnbook
// database and pass PRAGMA integrity_check. dirInfo and fileInfo are what Prune saw through its open
// root for the folder and for the copy.
//
// The SQLite driver opens a file by path, not through a root or a file descriptor, so the check
// cannot be bound to the root directly. Instead the path is resolved once (symbolic links
// followed), and before and after the open the folder and the copy at that path are compared with
// dirInfo and fileInfo by os.SameFile. A folder or copy that was swapped in between is refused, so
// the file that was checked is the one in the folder that is pruned. The open is read-only and
// immutable (store.OpenExistingReadOnly): it writes nothing beside the copy.
func verifyNewest(ctx context.Context, dir, name string, dirInfo, fileInfo os.FileInfo) error {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("the backup folder %s: %w", dir, err)
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return fmt.Errorf("the backup folder %s: %w", dir, err)
	}
	path := filepath.Join(resolved, name)
	beforePruneVerify(path)
	if err := sameAsListed(dir, resolved, path, dirInfo, fileInfo); err != nil {
		return err
	}
	if _, err := verifyReadOnly(ctx, path); err != nil {
		return err
	}
	return sameAsListed(dir, resolved, path, dirInfo, fileInfo)
}

// sameAsListed reports an error unless the folder at resolved is the folder Prune opened (dirInfo)
// and the file at path is the regular file it listed (fileInfo).
func sameAsListed(dir, resolved, path string, dirInfo, fileInfo os.FileInfo) error {
	di, err := os.Stat(resolved)
	if err != nil || !os.SameFile(di, dirInfo) {
		return fmt.Errorf("the backup folder %s changed while the newest copy was being checked", dir)
	}
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() || !os.SameFile(fi, fileInfo) {
		return fmt.Errorf("the newest copy %s changed while it was being checked", path)
	}
	return nil
}

// applyKeepPolicy marks which of entries, newest first, are kept and why. A period is a UTC day,
// an ISO week or a calendar month; for each rule the newest copy of each of the n most recent
// periods that have a copy is kept, and the periods count only when they have a copy.
func applyKeepPolicy(entries []PruneEntry, o PruneOptions) {
	entries[0].Keep = true
	entries[0].Reason = "newest"
	rules := []struct {
		label string
		n     int
		key   func(time.Time) string
	}{
		{"daily", o.KeepDaily, func(t time.Time) string { return t.Format("2006-01-02") }},
		{"weekly", o.KeepWeekly, func(t time.Time) string {
			y, w := t.ISOWeek()
			return fmt.Sprintf("%04d-W%02d", y, w)
		}},
		{"monthly", o.KeepMonthly, func(t time.Time) string { return t.Format("2006-01") }},
	}
	for _, r := range rules {
		seen := map[string]bool{}
		for i := range entries {
			k := r.key(entries[i].Stamp)
			if seen[k] {
				continue
			}
			if len(seen) >= r.n {
				break
			}
			seen[k] = true
			e := &entries[i]
			if e.Keep {
				e.Reason += ", " + r.label
			} else {
				e.Keep = true
				e.Reason = r.label
			}
		}
	}
	for i := range entries {
		if !entries[i].Keep {
			entries[i].Reason = "no rule keeps it"
		}
	}
}
