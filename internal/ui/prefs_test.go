package ui

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// prefsRequest sends one request through the UI with the session cookie and any extra cookies, and
// returns the recorded answer. hdr is added to the request.
func prefsRequest(hr *harness, method, path, body string, session *http.Cookie, extra []*http.Cookie, hdr map[string]string) *recorder {
	hr.t.Helper()
	r := hr.request(method, path, body, session, hdr)
	for _, c := range extra {
		r.AddCookie(c)
	}
	rec := newRecorder()
	hr.h.ServeHTTP(rec, r)
	return rec
}

// refreshCookie is the cb_refresh cookie a browser would send back with value.
func refreshCookie(value string) *http.Cookie {
	return &http.Cookie{Name: cookieRefresh, Value: value}
}

// bothRoles is the two keys that may use the settings page, with the role each shows.
func bothRoles(hr *harness) []struct {
	role string
	key  string
} {
	return []struct {
		role string
		key  string
	}{{"operator", hr.opKey}, {"viewer", hr.viewKey}}
}

// TestSettingsPageForBothRoles checks that an operator and a viewer both get the settings page: the
// refresh choice, a verb on the button, the nav item marked current, the csrf field of the
// session, and the help panel. With no cookie the form shows Off.
func TestSettingsPageForBothRoles(t *testing.T) {
	hr := newHarness(t, false, false)
	for _, who := range bothRoles(hr) {
		cookie := hr.signIn(who.key, nil)
		rec := hr.do(http.MethodGet, "/ui/settings", "", cookie, nil)
		if rec.status() != http.StatusOK {
			t.Fatalf("%s: status %d, want 200", who.role, rec.status())
		}
		body := rec.body.String()
		for _, want := range []string{
			`<select name="refresh">`, `>Save settings</button>`, `action="/ui/settings"`, `method="post"`,
			`href="/ui/settings" aria-current="page">Settings</a>`,
			`name="csrf" value="` + csrfFor(cookie) + `"`,
			`<details class="help" id="help">`, `kept only in this browser`,
			`<option value="off" selected>Off</option>`,
			`<option value="15">Every 15 seconds</option>`, `<option value="30">`, `<option value="60">`,
		} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: the settings page lacks %q", who.role, want)
			}
		}
		if strings.Contains(body, "Saved.") {
			t.Errorf("%s: the page says Saved. without a save", who.role)
		}
		if strings.Contains(body, "data-refresh") {
			t.Errorf("%s: the settings page carries data-refresh", who.role)
		}
	}
}

// TestSettingsPageShowsTheCookieValue checks that the form starts on the value of the cookie, and
// that the saved flag adds the confirmation.
func TestSettingsPageShowsTheCookieValue(t *testing.T) {
	hr := newHarness(t, false, false)
	cookie := hr.signIn(hr.viewKey, nil)
	for _, v := range []string{"15", "30", "60", "off"} {
		body := prefsRequest(hr, http.MethodGet, "/ui/settings", "", cookie, []*http.Cookie{refreshCookie(v)}, nil).body.String()
		if !strings.Contains(body, `<option value="`+v+`" selected>`) {
			t.Errorf("cookie %q: the form does not start on it", v)
		}
		if strings.Count(body, " selected>") != 1 {
			t.Errorf("cookie %q: more than one option is selected", v)
		}
	}
	// A bad cookie value shows Off.
	body := prefsRequest(hr, http.MethodGet, "/ui/settings", "", cookie, []*http.Cookie{refreshCookie("45")}, nil).body.String()
	if !strings.Contains(body, `<option value="off" selected>`) {
		t.Error("a bad cookie value does not show Off")
	}
	saved := hr.do(http.MethodGet, "/ui/settings?saved=1", "", cookie, nil).body.String()
	if !strings.Contains(saved, `role="status"><p>Saved.</p>`) {
		t.Error("?saved=1 does not show the confirmation")
	}
}

// TestSettingsPostSetsTheCookie checks a valid save for both roles, with and without Secure: the
// 303 to the settings page with the saved flag, and a cookie with exactly the attributes of #324.
func TestSettingsPostSetsTheCookie(t *testing.T) {
	for _, secure := range []bool{false, true} {
		hr := newHarness(t, secure, false)
		for _, who := range bothRoles(hr) {
			session := hr.signIn(who.key, nil)
			for _, v := range []string{"off", "15", "30", "60"} {
				body := url.Values{"csrf": {csrfFor(session)}, "refresh": {v}}.Encode()
				rec := hr.do(http.MethodPost, "/ui/settings", body, session, map[string]string{"Origin": hr.origin()})
				label := who.role + " " + v
				if rec.status() != http.StatusSeeOther || rec.Header().Get("Location") != "/ui/settings?saved=1" {
					t.Errorf("%s: status %d, location %q, want 303 to /ui/settings?saved=1", label, rec.status(), rec.Header().Get("Location"))
					continue
				}
				c := cookieNamed(t, rec, "cb_refresh")
				if c.Value != v || c.Path != "/ui" || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode ||
					c.MaxAge != 31536000 || c.Secure != secure {
					t.Errorf("%s (secure %v): cookie %+v, want value %q, Path /ui, HttpOnly, Lax, Max-Age 31536000, Secure %v",
						label, secure, c, v, secure)
				}
				raw := rec.Header().Get("Set-Cookie")
				for _, want := range []string{"cb_refresh=" + v, "Path=/ui", "Max-Age=31536000", "HttpOnly", "SameSite=Lax"} {
					if !strings.Contains(raw, want) {
						t.Errorf("%s: Set-Cookie %q lacks %s", label, raw, want)
					}
				}
				if strings.Contains(raw, "__Secure-") {
					t.Errorf("%s: the refresh cookie carries the session's prefix: %q", label, raw)
				}
				// Only the one cookie is set: the session cookie is neither renewed nor cleared.
				if n := len(rec.cookies()); n != 1 {
					t.Errorf("%s: %d cookies set, want 1", label, n)
				}
			}
		}
	}
}

// TestSettingsPostRefusesAValueOutsideTheSet checks that any other value is 400 with the fixed
// message, repeats nothing, and sets no cookie.
func TestSettingsPostRefusesAValueOutsideTheSet(t *testing.T) {
	hr := newHarness(t, false, false)
	session := hr.signIn(hr.viewKey, nil)
	// echoes are values with a text no page of the UI holds, so finding it in the answer means the
	// answer repeated the value.
	echoes := map[string]string{"zz-echo-probe": "zz-echo-probe", "<b>sneaky</b>": "sneaky", "15&refresh=30": ""}
	for _, v := range []string{"45", "", "0", "-15", "15 ", "OFF", "zz-echo-probe", "<b>sneaky</b>", "15&refresh=30"} {
		body := url.Values{"csrf": {csrfFor(session)}, "refresh": {v}}.Encode()
		rec := hr.do(http.MethodPost, "/ui/settings", body, session, map[string]string{"Origin": hr.origin()})
		if rec.status() != http.StatusBadRequest || !strings.Contains(rec.body.String(), msgBadRefresh) {
			t.Errorf("value %q: status %d, want 400 with the fixed message", v, rec.status())
		}
		if probe := echoes[v]; probe != "" && strings.Contains(rec.body.String(), probe) {
			t.Errorf("value %q: the answer repeats it", v)
		}
		if len(rec.cookies()) != 0 {
			t.Errorf("value %q: a refused save set a cookie", v)
		}
	}
	// No field at all is the same refusal.
	rec := hr.do(http.MethodPost, "/ui/settings", url.Values{"csrf": {csrfFor(session)}}.Encode(), session, map[string]string{"Origin": hr.origin()})
	if rec.status() != http.StatusBadRequest {
		t.Errorf("no refresh field: status %d, want 400", rec.status())
	}
}

// TestSettingsPostNeedsTheFormChecks checks that the save is behind the session, origin and csrf
// checks: a missing or wrong csrf and a foreign origin are 403 and set no cookie, and no session is
// a redirect to sign-in.
func TestSettingsPostNeedsTheFormChecks(t *testing.T) {
	hr := newHarness(t, false, false)
	for _, who := range bothRoles(hr) {
		session := hr.signIn(who.key, nil)
		same := map[string]string{"Origin": hr.origin()}
		cases := []struct {
			label, body string
			hdr         map[string]string
		}{
			{"no csrf", "refresh=30", same},
			{"empty csrf", "csrf=&refresh=30", same},
			{"another session's csrf", "csrf=" + csrfToken("another-session-token") + "&refresh=30", same},
			{"the raw token", "csrf=" + session.Value + "&refresh=30", same},
			{"bad origin", "csrf=" + csrfFor(session) + "&refresh=30", map[string]string{"Origin": "http://evil.test"}},
		}
		for _, c := range cases {
			rec := hr.do(http.MethodPost, "/ui/settings", c.body, session, c.hdr)
			if rec.status() != http.StatusForbidden {
				t.Errorf("%s, %s: status %d, want 403", who.role, c.label, rec.status())
			}
			if len(rec.cookies()) != 0 {
				t.Errorf("%s, %s: a refused save set a cookie", who.role, c.label)
			}
		}
	}
	rec := hr.do(http.MethodPost, "/ui/settings", "csrf=x&refresh=30", nil, map[string]string{"Origin": hr.origin()})
	if rec.status() != http.StatusSeeOther || rec.Header().Get("Location") != "/ui/signin" {
		t.Errorf("no session: status %d, location %q, want 303 to /ui/signin", rec.status(), rec.Header().Get("Location"))
	}
	if rec := hr.do(http.MethodGet, "/ui/settings", "", nil, nil); rec.status() != http.StatusSeeOther {
		t.Errorf("GET with no session: status %d, want a redirect", rec.status())
	}
}

// TestRefreshOfReadsOnlyTheFixedValues checks that the cookie is read as off unless it is one of
// 15, 30 and 60.
func TestRefreshOfReadsOnlyTheFixedValues(t *testing.T) {
	for _, c := range []struct{ cookie, want string }{
		{"15", "15"}, {"30", "30"}, {"60", "60"},
		{"off", ""}, {"", ""}, {"0", ""}, {"45", ""}, {"15 ", ""}, {"015", ""}, {"abc", ""}, {`15"><script>`, ""},
	} {
		r, _ := http.NewRequest(http.MethodGet, "/ui/", nil)
		r.AddCookie(&http.Cookie{Name: cookieRefresh, Value: c.cookie})
		if got := refreshOf(r); got != c.want {
			t.Errorf("cookie %q: refreshOf = %q, want %q", c.cookie, got, c.want)
		}
	}
	r, _ := http.NewRequest(http.MethodGet, "/ui/", nil)
	if got := refreshOf(r); got != "" {
		t.Errorf("no cookie: refreshOf = %q, want off", got)
	}
}

// TestDashboardCarriesDataRefreshOnlyWhenSet checks the body attribute on the dashboard: drawn for
// each interval, absent when the cookie is off, missing or bad, and the settings page and the
// projects page, which no setting reaches, never carry it. The pages over the real core are swept
// in internal/server.
func TestDashboardCarriesDataRefreshOnlyWhenSet(t *testing.T) {
	hr := newHarness(t, false, false)
	for _, who := range bothRoles(hr) {
		session := hr.signIn(who.key, nil)
		for _, v := range []string{"15", "30", "60"} {
			body := prefsRequest(hr, http.MethodGet, "/ui/", "", session, []*http.Cookie{refreshCookie(v)}, nil).body.String()
			if !strings.Contains(body, `<body class="shell" data-refresh="`+v+`">`) {
				t.Errorf("%s, cookie %s: the dashboard lacks data-refresh=%q", who.role, v, v)
			}
		}
		for _, v := range []string{"off", "45", "abc", ""} {
			body := prefsRequest(hr, http.MethodGet, "/ui/", "", session, []*http.Cookie{refreshCookie(v)}, nil).body.String()
			if strings.Contains(body, "data-refresh") {
				t.Errorf("%s, cookie %q: the dashboard carries data-refresh", who.role, v)
			}
		}
		if strings.Contains(hr.do(http.MethodGet, "/ui/", "", session, nil).body.String(), "data-refresh") {
			t.Errorf("%s: the dashboard carries data-refresh with no cookie", who.role)
		}
		for _, path := range []string{"/ui/settings", "/ui/projects", "/ui/signin"} {
			rec := prefsRequest(hr, http.MethodGet, path, "", session, []*http.Cookie{refreshCookie("30")}, nil)
			if strings.Contains(rec.body.String(), "data-refresh") {
				t.Errorf("%s, %s: the page carries data-refresh", who.role, path)
			}
		}
	}
}
