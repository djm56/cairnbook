package server

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// The tests of #321: the decision links on the lists and the learning's page, the decision the
// address preselects, and the return target a decision started from a list goes back to. They run
// over a listener with the real handler, core and store, as the other page tests do, and none of
// them needs the script: each link is a plain address, each form a plain POST.

// decideFrom posts the form of the learning's own page with the from field as given, as a browser
// does after a link from a list.
func decideFrom(t *testing.T, s pageSessions, id int64, from, status, note string) (*http.Response, string) {
	t.Helper()
	path := "/ui/learnings/" + idText(id)
	return formAs(t, s.base, path+"/decide", s.ops, url.Values{
		"csrf": {pageCSRF(t, s.base, path, s.ops)}, "from": {from}, "project": {""},
		"status": {status}, "note": {note}, "superseded_by": {""}, "until": {""},
	})
}

// TestListsShowDecisionLinksToOperatorsOnly checks both lists and the page (#321): an operator's
// rows have the four verbs as links to the learning's page with the decision and the list in the
// address, and the page draws one dialog; a viewer's pages have no verb, no dialog and no csrf field.
func TestListsShowDecisionLinksToOperatorsOnly(t *testing.T) {
	s, _, _, id, _ := reviewFixture(t)
	for _, list := range []string{"/ui/learnings", "/ui/p/acme-api/learnings"} {
		_, body := readPage(t, noRedirect(), s.base+list, s.ops)
		for _, verb := range []string{"Accept", "Reject", "Defer", "Supersede"} {
			if got := strings.Count(body, ">"+verb+"</a>"); got != 1 {
				t.Errorf("%s: %d %s links, want 1", list, got, verb)
			}
		}
		want := `href="/ui/learnings/` + idText(id) + `?decide=rejected&amp;from=` + url.QueryEscape(list) + `#decide"`
		if !strings.Contains(body, want) {
			t.Errorf("%s: no link %s", list, want)
		}
		if got := strings.Count(body, "<dialog"); got != 1 {
			t.Errorf("%s: %d dialogs, want 1", list, got)
		}
		checkActionForms(t, list+" as operator", "operator", body)

		_, body = readPage(t, noRedirect(), s.base+list, s.viewers)
		for _, bad := range []string{"decide-link", "<dialog", `name="csrf"`, ">Accept</a>"} {
			if strings.Contains(body, bad) {
				t.Errorf("%s as viewer carries %q", list, bad)
			}
		}
	}

	_, body := readPage(t, noRedirect(), s.base+"/ui/learnings/"+idText(id), s.ops)
	if got := strings.Count(body, "<dialog"); got != 1 {
		t.Errorf("learning page: %d dialogs, want 1", got)
	}
	if !strings.Contains(body, `>Defer</a>`) {
		t.Error("a proposed learning's page has no Defer link")
	}
	_, body = readPage(t, noRedirect(), s.base+"/ui/learnings/"+idText(id), s.viewers)
	for _, bad := range []string{"decide-link", "<dialog", `name="csrf"`} {
		if strings.Contains(body, bad) {
			t.Errorf("learning page as viewer carries %q", bad)
		}
	}
}

// TestDecideParameterPreselectsAndIgnoresBadValues checks ?decide= on the learning's page (#321): a
// valid choice starts the form on it, and a value that is not a choice is ignored with a 200, not
// an error; Defer is not a choice once the learning is decided.
func TestDecideParameterPreselectsAndIgnoresBadValues(t *testing.T) {
	s, _, _, id, _ := reviewFixture(t)
	path := "/ui/learnings/" + idText(id)
	resp, body := readPage(t, noRedirect(), s.base+path+"?decide=rejected", s.ops)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `<option value="rejected" selected>rejected</option>`) {
		t.Errorf("decide=rejected: status %d, want 200 with rejected chosen", resp.StatusCode)
	}
	if strings.Contains(body, `<option value="" selected disabled>Choose a decision</option>`) {
		t.Error("decide=rejected left the placeholder selected")
	}
	for _, bad := range []string{"bogus", "applied", "ACCEPTED", "%3Cscript%3E", ""} {
		resp, body = readPage(t, noRedirect(), s.base+path+"?decide="+bad, s.ops)
		if resp.StatusCode != http.StatusOK {
			t.Errorf("decide=%q: status %d, want 200", bad, resp.StatusCode)
		}
		if strings.Contains(body, `" selected>accepted</option>`) || strings.Contains(body, `" selected>rejected</option>`) ||
			!strings.Contains(body, `<option value="" selected disabled>Choose a decision</option>`) {
			t.Errorf("decide=%q chose a decision", bad)
		}
	}

	if resp, _ := decideFrom(t, s, id, "learning", "accepted", "Looks right."); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("accept: status %d", resp.StatusCode)
	}
	_, body = readPage(t, noRedirect(), s.base+path+"?decide=deferred", s.ops)
	if strings.Contains(body[:strings.Index(body, "<dialog")], `value="deferred"`) || strings.Contains(body, `data-decide="deferred"`) {
		t.Error("decide=deferred on a decided learning offered Defer")
	}
	if strings.Contains(body, `" selected>deferred</option>`) {
		t.Error("decide=deferred on a decided learning chose it")
	}
}

// TestReturnTargetRoundTripsAndRefusesForeignAddresses checks the from field (#321): a link from a
// list puts that list in the form, a success goes back to it with its filters and page, a failure
// shows the learning's page with the same target kept, and a from that is not a local learnings list
// is ignored, never followed.
func TestReturnTargetRoundTripsAndRefusesForeignAddresses(t *testing.T) {
	s, _, _, id, _ := reviewFixture(t)
	path := "/ui/learnings/" + idText(id)
	ret := "/ui/learnings?kind=finding&page=1"

	_, body := readPage(t, noRedirect(), s.base+path+"?decide=rejected&from="+url.QueryEscape(ret), s.ops)
	if !strings.Contains(body, `<input type="hidden" name="from" value="/ui/learnings?kind=finding&amp;page=1">`) {
		t.Error("the form does not carry the list it was reached from")
	}
	if strings.Contains(body, `<input type="hidden" name="from" value="learning">`) {
		t.Error("the form carries both return targets")
	}

	resp, body := decideFrom(t, s, id, ret, "rejected", "  ")
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, textNoteNeeded) ||
		!strings.Contains(body, `name="from" value="/ui/learnings?kind=finding&amp;page=1"`) {
		t.Errorf("a failed decision: status %d; want 400, the learning's page and the same return target", resp.StatusCode)
	}

	for _, foreign := range []string{
		"https://evil.example/ui/learnings", "//evil.example", "/\\evil.example", "http://localhost/ui/learnings",
		"/ui/directives", "/ui/learnings/9", "javascript:alert(1)", "/ui/learnings#x",
	} {
		_, body := readPage(t, noRedirect(), s.base+path+"?from="+url.QueryEscape(foreign), s.ops)
		if strings.Contains(body, "evil.example") || strings.Contains(body, `value="`+foreign+`"`) ||
			!strings.Contains(body, `<input type="hidden" name="from" value="learning">`) {
			t.Errorf("a foreign from %q reached the form", foreign)
		}
	}

	// A foreign from on the POST is ignored: the decision is made, and it goes where a list form's
	// goes, the learning's project page.
	resp, _ = decideFrom(t, s, id, "https://evil.example/", "rejected", "Not for us.")
	if loc := resp.Header.Get("Location"); resp.StatusCode != http.StatusSeeOther || loc != "/ui/p/acme-api/learnings" {
		t.Errorf("a foreign from: status %d, Location %q; want 303 to /ui/p/acme-api/learnings", resp.StatusCode, loc)
	}

	resp, _ = decideFrom(t, s, id, ret, "accepted", "On second thought.")
	if loc := resp.Header.Get("Location"); resp.StatusCode != http.StatusSeeOther || loc != ret {
		t.Errorf("a success from a list: status %d, Location %q; want 303 back to %q", resp.StatusCode, loc, ret)
	}
}
