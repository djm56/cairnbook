package ui

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/core"
)

// The paused-job notice, the card's resume form and the resume route (PLAN M6.8 item 2 cut c), over the
// fake admin calls. The refusal of a key session and of another role on the resume route is walked by
// TestEveryAdminRouteIsForAnAdminSessionOnly, which reads the route table; the real core is checked in
// internal/core and internal/server.

// pausedDemo is one paused job of demo-addon, as core answers it.
func pausedDemo() []core.PausedJob {
	return []core.PausedJob{{
		AddonKey: "demo-addon", AddonName: "Demo add-on", Job: "nightly",
		PausedAt: time.Date(2026, 12, 28, 3, 15, 0, 0, time.UTC), Failures: 5, LastError: "provider said <b>no</b>",
	}}
}

// TestAddonsPageShowsAPausedJobWithAResumeForm: a paused job's card says so, with the count, the time and
// the stored error (escaped), and has a resume form with the csrf value. An add-on whose job is not paused
// has no such form.
func TestAddonsPageShowsAPausedJobWithAResumeForm(t *testing.T) {
	hr, fa := adminHarness(t)
	admin := adminSession(hr)
	fa.addonList = demoAddonList()
	fa.pausedJobs = pausedDemo()
	b := hr.do(http.MethodGet, pathAdminAddons, "", admin, nil).body.String()
	for _, want := range []string{
		"The nightly job is paused.", "failed 5 times in a row", "2026-12-28", "Last error: provider said &lt;b&gt;no&lt;/b&gt;",
		`action="/ui/admin/addons/demo-addon/resume-job"`,
	} {
		if !strings.Contains(b, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	if strings.Contains(b, "<b>no</b>") {
		t.Error("the error text was not escaped")
	}
	if strings.Contains(b, `/addons/plain/resume-job`) || strings.Count(b, "resume-job") != 1 {
		t.Error("a resume form is drawn for a job that is not paused")
	}
	fa.pausedJobs = nil
	if b := hr.do(http.MethodGet, pathAdminAddons, "", admin, nil).body.String(); strings.Contains(b, "resume-job") || strings.Contains(b, "is paused") {
		t.Error("the page shows a paused job when none is paused")
	}
}

// TestResumeJobPostCallsCoreAndAnswersByKind: the route passes the key to core, answers a good resume with
// a 303 to a fixed notice, answers core's refusal with 409 and its message, and does not call core without
// the csrf value.
func TestResumeJobPostCallsCoreAndAnswersByKind(t *testing.T) {
	hr, fa := adminHarness(t)
	admin := adminSession(hr)
	fa.addonList = demoAddonList()
	rec := postAdmin(hr, "/ui/admin/addons/demo-addon/resume-job", admin, csrfForm(admin), nil)
	if rec.status() != http.StatusSeeOther || rec.Header().Get("Location") != pathAdminAddons+"?done=resume" ||
		len(fa.jobResumes) != 1 || fa.jobResumes[0].Key != "demo-addon" {
		t.Fatalf("resume: status %d, location %q, calls %+v", rec.status(), rec.Header().Get("Location"), fa.jobResumes)
	}
	if b := hr.do(http.MethodGet, pathAdminAddons+"?done=resume", "", admin, nil).body.String(); !strings.Contains(b, "The job was resumed.") {
		t.Error("the notice of a good resume is not shown")
	}
	fa.err = core.Refused("the job of add-on demo-addon is not paused")
	rec = postAdmin(hr, "/ui/admin/addons/demo-addon/resume-job", admin, csrfForm(admin), nil)
	if rec.status() != http.StatusConflict || !strings.Contains(rec.body.String(), "is not paused") {
		t.Errorf("a refused resume: status %d", rec.status())
	}
	fa.err = nil
	n := len(fa.jobResumes)
	if rec := postAdmin(hr, "/ui/admin/addons/demo-addon/resume-job", admin, url.Values{}, nil); rec.status() == http.StatusSeeOther || len(fa.jobResumes) != n {
		t.Errorf("a post with no csrf value: status %d, resumes %d", rec.status(), len(fa.jobResumes))
	}
}

// TestDashboardNoticeOfAPausedJobIsForAnAdminSessionOnly: an admin's dashboard names the add-on and the job,
// the failures, the time and the stored error, and links to the add-on's card; an operator, a viewer and a
// key session see nothing of it and cause no read of the paused jobs. No notice is drawn when nothing is
// paused, and a failed read draws none but leaves the dashboard.
func TestDashboardNoticeOfAPausedJobIsForAnAdminSessionOnly(t *testing.T) {
	hr, fa := adminHarness(t)
	admin := adminSession(hr)
	op, _ := hr.userSession("ops-user", "operator", false)
	view, _ := hr.userSession("view-user", "viewer", false)
	fa.pausedJobs = pausedDemo()

	d := hr.do(http.MethodGet, pathRoot, "", admin, nil).body.String()
	for _, want := range []string{
		"The nightly job of Demo add-on is paused.", "failed 5 times in a row", "2026-12-28", "Last error: provider said &lt;b&gt;no&lt;/b&gt;",
		`href="/ui/admin/addons#addon-demo-addon-title"`,
	} {
		if !strings.Contains(d, want) {
			t.Errorf("the admin's dashboard lacks %q", want)
		}
	}
	reads := fa.pausedReads
	for name, ck := range map[string]*http.Cookie{"operator": op, "viewer": view, "key session": hr.keySession(hr.opID)} {
		d := hr.do(http.MethodGet, pathRoot, "", ck, nil).body.String()
		for _, leak := range []string{"is paused", "nightly", "Demo add-on", "provider said", "/ui/admin/addons"} {
			if strings.Contains(d, leak) {
				t.Errorf("the dashboard of a %s shows %q", name, leak)
			}
		}
	}
	if fa.pausedReads != reads {
		t.Errorf("a non-admin dashboard read the paused jobs %d times", fa.pausedReads-reads)
	}

	fa.pausedJobs = nil
	if d := hr.do(http.MethodGet, pathRoot, "", admin, nil).body.String(); strings.Contains(d, "is paused") {
		t.Error("a notice is drawn when no job is paused")
	}
	fa.pausedJobs, fa.pausedErr = pausedDemo(), core.AdminOnly("no")
	if rec := hr.do(http.MethodGet, pathRoot, "", admin, nil); rec.status() != http.StatusOK || strings.Contains(rec.body.String(), "is paused") {
		t.Errorf("a failed read of the paused jobs: status %d, want the dashboard with no notice", rec.status())
	}
}
