package server

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/djm56/cairnbook/internal/store"
)

// preRestoreStamp is the UTC time in a pre-restore name: 20261031T101112Z. It has no colon, so
// it is a file name on every system the server runs on.
const preRestoreStamp = "20060102T150405Z"

// dbSet is the suffixes of a database's files: the database itself, its -wal and its -shm.
var dbSet = []string{"", "-wal", "-shm"}

// Seams. Each is the real operation in production; a test replaces one to make that step fail,
// and puts it back when it ends. Tests that replace them do not run in parallel.
var (
	// placeCopy puts the checked copy at the database path (step 5).
	placeCopy = os.Rename
	// openRestored opens the restored copy, which migrates it to this build's schema (step 5).
	openRestored = store.Open
	// releaseLock gives up the probe's lock once the files have moved (step 4).
	releaseLock = func(l *store.ExclusiveLock) error { return l.Release() }
	// checkReadable is the read-only readability check of step 3.
	checkReadable = store.CheckReadable
	// acquireExclusive takes the probe's lock of step 3.
	acquireExclusive = store.AcquireExclusive
	// probeRaw is the read-only lock probe of a file that is not a readable database, run at step 3
	// and again just before the first move of step 5.
	probeRaw = rawInUse
)

// RestoreOptions is what cairnbook restore starts with. DB is the database to replace and Backup
// the copy to restore from. Terminal says stdin is a terminal: the command checks it, and a
// test sets it. Input is where the confirmation is typed. Out gets the prompt and the report,
// and Now is the clock for the pre-restore name; nil means the real one.
type RestoreOptions struct {
	DB       string
	Backup   string
	Terminal bool
	Input    io.Reader
	Out      io.Writer
	Now      func() time.Time
}

// move is one file Restore moved: from its name, to its pre-restore name.
type move struct {
	from, to string
}

// Restore replaces the database at o.DB with the backup at o.Backup. It runs in this order, and
// stops at the first step that refuses. Before the lock of step 3 nothing is changed. After it, a
// refusal moves and deletes nothing, though a readable database's -wal may be folded into its file
// on release (see unchanged). An error after the first move names what moved:
//
//  1. stdin must be a terminal. Nothing is read, locked or copied before this is known.
//  2. the backup is copied beside the database and checked there: it opens, passes PRAGMA
//     integrity_check, and its schema is not newer than this build's migrations;
//  3. the database, if it exists, is not in use: an exclusive lock is taken, and an idle server
//     holding it is enough to refuse (store.AcquireExclusive). A file that is not a readable
//     SQLite database cannot be opened as one, so no lock is taken. A read-only probe of its lock
//     bytes (rawInUse) refuses it when another process holds them; otherwise it goes to step 5 as
//     bytes, and the prompt says whether the probe found no holder or could not tell;
//  4. the operator types the database path exactly as given;
//  5. for a database that is readable, its -wal is folded into it and it leaves WAL mode, so
//     the file alone holds the state (store.ExclusiveLock.Consolidate). A file that is not
//     readable is not checkpointed, and holds no lock through the prompt, so its lock bytes are
//     probed again just before the first move: a holder that started while the path was typed
//     refuses the restore with nothing moved. Then the files of the set that exist (the database,
//     -wal and -shm) are moved to pre-restore names, each reported, and never deleted. An absent
//     database with a stray -wal or -shm beside its path is refused before step 2, and nothing is
//     moved (the operator moves those files aside, by hand, and runs the restore again);
//  6. the checked copy is renamed to the database path, and the database is opened, which
//     migrates it to this build's schema.
//
// Every error after the first move names the pre-restore path and the step that puts the
// database back (see recoveryStep). The messages carry no "cairnbook restore:" prefix; the command
// adds it.
func Restore(ctx context.Context, o RestoreOptions) error {
	if o.Out == nil {
		o.Out = io.Discard
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if err := checkDBPath(o.DB); err != nil {
		return err
	}
	if o.Backup == "" {
		return errors.New("needs a backup file: cairnbook restore --db <file> <backup>")
	}
	// 1. Checked first, so a restore that cannot be confirmed does nothing else.
	if !o.Terminal {
		return errors.New("stdin is not a terminal: the restore asks you to type the database path, so run it from an interactive shell; nothing was changed")
	}
	bi, err := os.Stat(o.Backup)
	if err != nil {
		return fmt.Errorf("cannot read the backup %s: %w", o.Backup, err)
	}
	if !bi.Mode().IsRegular() {
		return fmt.Errorf("the backup %s is not a regular file", o.Backup)
	}
	// A link at a name of the set is refused. A restore moves the file a name holds, and a link
	// would be moved in place of the file it points to, which would stay where it was.
	for _, suffix := range dbSet {
		if li, lerr := os.Lstat(o.DB + suffix); lerr == nil && li.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("%s is a symbolic link: point --db at the database file itself; nothing was changed", o.DB+suffix)
		}
	}
	di, derr := os.Stat(o.DB)
	exists := derr == nil
	if derr != nil && !errors.Is(derr, fs.ErrNotExist) {
		return fmt.Errorf("the database %s: %w; nothing was changed", o.DB, derr)
	}
	if exists && os.SameFile(di, bi) {
		return fmt.Errorf("the backup %s is the database itself: restore from a copy made by cairnbook backup", o.Backup)
	}
	// With no database at the path, a -wal or -shm beside it belongs to a database that is
	// not there. SQLite replays a -wal it finds beside the file it opens, so the restore refuses
	// rather than move the file, and changes nothing. The operator decides what to do with it.
	if !exists {
		if strays := presentSuffixes(o.DB, []string{"-wal", "-shm"}); len(strays) > 0 {
			return strayRefusal(o.DB, strays)
		}
	}

	// 2. Stage and verify the copy. It sits beside the database, so the final rename stays on one
	// file system, and it is removed unless it is moved into place.
	staged, version, err := stageBackup(ctx, o.DB, o.Backup)
	if err != nil {
		return err
	}
	defer func() {
		if staged != "" {
			_ = removeStaged(staged)
		}
	}()
	fmt.Fprintf(o.Out, "backup %s: verified (integrity ok, schema version %d)\n", o.Backup, version)

	// 3. The database must not be in use. The lock is held through the moves below, so a server
	// that starts meanwhile is refused too, and it is released once the files have moved. A file
	// that is not a readable database takes no lock: nothing can be using it as one.
	var lock *store.ExclusiveLock
	defer func() {
		if lock != nil {
			_ = lock.Release()
		}
	}()
	// The readability check is read-only: a read-write open of a file that cannot be read makes
	// SQLite delete the -wal beside it on close, so an unreadable file is never opened that way.
	raw := false
	// rawProbed says the read-only probe of the lock bytes ran and found no holder. It stays false
	// when the probe could not tell, and the prompt then keeps the plain warning.
	rawProbed := false
	if exists {
		err = checkReadable(ctx, o.DB)
		switch {
		case errors.Is(err, store.ErrNotDatabase):
			raw = true
			// No connection can be opened to ask a file that is not a database, so its lock bytes are
			// read instead: no change to the file, no lock taken. A holder refuses here, before anything
			// moves.
			held, perr := probeRaw(o.DB)
			switch {
			case held:
				return fmt.Errorf("the database %s is in use: stop cairnbook serve, or whatever holds it, then try again; nothing was changed", o.DB)
			case perr == nil:
				rawProbed = true
			}
		case err != nil:
			return checkFailure(o.DB, err)
		default:
			lock, err = acquireExclusive(ctx, o.DB)
			switch {
			case errors.Is(err, store.ErrInUse):
				return fmt.Errorf("the database %s is in use: stop cairnbook serve, or whatever holds it, then try again; nothing was changed", o.DB)
			case errors.Is(err, store.ErrNotDatabase):
				// The file read as a database a moment ago and does not now: it changed under the
				// check, or it is damaged in a way the lock finds and the check did not.
				return fmt.Errorf("the database %s could be read, then could not be locked as a database; it may have changed while it was checked; nothing was moved or deleted. Stop cairnbook serve if it runs, check the file as the user that owns it, the service user for a service (the sqlite3 command-line tool may need installing) with: sqlite3 %s 'PRAGMA integrity_check'; then run restore again", o.DB, shellQuote(o.DB))
			case err != nil:
				return err
			}
		}
	}
	stamp := o.Now().UTC().Format(preRestoreStamp)
	pre := o.DB + ".pre-restore-" + stamp

	// 4. A person confirms, at a terminal, by typing the path.
	if exists {
		fmt.Fprintf(o.Out, "This replaces the database at %s with the backup %s.\n", o.DB, o.Backup)
		fmt.Fprintf(o.Out, "The database there now is moved to %s, after its -wal is folded into it, with any -shm beside it. Nothing is deleted.\n", pre)
		if raw {
			fmt.Fprintf(o.Out, "%s is not a readable SQLite database: its files are moved as they are, with no checkpoint.\n", o.DB)
			if rawProbed {
				// The probe cannot see an idle connection in rollback-journal mode, which holds no lock,
				// so the operator is still told to stop the server.
				fmt.Fprintf(o.Out, "A read-only probe found no lock on %s. The probe cannot see every holder. Stop cairnbook serve before you type the path if it runs against this file.\n", o.DB)
			} else {
				// The probe could not tell, so a server holding the file is not seen.
				fmt.Fprintf(o.Out, "The lock could not be checked for %s, because it is not a readable SQLite database. Stop cairnbook serve before you type the path: nothing here can tell whether it is running on this file.\n", o.DB)
			}
		}
	} else {
		fmt.Fprintf(o.Out, "No database is at %s now. This creates it from the backup %s.\n", o.DB, o.Backup)
	}
	fmt.Fprintf(o.Out, "To confirm, type the database path exactly as given: ")
	typed, err := readLine(o.Input)
	if err != nil {
		return fmt.Errorf("%w; %s", err, unchanged(lock != nil))
	}
	if typed != o.DB {
		return fmt.Errorf("the path typed does not match %s; %s", o.DB, unchanged(lock != nil))
	}

	// 5. Fold the database's -wal into it, then move the files. Each target name must be free,
	// checked before the first change. The checkpoint is made under the lock, before any move.
	var moves []move
	all := presentSuffixes(o.DB, dbSet)
	if err := checkFree(pre, all); err != nil {
		return fmt.Errorf("%w; %s", err, unchanged(lock != nil))
	}
	// A raw file holds no lock through the prompt, so a server may have started on it while the path
	// was typed. Its lock bytes are probed again here, the last point before the first move. A holder
	// refuses. So does a probe that cannot tell now when it could before the prompt, because the
	// prompt said no lock was found.
	if raw {
		held, perr := probeRaw(o.DB)
		switch {
		case held:
			return fmt.Errorf("the database %s is in use: a holder started on it after the check before the prompt. Stop cairnbook serve, or whatever holds it, then try again; nothing was changed", o.DB)
		case perr != nil && rawProbed:
			return fmt.Errorf("the lock on %s could not be checked again before the move: %w; nothing was changed", o.DB, perr)
		}
	}
	if lock != nil {
		if err := lock.Consolidate(ctx); err != nil {
			return fmt.Errorf("fold the -wal of %s into it before any move: %w; %s", o.DB, err, unchanged(true))
		}
	}
	if len(all) > 0 {
		done, err := moveAside(o.DB, pre, all)
		moves = append(moves, done...)
		printMoves(o.Out, done)
		if err != nil {
			if len(moves) > 0 {
				return fmt.Errorf("%w; %s", err, recoveryStep(o.DB, pre, moves))
			}
			return err
		}
		// A file of the set that is still there after the moves is moved too. The lock is held,
		// so none should be. It is reported all the same.
		if left := presentSuffixes(o.DB, dbSet); len(left) > 0 {
			more, err := moveAside(o.DB, pre, left)
			moves = append(moves, more...)
			printMoves(o.Out, more)
			if err != nil {
				return fmt.Errorf("%w; %s", err, recoveryStep(o.DB, pre, moves))
			}
		}
		if err := syncPath(filepath.Dir(o.DB)); err != nil {
			return fmt.Errorf("flush the moves in %s: %w; %s", filepath.Dir(o.DB), err, recoveryStep(o.DB, pre, moves))
		}
		if lock != nil {
			lockErr := releaseLock(lock)
			lock = nil
			if lockErr != nil {
				return fmt.Errorf("release the lock on %s: %w; %s", o.DB, lockErr, recoveryStep(o.DB, pre, moves))
			}
		}
		if raw {
			fmt.Fprintf(o.Out, "%s was not a readable SQLite database: its files were moved as they are, and it was not checkpointed\n", o.DB)
		}
	} else {
		fmt.Fprintf(o.Out, "no database was at %s: nothing was moved\n", o.DB)
	}

	// tail is the text an error gives once a move has been made, and nothing otherwise.
	tail := func() string {
		if len(moves) == 0 {
			return "nothing was moved"
		}
		return recoveryStep(o.DB, pre, moves)
	}

	// 6. Put the checked copy in place, and open it. Opening migrates it to this build's schema.
	if err := placeCopy(staged, o.DB); err != nil {
		return fmt.Errorf("put the backup in place at %s: %w; %s", o.DB, err, tail())
	}
	staged = ""
	if err := syncPath(filepath.Dir(o.DB)); err != nil {
		return fmt.Errorf("flush the restored copy in %s: %w; %s", filepath.Dir(o.DB), err, tail())
	}
	st, err := openRestored(o.DB)
	if err != nil {
		return fmt.Errorf("the restored database at %s did not open: %w; %s", o.DB, err, tail())
	}
	defer st.Close()
	v, err := st.Version(ctx)
	if err != nil {
		return fmt.Errorf("read the schema version of the restored database at %s: %w; %s", o.DB, err, tail())
	}
	fmt.Fprintf(o.Out, "restored %s from %s; the schema is at version %d\n", o.DB, o.Backup, v)
	return nil
}

// presentSuffixes returns the suffixes of suffixes whose file exists beside db, in order.
func presentSuffixes(db string, suffixes []string) []string {
	var out []string
	for _, s := range suffixes {
		if _, err := os.Lstat(db + s); err == nil {
			out = append(out, s)
		}
	}
	return out
}

// strayRefusal is the refusal for a -wal or -shm beside a database path that has no database.
// It names each file, and says what the operator does with them: check them, then move them aside
// by hand. Nothing is moved or deleted here. The command to move them is quoted, so a path with a
// space or a quote in it is still one argument.
func strayRefusal(db string, strays []string) error {
	paths := make([]string, len(strays))
	quoted := make([]string, len(strays))
	for i, s := range strays {
		paths[i] = db + s
		quoted[i] = shellQuote(db + s)
	}
	return fmt.Errorf("no database is at %s, but a -wal or -shm is beside it with no database to belong to: %s. Nothing was changed. SQLite replays a -wal that it finds beside a database it opens, so a restore here could mix in another database's changes. Check these files, then move them aside yourself to a folder of your own, for example: mkdir -p -- /path/to/folder && mv -- %s /path/to/folder/ . Then run restore again. Nothing is deleted (README, If a restore fails)",
		db, strings.Join(paths, ", "), strings.Join(quoted, " "))
}

// checkFree refuses when a pre-restore name for one of the suffixes given, each of which has a
// file beside the database, is already taken. Nothing is renamed over a file a restore did not
// make.
func checkFree(pre string, suffixes []string) error {
	for _, s := range suffixes {
		if _, err := os.Lstat(pre + s); err == nil {
			return fmt.Errorf("the name %s is taken", pre+s)
		}
	}
	return nil
}

// printMoves reports each move, so the report names every file that moved.
func printMoves(w io.Writer, moves []move) {
	for _, m := range moves {
		fmt.Fprintf(w, "moved %s to %s\n", m.from, m.to)
	}
}

// recoveryStep is the text an error gives after a move: where the files that moved are kept, and
// the steps that put them back. The moves are the ones still in effect. When the database itself
// moved, its pre-restore name is named as the database before the restore. When no database
// moved, the files moved were strays beside an absent path, and the text says there was no
// database to keep. That is reached only by a race: the check before step 2 refuses a stray beside
// an absent path before anything is copied, so a stray must have appeared after that check.
func recoveryStep(db, pre string, moves []move) string {
	cmds := make([]string, 0, len(moves))
	kept := make([]string, 0, len(moves))
	mainMoved := false
	for _, m := range moves {
		// Each path is quoted, so a space or a quote in it does not split or end the argument.
		// The -- ends the options, so a name that begins with a dash is still a file name.
		cmds = append(cmds, "mv -- "+shellQuote(m.to)+" "+shellQuote(m.from))
		kept = append(kept, m.to)
		if m.from == db {
			mainMoved = true
		}
	}
	what := "the database before the restore is kept at " + pre
	// Reached only when the database was absent when the restore began and a stray -wal or -shm
	// appeared beside its path before step 5. The check before step 2 refuses strays beside an
	// absent path, so this branch is a race, and is kept so that such a file is named, not misread.
	if !mainMoved {
		what = "no database was there before the restore; the files moved aside are kept at " + strings.Join(kept, " and ")
	}
	return fmt.Sprintf("%s. To put them back: stop cairnbook serve, move any file now at %s aside, then run: %s (see README, If a restore fails)",
		what, db, strings.Join(cmds, " && "))
}

// stageBackup copies the backup at src to a new file in the directory of db, with dbFileMode
// (os.CreateTemp makes it 0600), then checks the copy as Restore needs: it opens as a Cairnbook
// database, passes the integrity check, and its schema is not newer than this build. It returns
// the copy's name and the schema version. On a refusal the copy and any -wal or -shm beside it
// are removed, after the copy is closed.
func stageBackup(ctx context.Context, db, src string) (string, int, error) {
	in, err := os.Open(src)
	if err != nil {
		return "", 0, fmt.Errorf("cannot read the backup %s: %w", src, err)
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(db), filepath.Base(db)+".restore-*.tmp")
	if err != nil {
		return "", 0, fmt.Errorf("cannot stage the restore beside %s: %w", db, err)
	}
	name := tmp.Name()
	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		return "", 0, errors.Join(fmt.Errorf("copy the backup %s: %w", src, err), removeStaged(name))
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return "", 0, errors.Join(fmt.Errorf("copy the backup %s: %w", src, err), removeStaged(name))
	}
	if err := tmp.Close(); err != nil {
		return "", 0, errors.Join(fmt.Errorf("copy the backup %s: %w", src, err), removeStaged(name))
	}
	v, err := verifyStaged(ctx, name, src)
	if err != nil {
		return "", 0, errors.Join(err, removeStaged(name))
	}
	return name, v, nil
}

// verifyStaged opens the copy at name as a Cairnbook database, checks it, and returns its schema
// version. The copy is closed before it returns, so the caller may remove it at once; a close
// that fails is an error.
func verifyStaged(ctx context.Context, name, src string) (v int, err error) {
	st, err := store.OpenExisting(name)
	if err != nil {
		return 0, fmt.Errorf("the backup %s is not usable: %w", src, err)
	}
	return verifyOpened(ctx, st, src)
}

// verifyReadOnly is verifyStaged for a copy that must not be changed: it opens the copy at name
// with store.OpenExistingReadOnly, so the check creates no -wal, -shm or -journal beside it and
// replays or checkpoints nothing. Prune uses it on the newest copy, which is a real backup and not
// a staged file this process made.
func verifyReadOnly(ctx context.Context, name string) (int, error) {
	st, err := store.OpenExistingReadOnly(name)
	if err != nil {
		return 0, fmt.Errorf("the backup %s is not usable: %w", name, err)
	}
	return verifyOpened(ctx, st, name)
}

// verifyOpened runs the integrity check on st, reads its schema version, and closes it, as
// verifyStaged documents. src names the copy in the errors.
func verifyOpened(ctx context.Context, st *store.Store, src string) (v int, err error) {
	defer func() {
		if cerr := st.Close(); cerr != nil && err == nil {
			err = fmt.Errorf("close the checked copy of %s: %w", src, cerr)
		}
	}()
	if err := st.IntegrityCheck(ctx); err != nil {
		return 0, fmt.Errorf("the backup %s is corrupt: %w", src, err)
	}
	return st.Version(ctx)
}

// removeStaged removes the staged copy at name and any -wal or -shm beside it. It is called only
// after the copy is closed. A file that is not there is not an error.
func removeStaged(name string) error {
	var errs []error
	for _, suffix := range dbSet {
		if err := os.Remove(name + suffix); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// moveAside renames the files of db's set named by suffixes, in the order given, to the same
// suffix under pre. A suffix with no file beside db is skipped. It returns the moves that are
// still in effect. A name already taken at pre is never renamed over. A move that fails undoes
// the moves made before it, in reverse; if an undo fails too, the moves that could not be undone
// are returned with the error, so the caller can say where those files are. Nothing is deleted.
func moveAside(db, pre string, suffixes []string) ([]move, error) {
	var done []move
	for _, suffix := range suffixes {
		src, dst := db+suffix, pre+suffix
		if _, err := os.Lstat(src); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		var err error
		if _, lerr := os.Lstat(dst); lerr == nil {
			err = fmt.Errorf("the name %s is taken", dst)
		} else if err = os.Rename(src, dst); err != nil {
			err = fmt.Errorf("move %s aside: %w", src, err)
		}
		if err != nil {
			stuck, uerr := undoMoves(done)
			if uerr == nil {
				return nil, fmt.Errorf("%w; the moves made before it are undone, and nothing was deleted", err)
			}
			return stuck, errors.Join(err, uerr)
		}
		done = append(done, move{from: src, to: dst})
	}
	return done, nil
}

// undoMoves renames each of moves back, in reverse. It returns the moves it could not undo, and
// the errors of those, joined.
func undoMoves(moves []move) ([]move, error) {
	var stuck []move
	var errs []error
	for i := len(moves) - 1; i >= 0; i-- {
		if err := os.Rename(moves[i].to, moves[i].from); err != nil {
			stuck = append(stuck, moves[i])
			errs = append(errs, fmt.Errorf("undo the move of %s: %w", moves[i].from, err))
		}
	}
	return stuck, errors.Join(errs...)
}

// readLine reads one line from in, without its line ending. A missing reader or no input at all
// is no confirmation, so it is an error. The caller adds what was left unchanged (unchanged).
func readLine(in io.Reader) (string, error) {
	if in == nil {
		return "", errors.New("no confirmation was given")
	}
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("read the confirmation: %w", err)
	}
	line = strings.TrimRight(line, "\r\n")
	if line == "" {
		return "", errors.New("no confirmation was given")
	}
	return line, nil
}

// unchanged says what a refusal left alone. Once the lock is held, a readable database's -wal may
// be folded into the file when the lock is released, because closing the last connection of a WAL
// database checkpoints it. That changes the bytes of the main file and no data. With no
// lock, nothing was done to the files at all.
func unchanged(locked bool) string {
	if locked {
		return "nothing was moved or deleted; the -wal may have been folded into the database, which changes no data"
	}
	return "nothing was changed"
}

// checkFailure is the error for a failed readability check. The check is read-only, so it moves
// and deletes nothing. A -journal beside a database is the one thing a read-only open cannot
// finish: SQLite rolls a hot journal back only with a writer, so the next step is to let one do
// it.
func checkFailure(db string, err error) error {
	if _, serr := os.Lstat(db + "-journal"); serr == nil {
		return fmt.Errorf("%w; nothing was moved or deleted. A journal file %s sits beside the database, and a read-only check cannot roll it back. Stop cairnbook serve, then open the database once as the user that owns it (for the service, sudo -u cairnbook; the sqlite3 command-line tool may need installing) with sqlite3 %s 'SELECT 1' so SQLite rolls the journal back, then run restore again",
			err, db+"-journal", shellQuote(db))
	}
	return fmt.Errorf("%w; nothing was moved or deleted", err)
}

// shellQuote returns s as one word for a POSIX shell: wrapped in single quotes. Each single quote
// in s becomes a close quote, an escaped quote, and a reopened quote. Nothing else in the word is
// special inside single quotes.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
