package ui

import (
	"net/http"
	"strings"
	"testing"
)

// TestNavFootSaysWhenTheSessionIsAKey: the foot of the nav names the session. A key session reads
// "Key: <name> (<scope> scope)", on every kind of key and on the pages a key session reaches, so a key's
// name is never taken for a person's; a password session keeps "<name> (<role>)", with no "Key:" in it.
// The key's owner is not shown: a session holds the owner's id, not the name, and the page makes no extra
// read for it (M6.6b item 4).
func TestNavFootSaysWhenTheSessionIsAKey(t *testing.T) {
	hr, _ := keysHarness(t) // the harness with the account page's calls, so /ui/account is there
	foot := func(body string) string {
		const open = `<span class="who-name">`
		i := strings.Index(body, open)
		if i < 0 {
			return ""
		}
		rest := body[i+len(open):]
		return rest[:strings.Index(rest, "</span>")]
	}

	keys := map[string]struct {
		id   int64
		want string
	}{
		"an operator key": {hr.opID, "Key: ops (operator scope)"},
		"a viewer key":    {hr.viewID, "Key: watch (viewer scope)"},
	}
	for name, tc := range keys {
		cookie := hr.keySession(tc.id)
		for _, path := range []string{"/ui/", "/ui/account", "/ui/account/password"} {
			rec := hr.do(http.MethodGet, path, "", cookie, nil)
			if rec.status() != http.StatusOK {
				t.Errorf("%s, %s: status %d", name, path, rec.status())
				continue
			}
			if got := foot(rec.body.String()); got != tc.want {
				t.Errorf("%s, %s: the nav foot reads %q, want %q", name, path, got, tc.want)
			}
		}
	}

	for _, tc := range []struct{ name, role, want string }{
		{"boss", "admin", "boss (admin)"}, {"ana", "operator", "ana (operator)"}, {"vic", "viewer", "vic (viewer)"},
	} {
		cookie, _ := hr.userSession(tc.name, tc.role, false)
		for _, path := range []string{"/ui/", "/ui/account", "/ui/account/password"} {
			rec := hr.do(http.MethodGet, path, "", cookie, nil)
			if rec.status() != http.StatusOK {
				t.Errorf("%s, %s: status %d", tc.name, path, rec.status())
				continue
			}
			if got := foot(rec.body.String()); got != tc.want {
				t.Errorf("%s, %s: the nav foot reads %q, want %q", tc.name, path, got, tc.want)
			}
		}
	}
}
