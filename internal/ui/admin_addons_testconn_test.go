package ui

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/djm56/cairnbook/internal/addons"
	"github.com/djm56/cairnbook/internal/core"
)

// The "Test connection" action of the AI review's card (PLAN M6.8 item 10) over a fake tester. What the real
// tester does with a provider and a key is tested in internal/reviewrun, and over the real server in
// internal/server.

// fakeTester is a ConnectionTester that counts its calls and answers with res.
type fakeTester struct {
	mu    sync.Mutex
	res   addons.ConnectionResult
	calls int
}

func (f *fakeTester) TestConnection(context.Context) addons.ConnectionResult {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	return f.res
}

func (f *fakeTester) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// testHarness is the review harness with a tester wired in.
func testHarness(t *testing.T, res addons.ConnectionResult) (*harness, *fakeTester, *http.Cookie) {
	t.Helper()
	hr, _, admin := reviewHarness(t, reviewAddon(true, true, core.KeySet, "7654"))
	ft := &fakeTester{res: res}
	hr.cfg.AddonTester = ft
	hr.h = New(hr.cfg)
	hr.u = newUI(hr.cfg)
	return hr, ft, admin
}

const testPath = "/ui/admin/addons/ai-review/test"

// TestAddonTestConnectionShowsTheResultOnTheCard: the card has the button and no result until it is pressed; a
// POST by an admin runs the test once and answers the page with the sentence of the result, a 200 for any
// class and a 429 for a test that was held back.
func TestAddonTestConnectionShowsTheResultOnTheCard(t *testing.T) {
	hr, ft, admin := testHarness(t, addons.ConnectionResult{Class: addons.ConnOK, Model: "model-x"})
	b := hr.do(http.MethodGet, pathAdminAddons, "", admin, nil).body.String()
	for _, w := range []string{`action="` + testPath + `"`, `name="csrf" value="` + csrfFor(admin) + `"`, "Test connection"} {
		if !strings.Contains(b, w) {
			t.Errorf("the card lacks %q", w)
		}
	}
	if strings.Contains(b, `role="status"><span class="pill pill-on">ok`) || ft.count() != 0 {
		t.Error("the page shows a result, or made a test, before the button was pressed")
	}

	for _, c := range []struct {
		res    addons.ConnectionResult
		status int
		pill   string
		text   string
	}{
		{addons.ConnectionResult{Class: addons.ConnOK, Model: "model-x"}, http.StatusOK, "pill-on", "OK: the provider answered for model model-x in 0 ms."},
		{addons.ConnectionResult{Class: addons.ConnUnauthorised}, http.StatusOK, "pill-blocked", "Unauthorised: the provider refused the key"},
		{addons.ConnectionResult{Class: addons.ConnAddress}, http.StatusOK, "pill-blocked", "Address refused"},
		{addons.ConnectionResult{Class: addons.ConnBusy}, http.StatusTooManyRequests, "pill-blocked", "A test ran a moment ago"},
	} {
		ft.res = c.res
		before := ft.count()
		rec := postAdmin(hr, testPath, admin, csrfForm(admin), nil)
		got := rec.body.String()
		if rec.status() != c.status || ft.count() != before+1 || !strings.Contains(got, c.pill) || !strings.Contains(got, c.text) {
			t.Errorf("%s: status %d (want %d), %d tests, pill/text missing", c.res.Class, rec.status(), c.status, ft.count()-before)
		}
	}
}

// TestAddonTestConnectionRefusesEveryKeyAndOtherRole: a key session of any scope, an operator's and a viewer's
// password session, a missing csrf value, a wrong one and a foreign origin are all refused before the tester is
// called. (The route table walks in admin_test.go cover the same for every admin route.)
func TestAddonTestConnectionRefusesEveryKeyAndOtherRole(t *testing.T) {
	hr, ft, admin := testHarness(t, addons.ConnectionResult{Class: addons.ConnOK})
	op, _ := hr.userSession("ops-user", "operator", false)
	view, _ := hr.userSession("view-user", "viewer", false)
	for name, c := range map[string]*http.Cookie{"operator key": hr.keySession(hr.opID), "viewer key": hr.keySession(hr.viewID), "agent key": hr.keySession(3)} {
		rec := postAdmin(hr, testPath, c, csrfForm(c), nil)
		if rec.status() == http.StatusOK || rec.status() == http.StatusTooManyRequests {
			t.Errorf("a %s was answered: status %d", name, rec.status())
		}
		if name != "agent key" && (rec.status() != http.StatusForbidden || !strings.Contains(rec.body.String(), msgSessionRequired)) {
			t.Errorf("a %s: status %d, want 403 session_required", name, rec.status())
		}
	}
	for name, c := range map[string]*http.Cookie{"operator": op, "viewer": view} {
		if rec := postAdmin(hr, testPath, c, csrfForm(c), nil); rec.status() != http.StatusForbidden || !strings.Contains(rec.body.String(), msgAdminOnly) {
			t.Errorf("a %s password session: status %d, want 403 admin_only", name, rec.status())
		}
	}
	noField := csrfForm(admin)
	noField.Del("csrf")
	wrong := csrfForm(admin)
	wrong.Set("csrf", csrfFor(admin)+"x")
	for name, tc := range map[string]struct {
		form url.Values
		hdr  map[string]string
	}{
		"no csrf value":    {noField, nil},
		"a wrong value":    {wrong, nil},
		"a foreign origin": {csrfForm(admin), map[string]string{"Origin": "http://evil.example"}},
	} {
		if rec := postAdmin(hr, testPath, admin, tc.form, tc.hdr); rec.status() != http.StatusForbidden || !strings.Contains(rec.body.String(), msgFormRefused) {
			t.Errorf("%s: status %d, want 403", name, rec.status())
		}
	}
	if ft.count() != 0 {
		t.Errorf("a refused request reached the tester %d times", ft.count())
	}
	if rec := hr.do(http.MethodGet, testPath, "", admin, nil); rec.status() != http.StatusMethodNotAllowed {
		t.Errorf("a GET of the test route: status %d, want 405", rec.status())
	}
}

// TestAddonTestConnectionWithNoTesterOrAnotherAddonMakesNoCall: with no tester wired the card has no button and
// the route is a 409; an add-on other than the AI review is a 409 too, with the tester untouched.
func TestAddonTestConnectionWithNoTesterOrAnotherAddonMakesNoCall(t *testing.T) {
	hr, _, admin := reviewHarness(t, reviewAddon(true, true, core.KeySet, "7654"))
	if b := hr.do(http.MethodGet, pathAdminAddons, "", admin, nil).body.String(); strings.Contains(b, "Test connection") {
		t.Error("a card with no tester behind it has the button")
	}
	if rec := postAdmin(hr, testPath, admin, csrfForm(admin), nil); rec.status() != http.StatusConflict {
		t.Errorf("no tester: status %d, want 409", rec.status())
	}

	hr, ft, admin := testHarness(t, addons.ConnectionResult{Class: addons.ConnOK})
	if rec := postAdmin(hr, "/ui/admin/addons/demo-addon/test", admin, csrfForm(admin), nil); rec.status() != http.StatusConflict || ft.count() != 0 {
		t.Errorf("another add-on: status %d, %d tests, want 409 and none", rec.status(), ft.count())
	}
}
