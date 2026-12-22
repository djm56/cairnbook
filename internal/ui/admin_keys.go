package ui

import (
	"net/http"
	"net/url"
	"strconv"

	"github.com/djm56/cairnbook/internal/core"
)

// The admin keys page and the audit trail (DESIGN §5.6.8, §5.6.9, §5.6.12): GET /ui/admin/keys with
// its revoke and reassign forms, and GET /ui/admin/events. The users pages are in admin.go.

// keysDone maps the whole query of a redirect after a good key action to the notice it shows. Only
// these exact queries are read, so no other text can reach the page through the address.
var keysDone = map[string]string{
	"done=revoked": "The key was revoked. It stops working at its next call.",
	"done=moved": "The key was moved. Its value did not change: whoever held it still has it and can sign in " +
		"with it again. To cut them off, revoke the key and make a new one.",
}

// msgChooseOwner is the answer to a reassign form with no valid owner chosen.
const msgChooseOwner = "Choose the user who will own the key."

// adminKeyRow is one key as the admin page lists it. Owner is the owner's username, "" for a key
// with none. Live keys carry the addresses of their forms. Neither the key nor its hash is in a row.
type adminKeyRow struct {
	ID            int64
	Name          string
	Scope         string
	Owner         string
	OwnerID       int64
	OwnerDisabled bool
	Created       string
	LastUsed      string
	Revoked       string
	Live          bool
	RevokeAction  string
	MoveAction    string
}

// ownerOption is one user a key may be moved to: an enabled user, by id.
type ownerOption struct {
	ID    int64
	Label string
}

// adminKeysPage is the data of GET /ui/admin/keys. Owners are the enabled users, the only choices of
// a move (core still applies the creation matrix and the cap). Done is a good action's notice.
type adminKeysPage struct {
	Keys   []adminKeyRow
	Owners []ownerOption
	Done   string
	CSRF   string
}

// adminKeysGet is GET /ui/admin/keys.
func (u *ui) adminKeysGet(w http.ResponseWriter, r *http.Request, s signedIn) {
	u.renderKeys(w, r, s, http.StatusOK, "", keysDone[r.URL.RawQuery])
}

// renderKeys writes the keys page with status. notice is a failure's message and done a good
// action's, both fixed text or core's own. A failed read is adminFail's.
func (u *ui) renderKeys(w http.ResponseWriter, r *http.Request, s signedIn, status int, notice, done string) {
	ctx := readerCtx(r, s, "")
	keys, err := u.cfg.Admin.KeyListAll(ctx)
	if err != nil {
		u.adminFail(w, r, s, err)
		return
	}
	users, err := u.cfg.Admin.UserList(ctx)
	if err != nil {
		u.adminFail(w, r, s, err)
		return
	}
	page := adminKeysPage{Keys: make([]adminKeyRow, 0, len(keys)), Done: done, CSRF: csrfToken(s.token)}
	for _, us := range users {
		if !us.Disabled {
			page.Owners = append(page.Owners, ownerOption{ID: us.ID, Label: us.Username + " (" + us.Role + ")"})
		}
	}
	for _, k := range keys {
		row := adminKeyRow{
			ID: k.ID, Name: k.Name, Scope: k.Scope, Owner: k.OwnerUsername, OwnerID: k.OwnerID, OwnerDisabled: k.OwnerDisabled,
			Created: stamp(k.CreatedAt), LastUsed: stampPtr(k.LastUsedAt), Revoked: stampPtr(k.RevokedAt), Live: k.RevokedAt == nil,
		}
		if row.Live {
			base := pathAdminKeys + "/" + strconv.FormatInt(k.ID, 10)
			row.RevokeAction, row.MoveAction = base+"/revoke", base+"/reassign"
		}
		page.Keys = append(page.Keys, row)
	}
	u.render(w, status, "admin_keys", view{Title: "Keys", Nav: u.navFor(ctx, s), Notice: notice, Page: page})
}

// adminKeyRevoke is POST /ui/admin/keys/{id}/revoke, after adminForm's checks. A path id that is not
// a whole number above zero, a key that does not exist and a key already revoked are all the same
// 404 (core gives one not_found for the last two). A good revoke is a 303 back to the keys page.
func (u *ui) adminKeyRevoke(w http.ResponseWriter, r *http.Request, s signedIn) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		u.pageFail(readerCtx(r, s, ""), w, s, http.StatusNotFound, msgNotFound)
		return
	}
	err := u.cfg.Admin.KeyRevokeAny(readerCtx(r, s, ""), core.KeyRevokeAnyRequest{KeyID: id, RemoteAddr: u.clientAddr(r)})
	u.keyActionAnswered(w, r, s, err, "revoked")
}

// adminKeyReassign is POST /ui/admin/keys/{id}/reassign, after adminForm's checks. The form's owner
// field is a user id; none valid is 400 and core is not called. Core applies the creation matrix to
// the new owner's role, the cap of 25 and the rest, and a refusal is 409 with core's message. A good
// move is a 303 back to the keys page, which says that the key's value did not change.
func (u *ui) adminKeyReassign(w http.ResponseWriter, r *http.Request, s signedIn) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		u.pageFail(readerCtx(r, s, ""), w, s, http.StatusNotFound, msgNotFound)
		return
	}
	owner, ok := parseID(r.PostForm.Get("owner"))
	if !ok {
		u.renderKeys(w, r, s, http.StatusBadRequest, msgChooseOwner, "")
		return
	}
	err := u.cfg.Admin.KeyReassign(readerCtx(r, s, ""), core.KeyReassignRequest{KeyID: id, NewOwnerID: owner, RemoteAddr: u.clientAddr(r)})
	u.keyActionAnswered(w, r, s, err, "moved")
}

// keyActionAnswered answers the result of a revoke or a move. A good one is a 303 to the keys page
// with the fixed query of done, so a reload does not do it again. A refusal re-renders the page with
// core's message (409), an invalid call too (400), a key or user core does not find is the 404, and
// anything else is adminFail's.
func (u *ui) keyActionAnswered(w http.ResponseWriter, r *http.Request, s signedIn, err error, done string) {
	if err == nil {
		http.Redirect(w, r, pathAdminKeys+"?done="+done, http.StatusSeeOther)
		return
	}
	switch core.KindOf(err) {
	case core.KindInvalid:
		u.renderKeys(w, r, s, http.StatusBadRequest, coreMessage(err), "")
	case core.KindRefused:
		u.renderKeys(w, r, s, http.StatusConflict, coreMessage(err), "")
	case core.KindNotFound:
		u.pageFail(readerCtx(r, s, ""), w, s, http.StatusNotFound, msgNotFound)
	default:
		u.adminFail(w, r, s, err)
	}
}

// ---- the audit trail ----

// auditRow is one row of the audit trail as the page shows it. Detail is the row's JSON as stored:
// it is drawn as text, escaped by the template, and never marked safe.
type auditRow struct {
	When   string
	Actor  string
	Action string
	Target string
	Addr   string
	Detail string
}

// adminEventsPage is the data of GET /ui/admin/events. Pager is nil when the trail is empty. PastEnd
// is set when the page asked for is past the last one, and Requested is that number.
type adminEventsPage struct {
	Events    []auditRow
	Pager     *pager
	PastEnd   bool
	Requested int
}

// adminEvents is GET /ui/admin/events: the audit trail, newest first, 20 to a page, paged by number.
// A page parameter that is not a whole number from 1 up is 400.
func (u *ui) adminEvents(w http.ResponseWriter, r *http.Request, s signedIn) {
	ctx := readerCtx(r, s, "")
	page, ok := pageNumber(r.URL.Query().Get("page"))
	if !ok {
		u.pageFail(ctx, w, s, http.StatusBadRequest, msgBadPage)
		return
	}
	res, err := u.cfg.Admin.AccountEventList(ctx, core.AccountEventListRequest{Page: page})
	if err != nil {
		u.adminFail(w, r, s, err)
		return
	}
	out := adminEventsPage{
		Events:    make([]auditRow, 0, len(res.Events)),
		Pager:     newPager(page, res.Total, res.PerPage, "event", "events", pageHrefFunc(pathAdminEvents, url.Values{})),
		Requested: page,
	}
	out.PastEnd = out.Pager != nil && page > out.Pager.Pages
	for _, e := range res.Events {
		out.Events = append(out.Events, auditRowOf(e))
	}
	u.render(w, http.StatusOK, "admin_events", view{Title: "Audit trail", Nav: u.navFor(ctx, s), Page: out})
}

// auditRowOf turns core's event into the page's row. A user the event names that core could not give
// a name for is shown by id.
func auditRowOf(e core.AccountEventInfo) auditRow {
	actor := e.ActorKind
	if e.ActorKind == "user" {
		actor = nameOrID("user", e.ActorUsername, e.ActorUserID)
	}
	if e.ViaKeyID != 0 {
		actor += " via key #" + strconv.FormatInt(e.ViaKeyID, 10)
	}
	target := ""
	if e.TargetUserID != 0 || e.TargetUsername != "" {
		target = nameOrID("user", e.TargetUsername, e.TargetUserID)
	}
	if e.TargetKeyID != 0 {
		if target != "" {
			target += ", "
		}
		target += "key #" + strconv.FormatInt(e.TargetKeyID, 10)
	}
	return auditRow{When: stampSeconds(e.OccurredAt), Actor: actor, Action: e.Action, Target: target, Addr: e.RemoteAddr, Detail: e.Detail}
}

// nameOrID is name when there is one, else "<what> #<id>".
func nameOrID(what, name string, id int64) string {
	if name != "" {
		return name
	}
	return what + " #" + strconv.FormatInt(id, 10)
}
