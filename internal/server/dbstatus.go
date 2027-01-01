package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/djm56/cairnbook/internal/store"
)

// statusTimeColumns names, for each ordinary table of the schema, the column that holds the time the
// row was created, which cairnbook db status reads the oldest row from. A table whose value is ""
// has no creation-time column: its rows carry no creation time (a position in a list, a nullable
// "started" or "ratified" time, or only an update time), and a column that is set later is not
// a creation time. Where a table has two times, the one the server writes when the row is made is
// used: token_usage's recorded_at is the server's time, and occurred_at is the harness's own.
//
// Every ordinary table must have an entry, "" included: TestStatusTimeColumnsCoverEveryTable fails when
// a migration adds a table that is missing here, so a new table is never shown with no oldest row by
// accident.
var statusTimeColumns = map[string]string{
	"account_events":            "occurred_at",
	"addon_secrets":             "", // a row is replaced on each set: no creation time is kept
	"addons":                    "", // only updated_at, which moves on every change
	"api_keys":                  "created_at",
	"directive_proposals":       "created_at",
	"directive_reaffirmations":  "reaffirmed_at",
	"directive_recommendations": "created_at",
	"directive_review_failures": "", // a row is replaced on each new failure: no creation time is kept
	"directives":                "",
	"events":                    "occurred_at",
	"job_runs":                  "started_at",
	"jobs":                      "", // a schedule, updated on every run: no creation time is kept
	"learning_decisions":        "decided_at",
	"learning_recommendations":  "created_at",
	"learnings":                 "created_at",
	"model_prices":              "set_at",
	"notes":                     "",
	"projects":                  "created_at",
	"review_failures":           "", // a row is replaced on each new failure: no creation time is kept
	"review_inputs":             "", // a row is replaced on each new suggestion: no creation time is kept
	"review_spend":              "", // one row for each UTC day, keyed by the day and not by a time
	"reviews":                   "created_at",
	"schema_migrations":         "applied_at",
	"sessions":                  "started_at",
	"steps":                     "",
	"task_criteria":             "",
	"task_files":                "",
	"task_lessons":              "",
	"task_mistakes":             "",
	"task_price_locks":          "locked_at",
	"tasks":                     "opened_at",
	"token_usage":               "recorded_at",
	"ui_sessions":               "created_at",
	"users":                     "created_at",
}

// afterStatusRead runs with the database path once the tables have been read, before the check that
// no -wal or -shm appeared during the run. It does nothing. A test replaces it to create a -wal at
// that moment, so the check can be shown to refuse the run, and puts it back when it ends. A test that
// replaces it must not run in parallel with another test that calls DBStatus.
var afterStatusRead = func(path string) {}

// DBStatusReport is what DBStatus found. Mode is how the database was read: statusModeFile or
// statusModeWAL. WALSize is the size of the -wal as the run found it, and HasWAL says whether there
// was one.
type DBStatusReport struct {
	Path     string
	FileSize int64
	HasWAL   bool
	WALSize  int64
	Mode     string
	store.DBSnapshot
}

// The two ways DBStatus reads a database, named in the report.
const (
	statusModeFile = "the file alone (no -wal or -shm beside it)"
	statusModeWAL  = "through the WAL (a -wal or -shm exists beside it)"
)

// DBStatus reads the database at db and reports its size, its WAL, its pages, its schema version and,
// for every ordinary table, the row count and the oldest row. It writes nothing: no row, no
// checkpoint, no vacuum, no PRAGMA that writes. It is the command cairnbook db status, and it is meant to
// be run against the live database while serve is running in WAL mode.
//
// How the file is opened depends on what sits beside it, looked at with Lstat before the open:
//   - Neither a -wal nor a -shm: no server has it open and no commit can be held outside the file. It is
//     opened read-only and immutable (store.OpenExistingReadOnly), which takes no locks and makes SQLite
//     create nothing, where an ordinary read-only open of a WAL database creates an empty -wal and a
//     -shm and leaves them behind. Because the immutable open ignores locks, a server that starts
//     during the run could change the file under it, so the two names are looked at again after the
//     read. If either now exists, the results are discarded and the run is refused: it must be run again.
//   - Either exists: it is opened read-only without immutable (store.OpenExistingLive), which reads
//     through the -wal and so sees commits not yet checkpointed. Immutable is never used here, since a
//     -wal may hold commits.
//
// The file must belong to the user running the command (checkStatusOwner), so a run as another user
// cannot create a -wal or -shm the server could not then open. A missing file, a file that is not a
// Cairnbook database, and one at a newer schema than this build are refused with an error that names
// the path.
//
// A symbolic link is refused at --db and at the -wal and -shm names, as restore refuses them. SQLite
// resolves a link in the last element of the path before it names the -wal and -shm, so a server's
// files sit beside the link's target, and looking beside the link would find none and wrongly pick the
// immutable open on a live database. A link in a parent folder is harmless: it leads to the same
// folder for the name Lstat sees and the name SQLite builds (TestDBStatusThroughALinkedFolder).
//
// A file with more than one hard link is refused on Unix, for the same reason: a second name for a live
// database has no -wal or -shm beside it, and SQLite only logs a warning for such a file.
//
// After the read the database is looked at again, by name (recheckStatusFile). It must be the same
// file (os.SameFile) that was checked and opened, still owned by the running user, and still have one
// hard link, on both paths. On the immutable path it must also not look written (fileWritten) and no
// -wal or -shm may have appeared, since nothing else may write it: a short-lived command that opened it,
// wrote, and on closing checkpointed and removed the -wal and -shm would leave no -wal or -shm to find,
// but would have changed the file. On the WAL path a changed size or time is a checkpoint by the live
// server and is not refused. These checks run when the open or the read failed too: a read that
// failed because the file was written during it is reported as changed, to run again, and the read
// error is kept as detail.
//
// What stays open:
//   - The owner check and the open are both by name, and SQLite opens the path afresh by name, not
//     through a descriptor this function holds. A file swapped in between the check and the open is
//     opened before its owner is known. The look after the read refuses a swap that is still in place,
//     so it narrows the gap and cannot close it.
//   - "Looks written" is a comparison of size, modification time and, on Unix, change time (which every
//     write moves and utimes cannot set back). It is limited by the resolution of the file system's
//     timestamps: a write in the same tick as the last earlier one (about 1 to 10 ms on Linux, 1 s on
//     some file systems) or a stale attribute cache on a network file system can leave all three as
//     they were. Off Unix there is no change time. It is a check, not a proof.
func DBStatus(ctx context.Context, db string) (DBStatusReport, error) {
	var rep DBStatusReport
	if err := checkDBPath(db); err != nil {
		return rep, err
	}
	// Lstat, not Stat: a link is refused below and never followed.
	fi, err := os.Lstat(db)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return rep, fmt.Errorf("no database at %s: db status reads a database that exists", db)
		}
		return rep, fmt.Errorf("the database %s: %w", db, err)
	}
	if fi.Mode()&fs.ModeSymlink != 0 {
		return rep, errLinked(db)
	}
	if !fi.Mode().IsRegular() {
		return rep, fmt.Errorf("%s is not a regular file", db)
	}
	if err := checkStatusOwner(db, fi); err != nil {
		return rep, err
	}
	if err := checkStatusLinks(db, fi); err != nil {
		return rep, err
	}
	rep.Path, rep.FileSize = db, fi.Size()

	// Sizes and presence are taken before the open, as the run found them: an open of a WAL database
	// may create the files.
	walInfo, hasWAL, err := lstatIfExists(db + "-wal")
	if err != nil {
		return DBStatusReport{}, err
	}
	shmInfo, hasSHM, err := lstatIfExists(db + "-shm")
	if err != nil {
		return DBStatusReport{}, err
	}
	for _, l := range []struct {
		fi  os.FileInfo
		has bool
		sfx string
	}{{walInfo, hasWAL, "-wal"}, {shmInfo, hasSHM, "-shm"}} {
		if l.has && l.fi.Mode()&fs.ModeSymlink != 0 {
			return DBStatusReport{}, errLinked(db + l.sfx)
		}
	}
	if hasWAL {
		rep.HasWAL, rep.WALSize = true, walInfo.Size()
	}

	open, mode := store.OpenExistingReadOnly, statusModeFile
	if hasWAL || hasSHM {
		open, mode = store.OpenExistingLive, statusModeWAL
	}
	rep.Mode = mode
	// The open and the read are one step as far as the checks below go: a failure of either is held
	// in readErr and is reported only once the checks have passed. A file that is written while it is
	// read without locks can give a torn page, and SQLite then says the database is malformed. That is a
	// reason to run again, not a reason to restore a backup.
	var snap store.DBSnapshot
	var readErr error
	st, err := open(db)
	if err != nil {
		readErr = err
	} else {
		snap, err = st.Snapshot(ctx, statusTimeColumns)
		if err != nil {
			err = fmt.Errorf("read %s: %w", db, err)
		}
		if cerr := st.Close(); err == nil {
			err = cerr
		}
		readErr = err
	}
	afterStatusRead(db)
	if err := recheckStatusFile(db, fi, mode); err != nil {
		if readErr != nil {
			err = fmt.Errorf("%w (the read had failed first, with: %v)", err, readErr)
		}
		return DBStatusReport{}, err
	}
	if readErr != nil {
		return DBStatusReport{}, readErr
	}
	rep.DBSnapshot = snap
	return rep, nil
}

// recheckStatusFile looks at the database again after the read, by name, and returns an error that says
// to run it again when anything shows the read cannot be trusted. before is the FileInfo from the look
// before the open. It checks, in this order, on both paths: that the name is still the same regular
// file, not a link; that its owner is still the running user; and that it has still only one hard link.
// On the immutable path (mode is statusModeFile) it also checks that the file was not written
// (fileWritten) and that no -wal or -shm has appeared. On the WAL path a changed size or time is a
// checkpoint by the live server and is not an error.
func recheckStatusFile(db string, before os.FileInfo, mode string) error {
	now, err := os.Lstat(db)
	if err != nil || now.Mode()&fs.ModeSymlink != 0 || !os.SameFile(before, now) {
		return fmt.Errorf("the database %s was replaced during the run: run it again", db)
	}
	if err := checkStatusOwner(db, now); err != nil {
		return fmt.Errorf("the database %s was replaced during the run and is no longer owned by you: %w", db, err)
	}
	if err := checkStatusLinks(db, now); err != nil {
		return fmt.Errorf("the database changed during the run: %w: run it again", err)
	}
	if mode != statusModeFile {
		return nil
	}
	if fileWritten(before, now) {
		return fmt.Errorf("the database changed during the run (%s was written, so something opened it): run it again", db)
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, exists, err := lstatIfExists(db + suffix); err != nil {
			return err
		} else if exists {
			return fmt.Errorf("the database changed during the run (%s%s appeared, so a server has started): run it again", db, suffix)
		}
	}
	return nil
}

// errLinked is the refusal for a symbolic link at the database name or at its -wal or -shm name.
func errLinked(name string) error {
	return fmt.Errorf("%s is a symbolic link: point --db at the database file itself", name)
}

// lstatIfExists returns the Lstat of path and true, or false and no error when it does not exist.
func lstatIfExists(path string) (os.FileInfo, bool, error) {
	fi, err := os.Lstat(path)
	if err == nil {
		return fi, true, nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	return nil, false, fmt.Errorf("look at %s: %w", path, err)
}

// WriteText writes the report as plain aligned text: the file facts, then one line for each ordinary
// table with its row count and oldest row ("—" when it has none), then a line naming the tables left out.
func (r DBStatusReport) WriteText(w io.Writer) error {
	wal := "none"
	if r.HasWAL {
		wal = fmt.Sprintf("%d bytes", r.WALSize)
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintf(tw, "Database:\t%s\n", r.Path)
	fmt.Fprintf(tw, "File size:\t%d bytes\n", r.FileSize)
	fmt.Fprintf(tw, "WAL size:\t%s\n", wal)
	fmt.Fprintf(tw, "Read:\t%s\n", r.Mode)
	fmt.Fprintf(tw, "Page size:\t%d bytes\n", r.PageSize)
	fmt.Fprintf(tw, "Page count:\t%d\n", r.PageCount)
	fmt.Fprintf(tw, "Free pages:\t%d\n", r.FreePages)
	fmt.Fprintf(tw, "Schema version:\t%d\n", r.SchemaVersion)
	if err := tw.Flush(); err != nil {
		return err
	}
	fmt.Fprintln(w)
	tw = tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "Table\tRows\tOldest row")
	for _, t := range r.Tables {
		oldest := t.Oldest
		if oldest == "" {
			oldest = "—"
		}
		fmt.Fprintf(tw, "%s\t%d\t%s\n", t.Name, t.Rows, oldest)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	_, err := fmt.Fprintf(w, "\nNot counted: FTS5 virtual tables, their shadow tables and sqlite_ tables (%s).\n", strings.Join(r.LeftOut, ", "))
	return err
}
