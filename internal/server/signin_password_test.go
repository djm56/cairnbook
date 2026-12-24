package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/auth"
	"github.com/djm56/cairnbook/internal/store"
)

// signinCSRFValue is the sign-in CSRF value of DESIGN §5.6.4, worked out here from the
// design's text: the HMAC-SHA256 of the fixed label keyed by the cookie's value, in unpadded
// base64url. It does not call the UI's own function, so the two are checked against each other.
func signinCSRFValue(cookie string) string {
	mac := hmac.New(sha256.New, []byte(cookie))
	mac.Write([]byte("cairnbook-ui-csrf-signin"))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// signInHandler builds the handler with password sign-in wired, as the served server has it, and
// stops its summary timer when the test ends. Handler and NewHandler leave password sign-in off,
// so every test of the password path that is not about the served server goes through here.
func signInHandler(t *testing.T, st *store.Store, logger *slog.Logger, tr Transport) http.Handler {
	t.Helper()
	return signInHandlerWith(t, st, logger, tr, AddonSetup{})
}

// signInHandlerWith is signInHandler with the add-ons ad: the registry the server was built with (a test
// registers its own add-on) and whether CAIRNBOOK_ADDONS=off holds them all off.
func signInHandlerWith(t *testing.T, st *store.Store, logger *slog.Logger, tr Transport, ad AddonSetup) http.Handler {
	t.Helper()
	// With readiness checks (a fake disk, no backup folder), as the served server has, so the System
	// page is routed and the admin route walks reach it.
	h, stop := buildHandler(st, logger, tr, true, newReadinessOver(t, st, ""), ad)
	t.Cleanup(stop)
	return h
}

// TestProductionHandlerHasSignInOn: the handler Run serves has the password sign-in, the key
// route and the password change wired (M6.6 phase C). The page sets the sign-in CSRF cookie, a
// password sign-in with the page's value reaches the dashboard and an account event is written,
// a post with no csrf value is the password form's 403 and not a key refusal, and the key form is
// POST /ui/signin/key. The test handlers (Handler, NewHandler) still leave it off: their
// sign-in page sets no cookie.
func TestProductionHandlerHasSignInOn(t *testing.T) {
	st := openStore(t)
	addPasswordUser(t, st, "ana", "operator", "a long enough password")
	op := addKey(t, st, "ops", auth.ScopeOperator)

	prod, stop := productionHandler(st, testLogger(&syncBuffer{}), Transport{}, nil, AddonSetup{})
	t.Cleanup(stop)
	base := startServer(t, prod, nil)
	c := noRedirect()

	if page := get(t, c, base+"/ui/signin", nil); uiCookie(page, "cairnbook_signin") == nil {
		t.Fatal("the production sign-in page set no sign-in CSRF cookie")
	}
	noCSRF, _ := postForm(t, c, base+"/ui/signin", url.Values{"username": {"ana"}, "password": {"a long enough password"}},
		map[string]string{"Origin": base})
	if noCSRF.StatusCode != http.StatusForbidden {
		t.Errorf("production post with no csrf value: status %d, want the password form's 403", noCSRF.StatusCode)
	}

	resp := passwordSignIn(t, c, base, false, "ana", "a long enough password", "")
	session := uiCookie(resp, "cairnbook_ui")
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/ui/" || session == nil {
		t.Fatalf("production password sign-in: status %d, location %q, cookie %v", resp.StatusCode, resp.Header.Get("Location"), session)
	}
	if dash := get(t, c, base+"/ui/", session); dash.StatusCode != http.StatusOK {
		t.Errorf("dashboard after a production sign-in: status %d, want 200", dash.StatusCode)
	}
	var events int
	if err := st.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM account_events WHERE action = 'signin.success'`).Scan(&events); err != nil || events != 1 {
		t.Errorf("signin.success events = %d, %v; want 1", events, err)
	}

	keyResp, _ := keySignInBody(t, c, base, op, "")
	if keyResp.StatusCode != http.StatusSeeOther || uiCookie(keyResp, "cairnbook_ui") == nil {
		t.Errorf("production key sign-in on its own route: status %d, want 303 with a cookie", keyResp.StatusCode)
	}

	legacy := startServer(t, Handler(st, testLogger(&syncBuffer{})), nil)
	if page := get(t, c, legacy+"/ui/signin", nil); uiCookie(page, "cairnbook_signin") != nil {
		t.Error("the test handler's sign-in page set the password form's CSRF cookie")
	}
}

// addPasswordUser makes a user with the production hash parameters and returns its id.
func addPasswordUser(t *testing.T, st *store.Store, name, role, password string) int64 {
	t.Helper()
	hash, err := auth.HashPassword(password, auth.CurrentHashParams)
	if err != nil {
		t.Fatal(err)
	}
	var id int64
	err = st.WithTx(context.Background(), func(q store.Querier) error {
		var err error
		id, err = store.CreateUser(context.Background(), q, store.UserNew{
			Username: name, PasswordHash: hash,
			HashMemoryKiB: auth.CurrentHashParams.MemoryKiB, HashIterations: auth.CurrentHashParams.Iterations,
			HashParallelism: auth.CurrentHashParams.Parallelism, Role: role, CreatedAt: time.Now().UTC(),
		})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// passwordSignIn loads the sign-in page for its CSRF cookie and posts the password form with
// xff as the X-Forwarded-For header (none when empty). secure says the server runs behind a
// proxy, so the cookie and the Origin are the TLS forms. It returns the answer.
func passwordSignIn(t *testing.T, c *http.Client, base string, secure bool, user, pw, xff string) *http.Response {
	t.Helper()
	resp, _ := passwordSignInBody(t, c, base, secure, user, pw, xff)
	return resp
}

// passwordSignInBody is passwordSignIn that also returns the answer's body.
func passwordSignInBody(t *testing.T, c *http.Client, base string, secure bool, user, pw, xff string) (*http.Response, []byte) {
	t.Helper()
	name, origin := "cairnbook_signin", base
	if secure {
		name, origin = "__Secure-cairnbook_signin", "https://"+strings.TrimPrefix(base, "http://")
	}
	page := get(t, c, base+"/ui/signin", nil)
	cookie := uiCookie(page, name)
	if cookie == nil {
		t.Fatalf("the sign-in page set no %s cookie", name)
	}
	hdr := map[string]string{"Origin": origin, "Cookie": name + "=" + cookie.Value}
	if xff != "" {
		hdr["X-Forwarded-For"] = xff
	}
	return postForm(t, c, base+"/ui/signin",
		url.Values{"username": {user}, "password": {pw}, "csrf": {signinCSRFValue(cookie.Value)}}, hdr)
}

// TestEveryRefusalAnswersWithTheSameBytes: through the UI handler, the real core and the
// production hash parameters, a wrong password, an unknown name, a malformed name, a locked, a
// held and a disabled account's right password, an expired one-time password, and a stale
// hash's wrong password all answer with the same status and the same body, byte for byte
// (CONTRACT item 85). The timing of the same cases is TestRefusalsTakeTheSameTime in core.
func TestEveryRefusalAnswersWithTheSameBytes(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	const pw = "a long enough password"
	addPasswordUser(t, st, "wrg", "operator", pw)
	lck := addPasswordUser(t, st, "lck", "operator", pw)
	hld := addPasswordUser(t, st, "hld", "operator", pw)
	dis := addPasswordUser(t, st, "dis", "operator", pw)
	now := time.Now().UTC()
	until, heldAt, past := now.Add(time.Hour), now.Add(-time.Minute), now.Add(-time.Hour)
	if err := st.WithTx(ctx, func(q store.Querier) error {
		if err := store.SetUserLockState(ctx, q, lck, store.UserLockState{FailedCount: 5, LockedUntil: &until}); err != nil {
			return err
		}
		if err := store.SetUserLockState(ctx, q, hld, store.UserLockState{RunFailedCount: 100, HeldAt: &heldAt}); err != nil {
			return err
		}
		return store.DisableUser(ctx, q, dis, now)
	}); err != nil {
		t.Fatal(err)
	}
	otp, err := auth.HashPassword("ABCDEFGHJKMNPQRSTUVW", auth.CurrentHashParams)
	if err != nil {
		t.Fatal(err)
	}
	old := auth.HashParams{MemoryKiB: 8192, Iterations: 1, Parallelism: 1}
	oldHash, err := auth.HashPassword(pw, old)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.WithTx(ctx, func(q store.Querier) error {
		if _, err := store.CreateUser(ctx, q, store.UserNew{
			Username: "exp", PasswordHash: otp, HashMemoryKiB: auth.CurrentHashParams.MemoryKiB,
			HashIterations: auth.CurrentHashParams.Iterations, HashParallelism: auth.CurrentHashParams.Parallelism,
			Role: "operator", MustChange: true, TempExpiresAt: &past, CreatedAt: now,
		}); err != nil {
			return err
		}
		_, err := store.CreateUser(ctx, q, store.UserNew{
			Username: "old", PasswordHash: oldHash, HashMemoryKiB: old.MemoryKiB,
			HashIterations: old.Iterations, HashParallelism: old.Parallelism, Role: "operator", CreatedAt: now,
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}

	base := startServer(t, signInHandler(t, st, testLogger(&syncBuffer{}), Transport{}), nil)
	c := noRedirect()
	cases := []struct{ name, user, pw string }{
		{"wrong password", "wrg", "the wrong password!"},
		{"unknown name", "nobody", "the wrong password!"},
		{"malformed name", "a!", "the wrong password!"},
		{"locked", "lck", pw},
		{"held", "hld", pw},
		{"disabled", "dis", pw},
		{"expired one-time password", "exp", "ABCDE-FGHJK-MNPQR-STUVW"},
		{"stale hash, wrong password", "old", "the wrong password!"},
	}
	// The refused page carries the sign-in CSRF value of the cookie the post sent, which differs from
	// one request to the next by design and says nothing about the account, so it is masked before
	// the bodies are compared.
	csrfValue := regexp.MustCompile(`name="csrf" value="[^"]*"`)
	var want string
	for i, tc := range cases {
		resp, body := passwordSignInBody(t, c, base, false, tc.user, tc.pw, "")
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s: status %d, want 401", tc.name, resp.StatusCode)
		}
		masked := csrfValue.ReplaceAllString(string(body), `name="csrf" value="MASKED"`)
		if i == 0 {
			want = masked
			continue
		}
		if masked != want {
			t.Errorf("%s: the body differs from the wrong password's", tc.name)
		}
	}
}

// TestPasswordSignInOverARealListener runs the password sign-in end to end, over a listener,
// the real core and store, and the production hash parameters: the page sets the CSRF cookie,
// a wrong password is the one 401, a good one is a 303 with a session cookie whose token the
// store keeps only as a hash, and a post with no csrf value is refused before any password
// is checked.
func TestPasswordSignInOverARealListener(t *testing.T) {
	st := openStore(t)
	id := addPasswordUser(t, st, "Ana", "operator", "a long enough password")
	var logs syncBuffer
	base := startServer(t, signInHandler(t, st, testLogger(&logs), Transport{}), nil)
	c := noRedirect()

	page := get(t, c, base+"/ui/signin", nil)
	cookie := uiCookie(page, "cairnbook_signin")
	if cookie == nil || cookie.Path != "/ui/signin" || !cookie.HttpOnly || cookie.MaxAge != 1800 || cookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("the sign-in cookie = %+v", cookie)
	}

	noCSRF, _ := postForm(t, c, base+"/ui/signin", url.Values{"username": {"ana"}, "password": {"a long enough password"}},
		map[string]string{"Origin": base, "Cookie": "cairnbook_signin=" + cookie.Value})
	if noCSRF.StatusCode != http.StatusForbidden {
		t.Errorf("no csrf field: status %d, want 403", noCSRF.StatusCode)
	}

	if resp := passwordSignIn(t, c, base, false, "ana", "the wrong password!", ""); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong password: status %d, want 401", resp.StatusCode)
	}
	resp := passwordSignIn(t, c, base, false, "ANA", "a long enough password", "")
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/ui/" {
		t.Fatalf("good sign-in: status %d, location %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	session := uiCookie(resp, "cairnbook_ui")
	if session == nil {
		t.Fatal("a good sign-in set no session cookie")
	}
	var stored string
	var userID int64
	if err := st.QueryRowContext(context.Background(), `SELECT token_hash, user_id FROM ui_sessions`).Scan(&stored, &userID); err != nil {
		t.Fatal(err)
	}
	if stored != auth.HashToken(session.Value) || userID != id {
		t.Errorf("session row: token_hash matches %v, user %d (want %d)", stored == auth.HashToken(session.Value), userID, id)
	}
	if u, err := store.GetUserByID(context.Background(), st, id); err != nil || !strings.HasPrefix(u.PasswordHash, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Errorf("the stored hash is not at the production parameters: %v", err)
	}
	for _, typed := range []string{"a long enough password", "the wrong password!"} {
		if strings.Contains(logs.String(), typed) {
			t.Errorf("the log holds a typed password")
		}
	}
}

// TestPasswordSignInThrottleAndTheClientAddress runs the per-address throttle over the real
// server. Without --behind-proxy a client's X-Forwarded-For is ignored, so changing it does
// not change the address and the 21st attempt is 429. With it, the last entry is the address:
// the same entry is throttled at the 21st and another entry is not.
func TestPasswordSignInThrottleAndTheClientAddress(t *testing.T) {
	t.Run("no proxy flag: the header is ignored", func(t *testing.T) {
		st := openStore(t)
		base := startServer(t, signInHandler(t, st, testLogger(&syncBuffer{}), Transport{}), nil)
		c := noRedirect()
		for i := 0; i < 20; i++ {
			resp := passwordSignIn(t, c, base, false, "ghost"+strconv.Itoa(i), "a password typed here", "198.51.100."+strconv.Itoa(i+1))
			if resp.StatusCode != http.StatusUnauthorized {
				t.Fatalf("attempt %d: status %d, want 401", i+1, resp.StatusCode)
			}
		}
		resp := passwordSignIn(t, c, base, false, "ghost99", "a password typed here", "203.0.113.200")
		if resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Retry-After") == "" {
			t.Errorf("21st attempt: status %d, Retry-After %q; want 429 with a Retry-After", resp.StatusCode, resp.Header.Get("Retry-After"))
		}
	})
	t.Run("behind a proxy: the last entry is the address", func(t *testing.T) {
		st := openStore(t)
		base := startServer(t, signInHandler(t, st, testLogger(&syncBuffer{}), Transport{BehindProxy: true}), nil)
		c := noRedirect()
		for i := 0; i < 20; i++ {
			// A client's own entry first, then the one the proxy added: only the last counts.
			resp := passwordSignIn(t, c, base, true, "ghost"+strconv.Itoa(i), "a password typed here", "10.9.9."+strconv.Itoa(i)+", 203.0.113.7")
			if resp.StatusCode != http.StatusUnauthorized {
				t.Fatalf("attempt %d: status %d, want 401", i+1, resp.StatusCode)
			}
		}
		same := passwordSignIn(t, c, base, true, "ghost99", "a password typed here", "10.8.8.8, 203.0.113.7")
		if same.StatusCode != http.StatusTooManyRequests {
			t.Errorf("21st attempt for one last entry: status %d, want 429", same.StatusCode)
		}
		other := passwordSignIn(t, c, base, true, "ghost99", "a password typed here", "203.0.113.7, 203.0.113.8")
		if other.StatusCode != http.StatusUnauthorized {
			t.Errorf("an attempt for another last entry: status %d, want 401", other.StatusCode)
		}
	})
}
