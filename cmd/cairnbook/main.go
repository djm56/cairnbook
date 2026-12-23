// Command cairnbook is the single Cairnbook binary: MCP server, HTTP server, hook
// helper and admin tool (docs/DESIGN.md §5.2). Each job is a sub-command.
package main

import (
	"fmt"
	"io"
	"os"
	"sort"

	"github.com/djm56/cairnbook/internal/cli"
)

// version is set at build time with -ldflags "-X main.version=..." from
// git describe (see the Makefile). A plain go build reports "dev".
var version = "dev"

// command is one sub-command. run receives the arguments after the
// sub-command name and returns the process exit code.
type command struct {
	summary string
	run     func(args []string, stdout, stderr io.Writer) int
}

// commands is filled in init so that help can list it without an
// initialisation cycle. Sub-commands from DESIGN.md §5.2 are added here as
// the phases in docs/PLAN.md build them.
var commands map[string]command

func init() {
	commands = map[string]command{
		"version":   {summary: "Print the cairnbook version", run: runVersion},
		"help":      {summary: "List the sub-commands", run: runHelp},
		"mcp":       {summary: "Serve the MCP tools over stdio, through the Cairnbook server", run: runMCP},
		"init":      {summary: "Write .cairnbook.toml: the project name and the server", run: runInit},
		"export":    {summary: "Print a task, or the project's tasks, as Markdown: export task [id] or export project", run: runExport},
		"hook":      {summary: "Output for a client hook: session-start, pre-compact or stop", run: runHook},
		"enable":    {summary: "Install a client's hooks into the project: enable --agent claude-code [--dry-run]", run: runEnable},
		"status":    {summary: "Show the server, the project and the active task", run: runStatus},
		"task":      {summary: "Read or write a task: task current|get|list|start|update|close, each with --json", run: runTask},
		"step":      {summary: "Add, update or plan the steps of a task: step add|update|plan, each with --json", run: runStep},
		"event":     {summary: "Log an event on a task: event log, with --json", run: runEvent},
		"learning":  {summary: "Propose, list or recommend on learnings: learning add|list|recommend, each with --json", run: runLearning},
		"directive": {summary: "List or propose directives: directive list|propose|proposals, each with --json", run: runDirective},
		"recall":    {summary: "What applies to a goal: recall --goal text [--agent role], with --json", run: runRecall},
		"search":    {summary: "Full-text search of tasks, events, learnings, directives and notes: search --query text, with --json", run: runSearch},
		"prime":     {summary: "The session-start view for an agent with only a shell: prime [--agent role], with --json", run: runPrime},
		"doctor":    {summary: "Check the project file, the server and the connection; changes nothing", run: runDoctor},
		"serve":     {summary: "Run the Cairnbook server: serve --db <file> [--addr host:port]", run: runServe},
		"key":       {summary: "Make, list and revoke API keys: key add|list|revoke --db <file>", run: runKey},
		"user":      {summary: "Make, list, unlock and reset users: user add|list|unlock|reset-password --db <file>", run: runUser},
		"backup":    {summary: "Copy the server's database to a new file: backup --db <file> <out>; delete old copies: backup prune <dir>", run: runBackup},
		"db":        {summary: "Report on the server's database, read-only: db status --db <file>", run: runDB},
		"restore":   {summary: "Replace the server's database from a backup, after a typed confirmation: restore --db <file> <backup>", run: runRestore},
	}
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return 2
	}
	switch args[0] {
	case "-h", "-help", "--help":
		usage(stdout)
		return 0
	case "-v", "-version", "--version":
		return runVersion(nil, stdout, stderr)
	}
	cmd, ok := commands[args[0]]
	if !ok {
		fmt.Fprintf(stderr, "cairnbook: unknown command %q\n\n", args[0])
		usage(stderr)
		return 2
	}
	return cmd.run(args[1:], stdout, stderr)
}

func runVersion(_ []string, stdout, _ io.Writer) int {
	fmt.Fprintf(stdout, "cairnbook %s\n", version)
	return 0
}

func runHelp(_ []string, stdout, _ io.Writer) int {
	usage(stdout)
	return 0
}

func usage(w io.Writer) {
	names := make([]string, 0, len(commands))
	for name := range commands {
		names = append(names, name)
	}
	sort.Strings(names)

	fmt.Fprintln(w, "Usage: cairnbook <command> [arguments]")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Commands:")
	for _, name := range names {
		fmt.Fprintf(w, "  %-10s %s\n", name, commands[name].summary)
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, cli.ExitCodeHelp)
}
