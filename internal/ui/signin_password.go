package ui

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/djm56/cairnbook/internal/core"
)

// The sign-in CSRF cookie (DESIGN §5.6.4, Sign-in CSRF). A browser with no session has no
// session token to derive a CSRF value from, so the sign-in page sets this short-lived
// cookie and the form carries the HMAC of a fixed label keyed by its value.
const (
	// signinCookieBase is the cookie's name without its prefix. Over TLS, or behind a proxy
	// that terminates it, the name is __Secure-cairnbook_signin.
	signinCookieBase = "cairnbook_signin"
	// signinCSRFLabel is the fixed label the sign-in CSRF value is the HMAC of.
	signinCSRFLabel = "cairnbook-ui-csrf-signin"
	// signinCookieBytes is the entropy of the cookie's value: 32 random bytes.
	signinCookieBytes = 32
	// signinCookieMaxAge is the cookie's life in seconds: 30 minutes.
	signinCookieMaxAge = 1800
)

// pathAccountPassword is the forced password change a one-time password's sign-in is sent to
// (DESIGN §5.6.7, §5.6.12). The page is account_password.go.
const pathAccountPassword = "/ui/account/password"

// The messages of the password sign-in that are not the one refusal. They are fixed text and
// repeat nothing that was typed.
const (
	msgThrottled = "Too many sign-in attempts. Try again later."
	msgBusy      = "The server is busy. Try again in a moment."
)

// signinCookieName is the name of the sign-in CSRF cookie for this server.
func (u *ui) signinCookieName() string {
	if u.cfg.Secure {
		return "__Secure-" + signinCookieBase
	}
	return signinCookieBase
}

// signinCSRF returns the sign-in CSRF value for a cookie value: HMAC-SHA256 keyed by the
// cookie value over signinCSRFLabel, in unpadded base64url, as §5.5 does for a session.
func signinCSRF(cookieValue string) string {
	mac := hmac.New(sha256.New, []byte(cookieValue))
	mac.Write([]byte(signinCSRFLabel))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// issueSigninCookie sets a new sign-in CSRF cookie: 32 random bytes in unpadded base64url,
// Path=/ui/signin, HttpOnly, SameSite=Strict, Max-Age=1800, and Secure when the server is
// reached over TLS. It returns the value, which the form's csrf field is derived from. The
// sign-in page puts signinCSRF of it in the hidden field of each form.
func (u *ui) issueSigninCookie(w http.ResponseWriter) (string, error) {
	var b [signinCookieBytes]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	value := base64.RawURLEncoding.EncodeToString(b[:])
	http.SetCookie(w, u.signinCookie(value, signinCookieMaxAge))
	return value, nil
}

// wellFormedSigninCookie reports whether value has the form issueSigninCookie gives: 32 bytes
// in unpadded base64url. A cookie of any other form is replaced, not reused.
func wellFormedSigninCookie(value string) bool {
	b, err := base64.RawURLEncoding.DecodeString(value)
	return err == nil && len(b) == signinCookieBytes
}

// clearSigninCookie drops the sign-in cookie, after a good sign-in.
func (u *ui) clearSigninCookie(w http.ResponseWriter) {
	http.SetCookie(w, u.signinCookie("", -1))
}

// signinCookie returns the sign-in cookie with value and maxAge.
func (u *ui) signinCookie(value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name:     u.signinCookieName(),
		Value:    value,
		Path:     pathSignin,
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   u.cfg.Secure,
		SameSite: http.SameSiteStrictMode,
	}
}

// signinCSRFOK reports whether the request carries the sign-in cookie and a csrf field that
// is its HMAC, compared in constant time. No cookie, no field or a mismatch is false (DESIGN
// §5.6.4): a page on another site can neither post the form nor set the cookie.
func (u *ui) signinCSRFOK(r *http.Request) bool {
	c, err := r.Cookie(u.signinCookieName())
	if err != nil || c.Value == "" {
		return false
	}
	return hmac.Equal([]byte(r.PostForm.Get("csrf")), []byte(signinCSRF(c.Value)))
}

// clientAddr returns the address a request is counted under (DESIGN §5.6.6): the
// connection's, or, when the server runs behind a proxy (--behind-proxy), the last
// X-Forwarded-For entry, the one the proxy adds. Without the flag a client's X-Forwarded-For
// is ignored, so it cannot choose its own address. This assumes exactly one proxy in front
// that sets or overwrites the header (DEPLOY.md). Behind a proxy with no usable entry it
// falls back to the connection's address, which is the proxy's: one shared budget, not none.
func (u *ui) clientAddr(r *http.Request) string {
	if u.cfg.BehindProxy {
		if v := r.Header.Values("X-Forwarded-For"); len(v) > 0 {
			parts := strings.Split(strings.Join(v, ","), ",")
			if last := strings.TrimSpace(parts[len(parts)-1]); last != "" {
				return last
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// passwordSignin is POST /ui/signin of a server with accounts, after the origin and the body
// checks (DESIGN §5.6.4, step 1). It checks the sign-in CSRF value, then calls
// core's UserSignIn with the address, and answers:
//
//   - a good sign-in: the session cookie is set, the sign-in cookie is cleared, and the
//     browser is sent to the dashboard, or to the forced password change for a one-time
//     password (303);
//   - the one refusal: 401 with the one fixed message;
//   - the per-address throttle: 429 with Retry-After, before any hashing;
//   - a busy gate or slot: 503 with Retry-After 5;
//   - a store failure: 500, with the cause in the log and not on the page.
//
// No answer, log line or error repeats the username or the password.
func (u *ui) passwordSignin(w http.ResponseWriter, r *http.Request) {
	if !u.signinCSRFOK(r) {
		u.fail(w, http.StatusForbidden, msgFormRefused)
		return
	}
	res, err := u.cfg.Accounts.UserSignIn(r.Context(), core.UserSignInRequest{
		Username:      r.PostForm.Get("username"),
		Password:      r.PostForm.Get("password"),
		RemoteAddr:    u.clientAddr(r),
		PreviousToken: u.presented(r),
	})
	var throttled *core.ThrottledError
	switch {
	case err == nil:
		u.clearSigninCookie(w)
		u.setCookie(w, res.Token)
		next := pathRoot
		if res.User.MustChange {
			next = pathAccountPassword
		}
		http.Redirect(w, r, next, http.StatusSeeOther)
	case errors.As(err, &throttled):
		u.signinThrottled(w, throttled)
	case errors.Is(err, core.ErrSignInBusy):
		w.Header().Set("Retry-After", strconv.Itoa(core.SignInBusyRetryAfter))
		u.fail(w, http.StatusServiceUnavailable, msgBusy)
	case core.KindOf(err) == core.KindUnauthenticated:
		u.signinRefused(w, r, formPassword, core.SignInRefusedMessage)
	default:
		u.internal(w, r, err)
	}
}
