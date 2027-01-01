package ui

import (
	"context"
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
	"done=enable":    "The add-on was turned on.",
	"done=disable":   "The add-on was turned off. Its settings and data were kept.",
	"done=settings":  "The settings were saved.",
	"done=key-set":   "The provider key was stored. It cannot be shown again.",
	"done=key-clear": "The provider key was removed.",
	"done=resume":    "The job was resumed. It runs again at its next scheduled time: one interval from now, or the next daily time.",
}

// selectAllField is the name of the button that saves the settings with every project ticked. Its value is the
// key of the setting, which the handler checks is a set of projects before it fills it.
const selectAllField = "select-all"

// secretField is the name of the provider key input of the key form.
const secretField = "secret"

// addonField is one setting as the form draws it. ID is the field's id, Name its form name, and Kind one
// of "text", "bool", "int", "choice" or "projects". Value is the text in the field; Checked is a switch that
// is on. Min and Max bound an int, and MaxLen a text. Options are the values of a choice, and Projects the
// projects of a set of projects, each ticked or not.
type addonField struct {
	ID, Name, Label, Help, Kind, Value string
	Key                                string
	Checked                            bool
	Min, Max, MaxLen                   int
	Options                            []string
	Projects                           []projectChoice
}

// projectChoice is one project as a tick box of a set of projects draws it.
type projectChoice struct {
	Name     string
	Archived bool
	Checked  bool
}

// addonCard is one add-on as the page shows it. Updated and UpdatedBy are "" for an add-on nobody changed.
// Enabled is the stored switch and Active is whether it would run now: an add-on can be on and not active, and
// WhyInactive says why in a fixed sentence ("" when it is active, or off). KeyState is one of core's KeyNotSet,
// KeySet and KeyNeedsKey, and KeyLast4 the last four characters of a stored key, "" for none; the key is in no
// field, here or in core.
// Paused is set when the add-on's job is paused: PausedAt is when, PausedFailures how many runs in a row
// failed and PausedError the stored (redacted) text of the last failure, "" for none.
type addonCard struct {
	Key, Name, Description string
	Network                bool
	Job, JobText, Panel    string
	Enabled, Active        bool
	WhyInactive            string
	Updated, UpdatedBy     string
	KeyState, KeyLast4     string
	Fields                 []addonField
	Paused                 bool
	PausedAt, PausedError  string
	PausedFailures         int
	// RunsHref is the link to the add-on's run history page, "" for an add-on that has none (only the AI review).
	RunsHref string
	// CanTest draws the "Test connection" button: the add-on has a connection test and the server has one to run.
	// Test is the result of the test just made, nil for none; it is set only on the answer to that POST.
	CanTest bool
	Test    *connTest
}

// connTest is the result of a connection test as the card shows it. Text is built by addons.ConnectionResult.Text
// from the result's class, so it holds nothing a provider sent; OK picks the style.
type connTest struct {
	OK   bool
	Text string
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
	u.renderAdminAddonsTest(w, r, s, status, notice, done, "", nil)
}

// renderAdminAddonsTest is renderAdminAddons with the result of a connection test shown on the card of the
// add-on testKey. A nil test shows none.
func (u *ui) renderAdminAddonsTest(w http.ResponseWriter, r *http.Request, s signedIn, status int, notice, done, testKey string, test *connTest) {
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
	var projects []core.AdminProject // read once, and only when a setting is a set of projects
	var projectsRead bool
	for _, a := range list.Addons {
		card := addonCard{
			Key: a.Key, Name: a.Name, Description: a.Description, Network: a.Network,
			Job: a.Job, JobText: a.JobText, Panel: a.Panel, Enabled: a.Enabled, Active: a.Active,
			Updated: stampPtr(a.UpdatedAt), UpdatedBy: a.UpdatedBy, KeyState: a.KeyState, KeyLast4: a.KeyLast4,
		}
		card.WhyInactive = whyInactive(a, list.ForcedOff)
		if a.Key == addons.AIReviewKey {
			card.RunsHref = pathAdminReviewRuns
		}
		card.CanTest = a.Key == addons.AIReviewKey && u.cfg.AddonTester != nil
		if a.Key == testKey {
			card.Test = test
		}
		if p, ok := pausedBy[a.Key]; ok {
			card.Paused, card.PausedAt, card.PausedFailures, card.PausedError = true, stamp(p.PausedAt), p.Failures, p.LastError
		}
		for _, sv := range a.Settings {
			f := addonField{
				ID: "s-" + a.Key + "-" + sv.Key, Name: settingPrefix + sv.Key, Key: sv.Key, Label: sv.Label, Help: sv.Help,
				Kind: string(sv.Kind), Value: sv.Value, Checked: sv.Kind == addons.SettingBool && sv.Value == "true",
				Min: sv.Min, Max: sv.Max, MaxLen: fieldMaxLen(sv.Setting), Options: sv.Options,
			}
			if sv.Kind == addons.SettingProjects {
				if !projectsRead {
					if projects, err = u.cfg.Admin.ProjectAdminList(ctx); err != nil {
						u.adminFail(w, r, s, err)
						return
					}
					projectsRead = true
				}
				f.Projects = projectChoices(projects, sv.Value)
			}
			card.Fields = append(card.Fields, f)
		}
		page.Cards = append(page.Cards, card)
	}
	for _, k := range list.Unknown {
		page.Unknown = append(page.Unknown, addonUnknownRow{Key: k.Key, Enabled: k.Enabled, Updated: stamp(k.UpdatedAt)})
	}
	u.render(w, status, "admin_addons", view{Title: "Add-ons", Nav: u.navFor(ctx, s), Notice: notice, Page: page})
}

// whyInactive says, in a few fixed words, why an add-on whose switch is on is not active, and is "" for one that
// is active, one that is off, and every add-on while all are forced off (the page says that once, in its own
// note). core makes an add-on that is on inactive for exactly two reasons, the force and a stored provider key
// it cannot open, so the only reason left to give is "needs key".
func whyInactive(a core.AddonInfo, forcedOff bool) string {
	if forcedOff || !a.Enabled || a.Active {
		return ""
	}
	if a.KeyState == core.KeyNeedsKey {
		return "needs key"
	}
	return ""
}

// projectChoices draws the projects of a set of projects: every project the admin page lists, ticked when its
// name is in the stored text (a comma-separated list).
func projectChoices(all []core.AdminProject, stored string) []projectChoice {
	in := map[string]bool{}
	for _, n := range addons.ProjectNames(stored) {
		in[n] = true
	}
	out := make([]projectChoice, 0, len(all))
	for _, p := range all {
		out = append(out, projectChoice{Name: p.Name, Archived: p.ArchivedAt != nil, Checked: in[p.Name]})
	}
	return out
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
//
// A set of projects is drawn as tick boxes that share one name, so a field may have several values: they are
// joined with commas, and the empty value of the hidden field that keeps an untouched set present is dropped. The
// "select all" button saves the settings with every project that is not archived ticked: the handler fills the
// setting it names, after it has checked, from the add-on's own schema, that the setting is a set of projects.
func (u *ui) adminAddonSettings(w http.ResponseWriter, r *http.Request, s signedIn) {
	values := map[string]string{}
	for name, v := range r.PostForm {
		if key, ok := strings.CutPrefix(name, settingPrefix); ok && len(v) > 0 {
			values[key] = joinFieldValues(v)
		}
	}
	ctx := readerCtx(r, s, "")
	if key := r.PostForm.Get(selectAllField); key != "" {
		names, err := u.allProjectNames(ctx, r.PathValue("key"), key)
		if err != nil {
			u.addonAnswered(w, r, s, err, "settings")
			return
		}
		values[key] = names
	}
	err := u.cfg.Admin.AddonSettingsSet(ctx, core.AddonSettingsRequest{
		Key: r.PathValue("key"), Values: values, RemoteAddr: u.clientAddr(r),
	})
	u.addonAnswered(w, r, s, err, "settings")
}

// joinFieldValues is the value of a form field with one or more values: the value itself for one, and for
// several the non-empty ones joined with commas.
func joinFieldValues(v []string) string {
	if len(v) == 1 {
		return v[0]
	}
	var keep []string
	for _, x := range v {
		if x != "" {
			keep = append(keep, x)
		}
	}
	return strings.Join(keep, ",")
}

// allProjectNames returns the names of every project that is not archived, comma-separated, for the "select
// all" button of the setting settingKey of the add-on addonKey. It is core.Invalid when the add-on has no such
// setting, or the setting is not a set of projects, so a forged button cannot fill another setting.
func (u *ui) allProjectNames(ctx context.Context, addonKey, settingKey string) (string, error) {
	list, err := u.cfg.Admin.AddonList(ctx)
	if err != nil {
		return "", err
	}
	isSet := false
	for _, a := range list.Addons {
		if a.Key != addonKey {
			continue
		}
		for _, sv := range a.Settings {
			isSet = isSet || (sv.Key == settingKey && sv.Kind == addons.SettingProjects)
		}
	}
	if !isSet {
		return "", core.Invalid("select all is for a setting that is a set of projects")
	}
	all, err := u.cfg.Admin.ProjectAdminList(ctx)
	if err != nil {
		return "", err
	}
	var names []string
	for _, p := range all {
		if p.ArchivedAt == nil {
			names = append(names, p.Name)
		}
	}
	return strings.Join(names, ","), nil
}

// adminAddonKeySet is POST /ui/admin/addons/{key}/key, after adminForm's checks: it stores the provider key of
// an add-on, or replaces it. The key is read from one form field, handed to core and never held anywhere else:
// no answer, page, notice or log repeats it, and core's refusals hold none of it. A good change is a 303 to the
// page with a fixed notice.
func (u *ui) adminAddonKeySet(w http.ResponseWriter, r *http.Request, s signedIn) {
	_, err := u.cfg.Admin.AddonKeySet(readerCtx(r, s, ""), core.AddonKeySetRequest{
		Key: r.PathValue("key"), Secret: r.PostForm.Get(secretField), RemoteAddr: u.clientAddr(r),
	})
	u.addonAnswered(w, r, s, err, "key-set")
}

// adminAddonKeyClear is POST /ui/admin/addons/{key}/key/clear, after adminForm's checks: it removes the
// provider key of an add-on.
func (u *ui) adminAddonKeyClear(w http.ResponseWriter, r *http.Request, s signedIn) {
	err := u.cfg.Admin.AddonKeyClear(readerCtx(r, s, ""), core.AddonKeyClearRequest{
		Key: r.PathValue("key"), RemoteAddr: u.clientAddr(r),
	})
	u.addonAnswered(w, r, s, err, "key-clear")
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

// adminAddonTest is POST /ui/admin/addons/{key}/test, after adminForm's checks (an admin's password session, the
// origin and the CSRF value; a key of any scope never gets here). It runs the AI review's connection test and
// shows the result on the card, with a 200 (a failed test is a result, not a failed page) or a 429 when the test
// was held back by its one-at-a-time rule. The page is the answer, not a redirect, because a result is not
// stored on the server: there is nothing for a redirected GET to show. The cost is that a browser reload sends
// the POST again after its resubmit prompt, and that is a second provider call once the cooldown has passed (one
// inside it is answered 429 and makes none); the cooldown is what limits it, and the page does not prevent it.
// An add-on with no test, or a server with no tester, is a 409 and no call.
func (u *ui) adminAddonTest(w http.ResponseWriter, r *http.Request, s signedIn) {
	key := r.PathValue("key")
	if key != addons.AIReviewKey || u.cfg.AddonTester == nil {
		u.renderAdminAddons(w, r, s, http.StatusConflict, "This add-on has no connection test.", "")
		return
	}
	res := u.cfg.AddonTester.TestConnection(r.Context())
	status := http.StatusOK
	if res.Class == addons.ConnBusy {
		status = http.StatusTooManyRequests
	}
	u.renderAdminAddonsTest(w, r, s, status, "", "", key, &connTest{OK: res.OK(), Text: res.Text()})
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
