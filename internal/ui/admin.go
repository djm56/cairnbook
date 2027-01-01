package ui

import (
	"net/http"
	"strconv"
	"time"

	"github.com/djm56/cairnbook/internal/auth"
	"github.com/djm56/cairnbook/internal/core"
)

// The admin pages, /ui/admin (DESIGN §5.6.8, §5.6.12): users here, keys and the audit trail in
// admin_keys.go. Every route runs at the role step of §5.5's order. A key session is 403
// session_required, a password session whose user is not an admin is 403 admin_only, and no session
// is the 303 to sign-in. The UI reads no Authorization header, so a key presented that way is a
// request with no session. The rules of each action (the last-admin rule, the creation matrix, the
// audit events, what a disable or a role change ends) are core's: these handlers ask core and show
// what it answers. Core checks the caller again on every call.

// The paths of the admin pages and their forms.
const (
	pathAdminUsers       = "/ui/admin/users"
	pathAdminUserNew     = "/ui/admin/users/new"
	pathAdminUser        = "/ui/admin/users/{id}"
	pathAdminUserRole    = "/ui/admin/users/{id}/role"
	pathAdminUserDisable = "/ui/admin/users/{id}/disable"
	pathAdminUserEnable  = "/ui/admin/users/{id}/enable"
	pathAdminUserReset   = "/ui/admin/users/{id}/reset"
	pathAdminKeys        = "/ui/admin/keys"
	pathAdminKeyRevoke   = "/ui/admin/keys/{id}/revoke"
	pathAdminKeyReassign = "/ui/admin/keys/{id}/reassign"
	pathAdminEvents      = "/ui/admin/events"

	// The Redact and Projects pages (admin_data.go).
	pathAdminRedact           = "/ui/admin/redact"
	pathAdminRedactFind       = "/ui/admin/redact/find"
	pathAdminRedactApply      = "/ui/admin/redact/apply"
	pathAdminRedactCheckpoint = "/ui/admin/redact/checkpoint"
	pathAdminProjects         = "/ui/admin/projects"
	pathAdminProjectArchive   = "/ui/admin/projects/{project}/archive"
	pathAdminProjectUnarchive = "/ui/admin/projects/{project}/unarchive"

	// The Add-ons page (admin_addons.go): the list, the switch of one add-on, and its settings.
	pathAdminAddons        = "/ui/admin/addons"
	pathAdminAddonEnable   = "/ui/admin/addons/{key}/enable"
	pathAdminAddonDisable  = "/ui/admin/addons/{key}/disable"
	pathAdminAddonSettings = "/ui/admin/addons/{key}/settings"
	// The write-only provider key of an add-on that makes network calls: set (or replace) it, and clear it.
	pathAdminAddonKeySet   = "/ui/admin/addons/{key}/key"
	pathAdminAddonKeyClear = "/ui/admin/addons/{key}/key/clear"
	pathAdminAddonResume   = "/ui/admin/addons/{key}/resume-job"
	// The AI review's "Test connection" (admin_addons.go).
	pathAdminAddonTest = "/ui/admin/addons/{key}/test"

	// pathAdminSystem is the System page (health.go). It is routed only when the UI has a Health.
	pathAdminSystem = "/ui/admin/system"

	// pathAdminReviewRuns is the AI review's run history (admin_review_runs.go), reached from its Add-ons card.
	pathAdminReviewRuns = "/ui/admin/ai-review/runs"
)

// roleAdmin is the role of an admin, as a session reports it.
const roleAdmin = "admin"

// The fixed messages of the admin pages. None carries a stored value or repeats what was typed.
const (
	msgAdminOnly = "This needs an admin."
	msgConfirm   = "Tick the box to confirm."
	// msgSelfReset is the answer to an admin who asks to reset their own password: core refuses it
	// too, and the page does not offer the button (DESIGN §5.6.7).
	msgSelfReset = "You cannot make a one-time password for yourself here. Change your password on your account page, with the current one."
)

// userDone maps the whole query of a redirect after a good user action to the notice it shows. Only
// these exact queries are read, so no other text can reach the page through the address.
var userDone = map[string]string{
	"done=role":    "The role was changed. Keys the new role does not allow were revoked, and the user's sessions were ended.",
	"done=disable": "The user was disabled. Their keys were revoked and their sessions were ended.",
	"done=enable":  "The user was enabled. No key or session was restored: they sign in and make new keys.",
}

// userRoles are the three roles a user may hold, in the order the forms offer them.
var userRoles = []string{roleAdmin, "operator", "viewer"}

// adminRole is the role step of every admin route: a key session of any scope is 403
// session_required and a password session of another role than admin is 403 admin_only. It answers
// the refusal and returns false, or returns true.
func (u *ui) adminRole(w http.ResponseWriter, s signedIn) bool {
	if s.Kind != auth.SessionPassword {
		u.fail(w, http.StatusForbidden, msgSessionRequired)
		return false
	}
	if s.Role != roleAdmin {
		u.fail(w, http.StatusForbidden, msgAdminOnly)
		return false
	}
	return true
}

// adminPage wraps a GET of the admin pages: the session (none is the 303 to sign-in, and a
// forced-change one is sent to the password page), then the role step. h runs only for an admin's
// password session.
func (u *ui) adminPage(h func(http.ResponseWriter, *http.Request, signedIn)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s, ok := u.session(w, r)
		if !ok || !u.adminRole(w, s) {
			return
		}
		h(w, r, s)
	}
}

// adminForm wraps a POST of the admin pages, in the order of DESIGN §5.5 (Sessions): the session,
// the origin, the role, the body, the csrf value. A refused check does not end the session, and
// core is not called.
func (u *ui) adminForm(h func(http.ResponseWriter, *http.Request, signedIn)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s, ok := u.session(w, r)
		if !ok {
			return
		}
		if !u.originOK(r) {
			u.fail(w, http.StatusForbidden, msgFormRefused)
			return
		}
		if !u.adminRole(w, s) {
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

// adminFail answers a failed core call of the admin routes that no page message covers: an ended
// session is 403 session_required, a caller who is no longer an admin is 403 admin_only, and any
// other kind is pageError's (404, 400, 409, or internal with the cause in the log).
func (u *ui) adminFail(w http.ResponseWriter, r *http.Request, s signedIn, err error) {
	switch core.KindOf(err) {
	case core.KindSessionRequired:
		u.fail(w, http.StatusForbidden, msgSessionRequired)
	case core.KindAdminOnly:
		u.fail(w, http.StatusForbidden, msgAdminOnly)
	default:
		u.pageError(readerCtx(r, s, ""), w, r, s, err)
	}
}

// stampSeconds formats a time as the audit trail shows it: UTC, to the second.
func stampSeconds(t time.Time) string {
	return t.UTC().Format("2006-01-02 15:04:05 UTC")
}

// userHref is the page of one user.
func userHref(id int64) string {
	return pathAdminUsers + "/" + strconv.FormatInt(id, 10)
}

// ---- the user list ----

// userRow is one user as the pages show them: name, role, and the state of the account. Locked is
// the end of a timed lock, "" when none is in force. Nothing secret is in it.
type userRow struct {
	ID         int64
	Name       string
	Role       string
	Href       string
	Created    string
	Disabled   bool
	Held       bool
	MustChange bool
	Locked     string
}

// userRowOf turns core's summary into the page's row.
func userRowOf(s core.UserSummary) userRow {
	return userRow{
		ID: s.ID, Name: s.Username, Role: s.Role, Href: userHref(s.ID), Created: stamp(s.CreatedAt),
		Disabled: s.Disabled, Held: s.Held, MustChange: s.MustChange, Locked: stampPtr(s.LockedUntil),
	}
}

// adminUsersPage is the data of GET /ui/admin/users.
type adminUsersPage struct {
	Users []userRow
}

// adminUsers is GET /ui/admin/users: every user, disabled ones included, with a link to each and
// to the make-a-user form.
func (u *ui) adminUsers(w http.ResponseWriter, r *http.Request, s signedIn) {
	ctx := readerCtx(r, s, "")
	users, err := u.cfg.Admin.UserList(ctx)
	if err != nil {
		u.adminFail(w, r, s, err)
		return
	}
	page := adminUsersPage{Users: make([]userRow, 0, len(users))}
	for _, us := range users {
		page.Users = append(page.Users, userRowOf(us))
	}
	u.render(w, http.StatusOK, "admin_users", view{Title: "Users", Nav: u.navFor(ctx, s), Page: page})
}

// ---- make a user ----

// newUserShown is the user just made: the name and role, and the one-time password. It is built
// from core's answer for the one response and kept nowhere.
type newUserShown struct {
	Href     string
	Username string
	Role     string
	Password string
	Expires  string
}

// adminNewUserPage is the data of the make-a-user form. Username and Roles keep what a failed form
// held; NewUser is set only on the answer to the POST that made the user (not "Created": that name
// is a date in the page rows, and the date scan of no_scroll_test.go reads it as one).
type adminNewUserPage struct {
	Username string
	Roles    []option
	NewUser  *newUserShown
	CSRF     string
}

// userDraft is what a failed make-a-user form keeps.
type userDraft struct {
	Username, Role string
}

// adminUserNewGet is GET /ui/admin/users/new: the form, with the least role chosen.
func (u *ui) adminUserNewGet(w http.ResponseWriter, r *http.Request, s signedIn) {
	u.renderNewUser(w, r, s, http.StatusOK, "", userDraft{}, nil)
}

// renderNewUser writes the make-a-user page with status. notice is a failure's message, draft is
// what the form keeps, and created is the user just made, or nil. A page with a one-time password
// is sent no-store (every UI answer is; this says so for the page that must not be kept).
func (u *ui) renderNewUser(w http.ResponseWriter, r *http.Request, s signedIn, status int, notice string, draft userDraft, created *core.UserCreated) {
	role := draft.Role
	if role == "" {
		role = "viewer" // the least role, so a slip makes the weaker account
	}
	page := adminNewUserPage{Username: draft.Username, Roles: optionsOf(role, "", userRoles...), CSRF: csrfToken(s.token)}
	if created != nil {
		page.NewUser = &newUserShown{
			Href: userHref(created.ID), Username: created.Username, Role: created.Role,
			Password: created.OneTimePassword, Expires: stamp(created.OneTimeExpiresAt),
		}
		w.Header().Set("Cache-Control", "no-store")
	}
	u.render(w, status, "admin_user_new", view{Title: "Make a user", Nav: u.navFor(readerCtx(r, s, ""), s), Notice: notice, Page: page})
}

// adminUserCreate is POST /ui/admin/users, after adminForm's checks. Core makes the user with a
// one-time password, and the answer is:
//
//   - a good make: 200, the page with the password shown once. There is no redirect, so no address
//     carries it, and nothing is stored to show it again. A reload would post the form again and
//     fail on the name, which is taken by then; the page says to open a fresh one instead;
//   - an invalid name or role: 400, with core's message and the form kept;
//   - a refusal (the name is taken): 409, with core's message and the form kept;
//   - an ended session or a caller who is not an admin: 403;
//   - a store failure: 500, with the cause in the log and not on the page.
//
// The password is never logged: core's errors hold none.
func (u *ui) adminUserCreate(w http.ResponseWriter, r *http.Request, s signedIn) {
	f := r.PostForm
	draft := userDraft{Username: f.Get("username"), Role: f.Get("role")}
	res, err := u.cfg.Admin.UserCreate(readerCtx(r, s, ""), core.UserCreateRequest{
		Username: draft.Username, Role: draft.Role, RemoteAddr: u.clientAddr(r),
	})
	if err == nil {
		u.renderNewUser(w, r, s, http.StatusOK, "", userDraft{}, res)
		return
	}
	switch core.KindOf(err) {
	case core.KindInvalid:
		u.renderNewUser(w, r, s, http.StatusBadRequest, coreMessage(err), draft, nil)
	case core.KindRefused:
		u.renderNewUser(w, r, s, http.StatusConflict, coreMessage(err), draft, nil)
	default:
		u.adminFail(w, r, s, err)
	}
}

// ---- one user ----

// resetShown is the one-time password a reset just made, with what the reset did. Username is ""
// when the user could not be read after the reset (the password is shown all the same).
type resetShown struct {
	Href          string
	Username      string
	Password      string
	Expires       string
	HoldLifted    bool
	SessionsEnded int64
}

// adminUserPage is the data of GET /ui/admin/users/{id}. Self is set for the signed-in admin's own
// row, which has no reset form. Roles are the three roles with the user's own selected. Done is a
// good action's notice. Reset is set only on the answer to the POST that reset the password.
// ListFailed is set when the user could not be read after a reset, so only the password shows.
type adminUserPage struct {
	User       userRow
	CreatedBy  string
	Self       bool
	Roles      []option
	Done       string
	Reset      *resetShown
	ListFailed bool
	CSRF       string
}

// adminUserGet is GET /ui/admin/users/{id}. An id that is not a whole number above zero, and a user
// that does not exist, are the same 404.
func (u *ui) adminUserGet(w http.ResponseWriter, r *http.Request, s signedIn) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		u.pageFail(readerCtx(r, s, ""), w, s, http.StatusNotFound, msgNotFound)
		return
	}
	u.renderUser(w, r, s, http.StatusOK, "", id, userDone[r.URL.RawQuery], nil)
}

// renderUser writes the page of user id with status. notice is a failure's message and done a good
// action's, both fixed text. reset is the password just made, or nil: the page is then sent
// no-store, and if the user cannot be read after the reset the page is still written with
// ListFailed set, so the one-time password is not lost. Any other failed read is adminFail's, and a
// user core does not list is a 404.
func (u *ui) renderUser(w http.ResponseWriter, r *http.Request, s signedIn, status int, notice string, id int64, done string, reset *core.PasswordResetResult) {
	ctx := readerCtx(r, s, "")
	page := adminUserPage{Self: id == s.UserID, Done: done, CSRF: csrfToken(s.token)}
	users, err := u.cfg.Admin.UserList(ctx)
	switch {
	case err == nil:
		names := make(map[int64]string, len(users))
		for _, us := range users {
			names[us.ID] = us.Username
		}
		var found *core.UserSummary
		for i := range users {
			if users[i].ID == id {
				found = &users[i]
			}
		}
		if found == nil {
			u.pageFail(ctx, w, s, http.StatusNotFound, msgNotFound)
			return
		}
		page.User = userRowOf(*found)
		page.Roles = optionsOf(found.Role, "", userRoles...)
		page.CreatedBy = "the server"
		if found.CreatedBy != 0 {
			page.CreatedBy = names[found.CreatedBy]
		}
	case reset != nil:
		u.log.Error("user list failed after a password was reset", "path", LogValue(r.URL.Path), "cause", u.redacted(err))
		page.ListFailed = true
	default:
		u.adminFail(w, r, s, err)
		return
	}
	if reset != nil {
		page.Reset = &resetShown{
			Href: userHref(id), Username: page.User.Name, Password: reset.OneTimePassword, Expires: stamp(reset.ExpiresAt),
			HoldLifted: reset.HoldLifted, SessionsEnded: reset.SessionsEnded,
		}
		w.Header().Set("Cache-Control", "no-store")
	}
	title := "User"
	if page.User.Name != "" {
		title = page.User.Name
	}
	u.render(w, status, "admin_user", view{Title: title, Nav: u.navFor(ctx, s), Notice: notice, Page: page})
}

// userActionAnswered answers the result of a role change, a disable or an enable of user id. A good
// one is a 303 to the user's page with the fixed query of done, so a reload does not do it again.
// An invalid or refused one re-renders the page with core's message (400, 409), a user core does not
// find is the 404, and anything else is adminFail's.
func (u *ui) userActionAnswered(w http.ResponseWriter, r *http.Request, s signedIn, id int64, err error, done string) {
	if err == nil {
		http.Redirect(w, r, userHref(id)+"?done="+done, http.StatusSeeOther)
		return
	}
	switch core.KindOf(err) {
	case core.KindInvalid:
		u.renderUser(w, r, s, http.StatusBadRequest, coreMessage(err), id, "", nil)
	case core.KindRefused:
		u.renderUser(w, r, s, http.StatusConflict, coreMessage(err), id, "", nil)
	case core.KindNotFound:
		u.pageFail(readerCtx(r, s, ""), w, s, http.StatusNotFound, msgNotFound)
	default:
		u.adminFail(w, r, s, err)
	}
}

// adminUserRole is POST /ui/admin/users/{id}/role, after adminForm's checks: it asks core to set the
// role in the form. Core refuses the role the user has, and a demotion of the last enabled admin.
func (u *ui) adminUserRole(w http.ResponseWriter, r *http.Request, s signedIn) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		u.pageFail(readerCtx(r, s, ""), w, s, http.StatusNotFound, msgNotFound)
		return
	}
	_, err := u.cfg.Admin.UserRoleSet(readerCtx(r, s, ""), core.UserRoleSetRequest{
		UserID: id, Role: r.PostForm.Get("role"), RemoteAddr: u.clientAddr(r),
	})
	u.userActionAnswered(w, r, s, id, err, "role")
}

// adminUserDisable is POST /ui/admin/users/{id}/disable, after adminForm's checks. The form must
// carry confirm=yes, else it is 400 and core is not called, since a disable revokes every key of the
// user. Core refuses the last enabled admin.
func (u *ui) adminUserDisable(w http.ResponseWriter, r *http.Request, s signedIn) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		u.pageFail(readerCtx(r, s, ""), w, s, http.StatusNotFound, msgNotFound)
		return
	}
	if r.PostForm.Get("confirm") != "yes" {
		u.renderUser(w, r, s, http.StatusBadRequest, msgConfirm, id, "", nil)
		return
	}
	_, err := u.cfg.Admin.UserDisable(readerCtx(r, s, ""), core.UserDisableRequest{UserID: id, RemoteAddr: u.clientAddr(r)})
	u.userActionAnswered(w, r, s, id, err, "disable")
}

// adminUserEnable is POST /ui/admin/users/{id}/enable, after adminForm's checks. The form must carry
// confirm=yes, else it is 400 and core is not called.
func (u *ui) adminUserEnable(w http.ResponseWriter, r *http.Request, s signedIn) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		u.pageFail(readerCtx(r, s, ""), w, s, http.StatusNotFound, msgNotFound)
		return
	}
	if r.PostForm.Get("confirm") != "yes" {
		u.renderUser(w, r, s, http.StatusBadRequest, msgConfirm, id, "", nil)
		return
	}
	err := u.cfg.Admin.UserEnable(readerCtx(r, s, ""), core.UserEnableRequest{UserID: id, RemoteAddr: u.clientAddr(r)})
	u.userActionAnswered(w, r, s, id, err, "enable")
}

// adminUserReset is POST /ui/admin/users/{id}/reset, after adminForm's checks. An admin's own id is
// refused here, with a clear message and without calling core (core refuses it too). The form must
// carry confirm=yes, else it is 400 and core is not called, since a reset ends the user's password. A
// good reset is a 200 with the new one-time password shown once on this answer: there is no redirect, nothing
// is stored to show it again, and the page says that a reload would reset the password again. Any
// other result is userActionAnswered's, with no redirect since a good one does not reach it.
func (u *ui) adminUserReset(w http.ResponseWriter, r *http.Request, s signedIn) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		u.pageFail(readerCtx(r, s, ""), w, s, http.StatusNotFound, msgNotFound)
		return
	}
	if id == s.UserID {
		u.renderUser(w, r, s, http.StatusConflict, msgSelfReset, id, "", nil)
		return
	}
	if r.PostForm.Get("confirm") != "yes" {
		u.renderUser(w, r, s, http.StatusBadRequest, msgConfirm, id, "", nil)
		return
	}
	res, err := u.cfg.Admin.UserPasswordReset(readerCtx(r, s, ""), core.UserPasswordResetRequest{UserID: id, RemoteAddr: u.clientAddr(r)})
	if err == nil {
		u.renderUser(w, r, s, http.StatusOK, "", id, "", res)
		return
	}
	u.userActionAnswered(w, r, s, id, err, "")
}
