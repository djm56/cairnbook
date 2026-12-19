package ui

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/djm56/cairnbook/internal/auth"
	"github.com/djm56/cairnbook/internal/core"
)

// fakePasswords is the password change call the UI is given in these tests. It records each
// request with the caller and answers with the result and error a test sets.
type fakePasswords struct {
	calls   []core.PasswordChangeRequest
	callers []core.Caller
	result  *core.PasswordChangeResult
	err     error
}

// PasswordChange records req and the caller in ctx, and answers as set.
func (f *fakePasswords) PasswordChange(ctx context.Context, req core.PasswordChangeRequest) (*core.PasswordChangeResult, error) {
	f.calls = append(f.calls, req)
	c, _ := core.CallerFrom(ctx)
	f.callers = append(f.callers, c)
	return f.result, f.err
}

// callerRecorder is a core the UI reads through: it records the caller of each project list, which
// every signed-in page reads for the header's switcher.
type callerRecorder struct {
	stubService
	got []core.Caller
}

// ProjectList records the caller in ctx and answers with no project.
func (c *callerRecorder) ProjectList(ctx context.Context, req core.ProjectListRequest) (*core.ProjectList, error) {
	caller, _ := core.CallerFrom(ctx)
	c.got = append(c.got, caller)
	return c.stubService.ProjectList(ctx, req)
}

// accountHarness is a harness whose UI has the password sign-in and the password change, over
// fakes. It has no own-key calls: keysHarness adds them.
func accountHarness(t *testing.T) (*harness, *fakeAccounts, *fakePasswords) {
	t.Helper()
	hr, fa := passwordHarness(t, false, false)
	fp := &fakePasswords{result: &core.PasswordChangeResult{Token: "tok-rotated"}}
	hr.cfg.Passwords = fp
	hr.h = New(hr.cfg)
	hr.u = newUI(hr.cfg)
	return hr, fa, fp
}

// changeForm is a password change form with the right csrf value for cookie.
func changeForm(cookie *http.Cookie) url.Values {
	return url.Values{
		"current": {"the old password"}, "new": {"a brand new password"}, "confirm": {"a brand new password"},
		"csrf": {csrfFor(cookie)},
	}
}

// postChange posts the password change form with cookie and the same-origin header, and any extra
// headers.
func postChange(hr *harness, cookie *http.Cookie, form url.Values, hdr map[string]string) *recorder {
	hr.t.Helper()
	headers := hr.signInHeaders()
	for k, v := range hdr {
		headers[k] = v
	}
	return hr.do(http.MethodPost, pathAccountPassword, form.Encode(), cookie, headers)
}

// TestCallerOfAPasswordSession: a page read through a password session carries a caller that
// is AuthPasswordSession with the user's id, the username as the agent, and the role of the user,
// admin included; no key id. The role is the user's, not a scope.
func TestCallerOfAPasswordSession(t *testing.T) {
	for _, tc := range []struct {
		role string
		want core.Role
	}{{"admin", core.RoleAdmin}, {"operator", core.RoleOperator}, {"viewer", core.RoleViewer}} {
		hr, _, _ := accountHarness(t)
		rec := &callerRecorder{}
		hr.cfg.Service = rec
		hr.h = New(hr.cfg)
		cookie, id := hr.userSession("ana", tc.role, false)
		if got := hr.do(http.MethodGet, "/ui/", "", cookie, nil); got.status() != http.StatusOK {
			t.Fatalf("%s: dashboard status %d", tc.role, got.status())
		}
		if len(rec.got) == 0 {
			t.Fatalf("%s: no read was made", tc.role)
		}
		want := core.Caller{Agent: "ana", Role: tc.want, Auth: core.AuthPasswordSession, UserID: id}
		if rec.got[0] != want {
			t.Errorf("%s: caller = %+v, want %+v", tc.role, rec.got[0], want)
		}
	}
}

// TestCallerOfAKeySessionCarriesTheOwner: a page read through a key session carries AuthKey, the
// key's id, the key's name as the agent, a role that follows the scope, and the key's owner as the
// user (0 for a key with none).
func TestCallerOfAKeySessionCarriesTheOwner(t *testing.T) {
	hr, _, _ := accountHarness(t)
	rec := &callerRecorder{}
	hr.cfg.Service = rec
	hr.h = New(hr.cfg)
	hr.store.keys[hr.opID].owner = 7
	for name, tc := range map[string]struct {
		keyID int64
		want  core.Caller
	}{
		"an owned operator key":   {hr.opID, core.Caller{Agent: "ops", Role: core.RoleOperator, Auth: core.AuthKey, UserID: 7, KeyID: hr.opID}},
		"an ownerless viewer key": {hr.viewID, core.Caller{Agent: "watch", Role: core.RoleViewer, Auth: core.AuthKey, KeyID: hr.viewID}},
	} {
		rec.got = nil
		cookie := hr.keySession(tc.keyID)
		if got := hr.do(http.MethodGet, "/ui/", "", cookie, nil); got.status() != http.StatusOK {
			t.Fatalf("%s: dashboard status %d", name, got.status())
		}
		if len(rec.got) == 0 || rec.got[0] != tc.want {
			t.Errorf("%s: caller = %+v, want %+v", name, rec.got, tc.want)
		}
	}
}

// TestCallerForFailsClosed: a role or a kind that callerFor does not know is a viewer, and a
// session of no kind is a key caller, which core refuses for every account call, never a password
// session.
func TestCallerForFailsClosed(t *testing.T) {
	odd := signedIn{Session: auth.Session{Kind: auth.SessionPassword, UserID: 3, Role: "root", Key: auth.Key{Name: "x"}}}
	if c := callerFor(odd, ""); c.Role != core.RoleViewer || c.Auth != core.AuthPasswordSession {
		t.Errorf("an unknown role: %+v, want a viewer", c)
	}
	none := signedIn{Session: auth.Session{UserID: 3, Role: "admin", Key: auth.Key{Name: "x", Scope: auth.ScopeOperator}}}
	if c := callerFor(none, "p"); c.Auth != core.AuthKey || c.Role != core.RoleOperator || c.Project != "p" || c.UserID != 0 {
		t.Errorf("a session of no kind: %+v, want a key caller that carries no user", c)
	}
}

// TestForcedChangeSessionReachesOnlyThePasswordPage: a session in the forced-change state is
// sent to /ui/account/password by every route of the table that needs a session, a POST's
// session step included, and reaches the password page, the static files and sign-out. After the
// change clears the state, the same session reaches the rest (DESIGN §5.6.5).
func TestForcedChangeSessionReachesOnlyThePasswordPage(t *testing.T) {
	// keysHarness, so the walk covers the account page and the key routes too.
	hr, fk := keysHarness(t)
	fp := hr.cfg.Passwords.(*fakePasswords)
	cookie, id := hr.userSession("newbie", "operator", true)
	fill := strings.NewReplacer("{project}", "alpha", "{task}", "task-20261103-01", "{id}", "1",
		"{code}", "D-0001", "{$}", "")
	checked := 0
	for _, r := range hr.u.routes() {
		switch r.pattern {
		case "/ui", pathStatic, pathSignout, pathAccountPassword, pathSigninKey:
			continue
		case pathSignin:
			if r.method == http.MethodPost {
				continue // the sign-in form needs no session
			}
		}
		rec := hr.do(r.method, fill.Replace(r.pattern), "", cookie, hr.signInHeaders())
		if rec.status() != http.StatusSeeOther || rec.Header().Get("Location") != pathAccountPassword {
			t.Errorf("%s %s: status %d, location %q; want 303 to %s", r.method, r.pattern, rec.status(), rec.Header().Get("Location"), pathAccountPassword)
		}
		checked++
	}
	if checked < 20 {
		t.Fatalf("only %d routes were checked", checked)
	}
	if len(fp.calls) != 0 || fk.calls() != 0 {
		t.Errorf("a gated route reached the password change %d times and the own-key calls %d times", len(fp.calls), fk.calls())
	}

	page := hr.do(http.MethodGet, pathAccountPassword, "", cookie, nil)
	if page.status() != http.StatusOK || strings.Contains(page.body.String(), `name="current"`) ||
		!strings.Contains(page.body.String(), `name="new"`) || !strings.Contains(page.body.String(), `name="confirm"`) {
		t.Errorf("the forced page: status %d, or it asks for the current password", page.status())
	}
	if st := hr.do(http.MethodGet, "/ui/static/tokens.css", "", cookie, nil); st.status() != http.StatusOK {
		t.Errorf("a static file: status %d, want 200", st.status())
	}

	// The change clears the state; the same session then reaches the rest.
	hr.store.users[id].mustChange = false
	if rec := hr.do(http.MethodGet, "/ui/", "", cookie, nil); rec.status() != http.StatusOK {
		t.Errorf("after the change: dashboard status %d, want 200", rec.status())
	}
	normal := hr.do(http.MethodGet, pathAccountPassword, "", cookie, nil)
	if !strings.Contains(normal.body.String(), `name="current"`) {
		t.Error("the normal page does not ask for the current password")
	}

	// Sign-out is open to a forced session, and ends it.
	hr.store.users[id].mustChange = true
	out := hr.do(http.MethodGet, pathSignout, "", cookie, nil)
	if out.status() != http.StatusSeeOther || out.Header().Get("Location") != pathSignin || len(hr.store.sessions) != 0 {
		t.Errorf("sign-out: status %d, location %q, sessions left %d", out.status(), out.Header().Get("Location"), len(hr.store.sessions))
	}
}

// TestForcedSessionOnTheSigninPageGoesToThePasswordChange: the sign-in page does not send a
// forced-change session to the dashboard, which would send it back; it goes straight to the
// change.
func TestForcedSessionOnTheSigninPageGoesToThePasswordChange(t *testing.T) {
	hr, _, _ := accountHarness(t)
	forced, _ := hr.userSession("newbie", "operator", true)
	if rec := hr.do(http.MethodGet, "/ui/signin", "", forced, nil); rec.Header().Get("Location") != pathAccountPassword {
		t.Errorf("forced: location %q, want %s", rec.Header().Get("Location"), pathAccountPassword)
	}
	normal, _ := hr.userSession("ana", "operator", false)
	if rec := hr.do(http.MethodGet, "/ui/signin", "", normal, nil); rec.Header().Get("Location") != pathRoot {
		t.Errorf("normal: location %q, want %s", rec.Header().Get("Location"), pathRoot)
	}
}

// TestKeySessionCannotChangeAPassword: a key session of any scope gets 403 session_required on the
// POST, at the role step, so even a form with no csrf value gets that and not the form message, and
// core is never called. Its GET page says to sign in with a password and holds no form.
func TestKeySessionCannotChangeAPassword(t *testing.T) {
	hr, _, fp := accountHarness(t)
	for name, id := range map[string]int64{"operator key": hr.opID, "viewer key": hr.viewID} {
		cookie := hr.keySession(id)
		rec := postChange(hr, cookie, changeForm(cookie), nil)
		if rec.status() != http.StatusForbidden || !strings.Contains(rec.body.String(), msgSessionRequired) {
			t.Errorf("%s: status %d, want 403 session_required", name, rec.status())
		}
		noToken := changeForm(cookie)
		noToken.Del("csrf")
		if rec := postChange(hr, cookie, noToken, nil); rec.status() != http.StatusForbidden || !strings.Contains(rec.body.String(), msgSessionRequired) {
			t.Errorf("%s with no csrf value: status %d, want the role step's 403", name, rec.status())
		}
		page := hr.do(http.MethodGet, pathAccountPassword, "", cookie, nil)
		if page.status() != http.StatusOK || strings.Contains(page.body.String(), "<form method=\"post\" action=\"/ui/account/password\"") ||
			!strings.Contains(page.body.String(), "sign in with your username and password") {
			t.Errorf("%s: GET status %d, or the page holds a form or lacks the advice", name, page.status())
		}
	}
	if len(fp.calls) != 0 {
		t.Errorf("a key session reached the password change %d times", len(fp.calls))
	}
}

// TestPasswordChangeChecksOriginAndCSRF: the POST makes the checks of §5.5 in order: no session is
// the redirect to sign-in, a foreign origin and a missing, wrong or foreign csrf value are 403, and
// none reaches core. A viewer's password session is let through (the viewer exception, §5.6.8).
func TestPasswordChangeChecksOriginAndCSRF(t *testing.T) {
	hr, _, fp := accountHarness(t)
	cookie, _ := hr.userSession("ana", "operator", false)
	other, _ := hr.userSession("bob", "operator", false)

	if rec := postChange(hr, nil, changeForm(cookie), nil); rec.status() != http.StatusSeeOther || rec.Header().Get("Location") != pathSignin {
		t.Errorf("no session: status %d, location %q", rec.status(), rec.Header().Get("Location"))
	}
	noField := changeForm(cookie)
	noField.Del("csrf")
	wrong := changeForm(cookie)
	wrong.Set("csrf", csrfFor(cookie)+"x") // never equal, whatever the value's first character
	for name, tc := range map[string]struct {
		form url.Values
		hdr  map[string]string
	}{
		"a foreign origin":           {changeForm(cookie), map[string]string{"Origin": "http://evil.example"}},
		"no csrf field":              {noField, nil},
		"a wrong value":              {wrong, nil},
		"the value of another token": {changeForm(other), nil},
	} {
		if rec := postChange(hr, cookie, tc.form, tc.hdr); rec.status() != http.StatusForbidden || !strings.Contains(rec.body.String(), msgFormRefused) {
			t.Errorf("%s: status %d, want 403", name, rec.status())
		}
	}
	if len(fp.calls) != 0 {
		t.Fatalf("a refused form reached core %d times", len(fp.calls))
	}

	viewer, _ := hr.userSession("vera", "viewer", false)
	if rec := postChange(hr, viewer, changeForm(viewer), nil); rec.status() != http.StatusSeeOther {
		t.Errorf("a viewer's own password change: status %d, want 303", rec.status())
	}
}

// TestPasswordChangeAnswers maps each answer to the page. A mismatch of the confirmation is 400 and
// nothing is sent. A refusal is 403 with the one fixed message. A policy break is 400 with core's
// reason. An ended session is 403, a busy gate 503 with Retry-After, a store failure 500 with the
// cause in the log and not on the page. A good change sets the cookie to the rotated token and goes
// back with the notice (normal) or to the dashboard (forced). The call gets the typed values, the
// session's token and address, and the caller of a password session. No typed password is in the
// log or on a page.
func TestPasswordChangeAnswers(t *testing.T) {
	hr, _, fp := accountHarness(t)
	cookie, id := hr.userSession("ana", "operator", false)
	post := func() *recorder {
		rec := hr.do(http.MethodPost, pathAccountPassword, changeForm(cookie).Encode(), cookie, hr.signInHeaders())
		return rec
	}

	mismatch := changeForm(cookie)
	mismatch.Set("confirm", "a different password")
	if rec := postChange(hr, cookie, mismatch, nil); rec.status() != http.StatusBadRequest || !strings.Contains(rec.body.String(), msgPasswordMismatch) || len(fp.calls) != 0 {
		t.Errorf("mismatch: status %d, calls %d", rec.status(), len(fp.calls))
	}

	fp.result, fp.err = nil, core.PasswordRefused()
	if rec := post(); rec.status() != http.StatusForbidden || !strings.Contains(rec.body.String(), core.PasswordRefusedMessage) {
		t.Errorf("refused: status %d", rec.status())
	}
	fp.err = core.Invalid("the password is not accepted: at least 12 characters")
	if rec := post(); rec.status() != http.StatusBadRequest || !strings.Contains(rec.body.String(), "at least 12 characters") {
		t.Errorf("policy: status %d", rec.status())
	}
	fp.err = core.SessionRequired("the session has ended: sign in again")
	if rec := post(); rec.status() != http.StatusForbidden || !strings.Contains(rec.body.String(), msgSessionRequired) {
		t.Errorf("session ended: status %d", rec.status())
	}
	fp.err = core.ErrSignInBusy
	if rec := post(); rec.status() != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "5" {
		t.Errorf("busy: status %d, Retry-After %q", rec.status(), rec.Header().Get("Retry-After"))
	}
	fp.err = errors.New("database is on fire")
	if rec := post(); rec.status() != http.StatusInternalServerError || strings.Contains(rec.body.String(), "on fire") || !strings.Contains(hr.logs.String(), "on fire") {
		t.Errorf("failure: status %d; the cause must be in the log and not on the page", rec.status())
	}

	fp.err, fp.result = nil, &core.PasswordChangeResult{Token: "tok-rotated"}
	fp.calls, fp.callers = nil, nil
	rec := hr.do(http.MethodPost, pathAccountPassword, changeForm(cookie).Encode(), cookie, hr.signInHeaders())
	if rec.status() != http.StatusSeeOther || rec.Header().Get("Location") != "/ui/account/password?changed=yes" {
		t.Fatalf("good change: status %d, location %q", rec.status(), rec.Header().Get("Location"))
	}
	var rotated bool
	for _, ck := range rec.cookies() {
		rotated = rotated || (ck.Name == "cairnbook_ui" && ck.Value == "tok-rotated" && ck.HttpOnly && ck.Path == "/ui")
	}
	if !rotated {
		t.Error("the cookie was not set to the rotated token")
	}
	if len(fp.calls) != 1 {
		t.Fatalf("calls = %d, want 1", len(fp.calls))
	}
	got := fp.calls[0]
	if got.CurrentPassword != "the old password" || got.NewPassword != "a brand new password" || got.SessionToken != cookie.Value {
		t.Errorf("request = %+v", got)
	}
	if want := (core.Caller{Agent: "ana", Role: core.RoleOperator, Auth: core.AuthPasswordSession, UserID: id}); fp.callers[0] != want {
		t.Errorf("caller = %+v, want %+v", fp.callers[0], want)
	}
	for _, typed := range []string{"the old password", "a brand new password"} {
		if strings.Contains(hr.logs.String(), typed) {
			t.Errorf("the log holds %q", typed)
		}
	}

	notice := hr.do(http.MethodGet, "/ui/account/password?changed=yes", "", cookie, nil)
	if !strings.Contains(notice.body.String(), "Your password was changed") {
		t.Error("the page after a change does not say so")
	}
	plain := hr.do(http.MethodGet, "/ui/account/password?changed=%3Cb%3E", "", cookie, nil)
	if strings.Contains(plain.body.String(), "Your password was changed") || strings.Contains(plain.body.String(), "<b>") {
		t.Error("an arbitrary changed value reached the page")
	}

	// A forced change goes to the dashboard, with no current password sent by the form.
	forced, _ := hr.userSession("newbie", "operator", true)
	form := changeForm(forced)
	form.Del("current")
	if rec := postChange(hr, forced, form, nil); rec.status() != http.StatusSeeOther || rec.Header().Get("Location") != pathRoot {
		t.Errorf("forced change: status %d, location %q; want 303 to /ui/", rec.status(), rec.Header().Get("Location"))
	}
	// A result with no token means no session was kept: the browser is signed out.
	fp.result = &core.PasswordChangeResult{}
	rec = postChange(hr, cookie, changeForm(cookie), nil)
	if rec.status() != http.StatusSeeOther || rec.Header().Get("Location") != pathSignin {
		t.Errorf("no token: status %d, location %q; want 303 to sign-in", rec.status(), rec.Header().Get("Location"))
	}
}

// TestPasswordChangeIsUnroutedWithoutTheCall: a server built with no PasswordChanger, which is a
// server with no accounts (newUI refuses the one without the other), has no
// /ui/account/password: 404 for the page and 404 for the post.
func TestPasswordChangeIsUnroutedWithoutTheCall(t *testing.T) {
	hr := newHarness(t, false, false)
	cookie, _ := hr.userSession("ana", "operator", false)
	if rec := hr.do(http.MethodGet, pathAccountPassword, "", cookie, nil); rec.status() != http.StatusNotFound {
		t.Errorf("GET status %d, want 404", rec.status())
	}
	if rec := postChange(hr, cookie, changeForm(cookie), nil); rec.status() != http.StatusNotFound {
		t.Errorf("POST status %d, want 404", rec.status())
	}
}
