package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/djm56/cairnbook/internal/api"
	"github.com/djm56/cairnbook/internal/core"
)

// TestWriteAnswersCarryTheSecretWarning posts a learning and an event with a fake secret
// through the HTTP handlers. Each answer is 200, carries a warning that names the field and the
// kind, and the warnings hold none of the secret. The failure hook sees nothing.
func TestWriteAnswersCarryTheSecretWarning(t *testing.T) {
	var f failures
	h := api.Handler(openLocal(t), api.UnauthenticatedHeaderCaller, f.hook())
	// Built from pieces, so no line of the source is a whole credential.
	secret := "gh" + "p_" + strings.Repeat("z", 36)

	rec := serve(h, http.MethodPost, api.Prefix+api.RouteLearningAdd,
		`{"kind":"finding","title":"t","body":"the token is `+secret+`"}`, agentHeaders)
	if rec.Code != http.StatusOK {
		t.Fatalf("learning_add: status %d: %s", rec.Code, rec.Body.String())
	}
	var l core.Learning
	if err := json.Unmarshal(rec.Body.Bytes(), &l); err != nil {
		t.Fatal(err)
	}
	if len(l.Warnings) != 1 || l.Warnings[0].Field != "body" || l.Warnings[0].Kind != "github-token" {
		t.Fatalf("learning_add warnings = %+v, want one for body, github-token", l.Warnings)
	}
	wire, _ := json.Marshal(l.Warnings)
	if strings.Contains(string(wire), secret) {
		t.Errorf("the warning holds the secret: %s", wire)
	}

	start := serve(h, http.MethodPost, api.Prefix+api.RouteTaskStart, `{"title":"t","goal":"g"}`, agentHeaders)
	var started core.TaskStartResult
	if err := json.Unmarshal(start.Body.Bytes(), &started); err != nil || started.ID == "" {
		t.Fatalf("task_start: %v: %s", err, start.Body.String())
	}
	rec = serve(h, http.MethodPost, api.Prefix+api.RouteEventLog,
		`{"task_id":"`+started.ID+`","kind":"note","text":"saw `+secret+`"}`, agentHeaders)
	if rec.Code != http.StatusOK {
		t.Fatalf("event_log: status %d: %s", rec.Code, rec.Body.String())
	}
	var ev core.Event
	if err := json.Unmarshal(rec.Body.Bytes(), &ev); err != nil {
		t.Fatal(err)
	}
	if len(ev.Warnings) != 1 || ev.Warnings[0].Field != "text" {
		t.Errorf("event_log warnings = %+v, want one for text", ev.Warnings)
	}

	// A clean write has no warnings key on the wire.
	rec = serve(h, http.MethodPost, api.Prefix+api.RouteLearningAdd, `{"kind":"finding","title":"t","body":"plain"}`, agentHeaders)
	if strings.Contains(rec.Body.String(), `"warnings"`) {
		t.Errorf("a clean answer has a warnings key: %s", rec.Body.String())
	}
	if len(f.errs) != 0 {
		t.Errorf("the failure hook received %v, want nothing", f.errs)
	}
}
