package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"text/tabwriter"

	"github.com/djm56/cairnbook/internal/core"
	"github.com/djm56/cairnbook/internal/server"
)

// userUsage is the help for cairnbook user. It goes to stdout when asked for, and to stderr after
// a usage error.
const userUsage = `Usage: cairnbook user <action> --db <file> [flags]

  cairnbook user add <username> --db <file> (--admin | --role admin|operator|viewer) (--password-stdin | --generate)
  cairnbook user list --db <file>
  cairnbook user unlock <username> --db <file>
  cairnbook user reset-password <username> --db <file>

user add makes a user. A password is never a flag or an argument: --password-stdin reads one
line piped in on standard input (a terminal is refused, so a password is never shown as it is
typed), and --generate makes a one-time password that the first sign-in forces a change of. Give
exactly one of the two. --admin makes an admin, who takes every key that has no
owner. The one-time password a command prints is shown once, on stdout, and cannot be shown again.
user unlock clears the timed lock only; a hold is lifted by user reset-password, which makes a new
one-time password and ends the user's sessions.

These commands act on the database the server keeps its data in, for the systemd unit in
docs/deploy /var/lib/cairnbook/cairnbook.db. They are not reachable over the network.
`

// userInput is where --password-stdin reads the password: stdin. A test sets it to a reader it
// controls.
var userInput io.Reader = os.Stdin

// maxPasswordLine bounds what --password-stdin reads. A password is at most 128 bytes (DESIGN
// §5.6.2), so a longer line is refused by the policy whatever is cut off here.
const maxPasswordLine = 1024

// runUser is the sub-command `cairnbook user` (DESIGN.md §5.6.11): it makes, lists, unlocks and
// resets the users of a server's database. It parses the flags and hands them to the server
// package, which opens the database, so this package names no store (the reach guard). Exit codes:
// 0 when the action is done, 1 when the database or a rule refuses it, 2 for a usage error.
// `--help` prints to stdout and exits 0. No message repeats an argument, and no password is ever a
// flag; the only secret any action prints is a one-time password, once, on stdout.
func runUser(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, userUsage)
		return 2
	}
	switch args[0] {
	case "add":
		return runUserAdd(args[1:], stdout, stderr)
	case "list":
		return runUserList(args[1:], stdout, stderr)
	case "unlock":
		return runUserUnlock(args[1:], stdout, stderr)
	case "reset-password":
		return runUserReset(args[1:], stdout, stderr)
	case "-h", "-help", "--help", "help":
		fmt.Fprint(stdout, userUsage)
		return 0
	}
	// The message names no action: a secret pasted in this position must not be echoed.
	fmt.Fprintln(stderr, "cairnbook user: unknown action: use add, list, unlock or reset-password; run cairnbook user --help")
	return 2
}

// userParse parses the arguments of one user action. fl holds the flags the action defines, and
// --db is added here. A username, when the action takes one (named is true), may come before or
// after the flags and is returned; exactly one is required then, and none is allowed otherwise.
// It returns the username, the --db value and the exit code to stop with, or -1 to go on. Help
// prints the usage to stdout. The messages name no argument and no flag the person typed: the flag
// package builds its parse error from the token it did not recognise, and a secret pasted in the
// wrong place is such a token, so that error is replaced rather than printed.
func userParse(action string, args []string, stdout, stderr io.Writer, fl *flag.FlagSet, named bool) (name, db string, code int) {
	fl.SetOutput(io.Discard)
	fl.StringVar(&db, "db", "", "")
	var positional []string
	rest := args
	for {
		if err := fl.Parse(rest); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				fmt.Fprint(stdout, userUsage)
				return "", "", 0
			}
			fmt.Fprintf(stderr, "cairnbook user %s: a flag is not recognised, or has no value; run cairnbook user --help for the flags\n", action)
			return "", "", 2
		}
		if fl.NArg() == 0 {
			break
		}
		positional = append(positional, fl.Arg(0))
		rest = fl.Args()[1:]
	}
	switch {
	case named && len(positional) == 0:
		fmt.Fprintf(stderr, "cairnbook user %s: needs a username\n", action)
		return "", "", 2
	case len(positional) > 1 || (!named && len(positional) == 1):
		fmt.Fprintf(stderr, "cairnbook user %s: takes one username and flags only; run cairnbook user --help for the flags\n", action)
		return "", "", 2
	}
	if db == "" {
		fmt.Fprintf(stderr, "cairnbook user %s: needs --db <file>: the database the server keeps its data in; the systemd unit's is %s\n", action, unitDatabase)
		return "", "", 2
	}
	if named {
		name = positional[0]
	}
	return name, db, -1
}

// readPasswordLine reads one line of a password from r: up to maxPasswordLine bytes, with the
// line ending (\n or \r\n) removed and nothing else trimmed, since a password is judged exactly as
// typed. A read that ends with no line, an empty input, gives the empty password, which the policy
// refuses. The error never holds what was read.
func readPasswordLine(r io.Reader) (string, error) {
	line, err := bufio.NewReader(io.LimitReader(r, maxPasswordLine)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", errors.New("could not read the password from standard input")
	}
	line = strings.TrimSuffix(line, "\n")
	return strings.TrimSuffix(line, "\r"), nil
}

// printSecret writes the one-time password and a newline to stdout. A write to a closed stdout
// pipe makes the Go runtime send SIGPIPE, which would end the process before the caller can say what
// happened to the password; ignoring it for this one write makes the write return an error instead.
// The ignore is reset straight after.
func printSecret(stdout io.Writer, secret string) error {
	signal.Ignore(syscall.SIGPIPE)
	_, err := fmt.Fprintln(stdout, secret)
	signal.Reset(syscall.SIGPIPE)
	return err
}

// runUserAdd is `cairnbook user add`: it makes a user, and with --generate prints the one-time
// password once on stdout and warns on stderr that it is shown once. The password is read from
// standard input with --password-stdin and is never a flag. Exactly one of the two is required,
// and exactly one of --admin and --role, so no account is made with no password or no role.
//
// When the one-time password cannot be written to stdout, the user was made and no one has seen the
// password: the command exits 1 and says so, and cairnbook user reset-password makes a new one. A
// database that add creates is named on stderr, so a mistyped path that makes one is visible.
func runUserAdd(args []string, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("cairnbook user add", flag.ContinueOnError)
	admin := fl.Bool("admin", false, "")
	role := fl.String("role", "", "")
	fromStdin := fl.Bool("password-stdin", false, "")
	generate := fl.Bool("generate", false, "")
	name, db, code := userParse("add", args, stdout, stderr, fl, true)
	if code >= 0 {
		return code
	}
	switch {
	case *admin && *role != "" && *role != "admin":
		fmt.Fprintln(stderr, "cairnbook user add: --admin and --role name different roles: give one of them")
		return 2
	case !*admin && *role == "":
		fmt.Fprintln(stderr, "cairnbook user add: needs --admin or --role admin|operator|viewer")
		return 2
	case *fromStdin == *generate:
		fmt.Fprintln(stderr, "cairnbook user add: needs exactly one of --password-stdin and --generate")
		return 2
	}
	r := *role
	if *admin {
		r = "admin"
	}
	if r != "admin" && r != "operator" && r != "viewer" {
		fmt.Fprintln(stderr, "cairnbook user add: --role must be admin, operator or viewer")
		return 2
	}
	req := core.ServerUserCreateRequest{Username: name, Role: r, Generate: *generate}
	if *fromStdin {
		// Nothing here can read a line without echoing it, and a typed password would stay in
		// the terminal's scrollback and in any tmux or screen log. So a terminal is refused, as
		// restore refuses one that is not (operator decision 2026-12-19). Nothing is read, and no
		// database is opened.
		if stdinIsTerminal() {
			fmt.Fprintln(stderr, "cairnbook user add: --password-stdin needs the password piped in, not typed at a terminal, where it would be shown: pipe it in, or use --generate")
			return 1
		}
		pw, err := readPasswordLine(userInput)
		if err != nil {
			fmt.Fprintf(stderr, "cairnbook user add: %v\n", err)
			return 1
		}
		req.Password = pw
	}
	_, statErr := os.Stat(db)
	created := errors.Is(statErr, fs.ErrNotExist)
	res, err := server.AddUser(context.Background(), db, req)
	// The database is made before the rules run, so a refusal can leave an empty one: say so, so a
	// mistyped path that made one is visible.
	if _, serr := os.Stat(db); created && serr == nil {
		fmt.Fprintf(stderr, "cairnbook user add: created %s\n", db)
	}
	if err != nil {
		fmt.Fprintf(stderr, "cairnbook user add: %v\n", err)
		return 1
	}
	if res.Role == "admin" {
		fmt.Fprintf(stderr, "cairnbook user add: the admin now owns %d key(s) that had no owner\n", res.KeysClaimed)
	}
	if !*generate {
		fmt.Fprintf(stderr, "cairnbook user add: made the %s %s\n", res.Role, res.Username)
		return 0
	}
	if werr := printSecret(stdout, res.OneTimePassword); werr != nil {
		fmt.Fprintf(stderr, "cairnbook user add: the user was made, but the one-time password could not be shown (%v): make a new one with cairnbook user reset-password\n", werr)
		return 1
	}
	fmt.Fprintf(stderr, "cairnbook user add: made the %s %s: the one-time password is shown once above: pass it on now, it cannot be shown again; it is good for 24 hours and one sign-in, and the first sign-in must set a new password\n", res.Role, res.Username)
	return 0
}

// runUserList is `cairnbook user list`: each user's name, role, state, the end of a timed lock,
// whether the account is held, and whether a password change is forced. No hash, password or
// one-time password is printed, since the list does not hold them.
func runUserList(args []string, stdout, stderr io.Writer) int {
	_, db, code := userParse("list", args, stdout, stderr, flag.NewFlagSet("cairnbook user list", flag.ContinueOnError), false)
	if code >= 0 {
		return code
	}
	users, err := server.ListUsers(context.Background(), db)
	if err != nil {
		fmt.Fprintf(stderr, "cairnbook user list: %v\n", err)
		return 1
	}
	yesNo := func(b bool) string {
		if b {
			return "yes"
		}
		return "no"
	}
	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "USERNAME\tROLE\tSTATE\tLOCKED UNTIL\tHELD\tMUST CHANGE")
	for _, u := range users {
		state := "enabled"
		if u.Disabled {
			state = "disabled"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", u.Username, u.Role, state, keyTime(u.LockedUntil), yesNo(u.Held), yesNo(u.MustChange))
	}
	if err := tw.Flush(); err != nil {
		fmt.Fprintf(stderr, "cairnbook user list: write the list: %v\n", err)
		return 1
	}
	if len(users) == 0 {
		fmt.Fprintln(stderr, "cairnbook user list: no users: make the first admin with cairnbook user add --admin")
	}
	return 0
}

// runUserUnlock is `cairnbook user unlock`: it clears the timed lock of the named user. A hold is
// left in place, and the message says so when the account is held.
func runUserUnlock(args []string, stdout, stderr io.Writer) int {
	name, db, code := userParse("unlock", args, stdout, stderr, flag.NewFlagSet("cairnbook user unlock", flag.ContinueOnError), true)
	if code >= 0 {
		return code
	}
	res, err := server.UnlockUser(context.Background(), db, name)
	if err != nil {
		fmt.Fprintf(stderr, "cairnbook user unlock: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "unlocked %s: the timed lock is cleared\n", name)
	if res.Held {
		fmt.Fprintln(stderr, "cairnbook user unlock: the account is on hold, which unlock leaves in place: cairnbook user reset-password lifts it")
	}
	return 0
}

// runUserReset is `cairnbook user reset-password`: it makes a new one-time password for the named
// user, prints it once on stdout, and warns on stderr that it is shown once. The reset ends the
// user's sessions and lifts a hold. When the password cannot be written to stdout, the reset
// stands and no one has seen it: the command exits 1 and says so, and running it again makes a new
// password.
func runUserReset(args []string, stdout, stderr io.Writer) int {
	name, db, code := userParse("reset-password", args, stdout, stderr, flag.NewFlagSet("cairnbook user reset-password", flag.ContinueOnError), true)
	if code >= 0 {
		return code
	}
	res, err := server.ResetPassword(context.Background(), db, name)
	if err != nil {
		fmt.Fprintf(stderr, "cairnbook user reset-password: %v\n", err)
		return 1
	}
	if werr := printSecret(stdout, res.OneTimePassword); werr != nil {
		fmt.Fprintf(stderr, "cairnbook user reset-password: a new one-time password was made, but it could not be shown (%v): run the command again to make another\n", werr)
		return 1
	}
	fmt.Fprintf(stderr, "cairnbook user reset-password: the one-time password is shown once above: pass it on now, it cannot be shown again; it is good for 24 hours and one sign-in, and the first sign-in must set a new password. The user's sessions ended (%d)", res.SessionsEnded)
	if res.HoldLifted {
		fmt.Fprint(stderr, "; the hold was lifted")
	}
	fmt.Fprintln(stderr)
	return 0
}
