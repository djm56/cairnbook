package server

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

// refreshPage sends a GET with the session cookie and, when refresh is not "", the cb_refresh
// cookie, and returns the answer's status and body.
func refreshPage(t *testing.T, target string, session *http.Cookie, refresh string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(session)
	if refresh != "" {
		req.AddCookie(&http.Cookie{Name: "cb_refresh", Value: refresh})
	}
	resp, err := noRedirect().Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", target, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(body)
}

// refreshes reports whether the page at path is one of the three that auto-refresh (#324): the
// dashboard, the tasks list and a task page.
func refreshes(path string) bool {
	return path == "/ui/" || strings.HasPrefix(path, "/ui/tasks") || strings.Contains(path, "/tasks/task-")
}

// TestDataRefreshIsOnExactlyThreePages sweeps every read page of the fixture with the refresh
// cookie set: the body carries data-refresh on the dashboard, the tasks list and a task page, and
// on no other page, for both roles and every interval. With the cookie off, bad or missing, no page
// carries it.
func TestDataRefreshIsOnExactlyThreePages(t *testing.T) {
	st := openStore(t)
	f := seedPages(t, st, plainText)
	s := startPages(t, st)
	paths := append(pagePaths(f), "/ui/settings", "/ui/search?q=acme")
	seen := 0
	for _, path := range paths {
		for who, session := range map[string]*http.Cookie{"operator": s.ops, "viewer": s.viewers} {
			for _, v := range []string{"15", "30", "60"} {
				status, body := refreshPage(t, s.base+path, session, v)
				label := path + " as " + who + ", cookie " + v
				if status != http.StatusOK {
					t.Errorf("%s: status %d, want 200", label, status)
					continue
				}
				has := strings.Contains(body, `<body class="shell" data-refresh="`+v+`">`)
				if has != refreshes(path) {
					t.Errorf("%s: data-refresh present = %v, want %v", label, has, refreshes(path))
				}
				if !refreshes(path) && strings.Contains(body, "data-refresh") {
					t.Errorf("%s: a page that does not refresh carries data-refresh", label)
				}
				if has {
					seen++
				}
			}
			for _, v := range []string{"off", "45", "abc", ""} {
				_, body := refreshPage(t, s.base+path, session, v)
				if strings.Contains(body, "data-refresh") {
					t.Errorf("%s as %s, cookie %q: the page carries data-refresh", path, who, v)
				}
			}
		}
	}
	// The sweep must have found the three kinds of page: 1 dashboard, 2 tasks lists and 2 task pages
	// in pagePaths, for two roles and three intervals.
	if want := 5 * 2 * 3; seen != want {
		t.Errorf("data-refresh was found %d times, want %d: the sweep no longer reaches the three pages", seen, want)
	}
}

// TestRefreshCookieIsSavedAndUsedOverTheServer saves the choice through the real handler as each
// role, then loads the dashboard with the cookie the answer set: the round trip of #324.
func TestRefreshCookieIsSavedAndUsedOverTheServer(t *testing.T) {
	st := openStore(t)
	seedPages(t, st, plainText)
	s := startPages(t, st)
	for who, session := range map[string]*http.Cookie{"operator": s.ops, "viewer": s.viewers} {
		form := "csrf=" + pageCSRF(t, s.base, "/ui/settings", session) + "&refresh=30"
		req, err := http.NewRequest(http.MethodPost, s.base+"/ui/settings", strings.NewReader(form))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", s.base)
		req.AddCookie(session)
		resp, err := noRedirect().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/ui/settings?saved=1" {
			t.Fatalf("%s: save status %d, location %q", who, resp.StatusCode, resp.Header.Get("Location"))
		}
		var saved *http.Cookie
		for _, c := range resp.Cookies() {
			if c.Name == "cb_refresh" {
				saved = c
			}
		}
		if saved == nil || saved.Value != "30" {
			t.Fatalf("%s: the save set no cb_refresh=30 cookie: %v", who, resp.Header["Set-Cookie"])
		}
		_, body := refreshPage(t, s.base+"/ui/", session, saved.Value)
		if !strings.Contains(body, `data-refresh="30"`) {
			t.Errorf("%s: the dashboard does not carry the saved interval", who)
		}
	}
}
