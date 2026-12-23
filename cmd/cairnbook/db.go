package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/djm56/cairnbook/internal/server"
)

// dbUsage is the help for cairnbook db. It goes to stdout when asked for, and to stderr after a usage
// error.
const dbUsage = "Usage: cairnbook db status --db <file>\n\n" +
	"cairnbook db status reports on the server's database and writes nothing to it: the file size and the\n" +
	"WAL size, the page size, page count and free pages, the schema version, and for every table its row\n" +
	"count and its oldest row. Run it as the user that owns the database, for example\n" +
	"sudo -u cairnbook cairnbook db status --db /var/lib/cairnbook/cairnbook.db\n\n" +
	"The server may be running. With a -wal or -shm beside the file the database is read through the WAL, so\n" +
	"commits not yet checkpointed are counted. With neither, it is read as the file alone, and nothing is\n" +
	"left beside it. It never checkpoints, vacuums or changes the file.\n"

// runDB is the command `cairnbook db`: it names the sub-command and hands the rest to it. Only
// `status` exists. Exit codes: 0 when it ran, 1 when it refused or failed, 2 for a usage error. `--help`
// prints to stdout and exits 0.
func runDB(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, dbUsage)
		return 2
	}
	switch args[0] {
	case "-h", "-help", "--help":
		fmt.Fprint(stdout, dbUsage)
		return 0
	case "status":
		return runDBStatus(args[1:], stdout, stderr)
	}
	fmt.Fprintf(stderr, "cairnbook db: unknown sub-command %q; run cairnbook db --help\n", args[0])
	return 2
}

// runDBStatus is `cairnbook db status`: it parses --db and hands the path to server.DBStatus, which
// opens the database read-only, and prints the report. This package names no store (the reach guard).
// Exit codes: 0 when the report is printed, 1 when the run is refused or fails, with nothing on stdout, and
// 2 for a usage error.
func runDBStatus(args []string, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("cairnbook db status", flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	db := fl.String("db", "", "the SQLite file the server keeps its data in (required)")
	if err := fl.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(stdout, dbUsage)
			return 0
		}
		fmt.Fprintf(stderr, "cairnbook db status: %v; run cairnbook db --help for the flags\n", err)
		return 2
	}
	if *db == "" {
		fmt.Fprintf(stderr, "cairnbook db status: needs --db <file>: the database to report on\n")
		return 2
	}
	if fl.NArg() != 0 {
		fmt.Fprintf(stderr, "cairnbook db status: takes no arguments besides --db, got %d: cairnbook db status --db <file>\n", fl.NArg())
		return 2
	}
	rep, err := server.DBStatus(context.Background(), *db)
	if err != nil {
		fmt.Fprintf(stderr, "cairnbook db status: %v\n", err)
		return 1
	}
	if err := rep.WriteText(stdout); err != nil {
		fmt.Fprintf(stderr, "cairnbook db status: write the report: %v\n", err)
		return 1
	}
	return 0
}
