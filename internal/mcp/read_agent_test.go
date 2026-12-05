package mcp_test

import (
	"context"
	"strings"
	"testing"

	"github.com/djm56/cairnbook/internal/core"
	cairnbookmcp "github.com/djm56/cairnbook/internal/mcp"
)

// ratifyForMain ratifies one agent-scoped directive for the role main, as the operator, straight
// through core, and returns its title.
func ratifyForMain(t *testing.T, local *core.Local) string {
	t.Helper()
	op := core.WithCaller(context.Background(), core.Caller{Role: core.RoleOperator, Agent: "donovan"})
	const title = "Main runs the tests before a close"
	if _, err := local.DirectiveRatify(op, core.DirectiveRatifyRequest{Scope: core.ScopeAgent, Agent: "main", Title: title, Rule: "r"}); err != nil {
		t.Fatalf("ratify: %v", err)
	}
	return title
}

// directiveTitles returns the titles of the directives in a task_current or recall answer.
func directiveTitles(t *testing.T, out map[string]any) []string {
	t.Helper()
	if out["directives"] == nil {
		return nil // an empty list is left out of the answer
	}
	items, ok := out["directives"].([]any)
	if !ok {
		t.Fatalf("directives is %T, want a list: %v", out["directives"], out)
	}
	var titles []string
	for _, it := range items {
		if d, ok := it.(map[string]any); ok {
			titles = append(titles, d["title"].(string))
		}
	}
	return titles
}

func hasTitle(titles []string, want string) bool {
	for _, s := range titles {
		if s == want {
			return true
		}
	}
	return false
}

// TestReadWithNoAgentArgumentKeepsTheSessionAgentsDirectives is #218: a read that leaves its agent
// argument out runs as the session's agent (CAIRNBOOK_AGENT), so task_current and recall still
// list that agent's agent-scoped directives.
func TestReadWithNoAgentArgumentKeepsTheSessionAgentsDirectives(t *testing.T) {
	svc, local := newService(t)
	title := ratifyForMain(t, local)
	cs := connect(t, svc, cairnbookmcp.Project{Name: "acme-api", Agent: "main"})

	if got := directiveTitles(t, mustCall(t, cs, "task_current", nil)); !hasTitle(got, title) {
		t.Errorf("task_current with no agent argument: directives %q, want %q among them", got, title)
	}
	if got := directiveTitles(t, mustCall(t, cs, "recall", map[string]any{"goal": "fix the build"})); !hasTitle(got, title) {
		t.Errorf("recall with no agent argument: directives %q, want %q among them", got, title)
	}

	// The argument still wins over the session's agent.
	if got := directiveTitles(t, mustCall(t, cs, "task_current", map[string]any{"agent": "reviewer"})); hasTitle(got, title) {
		t.Errorf("task_current as reviewer: directives %q, want main's %q left out", got, title)
	}
	if got := directiveTitles(t, mustCall(t, cs, "recall", map[string]any{"goal": "g", "agent": "reviewer"})); hasTitle(got, title) {
		t.Errorf("recall as reviewer: directives %q, want main's %q left out", got, title)
	}
}

// TestReadAgentArgumentReachesRecall checks the argument alone, with no session agent: recall's
// agent argument names the role, and a read with no agent anywhere lists no agent-scoped directive
// (CONTRACT §9 item 49).
func TestReadAgentArgumentReachesRecall(t *testing.T) {
	svc, local := newService(t)
	title := ratifyForMain(t, local)
	cs := connect(t, svc, acme)

	if got := directiveTitles(t, mustCall(t, cs, "recall", map[string]any{"goal": "g", "agent": "main"})); !hasTitle(got, title) {
		t.Errorf("recall with agent main: directives %q, want %q among them", got, title)
	}
	if got := directiveTitles(t, mustCall(t, cs, "task_current", nil)); hasTitle(got, title) {
		t.Errorf("task_current with no agent anywhere: directives %q, want none agent-scoped", got)
	}
}

// TestSessionAgentIsNeverAWritesAgent checks that CAIRNBOOK_AGENT does not stand in for a write's
// agent argument: the agent a write stores is the one the call passes (CONTRACT §1.1).
func TestSessionAgentIsNeverAWritesAgent(t *testing.T) {
	svc, _ := newService(t)
	cs := connect(t, svc, cairnbookmcp.Project{Name: "acme-api", Agent: "main"})
	text, isErr := call(t, cs, "task_start", map[string]any{"title": "t", "goal": "g"})
	got := errorOf(t, text, isErr)
	if got.Kind != "invalid" || !strings.Contains(got.Message, "pass your name as the agent argument") {
		t.Errorf("write with no agent argument in a session with an agent: %+v, want invalid asking for the agent argument", got)
	}
}
