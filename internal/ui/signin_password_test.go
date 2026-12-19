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

// fakeAccounts is the password sign-in call the UI is given in these tests. It records each
// request and answers with the result and error a test sets.
type fakeAccounts struct {
	calls  []core.UserSignInRequest
	result *core.UserSignInResult
	err    error
}

// UserSignIn records req and answers as set.
func (f *fakeAccounts) UserSignIn(_ context.Context, req core.UserSignInRequest) (*core.UserSignInResult, error) {
	f.calls = append(f.calls, req)
	return f.result, f.err
}

// ReserveKeySignIn answers with a release that does nothing: these tests do not use the key
// route's reservation.
func (f *fakeAccounts) ReserveKeySignIn(string) (func(), error) {
	return func() {}, nil
}

// goodResult is a good sign-in's answer, with a token the cookie carries.
func goodResult() *core.UserSignInResult {
	return &core.UserSignInResult{
		User:  core.SignedInUser{ID: 1, Username: "ana", Role: "operator"},
		Token: "tok-of-the-new-session", ExpiresAt: time.Now().Add(12 * time.Hour),
	}
}

// passwordHarness is a harness whose UI has the password sign-in, over the fake.
func passwordHarness(t *testing.T, secure, behindProxy bool) (*harness, *fakeAccounts) {
	t.Helper()
	hr := newHarness(t, secure, false)
	fa := &fakeAccounts{result: goodResult()}
	hr.cfg.Accounts = fa
	hr.cfg.BehindProxy = behindProxy
	hr.h = New(hr.cfg)
	return hr, fa
}

// signinCookie gets the sign-in page and returns the CSRF cookie it sets, or fails.
func signinCookie(t *testing.T, hr *harness) *http.Cookie {
	t.Helper()
	rec := hr.do(http.MethodGet, "/ui/signin", "", nil, nil)
	name := "cairnbook_signin"
	if hr.cfg.Secure {
		name = "__Secure-cairnbook_signin"
	}
	for _, c := range rec.cookies() {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("the sign-in page set no %s cookie", name)
	return nil
}

// postPassword posts the password form with the given cookies, remote address and extra
// headers (the Origin of a same-origin form is added unless hdr has one).
func postPassword(hr *harness, form url.Values, cookies []*http.Cookie, remote string, hdr map[string]string) *recorder {
	hr.t.Helper()
	headers := hr.signInHeaders()
	for k, v := range hdr {
		headers[k] = v
	}
	req := hr.request(http.MethodPost, "/ui/signin", form.Encode(), nil, headers)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	req.RemoteAddr = remote
	rec := newRecorder()
	hr.h.ServeHTTP(rec, req)
	return rec
}

// passwordForm is the form of a password sign-in with the right csrf value for cookie.
func passwordForm(cookie *http.Cookie) url.Values {
	return url.Values{"username": {"ana"}, "password": {"the password typed"}, "csrf": {signinCSRF(cookie.Value)}}
}

// TestSigninPageSetsTheCSRFCookie checks DESIGN §5.6.4: 32 random bytes in unpadded base64url,
// Path=/ui/signin, HttpOnly, SameSite=Strict, Max-Age=1800, __Secure- over TLS. Two loads give
// two values, and a server with no password sign-in sets none.
func TestSigninPageSetsTheCSRFCookie(t *testing.T) {
	for _, secure := range []bool{false, true} {
		hr, _ := passwordHarness(t, secure, false)
		c := signinCookie(t, hr)
		if c.Path != "/ui/signin" || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.MaxAge != 1800 || c.Secure != secure {
			t.Errorf("secure=%v: cookie %+v", secure, c)
		}
		if len(c.Value) != 43 || strings.ContainsAny(c.Value, "+/=") {
			t.Errorf("secure=%v: value %q is not 32 bytes in unpadded base64url", secure, c.Value)
		}
		if again := signinCookie(t, hr); again.Value == c.Value {
			t.Errorf("secure=%v: two loads gave one value", secure)
		}
	}
	plain := newHarness(t, false, false)
	for _, c := range plain.do(http.MethodGet, "/ui/signin", "", nil, nil).cookies() {
		t.Errorf("a server with no password sign-in set the cookie %s", c.Name)
	}
}

// TestPasswordSigninChecksTheSigninCSRF: no cookie, no field, a mismatch and a value derived
// from another cookie are each the 403 of §5.5, with the call never made; the right value
// signs in, sets the session cookie, clears the sign-in cookie and goes to the dashboard.
func TestPasswordSigninChecksTheSigninCSRF(t *testing.T) {
	hr, fa := passwordHarness(t, false, false)
	c := signinCookie(t, hr)
	other := signinCookie(t, hr)
	good := passwordForm(c)
	noField := passwordForm(c)
	noField.Del("csrf")
	wrong := passwordForm(c)
	wrong.Set("csrf", "x"+signinCSRF(c.Value)[1:])
	fromOther := passwordForm(c)
	fromOther.Set("csrf", signinCSRF(other.Value))
	sessionCSRF := passwordForm(c)
	sessionCSRF.Set("csrf", csrfToken(c.Value)) // the §5.5 label, not the sign-in label

	for name, tc := range map[string]struct {
		form    url.Values
		cookies []*http.Cookie
	}{
		"no cookie":                      {good, nil},
		"no field":                       {noField, []*http.Cookie{c}},
		"a wrong value":                  {wrong, []*http.Cookie{c}},
		"a value of another cookie":      {fromOther, []*http.Cookie{c}},
		"a value of the session's label": {sessionCSRF, []*http.Cookie{c}},
		"an empty cookie value":          {good, []*http.Cookie{{Name: c.Name, Value: ""}}},
	} {
		rec := postPassword(hr, tc.form, tc.cookies, "198.51.100.4:1000", nil)
		if rec.status() != http.StatusForbidden || !strings.Contains(rec.body.String(), msgFormRefused) {
			t.Errorf("%s: status %d, want 403", name, rec.status())
		}
	}
	if len(fa.calls) != 0 {
		t.Fatalf("a refused form reached the sign-in call %d times", len(fa.calls))
	}

	rec := postPassword(hr, good, []*http.Cookie{c}, "198.51.100.4:1000", nil)
	if rec.status() != http.StatusSeeOther || rec.Header().Get("Location") != "/ui/" {
		t.Fatalf("good form: status %d, location %q", rec.status(), rec.Header().Get("Location"))
	}
	var session, cleared bool
	for _, ck := range rec.cookies() {
		switch ck.Name {
		case "cairnbook_ui":
			session = ck.Value == "tok-of-the-new-session" && ck.HttpOnly && ck.SameSite == http.SameSiteStrictMode && ck.Path == "/ui" && ck.MaxAge == 0
		case "cairnbook_signin":
			cleared = ck.MaxAge < 0
		}
	}
	if !session || !cleared {
		t.Errorf("session cookie set %v, sign-in cookie cleared %v", session, cleared)
	}
	if len(fa.calls) != 1 {
		t.Fatalf("calls = %d, want 1", len(fa.calls))
	}
}

// TestPasswordSigninChecksTheOriginFirst: a foreign Origin is refused before the CSRF check
// and before the call.
func TestPasswordSigninChecksTheOriginFirst(t *testing.T) {
	hr, fa := passwordHarness(t, false, false)
	c := signinCookie(t, hr)
	rec := postPassword(hr, passwordForm(c), []*http.Cookie{c}, "198.51.100.4:1000", map[string]string{"Origin": "http://evil.example"})
	if rec.status() != http.StatusForbidden || len(fa.calls) != 0 {
		t.Errorf("status %d, calls %d; want 403 and none", rec.status(), len(fa.calls))
	}
}

// TestPasswordSigninAnswers maps each answer of the call to the page: the one refusal is 401
// with its fixed message, the throttle is 429 with Retry-After, a busy gate is 503 with
// Retry-After 5, a one-time password goes to the forced change, and a store failure is 500
// with the cause in the log and not on the page.
func TestPasswordSigninAnswers(t *testing.T) {
	hr, fa := passwordHarness(t, false, false)
	c := signinCookie(t, hr)
	post := func() *recorder {
		return postPassword(hr, passwordForm(c), []*http.Cookie{c}, "198.51.100.4:1000", nil)
	}

	fa.result, fa.err = nil, core.SignInRefused()
	if rec := post(); rec.status() != http.StatusUnauthorized || !strings.Contains(rec.body.String(), core.SignInRefusedMessage) {
		t.Errorf("refused: status %d", rec.status())
	}
	fa.err = &core.ThrottledError{RetryAfter: 90 * time.Second}
	if rec := post(); rec.status() != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "90" || !strings.Contains(rec.body.String(), msgThrottled) {
		t.Errorf("throttled: status %d, Retry-After %q", rec.status(), rec.Header().Get("Retry-After"))
	}
	fa.err = core.ErrSignInBusy
	if rec := post(); rec.status() != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "5" || !strings.Contains(rec.body.String(), msgBusy) {
		t.Errorf("busy: status %d, Retry-After %q", rec.status(), rec.Header().Get("Retry-After"))
	}
	fa.err = errors.New("database is on fire")
	rec := post()
	if rec.status() != http.StatusInternalServerError || strings.Contains(rec.body.String(), "on fire") || !strings.Contains(hr.logs.String(), "on fire") {
		t.Errorf("failure: status %d; the cause must be in the log and not on the page", rec.status())
	}
	fa.err = nil
	fa.result = goodResult()
	fa.result.User.MustChange = true
	if rec := post(); rec.status() != http.StatusSeeOther || rec.Header().Get("Location") != "/ui/account/password" {
		t.Errorf("one-time password: status %d, location %q", rec.status(), rec.Header().Get("Location"))
	}
	for _, typed := range []string{"the password typed", "ana"} {
		if strings.Contains(hr.logs.String(), typed) {
			t.Errorf("the log holds %q", typed)
		}
	}
}

// TestPasswordSigninPassesWhatWasTyped: the call gets the username and password exactly as
// typed (no trimming, no folding) and the token of the session the browser presented.
func TestPasswordSigninPassesWhatWasTyped(t *testing.T) {
	hr, fa := passwordHarness(t, false, false)
	c := signinCookie(t, hr)
	form := passwordForm(c)
	form.Set("username", " Ana ")
	form.Set("password", "  spaced out  ")
	rec := postPassword(hr, form, []*http.Cookie{c, {Name: "cairnbook_ui", Value: "the-old-token"}}, "198.51.100.4:1000", nil)
	if rec.status() != http.StatusSeeOther {
		t.Fatalf("status %d", rec.status())
	}
	got := fa.calls[0]
	if got.Username != " Ana " || got.Password != "  spaced out  " || got.PreviousToken != "the-old-token" {
		t.Errorf("request = %+v", got)
	}
}

// TestClientAddress: the connection's address, and with --behind-proxy the last
// X-Forwarded-For entry; without the flag a client's header is ignored.
func TestClientAddress(t *testing.T) {
	for _, tc := range []struct {
		name        string
		behindProxy bool
		remote      string
		xff         []string
		want        string
	}{
		{"direct, no header", false, "198.51.100.4:5555", nil, "198.51.100.4"},
		{"direct, a client's header is ignored", false, "198.51.100.4:5555", []string{"203.0.113.9"}, "198.51.100.4"},
		{"direct, IPv6", false, "[2001:db8::1]:5555", nil, "2001:db8::1"},
		{"behind a proxy, one entry", true, "127.0.0.1:5555", []string{"203.0.113.9"}, "203.0.113.9"},
		{"behind a proxy, the last entry wins", true, "127.0.0.1:5555", []string{"1.1.1.1, 2.2.2.2, 203.0.113.9"}, "203.0.113.9"},
		{"behind a proxy, two header lines", true, "127.0.0.1:5555", []string{"1.1.1.1", "203.0.113.9"}, "203.0.113.9"},
		{"behind a proxy, no header", true, "127.0.0.1:5555", nil, "127.0.0.1"},
		{"behind a proxy, an empty last entry", true, "127.0.0.1:5555", []string{"203.0.113.9,"}, "127.0.0.1"},
	} {
		hr, fa := passwordHarness(t, false, tc.behindProxy)
		c := signinCookie(t, hr)
		hdr := map[string]string{}
		req := hr.request(http.MethodPost, "/ui/signin", passwordForm(c).Encode(), nil, hdr)
		for _, v := range tc.xff {
			req.Header.Add("X-Forwarded-For", v)
		}
		req.AddCookie(c)
		req.Header.Set("Origin", hr.origin())
		req.RemoteAddr = tc.remote
		hr.h.ServeHTTP(newRecorder(), req)
		if len(fa.calls) != 1 || fa.calls[0].RemoteAddr != tc.want {
			t.Errorf("%s: address %+v, want %q", tc.name, fa.calls, tc.want)
		}
	}
}

// TestKeyFormStillSignsInWithPasswordsOn: with the password sign-in on, a form with no
// username field is the key form and works as before.
func TestKeyFormStillSignsInWithPasswordsOn(t *testing.T) {
	hr, fa := passwordHarness(t, false, false)
	rec := hr.do(http.MethodPost, "/ui/signin", "key="+hr.opKey, nil, hr.signInHeaders())
	if rec.status() != http.StatusSeeOther || len(fa.calls) != 0 {
		t.Errorf("key form: status %d, password calls %d; want 303 and none", rec.status(), len(fa.calls))
	}
}
