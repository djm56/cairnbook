package ui

import (
	"net/http"
	"slices"
)

// The settings page and the auto-refresh it sets (#324, D40). The setting is a per-browser
// preference, so an operator and a viewer both have the page and both may post it. It lives in one
// cookie, read on the server; app.js never reads a cookie. The cookie changes nothing but the
// refresh interval of the three pages in refreshPages.

// pathPrefs is the settings page and the POST that saves it. It is the browser's own settings, not
// a project's (pathSettings).
const pathPrefs = "/ui/settings"

// cookieRefresh is the name of the refresh cookie. It has no __Secure- prefix: it is not a session
// and carries no credential, only one of refreshValues.
const cookieRefresh = "cb_refresh"

// refreshMaxAge is how long the cookie lasts, one year, in seconds.
const refreshMaxAge = 365 * 24 * 60 * 60

// refreshOff is the value of the refresh field and the cookie for no refresh. Choosing it stores
// the cookie with this value, rather than deleting it, so a saved choice is a stored one and the
// form always shows what was saved.
const refreshOff = "off"

// refreshValues are the only values the refresh field and the cookie may hold: off, or an interval
// in seconds. Anything else is refused on save and read as off from the cookie.
var refreshValues = []string{refreshOff, "15", "30", "60"}

// refreshLabels are the words of each of refreshValues on the settings form, in the same order.
var refreshLabels = []string{"Off", "Every 15 seconds", "Every 30 seconds", "Every 60 seconds"}

// msgBadRefresh is the fixed message of a refresh value outside refreshValues. It never repeats
// the value.
const msgBadRefresh = "Refresh pages must be Off, or 15, 30 or 60 seconds."

// refreshOf returns the refresh interval of the request's cookie in seconds, as the text of one of
// "15", "30" and "60", or "" for off. A missing cookie, and a value that is not one of
// refreshValues, are both off: the cookie is the browser's to send, so it is never trusted.
func refreshOf(r *http.Request) string {
	c, err := r.Cookie(cookieRefresh)
	if err != nil || c.Value == refreshOff || !slices.Contains(refreshValues, c.Value) {
		return ""
	}
	return c.Value
}

// prefsPage is the settings page: the choices of the refresh field, with the saved one selected,
// and whether the page was reached by a save.
type prefsPage struct {
	Options []option
	Saved   bool
}

// prefs shows the settings page to any signed-in key. The form shows the value of the refresh
// cookie, off when there is none. "?saved=1", which a save redirects to, adds the confirmation.
func (u *ui) prefs(w http.ResponseWriter, r *http.Request, s signedIn) {
	current := refreshOf(r)
	if current == "" {
		current = refreshOff
	}
	opts := make([]option, 0, len(refreshValues))
	for i, v := range refreshValues {
		opts = append(opts, option{Value: v, Label: refreshLabels[i], Selected: v == current})
	}
	ctx := readerCtx(r, s, "")
	u.render(w, http.StatusOK, "settings", view{
		Title: "Settings", Nav: u.navFor(ctx, s),
		Page: prefsPage{Options: opts, Saved: r.URL.Query().Get("saved") == "1"},
	})
}

// prefsSave saves the refresh choice in the cookie and redirects to the settings page with the
// saved flag (post, then redirect). A value outside refreshValues is 400 with a fixed message that
// does not repeat it, and no cookie is set. The cookie is HttpOnly, since no script reads it;
// SameSite=Lax; scoped to /ui; Secure on the same rule as the session cookie; and lasts a year.
func (u *ui) prefsSave(w http.ResponseWriter, r *http.Request, s signedIn) {
	v := r.PostForm.Get("refresh")
	if !slices.Contains(refreshValues, v) {
		u.pageFail(readerCtx(r, s, ""), w, s, http.StatusBadRequest, msgBadRefresh)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     cookieRefresh,
		Value:    v,
		Path:     "/ui",
		MaxAge:   refreshMaxAge,
		HttpOnly: true,
		Secure:   u.cfg.Secure,
		SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, pathPrefs+"?saved=1", http.StatusSeeOther)
}
