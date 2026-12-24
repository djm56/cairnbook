package server

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/auth"
	"github.com/djm56/cairnbook/internal/store"
)

// The tests here run the admin pages of M6.6 phase D over a real listener, the real core and the real
// store: only an admin reaches them, each action works and writes its audit event, and what a disable,
// a role change, a reset and a move do to sessions, keys and passwords is read back from the store and
// from the server's own refusals.

// adminPW is the password of every user the admin tests make.
const adminPW = "a long enough password"

// storeTime is the layout the store writes and reads its times in, fixed width so that text order is
// time order. The tests that write a time by hand (a hold, a trail row) use it.
const storeTime = "2006-01-02T15:04:05.000000000Z"

// adminEnv is a served server with one admin, boss, signed in.
type adminEnv struct {
	t     *testing.T
	st    *store.Store
	base  string
	c     *http.Client
	admin *http.Cookie
	logs  *syncBuffer
}

// newAdminEnv serves the production-shaped handler over a fresh store with the admin boss, who is
// signed in with the password form.
func newAdminEnv(t *testing.T) *adminEnv {
	t.Helper()
	return newAdminEnvWith(t, AddonSetup{})
}

// newAdminEnvWith is newAdminEnv for a server built with the add-ons ad: the registry (a test's own add-on)
// and whether CAIRNBOOK_ADDONS=off holds them off.
func newAdminEnvWith(t *testing.T, ad AddonSetup) *adminEnv {
	t.Helper()
	st := openStore(t)
	addPasswordUser(t, st, "boss", "admin", adminPW)
	return newAdminEnvOver(t, st, ad)
}

// newAdminEnvOver serves the handler over st, which already holds the admin boss, with the add-ons ad.
func newAdminEnvOver(t *testing.T, st *store.Store, ad AddonSetup) *adminEnv {
	t.Helper()
	logs := &syncBuffer{}
	base := startServer(t, signInHandlerWith(t, st, testLogger(logs), Transport{}, ad), nil)
	c := noRedirect()
	return &adminEnv{t: t, st: st, base: base, c: c, admin: signedIn(t, c, base, "boss", adminPW), logs: logs}
}

// user makes a password user and returns its id.
func (e *adminEnv) user(name, role string) int64 {
	e.t.Helper()
	return addPasswordUser(e.t, e.st, name, role, adminPW)
}

// stored returns the stored row of the user named name.
func (e *adminEnv) stored(name string) store.UserInfo {
	e.t.Helper()
	u, err := store.GetUserByName(context.Background(), e.st, name)
	if err != nil {
		e.t.Fatal(err)
	}
	return u
}

// key makes an active key of scope owned by owner, straight in the store, and returns it and its id.
func (e *adminEnv) key(owner int64, name, scope string) (string, int64) {
	e.t.Helper()
	key, err := auth.NewKey()
	if err != nil {
		e.t.Fatal(err)
	}
	var id int64
	if err := e.st.WithTx(context.Background(), func(q store.Querier) error {
		id, err = store.AddAPIKey(context.Background(), q, store.APIKeyNew{Name: name, Hash: auth.HashKey(key), Scope: scope,
			OwnerID: owner, CreatedAt: time.Now().UTC()})
		return err
	}); err != nil {
		e.t.Fatal(err)
	}
	return key, id
}

// keyWorks reports whether key is accepted now: an agent key by an agent call, any other key by the UI's
// key sign-in (an agent key cannot sign in to the UI).
func (e *adminEnv) keyWorks(key string, scope string) bool {
	e.t.Helper()
	if scope == "agent" {
		resp, _ := send(e.t, e.c, http.MethodPost, e.base+"/v1/agent/task_current", "", callHeaders(key))
		return resp.StatusCode == http.StatusOK
	}
	resp, _ := keySignInBody(e.t, e.c, e.base, key, "")
	return resp.StatusCode == http.StatusSeeOther && uiCookie(resp, "cairnbook_ui") != nil
}

// keySession signs key in at the key route and returns the UI session, or fails the test.
func (e *adminEnv) keySession(key string) *http.Cookie {
	e.t.Helper()
	resp, _ := keySignInBody(e.t, e.c, e.base, key, "")
	c := uiCookie(resp, "cairnbook_ui")
	if resp.StatusCode != http.StatusSeeOther || c == nil {
		e.t.Fatalf("the key did not sign in: status %d", resp.StatusCode)
	}
	return c
}

// post posts form to path as session (the admin when nil), with that session's csrf value.
func (e *adminEnv) post(session *http.Cookie, path string, form url.Values) (*http.Response, string) {
	e.t.Helper()
	if session == nil {
		session = e.admin
	}
	return postAccount(e.t, e.c, e.base, path, session, form)
}

// get fetches path as session (the admin when nil).
func (e *adminEnv) get(session *http.Cookie, path string) (*http.Response, string) {
	e.t.Helper()
	if session == nil {
		session = e.admin
	}
	return page(e.t, e.c, e.base, path, session)
}

// adminEvents counts the events the admin pages write, of every action they write.
func (e *adminEnv) adminEvents() int {
	e.t.Helper()
	var n int
	if err := e.st.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM account_events WHERE action IN
		('user.create','user.role_set','user.disable','user.enable','user.password_reset','key.revoke_other','key.reassign',
		 'text.redact','project.archive','project.unarchive','addon.enable','addon.disable','addon.settings')`).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// userCount counts the users.
func (e *adminEnv) userCount() int {
	e.t.Helper()
	us, err := store.ListUsers(context.Background(), e.st)
	if err != nil {
		e.t.Fatal(err)
	}
	return len(us)
}

// signedOut reports whether session no longer reaches the dashboard: the 303 to sign-in.
func (e *adminEnv) signedOut(session *http.Cookie) bool {
	e.t.Helper()
	resp, _ := e.get(session, "/ui/")
	return resp.StatusCode == http.StatusSeeOther && resp.Header.Get("Location") == "/ui/signin"
}

// shownPassword returns the one-time password an answer shows, or "".
func shownPassword(body string) string {
	const open = `id="one-time-password">`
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

// idPath is path with its {id} part filled in.
func idPath(pattern string, id int64) string {
	pattern = strings.Replace(pattern, "{id}", strconv.FormatInt(id, 10), 1)
	pattern = strings.Replace(pattern, "{project}", "demo", 1)
	return strings.Replace(pattern, "{key}", "demo-addon", 1)
}

// adminRoute is one /ui/admin entry of the UI's route table.
type adminRoute struct{ method, pattern string }

// uiAdminRoutes returns every /ui/admin route of the UI's real route table, method and path pattern.
// The table (routes in internal/ui/ui.go) is unexported and no production seam exposes it to this
// package, so the test reads its source: each `route{http.MethodX, pathAdminY, ...}` line, with the
// pathAdminY constant resolved from internal/ui/admin.go. It fails when it finds none or when a
// route names a constant it cannot resolve, so a change in the table's shape cannot make the walk
// quietly empty. The UI's own TestEveryAdminRouteIsForAnAdminSessionOnly pins the count at 24.
func uiAdminRoutes(t *testing.T) []adminRoute {
	t.Helper()
	consts := map[string]string{}
	src, err := os.ReadFile(filepath.Join("..", "ui", "admin.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range regexp.MustCompile(`(?m)^\s*(pathAdmin\w+)\s*=\s*"([^"]+)"`).FindAllStringSubmatch(string(src), -1) {
		consts[m[1]] = m[2]
	}
	table, err := os.ReadFile(filepath.Join("..", "ui", "ui.go"))
	if err != nil {
		t.Fatal(err)
	}
	var out []adminRoute
	for _, m := range regexp.MustCompile(`route\{http\.Method(Get|Post), (pathAdmin\w+),`).FindAllStringSubmatch(string(table), -1) {
		pattern, ok := consts[m[2]]
		if !ok {
			t.Fatalf("the route table names %s, which internal/ui/admin.go does not define", m[2])
		}
		out = append(out, adminRoute{strings.ToUpper(m[1]), pattern})
	}
	if len(out) != 24 {
		t.Fatalf("read %d /ui/admin routes from the UI's route table, want 24: a route was added or removed, or the table changed shape", len(out))
	}
	return out
}

// TestAdminRoutesAreForAnAdminSessionOverTheRealServer: over the real core and store, every /ui/admin
// route is the 303 to sign-in with no session and with an Authorization header, 403 session_required for
// a key session (an admin owner's key included, with a valid csrf value), 403 admin_only for an operator's
// and a viewer's password session, and answered for an admin. The refused posts change nothing: no event
// is written and no user is made.
func TestAdminRoutesAreForAnAdminSessionOverTheRealServer(t *testing.T) {
	e := newAdminEnv(t)
	boss := e.stored("boss").ID
	ana := e.user("ana", "operator")
	e.user("vera", "viewer")
	_, anaKeyID := e.key(ana, "ana-laptop", "operator")
	opKey, _ := e.key(boss, "boss-op", "operator")
	viewKey, _ := e.key(boss, "boss-view", "viewer")

	sessions := map[string]*http.Cookie{
		"operator key (admin owner)": e.keySession(opKey), "viewer key (admin owner)": e.keySession(viewKey),
	}
	passwords := map[string]*http.Cookie{"operator": signedIn(t, e.c, e.base, "ana", adminPW), "viewer": signedIn(t, e.c, e.base, "vera", adminPW)}

	// The targets come from the UI's real route table (read from its source, see uiAdminRoutes), so a
	// new /ui/admin route is walked here without anyone adding it by hand.
	type target struct{ method, path string }
	var all []target
	for _, r := range uiAdminRoutes(t) {
		id := ana
		if strings.Contains(r.pattern, "/keys/") {
			id = anaKeyID
		}
		all = append(all, target{r.method, idPath(r.pattern, id)})
	}
	form := url.Values{"username": {"mallory"}, "role": {"admin"}, "confirm": {"yes"}, "owner": {strconv.FormatInt(boss, 10)}}
	users, events := e.userCount(), e.adminEvents()

	try := func(tg target, session *http.Cookie, hdr map[string]string) (*http.Response, string) {
		if tg.method == http.MethodGet {
			if session == nil {
				resp, body := send(t, e.c, http.MethodGet, e.base+tg.path, "", hdr)
				return resp, string(body)
			}
			return e.get(session, tg.path)
		}
		if session == nil {
			resp, body := postForm(t, e.c, e.base+tg.path, form, map[string]string{"Origin": e.base})
			return resp, string(body)
		}
		return e.post(session, tg.path, cloneValues(form))
	}
	for _, tg := range all {
		label := tg.method + " " + tg.path
		if resp, _ := try(tg, nil, nil); resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/ui/signin" {
			t.Errorf("%s with no session: status %d, location %q; want 303 to sign-in", label, resp.StatusCode, resp.Header.Get("Location"))
		}
		if tg.method == http.MethodGet {
			if resp, _ := try(tg, nil, map[string]string{"Authorization": "Bearer " + opKey}); resp.StatusCode != http.StatusSeeOther {
				t.Errorf("%s with an Authorization header: status %d, want 303 (no session)", label, resp.StatusCode)
			}
		} else {
			hdr := map[string]string{"Origin": e.base, "Authorization": "Bearer " + opKey}
			if resp, _ := postForm(t, e.c, e.base+tg.path, form, hdr); resp.StatusCode != http.StatusSeeOther {
				t.Errorf("%s with an Authorization header: status %d, want 303 (no session)", label, resp.StatusCode)
			}
		}
		for name, s := range sessions {
			if resp, body := try(tg, s, nil); resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "This needs a signed-in password session.") {
				t.Errorf("%s, %s: status %d, want 403 session_required", label, name, resp.StatusCode)
			}
		}
		for name, s := range passwords {
			if resp, body := try(tg, s, nil); resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "This needs an admin.") {
				t.Errorf("%s, %s session: status %d, want 403 admin_only", label, name, resp.StatusCode)
			}
		}
	}
	if e.userCount() != users || e.adminEvents() != events {
		t.Error("a refused request made a user or wrote an event")
	}
	if k, _ := keyNamed(t, e.st, "ana-laptop"); k.RevokedAt != nil || k.OwnerID != ana {
		t.Error("a refused request changed ana's key")
	}

	for _, tg := range all {
		if tg.method != http.MethodGet {
			continue
		}
		if resp, _ := try(tg, e.admin, nil); resp.StatusCode != http.StatusOK {
			t.Errorf("GET %s as an admin: status %d, want 200", tg.path, resp.StatusCode)
		}
	}
}

// cloneValues returns a copy of v, since the helpers add the csrf value to the form they are given.
func cloneValues(v url.Values) url.Values {
	out := url.Values{}
	for k, vs := range v {
		out[k] = append([]string(nil), vs...)
	}
	return out
}

// TestAdminActionsWriteTheirEventsOverTheRealServer: each action works through its form and writes its
// event as the admin, with the client address and the right target: make a user (the password is shown
// once and is in no event detail or log), change a role, disable, enable, reset, revoke any key and move
// a key. The audit trail page then lists them, newest first.
func TestAdminActionsWriteTheirEventsOverTheRealServer(t *testing.T) {
	e := newAdminEnv(t)
	boss := e.stored("boss").ID
	ana := e.user("ana", "operator")
	_, k1 := e.key(ana, "ana-a", "operator")
	_, k2 := e.key(ana, "ana-b", "operator")
	otto := e.user("otto", "operator")

	resp, body := e.post(nil, "/ui/admin/users", url.Values{"username": {"newbie"}, "role": {"viewer"}})
	otp := shownPassword(body)
	if resp.StatusCode != http.StatusOK || len(otp) != 23 || resp.Header.Get("Cache-Control") != "no-store" || resp.Header.Get("Location") != "" {
		t.Fatalf("make a user: status %d, password %q, Cache-Control %q", resp.StatusCode, otp, resp.Header.Get("Cache-Control"))
	}
	newbie := e.stored("newbie")
	if newbie.Role != "viewer" || !newbie.MustChange || newbie.CreatedBy != boss {
		t.Errorf("the new user = %+v", newbie)
	}

	steps := []struct {
		action, path string
		form         url.Values
		status       int
		target       int64
		key          int64
	}{
		{"user.role_set", idPath("/ui/admin/users/{id}/role", newbie.ID), url.Values{"role": {"operator"}}, http.StatusSeeOther, newbie.ID, 0},
		{"user.disable", idPath("/ui/admin/users/{id}/disable", newbie.ID), url.Values{"confirm": {"yes"}}, http.StatusSeeOther, newbie.ID, 0},
		{"user.enable", idPath("/ui/admin/users/{id}/enable", newbie.ID), url.Values{"confirm": {"yes"}}, http.StatusSeeOther, newbie.ID, 0},
		{"user.password_reset", idPath("/ui/admin/users/{id}/reset", ana), url.Values{"confirm": {"yes"}}, http.StatusOK, ana, 0},
		{"key.revoke_other", idPath("/ui/admin/keys/{id}/revoke", k1), url.Values{}, http.StatusSeeOther, ana, k1},
		{"key.reassign", idPath("/ui/admin/keys/{id}/reassign", k2), url.Values{"owner": {strconv.FormatInt(otto, 10)}}, http.StatusSeeOther, otto, k2},
	}
	for _, s := range steps {
		resp, _ := e.post(nil, s.path, s.form)
		if resp.StatusCode != s.status {
			t.Fatalf("%s: status %d, want %d", s.action, resp.StatusCode, s.status)
		}
		var actor, target, key *int64
		var addr *string
		var detail string
		if err := e.st.QueryRowContext(context.Background(), `SELECT actor_user_id, target_user_id, target_key_id, remote_addr, detail
			FROM account_events WHERE action = ? ORDER BY id DESC LIMIT 1`, s.action).Scan(&actor, &target, &key, &addr, &detail); err != nil {
			t.Fatalf("%s: no event: %v", s.action, err)
		}
		if actor == nil || *actor != boss || target == nil || *target != s.target || addr == nil || *addr == "" {
			t.Errorf("%s event: actor %v, target %v, addr %v", s.action, actor, target, addr)
		}
		if (s.key == 0) != (key == nil) || (key != nil && *key != s.key) {
			t.Errorf("%s event: target key %v, want %d", s.action, key, s.key)
		}
		if strings.Contains(detail, otp) || strings.Contains(detail, auth.KeyPrefix) {
			t.Errorf("%s event detail holds a password or a key: %s", s.action, detail)
		}
	}
	if n := eventRows(t, e.st, "user.create"); n != 1 {
		t.Errorf("%d user.create events, want 1", n)
	}
	if k, _ := keyNamed(t, e.st, "ana-a"); k.RevokedAt == nil {
		t.Error("the revoked key is not revoked")
	}
	if k, _ := keyNamed(t, e.st, "ana-b"); k.OwnerID != otto {
		t.Errorf("the moved key's owner = %d, want %d", k.OwnerID, otto)
	}

	_, trail := e.get(nil, "/ui/admin/events")
	last := -1
	for _, a := range []string{"key.reassign", "key.revoke_other", "user.password_reset", "user.enable", "user.disable", "user.role_set", "user.create"} {
		i := strings.Index(trail, a)
		if i < 0 || i < last {
			t.Errorf("the trail lacks %s, or it is not newest first", a)
		}
		last = i
	}
	if strings.Contains(trail, otp) || strings.Contains(e.logs.String(), otp) {
		t.Error("the one-time password is on the trail or in the log")
	}
}

// TestOneTimePasswordIsShownOnceOverTheRealServer: the password of a make and of a reset is on the answer
// to the POST and on no page after it, the user, list and trail pages included.
func TestOneTimePasswordIsShownOnceOverTheRealServer(t *testing.T) {
	e := newAdminEnv(t)
	ana := e.user("ana", "operator")
	_, made := e.post(nil, "/ui/admin/users", url.Values{"username": {"newbie"}, "role": {"viewer"}})
	_, reset := e.post(nil, idPath("/ui/admin/users/{id}/reset", ana), url.Values{"confirm": {"yes"}})
	for name, body := range map[string]string{"make": made, "reset": reset} {
		otp := shownPassword(body)
		if otp == "" || !strings.Contains(body, "shown this once") {
			t.Fatalf("%s: the answer does not show the password once", name)
		}
		for _, path := range []string{"/ui/admin/users", "/ui/admin/users/new", idPath("/ui/admin/users/{id}", ana), "/ui/admin/keys", "/ui/admin/events", "/ui/account"} {
			if _, got := e.get(nil, path); strings.Contains(got, otp) {
				t.Errorf("%s: GET %s shows the password", name, path)
			}
		}
		if strings.Contains(e.logs.String(), otp) {
			t.Errorf("%s: the log holds the password", name)
		}
	}
}

// TestDisabledUsersSessionsAndKeysStopOverTheRealServer: after an admin disables a user, the user's session
// is refused at its next request, their keys no longer work (an agent call and a key sign-in alike), and
// they cannot sign in with their password. The disable revoked the keys and the account is disabled.
func TestDisabledUsersSessionsAndKeysStopOverTheRealServer(t *testing.T) {
	e := newAdminEnv(t)
	ana := e.user("ana", "operator")
	session := signedIn(t, e.c, e.base, "ana", adminPW)
	agent, _ := e.key(ana, "ana-agent", "agent")
	op, _ := e.key(ana, "ana-op", "operator")
	if !e.keyWorks(agent, "agent") || !e.keyWorks(op, "operator") {
		t.Fatal("the keys did not work before the disable")
	}
	if resp, _ := e.get(session, "/ui/"); resp.StatusCode != http.StatusOK {
		t.Fatalf("the session did not work before the disable: status %d", resp.StatusCode)
	}

	if resp, _ := e.post(nil, idPath("/ui/admin/users/{id}/disable", ana), url.Values{"confirm": {"yes"}}); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("disable: status %d", resp.StatusCode)
	}
	if !e.signedOut(session) {
		t.Error("the disabled user's session still works")
	}
	if e.keyWorks(agent, "agent") || e.keyWorks(op, "operator") {
		t.Error("a key of the disabled user still works")
	}
	if resp := passwordSignIn(t, e.c, e.base, false, "ana", adminPW, ""); uiCookie(resp, "cairnbook_ui") != nil {
		t.Error("the disabled user signed in with their password")
	}
	if u := e.stored("ana"); u.DisabledAt == nil {
		t.Error("the user is not disabled in the store")
	}
	for _, name := range []string{"ana-agent", "ana-op"} {
		if k, _ := keyNamed(t, e.st, name); k.RevokedAt == nil {
			t.Errorf("key %s is not revoked", name)
		}
	}

	// Enabling restores nothing: the keys stay revoked and the user signs in again.
	if resp, _ := e.post(nil, idPath("/ui/admin/users/{id}/enable", ana), url.Values{"confirm": {"yes"}}); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("enable: status %d", resp.StatusCode)
	}
	if e.keyWorks(agent, "agent") {
		t.Error("enabling the user restored a key")
	}
	if resp := passwordSignIn(t, e.c, e.base, false, "ana", adminPW, ""); uiCookie(resp, "cairnbook_ui") == nil {
		t.Error("the enabled user cannot sign in")
	}
}

// TestRoleChangeOverTheRealServer: a demotion from operator to viewer ends the user's sessions, refuses the
// keys the viewer row of the creation matrix does not allow (the agent and operator keys) at the next call,
// and leaves the viewer key working. A role that is none of the three, and the role the user already has, are
// refused and change nothing.
func TestRoleChangeOverTheRealServer(t *testing.T) {
	e := newAdminEnv(t)
	ana := e.user("ana", "operator")
	session := signedIn(t, e.c, e.base, "ana", adminPW)
	agent, _ := e.key(ana, "ana-agent", "agent")
	op, _ := e.key(ana, "ana-op", "operator")
	view, _ := e.key(ana, "ana-view", "viewer")
	path := idPath("/ui/admin/users/{id}/role", ana)

	for name, tc := range map[string]struct {
		role   string
		status int
	}{"an unknown role": {"root", http.StatusBadRequest}, "the same role": {"operator", http.StatusConflict}} {
		if resp, _ := e.post(nil, path, url.Values{"role": {tc.role}}); resp.StatusCode != tc.status {
			t.Errorf("%s: status %d, want %d", name, resp.StatusCode, tc.status)
		}
	}
	if e.adminEvents() != 0 || e.stored("ana").Role != "operator" {
		t.Fatal("a refused role change wrote an event or changed the role")
	}

	if resp, _ := e.post(nil, path, url.Values{"role": {"viewer"}}); resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != idPath("/ui/admin/users/{id}", ana)+"?done=role" {
		t.Fatalf("demote: status %d, location %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if e.stored("ana").Role != "viewer" {
		t.Error("the role was not changed")
	}
	if !e.signedOut(session) {
		t.Error("the user's session survived the role change")
	}
	if e.keyWorks(agent, "agent") || e.keyWorks(op, "operator") {
		t.Error("a key the new role does not allow still works")
	}
	if !e.keyWorks(view, "viewer") {
		t.Error("a key the new role allows stopped working")
	}
	var detail string
	if err := e.st.QueryRowContext(context.Background(), `SELECT detail FROM account_events WHERE action = 'user.role_set'`).Scan(&detail); err != nil ||
		!strings.Contains(detail, `"keys_revoked":2`) || !strings.Contains(detail, `"new":"viewer"`) {
		t.Errorf("user.role_set detail = %q, %v", detail, err)
	}
}

// TestResetPasswordOverTheRealServer: a reset password signs the user in once, in the forced-change state
// that reaches only the password page; the same value is refused at a second sign-in; after the user sets a
// new password the one-time one is refused and the new one works. The reset ended the user's other sessions,
// lifted a hold, kept the keys, and the reset page says what it did.
func TestResetPasswordOverTheRealServer(t *testing.T) {
	e := newAdminEnv(t)
	ana := e.user("ana", "operator")
	old := signedIn(t, e.c, e.base, "ana", adminPW)
	key, _ := e.key(ana, "ana-op", "operator")
	held := time.Now().UTC().Format(storeTime)
	if _, err := e.st.ExecContext(context.Background(), `UPDATE users SET held_at = ?, run_failed_count = 100 WHERE id = ?`, held, ana); err != nil {
		t.Fatal(err)
	}
	if e.stored("ana").HeldAt == nil {
		t.Fatal("the hold was not set")
	}

	resp, body := e.post(nil, idPath("/ui/admin/users/{id}/reset", ana), url.Values{"confirm": {"yes"}})
	otp := shownPassword(body)
	if resp.StatusCode != http.StatusOK || otp == "" || !strings.Contains(body, "lifted the hold") {
		t.Fatalf("reset: status %d, password %q, or the page does not say the hold was lifted", resp.StatusCode, otp)
	}
	u := e.stored("ana")
	if u.HeldAt != nil || !u.MustChange || u.RunFailedCount != 0 {
		t.Errorf("after the reset: held %v, must_change %v, run_failed_count %d", u.HeldAt, u.MustChange, u.RunFailedCount)
	}
	if !e.signedOut(old) {
		t.Error("the reset did not end the user's session")
	}
	if !e.keyWorks(key, "operator") {
		t.Error("the reset revoked a key")
	}
	if resp := passwordSignIn(t, e.c, e.base, false, "ana", adminPW, ""); uiCookie(resp, "cairnbook_ui") != nil {
		t.Error("the old password still signs in after the reset")
	}

	forced := uiCookie(passwordSignIn(t, e.c, e.base, false, "ana", otp, ""), "cairnbook_ui")
	if forced == nil {
		t.Fatal("the one-time password did not sign in")
	}
	if r, _ := e.get(forced, "/ui/"); r.StatusCode != http.StatusSeeOther || r.Header.Get("Location") != "/ui/account/password" {
		t.Errorf("the forced session reached the dashboard: status %d, location %q", r.StatusCode, r.Header.Get("Location"))
	}
	if again := uiCookie(passwordSignIn(t, e.c, e.base, false, "ana", otp, ""), "cairnbook_ui"); again != nil {
		t.Error("the one-time password signed in twice")
	}
	const fresh = "a brand new long password"
	if r, _ := changePassword(t, e.c, e.base, forced, url.Values{"new": {fresh}, "confirm": {fresh}}); r.StatusCode != http.StatusSeeOther {
		t.Fatalf("the forced change: status %d", r.StatusCode)
	}
	if uiCookie(passwordSignIn(t, e.c, e.base, false, "ana", otp, ""), "cairnbook_ui") != nil {
		t.Error("the one-time password signs in after the new password was set")
	}
	if uiCookie(passwordSignIn(t, e.c, e.base, false, "ana", fresh, ""), "cairnbook_ui") == nil {
		t.Error("the new password does not sign in")
	}
}

// TestAdminCannotResetOwnPasswordOverTheRealServer: an admin's own reset is 409 with a clear message, shows no
// password and writes no event, and the admin's password is unchanged. The own page offers no reset form.
func TestAdminCannotResetOwnPasswordOverTheRealServer(t *testing.T) {
	e := newAdminEnv(t)
	boss := e.stored("boss")
	resp, body := e.post(nil, idPath("/ui/admin/users/{id}/reset", boss.ID), url.Values{})
	if resp.StatusCode != http.StatusConflict || !strings.Contains(body, "cannot make a one-time password for yourself") || shownPassword(body) != "" {
		t.Errorf("a self reset: status %d, or the message is missing or a password is shown", resp.StatusCode)
	}
	if eventRows(t, e.st, "user.password_reset") != 0 || e.stored("boss").PasswordHash != boss.PasswordHash {
		t.Error("a self reset wrote an event or changed the password")
	}
	if _, own := e.get(nil, idPath("/ui/admin/users/{id}", boss.ID)); strings.Contains(own, "/reset") {
		t.Error("the admin's own page offers a reset form")
	}
}

// TestResetWithoutConfirmIsRefusedOverTheRealServer: a reset posted without confirm=yes (no field, or
// confirm=no) is 400 with the confirm message, shows no password, writes no event and leaves the stored
// password and the user's session as they were. With the box it works (TestResetPasswordOverTheRealServer).
func TestResetWithoutConfirmIsRefusedOverTheRealServer(t *testing.T) {
	e := newAdminEnv(t)
	ana := e.user("ana", "operator")
	session := signedIn(t, e.c, e.base, "ana", adminPW)
	before := e.stored("ana")
	for _, form := range []url.Values{{}, {"confirm": {"no"}}} {
		resp, body := e.post(nil, idPath("/ui/admin/users/{id}/reset", ana), form)
		if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "Tick the box to confirm") || shownPassword(body) != "" {
			t.Errorf("a reset with %v: status %d, or no confirm message, or a password is shown", form, resp.StatusCode)
		}
	}
	if eventRows(t, e.st, "user.password_reset") != 0 {
		t.Error("an unconfirmed reset wrote an event")
	}
	if after := e.stored("ana"); after.PasswordHash != before.PasswordHash || after.MustChange != before.MustChange {
		t.Error("an unconfirmed reset changed the user's password")
	}
	if e.signedOut(session) {
		t.Error("an unconfirmed reset ended the user's session")
	}
}

// TestLastEnabledAdminOverTheRealServer: the last enabled admin cannot be disabled or demoted from the page,
// each a 409 with core's message that changes nothing. With a second admin, the first can be demoted (their
// session ends) and the second is then the last.
func TestLastEnabledAdminOverTheRealServer(t *testing.T) {
	e := newAdminEnv(t)
	boss := e.stored("boss").ID
	disable, role := idPath("/ui/admin/users/{id}/disable", boss), idPath("/ui/admin/users/{id}/role", boss)

	resp, body := e.post(nil, disable, url.Values{"confirm": {"yes"}})
	if resp.StatusCode != http.StatusConflict || !strings.Contains(body, "last enabled admin") {
		t.Errorf("disabling the last admin: status %d", resp.StatusCode)
	}
	resp, body = e.post(nil, role, url.Values{"role": {"operator"}})
	if resp.StatusCode != http.StatusConflict || !strings.Contains(body, "last enabled admin") {
		t.Errorf("demoting the last admin: status %d", resp.StatusCode)
	}
	if u := e.stored("boss"); u.Role != "admin" || u.DisabledAt != nil || e.adminEvents() != 0 {
		t.Fatal("a refused change changed the admin or wrote an event")
	}

	second := e.user("boss2", "admin")
	if resp, _ := e.post(nil, role, url.Values{"role": {"operator"}}); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("demoting one of two admins: status %d, want 303", resp.StatusCode)
	}
	if !e.signedOut(e.admin) {
		t.Error("the demoted admin's session survived")
	}
	other := signedIn(t, e.c, e.base, "boss2", adminPW)
	resp, body = e.post(other, idPath("/ui/admin/users/{id}/disable", second), url.Values{"confirm": {"yes"}})
	if resp.StatusCode != http.StatusConflict || !strings.Contains(body, "last enabled admin") {
		t.Errorf("disabling the new last admin: status %d", resp.StatusCode)
	}
}

// TestReassignOverTheRealServerRespectsTheMatrix: a move respects the creation matrix (a viewer cannot be given an operator key:
// 409, and the key stays with its owner), a good move changes the owner, ends the key's open web sessions and
// writes key.reassign, and the key's value still signs in afterwards, as the page warns it will. The keys page
// offers only the users the server accepts as new owners (enabled, not the owner, a role that may own the key's
// scope) and carries the warning before and after the move.
func TestReassignOverTheRealServerRespectsTheMatrix(t *testing.T) {
	e := newAdminEnv(t)
	ana := e.user("ana", "operator")
	vera := e.user("vera", "viewer")
	otto := e.user("otto", "operator")
	gone := e.user("gone", "operator")
	if resp, _ := e.post(nil, idPath("/ui/admin/users/{id}/disable", gone), url.Values{"confirm": {"yes"}}); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("disable: status %d", resp.StatusCode)
	}
	key, id := e.key(ana, "ana-ci", "operator")
	ks := e.keySession(key)
	path := idPath("/ui/admin/keys/{id}/reassign", id)

	_, keysPage := e.get(nil, "/ui/admin/keys")
	if !strings.Contains(keysPage, "does not change its value") || !strings.Contains(keysPage, "make a new one") {
		t.Error("the keys page does not carry the warning about a move")
	}
	sel := keysPage[strings.Index(keysPage, `id="owner-`+strconv.FormatInt(id, 10)+`"`):]
	sel = sel[:strings.Index(sel, "</select>")]
	// The menu offers the users the server would take: not the disabled user, not the key's own owner, and not
	// the viewer, whose role may not own an operator key (the move below that the server refuses with 409).
	if !strings.Contains(sel, `value="`+strconv.FormatInt(otto, 10)+`"`) ||
		strings.Contains(sel, `value="`+strconv.FormatInt(vera, 10)+`"`) ||
		strings.Contains(sel, `value="`+strconv.FormatInt(gone, 10)+`"`) || strings.Contains(sel, `value="`+strconv.FormatInt(ana, 10)+`"`) {
		t.Errorf("the owner choices are not the users the server accepts for an operator key: %s", sel)
	}

	// A form posted by hand, with an owner the menu does not offer, is still refused by core.
	resp, body := e.post(nil, path, url.Values{"owner": {strconv.FormatInt(vera, 10)}})
	if resp.StatusCode != http.StatusConflict || !strings.Contains(body, "may not have a key of that scope") {
		t.Errorf("a move to a viewer: status %d", resp.StatusCode)
	}
	if k, _ := keyNamed(t, e.st, "ana-ci"); k.OwnerID != ana || eventRows(t, e.st, "key.reassign") != 0 {
		t.Fatal("a refused move changed the owner or wrote an event")
	}
	if r, _ := e.get(ks, "/ui/"); r.StatusCode != http.StatusOK {
		t.Fatal("a refused move ended the key's session")
	}

	resp, _ = e.post(nil, path, url.Values{"owner": {strconv.FormatInt(otto, 10)}})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/ui/admin/keys?done=moved" {
		t.Fatalf("a move to an operator: status %d, location %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if k, _ := keyNamed(t, e.st, "ana-ci"); k.OwnerID != otto {
		t.Errorf("the owner = %d, want %d", k.OwnerID, otto)
	}
	if !e.signedOut(ks) {
		t.Error("the key's web session survived the move")
	}
	if !e.keyWorks(key, "operator") {
		t.Error("the key stopped working at the move: it does not, until it is revoked")
	}
	if eventRows(t, e.st, "key.reassign") != 1 {
		t.Error("the move wrote no key.reassign event")
	}
	if _, after := e.get(nil, "/ui/admin/keys?done=moved"); !strings.Contains(after, "Its value did not change") {
		t.Error("the page after a move does not say the key's value did not change")
	}
}

// TestAdminFormsRefuseForeignOriginAndBadCSRFOverTheRealServer: on all seven admin forms, a foreign Origin and a
// missing or wrong csrf value are 403 and change nothing: no user is made, no event written, no key moved.
func TestAdminFormsRefuseForeignOriginAndBadCSRFOverTheRealServer(t *testing.T) {
	e := newAdminEnv(t)
	ana := e.user("ana", "operator")
	otto := e.user("otto", "operator")
	_, kid := e.key(ana, "ana-ci", "operator")
	users, events := e.userCount(), e.adminEvents()
	forms := map[string]url.Values{
		"/ui/admin/users":                           {"username": {"zed"}, "role": {"viewer"}},
		idPath("/ui/admin/users/{id}/role", ana):    {"role": {"viewer"}},
		idPath("/ui/admin/users/{id}/disable", ana): {"confirm": {"yes"}},
		idPath("/ui/admin/users/{id}/enable", ana):  {"confirm": {"yes"}},
		idPath("/ui/admin/users/{id}/reset", ana):   {"confirm": {"yes"}},
		idPath("/ui/admin/keys/{id}/revoke", kid):   {},
		idPath("/ui/admin/keys/{id}/reassign", kid): {"owner": {strconv.FormatInt(otto, 10)}},
	}
	cookie := map[string]string{"Cookie": e.admin.Name + "=" + e.admin.Value}
	for path, form := range forms {
		for name, tc := range map[string]struct {
			csrf   string
			origin string
		}{
			"a foreign origin": {uiCSRFValue(e.admin.Value), "http://evil.example"},
			"a wrong value":    {uiCSRFValue(e.admin.Value) + "x", e.base},
			"no value":         {"", e.base},
		} {
			f := cloneValues(form)
			if tc.csrf != "" {
				f.Set("csrf", tc.csrf)
			}
			hdr := map[string]string{"Origin": tc.origin, "Cookie": cookie["Cookie"]}
			if resp, _ := postForm(t, e.c, e.base+path, f, hdr); resp.StatusCode != http.StatusForbidden {
				t.Errorf("%s, %s: status %d, want 403", path, name, resp.StatusCode)
			}
		}
	}
	if e.userCount() != users || e.adminEvents() != events {
		t.Error("a refused form changed something")
	}
	if k, _ := keyNamed(t, e.st, "ana-ci"); k.OwnerID != ana || k.RevokedAt != nil {
		t.Error("a refused form moved or revoked the key")
	}
}

// TestAuditTrailPagesOverTheRealServer: the trail is paged by number, newest first, 20 to a page, over the real
// store, and a stored detail with markup is shown as escaped text. A page past the end and a bad number are
// answered as the other list pages answer them.
func TestAuditTrailPagesOverTheRealServer(t *testing.T) {
	e := newAdminEnv(t)
	evil := `{"note":"<script>alert(1)</script>"}`
	for i := 1; i <= 45; i++ {
		detail := `{"n":` + strconv.Itoa(i) + `}`
		if i == 45 {
			detail = evil
		}
		if _, err := e.st.ExecContext(context.Background(), `INSERT INTO account_events (occurred_at, actor_kind, action, detail) VALUES (?, 'server', 'test.row', ?)`,
			time.Now().UTC().Format(storeTime), detail); err != nil {
			t.Fatal(err)
		}
	}
	// 45 test rows and the admin's own sign-in make 46 events: pages of 20, 20 and 6.
	for page, want := range map[string]int{"": 20, "?page=2": 20, "?page=3": 5} {
		resp, body := e.get(nil, "/ui/admin/events"+page)
		if resp.StatusCode != http.StatusOK || strings.Count(body, "test.row") != want {
			t.Errorf("page %q: status %d, %d test rows, want %d", page, resp.StatusCode, strings.Count(body, "test.row"), want)
		}
	}
	_, first := e.get(nil, "/ui/admin/events")
	if !strings.Contains(first, "Page 1 of 3") || !strings.Contains(first, "46 events") || !strings.Contains(first, `href="/ui/admin/events?page=2"`) {
		t.Error("the first page has no pager")
	}
	if strings.Contains(first, "<script>alert") || !strings.Contains(first, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Error("the stored markup is not shown escaped")
	}
	_, last := e.get(nil, "/ui/admin/events?page=3")
	if !strings.Contains(last, "signin.success") {
		t.Error("the oldest event is not on the last page")
	}
	if resp, body := e.get(nil, "/ui/admin/events?page=9"); resp.StatusCode != http.StatusOK || !strings.Contains(body, "There is no page 9") {
		t.Errorf("a page past the end: status %d", resp.StatusCode)
	}
	if resp, _ := e.get(nil, "/ui/admin/events?page=0"); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("page 0: status %d, want 400", resp.StatusCode)
	}
}

// TestExpiredResetPasswordIsRefusedOverTheRealServer: the one-time password an admin's reset page shows is
// refused at sign-in once its 24 hours are over, and nothing is consumed by the refusal. The served server
// reads the real clock and holds no fake one, so the test moves the expiry into the past in the store, as the
// hold is set in SQL by TestResetPasswordOverTheRealServer; the check on the expiry is the one the real sign-in
// makes. A second reset then gives a password that works, so the refusal is the expiry and nothing else.
func TestExpiredResetPasswordIsRefusedOverTheRealServer(t *testing.T) {
	e := newAdminEnv(t)
	ana := e.user("ana", "operator")
	path := idPath("/ui/admin/users/{id}/reset", ana)

	_, body := e.post(nil, path, url.Values{"confirm": {"yes"}})
	otp := shownPassword(body)
	if otp == "" {
		t.Fatal("the reset page shows no password")
	}
	past := time.Now().UTC().Add(-time.Minute).Format(storeTime)
	if _, err := e.st.ExecContext(context.Background(), `UPDATE users SET temp_expires_at = ? WHERE id = ?`, past, ana); err != nil {
		t.Fatal(err)
	}
	resp := passwordSignIn(t, e.c, e.base, false, "ana", otp, "")
	if uiCookie(resp, "cairnbook_ui") != nil || resp.StatusCode == http.StatusSeeOther {
		t.Errorf("an expired one-time password signed in: status %d", resp.StatusCode)
	}
	if u := e.stored("ana"); u.TempConsumedAt != nil {
		t.Error("a refused sign-in consumed the one-time password")
	}

	_, body = e.post(nil, path, url.Values{"confirm": {"yes"}})
	fresh := shownPassword(body)
	if fresh == "" || fresh == otp {
		t.Fatalf("the second reset shows password %q", fresh)
	}
	if uiCookie(passwordSignIn(t, e.c, e.base, false, "ana", fresh, ""), "cairnbook_ui") == nil {
		t.Error("the new one-time password does not sign in")
	}
}

// TestTwoSignInsWithOneOneTimePasswordGiveOneSessionOverTheRealServer: two sign-in forms posted at the same
// moment with the same one-time password (DESIGN §5.6.4 step 7, CONTRACT item 87) give exactly one
// session: one answer is the 303 with a session cookie, the other is refused, the store holds one session for
// the user, and the password is consumed. The per-name gate serialises the two posts, so this shows the
// one-time use over the real server, not the race itself; the race of two sign-ins is covered at core level in
// TestTwoSignInsWithOneOneTimePasswordGiveOneSession. The race between a reset and a sign-in's verification is not
// reachable from here (the hook that holds a sign-in between its verification and its session transaction is a
// private field of core's account type, and no production seam is added for a test); it stays at core level
// in TestSessionTransactionDecides, case "reset, one-time password".
func TestTwoSignInsWithOneOneTimePasswordGiveOneSessionOverTheRealServer(t *testing.T) {
	e := newAdminEnv(t)
	ana := e.user("ana", "operator")
	_, body := e.post(nil, idPath("/ui/admin/users/{id}/reset", ana), url.Values{"confirm": {"yes"}})
	otp := shownPassword(body)
	if otp == "" {
		t.Fatal("the reset page shows no password")
	}

	// The sign-in page is loaded here, on the test's goroutine; the posts then go out together.
	cookie := uiCookie(get(t, e.c, e.base+"/ui/signin", nil), "cairnbook_signin")
	if cookie == nil {
		t.Fatal("the sign-in page set no CSRF cookie")
	}
	form := url.Values{"username": {"ana"}, "password": {otp}, "csrf": {signinCSRFValue(cookie.Value)}}
	type answer struct {
		session bool
		err     error
	}
	const posts = 2
	answers := make([]answer, posts)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < posts; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req, err := http.NewRequest(http.MethodPost, e.base+"/ui/signin", strings.NewReader(form.Encode()))
			if err != nil {
				answers[i].err = err
				return
			}
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.Header.Set("Origin", e.base)
			req.Header.Set("Cookie", "cairnbook_signin="+cookie.Value)
			<-start
			resp, err := e.c.Do(req)
			if err != nil {
				answers[i].err = err
				return
			}
			resp.Body.Close()
			answers[i].session = resp.StatusCode == http.StatusSeeOther && uiCookie(resp, "cairnbook_ui") != nil
		}()
	}
	close(start)
	wg.Wait()

	sessions := 0
	for i, a := range answers {
		if a.err != nil {
			t.Fatalf("post %d: %v", i, a.err)
		}
		if a.session {
			sessions++
		}
	}
	if sessions != 1 {
		t.Errorf("%d of %d sign-ins with one one-time password got a session, want exactly 1", sessions, posts)
	}
	var stored int
	if err := e.st.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM ui_sessions WHERE user_id = ?`, ana).Scan(&stored); err != nil || stored != 1 {
		t.Errorf("the store holds %d sessions for the user, want 1 (%v)", stored, err)
	}
	if e.stored("ana").TempConsumedAt == nil {
		t.Error("the one-time password was not consumed")
	}
}
