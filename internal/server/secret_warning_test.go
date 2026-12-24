package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/djm56/cairnbook/internal/auth"
)

// TestSecretWarningOverTheServedPathLeavesTheLogClean writes a learning with a fake secret
// through the whole server, with a key, over a real listener. The answer is 200 and carries the
// warning, and neither the answer's warnings nor the server's log hold the secret. The text the
// agent wrote is the agent's own write and is stored; the check adds nothing that repeats it.
func TestSecretWarningOverTheServedPathLeavesTheLogClean(t *testing.T) {
	st := openStore(t)
	key := addKey(t, st, "ci", auth.ScopeAgent)
	var logs syncBuffer
	base := startServer(t, Handler(st, testLogger(&logs)), nil)
	// Built from pieces, so no line of the source is a whole credential.
	secret := "gh" + "p_" + strings.Repeat("x", 36)

	resp, body := send(t, client(nil), http.MethodPost, base+"/v1/agent/learning_add",
		`{"kind":"finding","title":"t","body":"the token is `+secret+`"}`, callHeaders(key))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("learning_add = %d: %s", resp.StatusCode, body)
	}
	text := string(body)
	if !strings.Contains(text, `"warnings":[{"code":"possible_secret","field":"body","kind":"github-token"`) {
		t.Errorf("the answer has no warning for body: %s", text)
	}
	// The learning echoes the agent's own body; the warning must not repeat the value.
	warnings := text[strings.Index(text, `"warnings"`):]
	if strings.Contains(warnings, secret) {
		t.Errorf("the warning holds the secret: %s", warnings)
	}
	if strings.Contains(logs.String(), secret) || strings.Contains(logs.String(), "ghp_") {
		t.Errorf("the log holds the secret: %q", logs.String())
	}
}
