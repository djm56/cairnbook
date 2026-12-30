package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/api"
	"github.com/djm56/cairnbook/internal/core"
	"github.com/djm56/cairnbook/internal/store"
)

// The tests of `cairnbook hook usage` (M6.5, 8c). Every transcript in them is synthetic: its text is placeholders, and
// some of it is a marker that must never reach a request body.

// usageCall is one usage_report request as the test server saw it.
type usageCall struct {
	body   []byte
	agent  string // the X-Cairnbook-Agent header
	client string // the X-Cairnbook-Client header
}

// records decodes the call's records.
func (c usageCall) records(t *testing.T) []map[string]any {
	t.Helper()
	var req struct {
		Records []map[string]any `json:"records"`
	}
	if err := json.Unmarshal(c.body, &req); err != nil {
		t.Fatalf("the request body is not a usage_report: %v", err)
	}
	return req.Records
}

// ids returns the message ids of the call's records, in order.
func (c usageCall) ids(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, r := range c.records(t) {
		out = append(out, r["message_id"].(string))
	}
	return out
}

// usageServer is a real core.Local behind the API handlers that records every usage_report call. intercept, when it is
// set, may answer a call itself: it gets the call's number, from 1, and returns true once it has written the answer.
type usageServer struct {
	mu        sync.Mutex
	calls     []usageCall
	intercept func(n int, w http.ResponseWriter) bool
}

// count is how many usage_report calls the server has seen.
func (s *usageServer) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.calls)
}

// call returns the i-th call, from 0, failing the test when there is none.
func (s *usageServer) call(t *testing.T, i int) usageCall {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if i >= len(s.calls) {
		t.Fatalf("the server saw %d usage_report calls, want at least %d", len(s.calls), i+1)
	}
	return s.calls[i]
}

// onCall sets the intercept.
func (s *usageServer) onCall(f func(n int, w http.ResponseWriter) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.intercept = f
}

// newUsageServer serves a core.Local over HTTP, as newServer does, and records the usage_report calls.
func newUsageServer(t *testing.T) (*usageServer, *core.Local, string) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "cairnbook.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	local := core.NewLocal(st)
	handler := api.Handler(local, api.UnauthenticatedHeaderCaller, nil)
	us := &usageServer{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == api.Prefix+api.RouteUsageReport {
			body, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(body))
			us.mu.Lock()
			us.calls = append(us.calls, usageCall{body: body, agent: r.Header.Get(api.HeaderAgent), client: r.Header.Get(api.HeaderClient)})
			n, intercept := len(us.calls), us.intercept
			us.mu.Unlock()
			if intercept != nil && intercept(n, w) {
				return
			}
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return us, local, srv.URL
}

// usageEnv points the commands at the server for acme-api, with no agent named and a fresh home and cache folder.
func usageEnv(t *testing.T, url string) {
	t.Helper()
	useDir(t, t.TempDir())
	t.Setenv("CAIRNBOOK_SERVER", url)
	t.Setenv("CAIRNBOOK_PROJECT", "acme-api")
	t.Setenv("CAIRNBOOK_AGENT", "")
	t.Setenv("CAIRN_AGENT", "")
}

// setUsageLimits sets the collector's limits for this test and restores them after. A zero keeps the current value.
func setUsageLimits(t *testing.T, records, maxBytes int) {
	t.Helper()
	prevRecords, prevBytes := usageBatchRecords, usageBatchBytes
	if records > 0 {
		usageBatchRecords = records
	}
	if maxBytes > 0 {
		usageBatchBytes = maxBytes
	}
	t.Cleanup(func() { usageBatchRecords, usageBatchBytes = prevRecords, prevBytes })
}

// setUsageDeadline sets the collector's deadline for this test and restores it after. The tests that send hundreds of
// records at their size limits use it, since the race detector can slow the server past the real one second.
func setUsageDeadline(t *testing.T, d time.Duration) {
	t.Helper()
	prev := usageDeadline
	usageDeadline = d
	t.Cleanup(func() { usageDeadline = prev })
}

// tline describes one synthetic assistant line. The zero value of a field takes a default. Every line carries marker
// text in its content, its tool input and its cwd, which a request body must never hold.
type tline struct {
	id, model, ts, sess, agent string
	out, cw, w5, w1            int64
}

// secretMarkers are the words the synthetic lines carry in the places a record must not copy.
var secretMarkers = []string{"SECRET-REPLY", "SECRET-COMMAND", "SECRET-CWD", "SECRET-LAST"}

// String is the line, newline included.
func (l tline) String() string {
	if l.model == "" {
		l.model = "claude-opus-5-5"
	}
	if l.ts == "" {
		l.ts = "2026-12-15T10:00:00.000Z"
	}
	if l.sess == "" {
		l.sess = "sess-1"
	}
	agent, sidechain := "", "false"
	if l.agent != "" {
		agent, sidechain = `"agentId":`+js(l.agent)+`,`, "true"
	}
	split := ""
	if l.w5 != 0 || l.w1 != 0 {
		split = fmt.Sprintf(`,"cache_creation":{"ephemeral_5m_input_tokens":%d,"ephemeral_1h_input_tokens":%d}`, l.w5, l.w1)
	}
	return fmt.Sprintf(`{"type":"assistant","sessionId":%s,%s"isSidechain":%s,"timestamp":%s,"cwd":"/work/SECRET-CWD",`+
		`"message":{"id":%s,"model":%s,"content":[{"type":"text","text":"SECRET-REPLY"},{"type":"tool_use","name":"Bash","input":{"command":"SECRET-COMMAND"}}],`+
		`"usage":{"input_tokens":10,"output_tokens":%d,"cache_read_input_tokens":100,"cache_creation_input_tokens":%d%s}}}`+"\n",
		js(l.sess), agent, sidechain, js(l.ts), js(l.id), js(l.model), l.out+5, l.cw, split)
}

// js is s as a JSON string, so that a control character in a test value reaches the file as a valid escape.
func js(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// lines joins synthetic lines into the content of a transcript.
func lines(ls ...tline) string {
	var b strings.Builder
	for _, l := range ls {
		b.WriteString(l.String())
	}
	return b.String()
}

// idLines is n lines with the message ids prefix0000 to prefix(n-1).
func idLines(prefix string, n int) []tline {
	out := make([]tline, n)
	for i := range out {
		out[i] = tline{id: fmt.Sprintf("%s%04d", prefix, i)}
	}
	return out
}

// usageEventJSON is a hook event for the transcript at path, with fields the collector must ignore.
func usageEventJSON(t *testing.T, name, path string, more map[string]string) string {
	t.Helper()
	ev := map[string]string{
		"session_id": "sess-1", "transcript_path": path, "hook_event_name": name, "cwd": "/work/SECRET-CWD",
		"last_assistant_message": "SECRET-LAST",
	}
	for k, v := range more {
		ev[k] = v
	}
	b, err := json.Marshal(ev)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// runUsage hands the event to `cairnbook hook usage` on stdin and returns its exit code and streams.
func runUsage(t *testing.T, event string) (int, string, string) {
	t.Helper()
	setCloseEvent(t, event) // sets hookStdin, which the usage hook reads too
	return runCmd(t, "hook", "usage")
}

// usageOut is what one run of the hook did: its exit code and both streams.
type usageOut struct {
	code           int
	stdout, stderr string
}

// runUsageOut is runUsage with the answer in one value, for quiet.
func runUsageOut(t *testing.T, event string) usageOut {
	t.Helper()
	code, stdout, stderr := runUsage(t, event)
	return usageOut{code, stdout, stderr}
}

// quiet fails the test unless the run exited 0 and printed nothing on either stream.
func quiet(t *testing.T, r usageOut) {
	t.Helper()
	if r.code != 0 || r.stdout != "" || r.stderr != "" {
		t.Fatalf("exit %d, stdout %q, stderr %q: want 0 and nothing printed", r.code, r.stdout, r.stderr)
	}
}

// restarted fails the test unless the run exited 0 with nothing on stdout and said on stderr that it read from the start.
func restarted(t *testing.T, r usageOut) {
	t.Helper()
	if r.code != 0 || r.stdout != "" || !strings.Contains(r.stderr, "reading from the start") {
		t.Fatalf("exit %d, stdout %q, stderr %q: want 0, no stdout and a note that the read starts again at 0", r.code, r.stdout, r.stderr)
	}
}

// usageStateDir is the folder the offset files are kept in for this test's cache folder.
func usageStateDir(t *testing.T) string {
	t.Helper()
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(cache, "cairnbook", "usage")
}

// savedState reads the offset file kept for the transcript at path.
func savedState(t *testing.T, path string) usageState {
	t.Helper()
	raw, err := os.ReadFile(usageStore{dir: usageStateDir(t)}.file(path))
	if err != nil {
		t.Fatalf("no offset file for the transcript: %v", err)
	}
	var st usageState
	if err := json.Unmarshal(raw, &st); err != nil {
		t.Fatal(err)
	}
	return st
}

// appendTo adds content to the end of the file at path.
func appendTo(t *testing.T, path, content string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(content); err != nil {
		t.Fatal(err)
	}
}

// serverMessages is how many messages the server holds for acme-api.
func serverMessages(t *testing.T, local *core.Local) int64 {
	t.Helper()
	op := core.WithCaller(context.Background(), core.Caller{Role: core.RoleOperator, Agent: "donovan"})
	sum, err := local.UsageSummary(op, core.UsageSummaryRequest{Project: "acme-api"})
	if err != nil {
		t.Fatalf("usage_summary: %v", err)
	}
	return sum.Totals.Messages
}

// TestUsageFirstReadSendsEveryMessageOnce checks that a first read sends every message once, a repeated id in the file
// included, that a second run sends nothing, and that a run after the file grew sends only the new messages. The run
// prints nothing, to the user or to the model.
func TestUsageFirstReadSendsEveryMessageOnce(t *testing.T) {
	us, local, url := newUsageServer(t)
	usageEnv(t, url)
	path := writeFile(t, t.TempDir(), "s.jsonl", lines(
		tline{id: "m1", out: 5}, tline{id: "m2"}, tline{id: "m1", out: 9}, tline{id: "m3"}))
	event := usageEventJSON(t, "Stop", path, nil)

	quiet(t, runUsageOut(t, event))
	if us.count() != 1 {
		t.Fatalf("calls = %d, want 1", us.count())
	}
	if got := us.call(t, 0).ids(t); !slices.Equal(got, []string{"m1", "m2", "m3"}) {
		t.Errorf("ids = %v, want m1 m2 m3 once each, in the order each first appeared", got)
	}
	if out := us.call(t, 0).records(t)[0]["output_tokens"]; out != float64(14) {
		t.Errorf("m1 output_tokens = %v, want 14: the later line, with the larger output, wins", out)
	}
	if n := serverMessages(t, local); n != 3 {
		t.Errorf("the server holds %d messages, want 3", n)
	}

	quiet(t, runUsageOut(t, event))
	if us.count() != 1 {
		t.Errorf("a second run made a call: calls = %d, want 1", us.count())
	}

	appendTo(t, path, lines(tline{id: "m4"}, tline{id: "m5"}))
	quiet(t, runUsageOut(t, event))
	if us.count() != 2 {
		t.Fatalf("calls = %d, want 2", us.count())
	}
	if got := us.call(t, 1).ids(t); !slices.Equal(got, []string{"m4", "m5"}) {
		t.Errorf("ids after the file grew = %v, want m4 m5 only", got)
	}
	if n := serverMessages(t, local); n != 5 {
		t.Errorf("the server holds %d messages, want 5", n)
	}
}

// TestUsageEveryEventReadsTheSessionFile checks that Stop, PreCompact, PreToolUse and SessionEnd each read the
// session's own transcript, and that none prints anything.
func TestUsageEveryEventReadsTheSessionFile(t *testing.T) {
	for _, name := range []string{"Stop", "PreCompact", "PreToolUse", "SessionEnd"} {
		t.Run(name, func(t *testing.T) {
			us, _, url := newUsageServer(t)
			usageEnv(t, url)
			path := writeFile(t, t.TempDir(), "s.jsonl", lines(tline{id: "m1"}))
			quiet(t, runUsageOut(t, usageEventJSON(t, name, path, nil)))
			if us.count() != 1 || !slices.Equal(us.call(t, 0).ids(t), []string{"m1"}) {
				t.Errorf("%s: calls = %d, want one call with m1", name, us.count())
			}
		})
	}
}

// TestUsageSavesTheOffsetAfterEachAnsweredBatch checks that the offset is saved after each batch the server answers,
// that a failed call leaves it at the last answered batch, and that the next run carries on from there.
func TestUsageSavesTheOffsetAfterEachAnsweredBatch(t *testing.T) {
	us, _, url := newUsageServer(t)
	usageEnv(t, url)
	setUsageLimits(t, 2, 0)
	ls := idLines("r", 5)
	path := writeFile(t, t.TempDir(), "s.jsonl", lines(ls...))
	event := usageEventJSON(t, "Stop", path, nil)
	us.onCall(func(n int, w http.ResponseWriter) bool {
		if n == 2 {
			http.Error(w, "the database is away", http.StatusInternalServerError)
			return true
		}
		return false
	})

	code, stdout, stderr := runUsage(t, event)
	if code != 0 || stdout != "" || !strings.Contains(stderr, "no usage reported") {
		t.Fatalf("exit %d, stdout %q, stderr %q: want 0, no stdout and the reason on stderr", code, stdout, stderr)
	}
	if us.count() != 2 {
		t.Fatalf("calls = %d, want 2: the run stops at the failed call", us.count())
	}
	if got, want := savedState(t, path).Offset, int64(len(lines(ls[:2]...))); got != want {
		t.Errorf("saved offset = %d, want %d: the end of the last record of the last answered batch", got, want)
	}

	us.onCall(nil)
	quiet(t, runUsageOut(t, event))
	if us.count() != 4 {
		t.Fatalf("calls = %d, want 4", us.count())
	}
	if got := us.call(t, 2).ids(t); !slices.Equal(got, []string{"r0002", "r0003"}) {
		t.Errorf("the next run sent %v, want r0002 r0003: the failed batch again", got)
	}
	if got := us.call(t, 3).ids(t); !slices.Equal(got, []string{"r0004"}) {
		t.Errorf("the next run's second batch = %v, want r0004", got)
	}
	if got, want := savedState(t, path).Offset, int64(len(lines(ls...))); got != want {
		t.Errorf("saved offset after the full run = %d, want %d", got, want)
	}
}

// TestUsageRejectedRecordIsNotSentAgain checks that a record the server rejects does not stall the transcript: the
// answered batch counts as done, the rejection is counted on stderr, and the next run sends nothing.
func TestUsageRejectedRecordIsNotSentAgain(t *testing.T) {
	us, _, url := newUsageServer(t)
	usageEnv(t, url)
	path := writeFile(t, t.TempDir(), "s.jsonl", lines(idLines("r", 3)...))
	us.onCall(func(n int, w http.ResponseWriter) bool {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"accepted":2,"updated":0,"ignored":0,"rejected":1,"errors":[{"index":1,"field":"model","reason":"is required"}]}`)
		return true
	})
	event := usageEventJSON(t, "Stop", path, nil)

	code, stdout, stderr := runUsage(t, event)
	if code != 0 || stdout != "" || !strings.Contains(stderr, "rejected 1 records") || !strings.Contains(stderr, "model is required") {
		t.Fatalf("exit %d, stdout %q, stderr %q: want 0, no stdout and the rejection counted on stderr", code, stdout, stderr)
	}
	if got, want := savedState(t, path).Offset, int64(len(lines(idLines("r", 3)...))); got != want {
		t.Errorf("saved offset = %d, want %d: past the rejected record", got, want)
	}
	quiet(t, runUsageOut(t, event))
	if us.count() != 1 {
		t.Errorf("calls = %d, want 1: a rejected record is not sent again", us.count())
	}
}

// TestUsageBatchesStayUnderTheLimits checks the two batch limits: 500 records, and 512 KiB of encoded body.
func TestUsageBatchesStayUnderTheLimits(t *testing.T) {
	t.Run("count", func(t *testing.T) {
		us, local, url := newUsageServer(t)
		usageEnv(t, url)
		setUsageDeadline(t, 30*time.Second)
		path := writeFile(t, t.TempDir(), "s.jsonl", lines(idLines("c", 1100)...))
		quiet(t, runUsageOut(t, usageEventJSON(t, "Stop", path, nil)))
		if us.count() != 3 {
			t.Fatalf("calls = %d, want 3", us.count())
		}
		for i, want := range []int{500, 500, 100} {
			if got := len(us.call(t, i).records(t)); got != want {
				t.Errorf("batch %d holds %d records, want %d", i, got, want)
			}
		}
		if n := serverMessages(t, local); n != 1100 {
			t.Errorf("the server holds %d messages, want 1100", n)
		}
	})

	t.Run("bytes", func(t *testing.T) {
		// Every text field at its 200 byte limit makes a record of about 1.2 KB, so 490 of them are about 570 KB:
		// under the count limit and over the byte limit. The byte limit is what splits the call.
		us, _, url := newUsageServer(t)
		usageEnv(t, url)
		setUsageDeadline(t, 30*time.Second)
		long := func(c string) string { return strings.Repeat(c, 200) }
		var ls []tline
		for i := range 490 {
			ls = append(ls, tline{id: fmt.Sprintf("%04d", i) + long("m")[4:], model: long("x"), sess: long("s"), agent: long("g")})
		}
		path := writeFile(t, t.TempDir(), "agent-g.jsonl", lines(ls...))
		event := usageEventJSON(t, "SubagentStop", "", map[string]string{
			"agent_transcript_path": path, "agent_id": "g", "agent_type": long("t")})
		quiet(t, runUsageOut(t, event))
		if us.count() != 2 {
			t.Fatalf("calls = %d, want 2", us.count())
		}
		total := 0
		for i := range us.count() {
			c := us.call(t, i)
			if len(c.body) > 512<<10 {
				t.Errorf("batch %d is %d bytes, over 512 KiB", i, len(c.body))
			}
			total += len(c.records(t))
		}
		if n := len(us.call(t, 0).body); n < 400<<10 {
			t.Errorf("the first batch is %d bytes: it should be filled up to the byte limit", n)
		}
		if total != 490 {
			t.Errorf("records sent = %d, want 490", total)
		}
	})
}

// TestUsageDropsWhatItCannotSend checks that a record with a time over 64 bytes, a time that is not RFC 3339, a field
// the server would refuse, or an encoded size over the batch limit is dropped and counted on stderr, never sent, and
// never read again.
func TestUsageDropsWhatItCannotSend(t *testing.T) {
	t.Run("field rules", func(t *testing.T) {
		us, _, url := newUsageServer(t)
		usageEnv(t, url)
		longTime := "2026-12-15T10:00:00." + strings.Repeat("0", 60) + "Z" // parses, but is over 64 bytes
		path := writeFile(t, t.TempDir(), "s.jsonl", lines(
			tline{id: "ok1"},
			tline{id: "longtime", ts: longTime},
			tline{id: "badtime", ts: "yesterday"},
			tline{id: "ctl", model: "bad\u0001model"},
			tline{id: "ok2"}))
		event := usageEventJSON(t, "Stop", path, nil)

		code, stdout, stderr := runUsage(t, event)
		if code != 0 || stdout != "" {
			t.Fatalf("exit %d, stdout %q: want 0 and no stdout", code, stdout)
		}
		for _, want := range []string{"dropped 3 records", "time is over 64 bytes", "time is not RFC 3339", "model has a control character"} {
			if !strings.Contains(stderr, want) {
				t.Errorf("stderr does not say %q: %s", want, stderr)
			}
		}
		if got := us.call(t, 0).ids(t); !slices.Equal(got, []string{"ok1", "ok2"}) {
			t.Errorf("sent %v, want ok1 ok2 only", got)
		}
		quiet(t, runUsageOut(t, event))
		if us.count() != 1 {
			t.Errorf("calls = %d, want 1: a dropped record is not read again", us.count())
		}
	})

	t.Run("a record over the batch limit", func(t *testing.T) {
		us, _, url := newUsageServer(t)
		usageEnv(t, url)
		setUsageLimits(t, 0, 300) // a small record is about 170 bytes with its envelope; one with a 200 byte model is over 300
		path := writeFile(t, t.TempDir(), "s.jsonl", lines(
			tline{id: "small1", model: "m"}, tline{id: "big", model: strings.Repeat("x", 200)}, tline{id: "small2", model: "m"}))
		event := usageEventJSON(t, "Stop", path, nil)

		code, stdout, stderr := runUsage(t, event)
		if code != 0 || stdout != "" || !strings.Contains(stderr, "record over the batch limit") {
			t.Fatalf("exit %d, stdout %q, stderr %q: want 0, no stdout and the drop counted", code, stdout, stderr)
		}
		for i := range us.count() {
			if bytes.Contains(us.call(t, i).body, []byte(strings.Repeat("x", 200))) {
				t.Errorf("batch %d holds the record that is over the limit", i)
			}
		}
		var sent []string
		for i := range us.count() {
			sent = append(sent, us.call(t, i).ids(t)...)
		}
		if !slices.Equal(sent, []string{"small1", "small2"}) {
			t.Errorf("sent %v, want small1 small2", sent)
		}
		calls := us.count()
		quiet(t, runUsageOut(t, event))
		if us.count() != calls {
			t.Errorf("a second run made a call: the dropped record was read again")
		}
	})
}

// TestUsageRestartsAtZeroOnAReplacedOrShortenedFile checks the two ways the saved offset stops being right: the file
// is cut short (below the offset, with the same head), or replaced by a longer one (the offset is still inside it,
// but the head differs). Both restart at 0.
func TestUsageRestartsAtZeroOnAReplacedOrShortenedFile(t *testing.T) {
	t.Run("shortened", func(t *testing.T) {
		us, _, url := newUsageServer(t)
		usageEnv(t, url)
		ls := idLines("a", 4)
		path := writeFile(t, t.TempDir(), "s.jsonl", lines(ls...))
		event := usageEventJSON(t, "Stop", path, nil)
		quiet(t, runUsageOut(t, event))

		if err := os.WriteFile(path, []byte(lines(ls[:2]...)), 0o644); err != nil {
			t.Fatal(err)
		}
		restarted(t, runUsageOut(t, event))
		if us.count() != 2 {
			t.Fatalf("calls = %d, want 2", us.count())
		}
		if got := us.call(t, 1).ids(t); !slices.Equal(got, []string{"a0000", "a0001"}) {
			t.Errorf("after the cut the run sent %v, want a read from 0: a0000 a0001", got)
		}
	})

	t.Run("replaced", func(t *testing.T) {
		us, _, url := newUsageServer(t)
		usageEnv(t, url)
		path := writeFile(t, t.TempDir(), "s.jsonl", lines(idLines("a", 2)...))
		event := usageEventJSON(t, "Stop", path, nil)
		quiet(t, runUsageOut(t, event))

		if err := os.WriteFile(path, []byte(lines(idLines("b", 6)...)), 0o644); err != nil {
			t.Fatal(err)
		}
		restarted(t, runUsageOut(t, event))
		if us.count() != 2 {
			t.Fatalf("calls = %d, want 2", us.count())
		}
		got := us.call(t, 1).ids(t)
		if len(got) != 6 || got[0] != "b0000" {
			t.Errorf("after the replacement the run sent %v, want all six from b0000: it must not start at the old offset", got)
		}
	})
}

// bodiesClean fails the test when any usage_report body the server saw, of every call, holds a path (the ones given,
// a transcript or sidecar file name), text from a transcript, a tool's data or the marker of a .meta.json. It also
// fails when the server saw no call at all, so that an empty loop cannot pass.
func bodiesClean(t *testing.T, us *usageServer, paths ...string) {
	t.Helper()
	if us.count() == 0 {
		t.Fatal("the server saw no usage_report call to check")
	}
	forbidden := append([]string{".jsonl", ".meta.json", "agent-", "subagents", "Bash", "tool_use", "content", "cwd", "SECRET-META"}, secretMarkers...)
	forbidden = append(forbidden, paths...)
	for i := range us.count() {
		body := us.call(t, i).body
		for _, f := range forbidden {
			if bytes.Contains(body, []byte(f)) {
				t.Errorf("call %d: the request body holds %q: %s", i, f, body)
			}
		}
	}
}

// setUsageReadBudget sets the most transcript bytes a run reads for this test and restores it after.
func setUsageReadBudget(t *testing.T, n int64) {
	t.Helper()
	prev := usageReadBudget
	usageReadBudget = n
	t.Cleanup(func() { usageReadBudget = prev })
}

// setUsageReadShare sets the part of the deadline the reading gets for this test and restores it after. A share so
// large that the reading time is zero makes every read outlast it, which is how a test forces a slow scan.
func setUsageReadShare(t *testing.T, n int) {
	t.Helper()
	prev := usageReadShare
	usageReadShare = n
	t.Cleanup(func() { usageReadShare = prev })
}

// TestUsageSendsNoTextPathOrToolData reads the actual request bodies. The transcript lines carry marker text in the
// reply, in a tool's input and in the cwd, the event carries one in last_assistant_message, and the transcript has a
// path: none of them may appear in a body, and a record has no key outside the fourteen the contract names.
func TestUsageSendsNoTextPathOrToolData(t *testing.T) {
	us, _, url := newUsageServer(t)
	usageEnv(t, url)
	dir := t.TempDir()
	path := writeFile(t, dir, "s.jsonl", lines(idLines("p", 3)...))
	quiet(t, runUsageOut(t, usageEventJSON(t, "Stop", path, nil)))

	bodiesClean(t, us, dir, path)
	body := us.call(t, 0).body
	var top map[string]json.RawMessage
	if err := json.Unmarshal(body, &top); err != nil {
		t.Fatal(err)
	}
	if len(top) != 1 || top["records"] == nil {
		t.Errorf("the request has keys %v, want only records", top)
	}
	allowed := []string{"message_id", "model", "session_id", "agent_id", "agent_type", "input_tokens", "output_tokens",
		"cache_read_tokens", "cache_write_5m_tokens", "cache_write_1h_tokens", "occurred_at"}
	for _, rec := range us.call(t, 0).records(t) {
		for k := range rec {
			if !slices.Contains(allowed, k) {
				t.Errorf("a record has the key %q, which is not a field of the contract", k)
			}
		}
	}
}

// TestUsageCacheWriteWithNoSplitGoesTo5m checks that a line with a cache-write total and no split is sent with the
// whole total as the 5 minute count, and a line with a split is sent as split.
func TestUsageCacheWriteWithNoSplitGoesTo5m(t *testing.T) {
	us, _, url := newUsageServer(t)
	usageEnv(t, url)
	path := writeFile(t, t.TempDir(), "s.jsonl", lines(
		tline{id: "total", cw: 7}, tline{id: "split", cw: 7, w5: 3, w1: 4}))
	quiet(t, runUsageOut(t, usageEventJSON(t, "Stop", path, nil)))

	recs := us.call(t, 0).records(t)
	if recs[0]["cache_write_5m_tokens"] != float64(7) || recs[0]["cache_write_1h_tokens"] != nil {
		t.Errorf("total only: %v, want 5m 7 and no 1h", recs[0])
	}
	if recs[1]["cache_write_5m_tokens"] != float64(3) || recs[1]["cache_write_1h_tokens"] != float64(4) {
		t.Errorf("split: %v, want 5m 3 and 1h 4", recs[1])
	}
}

// TestUsageNeverHarmsTheSession checks that a failing server, no server, a bad event and a panic all exit 0 with
// nothing on stdout, and say why on stderr.
func TestUsageNeverHarmsTheSession(t *testing.T) {
	good := func(t *testing.T) string { return writeFile(t, t.TempDir(), "s.jsonl", lines(tline{id: "m1"})) }
	cases := map[string]struct {
		setup func(t *testing.T, us *usageServer, url string) (event, stderrWants string)
	}{
		"a failing server": {func(t *testing.T, us *usageServer, url string) (string, string) {
			us.onCall(func(n int, w http.ResponseWriter) bool {
				http.Error(w, "boom", http.StatusInternalServerError)
				return true
			})
			return usageEventJSON(t, "Stop", good(t), nil), "no usage reported"
		}},
		"no server": {func(t *testing.T, us *usageServer, url string) (string, string) {
			t.Setenv("CAIRNBOOK_SERVER", "http://127.0.0.1:1")
			return usageEventJSON(t, "Stop", good(t), nil), "no usage reported"
		}},
		"an event that is not JSON": {func(t *testing.T, us *usageServer, url string) (string, string) {
			return "Stop", "the event is not JSON"
		}},
		"an empty event": {func(t *testing.T, us *usageServer, url string) (string, string) {
			return "", "the event is not JSON"
		}},
		"no transcript path": {func(t *testing.T, us *usageServer, url string) (string, string) {
			return `{"hook_event_name":"Stop"}`, "the event gives no path"
		}},
		"a relative path": {func(t *testing.T, us *usageServer, url string) (string, string) {
			return usageEventJSON(t, "Stop", "s.jsonl", nil), "the path is not absolute"
		}},
		"a path that is not .jsonl": {func(t *testing.T, us *usageServer, url string) (string, string) {
			return usageEventJSON(t, "Stop", writeFile(t, t.TempDir(), "s.txt", lines(tline{id: "m1"})), nil), "does not end in .jsonl"
		}},
		"a folder": {func(t *testing.T, us *usageServer, url string) (string, string) {
			dir := filepath.Join(t.TempDir(), "d.jsonl")
			if err := os.Mkdir(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			return usageEventJSON(t, "Stop", dir, nil), "not a regular file"
		}},
		"a missing file": {func(t *testing.T, us *usageServer, url string) (string, string) {
			return usageEventJSON(t, "Stop", filepath.Join(t.TempDir(), "gone.jsonl"), nil), "cannot be read"
		}},
		"a link": {func(t *testing.T, us *usageServer, url string) (string, string) {
			link := filepath.Join(t.TempDir(), "link.jsonl")
			if err := os.Symlink(good(t), link); err != nil {
				t.Skipf("no symbolic links here: %v", err)
			}
			return usageEventJSON(t, "Stop", link, nil), "not a regular file"
		}},
		"a SubagentStop with no file": {func(t *testing.T, us *usageServer, url string) (string, string) {
			return usageEventJSON(t, "SubagentStop", good(t), nil), "agent_transcript_path"
		}},
		"a panic": {func(t *testing.T, us *usageServer, url string) (string, string) {
			workDir = func() (string, error) { panic("a fault") }
			return usageEventJSON(t, "Stop", good(t), nil), "an internal fault"
		}},
		"no project": {func(t *testing.T, us *usageServer, url string) (string, string) {
			t.Setenv("CAIRNBOOK_PROJECT", "")
			return usageEventJSON(t, "Stop", good(t), nil), "no usage reported"
		}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			us, _, url := newUsageServer(t)
			usageEnv(t, url)
			event, wants := c.setup(t, us, url)
			code, stdout, stderr := runUsage(t, event)
			if code != 0 || stdout != "" {
				t.Errorf("exit %d, stdout %q: want 0 and nothing on stdout", code, stdout)
			}
			if !strings.Contains(stderr, wants) {
				t.Errorf("stderr %q does not say %q", stderr, wants)
			}
		})
	}
	t.Run("an argument", func(t *testing.T) {
		code, stdout, stderr := runCmd(t, "hook", "usage", "extra")
		if code != 2 || stdout != "" || stderr == "" {
			t.Errorf("exit %d, stdout %q, stderr %q: want 2, no stdout and a message", code, stdout, stderr)
		}
	})
}

// TestUsageFailureLeavesNoOffset checks that a run whose first call fails leaves no offset file, so the next run reads
// the same bytes again.
func TestUsageFailureLeavesNoOffset(t *testing.T) {
	us, _, url := newUsageServer(t)
	usageEnv(t, url)
	us.onCall(func(n int, w http.ResponseWriter) bool {
		http.Error(w, "boom", http.StatusInternalServerError)
		return true
	})
	path := writeFile(t, t.TempDir(), "s.jsonl", lines(tline{id: "m1"}))
	runUsage(t, usageEventJSON(t, "Stop", path, nil))
	if _, err := os.Stat(usageStore{dir: usageStateDir(t)}.file(path)); err == nil {
		t.Error("an offset file was saved for a run that no call answered")
	}
}

// TestUsageStaysUnderOneSecond checks the run's deadline against a server that never answers, and the speed of a normal
// run. The design's deadline is one second for the whole run; the bound leaves half a second for a loaded machine.
func TestUsageStaysUnderOneSecond(t *testing.T) {
	t.Run("a server that never answers", func(t *testing.T) {
		release := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-release:
			case <-r.Context().Done():
			}
		}))
		t.Cleanup(srv.Close)
		t.Cleanup(func() { close(release) }) // runs before srv.Close, so Close does not wait on the handler
		usageEnv(t, srv.URL)
		path := writeFile(t, t.TempDir(), "s.jsonl", lines(tline{id: "m1"}))

		start := time.Now()
		code, stdout, stderr := runUsage(t, usageEventJSON(t, "Stop", path, nil))
		if took := time.Since(start); took > 1500*time.Millisecond {
			t.Errorf("the run took %s, want about the one second deadline", took)
		}
		if code != 0 || stdout != "" || stderr == "" {
			t.Errorf("exit %d, stdout %q, stderr %q: want 0, no stdout and the reason on stderr", code, stdout, stderr)
		}
	})

	t.Run("a normal run", func(t *testing.T) {
		_, _, url := newUsageServer(t)
		usageEnv(t, url)
		path := writeFile(t, t.TempDir(), "s.jsonl", lines(idLines("n", 100)...))
		start := time.Now()
		quiet(t, runUsageOut(t, usageEventJSON(t, "Stop", path, nil)))
		if took := time.Since(start); took > time.Second {
			t.Errorf("the run took %s, want under one second", took)
		}
	})
}

// TestUsageOffMakesNoCallAndReadsNoTranscript checks usage = "off": the hook reads the project file and stops. It
// makes no call, does not read stdin, does not open the transcript (the event names a file that does not exist, and
// nothing is said about it), and saves no state. A value that is neither on nor off is reported and taken as on.
func TestUsageOffMakesNoCallAndReadsNoTranscript(t *testing.T) {
	projectFile := func(t *testing.T, url, usage string) {
		t.Helper()
		dir := t.TempDir()
		useDir(t, dir)
		t.Setenv("CAIRNBOOK_AGENT", "")
		writeFile(t, dir, ".cairnbook.toml", fmt.Sprintf("project = \"acme-api\"\nserver = %q\n%s", url, usage))
	}

	t.Run("off", func(t *testing.T) {
		us, _, url := newUsageServer(t)
		projectFile(t, url, "usage = \"off\"\n")
		stdin := strings.NewReader(usageEventJSON(t, "Stop", filepath.Join(t.TempDir(), "never-opened.jsonl"), nil))
		old := hookStdin
		hookStdin = stdin
		t.Cleanup(func() { hookStdin = old })

		if code, stdout, stderr := runCmd(t, "hook", "usage"); code != 0 || stdout != "" || stderr != "" {
			t.Errorf("exit %d, stdout %q, stderr %q: want 0 and nothing printed, not even a word on the missing file", code, stdout, stderr)
		}
		if us.count() != 0 {
			t.Errorf("calls = %d, want none", us.count())
		}
		if stdin.Len() == 0 {
			t.Error("the hook read stdin: at usage = off it reads only the project file")
		}
		if _, err := os.Stat(usageStateDir(t)); err == nil {
			t.Error("a state folder was made at usage = off")
		}
	})

	t.Run("on, by default and by name", func(t *testing.T) {
		for name, usage := range map[string]string{"no key": "", "on": "usage = \"on\"\n"} {
			us, _, url := newUsageServer(t)
			projectFile(t, url, usage)
			path := writeFile(t, t.TempDir(), "s.jsonl", lines(tline{id: "m1"}))
			quiet(t, runUsageOut(t, usageEventJSON(t, "Stop", path, nil)))
			if us.count() != 1 {
				t.Errorf("%s: calls = %d, want 1", name, us.count())
			}
		}
	})

	t.Run("a value that is neither", func(t *testing.T) {
		us, _, url := newUsageServer(t)
		projectFile(t, url, "usage = \"sometimes\"\n")
		path := writeFile(t, t.TempDir(), "s.jsonl", lines(tline{id: "m1"}))
		code, stdout, stderr := runUsage(t, usageEventJSON(t, "Stop", path, nil))
		if code != 0 || stdout != "" || !strings.Contains(stderr, `taken as usage = "on"`) {
			t.Errorf("exit %d, stdout %q, stderr %q: want 0, no stdout and the value reported", code, stdout, stderr)
		}
		if us.count() != 1 {
			t.Errorf("calls = %d, want 1: an unreadable value is taken as on", us.count())
		}
	})
}

// TestUsageCallsAsTheCollectorWhenNoAgentIsNamed checks the identity of the call: the reserved name core.CollectorAgent
// with no CAIRNBOOK_AGENT, or with one the wire form refuses; CAIRNBOOK_AGENT when it is set and valid. The client
// name, which the server stores as the harness, is claude-code.
func TestUsageCallsAsTheCollectorWhenNoAgentIsNamed(t *testing.T) {
	for name, c := range map[string]struct{ env, want string }{
		"unset":   {"", core.CollectorAgent},
		"valid":   {"hicks", "hicks"},
		"refused": {" hicks", core.CollectorAgent}, // a space at an edge is refused by the wire form
	} {
		t.Run(name, func(t *testing.T) {
			us, _, url := newUsageServer(t)
			usageEnv(t, url)
			t.Setenv("CAIRNBOOK_AGENT", c.env)
			path := writeFile(t, t.TempDir(), "s.jsonl", lines(tline{id: "m1"}))
			code, stdout, _ := runUsage(t, usageEventJSON(t, "Stop", path, nil))
			if code != 0 || stdout != "" {
				t.Fatalf("exit %d, stdout %q", code, stdout)
			}
			if got := us.call(t, 0); got.agent != c.want || got.client != "claude-code" {
				t.Errorf("the call was made as agent %q, client %q, want %q and claude-code", got.agent, got.client, c.want)
			}
		})
	}
}

// TestUsageReadsSubagentFiles checks SubagentStop, which reads the subagent's own file (and not the session's), and
// SessionEnd, which also sweeps the session's subagents folder and removes offset files untouched for 90 days.
func TestUsageReadsSubagentFiles(t *testing.T) {
	// The collector reads until half of its deadline has passed, then skips each file it has not yet started
	// (usageRun.file). With the real one second, a loaded machine can spend 500 ms before the sweep reaches the
	// subagent files, so SessionEnd read fewer messages than the three files hold (#386). The test is about what is
	// read, not how fast, so it gives the run a deadline it cannot reach; the cut-off itself is covered by
	// TestUsageSlowReadStopsAtTheDeadlineAndMakesProgress (a line at a time within one file) and
	// TestUsageSlowReadSkipsLaterFilesAndTakesThemNextRun (the later files skipped, and taken on the next run).
	setUsageDeadline(t, 30*time.Second)

	t.Run("SubagentStop", func(t *testing.T) {
		us, _, url := newUsageServer(t)
		usageEnv(t, url)
		dir := t.TempDir()
		path := writeFile(t, dir, "agent-zz.jsonl", lines(tline{id: "s1", agent: "zz"}, tline{id: "s2"}))
		writeFile(t, dir, "agent-zz.meta.json", `{"agentType":"explore","description":"SECRET-META"}`)
		missingMain := filepath.Join(dir, "main.jsonl") // never opened: SubagentStop reads the subagent's file
		quiet(t, runUsageOut(t, usageEventJSON(t, "SubagentStop", missingMain, map[string]string{
			"agent_transcript_path": path, "agent_id": "zz", "agent_type": "reviewer"})))
		recs := us.call(t, 0).records(t)
		if len(recs) != 2 {
			t.Fatalf("records = %d, want 2", len(recs))
		}
		for _, r := range recs {
			if r["agent_id"] != "zz" || r["agent_type"] != "reviewer" {
				t.Errorf("record %v: want agent_id zz and agent_type reviewer, from the line or the event", r)
			}
		}
		bodiesClean(t, us, dir, path, missingMain)
	})

	t.Run("SessionEnd", func(t *testing.T) {
		us, _, url := newUsageServer(t)
		usageEnv(t, url)
		dir := t.TempDir()
		sessionFile := writeFile(t, dir, "sess-1.jsonl", lines(tline{id: "main1"}))
		subDir := filepath.Join(dir, "sess-1", "subagents")
		if err := os.MkdirAll(subDir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, subDir, "agent-a1.jsonl", lines(tline{id: "sub-a1", agent: "a1"}))
		writeFile(t, subDir, "agent-a1.meta.json", `{"agentType":"explore","description":"SECRET-META"}`)
		writeFile(t, subDir, "agent-b2.jsonl", lines(tline{id: "sub-b2", agent: "b2"}))

		state := usageStateDir(t)
		if err := os.MkdirAll(state, 0o700); err != nil {
			t.Fatal(err)
		}
		stale, fresh := filepath.Join(state, "stale.json"), filepath.Join(state, "fresh.json")
		writeFile(t, state, "stale.json", "{}")
		writeFile(t, state, "fresh.json", "{}")
		old := time.Now().Add(-100 * 24 * time.Hour)
		if err := os.Chtimes(stale, old, old); err != nil {
			t.Fatal(err)
		}

		quiet(t, runUsageOut(t, usageEventJSON(t, "SessionEnd", sessionFile, nil)))
		byID := map[string]map[string]any{}
		for i := range us.count() {
			for _, r := range us.call(t, i).records(t) {
				byID[r["message_id"].(string)] = r
			}
		}
		if len(byID) != 3 {
			t.Fatalf("records for %d messages, want 3 (the session and two subagents): %v", len(byID), byID)
		}
		if r := byID["main1"]; r["agent_id"] != nil || r["agent_type"] != nil {
			t.Errorf("the session's record has an agent: %v", r)
		}
		if r := byID["sub-a1"]; r["agent_id"] != "a1" || r["agent_type"] != "explore" {
			t.Errorf("a1's record %v: want agent_id a1 and agent_type explore, from its .meta.json", r)
		}
		if r := byID["sub-b2"]; r["agent_id"] != "b2" || r["agent_type"] != nil {
			t.Errorf("b2's record %v: want agent_id b2 and no agent_type", r)
		}
		bodiesClean(t, us, dir, sessionFile, subDir)
		if _, err := os.Stat(stale); err == nil {
			t.Error("the offset file untouched for 100 days was not removed")
		}
		if _, err := os.Stat(fresh); err != nil {
			t.Errorf("a fresh offset file was removed: %v", err)
		}
	})
}

// TestUsageSlowReadStopsAtTheDeadlineAndMakesProgress checks that a read which outlasts its share of the deadline
// stops at the end of a whole line, sends and saves what it read, and so advances the offset on every run until the
// file is done, instead of failing the same way each time. A zero reading time forces every read to outlast it.
func TestUsageSlowReadStopsAtTheDeadlineAndMakesProgress(t *testing.T) {
	us, _, url := newUsageServer(t)
	usageEnv(t, url)
	setUsageReadShare(t, 1<<40)
	ls := idLines("d", 5)
	path := writeFile(t, t.TempDir(), "s.jsonl", lines(ls...))
	event := usageEventJSON(t, "Stop", path, nil)

	prev := int64(0)
	var sent []string
	for run := 1; run <= 5; run++ {
		quiet(t, runUsageOut(t, event))
		off := savedState(t, path).Offset
		if off <= prev {
			t.Fatalf("run %d: the offset is %d after %d: a slow read made no progress", run, off, prev)
		}
		if want := int64(len(lines(ls[:run]...))); off != want {
			t.Errorf("run %d: the offset is %d, want %d: one whole line a run, none cut", run, off, want)
		}
		prev = off
		sent = sent[:0]
		for i := range us.count() {
			sent = append(sent, us.call(t, i).ids(t)...)
		}
		if len(sent) != run {
			t.Errorf("run %d: %d messages sent in all, want %d: each line once", run, len(sent), run)
		}
	}
	if prev != int64(len(lines(ls...))) {
		t.Errorf("the offset ends at %d, want the end of the file", prev)
	}
}

// TestUsageSlowReadSkipsLaterFilesAndTakesThemNextRun checks the branch of usageRun.file that skips a file once the
// reading time has passed and an earlier file has begun. A SessionEnd names three files (the session's and two
// subagents'); with a zero reading time each run starts one file and skips the rest, so the files are taken one run
// at a time, in order, and each message is sent once.
func TestUsageSlowReadSkipsLaterFilesAndTakesThemNextRun(t *testing.T) {
	us, _, url := newUsageServer(t)
	usageEnv(t, url)
	setUsageReadShare(t, 1<<40)
	dir := t.TempDir()
	sessionFile := writeFile(t, dir, "sess-1.jsonl", lines(tline{id: "main1"}))
	subDir := filepath.Join(dir, "sess-1", "subagents")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	a1 := writeFile(t, subDir, "agent-a1.jsonl", lines(tline{id: "sub-a1", agent: "a1"}))
	b2 := writeFile(t, subDir, "agent-b2.jsonl", lines(tline{id: "sub-b2", agent: "b2"}))
	event := usageEventJSON(t, "SessionEnd", sessionFile, nil)

	sent := func() []string {
		var ids []string
		for i := range us.count() {
			ids = append(ids, us.call(t, i).ids(t)...)
		}
		return ids
	}
	for run, want := range [][]string{{"main1"}, {"main1", "sub-a1"}, {"main1", "sub-a1", "sub-b2"}} {
		quiet(t, runUsageOut(t, event))
		if got := sent(); !slices.Equal(got, want) {
			t.Fatalf("run %d: sent %v in all, want %v: one file a run, the later ones skipped and taken next", run+1, got, want)
		}
	}
	// The later files were skipped, not read and lost: each has its offset saved now, and a fourth run sends nothing.
	for _, p := range []string{sessionFile, a1, b2} {
		if st := savedState(t, p); st.Offset == 0 || st.Offset != st.Size {
			t.Errorf("%s: offset %d of %d, want the whole file read", filepath.Base(p), st.Offset, st.Size)
		}
	}
	quiet(t, runUsageOut(t, event))
	if got := sent(); len(got) != 3 {
		t.Errorf("a fourth run left %v sent, want no new message", got)
	}
}

// TestUsageLineOverTheBudgetIsSkipped checks that a line longer than a whole run's read budget does not stall the
// transcript: the run skips to its newline, saves an offset past it and says so, and the next run reads the lines
// after it. The budget is made small through its seam, so no large file is written.
func TestUsageLineOverTheBudgetIsSkipped(t *testing.T) {
	us, _, url := newUsageServer(t)
	usageEnv(t, url)
	setUsageReadBudget(t, 2048)
	junk := strings.Repeat("x", 5000) + "\n"
	path := writeFile(t, t.TempDir(), "s.jsonl", junk+lines(tline{id: "g1"}, tline{id: "g2"}))
	event := usageEventJSON(t, "Stop", path, nil)

	first := runUsageOut(t, event)
	if first.code != 0 || first.stdout != "" || !strings.Contains(first.stderr, "skipped 1 transcript lines") {
		t.Fatalf("exit %d, stdout %q, stderr %q: want 0, no stdout and a note of the skipped line", first.code, first.stdout, first.stderr)
	}
	if got := savedState(t, path).Offset; got != int64(len(junk)) {
		t.Fatalf("saved offset = %d, want %d: just past the over-long line", got, len(junk))
	}
	if us.count() != 0 {
		t.Errorf("calls = %d, want none: the skipped line held no usage", us.count())
	}

	quiet(t, runUsageOut(t, event))
	if us.count() != 1 || !slices.Equal(us.call(t, 0).ids(t), []string{"g1", "g2"}) {
		t.Fatalf("calls = %d, want one call with g1 g2: the lines after the over-long one", us.count())
	}
}

// TestUsageOffsetFiles checks where the offsets are kept: a 0700 folder under the cache folder, one 0600 file for each
// transcript named by the hex SHA-256 of its path, holding numbers and a hash and no path.
func TestUsageOffsetFiles(t *testing.T) {
	_, _, url := newUsageServer(t)
	usageEnv(t, url)
	dir := t.TempDir()
	path := writeFile(t, dir, "s.jsonl", lines(tline{id: "m1"}))
	quiet(t, runUsageOut(t, usageEventJSON(t, "Stop", path, nil)))

	state := usageStateDir(t)
	info, err := os.Stat(state)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Errorf("state folder mode %v, want 0700", info.Mode().Perm())
	}
	entries, err := os.ReadDir(state)
	if err != nil || len(entries) != 1 {
		t.Fatalf("state folder holds %d entries (%v), want one offset file", len(entries), err)
	}
	name := entries[0].Name()
	if len(name) != 64+len(".json") || !strings.HasSuffix(name, ".json") {
		t.Errorf("offset file name %q is not a hex SHA-256 and .json", name)
	}
	fi, _ := entries[0].Info()
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("offset file mode %v, want 0600", fi.Mode().Perm())
	}
	raw := readBytes(t, filepath.Join(state, name))
	if bytes.Contains(raw, []byte(dir)) || bytes.Contains(raw, []byte("s.jsonl")) {
		t.Errorf("the offset file holds the path: %s", raw)
	}
	st := savedState(t, path)
	if st.Offset != int64(len(lines(tline{id: "m1"}))) || st.Size != st.Offset || st.HeadLen != int(st.Size) || len(st.HeadSHA256) != 64 {
		t.Errorf("offset file %+v: want offset and size %d, the whole small file as the head, and a SHA-256", st, len(lines(tline{id: "m1"})))
	}
}
