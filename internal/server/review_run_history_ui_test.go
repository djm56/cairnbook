package server

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/addons"
	"github.com/djm56/cairnbook/internal/store"
)

// The AI review's run history page over a real listener, the real core and the real store (PLAN M6.8 item 6
// cut (f)): an admin's password session reads it, an API key of any scope does not, and the page shows the
// counts of the stored runs and none of the text a run row could hold.

// runHistoryPath is the page's address.
const runHistoryPath = "/ui/admin/ai-review/runs"

// recordReviewRun writes one finished run row of the AI review's job, as the scheduler does, with the error text
// and the detail given.
func recordReviewRun(t *testing.T, st *store.Store, at time.Time, result, runError, detail string) {
	t.Helper()
	ctx := context.Background()
	if err := st.WithTx(ctx, func(q store.Querier) error {
		claim, ok, err := store.ClaimJob(ctx, q, addons.AIReviewKey, "test-owner", at, at, at.Add(time.Hour))
		if err != nil || !ok {
			t.Fatalf("claim: ok=%v err=%v", ok, err)
		}
		return store.FinishJob(ctx, q, addons.AIReviewKey, claim.RunID, "test-owner", at.Add(20*time.Second), store.JobOutcome{
			Result: result, Error: runError, NextRunAt: at.Add(time.Hour), Duration: 20 * time.Second, Detail: detail,
		})
	}); err != nil {
		t.Fatal(err)
	}
}

// TestReviewRunHistoryRefusesEveryKeyAndOtherRole: no session and an Authorization header are the 303 to
// sign-in, a key session of any scope (an admin owner's key included) is 403 session_required, an operator's
// and a viewer's password session are 403 admin_only, and none of them sees a count of a run.
func TestReviewRunHistoryRefusesEveryKeyAndOtherRole(t *testing.T) {
	e := newAdminEnv(t)
	boss := e.stored("boss").ID
	e.user("ana", "operator")
	e.user("vera", "viewer")
	opKey, _ := e.key(boss, "boss-op", "operator")
	viewKey, _ := e.key(boss, "boss-view", "viewer")
	agentKey, _ := e.key(boss, "boss-agent", "agent")
	recordReviewRun(t, e.st, time.Now().UTC().Add(-time.Hour), store.JobOK, "", `{"learnings":4242,"suggestions":3131}`)

	for name, hdr := range map[string]map[string]string{
		"no session":                  nil,
		"an operator key as a header": {"Authorization": "Bearer " + opKey},
		"an agent key as a header":    {"Authorization": "Bearer " + agentKey},
	} {
		resp, body := send(t, e.c, http.MethodGet, e.base+runHistoryPath, "", hdr)
		if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/ui/signin" || strings.Contains(string(body), "4242") {
			t.Errorf("%s: status %d, location %q; want 303 to sign-in", name, resp.StatusCode, resp.Header.Get("Location"))
		}
	}
	for name, s := range map[string]*http.Cookie{"operator key (admin owner)": e.keySession(opKey), "viewer key (admin owner)": e.keySession(viewKey)} {
		if resp, body := e.get(s, runHistoryPath); resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "This needs a signed-in password session.") || strings.Contains(body, "4242") {
			t.Errorf("%s: status %d, want 403 session_required", name, resp.StatusCode)
		}
	}
	for name, user := range map[string]string{"operator": "ana", "viewer": "vera"} {
		s := signedIn(t, e.c, e.base, user, adminPW)
		if resp, body := e.get(s, runHistoryPath); resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "This needs an admin.") || strings.Contains(body, "4242") {
			t.Errorf("%s session: status %d, want 403 admin_only", name, resp.StatusCode)
		}
	}
}

// TestReviewRunHistoryShowsCountsAndNoRunText: an admin reads the stored runs newest first, with their counts and
// the priced cost, and the page holds neither the error text of a failed run nor a field of the detail that is not
// a count.
func TestReviewRunHistoryShowsCountsAndNoRunText(t *testing.T) {
	e := newAdminEnv(t)
	const secret = "sk-ant-api03-not-a-real-key"
	now := time.Now().UTC().Add(-48 * time.Hour)
	recordReviewRun(t, e.st, now, store.JobOK, "",
		`{"projects":2,"calls":1,"learnings":9,"suggestions":7,"refused_replies":1,"input_tokens":1200,"output_tokens":340,"cost_nano_usd":12345000,"cost_limits":"priced","note":"`+secret+`"}`)
	recordReviewRun(t, e.st, now.Add(24*time.Hour), store.JobError, "the AI provider answered HTTP 401 "+secret, `{"learnings":3}`)

	resp, body := e.get(nil, runHistoryPath)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d, want 200", resp.StatusCode)
	}
	for _, want := range []string{"2 runs", `data-label="Learnings sent">9<`, `data-label="Suggestions written">7<`, "1200 in, 340 out", "$0.0123", ">completed<", ">failed<", `data-label="Learnings sent">3<`} {
		if !strings.Contains(body, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	if strings.Index(body, `data-label="Learnings sent">3<`) > strings.Index(body, `data-label="Learnings sent">9<`) {
		t.Error("the runs are not newest first")
	}
	if strings.Contains(body, secret) || strings.Contains(body, "HTTP 401") {
		t.Error("the page carries text a run row held")
	}
	if resp, _ := e.get(nil, runHistoryPath+"?page=0"); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("page 0: status %d, want 400", resp.StatusCode)
	}
}
