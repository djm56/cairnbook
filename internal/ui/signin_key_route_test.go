package ui

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/djm56/cairnbook/internal/core"
)

// The tests of the key route through core.KeySignIn, of the forced-change session on the sign-in
// posts, of the sign-in cookie's reuse, and of the config check (M6.6 phase C polish).

// TestKeyRouteGoesThroughCoreAndMapsItsAnswers: the key route hands core the trimmed key, the
// client's address and the token the browser presented, and shows what core answers. A key core
// refuses as kind refused is a 401 with the message of its kind (the agent key's by name, every
// other the one fixed text), and none gives a throttle slot back. Any other error, a kind other
// than refused included, is a 500 with the cause in the log and not on the page.
func TestKeyRouteGoesThroughCoreAndMapsItsAnswers(t *testing.T) {
	hr, fa := passwordHarness(t, false, false)
	c := signinCookie(t, hr)
	post := func() *recorder {
		return postKey(hr, pathSigninKey, keyForm(c, "  the-key\n"), []*http.Cookie{c, {Name: "cairnbook_ui", Value: "the-old-token"}}, "198.51.100.4:1000", nil)
	}

	fa.keyErr = core.Refused(core.KeyAgentMessage)
	if rec := post(); rec.status() != http.StatusUnauthorized || !strings.Contains(rec.body.String(), msgAgentKey) {
		t.Errorf("agent key: status %d", rec.status())
	}
	fa.keyErr = core.Refused(core.KeyRefusedMessage)
	if rec := post(); rec.status() != http.StatusUnauthorized || !strings.Contains(rec.body.String(), msgKeyRefused) ||
		strings.Contains(rec.body.String(), "the-key") {
		t.Errorf("refused key: status %d", rec.status())
	}
	fa.keyErr = core.SignInRefused() // kind unauthenticated: core never answers a key with it
	if rec := post(); rec.status() != http.StatusInternalServerError {
		t.Errorf("a kind other than refused: status %d, want 500", rec.status())
	}
	fa.keyErr = errors.New("the key table is on fire")
	rec := post()
	if rec.status() != http.StatusInternalServerError || strings.Contains(rec.body.String(), "on fire") || !strings.Contains(hr.logs.String(), "on fire") {
		t.Errorf("store failure: status %d; the cause must be in the log and not on the page", rec.status())
	}
	if fa.released != 0 {
		t.Errorf("refusals and failures released %d slots, want none", fa.released)
	}
	if len(fa.reserves) != 4 || len(fa.keyCalls) != 4 {
		t.Fatalf("reserves %d, key sign-ins %d; want 4 each, the reservation first every time", len(fa.reserves), len(fa.keyCalls))
	}
	got := fa.keyCalls[0]
	if got.Key != "the-key" || got.RemoteAddr != "198.51.100.4" || got.PreviousToken != "the-old-token" {
		t.Errorf("request = %+v", got)
	}

	fa.keyErr = nil
	if rec := postKey(hr, pathSigninKey, keyForm(c, hr.opKey), []*http.Cookie{c}, "198.51.100.4:1000", nil); rec.status() != http.StatusSeeOther || fa.released != 1 {
		t.Errorf("good key: status %d, released %d; want 303 and 1", rec.status(), fa.released)
	}
}

// TestForcedSessionPostsToSigninAreSentToThePasswordChange: a browser that presents a live session
// in the forced-change state and posts either sign-in form gets the 303 to the password change
// (DESIGN §5.6.5), before the origin check, the sign-in CSRF check, the throttle and any lookup:
// no slot is reserved and no sign-in call is made, whatever the form holds.
func TestForcedSessionPostsToSigninAreSentToThePasswordChange(t *testing.T) {
	hr, fa := passwordHarness(t, false, false)
	forced, _ := hr.userSession("ana", "operator", true)
	c := signinCookie(t, hr)
	for name, tc := range map[string]struct {
		path string
		form url.Values
		hdr  map[string]string
	}{
		"the password form":                 {pathSignin, passwordForm(c), nil},
		"the key form":                      {pathSigninKey, keyForm(c, hr.opKey), nil},
		"the password form, foreign origin": {pathSignin, passwordForm(c), map[string]string{"Origin": "http://evil.example"}},
		"the key form, foreign origin":      {pathSigninKey, keyForm(c, hr.opKey), map[string]string{"Origin": "http://evil.example"}},
		"the key form, no csrf field":       {pathSigninKey, url.Values{"key": {hr.opKey}}, nil},
	} {
		rec := postKey(hr, tc.path, tc.form, []*http.Cookie{forced, c}, "198.51.100.4:1000", tc.hdr)
		if rec.status() != http.StatusSeeOther || rec.Header().Get("Location") != pathAccountPassword {
			t.Errorf("%s: status %d, location %q; want 303 to %s", name, rec.status(), rec.Header().Get("Location"), pathAccountPassword)
		}
		for _, ck := range rec.cookies() {
			t.Errorf("%s: set the cookie %s", name, ck.Name)
		}
	}
	if len(fa.calls) != 0 || len(fa.reserves) != 0 || len(fa.keyCalls) != 0 || len(hr.store.sessions) != 1 {
		t.Errorf("password calls %d, reserves %d, key calls %d, sessions %d; want none, none, none, the forced one",
			len(fa.calls), len(fa.reserves), len(fa.keyCalls), len(hr.store.sessions))
	}
}

// TestSigninPostsOfOtherBrowsersAreUnchanged: a post with no session, with a cookie that names no
// session (an ended one), and with a live session that is not forced all reach the sign-in call
// as before, on both forms.
func TestSigninPostsOfOtherBrowsersAreUnchanged(t *testing.T) {
	hr, fa := passwordHarness(t, false, false)
	live, _ := hr.userSession("bea", "operator", false)
	c := signinCookie(t, hr)
	for name, session := range map[string]*http.Cookie{
		"no session":            nil,
		"an ended session":      {Name: "cairnbook_ui", Value: "a-token-that-names-no-session"},
		"a session, not forced": live,
	} {
		cookies := []*http.Cookie{c}
		if session != nil {
			cookies = append(cookies, session)
		}
		before, beforeKeys := len(fa.calls), len(fa.keyCalls)
		if rec := postPassword(hr, passwordForm(c), cookies, "198.51.100.4:1000", nil); rec.status() != http.StatusSeeOther || rec.Header().Get("Location") != "/ui/" {
			t.Errorf("%s, password form: status %d, location %q", name, rec.status(), rec.Header().Get("Location"))
		}
		if rec := postKey(hr, pathSigninKey, keyForm(c, hr.opKey), cookies, "198.51.100.4:1000", nil); rec.status() != http.StatusSeeOther || rec.Header().Get("Location") != "/ui/" {
			t.Errorf("%s, key form: status %d, location %q", name, rec.status(), rec.Header().Get("Location"))
		}
		if len(fa.calls) != before+1 || len(fa.keyCalls) != beforeKeys+1 {
			t.Errorf("%s: password calls %d, key calls %d; want one more of each", name, len(fa.calls)-before, len(fa.keyCalls)-beforeKeys)
		}
	}
}

// TestForcedSessionPostToTheKeyOnlyFormIsSentToo: the server with no accounts, which only the
// tests build, sends a forced session's post to the one key form the same way.
func TestForcedSessionPostToTheKeyOnlyFormIsSentToo(t *testing.T) {
	hr := newHarness(t, false, false)
	forced, _ := hr.userSession("ana", "operator", true)
	before := len(hr.store.sessions)
	rec := hr.do(http.MethodPost, "/ui/signin", "key="+hr.opKey, forced, hr.signInHeaders())
	if rec.status() != http.StatusSeeOther || rec.Header().Get("Location") != pathAccountPassword || len(hr.store.sessions) != before {
		t.Errorf("status %d, location %q, sessions %d -> %d; want 303 to %s and no new session",
			rec.status(), rec.Header().Get("Location"), before, len(hr.store.sessions), pathAccountPassword)
	}
}

// TestSigninPageReusesALiveCookie: a load that carries a well-formed sign-in cookie keeps its
// value, sends it again with a new Max-Age, and puts its csrf value in both forms, so the form of
// a first tab still posts after a second tab has loaded the page (DESIGN §5.6.4). A browser with
// no cookie, or a malformed one, gets a new cookie of 32 random bytes.
func TestSigninPageReusesALiveCookie(t *testing.T) {
	hr, fa := passwordHarness(t, false, false)
	first := signinCookie(t, hr) // the first tab's page
	second := hr.do(http.MethodGet, "/ui/signin", "", first, nil)
	var again *http.Cookie
	for _, ck := range second.cookies() {
		if ck.Name == "cairnbook_signin" {
			again = ck
		}
	}
	if again == nil || again.Value != first.Value || again.MaxAge != 1800 || again.Path != "/ui/signin" || !again.HttpOnly {
		t.Fatalf("the second load's cookie = %+v, want the first value with Max-Age 1800", again)
	}
	if want := `name="csrf" value="` + signinCSRF(first.Value) + `"`; strings.Count(second.body.String(), want) != 2 {
		t.Errorf("the second page does not carry the csrf value of the first cookie in both forms")
	}

	// The first tab's form still posts, on both routes.
	if rec := postPassword(hr, passwordForm(first), []*http.Cookie{again}, "198.51.100.4:1000", nil); rec.status() != http.StatusSeeOther {
		t.Errorf("the first tab's password form after a second load: status %d, want 303", rec.status())
	}
	if rec := postKey(hr, pathSigninKey, keyForm(first, hr.opKey), []*http.Cookie{again}, "198.51.100.4:1000", nil); rec.status() != http.StatusSeeOther {
		t.Errorf("the first tab's key form after a second load: status %d, want 303", rec.status())
	}
	if len(fa.calls) != 1 || len(fa.keyCalls) != 1 {
		t.Errorf("password calls %d, key calls %d; want 1 each", len(fa.calls), len(fa.keyCalls))
	}

	// No cookie, or one of the wrong form, gets a new one.
	for name, sent := range map[string]*http.Cookie{
		"none":                  nil,
		"a short value":         {Name: "cairnbook_signin", Value: "short"},
		"a value not base64url": {Name: "cairnbook_signin", Value: strings.Repeat("+", 43)},
	} {
		var got *http.Cookie
		for _, ck := range hr.do(http.MethodGet, "/ui/signin", "", sent, nil).cookies() {
			if ck.Name == "cairnbook_signin" {
				got = ck
			}
		}
		if got == nil || !wellFormedSigninCookie(got.Value) || (sent != nil && got.Value == sent.Value) {
			t.Errorf("%s: cookie = %+v, want a new well-formed one", name, got)
		}
	}
}

// TestNewUIRefusesAccountsWithoutPasswords: Config.Accounts with no Config.Passwords would send a
// one-time password's sign-in to a page that is a 404, so the UI is not built.
func TestNewUIRefusesAccountsWithoutPasswords(t *testing.T) {
	hr := newHarness(t, false, false)
	cfg := hr.cfg
	cfg.Accounts = &fakeAccounts{}
	defer func() {
		if recover() == nil {
			t.Error("newUI built a UI with Accounts and no Passwords")
		}
	}()
	newUI(cfg)
}
