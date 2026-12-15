// Command tokenscan is a development tool for the token usage spike (issue #325, phase 8a). It is not part of the
// cairnbook command. It reads Claude Code transcripts with internal/transcript and prints counts only: per-model
// token totals and line, id, duplicate and malformed counts. It never prints transcript text.
//
// Usage:
//
//	tokenscan [-offset N] [-subagents DIR] [-each] [FILE]
//
// FILE is a transcript. -subagents names a folder; every agent-*.jsonl in it (not below it) is read too, and the
// folder's records are summed together. -offset applies to FILE only. -each also prints one block for every file
// in the folder. At least one of FILE and -subagents is needed.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/djm56/cairnbook/internal/transcript"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run is main without the process exit, so it can be tested. It returns the exit code: 0 on success, 2 for a bad
// command line, 1 when a file could not be read.
func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("tokenscan", flag.ContinueOnError)
	fs.SetOutput(stderr)
	offset := fs.Int64("offset", 0, "byte offset in FILE to start reading at")
	subDir := fs.String("subagents", "", "folder whose agent-*.jsonl files are read as well")
	each := fs.Bool("each", false, "with -subagents, print a block for every file as well as the sum")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 1 || (fs.NArg() == 0 && *subDir == "") {
		fmt.Fprintln(stderr, "usage: tokenscan [-offset N] [-subagents DIR] [-each] [FILE]")
		return 2
	}

	start := time.Now()
	if fs.NArg() == 1 {
		path := fs.Arg(0)
		st, err := os.Stat(path)
		if err != nil {
			fmt.Fprintln(stderr, "tokenscan:", err)
			return 1
		}
		t0 := time.Now()
		res, err := transcript.Read(path, *offset)
		if err != nil {
			fmt.Fprintln(stderr, "tokenscan:", err)
			return 1
		}
		printBlock(stdout, "file", st.Size(), *offset, time.Since(t0), res)
	}

	if *subDir != "" {
		if code := scanDir(stdout, stderr, *subDir, *each); code != 0 {
			return code
		}
	}
	fmt.Fprintf(stdout, "total wall time: %s\n", time.Since(start).Round(time.Millisecond))
	return 0
}

// scanDir reads every agent-*.jsonl directly inside dir, prints the sum of their records, and with each also a
// block per file. It also counts message ids that appear in more than one file, since summing across files would
// count such a reply twice. It returns 0, or 1 when the folder or a file could not be read.
func scanDir(stdout, stderr io.Writer, dir string, each bool) int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		fmt.Fprintln(stderr, "tokenscan:", err)
		return 1
	}
	t0 := time.Now()
	var sum transcript.Result
	var all []transcript.Usage
	var size int64
	files := 0
	idFiles := map[string]int{} // message id -> number of files holding it
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasPrefix(name, "agent-") || !strings.HasSuffix(name, ".jsonl") {
			continue
		}
		path := filepath.Join(dir, name)
		st, err := os.Stat(path)
		if err != nil {
			fmt.Fprintln(stderr, "tokenscan:", err)
			return 1
		}
		ft := time.Now()
		res, err := transcript.Read(path, 0)
		if err != nil {
			fmt.Fprintln(stderr, "tokenscan:", err)
			return 1
		}
		if each {
			printBlock(stdout, name, st.Size(), 0, time.Since(ft), res)
		}
		files++
		size += st.Size()
		sum.Lines += res.Lines
		sum.Assistant += res.Assistant
		sum.Duplicates += res.Duplicates
		sum.Conflicts += res.Conflicts
		sum.Synthetic += res.Synthetic
		sum.NoUsage += res.NoUsage
		sum.Malformed += res.Malformed
		sum.Oversized += res.Oversized
		for _, r := range res.Records {
			idFiles[r.MessageID]++
		}
		all = append(all, res.Records...)
	}
	sum.Records = all
	cross := 0
	for _, n := range idFiles {
		if n > 1 {
			cross++
		}
	}
	printBlock(stdout, fmt.Sprintf("subagents: %d files", files), size, 0, time.Since(t0), sum)
	fmt.Fprintf(stdout, "  ids found in more than one file: %d\n", cross)
	return 0
}

// printBlock prints one result: sizes, counts and per-model totals, in model-name order. It prints no text from
// the transcript, and the label is a file name or a count the tool chose.
func printBlock(w io.Writer, label string, size, offset int64, took time.Duration, res transcript.Result) {
	fmt.Fprintf(w, "== %s\n", label)
	fmt.Fprintf(w, "  file size: %d bytes, read from offset %d, next offset %d, read time %s\n", size, offset, res.Offset, took.Round(time.Microsecond))
	fmt.Fprintf(w, "  lines %d, assistant lines counted %d, distinct ids %d, duplicate lines %d, duplicates differing %d\n",
		res.Lines, res.Assistant, len(res.Records), res.Duplicates, res.Conflicts)
	fmt.Fprintf(w, "  skipped: synthetic %d, no usage %d, malformed %d, oversized %d\n", res.Synthetic, res.NoUsage, res.Malformed, res.Oversized)
	totals := transcript.SumByModel(res.Records)
	models := make([]string, 0, len(totals))
	for m := range totals {
		models = append(models, m)
	}
	sort.Strings(models)
	for _, m := range models {
		t := totals[m]
		fmt.Fprintf(w, "  model %s: messages %d, input %d, output %d, cache-read %d, cache-write %d (5m %d, 1h %d)\n",
			m, t.Messages, t.Input, t.Output, t.CacheRead, t.CacheWrite, t.CacheWrite5m, t.CacheWrite1h)
	}
}
