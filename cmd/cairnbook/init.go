package main

import (
	"bytes"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"

	"github.com/djm56/cairnbook/internal/cli"
	"github.com/djm56/cairnbook/internal/client"
	"github.com/djm56/cairnbook/internal/core"
	"github.com/djm56/cairnbook/internal/hardlink"
	"github.com/djm56/cairnbook/internal/identity"
	"github.com/djm56/cairnbook/internal/shellquote"
)

// projectFile is what cairnbook init writes: the two keys of .cairnbook.toml that a project
// must have (DESIGN.md §2.1). The API key never goes here.
type projectFile struct {
	Project string `toml:"project"`
	Server  string `toml:"server"`
}

// fileHeader opens the file. It says what the file is, and that it is safe to commit.
const fileHeader = "# Cairnbook project file (docs/DESIGN.md §2.1). Commit it. It holds no key.\n"

// writeContent puts the bytes of a new project file into its temporary file. It is a
// variable so a test can make the write fail part way.
var writeContent = func(w io.Writer, content []byte) error {
	_, err := w.Write(content)
	return err
}

// runInit is the sub-command `cairnbook init --project <name> --server <url>`. It writes
// .cairnbook.toml in the project directory (DESIGN.md §5.2) and does not contact the
// server: the project is registered by its first call, as CONTRACT §1.1 says.
//
// The project directory is the one identity starts from: CLAUDE_PROJECT_DIR when Claude
// Code sets it, else the working directory. So the file init writes
// is the one every other command finds, from any directory of the project. A run from a
// directory outside CLAUDE_PROJECT_DIR is refused, since it would write into that
// project.
//
// It is idempotent (#69). Run again with the same values, it changes nothing and
// says so, here or in a directory below a project file that has the same values. It
// never changes a value the file already has: a different value is refused, with the
// reason and the fix, and the file is left as it was. There is no flag to overwrite,
// since none is in the issue. Its messages name no destructive command (#70), and it
// never prints the server URL with a user name or password.
//
// Exit codes: 0 for a written or unchanged file, 1 for a refusal of the file, 2 for
// a usage error. `--help` prints to stdout and exits 0.
//
// A .cairn.toml in the directory, with no .cairnbook.toml beside it, is refused with the
// rename to make (#244), whatever it holds, and nothing is written. Once both names are there,
// the new file is compared as usual and the old one is left alone.
func runInit(args []string, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("cairnbook init", flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	project := fl.String("project", "", "the project name, such as acme-api")
	server := fl.String("server", "", "the server URL, such as https://cairnbook.lan:8788")
	if err := fl.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			writeInitHelp(stdout, fl)
			return 0
		}
		fmt.Fprintf(stderr, "cairnbook init: %v; run cairnbook init --help for the flags\n", err)
		return 2
	}
	if fl.NArg() > 0 {
		fmt.Fprintf(stderr, "cairnbook init: takes flags only, got %q\n", fl.Args())
		return 2
	}
	if *project == "" || *server == "" {
		fmt.Fprintln(stderr, "cairnbook init: needs --project <name> and --server <url>, which are written to .cairnbook.toml")
		return 2
	}
	if !core.ValidProjectName(*project) {
		fmt.Fprintf(stderr, "cairnbook init: %q is not a valid project name: use lowercase letters, digits and single hyphens, at most 64 characters\n", *project)
		return 2
	}
	// The file is committed, so a credential in its server URL would be published. The
	// refusal names no part of the URL.
	if u, err := url.Parse(*server); err == nil && u.User != nil {
		fmt.Fprintln(stderr, "cairnbook init: the server URL holds a user name or a password, and .cairnbook.toml is committed: give the URL without them. Keys are not part of M1, and they never go in this file (DESIGN.md §2.1)")
		return 2
	}
	if _, err := client.New(*server, nil); err != nil {
		fmt.Fprintln(stderr, "cairnbook init: the server is not an http or https URL with a host, such as https://cairnbook.lan:8788")
		return 2
	}

	if err := checkProjectDir(); err != nil {
		fmt.Fprintf(stderr, "cairnbook init: %s\n", shownText(err.Error()))
		return 1
	}
	dir, err := initDir()
	if err != nil {
		fmt.Fprintf(stderr, "cairnbook init: the working directory: %s\n", shownText(err.Error()))
		return 1
	}
	path := filepath.Join(dir, identity.FileName)
	// os.Lstat first, so a symlink at the new name is seen as an entry that exists. os.Stat alone reports a
	// dangling symlink as absent, and writeNew would then fail with a misleading "appeared while cairnbook init
	// was running". A live symlink is followed with os.Stat, so a link to a directory or a file is judged as
	// the thing it points at, as before. The same rule as the old name below (#246).
	info, err := os.Lstat(path)
	if err == nil && info.Mode()&fs.ModeSymlink != 0 {
		info, err = os.Stat(path)
		if errors.Is(err, fs.ErrNotExist) {
			fmt.Fprintf(stderr, "cairnbook init: %s is a symbolic link to a file that does not exist: remove it or point it at a file by hand, then run cairnbook init\n", shownText(path))
			return 1
		}
	}
	switch {
	case err == nil && info.IsDir():
		fmt.Fprintf(stderr, "cairnbook init: %s is a directory, not a project file: move it aside by hand, then run cairnbook init\n", shownText(path))
		return 1
	case err == nil:
		return compareExisting(path, *project, *server, stdout, stderr)
	case !errors.Is(err, fs.ErrNotExist):
		// err is a *PathError that holds the raw path, so the whole text is folded, not just the path.
		fmt.Fprintf(stderr, "cairnbook init: look for %s: %s\n", shownText(path), shownText(err.Error()))
		return 1
	}

	// The old name with no new one beside it. A new file here would win over the old one, and
	// any settings it holds that differ would be silently overridden (#244), so init refuses and
	// writes nothing. The rename is the person's to make, since it moves a committed file. os.Lstat is used, not
	// os.Stat, so any entry at the old name counts as present: a dangling symlink too, which Stat would report as absent.
	legacy := filepath.Join(dir, identity.LegacyFileName)
	legacyInfo, err := os.Lstat(legacy)
	switch {
	case err == nil && legacyInfo.IsDir():
		fmt.Fprintf(stderr, "cairnbook init: %s is a directory, not a project file: move it aside by hand, then run cairnbook init\n", shownText(legacy))
		return 1
	case err == nil:
		// A path with a control character (a line break, an escape) cannot be quoted for a terminal: single
		// quotes pass every such byte through to it unchanged. So when cli.SafePath changes either path (it
		// touches only such characters, format characters and invalid UTF-8, never a space), no command
		// is printed, and the person is told to rename by hand. Omitting the command was chosen over a $'...'
		// form because that form is not POSIX sh, and the command would then be wrong in some shells.
		if cli.SafePath(legacy) != legacy || cli.SafePath(path) != path {
			fmt.Fprintf(stderr, "cairnbook init: %s is the project file under its old name: rename it by hand to %s (the folder name holds characters a terminal would act on, so no command is shown), then run cairnbook init again\n", shownText(legacy), shownText(path))
			return 1
		}
		// The paths are the full ones: init may run from a subfolder with CLAUDE_PROJECT_DIR set, so a relative
		// command would name a file that is not there. Each path is quoted in the command, so a folder name with a
		// space or a quote still gives a command the shell reads back as the same two paths.
		fmt.Fprintf(stderr, "cairnbook init: %s is the project file under its old name: rename it with `git mv %s %s` (or mv %s %s), then run cairnbook init again\n", shownText(legacy), shellquote.Quote(legacy), shellquote.Quote(path), shellquote.Quote(legacy), shellquote.Quote(path))
		return 1
	case !errors.Is(err, fs.ErrNotExist):
		fmt.Fprintf(stderr, "cairnbook init: look for %s: %s\n", shownText(legacy), shownText(err.Error()))
		return 1
	}

	// A file above this directory belongs to the project above. A second one here would
	// shadow it for everything below, unless it says the same, in which case there is
	// nothing to write.
	if above, found := fileAbove(dir); found {
		return compareAbove(above, *project, *server, stdout, stderr)
	}

	if err := writeNew(path, *project, *server); err != nil {
		if errors.Is(err, fs.ErrExist) {
			fmt.Fprintf(stderr, "cairnbook init: %s appeared while cairnbook init was running: run cairnbook init again to compare it\n", shownText(path))
			return 1
		}
		fmt.Fprintf(stderr, "cairnbook init: %s\n", shownText(err.Error()))
		return 1
	}
	fmt.Fprintf(stdout, "cairnbook init: wrote %s with project %q and server %q.\n", shownText(path), *project, *server)
	fmt.Fprintln(stdout, "The project is registered on the server by its first call. Commit the file: it holds no key.")
	return 0
}

// writeInitHelp prints the usage of cairnbook init, and its flags, to w.
func writeInitHelp(w io.Writer, fl *flag.FlagSet) {
	fmt.Fprintln(w, "Usage: cairnbook init --project <name> --server <url>")
	fmt.Fprintln(w, "Writes .cairnbook.toml in the project directory: CLAUDE_PROJECT_DIR when it is set, else the working directory.")
	fmt.Fprintln(w, "It never changes a value it finds. A .cairnbook.toml here, or in a folder above, with the same project and server exits 0 with nothing changed; one with other values exits 1 and writes nothing.")
	fmt.Fprintln(w, "It does not contact the server: the project is registered by its first call.")
	fmt.Fprintln(w, "It refuses a server URL with a user name or a password, since the file is committed.")
	fmt.Fprintln(w, "When CLAUDE_PROJECT_DIR is set, it exits 1 if the working directory is outside it, or if either directory cannot be resolved (for example, the variable names a directory that does not exist).")
	fmt.Fprintln(w, "It refuses when the folder holds .cairn.toml, the old name, and no .cairnbook.toml, and says how to rename it.")
	fmt.Fprintln(w, "It writes the file whole or not at all where the filesystem has hard links. On a filesystem that cannot make a hard link (the link fails with EPERM, ENOTSUP, EOPNOTSUPP, EXDEV or ENOSYS), it writes the file directly, and a crash can leave it partly written.")
	fmt.Fprintln(w, "The file is created with mode 0644 before the umask.")
	fl.SetOutput(w)
	fl.PrintDefaults()
}

// shownText folds a path, or an error text that holds one, to one printable line for a message. A folder name is
// untrusted: it can carry a line break or an escape sequence that would act on the terminal. It uses cli.SafePath,
// which has no length cap, so a deep path is shown whole (cli.Plain would cut it at 200 runes), and keeps every
// space, so a path is shown exactly as it is on disk.
func shownText(s string) string {
	return cli.SafePath(s)
}

// initDir is the directory cairnbook init writes into: the one identity starts its walk
// from, so the file is the one every command finds.
func initDir() (string, error) {
	if dir := os.Getenv(identity.EnvProjectDir); dir != "" {
		return filepath.Abs(dir)
	}
	return workDir()
}

// checkProjectDir refuses an init run from outside CLAUDE_PROJECT_DIR. The variable is set
// by Claude Code and inherited by the shells it starts, so a cd into another project would
// otherwise write that project's file into the first one's root, and exit 0. Both
// directories are resolved through their symlinks before they are compared, and the
// comparison is of the directories on disk, not of their names (within), so a sibling
// whose name starts the same way is outside, and the same directory under another case
// is inside (#114). With no variable set there is nothing to check.
func checkProjectDir() error {
	env := os.Getenv(identity.EnvProjectDir)
	if env == "" {
		return nil
	}
	proj, err := filepath.Abs(env)
	if err != nil {
		return fmt.Errorf("%s %q: %w", identity.EnvProjectDir, env, err)
	}
	wd, err := workDir()
	if err != nil {
		return fmt.Errorf("the working directory: %w", err)
	}
	projReal, err := filepath.EvalSymlinks(proj)
	if err != nil {
		return fmt.Errorf("%s is %s, which cannot be read: %w", identity.EnvProjectDir, proj, err)
	}
	wdReal, err := filepath.EvalSymlinks(wd)
	if err != nil {
		return fmt.Errorf("the working directory %s cannot be read: %w", wd, err)
	}
	inside, err := within(wdReal, projReal)
	if err != nil {
		return fmt.Errorf("the working directory %s cannot be compared with %s: %w", wd, proj, err)
	}
	if !inside {
		return fmt.Errorf("%s is %s, but the working directory %s is not inside it, and cairnbook init would write into %s: unset %s, or cd into the project and run cairnbook init again",
			identity.EnvProjectDir, proj, wd, proj, identity.EnvProjectDir)
	}
	return nil
}

// within reports whether dir is root or lies below it. The two are compared as directories
// on disk, with os.SameFile on each element of dir's path, not as strings. So on a
// case-insensitive filesystem, such as macOS's default, a directory that differs from root
// only in case is root, and is not refused as a second path that looks the same (#114). A
// walk up the path of dir is taken, so dir must already be resolved through its symlinks: a
// path that holds a symlink does not walk up to the physical parent.
func within(dir, root string) (bool, error) {
	rootInfo, err := os.Stat(root)
	if err != nil {
		return false, err
	}
	for d := dir; ; {
		info, err := os.Stat(d)
		if err != nil {
			return false, err
		}
		if os.SameFile(info, rootInfo) {
			return true, nil
		}
		parent := filepath.Dir(d)
		if parent == d {
			return false, nil
		}
		d = parent
	}
}

// shownServer describes a server value read from an existing file, for a message. A
// string is shown through client.DisplayURL, so a user name or a password in it is never
// printed. A value of another type is described as
// shown describes it.
func shownServer(v any) string {
	if s, ok := v.(string); ok {
		return fmt.Sprintf("%q", client.DisplayURL(s))
	}
	return shown(v)
}

// compareExisting handles a .cairnbook.toml that is already in the directory. When it
// has the same project and server, nothing changes and the answer says so. Any other
// content is refused, and the file is not touched. Its other keys are left alone.
func compareExisting(path, project, server string, stdout, stderr io.Writer) int {
	have, srv, err := fileValues(path)
	if err != nil {
		fmt.Fprintf(stderr, "cairnbook init: %s is not valid TOML: %s; fix it by hand, then run cairnbook init\n", shownText(path), shownText(err.Error()))
		return 1
	}
	if sameValue(have, project) && sameValue(srv, server) {
		fmt.Fprintf(stdout, "cairnbook init: %s already has project %q and server %q; nothing changed.\n", shownText(path), project, server)
		return 0
	}
	fmt.Fprintf(stderr, "cairnbook init: %s already sets project %s and server %s. cairnbook init does not change a value it finds; to use other values, edit the file by hand.\n",
		shownText(path), shown(have), shownServer(srv))
	return 1
}

// compareAbove handles a project file above the directory. With the same project and
// server it is the project this directory is in, so nothing is written and the answer
// says so. Any other values would shadow it, and are refused.
func compareAbove(above, project, server string, stdout, stderr io.Writer) int {
	have, srv, err := fileValues(above)
	if err == nil && sameValue(have, project) && sameValue(srv, server) {
		fmt.Fprintf(stdout, "cairnbook init: %s already sets project %q and server %q, and this directory is inside that project; nothing changed.\n", shownText(above), project, server)
		return 0
	}
	fmt.Fprintf(stderr, "cairnbook init: %s already names the project, and a second .cairnbook.toml here would shadow it: run cairnbook init in that directory instead\n", shownText(above))
	return 1
}

// fileValues reads the project and server keys of the file at path as they are written.
// A value of another type, or a missing key, comes back as it is, so the caller can say
// what it found. An error means the file is not valid TOML.
func fileValues(path string) (project, server any, err error) {
	var have struct {
		Project any `toml:"project"`
		Server  any `toml:"server"`
	}
	if _, err := toml.DecodeFile(path, &have); err != nil {
		return nil, nil, err
	}
	return have.Project, have.Server, nil
}

// sameValue reports whether v is the string want.
func sameValue(v any, want string) bool {
	s, ok := v.(string)
	return ok && s == want
}

// shown describes a value read from the file, for a message. A value of the wrong
// type is named as such, and an absent one is named as absent.
func shown(v any) string {
	switch v := v.(type) {
	case nil:
		return "no value"
	case string:
		return fmt.Sprintf("%q", v)
	default:
		return "a value of the wrong type"
	}
}

// fileAbove returns the first .cairnbook.toml above dir, or the old .cairn.toml where a
// directory has no new one, the directory itself excluded, and whether there is one. Any
// entry of either name counts: a directory there is in the way as well.
func fileAbove(dir string) (string, bool) {
	for {
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
		for _, name := range []string{identity.FileName, identity.LegacyFileName} {
			path := filepath.Join(dir, name)
			if _, err := os.Stat(path); err == nil {
				return path, true
			}
		}
	}
}

// linkFile makes a second name for an existing file. It is os.Link, and a variable so a
// test can make the link fail the way a filesystem without hard links does.
var linkFile = os.Link

// writeNew creates path with the project and server keys, all at once or not at all.
// The whole file is written to a temporary file in the same directory, and that file
// is then linked to path. A link fails when path exists, so an existing file is never
// replaced, even one that appears after the check, and the link is atomic. The
// temporary file is removed in every case, so a write that fails part way leaves no
// partial .cairnbook.toml behind.
//
// A filesystem with no hard links refuses the link with an errno that says so. Then the
// file is created at path directly, with O_EXCL, which keeps the no-overwrite rule but
// is not atomic: a failure part way removes the partial file. Every other link failure,
// and an existing name, are returned as they are and never fall back. Errors name path,
// and never the temporary file.
func writeNew(path, project, server string) error {
	content, err := projectContent(project, server)
	if err != nil {
		return fmt.Errorf("write %s: %w", path, cause(err))
	}
	f, tmp, err := createTemp(filepath.Dir(path))
	if err != nil {
		return fmt.Errorf("write %s: %w", path, cause(err))
	}
	defer os.Remove(tmp)
	if err := finishFile(f, content); err != nil {
		return fmt.Errorf("write %s: %w", path, cause(err))
	}
	if err := linkFile(tmp, path); err != nil {
		if errors.Is(err, fs.ErrExist) || !hardlink.Unsupported(err) {
			return fmt.Errorf("write %s: %w", path, cause(err))
		}
		if err := writeDirect(path, content); err != nil {
			return fmt.Errorf("write %s: %w", path, cause(err))
		}
	}
	syncDir(filepath.Dir(path))
	return nil
}

// createTemp creates a new file in dir, named .cairnbook.toml and a random suffix, with the
// mode a committed file gets (0644, before the umask). os.CreateTemp would make it 0600.
// A name that already exists is tried again.
func createTemp(dir string) (*os.File, string, error) {
	for range 100 {
		name := filepath.Join(dir, identity.FileName+"."+rand.Text()+".tmp")
		f, err := os.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o644)
		if err == nil {
			return f, name, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return nil, "", err
		}
	}
	return nil, "", &fs.PathError{Op: "create", Path: dir, Err: fs.ErrExist}
}

// writeDirect creates path with content, and no other name. O_EXCL makes it refuse an
// existing file, so nothing is replaced. The mode is 0644 before the umask, as the
// temporary file's is. A failure after the file is made removes it, since a partial
// .cairnbook.toml is worse than none.
func writeDirect(path string, content []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	if err := finishFile(f, content); err != nil {
		os.Remove(path)
		return err
	}
	return nil
}

// finishFile writes content to f, makes it durable, and closes it. The first failure is
// the one returned. The file keeps the mode it was created with, so the umask applies.
func finishFile(f *os.File, content []byte) error {
	err := writeContent(f, content)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// syncDir makes the new name durable, where the platform lets a directory be synced. It
// is best effort: the file is already in place when it runs, so a failure is not
// reported as a failed write. It only means a crash could lose the name, which is then
// as if there were no file.
func syncDir(dir string) {
	d, err := os.Open(dir)
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}

// cause returns the error under a path error or a link error, so a message names the
// file that was meant and not a temporary file the caller made.
func cause(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	var le *os.LinkError
	if errors.As(err, &le) {
		return le.Err
	}
	return err
}

// projectContent is the whole text of a new project file: the header, then the keys.
func projectContent(project, server string) ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteString(fileHeader)
	if err := toml.NewEncoder(&buf).Encode(projectFile{Project: project, Server: server}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
