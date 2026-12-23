package ui

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/djm56/cairnbook/internal/auth"
	"github.com/djm56/cairnbook/internal/core"
)

// The password change page, GET and POST /ui/account/password (DESIGN §5.6.7, §5.6.8, §5.6.12).
// A user changes their own password: the form asks for the current password, the new one and its
// confirmation, and a session in the forced-change state (one that has just proved a one-time
// password) is asked for the new one and its confirmation only. The change itself, with its
// checks, its lock order and its audit rows, is core's PasswordChange; this file writes no
// password logic. It is the one route a forced-change session reaches besides sign-out and the
// static files.

// The fixed messages of the password change page. None carries a stored value or repeats what was
// typed.
const (
	msgSessionRequired  = "This needs a signed-in password session."
	msgPasswordMismatch = "The new password and its confirmation are different."
)

// changedQuery is the query a good normal change redirects with, so the page can say so. Only its
// exact value is read, so no other text can reach the page through it.
const changedQuery = "changed=yes"

// passwordPage is the data of the password change page. KeySession is set for a key session, which
// cannot change a password: the page then says to sign in with a password and shows no form.
// Forced is the forced-change state, whose form has no current-password field. Changed is the
// notice after a good change. CSRF is the session's value for the form's hidden field.
type passwordPage struct {
	KeySession bool
	Forced     bool
	Changed    bool
	CSRF       string
}

// accountPasswordPage is GET /ui/account/password. Any session reaches it, a forced-change one
// included (that is the page it is sent to). A key session gets a page that says to sign in with a
// password, and no form.
func (u *ui) accountPasswordPage(w http.ResponseWriter, r *http.Request) {
	s, ok := u.sessionForced(w, r)
	if !ok {
		return
	}
	u.renderPassword(w, r, s, http.StatusOK, "", r.URL.RawQuery == changedQuery)
}

// renderPassword writes the page with status. notice is a failure's fixed message, shown above the
// page, and changed adds the success notice. The header of a forced-change session is the bare
// one (name, role, sign-out): it reads no project list, since the session reaches no project page.
func (u *ui) renderPassword(w http.ResponseWriter, r *http.Request, s signedIn, status int, notice string, changed bool) {
	nav := &navView{Name: s.Key.Name, Role: roleLabel(s), Key: s.Kind != auth.SessionPassword, CSRF: csrfToken(s.token)}
	if !s.MustChange {
		nav = u.navFor(readerCtx(r, s, ""), s)
	}
	u.render(w, status, "account_password", view{
		Title: "Change your password", Nav: nav, Notice: notice,
		Page: passwordPage{
			KeySession: s.Kind != auth.SessionPassword, Forced: s.MustChange, Changed: changed, CSRF: csrfToken(s.token),
		},
	})
}

// accountForm wraps a POST of the account pages that a password session makes, in the order of
// DESIGN §5.5 (Sessions): the session (a forced-change one is let through, since the password
// change is its one route), the origin, the role, the body, the csrf value. The role step refuses
// a key session with 403 session_required, for a key of any scope: an own-account write needs a
// password session (§5.6.8, rule 13). A viewer's password session passes: the viewer exception
// of §5.6.8 lets a viewer change their own password.
func (u *ui) accountForm(h func(http.ResponseWriter, *http.Request, signedIn)) http.HandlerFunc {
	return u.accountChain(true, h)
}

// accountChain is accountForm's chain with the forced-change state chosen. With forcedOK a
// forced-change session is let through the session step (the password change); without it that
// session is sent to the password page with a 303, as every route but the password page does, so
// the own-key routes (ownKeyForm) never run for it.
func (u *ui) accountChain(forcedOK bool, h func(http.ResponseWriter, *http.Request, signedIn)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var s signedIn
		var ok bool
		if forcedOK {
			s, ok = u.sessionForced(w, r)
		} else {
			s, ok = u.session(w, r)
		}
		if !ok {
			return
		}
		if !u.originOK(r) {
			u.fail(w, http.StatusForbidden, msgFormRefused)
			return
		}
		if s.Kind != auth.SessionPassword {
			u.fail(w, http.StatusForbidden, msgSessionRequired)
			return
		}
		if !u.readForm(w, r, formBodyCap) {
			return
		}
		if !csrfOK(s.token, r.PostForm.Get("csrf")) {
			u.fail(w, http.StatusForbidden, msgFormRefused)
			return
		}
		h(w, r, s)
	}
}

// passwordChange is POST /ui/account/password, after accountForm's checks. The new password and its
// confirmation must match (a mismatch is 400 and nothing is sent to core). Core then makes the
// change, with the caller of callerFor and the session's own token, and answers:
//
//   - a good change: the cookie is set to the session's new token, and the browser goes to the
//     dashboard (a forced change) or back to this page with the notice (a normal one); core has
//     ended the user's other sessions;
//   - a refusal (a wrong current password, a locked or held account, a changed account): 403, with
//     the one fixed message of DESIGN §5.6.8, never which;
//   - a new password that breaks the policy: 400, with core's reason;
//   - an ended session: 403 session_required;
//   - a busy gate or slot: 503 with Retry-After 5;
//   - a store failure: 500, with the cause in the log and not on the page.
//
// The typed passwords are never logged, and no message repeats them.
func (u *ui) passwordChange(w http.ResponseWriter, r *http.Request, s signedIn) {
	f := r.PostForm
	if f.Get("new") != f.Get("confirm") {
		u.renderPassword(w, r, s, http.StatusBadRequest, msgPasswordMismatch, false)
		return
	}
	res, err := u.cfg.Passwords.PasswordChange(readerCtx(r, s, ""), core.PasswordChangeRequest{
		CurrentPassword: f.Get("current"),
		NewPassword:     f.Get("new"),
		SessionToken:    s.token,
		RemoteAddr:      u.clientAddr(r),
	})
	switch {
	case err == nil:
		u.passwordChanged(w, r, s, res)
	case errors.Is(err, core.ErrSignInBusy):
		w.Header().Set("Retry-After", strconv.Itoa(core.SignInBusyRetryAfter))
		u.fail(w, http.StatusServiceUnavailable, msgBusy)
	case core.KindOf(err) == core.KindRefused:
		u.renderPassword(w, r, s, http.StatusForbidden, core.PasswordRefusedMessage, false)
	case core.KindOf(err) == core.KindInvalid:
		u.renderPassword(w, r, s, http.StatusBadRequest, coreMessage(err), false)
	case core.KindOf(err) == core.KindSessionRequired:
		u.fail(w, http.StatusForbidden, msgSessionRequired)
	default:
		u.internal(w, r, err)
	}
}

// passwordChanged answers a good change. Core rotated the session's token, so the cookie is set to
// the new one; a result with no token means the session was not kept, and the browser is sent to
// sign-in with its cookie cleared.
func (u *ui) passwordChanged(w http.ResponseWriter, r *http.Request, s signedIn, res *core.PasswordChangeResult) {
	if res == nil || res.Token == "" {
		u.clearCookie(w)
		redirectToSignin(w, r)
		return
	}
	u.setCookie(w, res.Token)
	if s.MustChange {
		http.Redirect(w, r, pathRoot, http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, pathAccountPassword+"?"+changedQuery, http.StatusSeeOther)
}

// roleLabel is the role the header shows: the user's role for a password session (admin included),
// and the key's scope for a key session.
func roleLabel(s signedIn) string {
	if s.Kind == auth.SessionPassword {
		return s.Role
	}
	return string(s.Key.Scope)
}
