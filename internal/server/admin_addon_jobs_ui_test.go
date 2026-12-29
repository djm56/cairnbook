package server

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/store"
)

// The paused-job notice and the resume (PLAN M6.8 item 2 cut c) over a real listener, the real core and the
// real store, with the test add-on "demo-addon", which declares the job "nightly".

// pauseDemoJob writes a paused job row for demo-addon as the scheduler would after five failures in a row,
// with lastError as its stored error.
func pauseDemoJob(t *testing.T, st *store.Store, lastError string) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	err := st.WithTx(ctx, func(q store.Querier) error {
		claim, ok, err := store.ClaimJob(ctx, q, "demo-addon", "test", now, now, now.Add(time.Hour))
		if err != nil || !ok {
			t.Fatalf("claim: ok=%v err=%v", ok, err)
		}
		return store.FinishJob(ctx, q, "demo-addon", claim.RunID, "test", now, store.JobOutcome{
			Result: store.JobError, Error: lastError, NextRunAt: now.Add(time.Minute), Failures: 5, Paused: true,
		})
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestPausedJobNoticeAndResumeOverTheRealServer: an admin's dashboard shows the notice for a paused job, naming
// the add-on and job and linking to the Add-ons page; an operator's dashboard does not. A key session, of an
// admin's own key, cannot resume (403, nothing changes). The admin resumes it: the job runs again one interval
// from now, one event names the add-on and the job only, the notice is gone, and a second resume is a 409.
func TestPausedJobNoticeAndResumeOverTheRealServer(t *testing.T) {
	e := newAdminEnvWith(t, testAddons(t, false))
	boss := e.stored("boss").ID
	e.user("ana", "operator")
	opKey, _ := e.key(boss, "boss-op", "operator")
	pauseDemoJob(t, e.st, "provider unreachable")

	_, body := e.get(nil, "/ui/")
	for _, want := range []string{"The nightly job of Demo add-on is paused.", "failed 5 times in a row", "provider unreachable", `href="/ui/admin/addons#addon-demo-addon-title"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the admin's dashboard lacks %q", want)
		}
	}
	ana := signedIn(t, e.c, e.base, "ana", adminPW)
	if _, body := e.get(ana, "/ui/"); strings.Contains(body, "is paused") || strings.Contains(body, "provider unreachable") {
		t.Error("an operator's dashboard shows the paused job")
	}
	if _, body := e.get(nil, "/ui/admin/addons"); !strings.Contains(body, `action="/ui/admin/addons/demo-addon/resume-job"`) {
		t.Error("the Add-ons page has no resume form for the paused job")
	}

	resp, _ := e.post(e.keySession(opKey), "/ui/admin/addons/demo-addon/resume-job", url.Values{})
	if resp.StatusCode != 403 {
		t.Errorf("a key session resuming: status %d, want 403", resp.StatusCode)
	}
	resp, _ = e.post(ana, "/ui/admin/addons/demo-addon/resume-job", url.Values{})
	if resp.StatusCode != 403 {
		t.Errorf("an operator resuming: status %d, want 403", resp.StatusCode)
	}
	if j, err := store.GetJob(context.Background(), e.st, "demo-addon"); err != nil || !j.Paused || eventRows(t, e.st, "addon.job_resume") != 0 {
		t.Fatalf("a refused resume changed the job or wrote an event: %+v, %v", j, err)
	}

	before := time.Now().UTC()
	resp, _ = e.post(nil, "/ui/admin/addons/demo-addon/resume-job", url.Values{})
	if resp.StatusCode != 303 || resp.Header.Get("Location") != "/ui/admin/addons?done=resume" {
		t.Fatalf("resume: status %d, location %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	j, err := store.GetJob(context.Background(), e.st, "demo-addon")
	if err != nil || j.Paused || j.Failures != 0 || j.NextRunAt.Before(before.Add(23*time.Hour)) {
		t.Fatalf("job after resume = %+v, %v; want unpaused, no failures and due about a day from now", j, err)
	}
	var detail string
	if err := e.st.QueryRowContext(context.Background(), `SELECT detail FROM account_events WHERE action = 'addon.job_resume'`).Scan(&detail); err != nil ||
		detail != `{"addon":"demo-addon","job":"nightly"}` {
		t.Errorf("event detail = %q, %v", detail, err)
	}
	if _, body := e.get(nil, "/ui/"); strings.Contains(body, "is paused") {
		t.Error("the notice is still shown after the resume")
	}
	if resp, _ := e.post(nil, "/ui/admin/addons/demo-addon/resume-job", url.Values{}); resp.StatusCode != 409 {
		t.Errorf("a second resume: status %d, want 409", resp.StatusCode)
	}
}
