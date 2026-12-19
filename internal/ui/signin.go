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
// the key (DESIGN §5.5).
const (
	msgAgentKey   = "This is an agent key. The web UI signs in operator and viewer keys."
	msgKeyRefused = "The key was not accepted."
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
// the page sets a new sign-in CSRF cookie and carries its HMAC in both forms.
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
// value: fresh sets a new cookie (a page load), and otherwise the cookie the browser sent is
// kept, since the post that is being refused has just proved it. A browser that sent none gets a
// new one. A failure to make the cookie is answered as internal.
func (u *ui) renderSignin(w http.ResponseWriter, r *http.Request, status int, msg, failed string, fresh bool) {
	data := signinData{Accounts: u.cfg.Accounts != nil, Failed: failed}
	if data.Accounts {
		value := ""
		if c, err := r.Cookie(u.signinCookieName()); err == nil && !fresh {
			value = c.Value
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

// signinPost is POST /ui/signin. Its checks run in this order: the origin (there is no session
// yet, so no session check and no CSRF value), then the body, capped at 4 KiB. With password
// sign-in the form is the password form, handled by passwordSignin (DESIGN §5.6.4). A server
// without it, which only the tests build, has the one key form on this route and handles it by
// keySignin, as §5.5 did before the accounts; the key form of a server with accounts is
// POST /ui/signin/key.
func (u *ui) signinPost(w http.ResponseWriter, r *http.Request) {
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
	u.keySignin(w, r, nil)
}

// keySigninPost is POST /ui/signin/key, the key form of a server with password sign-in
// (DESIGN §5.6.4, Key sign-in). Its checks run in this order: the origin, the body (capped at
// 4 KiB), the sign-in CSRF value, then the per-address throttle, which counts this attempt
// before the key is looked up (§5.6.6: the window is shared with the password form). Over the
// limit is 429 with Retry-After, and nothing else is done. The slot stays counted as a failure
// unless a session is made: keySignin gives it back only for a good sign-in.
func (u *ui) keySigninPost(w http.ResponseWriter, r *http.Request) {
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
	u.keySignin(w, r, release)
}

// signinThrottled answers the per-address throttle: 429 with the Retry-After of the refusal, and
// a fixed message.
func (u *ui) signinThrottled(w http.ResponseWriter, t *core.ThrottledError) {
	w.Header().Set("Retry-After", strconv.Itoa(int(t.RetryAfter.Seconds())))
	u.fail(w, http.StatusTooManyRequests, msgThrottled)
}

// keySignin signs a key in, on a request whose checks have passed. The key is trimmed of white
// space at each end and checked by auth. An operator or viewer key makes a session, the browser's
// previous session is deleted, the cookie is set, the sign-in cookie is cleared, and the browser is
// sent to the dashboard; release, which is nil on a server with no throttle, is called then and only
// then, so every refusal and every error leaves the throttle slot counted. Any other key
// re-renders the form with the refusal, at 401, and leaves the browser's session as it was.
func (u *ui) keySignin(w http.ResponseWriter, r *http.Request, release func()) {
	key := strings.TrimSpace(r.PostForm.Get("key"))
	_, token, err := u.cfg.Sessions.SignIn(r.Context(), key, u.presented(r))
	switch {
	case err == nil:
		if release != nil {
			release()
		}
		if u.cfg.Accounts != nil {
			u.clearSigninCookie(w)
		}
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
