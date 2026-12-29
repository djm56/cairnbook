package ui

import (
	"net/http"
	"strings"

	"github.com/djm56/cairnbook/internal/addons"
	"github.com/djm56/cairnbook/internal/core"
)

// The Admin > Add-ons page (CONTRACT §9 item 93, PLAN M6.8 item 1 and D49, DESIGN §10.3). It lists the
// add-ons compiled into the build, each with an on and off switch and the form for the settings its
// schema declares. Like the other /ui/admin pages it is for an admin's password session only (adminPage
// and adminForm: a key of any scope is 403 session_required, another role 403 admin_only), and it asks
// core for every rule: these handlers carry the choices and show the answer. The paths are with the
// other admin paths in admin.go.

// settingPrefix is the front of the form name of a setting, so that a setting called "csrf" or "confirm"
// cannot be mistaken for the form's own fields.
const settingPrefix = "set-"

// addonDone maps the whole query of a redirect after a good change to its notice, as userDone does. Only
// these exact queries are read, so no other text can reach the page through the address.
var addonDone = map[string]string{
	"done=enable":   "The add-on was turned on.",
	"done=disable":  "The add-on was turned off. Its settings and data were kept.",
	"done=settings": "The settings were saved.",
	"done=resume":   "The job was resumed. It runs again one interval from now.",
}

// addonField is one setting as the form draws it. ID is the field's id, Name its form name, and Kind one
// of "text", "bool" or "int". Value is the text in the field; Checked is a switch that is on. Min and Max
// bound an int, and MaxLen a text.
type addonField struct {
	ID, Name, Label, Help, Kind, Value string
	Checked                            bool
	Min, Max, MaxLen                   int
}

// addonCard is one add-on as the page shows it. Updated and UpdatedBy are "" for an add-on nobody changed.
// Paused is set when the add-on's job is paused: PausedAt is when, PausedFailures how many runs in a row
// failed and PausedError the stored (redacted) text of the last failure, "" for none.
type addonCard struct {
	Key, Name, Description string
	Network                bool
	Job, JobText, Panel    string
	Enabled, Active        bool
	Updated, UpdatedBy     string
	Fields                 []addonField
	Paused                 bool
	PausedAt, PausedError  string
	PausedFailures         int
}

// addonUnknownRow is a stored row that no add-on of this build owns.
type addonUnknownRow struct {
	Key     string
	Enabled bool
	Updated string
}

// adminAddonsPage is the data of GET /ui/admin/addons. ForcedOff is set while CAIRNBOOK_ADDONS=off holds
// every add-on off, and then the switches are drawn disabled. Done is a good change's notice.
type adminAddonsPage struct {
	Cards     []addonCard
	Unknown   []addonUnknownRow
	ForcedOff bool
	Done      string
	CSRF      string
}

// adminAddons is GET /ui/admin/addons.
func (u *ui) adminAddons(w http.ResponseWriter, r *http.Request, s signedIn) {
	u.renderAdminAddons(w, r, s, http.StatusOK, "", addonDone[r.URL.RawQuery])
}

// renderAdminAddons writes the Add-ons page with status. notice is a failure's message and done a good
// change's, both fixed text. A failed read is adminFail's.
func (u *ui) renderAdminAddons(w http.ResponseWriter, r *http.Request, s signedIn, status int, notice, done string) {
	ctx := readerCtx(r, s, "")
	list, err := u.cfg.Admin.AddonList(ctx)
	if err != nil {
		u.adminFail(w, r, s, err)
		return
	}
	paused, err := u.cfg.Admin.AddonJobsPaused(ctx)
	if err != nil {
		u.adminFail(w, r, s, err)
		return
	}
	pausedBy := make(map[string]core.PausedJob, len(paused))
	for _, p := range paused {
		pausedBy[p.AddonKey] = p
	}
	page := adminAddonsPage{
		Cards: make([]addonCard, 0, len(list.Addons)), Unknown: make([]addonUnknownRow, 0, len(list.Unknown)),
		ForcedOff: list.ForcedOff, Done: done, CSRF: csrfToken(s.token),
	}
	for _, a := range list.Addons {
		card := addonCard{
			Key: a.Key, Name: a.Name, Description: a.Description, Network: a.Network,
			Job: a.Job, JobText: a.JobText, Panel: a.Panel, Enabled: a.Enabled, Active: a.Active,
			Updated: stampPtr(a.UpdatedAt), UpdatedBy: a.UpdatedBy,
		}
		if p, ok := pausedBy[a.Key]; ok {
			card.Paused, card.PausedAt, card.PausedFailures, card.PausedError = true, stamp(p.PausedAt), p.Failures, p.LastError
		}
		for _, sv := range a.Settings {
			card.Fields = append(card.Fields, addonField{
				ID: "s-" + a.Key + "-" + sv.Key, Name: settingPrefix + sv.Key, Label: sv.Label, Help: sv.Help,
				Kind: string(sv.Kind), Value: sv.Value, Checked: sv.Kind == addons.SettingBool && sv.Value == "true",
				Min: sv.Min, Max: sv.Max, MaxLen: fieldMaxLen(sv.Setting),
			})
		}
		page.Cards = append(page.Cards, card)
	}
	for _, k := range list.Unknown {
		page.Unknown = append(page.Unknown, addonUnknownRow{Key: k.Key, Enabled: k.Enabled, Updated: stamp(k.UpdatedAt)})
	}
	u.render(w, status, "admin_addons", view{Title: "Add-ons", Nav: u.navFor(ctx, s), Notice: notice, Page: page})
}

// fieldMaxLen is the length limit a text field draws, the schema's or the default; 0 for other kinds.
func fieldMaxLen(s addons.Setting) int {
	if s.Kind != addons.SettingText {
		return 0
	}
	if s.MaxLen > 0 {
		return s.MaxLen
	}
	return addons.DefaultTextLen
}

// adminAddonEnable is POST /ui/admin/addons/{key}/enable, after adminForm's checks.
func (u *ui) adminAddonEnable(w http.ResponseWriter, r *http.Request, s signedIn) {
	u.addonSwitch(w, r, s, true)
}

// adminAddonDisable is POST /ui/admin/addons/{key}/disable, after adminForm's checks.
func (u *ui) adminAddonDisable(w http.ResponseWriter, r *http.Request, s signedIn) {
	u.addonSwitch(w, r, s, false)
}

// addonSwitch is the body of the enable and disable handlers. A good change is a 303 to the page with a
// fixed notice, so a reload does not do it again.
func (u *ui) addonSwitch(w http.ResponseWriter, r *http.Request, s signedIn, on bool) {
	err := u.cfg.Admin.AddonSet(readerCtx(r, s, ""), core.AddonSetRequest{
		Key: r.PathValue("key"), Enabled: on, RemoteAddr: u.clientAddr(r),
	})
	done := "disable"
	if on {
		done = "enable"
	}
	u.addonAnswered(w, r, s, err, done)
}

// adminAddonSettings is POST /ui/admin/addons/{key}/settings, after adminForm's checks. Each form field
// whose name starts with settingPrefix is one setting; core checks every value against the schema and
// refuses a name the schema does not declare. A good save is a 303 to the page with a fixed notice.
func (u *ui) adminAddonSettings(w http.ResponseWriter, r *http.Request, s signedIn) {
	values := map[string]string{}
	for name, v := range r.PostForm {
		if key, ok := strings.CutPrefix(name, settingPrefix); ok && len(v) > 0 {
			values[key] = v[0]
		}
	}
	err := u.cfg.Admin.AddonSettingsSet(readerCtx(r, s, ""), core.AddonSettingsRequest{
		Key: r.PathValue("key"), Values: values, RemoteAddr: u.clientAddr(r),
	})
	u.addonAnswered(w, r, s, err, "settings")
}

// adminAddonResume is POST /ui/admin/addons/{key}/resume-job, after adminForm's checks. Core resumes the
// paused job of the add-on, or refuses (it is not paused, no job, add-ons forced off). A good resume is a
// 303 to the page with a fixed notice.
func (u *ui) adminAddonResume(w http.ResponseWriter, r *http.Request, s signedIn) {
	err := u.cfg.Admin.AddonJobResume(readerCtx(r, s, ""), core.AddonJobResumeRequest{
		Key: r.PathValue("key"), RemoteAddr: u.clientAddr(r),
	})
	u.addonAnswered(w, r, s, err, "resume")
}

// addonAnswered answers the result of a change: a 303 on success, 400 for an invalid one and 409 for a
// refused one, each with core's message and the page, 404 for an add-on this build does not have, and
// anything else is adminFail's.
func (u *ui) addonAnswered(w http.ResponseWriter, r *http.Request, s signedIn, err error, done string) {
	if err == nil {
		http.Redirect(w, r, pathAdminAddons+"?done="+done, http.StatusSeeOther)
		return
	}
	switch core.KindOf(err) {
	case core.KindInvalid:
		u.renderAdminAddons(w, r, s, http.StatusBadRequest, coreMessage(err), "")
	case core.KindRefused:
		u.renderAdminAddons(w, r, s, http.StatusConflict, coreMessage(err), "")
	case core.KindNotFound:
		u.pageFail(readerCtx(r, s, ""), w, s, http.StatusNotFound, msgNotFound)
	default:
		u.adminFail(w, r, s, err)
	}
}
