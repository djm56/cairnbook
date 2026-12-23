package ui

import (
	"net/http"
	"strconv"

	"github.com/djm56/cairnbook/internal/auth"
	"github.com/djm56/cairnbook/internal/core"
)

// The account page and the own-key routes (DESIGN §5.6.3, §5.6.8, §5.5 route table):
//
//   - GET /ui/account: any session. A password session sees the user's name and role, a link to the
//     password change, the user's own keys, a make-key form and a revoke button for each live key.
//     A key session sees a note to sign in with a password, and no form.
//   - POST /ui/account/keys: makes an own key and shows it once, on the answer to the POST.
//   - POST /ui/account/keys/{id}/revoke: revokes an own key.
//
// The key rules (the creation matrix, the cap, the name, the audit events) are core's: this file
// asks core, and shows what core answers. A key session is refused at the role step of the form
// chain, and a forced-change session is sent to the password page by the session step.

// The paths of the account page and its key routes.
const (
	pathAccount          = "/ui/account"
	pathAccountKeys      = "/ui/account/keys"
	pathAccountKeyRevoke = "/ui/account/keys/{id}/revoke"
)

// accountPage is the data of the account page. KeySession is set for a key session, whose page is
// the note and nothing else. Username and Role are the signed-in user's. Keys are the user's own
// keys, ListFailed is set when they could not be read after a key was made (the new key is shown
// all the same, since it is shown once). Scopes are the scopes the user's role may make, with the
// one typed last selected; Label is the label typed last. NewKey is the key just made, set only on
// the answer to the POST that made it (not "Created": that name is a date in the page rows, and the
// date scan of no_scroll_test.go reads it as one). CSRF is the session's value for the forms' hidden field.
type accountPage struct {
	KeySession bool
	Username   string
	Role       string
	Keys       []keyRow
	ListFailed bool
	Scopes     []option
	Label      string
	NewKey     *createdKey
	CSRF       string
}

// keyRow is one own key as the page lists it: its stored name, scope, and times as the UI shows
// them. Live is set for a key not revoked, which is the only kind with a revoke button. Revoked is
// the time it was revoked. Neither the key nor its hash is ever in a row.
type keyRow struct {
	ID       int64
	Name     string
	Scope    string
	Created  string
	LastUsed string
	Live     bool
	Revoked  string
	Action   string
}

// createdKey is the key just made: its stored name and scope, and the plaintext. It is built from
// core's answer for the one response and kept nowhere.
type createdKey struct {
	Name  string
	Scope string
	Key   string
}

// accountPageGet is GET /ui/account. Any session reaches it (a forced-change one is sent to the
// password page by the session step). A key session gets the note.
func (u *ui) accountPageGet(w http.ResponseWriter, r *http.Request, s signedIn) {
	u.renderAccount(w, r, s, http.StatusOK, "", accountDraft{}, nil)
}

// accountDraft is what a failed make-key form keeps: the typed label and the chosen scope.
type accountDraft struct {
	Label, Scope string
}

// renderAccount writes the account page with status. notice is a failure's message, shown above the
// page; draft is what the make-key form keeps; created is the key just made, or nil. For a key
// session it writes the note, and reads nothing from core. Otherwise it reads the user's own keys:
// a failed read is answered by accountFail, except after a key was made, where the page is still
// written with ListFailed set so that the one-time key is not lost. A page with a new key is sent
// no-store (every UI answer is; this says so for the one page that must not be kept).
func (u *ui) renderAccount(w http.ResponseWriter, r *http.Request, s signedIn, status int, notice string, draft accountDraft, created *core.KeyCreated) {
	ctx := readerCtx(r, s, "")
	page := accountPage{CSRF: csrfToken(s.token), Label: draft.Label}
	if s.Kind != auth.SessionPassword {
		page.KeySession = true
		u.render(w, status, "account", view{Title: "Your account", Nav: u.navFor(ctx, s), Notice: notice, Page: page})
		return
	}
	page.Username, page.Role = s.Username, s.Role
	page.Scopes = optionsOf(draft.Scope, "", core.AllowedKeyScopes(s.Role)...)
	keys, err := u.cfg.Keys.OwnKeyList(ctx)
	switch {
	case err == nil:
		page.Keys = keyRows(keys)
	case created != nil:
		u.log.Error("own key list failed after a key was made", "path", LogValue(r.URL.Path), "cause", u.redacted(err))
		page.ListFailed = true
	default:
		u.accountFail(w, r, s, err)
		return
	}
	if created != nil {
		page.NewKey = &createdKey{Name: created.Name, Scope: created.Scope, Key: created.Key}
		w.Header().Set("Cache-Control", "no-store")
	}
	u.render(w, status, "account", view{Title: "Your account", Nav: u.navFor(ctx, s), Notice: notice, Page: page})
}

// keyRows turns core's list into the page's rows. The revoke address of a live key is its own
// path, with the key's id.
func keyRows(keys []core.OwnKeyInfo) []keyRow {
	rows := make([]keyRow, 0, len(keys))
	for _, k := range keys {
		row := keyRow{
			ID: k.ID, Name: k.Name, Scope: k.Scope, Created: stamp(k.CreatedAt), LastUsed: stampPtr(k.LastUsedAt),
			Live: k.RevokedAt == nil, Revoked: stampPtr(k.RevokedAt),
		}
		if row.Live {
			row.Action = "/ui/account/keys/" + strconv.FormatInt(k.ID, 10) + "/revoke"
		}
		rows = append(rows, row)
	}
	return rows
}

// accountFail answers a failed core call of the account routes that no page message covers: a
// session that has ended is 403 session_required, and any other kind is pageError's (404, 400,
// 409, or internal with the cause in the log).
func (u *ui) accountFail(w http.ResponseWriter, r *http.Request, s signedIn, err error) {
	if core.KindOf(err) == core.KindSessionRequired {
		u.fail(w, http.StatusForbidden, msgSessionRequired)
		return
	}
	u.pageError(readerCtx(r, s, ""), w, r, s, err)
}

// ownKeyForm is accountForm for the own-key routes: the same chain (session, origin, role, body,
// csrf), except that a forced-change session is sent to the password page by the session step
// instead of being let through. A key session is 403 session_required at the role step, and a
// viewer's password session passes (the viewer exception of DESIGN §5.6.8).
func (u *ui) ownKeyForm(h func(http.ResponseWriter, *http.Request, signedIn)) http.HandlerFunc {
	return u.accountChain(false, h)
}

// ownKeyCreate is POST /ui/account/keys, after ownKeyForm's checks. It asks core to make the key
// from the label and the scope, and answers:
//
//   - a good make: 200, the account page with the new key shown once. The key is in this answer and
//     nowhere else: there is no redirect, so no address carries it, a reload asks the browser to post
//     the form again and so makes a second key, and nothing is stored to show it later (DESIGN
//     §5.6.3);
//   - an invalid label or scope: 400, with core's message;
//   - a refusal (a scope the role may not make, the cap of 25, a name taken): 409, with core's
//     message, and the form kept;
//   - an ended session: 403 session_required;
//   - a store failure: 500, with the cause in the log and not on the page.
//
// The key is never logged: core's errors hold none, and the response is the only place it is put.
func (u *ui) ownKeyCreate(w http.ResponseWriter, r *http.Request, s signedIn) {
	f := r.PostForm
	draft := accountDraft{Label: f.Get("label"), Scope: f.Get("scope")}
	res, err := u.cfg.Keys.OwnKeyCreate(readerCtx(r, s, ""), core.OwnKeyCreateRequest{
		Label: draft.Label, Scope: draft.Scope, RemoteAddr: u.clientAddr(r),
	})
	if err == nil {
		u.renderAccount(w, r, s, http.StatusOK, "", accountDraft{}, res)
		return
	}
	switch core.KindOf(err) {
	case core.KindInvalid:
		u.renderAccount(w, r, s, http.StatusBadRequest, coreMessage(err), draft, nil)
	case core.KindRefused:
		u.renderAccount(w, r, s, http.StatusConflict, coreMessage(err), draft, nil)
	default:
		u.accountFail(w, r, s, err)
	}
}

// ownKeyRevoke is POST /ui/account/keys/{id}/revoke, after ownKeyForm's checks. A path id that is
// not a whole number above zero, a key that does not exist, a key of another user and a key
// already revoked are all the same 404 with the one fixed message, so the page does not say
// whether an id exists for someone else (core gives one not_found for the last three). A good
// revoke goes back to the account page with a 303. The page does not echo the id.
func (u *ui) ownKeyRevoke(w http.ResponseWriter, r *http.Request, s signedIn) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		u.pageFail(readerCtx(r, s, ""), w, s, http.StatusNotFound, msgNotFound)
		return
	}
	err := u.cfg.Keys.OwnKeyRevoke(readerCtx(r, s, ""), core.OwnKeyRevokeRequest{KeyID: id, RemoteAddr: u.clientAddr(r)})
	switch {
	case err == nil:
		http.Redirect(w, r, pathAccount, http.StatusSeeOther)
	case core.KindOf(err) == core.KindNotFound:
		u.pageFail(readerCtx(r, s, ""), w, s, http.StatusNotFound, msgNotFound)
	default:
		u.accountFail(w, r, s, err)
	}
}
