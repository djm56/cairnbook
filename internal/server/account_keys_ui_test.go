package server

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/auth"
	"github.com/djm56/cairnbook/internal/store"
)

// The tests here run the account page and the own-key routes of M6.6 phase C over a real listener,
// the real core and the real store: a key is made and shown once, revoked, refused across users,
// refused to a key session and to a forced-change session, and the audit events are read back.

// postAccount posts form to path from session with the same-origin header, and the session's own
// CSRF value unless form already has one.
func postAccount(t *testing.T, c *http.Client, base, path string, session *http.Cookie, form url.Values) (*http.Response, string) {
	t.Helper()
	if form.Get("csrf") == "" {
		form.Set("csrf", uiCSRFValue(session.Value))
	}
	resp, body := postForm(t, c, base+path, form, map[string]string{"Origin": base, "Cookie": session.Name + "=" + session.Value})
	return resp, string(body)
}

// makeOwnKey posts the make-key form.
func makeOwnKey(t *testing.T, c *http.Client, base string, session *http.Cookie, label, scope string) (*http.Response, string) {
	t.Helper()
	return postAccount(t, c, base, "/ui/account/keys", session, url.Values{"label": {label}, "scope": {scope}})
}

// shownKey returns the key an answer shows, or "" when it shows none. The page puts it in the one
// element with the id new-key.
func shownKey(body string) string {
	const open = `id="new-key">`
	i := strings.Index(body, open)
	if i < 0 {
		return ""
	}
	rest := body[i+len(open):]
	j := strings.Index(rest, "</code>")
	if j < 0 {
		return ""
	}
	return rest[:j]
}

// keyNamed returns the stored key named name, with ok false when there is none.
func keyNamed(t *testing.T, st *store.Store, name string) (store.APIKeyInfo, bool) {
	t.Helper()
	keys, err := store.ListAPIKeys(context.Background(), st)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range keys {
		if k.Name == name {
			return k, true
		}
	}
	return store.APIKeyInfo{}, false
}

// activeKeyRows counts the unrevoked keys in the table, with or without an owner.
func activeKeyRows(t *testing.T, st *store.Store) int {
	t.Helper()
	var n int
	if err := st.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM api_keys WHERE revoked_at IS NULL`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestOwnKeysMakeAndShowOnceOverTheRealServer: an admin, an operator and a viewer each make the keys
// the matrix allows (DESIGN §5.6.3). Each answer is 200 with the key shown once and Cache-Control
// no-store, and the key is stored only as a hash, owned by the user, of the scope asked. A scope the
// role may not make is 409 and leaves no key. An admin scope is refused from every role and no key
// of that scope exists (rule 13). A second GET of the account page does not show a key made. One
// key.create event is written for each key made, as the user, with the client address and no key in
// its detail.
func TestOwnKeysMakeAndShowOnceOverTheRealServer(t *testing.T) {
	st := openStore(t)
	const pw = "a long enough password"
	owners := map[string]int64{
		"boss": addPasswordUser(t, st, "boss", "admin", pw),
		"ana":  addPasswordUser(t, st, "ana", "operator", pw),
		"vera": addPasswordUser(t, st, "vera", "viewer", pw),
	}
	roles := map[string]string{"boss": "admin", "ana": "operator", "vera": "viewer"}
	allowed := map[string]map[string]bool{
		"admin":    {"agent": true, "operator": true, "viewer": true},
		"operator": {"agent": true, "operator": true, "viewer": true},
		"viewer":   {"viewer": true},
	}
	base := startServer(t, signInHandler(t, st, testLogger(&syncBuffer{}), Transport{}), nil)
	c := noRedirect()

	made := 0
	for user, role := range roles {
		session := signedIn(t, c, base, user, pw)
		for _, scope := range []string{"agent", "operator", "viewer"} {
			label := "k-" + scope
			resp, body := makeOwnKey(t, c, base, session, label, scope)
			name := user + "-" + label
			if !allowed[role][scope] {
				if resp.StatusCode != http.StatusConflict || shownKey(body) != "" {
					t.Errorf("%s making a %s key: status %d, want 409 and no key", role, scope, resp.StatusCode)
				}
				if _, ok := keyNamed(t, st, name); ok {
					t.Errorf("%s: a refused %s key was made", role, scope)
				}
				continue
			}
			key := shownKey(body)
			if resp.StatusCode != http.StatusOK || !strings.HasPrefix(key, auth.KeyPrefix) {
				t.Fatalf("%s making a %s key: status %d, key %q", role, scope, resp.StatusCode, key)
			}
			if resp.Header.Get("Cache-Control") != "no-store" || resp.Header.Get("Location") != "" {
				t.Errorf("%s: Cache-Control %q, Location %q; want no-store and no redirect", role, resp.Header.Get("Cache-Control"), resp.Header.Get("Location"))
			}
			made++
			found, err := store.FindActiveAPIKey(context.Background(), st, auth.HashKey(key))
			if err != nil || found.Name != name || found.OwnerID != owners[user] || found.Scope != scope {
				t.Errorf("%s %s: key by hash = %+v, %v", role, scope, found, err)
			}
			if _, again := page(t, c, base, "/ui/account", session); strings.Contains(again, key) {
				t.Errorf("%s %s: a second GET of the account page shows the key", role, scope)
			}
		}
		resp, body := makeOwnKey(t, c, base, session, "k-admin", "admin")
		if resp.StatusCode != http.StatusBadRequest || shownKey(body) != "" {
			t.Errorf("%s making an admin key: status %d, want 400 and no key", role, resp.StatusCode)
		}
		if _, ok := keyNamed(t, st, user+"-k-admin"); ok {
			t.Errorf("%s: an admin key was made", role)
		}
	}
	var adminKeys int
	if err := st.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM api_keys WHERE scope = 'admin'`).Scan(&adminKeys); err != nil || adminKeys != 0 {
		t.Errorf("keys of the admin scope = %d, %v; want none", adminKeys, err)
	}

	if n := eventRows(t, st, "key.create"); n != made {
		t.Fatalf("%d key.create events, want %d", n, made)
	}
	var actor, via, target *int64
	var addr *string
	var detail string
	if err := st.QueryRowContext(context.Background(), `SELECT actor_user_id, via_key_id, target_key_id, remote_addr, detail
		FROM account_events WHERE action = 'key.create' ORDER BY id LIMIT 1`).Scan(&actor, &via, &target, &addr, &detail); err != nil {
		t.Fatal(err)
	}
	if actor == nil || via != nil || target == nil || addr == nil || *addr == "" || strings.Contains(detail, auth.KeyPrefix) {
		t.Errorf("key.create event: actor %v, via %v, target %v, addr %v, detail %q", actor, via, target, addr, detail)
	}
}

// TestOwnKeyRevokeOverTheRealServer: a user revokes their own key (303 to the account page), which
// stops resolving and writes one key.revoke event as the user. Another user's key, an unknown id, a
// non-numeric id and a key already revoked are all the same 404, the other user's key stays live, and
// none of them writes an event. The page lists a revoked key as revoked, with no revoke button.
func TestOwnKeyRevokeOverTheRealServer(t *testing.T) {
	st := openStore(t)
	const pw = "a long enough password"
	ana := addPasswordUser(t, st, "ana", "operator", pw)
	addPasswordUser(t, st, "vera", "viewer", pw)
	base := startServer(t, signInHandler(t, st, testLogger(&syncBuffer{}), Transport{}), nil)
	c := noRedirect()
	anaSession := signedIn(t, c, base, "ana", pw)
	veraSession := signedIn(t, c, base, "vera", pw)

	_, body := makeOwnKey(t, c, base, anaSession, "ci", "agent")
	anaKey := shownKey(body)
	if _, body := makeOwnKey(t, c, base, veraSession, "watch", "viewer"); shownKey(body) == "" {
		t.Fatal("vera's key was not made")
	}
	anaRow, _ := keyNamed(t, st, "ana-ci")
	veraRow, _ := keyNamed(t, st, "vera-watch")
	revoke := func(session *http.Cookie, id string) (*http.Response, string) {
		return postAccount(t, c, base, "/ui/account/keys/"+id+"/revoke", session, url.Values{})
	}

	// The page lists the key with its revoke button, and never the key itself.
	if _, list := page(t, c, base, "/ui/account", anaSession); !strings.Contains(list, "ana-ci") ||
		!strings.Contains(list, "/ui/account/keys/"+strconv.FormatInt(anaRow.ID, 10)+"/revoke") || strings.Contains(list, anaKey) || strings.Contains(list, "vera-watch") {
		t.Error("the account page does not list ana's key with a revoke button, or it shows a key or vera's key")
	}

	// Refused: another user's key, an unknown id, a bad id. The one 404, and nothing written.
	var pages []string
	for _, id := range []string{strconv.FormatInt(veraRow.ID, 10), "9999", "abc", "0"} {
		resp, got := revoke(anaSession, id)
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("revoking %q: status %d, want 404", id, resp.StatusCode)
		}
		pages = append(pages, got)
	}
	for i, p := range pages {
		if p != pages[0] {
			t.Errorf("the 404 page for refusal %d differs from the first: it would say which ids exist", i)
		}
	}
	if k, _ := keyNamed(t, st, "vera-watch"); k.RevokedAt != nil {
		t.Fatal("another user's key was revoked")
	}
	if n := eventRows(t, st, "key.revoke"); n != 0 {
		t.Fatalf("a refused revoke wrote %d events", n)
	}

	// Own key: revoked.
	resp, _ := revoke(anaSession, strconv.FormatInt(anaRow.ID, 10))
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/ui/account" {
		t.Fatalf("revoking own key: status %d, location %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if _, err := store.FindActiveAPIKey(context.Background(), st, auth.HashKey(anaKey)); err == nil {
		t.Error("the revoked key still resolves")
	}
	var actor, target *int64
	if err := st.QueryRowContext(context.Background(), `SELECT actor_user_id, target_key_id FROM account_events WHERE action = 'key.revoke'`).Scan(&actor, &target); err != nil ||
		actor == nil || *actor != ana || target == nil || *target != anaRow.ID {
		t.Errorf("key.revoke event: actor %v, target %v, %v", actor, target, err)
	}
	if resp, _ := revoke(anaSession, strconv.FormatInt(anaRow.ID, 10)); resp.StatusCode != http.StatusNotFound {
		t.Errorf("a second revoke: status %d, want 404", resp.StatusCode)
	}
	if n := eventRows(t, st, "key.revoke"); n != 1 {
		t.Errorf("%d key.revoke events, want 1", n)
	}
	_, list := page(t, c, base, "/ui/account", anaSession)
	if !strings.Contains(list, "revoked ") || strings.Contains(list, "/ui/account/keys/"+strconv.FormatInt(anaRow.ID, 10)+"/revoke") {
		t.Error("the page does not list the key as revoked, or still has a revoke button for it")
	}
}

// TestOwnKeyRoutesRefuseAKeySessionOverTheRealServer: a key session, of an owned key as well, is
// told to sign in with a password on the GET (no form), and is 403 session_required on both POSTs,
// at the role step, with a bad csrf value as well as a good one. No key is made or revoked and no
// event is written.
func TestOwnKeyRoutesRefuseAKeySessionOverTheRealServer(t *testing.T) {
	st := openStore(t)
	owner := addPasswordUser(t, st, "boss", "admin", "a long enough password")
	key, err := auth.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	var keyID int64
	if err := st.WithTx(context.Background(), func(q store.Querier) error {
		keyID, err = store.AddAPIKey(context.Background(), q, store.APIKeyNew{Name: "boss-laptop", Hash: auth.HashKey(key), Scope: "operator",
			OwnerID: owner, CreatedAt: time.Now()})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	base := startServer(t, signInHandler(t, st, testLogger(&syncBuffer{}), Transport{}), nil)
	c := noRedirect()
	resp, _ := keySignInBody(t, c, base, key, "")
	session := uiCookie(resp, "cairnbook_ui")
	if session == nil {
		t.Fatalf("the key did not sign in: status %d", resp.StatusCode)
	}
	events := func() int {
		var n int
		if err := st.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM account_events WHERE action IN ('key.create', 'key.revoke')`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before, keys := events(), activeKeyRows(t, st)

	r, body := page(t, c, base, "/ui/account", session)
	if r.StatusCode != http.StatusOK || !strings.Contains(body, "sign in with your username and password") ||
		strings.Contains(body, `name="label"`) || strings.Contains(body, `name="csrf"`) {
		t.Errorf("a key session's GET: status %d, or the page holds a form or lacks the advice", r.StatusCode)
	}
	// One post with the session's csrf value and one with a wrong value: the role step answers both.
	for _, csrf := range []string{uiCSRFValue(session.Value), "wrong"} {
		resp, body := postAccount(t, c, base, "/ui/account/keys", session, url.Values{"label": {"x"}, "scope": {"viewer"}, "csrf": {csrf}})
		if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "This needs a signed-in password session.") || shownKey(body) != "" {
			t.Errorf("a key session making a key: status %d, want 403 session_required", resp.StatusCode)
		}
	}
	resp2, body2 := postAccount(t, c, base, "/ui/account/keys/"+strconv.FormatInt(keyID, 10)+"/revoke", session, url.Values{})
	if resp2.StatusCode != http.StatusForbidden || !strings.Contains(body2, "This needs a signed-in password session.") {
		t.Errorf("a key session revoking: status %d, want 403 session_required", resp2.StatusCode)
	}
	if events() != before || activeKeyRows(t, st) != keys {
		t.Error("a key session made or revoked a key, or wrote an event")
	}
}

// TestOwnKeyRoutesRefuseForeignOriginAndBadCSRFOverTheRealServer: on both POSTs a foreign Origin and a
// wrong or missing csrf value are 403 and change nothing.
func TestOwnKeyRoutesRefuseForeignOriginAndBadCSRFOverTheRealServer(t *testing.T) {
	st := openStore(t)
	const pw = "a long enough password"
	addPasswordUser(t, st, "ana", "operator", pw)
	base := startServer(t, signInHandler(t, st, testLogger(&syncBuffer{}), Transport{}), nil)
	c := noRedirect()
	session := signedIn(t, c, base, "ana", pw)
	_, body := makeOwnKey(t, c, base, session, "ci", "agent")
	if shownKey(body) == "" {
		t.Fatal("no key was made")
	}
	row, _ := keyNamed(t, st, "ana-ci")
	keys := activeKeyRows(t, st)
	revokePath := "/ui/account/keys/" + strconv.FormatInt(row.ID, 10) + "/revoke"
	for _, path := range []string{"/ui/account/keys", revokePath} {
		cookie := map[string]string{"Cookie": session.Name + "=" + session.Value}
		forms := map[string]struct {
			form   url.Values
			origin string
		}{
			"a foreign origin": {url.Values{"label": {"zz"}, "scope": {"viewer"}, "csrf": {uiCSRFValue(session.Value)}}, "http://evil.example"},
			"a wrong value":    {url.Values{"label": {"zz"}, "scope": {"viewer"}, "csrf": {uiCSRFValue(session.Value) + "x"}}, base},
			"no value":         {url.Values{"label": {"zz"}, "scope": {"viewer"}}, base},
		}
		for name, tc := range forms {
			cookie["Origin"] = tc.origin
			resp, _ := postForm(t, c, base+path, tc.form, cookie)
			if resp.StatusCode != http.StatusForbidden {
				t.Errorf("%s, %s: status %d, want 403", path, name, resp.StatusCode)
			}
		}
	}
	if _, ok := keyNamed(t, st, "ana-zz"); ok || activeKeyRows(t, st) != keys {
		t.Error("a refused form made or revoked a key")
	}
}

// TestRevokedOwnKeyIsRefusedAtItsNextAPICallOverTheRealServer: a user makes an own key through the
// account page, the key is accepted on an agent call, the user revokes it through the page, and the
// same call is then refused 401 with the kind unauthenticated (CONTRACT §1.2 and decision 43, DESIGN
// §5.4 and §5.6.3). The resolver keeps no cache of key validity: it reads the key table on every
// call, and its only memory is the once-a-minute last_used_at stamp, which the first call set and
// which does not hold a revoked key open. So the refusal is at the very next call, with no wait.
func TestRevokedOwnKeyIsRefusedAtItsNextAPICallOverTheRealServer(t *testing.T) {
	st := openStore(t)
	const pw = "a long enough password"
	addPasswordUser(t, st, "ana", "operator", pw)
	base := startServer(t, signInHandler(t, st, testLogger(&syncBuffer{}), Transport{}), nil)
	c := noRedirect()
	session := signedIn(t, c, base, "ana", pw)

	_, body := makeOwnKey(t, c, base, session, "ci", "agent")
	key := shownKey(body)
	if !strings.HasPrefix(key, auth.KeyPrefix) {
		t.Fatalf("no key was made: %q", key)
	}
	row, ok := keyNamed(t, st, "ana-ci")
	if !ok {
		t.Fatal("the made key is not stored")
	}

	call := func() (*http.Response, []byte) {
		return send(t, c, http.MethodPost, base+"/v1/agent/task_current", "", callHeaders(key))
	}
	if resp, got := call(); resp.StatusCode != http.StatusOK {
		t.Fatalf("before revoke: status %d: %s", resp.StatusCode, got)
	}

	resp, _ := postAccount(t, c, base, "/ui/account/keys/"+strconv.FormatInt(row.ID, 10)+"/revoke", session, url.Values{})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("revoking through the page: status %d, want 303", resp.StatusCode)
	}

	resp, got := call()
	if resp.StatusCode != http.StatusUnauthorized || !strings.Contains(string(got), `"unauthenticated"`) {
		t.Errorf("after revoke: status %d: %s; want 401 with the kind unauthenticated", resp.StatusCode, got)
	}
	if strings.Contains(string(got), key) {
		t.Error("the refusal echoes the key")
	}
}

// TestForcedSessionIsSentFromTheOwnKeyRoutesOverTheRealServer: a session in the forced-change state
// gets the 303 to the password page from the account page and from both key POSTs, and no key is made
// or revoked.
func TestForcedSessionIsSentFromTheOwnKeyRoutesOverTheRealServer(t *testing.T) {
	st := openStore(t)
	addForcedUser(t, st, "newbie")
	base := startServer(t, signInHandler(t, st, testLogger(&syncBuffer{}), Transport{}), nil)
	c := noRedirect()
	forced := uiCookie(passwordSignIn(t, c, base, false, "newbie", "ABCDE-FGHJK-MNPQR-STUVW", ""), "cairnbook_ui")
	if forced == nil {
		t.Fatal("no forced session")
	}
	if r, _ := page(t, c, base, "/ui/account", forced); r.StatusCode != http.StatusSeeOther || r.Header.Get("Location") != "/ui/account/password" {
		t.Errorf("GET /ui/account: status %d, location %q; want 303 to the password page", r.StatusCode, r.Header.Get("Location"))
	}
	for _, path := range []string{"/ui/account/keys", "/ui/account/keys/1/revoke"} {
		resp, _ := postAccount(t, c, base, path, forced, url.Values{"label": {"zz"}, "scope": {"viewer"}})
		if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/ui/account/password" {
			t.Errorf("POST %s: status %d, location %q; want 303 to the password page", path, resp.StatusCode, resp.Header.Get("Location"))
		}
	}
	if eventRows(t, st, "key.create") != 0 || eventRows(t, st, "key.revoke") != 0 || activeKeyRows(t, st) != 0 {
		t.Error("a forced session made or revoked a key")
	}
}
