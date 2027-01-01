package server

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/djm56/cairnbook/internal/addons"
	"github.com/djm56/cairnbook/internal/secretbox"
)

// The "Test connection" action of the AI review's card over the real server, core, store and outbound client
// (PLAN M6.8 item 10): the key is read from the store, sent to a fake provider on a loopback address, and the
// provider's answer, which reflects the key, reaches neither the page, the log, nor the audit trail. The refusal
// of a key session and of another role on the route is walked by TestAddonRoutesRefuseEveryKeyAndOtherRole.

// TestAIReviewTestConnectionRefusesWhileOffAndInsideTheCooldown: an admin stores a key, turns the add-on on, saves a base URL that
// is the fake provider and presses Test connection. A test before the add-on is on makes no call (CONTRACT item
// 94), and a press inside the cooldown of the last one makes none either.
func TestAIReviewTestConnectionRefusesWhileOffAndInsideTheCooldown(t *testing.T) {
	box, err := secretbox.New(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer provider.Close()

	e := newAdminEnvWith(t, AddonSetup{Registry: addons.Builtin(), SecretBox: box})
	path := "/ui/admin/addons/ai-review/"

	settings := url.Values{
		"set-provider": {"openai-compatible"}, "set-base-url": {provider.URL}, "set-model": {"model-TYPED-1"},
		"set-schedule": {"every-hours"}, "set-every-hours": {"24"}, "set-daily-time": {"03:00"}, "set-time-zone": {"UTC"},
		"set-projects": {""}, "set-learnings-per-run": {"50"}, "set-proposals-per-run": {"3"},
		"set-tokens-per-run": {"200000"}, "set-cost-per-day-cents": {"100"}, "set-cost-per-month-cents": {"1000"}, "set-allowed-ranges": {""},
	}
	if resp, _ := e.post(nil, path+"settings", settings); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("settings: status %d", resp.StatusCode)
	}
	if resp, _ := e.post(nil, path+"key", url.Values{"secret": {providerKeyText}}); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("set key: status %d", resp.StatusCode)
	}

	// Off: no call. The card has the button.
	if _, body := e.get(nil, "/ui/admin/addons"); !strings.Contains(body, `action="`+path+`test"`) {
		t.Error("the card has no Test connection form")
	}
	resp, body := e.post(nil, path+"test", url.Values{})
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "The add-on is not active") || calls.Load() != 0 {
		t.Fatalf("a test while off: status %d, %d provider calls", resp.StatusCode, calls.Load())
	}

	if resp, _ := e.post(nil, path+"enable", url.Values{}); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("enable: status %d", resp.StatusCode)
	}
	// The cooldown starts at the test above, so a press now is held back. A real clock is the one in use, so the
	// check of the answer after the cooldown is in internal/reviewrun, with a clock the test moves.
	resp, body = e.post(nil, path+"test", url.Values{})
	if resp.StatusCode != http.StatusTooManyRequests || !strings.Contains(body, "A test ran a moment ago") || calls.Load() != 0 {
		t.Fatalf("a test inside the cooldown: status %d, %d provider calls", resp.StatusCode, calls.Load())
	}
}

// TestAIReviewTestConnectionKeepsTheKeyOutOfEverything: the first test of a server (no cooldown yet) with the
// add-on on reaches the provider once with the stored key in the Authorization header, and the answer, a 401
// whose body reflects that key, leaves it in no page, no log line and no audit row.
func TestAIReviewTestConnectionKeepsTheKeyOutOfEverything(t *testing.T) {
	box, err := secretbox.New(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	var sent atomic.Value
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		sent.Store(r.Header.Get("Authorization"))
		w.Header().Set("X-Echo", r.Header.Get("Authorization"))
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = fmt.Fprintf(w, `{"error":"invalid key %s"}`, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	}))
	defer provider.Close()

	e := newAdminEnvWith(t, AddonSetup{Registry: addons.Builtin(), SecretBox: box})
	path := "/ui/admin/addons/ai-review/"
	settings := url.Values{
		"set-provider": {"openai-compatible"}, "set-base-url": {provider.URL}, "set-model": {"model-TYPED-1"},
		"set-schedule": {"every-hours"}, "set-every-hours": {"24"}, "set-daily-time": {"03:00"}, "set-time-zone": {"UTC"},
		"set-projects": {""}, "set-learnings-per-run": {"50"}, "set-proposals-per-run": {"3"},
		"set-tokens-per-run": {"200000"}, "set-cost-per-day-cents": {"100"}, "set-cost-per-month-cents": {"1000"}, "set-allowed-ranges": {""},
	}
	// The settings come first: saving a changed base URL removes the stored key.
	e.post(nil, path+"settings", settings)
	if resp, _ := e.post(nil, path+"key", url.Values{"secret": {providerKeyText}}); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("set key: status %d", resp.StatusCode)
	}
	e.post(nil, path+"enable", url.Values{})

	resp, body := e.post(nil, path+"test", url.Values{})
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Unauthorised: the provider refused the key") || calls.Load() != 1 {
		t.Fatalf("the test: status %d, %d provider calls", resp.StatusCode, calls.Load())
	}
	if got, _ := sent.Load().(string); got != "Bearer "+providerKeyText {
		t.Errorf("the provider did not get the stored key as a Bearer token: got %q", got)
	}
	var events string
	if err := e.st.QueryRowContext(context.Background(), `SELECT COALESCE(group_concat(detail, ' '), '') FROM account_events`).Scan(&events); err != nil {
		t.Fatal(err)
	}
	for what, got := range map[string]string{"page": body, "log": e.logs.String(), "audit trail": events} {
		if strings.Contains(got, providerKeyText) || strings.Contains(got, "PROVIDER-middle") {
			t.Errorf("the %s holds the key", what)
		}
	}
	if line := e.logs.String(); !strings.Contains(line, "AI review connection test") || !strings.Contains(line, "result=unauthorised") || !strings.Contains(line, "addon=ai-review") {
		t.Errorf("the log has no line for the test: %q", line)
	}
	if _, page := e.get(nil, "/ui/admin/addons"); strings.Contains(page, providerKeyText) || strings.Contains(page, "PROVIDER-middle") {
		t.Error("the page holds the key after a test")
	}
}
