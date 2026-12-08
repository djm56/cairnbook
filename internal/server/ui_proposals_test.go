package server

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/djm56/cairnbook/internal/core"
)

// TestDirectiveProposalRatifiedFromTheForm checks #306 through the web UI: the directives page
// lists a proposal with its evidence and length, the ratify form opens filled in from it, and
// ratifying applies its learning and links the directive to the proposal.
func TestDirectiveProposalRatifiedFromTheForm(t *testing.T) {
	s, svc, agent, id, closedID := reviewFixture(t)
	p, err := svc.DirectivePropose(agent, core.DirectiveProposeRequest{
		Scope: core.ScopeProject, Title: "Check contrast with a tool", Rule: "Measure the contrast ratio.",
		Rationale: "Seen twice.", Evidence: core.Evidence{Learnings: []int64{id}, Tasks: []string{closedID}},
	})
	if err != nil {
		t.Fatalf("directive_propose: %v", err)
	}
	pid := idText(p.ID)

	_, body := readPage(t, noRedirect(), s.base+"/ui/directives", s.ops)
	for _, want := range []string{
		`<h2 id="proposed">Proposed</h2>`,
		`<span class="pill pill-proposed">proposal #` + pid + `</span>`,
		`<a class="id" href="/ui/p/acme-api/learnings?status=all#l-` + idText(id) + `">learning #` + idText(id) + `</a>`,
		`<a class="id" href="/ui/p/acme-api/tasks/` + closedID + `">` + closedID + `</a>`,
		`/ 800 characters`,
		`<a class="button" href="/ui/directives/new?from_proposal=` + pid + `">Open in the ratify form</a>`,
		`action="/ui/directives/proposals/` + pid + `/decline"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the directives page lacks %q", want)
		}
	}
	_, body = readPage(t, noRedirect(), s.base+"/ui/directives", s.viewers)
	if !strings.Contains(body, "proposal #"+pid) || strings.Contains(body, "/decline") || strings.Contains(body, "from_proposal=") {
		t.Error("the viewer's page should list the proposal with no forms")
	}
	_, body = readPage(t, noRedirect(), s.base+"/ui/", s.ops)
	if !strings.Contains(body, `<span class="figure-k">Proposed directives</span><span class="figure-v">1</span>`) {
		t.Error("the dashboard does not count the proposed directive")
	}

	_, body = readPage(t, noRedirect(), s.base+"/ui/directives/new?from_proposal="+pid, s.ops)
	for _, want := range []string{
		`<input type="hidden" name="from_proposal" value="` + pid + `">`,
		`<input type="radio" name="scope" value="project" checked>`,
		`name="project" value="acme-api"`,
		`value="Check contrast with a tool"`,
		`>Measure the contrast ratio.</textarea>`,
		`<span class="meter-n">` + idText(int64(p.Length)) + `</span> / 800 characters`,
		`Ratify directive`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the ratify form lacks %q", want)
		}
	}

	csrf := csrfOf(t, body)
	resp, body := formAs(t, s.base, "/ui/directives", s.ops, url.Values{
		"csrf": {csrf}, "scope": {"project"}, "project": {"acme-api"}, "title": {"Check contrast with a tool"},
		"rule": {"Measure the contrast ratio, and give it."}, "from_proposal": {pid},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("ratify: status %d: %s", resp.StatusCode, body)
	}
	list, err := svc.LearningList(agent, core.LearningListRequest{})
	if err != nil || len(list.Learnings) != 1 || list.Learnings[0].Status != core.LearningApplied {
		t.Fatalf("after ratify the learning is %+v (%v), want applied", list, err)
	}
	_, body = readPage(t, noRedirect(), s.base+"/ui/directives", s.ops)
	if strings.Contains(body, `id="proposed"`) || !strings.Contains(body, "from proposal "+pid) {
		t.Error("after ratify the page should list no proposal, and the directive should name its proposal")
	}
}

// TestDirectiveProposalDeclineNeedsANote checks the decline form (#306): without a note the page
// is re-rendered with the message and nothing changes; with one the proposal leaves the page and
// its learning stays proposed.
func TestDirectiveProposalDeclineNeedsANote(t *testing.T) {
	s, svc, agent, id, _ := reviewFixture(t)
	p, err := svc.DirectivePropose(agent, core.DirectiveProposeRequest{
		Scope: core.ScopeGlobal, Title: "t", Rule: strings.Repeat("x", 900),
		Evidence: core.Evidence{Learnings: []int64{id}},
	})
	if err != nil {
		t.Fatalf("directive_propose: %v", err)
	}
	pid := idText(p.ID)
	_, body := readPage(t, noRedirect(), s.base+"/ui/directives", s.ops)
	if !strings.Contains(body, `<span class="meter-line over">901 / 800 characters, over the budget</span>`) {
		t.Error("the proposal past the budget is not marked over")
	}
	csrf := csrfOf(t, body)
	resp, body := formAs(t, s.base, "/ui/directives/proposals/"+pid+"/decline", s.ops, url.Values{"csrf": {csrf}, "note": {" "}})
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "Declining a proposal needs a note") {
		t.Fatalf("decline with no note: status %d, want 400 with the message", resp.StatusCode)
	}
	resp, _ = formAs(t, s.base, "/ui/directives/proposals/"+pid+"/decline", s.ops, url.Values{"csrf": {csrf}, "note": {"Too long, and too narrow."}})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("decline: status %d, want 303", resp.StatusCode)
	}
	list, err := svc.LearningList(agent, core.LearningListRequest{})
	if err != nil || len(list.Learnings) != 1 || list.Learnings[0].Status != core.LearningProposed {
		t.Fatalf("after decline the learning is %+v (%v), want proposed", list, err)
	}
	props, err := svc.DirectiveProposalList(agent, core.DirectiveProposalListRequest{})
	if err != nil || len(props.Proposals) != 1 || props.Proposals[0].Status != core.ProposalDeclined ||
		props.Proposals[0].DecisionNote != "Too long, and too narrow." {
		t.Fatalf("after decline the proposal is %+v (%v), want declined with the note", props, err)
	}
	resp, _ = formAs(t, s.base, "/ui/directives/proposals/"+pid+"/decline", s.viewers, url.Values{"csrf": {csrf}, "note": {"n"}})
	if resp.StatusCode == http.StatusSeeOther {
		t.Error("a viewer's decline was accepted")
	}
}
