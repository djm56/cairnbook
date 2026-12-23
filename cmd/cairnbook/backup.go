package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/djm56/cairnbook/internal/server"
)

// backupUsage is the help for cairnbook backup. It goes to stdout when asked for, and to stderr after
// a usage error.
const backupUsage = "Usage: cairnbook backup --db <file> <out>\n" +
	"       cairnbook backup prune [--apply] [--keep-daily N] [--keep-weekly N] [--keep-monthly N] <dir>\n\n" +
	"Writes a consistent copy of the server's database to <out>, a new file with mode 0600.\n" +
	"The server may be running. An existing <out> is refused, never written over.\n" +
	"cairnbook backup prune deletes old copies: run cairnbook backup prune --help.\n"

// pruneUsage is the help for cairnbook backup prune.
const pruneUsage = "Usage: cairnbook backup prune [flags] <dir>\n\n" +
	"Applies a keep policy to the copies in <dir> named cairnbook-YYYYMMDDTHHMMSSZ.db, the name the\n" +
	"cron line in docs/DEPLOY.md makes. The time is read from the name. Anything else in <dir>\n" +
	"(pre-upgrade copies, links, folders) is never touched.\n\n" +
	"It keeps the newest copy of each of the most recent UTC days, ISO weeks and months that have\n" +
	"copies, and always the newest copy. It deletes nothing unless --apply is given, and refuses\n" +
	"unless the newest copy opens and passes an integrity check, and <dir> is owned by you and not\n" +
	"writable by group or others.\n\n" +
	"Flags:\n" +
	"  --keep-daily N    days to keep (default 7)\n" +
	"  --keep-weekly N   weeks to keep (default 4)\n" +
	"  --keep-monthly N  months to keep (default 6)\n" +
	"  --apply           delete the copies the policy does not keep (default: a dry run)\n"

// runBackupPrune is `cairnbook backup prune`: it parses the flags, hands the folder to
// server.Prune and prints what it kept and what it deleted. Exit codes: 0 when it ran (a dry run
// included), 1 when it refused or a delete failed, 2 for a usage error.
func runBackupPrune(args []string, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("cairnbook backup prune", flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	daily := fl.Int("keep-daily", 7, "")
	weekly := fl.Int("keep-weekly", 4, "")
	monthly := fl.Int("keep-monthly", 6, "")
	apply := fl.Bool("apply", false, "")
	if err := fl.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(stdout, pruneUsage)
			return 0
		}
		fmt.Fprintf(stderr, "cairnbook backup prune: %v; run cairnbook backup prune --help for the flags\n", err)
		return 2
	}
	if fl.NArg() != 1 {
		fmt.Fprintf(stderr, "cairnbook backup prune: needs one folder, got %d: cairnbook backup prune [flags] <dir>\n", fl.NArg())
		return 2
	}
	if *daily < 0 || *weekly < 0 || *monthly < 0 {
		fmt.Fprintf(stderr, "cairnbook backup prune: the keep counts must be 0 or more\n")
		return 2
	}
	if *daily == 0 && *weekly == 0 && *monthly == 0 {
		fmt.Fprintf(stderr, "cairnbook backup prune: all three keep counts are 0, which would delete every copy: keep at least one day, week or month\n")
		return 2
	}
	rep, err := server.Prune(context.Background(), server.PruneOptions{
		Dir: fl.Arg(0), KeepDaily: *daily, KeepWeekly: *weekly, KeepMonthly: *monthly, Apply: *apply,
	})
	kept, doomed := 0, 0
	for _, e := range rep.Entries {
		if e.Keep {
			kept++
			fmt.Fprintf(stdout, "KEEP    %s  %s\n", e.Name, e.Reason)
			continue
		}
		doomed++
		line := "DELETE  " + e.Name + "  " + e.Reason
		if e.Outcome != "" {
			line += "  [" + e.Outcome + "]"
		}
		fmt.Fprintln(stdout, line)
	}
	if len(rep.Entries) > 0 || err == nil {
		fmt.Fprintf(stdout, "%d copies found: keep %d, delete %d; %d other entries in %s were not touched\n",
			len(rep.Entries), kept, doomed, rep.Skipped, fl.Arg(0))
	}
	if err != nil {
		fmt.Fprintf(stderr, "cairnbook backup prune: %v\n", err)
		return 1
	}
	switch {
	case *apply:
		fmt.Fprintf(stdout, "deleted %d files\n", rep.Deleted)
	case doomed > 0:
		fmt.Fprintf(stdout, "dry run: nothing was deleted; --apply would delete %d files\n", doomed)
	default:
		fmt.Fprintf(stdout, "dry run: nothing was deleted; --apply would delete 0 files\n")
	}
	return 0
}

// runBackup is the sub-command `cairnbook backup` (DESIGN.md §5.2, M2 #74): it names the database
// and the output file, and hands them to server.Backup, which opens the database and writes the
// copy. This package names no store (the reach guard). Exit codes: 0 when the copy is written,
// 1 when it is refused or fails, 2 for a usage error. `--help` prints to stdout and exits 0.
// A first argument of `prune` runs runBackupPrune instead.
func runBackup(args []string, stdout, stderr io.Writer) int {
	// Only a first word of exactly "prune" is the sub-command. `backup --db x prune` still writes a
	// copy to a file named prune.
	if len(args) > 0 && args[0] == "prune" {
		return runBackupPrune(args[1:], stdout, stderr)
	}
	fl := flag.NewFlagSet("cairnbook backup", flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	db := fl.String("db", "", "the SQLite file the server keeps its data in (required)")
	if err := fl.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(stdout, backupUsage)
			return 0
		}
		fmt.Fprintf(stderr, "cairnbook backup: %v; run cairnbook backup --help for the flags\n", err)
		return 2
	}
	if *db == "" {
		fmt.Fprintf(stderr, "cairnbook backup: needs --db <file>: the database to copy\n")
		return 2
	}
	if fl.NArg() != 1 {
		fmt.Fprintf(stderr, "cairnbook backup: needs one output file, got %d: cairnbook backup --db <file> <out>\n", fl.NArg())
		return 2
	}
	out := fl.Arg(0)
	size, err := server.Backup(context.Background(), *db, out)
	if err != nil {
		fmt.Fprintf(stderr, "cairnbook backup: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "backed up %s to %s (%d bytes)\n", *db, out, size)
	return 0
}
