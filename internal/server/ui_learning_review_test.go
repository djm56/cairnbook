package server

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/core"
)

// reviewFixture seeds the pages fixture and returns its one learning's id, with a service to
// act on it as the agent "reviewer" of acme-api.
func reviewFixture(t *testing.T) (pages pageSessions, svc core.Service, agent context.Context, id int64, closedID string) {
	t.Helper()
	st := openStore(t)
	f := seedPages(t, st, plainText)
	local := core.NewLocal(st)
	agent = core.WithCaller(context.Background(), core.Caller{Project: "acme-api", Agent: "reviewer", Role: core.RoleAgent})
	list, err := local.LearningList(agent, core.LearningListRequest{})
	if err != nil || len(list.Learnings) != 1 {
		t.Fatalf("learning_list: %v, %d learnings", err, len(list.Learnings))
	}
	return startPages(t, st), local, agent, list.Learnings[0].ID, f.closedID
}

// TestLearningsPageShowsTheSuggestion checks #305 on the learnings page: an agent's newest
// suggestion is shown with its reason and cites, and the decide form starts on it with the
// reason as the note. A viewer sees the suggestion and no form.
func TestLearningsPageShowsTheSuggestion(t *testing.T) {
	s, svc, agent, id, closedID := reviewFixture(t)
	if _, err := svc.LearningRecommend(agent, core.LearningRecommendRequest{
		ID: id, Verdict: core.SuggestDefer, Reason: "Wait for the next release.",
		Cites: core.Cites{Tasks: []string{closedID}},
	}); err != nil {
		t.Fatalf("learning_recommend: %v", err)
	}
	_, body := readPage(t, noRedirect(), s.base+"/ui/p/acme-api/learnings", s.ops)
	for _, want := range []string{
		`<span class="pill pill-suggest-defer">suggests defer</span>`,
		`<span class="id">reviewer</span>`,
		`Wait for the next release.</div>`,
		`<a class="id" href="/ui/p/acme-api/tasks/` + closedID + `">` + closedID + `</a>`,
		`<option value="deferred" selected>deferred</option>`,
		`<textarea name="note" rows="2" required>Wait for the next release.</textarea>`,
		`starts on the suggestion`,
		`<input type="date" name="until"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the operator's page lacks %q", want)
		}
	}
	_, body = readPage(t, noRedirect(), s.base+"/ui/p/acme-api/learnings", s.viewers)
	if !strings.Contains(body, "suggests defer") || strings.Contains(body, `class="decide"`) {
		t.Error("the viewer's page should show the suggestion and no decide form")
	}
}

// TestDeferFromTheLearningsPage checks the Defer decision through the form (#305): the learning
// stays proposed, leaves the proposed list and is listed under deferred with its day.
func TestDeferFromTheLearningsPage(t *testing.T) {
	s, svc, agent, id, _ := reviewFixture(t)
	until := time.Now().UTC().AddDate(0, 0, 10).Format("2006-01-02")
	csrf := pageCSRF(t, s.base, "/ui/p/acme-api/learnings", s.ops)
	resp, body := formAs(t, s.base, "/ui/learnings/"+idText(id)+"/decide", s.ops, url.Values{
		"csrf": {csrf}, "project": {"acme-api"}, "status": {"deferred"}, "until": {until},
		"superseded_by": {""}, "note": {"After the release."},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("defer: status %d: %s", resp.StatusCode, body)
	}
	list, err := svc.LearningList(agent, core.LearningListRequest{})
	if err != nil || len(list.Learnings) != 1 {
		t.Fatalf("learning_list: %v", err)
	}
	l := list.Learnings[0]
	if l.Status != core.LearningProposed || l.DeferredUntil == nil || l.DeferredUntil.Format("2006-01-02") != until {
		t.Fatalf("after defer: status %s, until %v; want proposed until %s", l.Status, l.DeferredUntil, until)
	}
	_, body = readPage(t, noRedirect(), s.base+"/ui/p/acme-api/learnings", s.ops)
	if strings.Contains(body, plainText.body) {
		t.Error("the proposed list still shows the deferred learning")
	}
	_, body = readPage(t, noRedirect(), s.base+"/ui/p/acme-api/learnings?status=deferred", s.ops)
	if !strings.Contains(body, plainText.body) || !strings.Contains(body, `deferred until <span class="stamp"><span class="date">`+until+`</span></span>`) {
		t.Error("the deferred list lacks the learning or its day")
	}

	// A day that is not after today is refused, and the form keeps what was typed.
	csrf = pageCSRF(t, s.base, "/ui/p/acme-api/learnings?status=deferred", s.ops)
	if !strings.Contains(body, `action="/ui/learnings/`+idText(id)+`/decide?status=deferred"`) {
		t.Error("the deferred list's decide form does not carry its filter")
	}
	resp, body = formAs(t, s.base, "/ui/learnings/"+idText(id)+"/decide?status=deferred", s.ops, url.Values{
		"csrf": {csrf}, "project": {"acme-api"}, "status": {"deferred"}, "until": {"2020-01-01"},
		"note": {"Too early."},
	})
	if resp.StatusCode == http.StatusSeeOther {
		t.Fatal("a deferral to a past day was recorded")
	}
	if !strings.Contains(body, `value="2020-01-01"`) {
		t.Error("the failed form does not keep the typed day")
	}
}

// TestLearningCategoryOnThePage checks the category pill and filter (#305).
func TestLearningCategoryOnThePage(t *testing.T) {
	s, svc, agent, _, _ := reviewFixture(t)
	if _, err := svc.LearningAdd(agent, core.LearningAddRequest{
		Kind: core.LearningPattern, Title: "Sorted tables", Body: "Tables sort by id.", Category: "ui-tables",
	}); err != nil {
		t.Fatalf("learning_add: %v", err)
	}
	_, body := readPage(t, noRedirect(), s.base+"/ui/p/acme-api/learnings", s.ops)
	if !strings.Contains(body, `<a class="pill pill-category" href="/ui/p/acme-api/learnings?status=all&amp;category=ui-tables">ui-tables</a>`) {
		t.Error("the learning lacks its category pill")
	}
	_, body = readPage(t, noRedirect(), s.base+"/ui/p/acme-api/learnings?status=all&category=ui-tables", s.ops)
	if !strings.Contains(body, "Tables sort by id.") || strings.Contains(body, plainText.body) {
		t.Error("the category filter does not keep to its category")
	}
	if !strings.Contains(body, `name="category" value="ui-tables"`) {
		t.Error("the filter form does not keep the category")
	}
}
