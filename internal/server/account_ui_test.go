package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/api"
	"github.com/djm56/cairnbook/internal/auth"
	"github.com/djm56/cairnbook/internal/core"
	"github.com/djm56/cairnbook/internal/store"
)

// The tests here run the accounts UI of M6.6 phase C over a real listener, the real core and the
// real store: the two sign-in forms, the key route's throttle, the password change page and the
// forced-change gate. The ui package's own tests cover the same code over fakes.

// uiCSRFValue is the CSRF value of a session token as DESIGN §5.5 gives it: the HMAC-SHA256 of the
// fixed label keyed by the token, in unpadded base64url. It is worked out here from the text, not
// by the UI's function.
func uiCSRFValue(token string) string {
	mac := hmac.New(sha256.New, []byte(token))
	mac.Write([]byte("cairnbook-ui-csrf"))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// keySignInBody loads the sign-in page for its CSRF cookie and posts the key form to
// /ui/signin/key, with xff as the X-Forwarded-For header (none when empty). It returns the answer
// and its body.
func keySignInBody(t *testing.T, c *http.Client, base, key, xff string) (*http.Response, []byte) {
	t.Helper()
	cookie := uiCookie(get(t, c, base+"/ui/signin", nil), "cairnbook_signin")
	if cookie == nil {
		t.Fatal("the sign-in page set no cairnbook_signin cookie")
	}
	return postKeyWith(t, c, base, cookie, key, xff)
}

// postKeyWith posts the key form with the sign-in cookie already loaded.
func postKeyWith(t *testing.T, c *http.Client, base string, cookie *http.Cookie, key, xff string) (*http.Response, []byte) {
	t.Helper()
	hdr := map[string]string{"Origin": base, "Cookie": "cairnbook_signin=" + cookie.Value}
	if xff != "" {
		hdr["X-Forwarded-For"] = xff
	}
	return postForm(t, c, base+"/ui/signin/key", url.Values{"key": {key}, "csrf": {signinCSRFValue(cookie.Value)}}, hdr)
}

// sessionRows counts the rows of ui_sessions.
func sessionRows(t *testing.T, st *store.Store) int {
	t.Helper()
	var n int
	if err := st.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM ui_sessions`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// eventRows counts the account_events rows of action.
func eventRows(t *testing.T, st *store.Store, action string) int {
	t.Helper()
	var n int
	if err := st.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM account_events WHERE action = ?`, action).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// page fetches path with a session cookie and returns the answer and its body.
func page(t *testing.T, c *http.Client, base, path string, session *http.Cookie) (*http.Response, string) {
	t.Helper()
	hdr := map[string]string{}
	if session != nil {
		hdr["Cookie"] = session.Name + "=" + session.Value
	}
	resp, body := send(t, c, http.MethodGet, base+path, "", hdr)
	return resp, string(body)
}

// changePassword posts the password change form from session, with the session's own CSRF value
// unless form has one, and the same-origin header.
func changePassword(t *testing.T, c *http.Client, base string, session *http.Cookie, form url.Values) (*http.Response, string) {
	t.Helper()
	if form.Get("csrf") == "" {
		form.Set("csrf", uiCSRFValue(session.Value))
	}
	resp, body := postForm(t, c, base+"/ui/account/password", form,
		map[string]string{"Origin": base, "Cookie": session.Name + "=" + session.Value})
	return resp, string(body)
}

// signedIn signs user in with the password form and returns the session cookie, failing the test
// when the answer is not the 303 that sets one.
func signedIn(t *testing.T, c *http.Client, base, user, pw string) *http.Cookie {
	t.Helper()
	resp := passwordSignIn(t, c, base, false, user, pw, "")
	cookie := uiCookie(resp, "cairnbook_ui")
	if resp.StatusCode != http.StatusSeeOther || cookie == nil {
		t.Fatalf("sign-in of %s: status %d, cookie %v", user, resp.StatusCode, cookie)
	}
	return cookie
}

// addForcedUser makes an operator whose password an admin has just reset: its hash is that of the
// one-time password ABCDE-FGHJK-MNPQR-STUVW (stored in its canonical form), live for 24 hours,
// with the forced-change flag set (DESIGN §5.6.7).
func addForcedUser(t *testing.T, st *store.Store, name string) {
	t.Helper()
	ctx := context.Background()
	otp, err := auth.HashPassword("ABCDEFGHJKMNPQRSTUVW", auth.CurrentHashParams)
	if err != nil {
		t.Fatal(err)
	}
	expires := time.Now().UTC().Add(24 * time.Hour)
	if err := st.WithTx(ctx, func(q store.Querier) error {
		_, err := store.CreateUser(ctx, q, store.UserNew{
			Username: name, PasswordHash: otp, HashMemoryKiB: auth.CurrentHashParams.MemoryKiB,
			HashIterations: auth.CurrentHashParams.Iterations, HashParallelism: auth.CurrentHashParams.Parallelism,
			Role: "operator", MustChange: true, TempExpiresAt: &expires, CreatedAt: time.Now().UTC(),
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// TestCheckCarriesTheKeyOwner: over the real session store, a key session of a key with an owner
// reports that owner in Check, and one of a key with none reports 0 (review 2b, W2). The join
// is the store's, so a dropped column would show here.
func TestCheckCarriesTheKeyOwner(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	owner := addPasswordUser(t, st, "ana", "operator", "a long enough password")
	owned, err := auth.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	if err := st.WithTx(ctx, func(q store.Querier) error {
		_, err := store.AddAPIKey(ctx, q, store.APIKeyNew{Name: "ana-laptop", Hash: auth.HashKey(owned), Scope: "operator",
			OwnerID: owner, CreatedAt: time.Now()})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	ownerless := addKey(t, st, "watch", auth.ScopeViewer)
	sessions := auth.NewSessions(NewSessionStore(st), auth.NewResolver(api.NewStoreLookup(st), nil), nil, nil)

	for name, tc := range map[string]struct {
		key   string
		owner int64
	}{"an owned key": {owned, owner}, "an ownerless key": {ownerless, 0}} {
		_, token, err := sessions.SignIn(ctx, tc.key, "")
		if err != nil {
			t.Fatalf("%s: sign-in: %v", name, err)
		}
		s, err := sessions.Check(ctx, token)
		if err != nil || s.Kind != auth.SessionKey || s.Key.OwnerID != tc.owner || s.Key.ID == 0 {
			t.Errorf("%s: Check = %+v, %v; want a key session whose owner is %d", name, s, err, tc.owner)
		}
	}
}

// TestSignInFormsRefuseNoTokenAndForeignOrigin: over the real server, each sign-in form refuses a
// post with no csrf field, with a wrong one, and with a foreign Origin, as 403, and makes no session
// and writes no account event. The password form's refusal is checked before any password is.
func TestSignInFormsRefuseNoTokenAndForeignOrigin(t *testing.T) {
	st := openStore(t)
	addPasswordUser(t, st, "ana", "operator", "a long enough password")
	op := addKey(t, st, "ops", auth.ScopeOperator)
	base := startServer(t, signInHandler(t, st, testLogger(&syncBuffer{}), Transport{}), nil)
	c := noRedirect()
	cookie := uiCookie(get(t, c, base+"/ui/signin", nil), "cairnbook_signin")
	if cookie == nil {
		t.Fatal("no sign-in cookie")
	}
	good := map[string]url.Values{
		"/ui/signin":     {"username": {"ana"}, "password": {"a long enough password"}, "csrf": {signinCSRFValue(cookie.Value)}},
		"/ui/signin/key": {"key": {op}, "csrf": {signinCSRFValue(cookie.Value)}},
	}
	for path, form := range good {
		noField := url.Values{}
		wrong := url.Values{}
		for k, v := range form {
			noField[k] = v
			wrong[k] = v
		}
		noField.Del("csrf")
		wrong.Set("csrf", signinCSRFValue(cookie.Value)+"x")
		for name, tc := range map[string]struct {
			form url.Values
			hdr  map[string]string
		}{
			"no field":         {noField, map[string]string{"Origin": base, "Cookie": "cairnbook_signin=" + cookie.Value}},
			"a wrong value":    {wrong, map[string]string{"Origin": base, "Cookie": "cairnbook_signin=" + cookie.Value}},
			"no cookie":        {form, map[string]string{"Origin": base}},
			"a foreign origin": {form, map[string]string{"Origin": "http://evil.example", "Cookie": "cairnbook_signin=" + cookie.Value}},
		} {
			resp, _ := postForm(t, c, base+path, tc.form, tc.hdr)
			if resp.StatusCode != http.StatusForbidden {
				t.Errorf("%s, %s: status %d, want 403", path, name, resp.StatusCode)
			}
		}
	}
	var events int
	if err := st.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM account_events`).Scan(&events); err != nil || events != 0 || sessionRows(t, st) != 0 {
		t.Errorf("refused forms left %d events, %d sessions (%v); want none", events, sessionRows(t, st), err)
	}
}

// TestKeyAndPasswordRoutesAreSeparate: a key posted to the password route does not sign in, and
// one posted to the key route does, as a key session of that key. A password posted to the key
// route is a refused key.
func TestKeyAndPasswordRoutesAreSeparate(t *testing.T) {
	st := openStore(t)
	addPasswordUser(t, st, "ana", "operator", "a long enough password")
	op := addKey(t, st, "ops", auth.ScopeOperator)
	base := startServer(t, signInHandler(t, st, testLogger(&syncBuffer{}), Transport{}), nil)
	c := noRedirect()

	resp := passwordSignIn(t, c, base, false, "ops", op, "")
	if resp.StatusCode != http.StatusUnauthorized || uiCookie(resp, "cairnbook_ui") != nil || sessionRows(t, st) != 0 {
		t.Errorf("a key as the password of /ui/signin: status %d, %d sessions; want 401 and none", resp.StatusCode, sessionRows(t, st))
	}
	resp, body := keySignInBody(t, c, base, "a long enough password", "")
	if resp.StatusCode != http.StatusUnauthorized || !strings.Contains(string(body), "The key was not accepted.") || sessionRows(t, st) != 0 {
		t.Errorf("a password on the key route: status %d, %d sessions; want 401 and none", resp.StatusCode, sessionRows(t, st))
	}

	if n := eventRows(t, st, "signin.key_success"); n != 0 {
		t.Errorf("refused keys wrote %d signin.key_success events, want none", n)
	}

	resp, _ = keySignInBody(t, c, base, op, "")
	session := uiCookie(resp, "cairnbook_ui")
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/ui/" || session == nil {
		t.Fatalf("a key on the key route: status %d, location %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if cleared := uiCookie(resp, "cairnbook_signin"); cleared == nil || cleared.MaxAge >= 0 {
		t.Errorf("the sign-in cookie was not cleared: %+v", cleared)
	}
	var keyID, userID *int64
	if err := st.QueryRowContext(context.Background(), `SELECT key_id, user_id FROM ui_sessions`).Scan(&keyID, &userID); err != nil || keyID == nil || userID != nil {
		t.Errorf("the session row: key %v, user %v, %v; want a key session", keyID, userID, err)
	}
	if r, body := page(t, c, base, "/ui/", session); r.StatusCode != http.StatusOK || !strings.Contains(body, "Key: ops (operator scope)") {
		t.Errorf("dashboard of a key session: status %d", r.StatusCode)
	}
	if n := eventRows(t, st, "signin.key_success"); n != 1 {
		t.Errorf("a good key wrote %d signin.key_success events, want 1", n)
	}
}

// TestKeyRouteWritesTheKeySuccessEventForTheKeysOwner: over the real server and store, a good key
// sign-in on /ui/signin/key writes exactly one signin.key_success event (DESIGN §5.6.4, §5.6.9):
// the key's owner as the acting user, the key as the key the call was made with and the key the
// event is about, the client address, and nothing that is the key. A refused key beforehand leaves
// no event, and the key's last_used_at moves.
func TestKeyRouteWritesTheKeySuccessEventForTheKeysOwner(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	owner := addPasswordUser(t, st, "ana", "operator", "a long enough password")
	key, err := auth.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	var keyID int64
	if err := st.WithTx(ctx, func(q store.Querier) error {
		var err error
		keyID, err = store.AddAPIKey(ctx, q, store.APIKeyNew{Name: "ana-laptop", Hash: auth.HashKey(key), Scope: "operator",
			OwnerID: owner, CreatedAt: time.Now()})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	base := startServer(t, signInHandler(t, st, testLogger(&syncBuffer{}), Transport{}), nil)
	c := noRedirect()

	if resp, _ := keySignInBody(t, c, base, "cairnbook_"+strings.Repeat("J", 43), ""); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("a refused key: status %d, want 401", resp.StatusCode)
	}
	if n := eventRows(t, st, "signin.key_success"); n != 0 || keyLastUsed(t, st, "ana-laptop") != nil {
		t.Fatalf("a refused key left %d events, and the key's last_used_at moved: %v", n, keyLastUsed(t, st, "ana-laptop"))
	}
	if resp, _ := keySignInBody(t, c, base, key, ""); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("a good key: status %d, want 303", resp.StatusCode)
	}

	var kind, detail string
	var actor, via, targetKey, targetUser *int64
	var addr *string
	err = st.QueryRowContext(ctx, `SELECT actor_kind, actor_user_id, via_key_id, target_key_id, target_user_id, remote_addr, detail
		FROM account_events WHERE action = 'signin.key_success'`).Scan(&kind, &actor, &via, &targetKey, &targetUser, &addr, &detail)
	if err != nil {
		t.Fatalf("reading the event: %v (events: %d)", err, eventRows(t, st, "signin.key_success"))
	}
	if kind != "user" || actor == nil || *actor != owner || via == nil || *via != keyID || targetKey == nil || *targetKey != keyID ||
		targetUser != nil || addr == nil || *addr == "" || detail != "{}" {
		t.Errorf("event: kind %q, actor %v, via %v, target key %v, target user %v, addr %v, detail %q", kind, actor, via, targetKey, targetUser, addr, detail)
	}
	if strings.Contains(detail, key) || keyLastUsed(t, st, "ana-laptop") == nil {
		t.Errorf("the event holds the key, or the key's last_used_at did not move")
	}
	if n := eventRows(t, st, "signin.key_success"); n != 1 {
		t.Errorf("%d signin.key_success events, want 1", n)
	}
}

// keyLastUsed reads the last_used_at of the key named name: nil when no sign-in or call has used it.
func keyLastUsed(t *testing.T, st *store.Store, name string) *time.Time {
	t.Helper()
	keys, err := store.ListAPIKeys(context.Background(), st)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range keys {
		if k.Name == name {
			return k.LastUsedAt
		}
	}
	t.Fatalf("no key named %s", name)
	return nil
}

// TestKeyRouteIsThrottledBeforeAnyLookup: the key route shares the per-address window of 20 with
// the password form (DESIGN §5.6.6). Once it is full, a post with a good key is 429 with a
// Retry-After and the key is not looked up: no session, no signin.key_success event and no
// last_used_at come of it (a lookup that found the key would make all three). Refused keys stay
// counted, a good sign-in gives its slot back (so more than 20 good ones pass), and the password
// form is refused from the same full window.
func TestKeyRouteIsThrottledBeforeAnyLookup(t *testing.T) {
	st := openStore(t)
	op := addKey(t, st, "ops", auth.ScopeOperator)
	local := core.NewLocal(st)
	base := startServer(t, handler(api.NewStoreLookup(st), NewSessionStore(st), local, local, local, local, local, testLogger(&syncBuffer{}), Transport{}, nil), nil)
	c := noRedirect()
	cookie := uiCookie(get(t, c, base+"/ui/signin", nil), "cairnbook_signin")
	if cookie == nil {
		t.Fatal("no sign-in cookie")
	}
	bad := "cairnbook_" + strings.Repeat("G", 43)

	// 15 refused keys and 5 refused passwords fill the window of 20, from the one address.
	for i := 0; i < 15; i++ {
		if resp, _ := postKeyWith(t, c, base, cookie, bad, ""); resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("refused key %d: status %d, want 401", i+1, resp.StatusCode)
		}
	}
	for i := 0; i < 5; i++ {
		if resp := passwordSignIn(t, c, base, false, "ghost"+strconv.Itoa(i), "a password typed here", ""); resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("refused password %d: status %d, want 401", i+1, resp.StatusCode)
		}
	}
	resp, _ := postKeyWith(t, c, base, cookie, op, "")
	if resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Retry-After") == "" {
		t.Errorf("a good key at a full window: status %d, Retry-After %q; want 429 with a Retry-After", resp.StatusCode, resp.Header.Get("Retry-After"))
	}
	if uiCookie(resp, "cairnbook_ui") != nil || sessionRows(t, st) != 0 || eventRows(t, st, "signin.key_success") != 0 || keyLastUsed(t, st, "ops") != nil {
		t.Errorf("the throttled post set a cookie, made a session (%d), wrote a key_success event (%d) or used the key",
			sessionRows(t, st), eventRows(t, st, "signin.key_success"))
	}
	if pw := passwordSignIn(t, c, base, false, "ghost", "a password typed here", ""); pw.StatusCode != http.StatusTooManyRequests {
		t.Errorf("the password form at the same full window: status %d, want 429", pw.StatusCode)
	}
}

// TestKeyRouteReleasesTheSlotOfAGoodSignInOnly: with 19 refused keys counted, every good sign-in
// reserves the 20th slot and gives it back, so any number of them pass; the next refused key then
// takes the 20th for good, and the one after is 429.
func TestKeyRouteReleasesTheSlotOfAGoodSignInOnly(t *testing.T) {
	st := openStore(t)
	op := addKey(t, st, "ops", auth.ScopeOperator)
	base := startServer(t, signInHandler(t, st, testLogger(&syncBuffer{}), Transport{}), nil)
	c := noRedirect()
	cookie := uiCookie(get(t, c, base+"/ui/signin", nil), "cairnbook_signin")
	if cookie == nil {
		t.Fatal("no sign-in cookie")
	}
	bad := "cairnbook_" + strings.Repeat("H", 43)
	for i := 0; i < 19; i++ {
		if resp, _ := postKeyWith(t, c, base, cookie, bad, ""); resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("refused key %d: status %d", i+1, resp.StatusCode)
		}
	}
	for i := 0; i < 5; i++ {
		if resp, _ := postKeyWith(t, c, base, cookie, op, ""); resp.StatusCode != http.StatusSeeOther {
			t.Fatalf("good sign-in %d: status %d, want 303 (its slot is given back)", i+1, resp.StatusCode)
		}
	}
	if resp, _ := postKeyWith(t, c, base, cookie, bad, ""); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("the 20th refused key: status %d, want 401", resp.StatusCode)
	}
	if resp, _ := postKeyWith(t, c, base, cookie, op, ""); resp.StatusCode != http.StatusTooManyRequests {
		t.Errorf("a good key after 20 refused: status %d, want 429", resp.StatusCode)
	}
}

// TestPasswordChangeEndsOtherSessions: over the real server, a change with a wrong current
// password is the one 403 and changes nothing; a mismatched confirmation and a new password under
// the policy are 400; the right current password succeeds, rotates the session that made it, ends
// the user's other session, writes a password.change event, and the new password signs in while the
// old one does not. A viewer may change their own password.
func TestPasswordChangeEndsOtherSessions(t *testing.T) {
	st := openStore(t)
	const oldPW, newPW = "a long enough password", "another long password"
	addPasswordUser(t, st, "ana", "operator", oldPW)
	addPasswordUser(t, st, "vera", "viewer", oldPW)
	base := startServer(t, signInHandler(t, st, testLogger(&syncBuffer{}), Transport{}), nil)
	c := noRedirect()

	first := signedIn(t, c, base, "ana", oldPW)
	second := signedIn(t, c, base, "ana", oldPW)

	if r, body := page(t, c, base, "/ui/account/password", first); r.StatusCode != http.StatusOK || !strings.Contains(body, `name="current"`) {
		t.Fatalf("the page of a normal session: status %d, or it lacks the current field", r.StatusCode)
	}
	resp, body := changePassword(t, c, base, first, url.Values{"current": {"not the password"}, "new": {newPW}, "confirm": {newPW}})
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, core.PasswordRefusedMessage) {
		t.Errorf("a wrong current password: status %d, want 403 with the one message", resp.StatusCode)
	}
	if r, _ := page(t, c, base, "/ui/", second); r.StatusCode != http.StatusOK {
		t.Errorf("another session after a refused change: status %d, want 200", r.StatusCode)
	}
	resp, _ = changePassword(t, c, base, first, url.Values{"current": {oldPW}, "new": {newPW}, "confirm": {"something else entirely"}})
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("a mismatched confirmation: status %d, want 400", resp.StatusCode)
	}
	resp, _ = changePassword(t, c, base, first, url.Values{"current": {oldPW}, "new": {"short"}, "confirm": {"short"}})
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("a new password under the policy: status %d, want 400", resp.StatusCode)
	}
	if eventRows(t, st, "password.change") != 0 {
		t.Fatal("a refused change wrote a password.change event")
	}

	resp, _ = changePassword(t, c, base, first, url.Values{"current": {oldPW}, "new": {newPW}, "confirm": {newPW}})
	rotated := uiCookie(resp, "cairnbook_ui")
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/ui/account/password?changed=yes" || rotated == nil || rotated.Value == first.Value {
		t.Fatalf("a good change: status %d, location %q, rotated cookie %v", resp.StatusCode, resp.Header.Get("Location"), rotated)
	}
	if r, _ := page(t, c, base, "/ui/", first); r.StatusCode != http.StatusSeeOther {
		t.Errorf("the token before the rotation: status %d, want 303 to sign-in", r.StatusCode)
	}
	if r, _ := page(t, c, base, "/ui/", second); r.StatusCode != http.StatusSeeOther {
		t.Errorf("the user's other session after the change: status %d, want 303 to sign-in", r.StatusCode)
	}
	if r, _ := page(t, c, base, "/ui/", rotated); r.StatusCode != http.StatusOK {
		t.Errorf("the rotated session: status %d, want 200", r.StatusCode)
	}
	if r, body := page(t, c, base, "/ui/account/password?changed=yes", rotated); r.StatusCode != http.StatusOK || !strings.Contains(body, "Your password was changed") {
		t.Errorf("the page after a change: status %d", r.StatusCode)
	}
	if eventRows(t, st, "password.change") != 1 {
		t.Errorf("password.change events = %d, want 1", eventRows(t, st, "password.change"))
	}
	signedIn(t, c, base, "ana", newPW)
	if resp := passwordSignIn(t, c, base, false, "ana", oldPW, ""); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("the old password after the change: status %d, want 401", resp.StatusCode)
	}

	viewer := signedIn(t, c, base, "vera", oldPW)
	resp, _ = changePassword(t, c, base, viewer, url.Values{"current": {oldPW}, "new": {newPW}, "confirm": {newPW}})
	if resp.StatusCode != http.StatusSeeOther {
		t.Errorf("a viewer's own password change: status %d, want 303", resp.StatusCode)
	}
}

// TestKeySessionIsRefusedAtThePasswordChange: a key session, of an owned key as well, gets 403
// session_required on the POST, and a page that says to sign in with a password on the GET. No
// password is changed, and no event is written.
func TestKeySessionIsRefusedAtThePasswordChange(t *testing.T) {
	st := openStore(t)
	owner := addPasswordUser(t, st, "ana", "admin", "a long enough password")
	key, err := auth.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	if err := st.WithTx(context.Background(), func(q store.Querier) error {
		_, err := store.AddAPIKey(context.Background(), q, store.APIKeyNew{Name: "ana-laptop", Hash: auth.HashKey(key), Scope: "operator",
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

	resp, body := changePassword(t, c, base, session, url.Values{"current": {"a long enough password"}, "new": {"another long password"}, "confirm": {"another long password"}})
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "This needs a signed-in password session.") {
		t.Errorf("a key session's POST: status %d, want 403 session_required", resp.StatusCode)
	}
	r, body := page(t, c, base, "/ui/account/password", session)
	if r.StatusCode != http.StatusOK || !strings.Contains(body, "sign in with your username and password") || strings.Contains(body, `name="new"`) {
		t.Errorf("a key session's GET: status %d, or the page holds the form", r.StatusCode)
	}
	if eventRows(t, st, "password.change") != 0 {
		t.Error("a key session changed a password")
	}
}

// TestForcedChangeGateOverTheRealServer: a user whose password an admin reset signs in with the
// one-time password and reaches the password page, the static files and sign-out, and nothing
// else: every other path, a POST included, is a 303 there. The page asks for no current password,
// the change takes the new one alone, and afterwards the session (rotated) reaches the rest.
func TestForcedChangeGateOverTheRealServer(t *testing.T) {
	st := openStore(t)
	addForcedUser(t, st, "newbie")
	base := startServer(t, signInHandler(t, st, testLogger(&syncBuffer{}), Transport{}), nil)
	c := noRedirect()

	resp := passwordSignIn(t, c, base, false, "newbie", "ABCDE-FGHJK-MNPQR-STUVW", "")
	forced := uiCookie(resp, "cairnbook_ui")
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/ui/account/password" || forced == nil {
		t.Fatalf("the one-time sign-in: status %d, location %q", resp.StatusCode, resp.Header.Get("Location"))
	}

	for _, path := range []string{"/ui/", "/ui/tasks", "/ui/learnings", "/ui/directives", "/ui/projects", "/ui/prices", "/ui/search", "/ui/settings", "/ui/signin"} {
		r, _ := page(t, c, base, path, forced)
		if r.StatusCode != http.StatusSeeOther || r.Header.Get("Location") != "/ui/account/password" {
			t.Errorf("GET %s: status %d, location %q; want 303 to the password page", path, r.StatusCode, r.Header.Get("Location"))
		}
	}
	for _, path := range []string{"/ui/directives", "/ui/settings", "/ui/prices"} {
		r, _ := postForm(t, c, base+path, url.Values{"csrf": {uiCSRFValue(forced.Value)}},
			map[string]string{"Origin": base, "Cookie": "cairnbook_ui=" + forced.Value})
		if r.StatusCode != http.StatusSeeOther || r.Header.Get("Location") != "/ui/account/password" {
			t.Errorf("POST %s: status %d, location %q; want 303 to the password page", path, r.StatusCode, r.Header.Get("Location"))
		}
	}
	// The two sign-in POSTs are closed to it too (DESIGN §5.6.5), before the CSRF check, the throttle
	// and any lookup: 25 posts of each form, more than the window of 20 holds, are all the 303 and
	// none is a 429, so none took a slot; no key is looked up (no event, no new session).
	events, sessions := eventRows(t, st, "signin.success"), sessionRows(t, st)
	op := addKey(t, st, "ops", auth.ScopeOperator)
	for i := 0; i < 25; i++ {
		for path, form := range map[string]url.Values{
			"/ui/signin":     {"username": {"newbie"}, "password": {"ABCDE-FGHJK-MNPQR-STUVW"}},
			"/ui/signin/key": {"key": {op}},
		} {
			r, _ := postForm(t, c, base+path, form, map[string]string{"Origin": base, "Cookie": "cairnbook_ui=" + forced.Value})
			if r.StatusCode != http.StatusSeeOther || r.Header.Get("Location") != "/ui/account/password" {
				t.Fatalf("POST %s with a forced session: status %d, location %q; want 303 to the password page", path, r.StatusCode, r.Header.Get("Location"))
			}
		}
	}
	if eventRows(t, st, "signin.success") != events || eventRows(t, st, "signin.key_success") != 0 || sessionRows(t, st) != sessions || keyLastUsed(t, st, "ops") != nil {
		t.Error("a sign-in post with a forced session signed something in or looked a key up")
	}
	if r, _ := page(t, c, base, "/ui/static/tokens.css", forced); r.StatusCode != http.StatusOK {
		t.Errorf("a static file: status %d, want 200", r.StatusCode)
	}
	r, body := page(t, c, base, "/ui/account/password", forced)
	if r.StatusCode != http.StatusOK || strings.Contains(body, `name="current"`) || !strings.Contains(body, `name="confirm"`) {
		t.Fatalf("the forced page: status %d, or it asks for the current password", r.StatusCode)
	}

	resp, _ = changePassword(t, c, base, forced, url.Values{"new": {"a first real password"}, "confirm": {"a first real password"}})
	rotated := uiCookie(resp, "cairnbook_ui")
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/ui/" || rotated == nil {
		t.Fatalf("the forced change: status %d, location %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	for _, path := range []string{"/ui/", "/ui/tasks", "/ui/learnings", "/ui/settings"} {
		if r, _ := page(t, c, base, path, rotated); r.StatusCode != http.StatusOK {
			t.Errorf("after the change, GET %s: status %d, want 200", path, r.StatusCode)
		}
	}
	if r, _ := page(t, c, base, "/ui/", forced); r.StatusCode != http.StatusSeeOther || r.Header.Get("Location") != "/ui/signin" {
		t.Errorf("the token before the rotation: status %d, location %q; want 303 to sign-in", r.StatusCode, r.Header.Get("Location"))
	}
	signedIn(t, c, base, "newbie", "a first real password")
}

// TestForcedSessionSignsOut: sign-out is open to a forced-change session and ends it.
func TestForcedSessionSignsOut(t *testing.T) {
	st := openStore(t)
	addForcedUser(t, st, "newbie")
	base := startServer(t, signInHandler(t, st, testLogger(&syncBuffer{}), Transport{}), nil)
	c := noRedirect()
	forced := uiCookie(passwordSignIn(t, c, base, false, "newbie", "ABCDE-FGHJK-MNPQR-STUVW", ""), "cairnbook_ui")
	if forced == nil {
		t.Fatal("no forced session")
	}
	if r, _ := page(t, c, base, "/ui/signout", forced); r.StatusCode != http.StatusSeeOther || r.Header.Get("Location") != "/ui/signin" {
		t.Errorf("sign-out: status %d, location %q", r.StatusCode, r.Header.Get("Location"))
	}
	if sessionRows(t, st) != 0 {
		t.Errorf("sessions left after sign-out: %d", sessionRows(t, st))
	}
}
