package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/djm56/cairnbook/internal/core"
	"github.com/djm56/cairnbook/internal/identity"
	"github.com/djm56/cairnbook/internal/transcript"
)

// The limits and names of the usage collector (DESIGN §4.1, "Token usage hook"). The ones a test has to change are
// variables.
var (
	// usageDeadline bounds the whole run of the collector, the calls included: the design's one second, well inside
	// the 1.5 seconds SessionEnd allows. It is not hookTimeout, which is five seconds.
	usageDeadline = time.Second
	// usageBatchBytes is the most encoded bytes one usage_report call carries: 512 KiB, half the server's 1 MiB cap.
	usageBatchBytes = 512 << 10
	// usageBatchRecords is the most records one call carries: CONTRACT §4's 500.
	usageBatchRecords = core.MaxUsageRecords
	// usageReadBudget is the most new transcript bytes one run reads, across every file, so a first read of a huge
	// session stays inside the time budget. The rest is read by the next run (DESIGN §4.1, "How it reads"). A line
	// longer than a whole run's budget is skipped to its newline, so it cannot stall the transcript, but only when no
	// byte has been read yet in the run (see usageRun.file). In a SessionEnd sweep that is so only when the session's
	// own file had nothing new, which uses none of the budget; otherwise the line is left in a swept subagent file, and
	// may never be collected when that file's SubagentStop never fired (a known v1 limit, stated in DESIGN §4.1).
	usageReadBudget int64 = 64 << 20
	// usageReadShare is the part of the deadline the reading gets: the deadline divided by this. Reading stops at
	// that time, at the end of the line it is in, and what was read is sent in the time that is left, so a slow
	// read cannot use up the calls' time and leave the offset where it was.
	usageReadShare = 2
)

const (
	// usageClient is the harness the server stores for these records: the client's name, not the agent's (DESIGN §9,
	// question 7).
	usageClient = "claude-code"
	// usageEnvelopeBytes is the size of a usage_report body with no records in it: {"records":[]}.
	usageEnvelopeBytes = len(`{"records":[]}`)
	// usageMetaBytes caps the .meta.json a subagent's file is read beside, for its agent type.
	usageMetaBytes = 64 << 10
)

// usageEvent is the part of Claude Code's hook event that the collector reads (DESIGN §4.1, "What it reads"). It names
// no field that can hold text, so none is ever decoded: the event's last_assistant_message and the like are skipped.
type usageEvent struct {
	SessionID           string `json:"session_id"`
	TranscriptPath      string `json:"transcript_path"`
	HookEventName       string `json:"hook_event_name"`
	AgentID             string `json:"agent_id"`
	AgentType           string `json:"agent_type"`
	AgentTranscriptPath string `json:"agent_transcript_path"`
}

// usageSource is one transcript to read: its path, and for a subagent's file the subagent's id and type, which
// the records of the file take when their own lines name none.
type usageSource struct {
	path      string
	agentID   string
	agentType string
}

// usageTally counts what one run did, so that stderr can say what was dropped or refused. Nothing is printed for a
// run that sent every record and had nothing to drop.
type usageTally struct {
	sent, accepted, updated, ignored, rejected int
	dropped                                    map[string]int // by reason, for a record the collector did not send
	oversizedLines                             int            // lines the reader skipped for being over transcript.MaxLineBytes
	firstRejections                            []string       // "field: reason" of the first few records the server refused
}

// runUsageHook is `cairnbook hook usage`, the plugin's token usage collector (M6.5, phase 8c; DESIGN §4.1). Claude
// Code runs it on Stop, SubagentStop, PreCompact and SessionEnd, and on PreToolUse for step_update and task_close.
// It reads the event on stdin, finds the transcript the event names (a subagent's own file for SubagentStop, the
// session's for the others, and on SessionEnd the session's subagents folder as well), reads the part of it past the
// saved offset, and reports the token counts through the HTTP client's usage_report call, in batches. It sends
// counts and ids and nothing else (CONTRACT §9 item 64): no text, no path, no tool data.
//
// The offset is saved after each batch the server answers, so a failed call leaves it at the last answered batch,
// and a record the server rejects is not sent again. usage = "off" in .cairnbook.toml makes the hook read only that
// file: no stdin, no transcript, no call, no state.
//
// It is the first hook that writes, and like the others it never gets in the way: once its arguments are right it
// exits 0, whatever happens after, and writes nothing to stdout, on success or not. A missing event, no project, no
// server, a refused call, a panic or the deadline puts the reason on stderr. With no CAIRNBOOK_AGENT it makes the
// call as the reserved name core.CollectorAgent (CONTRACT §9 item 79).
func runUsageHook(args []string, stdin io.Reader, _, stderr io.Writer) (code int) {
	const event, nothing = "usage", "no usage reported"
	if len(args) > 0 {
		fmt.Fprintf(stderr, "cairnbook hook %s: takes no arguments, got %q\n", event, args)
		return 2
	}
	defer func() {
		if p := recover(); p != nil {
			fmt.Fprintf(stderr, "cairnbook hook %s: %s: an internal fault: %v\n%s", event, nothing, p, debug.Stack())
			code = 0
		}
	}()
	fail := func(format string, a ...any) int {
		fmt.Fprintf(stderr, "cairnbook hook %s: %s: %s\n", event, nothing, fmt.Sprintf(format, a...))
		return 0
	}
	began := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), usageDeadline)
	defer cancel()

	wd, err := workDir()
	if err != nil {
		return fail("the working directory: %v", err)
	}
	setting, err := identity.ResolveUsage(wd)
	if err != nil {
		fmt.Fprintf(stderr, "cairnbook hook %s: %s; taken as usage = \"on\"\n", event, reason(err))
	}
	if setting == identity.UsageOff {
		return 0
	}
	raw, err := io.ReadAll(io.LimitReader(stdin, 1<<20))
	if err != nil {
		return fail("reading the event: %v", err)
	}
	var ev usageEvent
	if err := json.Unmarshal(raw, &ev); err != nil {
		return fail("the event is not JSON: %v", err)
	}
	sources, err := usageSourcesFor(ev)
	if err != nil {
		return fail("%v", err)
	}
	store, err := openUsageStore()
	if err != nil {
		return fail("no folder for the offset files: %v", err)
	}
	if ev.HookEventName == "SessionEnd" {
		if _, err := store.sweep(time.Now()); err != nil {
			fmt.Fprintf(stderr, "cairnbook hook %s: old offset files were not all removed: %v\n", event, err)
		}
	}

	t, err := dial(wd, usageDeadline)
	if err != nil {
		return fail("%s", reason(err))
	}
	caller, _ := core.CallerFrom(t.ctx)
	caller.Client = usageClient
	caller.Agent = t.role
	if caller.Agent == "" {
		caller.Agent = core.CollectorAgent // the one named exception to CONTRACT §1.1 (item 79)
	}
	r := &usageRun{
		ctx:    core.WithCaller(ctx, caller),
		svc:    t.svc,
		store:  store,
		ev:     ev,
		stderr: stderr,
		budget: usageReadBudget,
		readBy: began.Add(usageDeadline / time.Duration(usageReadShare)),
		tally:  usageTally{dropped: map[string]int{}},
	}
	for _, src := range sources {
		if !r.file(src) {
			break
		}
	}
	r.report(event)
	return 0
}

// usageSourcesFor lists the transcripts an event asks the collector to read, each checked: an absolute path to a
// regular file (not a link) that ends in .jsonl. SubagentStop names the subagent's own file; every other event names
// the session's. On SessionEnd the session's subagents folder is swept too, so a subagent whose SubagentStop never
// fired is still read (DESIGN §9, "Checks left to 8c"). The error is for the file the event names itself; a file
// found by the sweep that fails the check is skipped.
func usageSourcesFor(ev usageEvent) ([]usageSource, error) {
	var out []usageSource
	if ev.HookEventName == "SubagentStop" {
		if why := usagePathFault(ev.AgentTranscriptPath); why != "" {
			return nil, fmt.Errorf("agent_transcript_path: %s", why)
		}
		return append(out, usageSource{path: ev.AgentTranscriptPath, agentID: ev.AgentID, agentType: ev.AgentType}), nil
	}
	if why := usagePathFault(ev.TranscriptPath); why != "" {
		return nil, fmt.Errorf("transcript_path: %s", why)
	}
	out = append(out, usageSource{path: ev.TranscriptPath})
	if ev.HookEventName == "SessionEnd" {
		out = append(out, subagentSources(ev.TranscriptPath)...)
	}
	return out, nil
}

// usagePathFault returns why path may not be read as a transcript, or "" when it may: it must be absolute, end in
// .jsonl, and name a regular file, not a link. The reason never names the path.
func usagePathFault(path string) string {
	switch {
	case path == "":
		return "the event gives no path"
	case !filepath.IsAbs(path):
		return "the path is not absolute"
	case !strings.HasSuffix(path, ".jsonl"):
		return "the path does not end in .jsonl"
	}
	info, err := os.Lstat(path)
	switch {
	case err != nil:
		return "the file cannot be read"
	case !info.Mode().IsRegular():
		return "the path is not a regular file"
	}
	return ""
}

// subagentSources lists the subagent transcripts of the session whose own file is at sessionPath: the
// agent-<id>.jsonl files directly in <session file without .jsonl>/subagents, in name order. A subagent's id is
// the part of the file name after "agent-", and its type is read from the agent-<id>.meta.json beside it, which
// is the one field of that file that is read. A folder that is missing or unreadable gives none.
func subagentSources(sessionPath string) []usageSource {
	dir := filepath.Join(strings.TrimSuffix(sessionPath, ".jsonl"), "subagents")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []usageSource
	for _, e := range entries {
		name := e.Name()
		if !e.Type().IsRegular() || !strings.HasPrefix(name, "agent-") || !strings.HasSuffix(name, ".jsonl") {
			continue
		}
		id := strings.TrimSuffix(strings.TrimPrefix(name, "agent-"), ".jsonl")
		out = append(out, usageSource{
			path:      filepath.Join(dir, name),
			agentID:   id,
			agentType: subagentType(filepath.Join(dir, "agent-"+id+".meta.json")),
		})
	}
	return out
}

// subagentType returns the agentType of a subagent's .meta.json, or "" when the file is missing, too large, not
// JSON or names none. Only that one field is decoded.
func subagentType(metaPath string) string {
	f, err := os.Open(metaPath)
	if err != nil {
		return ""
	}
	defer f.Close()
	var meta struct {
		AgentType string `json:"agentType"`
	}
	if err := json.NewDecoder(io.LimitReader(f, usageMetaBytes)).Decode(&meta); err != nil {
		return ""
	}
	return meta.AgentType
}

// usageRun is the state of one run of the collector.
type usageRun struct {
	ctx    context.Context // carries the caller (project, agent, client) and the deadline
	svc    core.Service
	store  usageStore
	ev     usageEvent
	stderr io.Writer
	budget int64     // new transcript bytes the run may still read
	readBy time.Time // when reading stops, at the end of the line it is in; the calls get the time after it
	began  bool      // a file has been started: from then on a late run reads no further file
	tally  usageTally
}

// untilReader passes r through until the time by. From then on it delivers up to the end of the line it is in, the
// first newline it meets, and then reports the end of the input, so the scan above it keeps every whole line read so
// far and always completes at least the line in hand: a slow read makes progress and never repeats the same read.
type untilReader struct {
	r        io.Reader
	by       time.Time
	stopping bool // by has passed: stop at the next newline
	done     bool // the newline was delivered: nothing more
}

// Read implements io.Reader. After by it returns the bytes up to and including the first newline, and the bytes the
// underlying reader gave after it are dropped, which is safe because the caller's offsets come from what it consumed.
func (u *untilReader) Read(p []byte) (int, error) {
	if u.done {
		return 0, io.EOF
	}
	if !u.stopping && !time.Now().Before(u.by) {
		u.stopping = true
	}
	n, err := u.r.Read(p)
	if u.stopping {
		if i := bytes.IndexByte(p[:n], '\n'); i >= 0 {
			u.done = true
			return i + 1, nil
		}
	}
	return n, err
}

// skipLine finds the newline that ends the line which runs on past from, scanning the file from there without
// keeping anything, and returns the offset just after it. It returns false when the file ends first (the line is
// still being written) or the run's deadline passes.
func (r *usageRun) skipLine(f *os.File, from, size int64) (int64, bool) {
	buf := make([]byte, 64<<10)
	for pos := from; pos < size; {
		if r.ctx.Err() != nil {
			return 0, false
		}
		n, err := f.ReadAt(buf, pos)
		if i := bytes.IndexByte(buf[:n], '\n'); i >= 0 {
			return pos + int64(i) + 1, true
		}
		pos += int64(n)
		if err != nil {
			break
		}
	}
	return 0, false
}

// usageItem is a record ready to send, with the offset to save once the server has answered for it.
type usageItem struct {
	rec core.UsageRecord
	end int64 // the record's transcript.Usage.EndOffset
	n   int   // the record's encoded size in bytes, with its comma
}

// file reads the new part of one transcript and reports it. It returns false when the run should stop, because the
// server did not answer or the deadline passed, and true to go on to the next file. A file that cannot be read is
// said so on stderr and skipped.
//
// The records are sent in file order, in batches of at most usageBatchRecords records and usageBatchBytes encoded
// bytes. After each batch the server answers, the offset saved is the end offset of the batch's last record. When
// every batch has been answered, it is the reader's own end of the last whole line, so that lines which made no
// record are not read again. A call that fails stops the run with the offset where the last answered batch put it.
func (r *usageRun) file(src usageSource) bool {
	if r.ctx.Err() != nil {
		fmt.Fprintf(r.stderr, "cairnbook hook usage: the deadline of %s passed: the rest is read by the next run\n", usageDeadline)
		return false
	}
	if r.budget <= 0 {
		return false // this run's reading is spent: the next run takes the rest
	}
	f, err := os.Open(src.path)
	if err != nil {
		fmt.Fprintf(r.stderr, "cairnbook hook usage: a transcript cannot be opened; skipped\n")
		return true
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		fmt.Fprintf(r.stderr, "cairnbook hook usage: a transcript is not a regular file; skipped\n")
		return true
	}
	start, why := r.store.start(f, info.Size())
	if why != "" {
		fmt.Fprintf(r.stderr, "cairnbook hook usage: %s: reading from the start; the server ignores what it has\n", why)
	}
	if start >= info.Size() {
		return true // nothing new
	}

	if r.began && !time.Now().Before(r.readBy) {
		return true // the reading time is spent: the next run takes this file
	}
	r.began = true
	section := min(r.budget, info.Size()-start)
	res, err := transcript.Scan(&untilReader{r: io.NewSectionReader(f, start, section), by: r.readBy}, start)
	if err != nil {
		fmt.Fprintf(r.stderr, "cairnbook hook usage: reading a transcript failed part way; what was read is sent\n")
	}
	// No whole line in a section that was cut short by the budget, and the budget was the whole run's: the line is
	// longer than any run can read, so it would stall the transcript for good. Skip to its newline and go on.
	if err == nil && res.Offset == start && section < info.Size()-start && r.budget >= usageReadBudget {
		if next, ok := r.skipLine(f, start+section, info.Size()); ok {
			res.Offset = next
			res.Oversized++
		}
	}
	r.budget -= res.Offset - start
	r.tally.oversizedLines += res.Oversized

	items := r.items(res.Records, src)
	last := start
	for len(items) > 0 {
		n, size := 0, usageEnvelopeBytes
		for n < len(items) && n < usageBatchRecords && size+items[n].n <= usageBatchBytes {
			size += items[n].n
			n++
		}
		batch := items[:n] // n is at least 1: a record over the batch limit was dropped in items
		items = items[n:]
		recs := make([]core.UsageRecord, len(batch))
		for i, it := range batch {
			recs[i] = it.rec
		}
		ans, err := r.svc.UsageReport(r.ctx, core.UsageReportRequest{Records: recs})
		if err != nil {
			fmt.Fprintf(r.stderr, "cairnbook hook usage: no usage reported past this batch: %s\n", reason(err))
			return false
		}
		r.tally.sent += len(batch)
		r.tally.accepted += ans.Accepted
		r.tally.updated += ans.Updated
		r.tally.ignored += ans.Ignored
		r.tally.rejected += ans.Rejected
		for _, e := range ans.Errors {
			if len(r.tally.firstRejections) < 3 {
				r.tally.firstRejections = append(r.tally.firstRejections, e.Field+" "+e.Reason)
			}
		}
		// The server answered, so every record of the batch counts as done, rejected ones included: a rejected
		// record is counted and never sent again, since the offset moves past it.
		last = batch[len(batch)-1].end
		if err := r.store.save(f, last); err != nil {
			fmt.Fprintf(r.stderr, "cairnbook hook usage: the offset was not saved: %v\n", err)
		}
	}
	if res.Offset > last {
		if err := r.store.save(f, res.Offset); err != nil {
			fmt.Fprintf(r.stderr, "cairnbook hook usage: the offset was not saved: %v\n", err)
		}
	}
	return true
}

// items turns the reader's records into the records to send, in order. A record the collector's own checks refuse
// is dropped and counted by reason, and so is one whose encoded size alone is over the batch limit, so no record
// can make a whole call invalid and stall its transcript.
func (r *usageRun) items(records []transcript.Usage, src usageSource) []usageItem {
	var out []usageItem
	for _, u := range records {
		rec, bad := r.recordFor(u, src)
		if bad != "" {
			r.tally.dropped[bad]++
			continue
		}
		enc, err := json.Marshal(rec)
		if err != nil {
			r.tally.dropped["not encodable"]++
			continue
		}
		n := len(enc) + 1 // the comma between records
		if usageEnvelopeBytes+n > usageBatchBytes {
			r.tally.dropped["record over the batch limit"]++
			continue
		}
		out = append(out, usageItem{rec: rec, end: u.EndOffset, n: n})
	}
	return out
}

// recordFor builds the usage_report record for one reader record, and repeats the server's cheap field checks
// (CONTRACT §4) so a record that would be refused is dropped here and saves a round trip. bad is "" for a good
// record, and otherwise the reason it is dropped. The server checks every record on its own all the same.
//
// The session id is the line's own, and the event's when the line has none. A record's agent id is the line's, or
// the file's; its agent type is the file's (the event's, for SubagentStop). A line with a cache-write total and no
// split is sent with the whole total as the 5 minute count, the default lifetime.
func (r *usageRun) recordFor(u transcript.Usage, src usageSource) (rec core.UsageRecord, bad string) {
	sessionID := u.SessionID
	if sessionID == "" {
		sessionID = r.ev.SessionID
	}
	agentID, agentType := u.AgentID, ""
	if agentID == "" {
		agentID = src.agentID
	}
	if agentID != "" {
		agentType = src.agentType
	}
	for _, t := range []struct {
		name, value string
		required    bool
	}{
		{"message id", u.MessageID, true}, {"model", u.Model, true}, {"session id", sessionID, true},
		{"agent id", agentID, false}, {"agent type", agentType, false},
	} {
		if why := usageTextFault(t.value, t.required); why != "" {
			return rec, t.name + " " + why
		}
	}
	w5, w1 := u.CacheWrite5m, u.CacheWrite1h
	if w5 == 0 && w1 == 0 {
		w5 = u.CacheWrite
	}
	for _, c := range []struct {
		name string
		n    int64
	}{{"input", u.Input}, {"output", u.Output}, {"cache read", u.CacheRead}, {"cache write 5m", w5}, {"cache write 1h", w1}} {
		if c.n < 0 || c.n > core.MaxUsageCount {
			return rec, c.name + " count out of range"
		}
	}
	switch {
	case u.Timestamp == "":
		return rec, "time is missing"
	case len(u.Timestamp) > core.MaxUsageTimeBytes:
		// Checked before the parse, as the server does: Go's parser accepts a fraction of any length.
		return rec, "time is over 64 bytes"
	}
	if at, err := time.Parse(time.RFC3339Nano, u.Timestamp); err != nil || at.UTC().Year() < 1 || at.UTC().Year() > 9999 {
		return rec, "time is not RFC 3339"
	}
	return core.UsageRecord{
		MessageID: u.MessageID, Model: u.Model, SessionID: sessionID, AgentID: agentID, AgentType: agentType,
		InputTokens: core.NewCount(u.Input), OutputTokens: core.NewCount(u.Output), CacheReadTokens: core.NewCount(u.CacheRead),
		CacheWrite5mTokens: core.NewCount(w5), CacheWrite1hTokens: core.NewCount(w1),
		OccurredAt: u.Timestamp,
	}, ""
}

// usageTextFault returns why a text field of a usage record would be refused, or "" when it passes: required text is
// not empty, and any text is at most core.MaxUsageTextBytes bytes, holds no control character, and has no space at
// either end. It mirrors the server's rule (CONTRACT §4).
func usageTextFault(s string, required bool) string {
	switch {
	case s == "":
		if required {
			return "is missing"
		}
		return ""
	case len(s) > core.MaxUsageTextBytes:
		return "is over 200 bytes"
	case strings.IndexFunc(s, unicode.IsControl) >= 0:
		return "has a control character"
	case strings.TrimSpace(s) != s:
		return "has a space at an end"
	}
	return ""
}

// report writes what a run dropped, had refused or skipped to stderr, in counts only. It writes nothing for a run
// with nothing to say, so a clean run is silent.
func (r *usageRun) report(event string) {
	t := r.tally
	var parts []string
	if n := len(t.dropped); n > 0 {
		reasons := make([]string, 0, n)
		total := 0
		for why, c := range t.dropped {
			reasons = append(reasons, fmt.Sprintf("%d: %s", c, why))
			total += c
		}
		sort.Strings(reasons)
		parts = append(parts, fmt.Sprintf("dropped %d records on the client (%s)", total, strings.Join(reasons, "; ")))
	}
	if t.rejected > 0 {
		parts = append(parts, fmt.Sprintf("the server rejected %d records, which are not sent again (first: %s)", t.rejected, strings.Join(t.firstRejections, "; ")))
	}
	if t.oversizedLines > 0 {
		parts = append(parts, fmt.Sprintf("skipped %d transcript lines over %d bytes", t.oversizedLines, transcript.MaxLineBytes))
	}
	if len(parts) > 0 {
		fmt.Fprintf(r.stderr, "cairnbook hook %s: %s\n", event, strings.Join(parts, "; "))
	}
}
