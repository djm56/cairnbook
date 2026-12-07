package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/djm56/cairnbook/internal/api"
	"github.com/djm56/cairnbook/internal/core"
	"github.com/djm56/cairnbook/internal/store"
)

// TestMCPRefusesWithoutAServer checks D11 and #66: cairnbook mcp refuses to start with
// no server, names the fix, and writes nothing to stdout, which is the protocol's.
// CLAUDE_PROJECT_DIR points at an empty directory so no .cairnbook.toml is read.
func TestMCPRefusesWithoutAServer(t *testing.T) {
	t.Setenv("CAIRNBOOK_SERVER", "")
	t.Setenv("CAIRNBOOK_PROJECT", "acme-api")
	t.Setenv("CLAUDE_PROJECT_DIR", t.TempDir())

	var stdout, stderr bytes.Buffer
	code := serveMCP(nil, io.NopCloser(strings.NewReader("")), &stdout, &stderr)
	if code != 1 {
		t.Errorf("exit code %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "cairnbook init") || !strings.Contains(stderr.String(), "CAIRNBOOK_SERVER") {
		t.Errorf("stderr %q does not name the fix", stderr.String())
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout %q, want nothing: it is the protocol's", stdout.String())
	}
}

// TestMCPTakesNoArguments checks that a sub-command with arguments is a usage error,
// before any server is looked for.
func TestMCPTakesNoArguments(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"mcp", "--stdio"}, &stdout, &stderr); code != 2 {
		t.Errorf("exit code %d, want 2", code)
	}
	if !strings.Contains(stderr.String(), "takes no arguments") {
		t.Errorf("stderr %q does not say so", stderr.String())
	}
}

// TestMCPStdioFlow runs cairnbook mcp over pipes standing in for its stdin and stdout,
// and drives a small task through it with the MCP SDK's client. Each call goes
// through the server (api over a real core.Local), and the session ends cleanly
// when the client closes its end.
func TestMCPStdioFlow(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "cairnbook.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	local := core.NewLocal(st)
	srv := httptest.NewServer(api.Handler(local, api.UnauthenticatedHeaderCaller, nil))
	t.Cleanup(srv.Close)

	// An agent-scoped directive for main: task_current with no agent argument lists it,
	// because the session runs its reads as CAIRNBOOK_AGENT (#218).
	const mainRule = "Main reads the brief first"
	op := core.WithCaller(context.Background(), core.Caller{Role: core.RoleOperator, Agent: "donovan"})
	if _, err := local.DirectiveRatify(op, core.DirectiveRatifyRequest{Scope: core.ScopeAgent, Agent: "main", Title: mainRule, Rule: "r"}); err != nil {
		t.Fatalf("ratify: %v", err)
	}

	t.Setenv("CAIRNBOOK_SERVER", srv.URL)
	t.Setenv("CAIRNBOOK_PROJECT", "acme-api")
	t.Setenv("CAIRNBOOK_AGENT", "main")
	t.Setenv("CLAUDE_PROJECT_DIR", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CAIRNBOOK_API_KEY", testAPIKey(t))

	// The server reads what the client writes, and the client reads what it writes.
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	var stderr bytes.Buffer
	done := make(chan int, 1)
	go func() { done <- serveMCP(nil, inR, outW, &stderr) }()

	// The deadline is for a server that refuses to start: the client then waits on a pipe
	// nothing writes, and the test fails here instead of hanging.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	mc := mcpsdk.NewClient(&mcpsdk.Implementation{Name: "stdio-test", Version: "0"}, nil)
	cs, err := mc.Connect(ctx, &mcpsdk.IOTransport{Reader: outR, Writer: inW}, nil)
	if err != nil {
		t.Fatalf("connect over stdio: %v", err)
	}

	res, err := cs.CallTool(ctx, &mcpsdk.CallToolParams{Name: "task_start", Arguments: map[string]any{
		"agent": "main", "title": "Stdio flow", "goal": "Reach the server over pipes.",
	}})
	if err != nil || res.IsError {
		t.Fatalf("task_start over stdio: %v, %+v", err, res)
	}
	var started struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal([]byte(res.Content[0].(*mcpsdk.TextContent).Text), &started); err != nil {
		t.Fatalf("task_start result: %v", err)
	}
	if started.ID == "" || started.Status != "active" {
		t.Fatalf("task_start = %+v, want an active task", started)
	}

	// The task is on the server, so task_current over the same session finds it.
	res, err = cs.CallTool(ctx, &mcpsdk.CallToolParams{Name: "task_current"})
	if err != nil || res.IsError {
		t.Fatalf("task_current over stdio: %v, %+v", err, res)
	}
	if text := res.Content[0].(*mcpsdk.TextContent).Text; !strings.Contains(text, started.ID) {
		t.Errorf("task_current = %s, want task %s", text, started.ID)
	} else if !strings.Contains(text, mainRule) {
		t.Errorf("task_current with no agent argument and CAIRNBOOK_AGENT=main = %s, want main's directive %q", text, mainRule)
	}

	if err := cs.Close(); err != nil {
		t.Fatalf("close the client session: %v", err)
	}
	_ = inW.Close()
	select {
	case code := <-done:
		if code != 0 {
			t.Errorf("serveMCP exit code %d, want 0 (stderr %q)", code, stderr.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("serveMCP did not return after the client closed")
	}
}

// TestMCPSaysWhenCAIRNBOOK_AGENTIsRefused checks that a CAIRNBOOK_AGENT the wire form refuses is
// named on stderr at start, and the adapter still serves, with no session agent (#218).
func TestMCPSaysWhenCAIRNBOOK_AGENTIsRefused(t *testing.T) {
	t.Setenv("CAIRNBOOK_SERVER", "http://127.0.0.1:1")
	t.Setenv("CAIRNBOOK_PROJECT", "acme-api")
	t.Setenv("CAIRNBOOK_AGENT", " main")
	t.Setenv("CLAUDE_PROJECT_DIR", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CAIRNBOOK_API_KEY", testAPIKey(t))

	var stdout, stderr bytes.Buffer
	code := serveMCP(nil, io.NopCloser(strings.NewReader("")), &stdout, &stderr)
	if !strings.Contains(stderr.String(), "CAIRNBOOK_AGENT is set but refused") {
		t.Errorf("stderr = %q, want it to say CAIRNBOOK_AGENT was refused", stderr.String())
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want nothing: it is the protocol's", stdout.String())
	}
	_ = code // the session ends at once on the empty stdin; its exit code is not this test's
}
