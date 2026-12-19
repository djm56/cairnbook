package ui

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/auth"
	"github.com/djm56/cairnbook/internal/core"
)

// fakeAccounts is the password sign-in call the UI is given in these tests. It records each
// request and answers with the result and error a test sets. It records the key route's
// reservations too: the addresses reserved, how many releases were called, and the error a
// reservation answers with (reserveErr). It records the key route's sign-ins (keyCalls) and
// answers them as keys does, the session service over the fake key and session tables, mapped to
// core's refusals as core.KeySignIn gives them; keyErr, when set, is answered instead.
type fakeAccounts struct {
	calls      []core.UserSignInRequest
	result     *core.UserSignInResult
	err        error
	reserves   []string
	reserveErr error
	released   int
	keys       *auth.Sessions
	keyCalls   []core.KeySignInRequest
	keyErr     error
}

// KeySignIn records req and answers as set: keyErr, or the sign-in of the fake tables with an
// agent key refused by name and every other refused key as core refuses it (kind refused).
func (f *fakeAccounts) KeySignIn(ctx context.Context, req core.KeySignInRequest) (*core.KeySignInResult, error) {
	f.keyCalls = append(f.keyCalls, req)
	if f.keyErr != nil {
		return nil, f.keyErr
	}
	_, token, err := f.keys.SignIn(ctx, req.Key, req.PreviousToken)
	switch {
	case errors.Is(err, auth.ErrAgentKey):
		return nil, core.Refused(core.KeyAgentMessage)
	case errors.Is(err, auth.ErrUnauthenticated):
		return nil, core.Refused(core.KeyRefusedMessage)
	case err != nil:
		return nil, err
	}
	return &core.KeySignInResult{Token: token}, nil
}

// UserSignIn records req and answers as set.
func (f *fakeAccounts) UserSignIn(_ context.Context, req core.UserSignInRequest) (*core.UserSignInResult, error) {
	f.calls = append(f.calls, req)
	return f.result, f.err
}

// ReserveKeySignIn records addr and answers as set: reserveErr, or a release that counts.
func (f *fakeAccounts) ReserveKeySignIn(addr string) (func(), error) {
	f.reserves = append(f.reserves, addr)
	if f.reserveErr != nil {
		return nil, f.reserveErr
	}
	return func() { f.released++ }, nil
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
	fa := &fakeAccounts{result: goodResult(), keys: hr.cfg.Sessions}
	hr.cfg.Accounts = fa
	hr.cfg.Passwords = &fakePasswords{result: &core.PasswordChangeResult{Token: "tok-rotated"}} // Accounts needs it (newUI)
	hr.cfg.BehindProxy = behindProxy
	hr.h = New(hr.cfg)
	hr.u = newUI(hr.cfg)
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
// Path=/ui/signin, HttpOnly, SameSite=Strict, Max-Age=1800, __Secure- over TLS. Two loads by
// browsers that hold none give two values, and a server with no password sign-in sets none. A
// browser that holds a cookie keeps it: TestSigninPageReusesALiveCookie.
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
	wrong.Set("csrf", signinCSRF(c.Value)+"x") // never equal, whatever the value's first character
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

// postKey posts the key form to path with the given cookies and extra headers (the Origin of a
// same-origin form is added unless hdr has one), from remote.
func postKey(hr *harness, path string, form url.Values, cookies []*http.Cookie, remote string, hdr map[string]string) *recorder {
	hr.t.Helper()
	headers := hr.signInHeaders()
	for k, v := range hdr {
		headers[k] = v
	}
	req := hr.request(http.MethodPost, path, form.Encode(), nil, headers)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	req.RemoteAddr = remote
	rec := newRecorder()
	hr.h.ServeHTTP(rec, req)
	return rec
}

// keyForm is the key form with the right csrf value for cookie.
func keyForm(cookie *http.Cookie, key string) url.Values {
	return url.Values{"key": {key}, "csrf": {signinCSRF(cookie.Value)}}
}

// TestKeyOnTheSharedRouteIsNotASignIn: with the accounts on, POST /ui/signin is the password
// form alone (DESIGN §5.6.4). A key posted to it, with or without the sign-in CSRF value, makes
// no session: the field is not read as a key, and with the value it is a password sign-in whose
// username is missing. It replaces the test of the shared route.
func TestKeyOnTheSharedRouteIsNotASignIn(t *testing.T) {
	hr, fa := passwordHarness(t, false, false)
	fa.result, fa.err = nil, core.SignInRefused() // the password form refuses a post with no username
	c := signinCookie(t, hr)
	for name, form := range map[string]url.Values{
		"with the csrf value": keyForm(c, hr.opKey),
		"without it":          {"key": {hr.opKey}},
	} {
		rec := postPassword(hr, form, []*http.Cookie{c}, "198.51.100.4:1000", nil)
		for _, ck := range rec.cookies() {
			if ck.Name == "cairnbook_ui" {
				t.Errorf("%s: a session cookie was set", name)
			}
		}
		if rec.status() == http.StatusSeeOther {
			t.Errorf("%s: status 303, a sign-in", name)
		}
	}
	if len(hr.store.sessions) != 0 {
		t.Errorf("%d sessions exist after a key was posted to the password route", len(hr.store.sessions))
	}
	if len(fa.reserves) != 0 {
		t.Errorf("the key throttle was reserved %d times by the password route", len(fa.reserves))
	}
}

// TestKeyRouteSignsAKeyIn: POST /ui/signin/key with the sign-in CSRF value makes a key session,
// sets the session cookie, clears the sign-in cookie, goes to the dashboard, gives the throttle
// slot back, and never calls the password sign-in. The trimmed key is the one checked.
func TestKeyRouteSignsAKeyIn(t *testing.T) {
	hr, fa := passwordHarness(t, false, false)
	c := signinCookie(t, hr)
	rec := postKey(hr, pathSigninKey, keyForm(c, "  "+hr.opKey+"\n"), []*http.Cookie{c}, "198.51.100.4:1000", nil)
	if rec.status() != http.StatusSeeOther || rec.Header().Get("Location") != "/ui/" {
		t.Fatalf("status %d, location %q; want 303 to /ui/", rec.status(), rec.Header().Get("Location"))
	}
	var session, cleared bool
	for _, ck := range rec.cookies() {
		switch ck.Name {
		case "cairnbook_ui":
			session = ck.Value != "" && ck.HttpOnly && ck.Path == "/ui"
		case "cairnbook_signin":
			cleared = ck.MaxAge < 0
		}
	}
	if !session || !cleared {
		t.Errorf("session cookie set %v, sign-in cookie cleared %v", session, cleared)
	}
	if len(fa.calls) != 0 || len(fa.reserves) != 1 || fa.reserves[0] != "198.51.100.4" || fa.released != 1 {
		t.Errorf("password calls %d, reserves %v, released %d; want none, one for the address, 1", len(fa.calls), fa.reserves, fa.released)
	}
}

// TestKeyRouteChecksOriginAndCSRFBeforeTheThrottle: a foreign Origin, no sign-in cookie, no csrf
// field, a wrong value and the value of another cookie are each the 403 of §5.5. None reserves a
// throttle slot or looks the key up.
func TestKeyRouteChecksOriginAndCSRFBeforeTheThrottle(t *testing.T) {
	hr, fa := passwordHarness(t, false, false)
	c := signinCookie(t, hr)
	other := signinCookie(t, hr)
	noField := keyForm(c, hr.opKey)
	noField.Del("csrf")
	wrong := keyForm(c, hr.opKey)
	wrong.Set("csrf", signinCSRF(c.Value)+"x") // never equal, whatever the value's first character
	for name, tc := range map[string]struct {
		form    url.Values
		cookies []*http.Cookie
		hdr     map[string]string
	}{
		"a foreign origin":          {keyForm(c, hr.opKey), []*http.Cookie{c}, map[string]string{"Origin": "http://evil.example"}},
		"no cookie":                 {keyForm(c, hr.opKey), nil, nil},
		"no field":                  {noField, []*http.Cookie{c}, nil},
		"a wrong value":             {wrong, []*http.Cookie{c}, nil},
		"a value of another cookie": {keyForm(other, hr.opKey), []*http.Cookie{c}, nil},
	} {
		rec := postKey(hr, pathSigninKey, tc.form, tc.cookies, "198.51.100.4:1000", tc.hdr)
		if rec.status() != http.StatusForbidden || !strings.Contains(rec.body.String(), msgFormRefused) {
			t.Errorf("%s: status %d, want 403", name, rec.status())
		}
	}
	if len(fa.reserves) != 0 || len(hr.store.sessions) != 0 {
		t.Errorf("a refused form reserved %d slots and made %d sessions", len(fa.reserves), len(hr.store.sessions))
	}
}

// TestKeyRouteThrottle: a full window is 429 with Retry-After and a fixed message, answered before
// the key is looked up (a good key makes no session), and a store failure of the reservation is
// 500 with the cause in the log. A refused key, an agent key and a malformed one leave the slot
// counted, and only a session gives it back.
func TestKeyRouteThrottle(t *testing.T) {
	hr, fa := passwordHarness(t, false, false)
	c := signinCookie(t, hr)
	post := func(key string) *recorder {
		return postKey(hr, pathSigninKey, keyForm(c, key), []*http.Cookie{c}, "198.51.100.4:1000", nil)
	}

	fa.reserveErr = &core.ThrottledError{RetryAfter: 90 * time.Second}
	rec := post(hr.opKey)
	if rec.status() != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "90" || !strings.Contains(rec.body.String(), msgThrottled) {
		t.Errorf("throttled: status %d, Retry-After %q", rec.status(), rec.Header().Get("Retry-After"))
	}
	if len(hr.store.sessions) != 0 || fa.released != 0 {
		t.Errorf("a throttled attempt made %d sessions and released %d slots", len(hr.store.sessions), fa.released)
	}
	for _, ck := range rec.cookies() {
		if ck.Name == "cairnbook_ui" {
			t.Error("a throttled attempt set a session cookie")
		}
	}

	fa.reserveErr = errors.New("the table is on fire")
	rec = post(hr.opKey)
	if rec.status() != http.StatusInternalServerError || strings.Contains(rec.body.String(), "on fire") || !strings.Contains(hr.logs.String(), "on fire") {
		t.Errorf("reservation failure: status %d; the cause must be in the log and not on the page", rec.status())
	}

	fa.reserveErr = nil
	for name, key := range map[string]string{"an agent key": hr.agentKey, "an unknown key": "cairnbook_" + strings.Repeat("F", 43), "a malformed key": "nope"} {
		if rec := post(key); rec.status() != http.StatusUnauthorized {
			t.Errorf("%s: status %d, want 401", name, rec.status())
		}
	}
	if fa.released != 0 {
		t.Errorf("refused keys released %d slots, want none: a refusal stays counted", fa.released)
	}
	if rec := post(hr.opKey); rec.status() != http.StatusSeeOther || fa.released != 1 {
		t.Errorf("good key: status %d, released %d; want 303 and 1", rec.status(), fa.released)
	}
}

// TestSigninPageHoldsBothForms checks the page of a server with accounts (DESIGN §5.6.4): the
// password form posts to /ui/signin and the key form, labelled as the transition path, to
// /ui/signin/key; each carries a hidden csrf field holding signinCSRF of the cookie the page set;
// the page needs no script; and a refusal puts its fixed message above the form it belongs to,
// repeats nothing that was typed, and keeps the csrf value of the cookie the post carried.
func TestSigninPageHoldsBothForms(t *testing.T) {
	hr, fa := passwordHarness(t, false, false)
	rec := hr.do(http.MethodGet, "/ui/signin", "", nil, nil)
	var cookie *http.Cookie
	for _, ck := range rec.cookies() {
		if ck.Name == "cairnbook_signin" {
			cookie = ck
		}
	}
	if cookie == nil {
		t.Fatal("no sign-in cookie")
	}
	page := rec.body.String()
	csrfField := `<input type="hidden" name="csrf" value="` + signinCSRF(cookie.Value) + `">`
	if strings.Count(page, csrfField) != 2 {
		t.Errorf("the page holds %d csrf fields with the cookie's value, want 2", strings.Count(page, csrfField))
	}
	for _, want := range []string{
		`action="/ui/signin"`, `action="/ui/signin/key"`,
		`name="username"`, `name="password"`, `autocomplete="current-password"`,
		`name="key"`, `transition path`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the sign-in page lacks %q", want)
		}
	}
	for _, bad := range []string{"<script", " style=", "aria-invalid", `role="alert"`} {
		if strings.Contains(page, bad) {
			t.Errorf("the sign-in page carries %q", bad)
		}
	}

	fa.result, fa.err = nil, core.SignInRefused()
	form := passwordForm(cookie)
	form.Set("username", "typedname")
	form.Set("password", "typed password text")
	refused := postPassword(hr, form, []*http.Cookie{cookie}, "198.51.100.4:1000", nil)
	body := refused.body.String()
	if refused.status() != http.StatusUnauthorized || !strings.Contains(body, `role="alert">`+core.SignInRefusedMessage) {
		t.Errorf("password refusal: status %d", refused.status())
	}
	for _, typed := range []string{"typedname", "typed password text"} {
		if strings.Contains(body, typed) {
			t.Errorf("the refused page repeats %q", typed)
		}
	}
	if strings.Count(body, `aria-invalid="true"`) != 2 || strings.Count(body, `role="alert"`) != 1 {
		t.Errorf("the password refusal marks the wrong fields or shows the message more than once")
	}
	if !strings.Contains(body, `name="csrf" value="`+signinCSRF(cookie.Value)+`"`) {
		t.Error("the refused page lost the csrf value of the cookie the post carried")
	}
	for _, ck := range refused.cookies() {
		if ck.Name == "cairnbook_signin" {
			t.Error("a refusal replaced the sign-in cookie of a post that carried a good one")
		}
	}

	keyRefused := postKey(hr, pathSigninKey, keyForm(cookie, "cairnbook_notakey"), []*http.Cookie{cookie}, "198.51.100.4:1000", nil)
	kb := keyRefused.body.String()
	if keyRefused.status() != http.StatusUnauthorized || !strings.Contains(kb, `role="alert">`+msgKeyRefused) ||
		strings.Contains(kb, "cairnbook_notakey") || strings.Count(kb, `aria-invalid="true"`) != 1 {
		t.Errorf("key refusal: status %d", keyRefused.status())
	}
}
