package mcp_test

import (
	"strings"
	"testing"
)

// TestToolResultsCarryTheSecretWarning calls learning_add and event_log over the real protocol
// with a fake secret. Each result is a success, not a tool error, and carries a warnings list
// that names the field and the kind and does not hold the secret. A clean call has no key. The
// MCP adapter returns the core value as it is, so the list rides in the same JSON.
func TestToolResultsCarryTheSecretWarning(t *testing.T) {
	svc, _ := newService(t)
	cs := connect(t, svc, acme)
	// Built from pieces, so no line of the source is a whole credential.
	secret := "gh" + "p_" + strings.Repeat("y", 36)

	// mustCall fails the test on a tool error, so a warned write that was refused would fail here.
	out := mustCall(t, cs, "learning_add", map[string]any{"agent": "main", "kind": "finding", "title": "t", "body": "key " + secret})
	warnings, ok := out["warnings"].([]any)
	if !ok || len(warnings) != 1 {
		t.Fatalf("learning_add result has warnings %v, want one", out["warnings"])
	}
	w := warnings[0].(map[string]any)
	if w["field"] != "body" || w["kind"] != "github-token" || w["code"] != "possible_secret" {
		t.Errorf("warning = %v, want body, github-token, possible_secret", w)
	}
	if strings.Contains(w["message"].(string), secret) {
		t.Errorf("the warning message holds the secret: %v", w["message"])
	}

	task := mustCall(t, cs, "task_start", map[string]any{"agent": "main", "title": "t", "goal": "g"})
	ev := mustCall(t, cs, "event_log", map[string]any{"agent": "main", "task_id": task["id"], "kind": "note", "text": "saw " + secret})
	if ws, _ := ev["warnings"].([]any); len(ws) != 1 {
		t.Errorf("event_log result has warnings %v, want one", ev["warnings"])
	}

	clean := mustCall(t, cs, "learning_add", map[string]any{"agent": "main", "kind": "finding", "title": "t3", "body": "plain"})
	if _, has := clean["warnings"]; has {
		t.Errorf("a clean result has a warnings key: %v", clean)
	}
}
