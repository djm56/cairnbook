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
	"account_events":           "occurred_at",
	"api_keys":                 "created_at",
	"directive_proposals":      "created_at",
	"directive_reaffirmations": "reaffirmed_at",
	"directives":               "",
	"events":                   "occurred_at",
	"learning_decisions":       "decided_at",
	"learning_recommendations": "created_at",
	"learnings":                "created_at",
	"model_prices":             "set_at",
	"notes":                    "",
	"projects":                 "created_at",
	"reviews":                  "created_at",
	"schema_migrations":        "applied_at",
	"sessions":                 "started_at",
	"steps":                    "",
	"task_criteria":            "",
	"task_files":               "",
	"task_lessons":             "",
	"task_mistakes":            "",
	"task_price_locks":         "locked_at",
	"tasks":                    "opened_at",
	"token_usage":              "recorded_at",
	"ui_sessions":              "created_at",
	"users":                    "created_at",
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
func DBStatus(ctx context.Context, db string) (DBStatusReport, error) {
	var rep DBStatusReport
	if err := checkDBPath(db); err != nil {
		return rep, err
	}
	fi, err := os.Stat(db)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return rep, fmt.Errorf("no database at %s: db status reads a database that exists", db)
		}
		return rep, fmt.Errorf("the database %s: %w", db, err)
	}
	if !fi.Mode().IsRegular() {
		return rep, fmt.Errorf("%s is not a regular file", db)
	}
	if err := checkStatusOwner(db, fi); err != nil {
		return rep, err
	}
	rep.Path, rep.FileSize = db, fi.Size()

	// Sizes and presence are taken before the open, as the run found them: an open of a WAL database
	// may create the files.
	walInfo, hasWAL, err := lstatIfExists(db + "-wal")
	if err != nil {
		return DBStatusReport{}, err
	}
	_, hasSHM, err := lstatIfExists(db + "-shm")
	if err != nil {
		return DBStatusReport{}, err
	}
	if hasWAL {
		rep.HasWAL, rep.WALSize = true, walInfo.Size()
	}

	open, mode := store.OpenExistingReadOnly, statusModeFile
	if hasWAL || hasSHM {
		open, mode = store.OpenExistingLive, statusModeWAL
	}
	rep.Mode = mode
	st, err := open(db)
	if err != nil {
		return DBStatusReport{}, err
	}
	snap, err := st.Snapshot(ctx, statusTimeColumns)
	if cerr := st.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return DBStatusReport{}, fmt.Errorf("read %s: %w", db, err)
	}
	afterStatusRead(db)
	if mode == statusModeFile {
		for _, suffix := range []string{"-wal", "-shm"} {
			if _, now, err := lstatIfExists(db + suffix); err != nil {
				return DBStatusReport{}, err
			} else if now {
				return DBStatusReport{}, fmt.Errorf("the database changed during the run (%s%s appeared, so a server has started): run it again", db, suffix)
			}
		}
	}
	rep.DBSnapshot = snap
	return rep, nil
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
