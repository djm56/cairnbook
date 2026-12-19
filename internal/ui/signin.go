package ui

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/djm56/cairnbook/internal/auth"
	"github.com/djm56/cairnbook/internal/core"
)

// The sign-in messages. They are fixed text: none repeats what was typed, and none names
// the key (DESIGN §5.5). They are core's, so the key route shows what core.KeySignIn refused
// with and the key-only form shows the same words.
const (
	msgAgentKey   = core.KeyAgentMessage
	msgKeyRefused = core.KeyRefusedMessage
)

// pathSigninKey is the key form's route (DESIGN §5.6.4, §5.6.12): the transition path, removed
// at M8. It sits under pathSignin, so the sign-in CSRF cookie (Path=/ui/signin) reaches it.
const pathSigninKey = "/ui/signin/key"

// The forms of the sign-in page, as signinData.Failed names the one a refusal belongs to.
const (
	formPassword = "password"
	formKey      = "key"
)

// signinData is the data of the sign-in page. Accounts is set when the server has password
// sign-in: the page then holds both forms (DESIGN §5.6.4), each with the hidden csrf field CSRF,
// and Failed names the form a refusal message belongs to. Without it the page is the one key
// form of §5.5, with no csrf field.
type signinData struct {
	Accounts bool
	CSRF     string
	Failed   string
}

// signinPage shows the sign-in page. A browser that already holds a live session is sent
// to the dashboard instead, or to the password change when the session is in the forced-change
// state (DESIGN §5.6.5). A failure of the store is answered as internal. With password sign-in
// the page sets the sign-in CSRF cookie, and carries its HMAC in both forms: a well-formed cookie
// the browser already holds keeps its value (and gets a new Max-Age), so a second tab does not
// break the form of the first; a browser with none, or a malformed one, gets a new one.
func (u *ui) signinPage(w http.ResponseWriter, r *http.Request) {
	if token := u.presented(r); token != "" {
		s, err := u.cfg.Sessions.Check(r.Context(), token)
		switch {
		case err == nil && s.MustChange:
			http.Redirect(w, r, pathAccountPassword, http.StatusSeeOther)
			return
		case err == nil:
			http.Redirect(w, r, pathRoot, http.StatusSeeOther)
			return
		case !isNoSession(err):
			u.internal(w, r, err)
			return
		}
	}
	u.renderSignin(w, r, http.StatusOK, "", "", true)
}

// renderSignin writes the sign-in page with status. msg is a refusal's fixed text and failed the
// form it belongs to ("" for none). With password sign-in the forms carry the sign-in CSRF
// value, derived from the cookie the browser sent when it is well formed (32 bytes in unpadded
// base64url): a post that is being refused has just proved it, and a page load must not
// replace the cookie another open tab's form depends on. pageLoad says the page is a load and
// not a refusal: the cookie it keeps is sent again, so its 30 minutes start over. A browser that
// sent none, or a malformed one, gets a new cookie. A failure to make the cookie is answered as
// internal.
func (u *ui) renderSignin(w http.ResponseWriter, r *http.Request, status int, msg, failed string, pageLoad bool) {
	data := signinData{Accounts: u.cfg.Accounts != nil, Failed: failed}
	if data.Accounts {
		value := ""
		if c, err := r.Cookie(u.signinCookieName()); err == nil && wellFormedSigninCookie(c.Value) {
			value = c.Value
			if pageLoad {
				http.SetCookie(w, u.signinCookie(value, signinCookieMaxAge))
			}
		}
		if value == "" {
			var err error
			if value, err = u.issueSigninCookie(w); err != nil {
				u.internal(w, r, err)
				return
			}
		}
		data.CSRF = signinCSRF(value)
	}
	u.render(w, status, "signin", view{Title: "Sign in", Message: msg, Page: data})
}

// forcedSessionSent sends a browser that presents a live session in the forced-change state to
// the password change, 303, and reports true: the request does no sign-in work (DESIGN §5.6.5:
// such a session reaches the password page, sign-out and static files only, and every other path
// is a 303 there). It is the first step of both sign-in posts, as the session check is the first
// of every other route's checks (§5.5: session, origin, role, body, csrf), so a forced session
// takes no throttle slot and no lookup. A browser with no session, an ended one, or a live one
// that is not forced is not sent anywhere and gets false. A failure of the store is answered as
// internal and also reports true, since the request is over.
func (u *ui) forcedSessionSent(w http.ResponseWriter, r *http.Request) bool {
	token := u.presented(r)
	if token == "" {
		return false
	}
	s, err := u.cfg.Sessions.Check(r.Context(), token)
	switch {
	case err == nil && s.MustChange:
		http.Redirect(w, r, pathAccountPassword, http.StatusSeeOther)
		return true
	case err == nil, isNoSession(err):
		return false
	}
	u.internal(w, r, err)
	return true
}

// signinPost is POST /ui/signin. Its checks run in this order: a forced-change session is sent
// to the password change (forcedSessionSent), then the origin (there is no session to check, so
// no session CSRF value), then the body, capped at 4 KiB. With password sign-in the form is the
// password form, handled by passwordSignin (DESIGN §5.6.4). A server without it, which only the
// tests build, has the one key form on this route and handles it by keySignin, as §5.5 did before
// the accounts; the key form of a server with accounts is POST /ui/signin/key.
func (u *ui) signinPost(w http.ResponseWriter, r *http.Request) {
	if u.forcedSessionSent(w, r) {
		return
	}
	if !u.originOK(r) {
		u.fail(w, http.StatusForbidden, msgFormRefused)
		return
	}
	if !u.readForm(w, r, signinBodyCap) {
		return
	}
	if u.cfg.Accounts != nil {
		u.passwordSignin(w, r)
		return
	}
	u.keySignin(w, r)
}

// keySigninPost is POST /ui/signin/key, the key form of a server with password sign-in
// (DESIGN §5.6.4, Key sign-in). Its checks run in this order: a forced-change session is sent
// to the password change (forcedSessionSent), the origin, the body (capped at 4 KiB), the
// sign-in CSRF value, then the per-address throttle, which counts this attempt before the key is
// looked up (§5.6.6: the window is shared with the password form). Over the limit is 429 with
// Retry-After, and nothing else is done. The key is then signed in by core.KeySignIn, which
// writes the signin.key_success event of a good sign-in. The slot stays counted as a failure
// unless a session is made: it is given back only for a good sign-in. Every key core refuses is
// 401 with the fixed message of its kind, and any other error is 500 with the cause in the log.
func (u *ui) keySigninPost(w http.ResponseWriter, r *http.Request) {
	if u.forcedSessionSent(w, r) {
		return
	}
	if !u.originOK(r) {
		u.fail(w, http.StatusForbidden, msgFormRefused)
		return
	}
	if !u.readForm(w, r, signinBodyCap) {
		return
	}
	if !u.signinCSRFOK(r) {
		u.fail(w, http.StatusForbidden, msgFormRefused)
		return
	}
	release, err := u.cfg.Accounts.ReserveKeySignIn(u.clientAddr(r))
	var throttled *core.ThrottledError
	switch {
	case errors.As(err, &throttled):
		u.signinThrottled(w, throttled)
		return
	case err != nil:
		u.internal(w, r, err)
		return
	}
	res, err := u.cfg.Accounts.KeySignIn(r.Context(), core.KeySignInRequest{
		Key:           strings.TrimSpace(r.PostForm.Get("key")),
		RemoteAddr:    u.clientAddr(r),
		PreviousToken: u.presented(r),
	})
	var refusal *core.Error
	switch {
	case err == nil:
		release()
		u.clearSigninCookie(w)
		u.setCookie(w, res.Token)
		http.Redirect(w, r, pathRoot, http.StatusSeeOther)
	case errors.As(err, &refusal) && refusal.Kind == core.KindRefused:
		msg := msgKeyRefused
		if refusal.Message == core.KeyAgentMessage {
			msg = msgAgentKey
		}
		u.signinRefused(w, r, formKey, msg)
	default:
		u.internal(w, r, err)
	}
}

// signinThrottled answers the per-address throttle: 429 with the Retry-After of the refusal, and
// a fixed message.
func (u *ui) signinThrottled(w http.ResponseWriter, t *core.ThrottledError) {
	w.Header().Set("Retry-After", strconv.Itoa(int(t.RetryAfter.Seconds())))
	u.fail(w, http.StatusTooManyRequests, msgThrottled)
}

// keySignin signs a key in on the one key form of a server with no accounts, which only the tests
// build (§5.5 as it stood before the accounts), on a request whose checks have passed. It goes
// through auth directly and writes no audit event: the audit trail is the accounts' (DESIGN
// §5.6.9), so a server that serves real users has the key route, keySigninPost, which goes through
// core.KeySignIn. The key is trimmed of white space at each end and checked by auth. An operator
// or viewer key makes a session, the browser's previous session is deleted, the cookie is set, and
// the browser is sent to the dashboard. Any other key re-renders the form with the refusal, at
// 401, and leaves the browser's session as it was.
func (u *ui) keySignin(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimSpace(r.PostForm.Get("key"))
	_, token, err := u.cfg.Sessions.SignIn(r.Context(), key, u.presented(r))
	switch {
	case err == nil:
		u.setCookie(w, token)
		http.Redirect(w, r, pathRoot, http.StatusSeeOther)
	case errors.Is(err, auth.ErrAgentKey):
		u.signinRefused(w, r, formKey, msgAgentKey)
	case errors.Is(err, auth.ErrUnauthenticated):
		u.signinRefused(w, r, formKey, msgKeyRefused)
	default:
		u.internal(w, r, err)
	}
}

// signinRefused re-renders the sign-in page with a refusal, at 401. failed is the form the message
// belongs to. The forms are empty: what was typed is never shown back.
func (u *ui) signinRefused(w http.ResponseWriter, r *http.Request, failed, msg string) {
	u.renderSignin(w, r, http.StatusUnauthorized, msg, failed, false)
}
