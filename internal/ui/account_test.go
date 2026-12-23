package ui

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/core"
)

// secretKey is the plaintext the fake core hands back for a made key. No page but the answer to
// the POST that made it may hold it, and the log never may.
const secretKey = "cairnbook_SECRETSECRETSECRETSECRETSECRETSECRETSECRET1"

// fakeKeys is the own-key calls the UI is given in these tests. It records each request with the
// caller, and answers with the list, the key and the errors a test sets.
type fakeKeys struct {
	list      []core.OwnKeyInfo
	listErr   error
	created   *core.KeyCreated
	createErr error
	revokeErr error

	lists      int
	createReqs []core.OwnKeyCreateRequest
	revokeReqs []core.OwnKeyRevokeRequest
	callers    []core.Caller
}

// calls is how many own-key calls of any kind reached the fake.
func (f *fakeKeys) calls() int { return f.lists + len(f.createReqs) + len(f.revokeReqs) }

// OwnKeyList records the caller in ctx and answers as set.
func (f *fakeKeys) OwnKeyList(ctx context.Context) ([]core.OwnKeyInfo, error) {
	f.lists++
	c, _ := core.CallerFrom(ctx)
	f.callers = append(f.callers, c)
	return f.list, f.listErr
}

// OwnKeyCreate records req and the caller in ctx, and answers as set.
func (f *fakeKeys) OwnKeyCreate(ctx context.Context, req core.OwnKeyCreateRequest) (*core.KeyCreated, error) {
	f.createReqs = append(f.createReqs, req)
	c, _ := core.CallerFrom(ctx)
	f.callers = append(f.callers, c)
	return f.created, f.createErr
}

// OwnKeyRevoke records req and the caller in ctx, and answers as set.
func (f *fakeKeys) OwnKeyRevoke(ctx context.Context, req core.OwnKeyRevokeRequest) error {
	f.revokeReqs = append(f.revokeReqs, req)
	c, _ := core.CallerFrom(ctx)
	f.callers = append(f.callers, c)
	return f.revokeErr
}

// keysHarness is the account harness with the own-key calls over a fake. The fake starts with one
// live key and one revoked key, and makes a key named ana-ci.
func keysHarness(t *testing.T) (*harness, *fakeKeys) {
	t.Helper()
	hr, _, _ := accountHarness(t)
	made := time.Date(2026, 10, 1, 8, 30, 0, 0, time.UTC)
	gone := time.Date(2026, 10, 2, 9, 0, 0, 0, time.UTC)
	fk := &fakeKeys{
		list: []core.OwnKeyInfo{
			{ID: 11, Name: "ana-laptop", Scope: "agent", CreatedAt: made},
			{ID: 12, Name: "ana-old", Scope: "viewer", CreatedAt: made, RevokedAt: &gone},
		},
		created: &core.KeyCreated{ID: 13, Name: "ana-ci", Scope: "agent", OwnerID: 1, Key: secretKey},
	}
	hr.cfg.Keys = fk
	hr.h = New(hr.cfg)
	hr.u = newUI(hr.cfg)
	return hr, fk
}

// testAddr is the connection address of a request made by postKeys, as a server reads it from
// the connection.
const testAddr = "192.0.2.7"

// postKeys posts form to path with cookie, the same-origin header and a connection address.
func postKeys(hr *harness, path string, cookie *http.Cookie, form url.Values, hdr map[string]string) *recorder {
	hr.t.Helper()
	headers := hr.signInHeaders()
	for k, v := range hdr {
		headers[k] = v
	}
	req := hr.request(http.MethodPost, path, form.Encode(), cookie, headers)
	req.RemoteAddr = testAddr + ":40000"
	rec := newRecorder()
	hr.h.ServeHTTP(rec, req)
	return rec
}

// makeForm is the make-key form with the right csrf value for cookie.
func makeForm(cookie *http.Cookie, label, scope string) url.Values {
	return url.Values{"label": {label}, "scope": {scope}, "csrf": {csrfFor(cookie)}}
}

// revokeForm is a revoke form with the right csrf value for cookie.
func revokeForm(cookie *http.Cookie) url.Values {
	return url.Values{"csrf": {csrfFor(cookie)}}
}

// TestEveryAccountRouteRefusesAKeySession is the test DESIGN §5.6.8 asks for: it reads every
// /ui/account route from the real route table and checks each against a key session of each scope.
// A GET answers the note that says to sign in with a password, and holds no form; a POST is 403
// session_required at the role step (so even a form with no csrf value gets that answer), and
// core is never called. A password session of each role (admin, operator and viewer) is not
// refused: its GETs are 200 and its POSTs reach core.
func TestEveryAccountRouteRefusesAKeySession(t *testing.T) {
	hr, fk := keysHarness(t)
	// An agent key has no UI session (the key sign-in refuses it), so a key session is an
	// operator's or a viewer's.
	keyIDs := map[string]int64{"operator key": hr.opID, "viewer key": hr.viewID}
	fill := strings.NewReplacer("{id}", "11")

	var account []route
	for _, r := range hr.u.routes() {
		if r.pattern == pathAccount || strings.HasPrefix(r.pattern, pathAccount+"/") {
			account = append(account, r)
		}
	}
	// The account page, the password page (GET and POST), the make route and the revoke route.
	if len(account) != 5 {
		t.Fatalf("the route table has %d /ui/account routes, want 5: %+v", len(account), account)
	}

	for name, id := range keyIDs {
		cookie := hr.keySession(id)
		for _, r := range account {
			path := fill.Replace(r.pattern)
			if r.method == http.MethodGet {
				rec := hr.do(http.MethodGet, path, "", cookie, nil)
				body := rec.body.String()
				if rec.status() != http.StatusOK || !strings.Contains(body, "sign in with your username and password") ||
					strings.Contains(body, "<form method=\"post\" action=\"/ui/account") || strings.Contains(body, `name="csrf"`) {
					t.Errorf("%s: GET %s: status %d, or the page lacks the advice or holds a form", name, r.pattern, rec.status())
				}
				continue
			}
			for label, form := range map[string]url.Values{"with a csrf value": makeForm(cookie, "x", "viewer"), "with none": {}} {
				rec := postKeys(hr, path, cookie, form, nil)
				if rec.status() != http.StatusForbidden || !strings.Contains(rec.body.String(), msgSessionRequired) {
					t.Errorf("%s: POST %s %s: status %d, want 403 session_required", name, r.pattern, label, rec.status())
				}
			}
		}
	}
	if fk.calls() != 0 {
		t.Errorf("a key session reached the own-key calls %d times", fk.calls())
	}

	for _, role := range []string{"admin", "operator", "viewer"} {
		cookie, _ := hr.userSession("u-"+role, role, false)
		for _, r := range account {
			if r.pattern == pathAccountPassword {
				continue // the password change has its own tests
			}
			path := fill.Replace(r.pattern)
			var rec *recorder
			if r.method == http.MethodGet {
				rec = hr.do(http.MethodGet, path, "", cookie, nil)
			} else {
				rec = postKeys(hr, path, cookie, makeForm(cookie, "ci", "viewer"), nil)
			}
			if rec.status() == http.StatusForbidden && strings.Contains(rec.body.String(), msgSessionRequired) {
				t.Errorf("%s session: %s %s was refused as session_required", role, r.method, r.pattern)
			}
		}
	}
	if fk.calls() == 0 {
		t.Error("a password session never reached the own-key calls")
	}
}

// TestAccountPageForAPasswordSession: the page shows the user's name and role, the link to the
// password change, each own key with its scope and times, a revoke button for each live key and
// none for a revoked one, and a make-key form with the scopes the role may make (the matrix of
// DESIGN §5.6.3) and never admin. The page marks the Account nav item and holds neither a key nor
// a hash.
func TestAccountPageForAPasswordSession(t *testing.T) {
	for role, scopes := range map[string][]string{
		"admin":    {"agent", "operator", "viewer"},
		"operator": {"agent", "operator", "viewer"},
		"viewer":   {"viewer"},
	} {
		hr, fk := keysHarness(t)
		cookie, id := hr.userSession("ana", role, false)
		rec := hr.do(http.MethodGet, pathAccount, "", cookie, nil)
		body := rec.body.String()
		if rec.status() != http.StatusOK {
			t.Fatalf("%s: status %d", role, rec.status())
		}
		for _, want := range []string{
			`<span class="id">ana</span>`, `<span class="id">` + role + `</span>`, `href="/ui/account/password"`,
			`ana-laptop`, `ana-old`, `<span class="stamp"><span class="date">2026-10-01</span> 08:30 UTC</span>`,
			`revoked <span class="stamp"><span class="date">2026-10-02</span> 09:00 UTC</span>`, `never`,
			`action="/ui/account/keys/11/revoke"`, `action="/ui/account/keys"`, `name="label"`,
			`<a href="/ui/account" aria-current="page">Account</a>`,
		} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: the page lacks %q", role, want)
			}
		}
		if strings.Contains(body, "/ui/account/keys/12/revoke") {
			t.Errorf("%s: a revoked key has a revoke button", role)
		}
		if got := strings.Count(body, `<option value=`); got != len(scopes) {
			t.Errorf("%s: %d scope options, want %d", role, got, len(scopes))
		}
		for _, s := range scopes {
			if !strings.Contains(body, `<option value="`+s+`"`) {
				t.Errorf("%s: no %s option", role, s)
			}
		}
		if strings.Contains(body, `value="admin"`) {
			t.Errorf("%s: the form offers an admin scope", role)
		}
		if strings.Contains(body, secretKey) || strings.Contains(body, "hash") {
			t.Errorf("%s: the page holds a key or a hash", role)
		}
		want := core.Caller{Agent: "ana", Auth: core.AuthPasswordSession, UserID: id}
		switch role {
		case "admin":
			want.Role = core.RoleAdmin
		case "operator":
			want.Role = core.RoleOperator
		default:
			want.Role = core.RoleViewer
		}
		if len(fk.callers) == 0 || fk.callers[0] != want {
			t.Errorf("%s: caller = %+v, want %+v", role, fk.callers, want)
		}
	}
}

// TestAKeyIsShownOnceOnTheAnswerToTheMakeForm: the POST answers 200 with the new key on the page,
// with Cache-Control no-store, no redirect and no cookie. The request core gets holds the typed
// label and scope and the address, from a password session's caller. A second GET of the account
// page does not show the key, and the log never holds it.
func TestAKeyIsShownOnceOnTheAnswerToTheMakeForm(t *testing.T) {
	hr, fk := keysHarness(t)
	cookie, id := hr.userSession("ana", "operator", false)
	rec := postKeys(hr, pathAccountKeys, cookie, makeForm(cookie, "ci", "agent"), nil)
	body := rec.body.String()
	if rec.status() != http.StatusOK || rec.Header().Get("Location") != "" {
		t.Fatalf("status %d, location %q; want 200 and no redirect", rec.status(), rec.Header().Get("Location"))
	}
	if !strings.Contains(body, secretKey) || !strings.Contains(body, "ana-ci") || !strings.Contains(body, "shown this once") {
		t.Error("the answer does not show the new key, its name and that it is shown once")
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", rec.Header().Get("Cache-Control"))
	}
	if len(rec.cookies()) != 0 {
		t.Errorf("the answer set cookies: %v", rec.cookies())
	}
	if len(fk.createReqs) != 1 || fk.createReqs[0].Label != "ci" || fk.createReqs[0].Scope != "agent" || fk.createReqs[0].RemoteAddr != testAddr {
		t.Fatalf("request = %+v", fk.createReqs)
	}
	if want := (core.Caller{Agent: "ana", Role: core.RoleOperator, Auth: core.AuthPasswordSession, UserID: id}); fk.callers[0] != want {
		t.Errorf("caller = %+v, want %+v", fk.callers[0], want)
	}

	again := hr.do(http.MethodGet, pathAccount, "", cookie, nil)
	if again.status() != http.StatusOK || strings.Contains(again.body.String(), secretKey) {
		t.Errorf("a second GET: status %d, or it shows the key", again.status())
	}
	if strings.Contains(hr.logs.String(), secretKey) {
		t.Error("the log holds the key")
	}
}

// TestAKeyMadeIsShownEvenWhenTheListFails: the key is made and shown once, so a failed read of
// the list after it must not lose it. The page is written with the key and a line that the list
// could not be read, and the failure is logged.
func TestAKeyMadeIsShownEvenWhenTheListFails(t *testing.T) {
	hr, fk := keysHarness(t)
	fk.listErr = errors.New("list is on fire")
	cookie, _ := hr.userSession("ana", "operator", false)
	rec := postKeys(hr, pathAccountKeys, cookie, makeForm(cookie, "ci", "agent"), nil)
	if rec.status() != http.StatusOK || !strings.Contains(rec.body.String(), secretKey) || !strings.Contains(rec.body.String(), "could not be listed") {
		t.Errorf("status %d, or the page lost the key or the list note", rec.status())
	}
	// The answer is a POST result, so a reload would make a second key: the note links to a fresh
	// GET of the account page instead of telling the user to reload.
	// The layout nav links /ui/account on every page, so that link alone proves nothing: the check is on the
	// link inside the note's own wording, which only the note carries.
	if !strings.Contains(rec.body.String(), `<a href="/ui/account">Open your account page</a> to see them`) || strings.Contains(rec.body.String(), "Reload") {
		t.Error("the list note must link to /ui/account and must not tell the user to reload")
	}
	if !strings.Contains(hr.logs.String(), "on fire") || strings.Contains(hr.logs.String(), secretKey) {
		t.Error("the list failure is not logged, or the log holds the key")
	}
	// On a plain GET a failed list is the internal error, with the cause in the log only.
	if got := hr.do(http.MethodGet, pathAccount, "", cookie, nil); got.status() != http.StatusInternalServerError || strings.Contains(got.body.String(), "on fire") {
		t.Errorf("a failed list on GET: status %d", got.status())
	}
}

// TestMakeKeyAnswers maps each core answer of the make route to the page: invalid is 400 and refused
// is 409, each with core's message and the typed label kept, and no key is shown; an ended session is
// 403 session_required; a store failure is 500 with the cause in the log and not on the page.
func TestMakeKeyAnswers(t *testing.T) {
	hr, fk := keysHarness(t)
	cookie, _ := hr.userSession("ana", "viewer", false)
	post := func() *recorder {
		return postKeys(hr, pathAccountKeys, cookie, makeForm(cookie, "my.label", "agent"), nil)
	}
	fk.created = nil

	fk.createErr = core.Invalid("the key label must be 1 to 31 letters, digits, dots, hyphens or underscores")
	if rec := post(); rec.status() != http.StatusBadRequest || !strings.Contains(rec.body.String(), "1 to 31 letters") || !strings.Contains(rec.body.String(), `value="my.label"`) {
		t.Errorf("invalid: status %d, or the message or the label is missing", rec.status())
	}
	fk.createErr = core.Refused("your role may not make a key of that scope")
	if rec := post(); rec.status() != http.StatusConflict || !strings.Contains(rec.body.String(), "may not make a key of that scope") || strings.Contains(rec.body.String(), secretKey) {
		t.Errorf("refused: status %d", rec.status())
	}
	fk.createErr = core.SessionRequired("the session has ended: sign in again")
	if rec := post(); rec.status() != http.StatusForbidden || !strings.Contains(rec.body.String(), msgSessionRequired) {
		t.Errorf("session ended: status %d", rec.status())
	}
	fk.createErr = errors.New("database is on fire")
	if rec := post(); rec.status() != http.StatusInternalServerError || strings.Contains(rec.body.String(), "on fire") || !strings.Contains(hr.logs.String(), "on fire") {
		t.Errorf("failure: status %d; the cause must be in the log and not on the page", rec.status())
	}
}

// TestRevokeAnswers: a good revoke is a 303 back to the account page, with the key id and the
// session's caller passed to core. A path id that is not a whole number above zero is 404 and is
// not sent to core. A key that is unknown, another user's or already revoked is core's one
// not_found, answered with the same 404 page as a bad id, so nothing says whether an id exists.
func TestRevokeAnswers(t *testing.T) {
	hr, fk := keysHarness(t)
	cookie, id := hr.userSession("ana", "operator", false)

	rec := postKeys(hr, "/ui/account/keys/11/revoke", cookie, revokeForm(cookie), nil)
	if rec.status() != http.StatusSeeOther || rec.Header().Get("Location") != pathAccount {
		t.Fatalf("good revoke: status %d, location %q", rec.status(), rec.Header().Get("Location"))
	}
	if len(fk.revokeReqs) != 1 || fk.revokeReqs[0].KeyID != 11 || fk.revokeReqs[0].RemoteAddr != testAddr {
		t.Fatalf("request = %+v", fk.revokeReqs)
	}
	if want := (core.Caller{Agent: "ana", Role: core.RoleOperator, Auth: core.AuthPasswordSession, UserID: id}); fk.callers[0] != want {
		t.Errorf("caller = %+v, want %+v", fk.callers[0], want)
	}

	fk.revokeReqs = nil
	var bad []string
	for _, p := range []string{"abc", "0", "-3", "1.5", "99999999999999999999"} {
		got := postKeys(hr, "/ui/account/keys/"+p+"/revoke", cookie, revokeForm(cookie), nil)
		if got.status() != http.StatusNotFound || !strings.Contains(got.body.String(), msgNotFound) {
			t.Errorf("id %q: status %d, want 404", p, got.status())
		}
		bad = append(bad, got.body.String())
	}
	if len(fk.revokeReqs) != 0 {
		t.Errorf("a bad id reached core: %+v", fk.revokeReqs)
	}

	fk.revokeErr = core.NotFound("you have no active key with that id")
	unknown := postKeys(hr, "/ui/account/keys/9999/revoke", cookie, revokeForm(cookie), nil)
	if unknown.status() != http.StatusNotFound || unknown.body.String() != bad[0] {
		t.Errorf("an id core does not find: status %d, or its page differs from a bad id's", unknown.status())
	}
	fk.revokeErr = core.SessionRequired("the session has ended: sign in again")
	if got := postKeys(hr, "/ui/account/keys/11/revoke", cookie, revokeForm(cookie), nil); got.status() != http.StatusForbidden {
		t.Errorf("session ended: status %d, want 403", got.status())
	}
	fk.revokeErr = errors.New("database is on fire")
	if got := postKeys(hr, "/ui/account/keys/11/revoke", cookie, revokeForm(cookie), nil); got.status() != http.StatusInternalServerError || strings.Contains(got.body.String(), "on fire") {
		t.Errorf("failure: status %d", got.status())
	}
}

// TestKeyRoutesCheckOriginAndCSRF: on both POSTs, no session is the redirect to sign-in, and a foreign
// origin and a missing, wrong or foreign csrf value are 403, none reaching core. A viewer's password
// session is let through to both (the viewer exception, DESIGN §5.6.8) and may make a viewer key.
func TestKeyRoutesCheckOriginAndCSRF(t *testing.T) {
	hr, fk := keysHarness(t)
	cookie, _ := hr.userSession("ana", "operator", false)
	other, _ := hr.userSession("bob", "operator", false)
	for _, path := range []string{pathAccountKeys, "/ui/account/keys/11/revoke"} {
		form := func(c *http.Cookie) url.Values {
			if path == pathAccountKeys {
				return makeForm(c, "ci", "viewer")
			}
			return revokeForm(c)
		}
		if rec := postKeys(hr, path, nil, form(cookie), nil); rec.status() != http.StatusSeeOther || rec.Header().Get("Location") != pathSignin {
			t.Errorf("%s with no session: status %d, location %q", path, rec.status(), rec.Header().Get("Location"))
		}
		noField := form(cookie)
		noField.Del("csrf")
		wrong := form(cookie)
		wrong.Set("csrf", csrfFor(cookie)+"x")
		for name, tc := range map[string]struct {
			form url.Values
			hdr  map[string]string
		}{
			"a foreign origin":           {form(cookie), map[string]string{"Origin": "http://evil.example"}},
			"no csrf field":              {noField, nil},
			"a wrong value":              {wrong, nil},
			"the value of another token": {form(other), nil},
		} {
			if rec := postKeys(hr, path, cookie, tc.form, tc.hdr); rec.status() != http.StatusForbidden || !strings.Contains(rec.body.String(), msgFormRefused) {
				t.Errorf("%s, %s: status %d, want 403", path, name, rec.status())
			}
		}
	}
	if fk.calls() != 0 {
		t.Fatalf("a refused form reached core %d times", fk.calls())
	}

	viewer, _ := hr.userSession("vera", "viewer", false)
	if rec := postKeys(hr, pathAccountKeys, viewer, makeForm(viewer, "ci", "viewer"), nil); rec.status() != http.StatusOK {
		t.Errorf("a viewer making a key: status %d, want 200", rec.status())
	}
	if rec := postKeys(hr, "/ui/account/keys/11/revoke", viewer, revokeForm(viewer), nil); rec.status() != http.StatusSeeOther {
		t.Errorf("a viewer revoking their own key: status %d, want 303", rec.status())
	}
}

// TestForcedSessionIsSentToThePasswordPageFromTheKeyRoutes: a forced-change session is sent to the
// password page with a 303 by the account page and by both key POSTs, before the origin, role, body
// and csrf checks, and core is never called. (TestForcedChangeSessionReachesOnlyThePasswordPage walks
// the whole route table the same way; this names the three routes.)
func TestForcedSessionIsSentToThePasswordPageFromTheKeyRoutes(t *testing.T) {
	hr, fk := keysHarness(t)
	cookie, _ := hr.userSession("newbie", "operator", true)
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, pathAccount},
		{http.MethodPost, pathAccountKeys},
		{http.MethodPost, "/ui/account/keys/11/revoke"},
	} {
		body := ""
		if tc.method == http.MethodPost {
			body = makeForm(cookie, "ci", "viewer").Encode()
		}
		rec := hr.do(tc.method, tc.path, body, cookie, hr.signInHeaders())
		if rec.status() != http.StatusSeeOther || rec.Header().Get("Location") != pathAccountPassword {
			t.Errorf("%s %s: status %d, location %q; want 303 to %s", tc.method, tc.path, rec.status(), rec.Header().Get("Location"), pathAccountPassword)
		}
	}
	if fk.calls() != 0 {
		t.Errorf("a forced session reached the own-key calls %d times", fk.calls())
	}
}

// TestAccountRoutesAreUnroutedWithoutKeys: a UI built with no own-key calls has no /ui/account and no
// key routes: 404 for the page and both posts.
func TestAccountRoutesAreUnroutedWithoutKeys(t *testing.T) {
	hr, _, _ := accountHarness(t)
	cookie, _ := hr.userSession("ana", "operator", false)
	if rec := hr.do(http.MethodGet, pathAccount, "", cookie, nil); rec.status() != http.StatusNotFound {
		t.Errorf("GET status %d, want 404", rec.status())
	}
	if rec := postKeys(hr, pathAccountKeys, cookie, makeForm(cookie, "ci", "viewer"), nil); rec.status() != http.StatusNotFound {
		t.Errorf("POST keys status %d, want 404", rec.status())
	}
	if rec := postKeys(hr, "/ui/account/keys/1/revoke", cookie, revokeForm(cookie), nil); rec.status() != http.StatusNotFound {
		t.Errorf("POST revoke status %d, want 404", rec.status())
	}
}
