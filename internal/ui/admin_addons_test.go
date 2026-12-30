package ui

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/addons"
	"github.com/djm56/cairnbook/internal/core"
)

// The Admin > Add-ons page over the fake admin calls (CONTRACT §9 item 93). The refusal of a key session
// and of another role, on every add-on route, is also walked by TestEveryAdminRouteIsForAnAdminSessionOnly,
// which reads the route table; the real core is checked in internal/server.

// demoAddonList is a list with two add-ons, one on with settings and one off with none, and an unknown row.
func demoAddonList() *core.AddonListResult {
	when := time.Date(2026, 12, 24, 9, 30, 0, 0, time.UTC)
	return &core.AddonListResult{
		Addons: []core.AddonInfo{
			{
				Key: "demo-addon", Name: "Demo add-on", Description: "Does a demo.", Network: true,
				Job: "nightly", JobText: "Runs at night.", Enabled: true, Active: true, UpdatedBy: "boss", UpdatedAt: &when,
				Settings: []core.AddonSettingValue{
					{Setting: addons.Setting{Key: "note", Label: "Note", Help: "One line.", Kind: addons.SettingText, MaxLen: 40}, Value: "hello"},
					{Setting: addons.Setting{Key: "verbose", Label: "Verbose", Kind: addons.SettingBool}, Value: "true"},
					{Setting: addons.Setting{Key: "limit", Label: "Limit", Kind: addons.SettingInt, Min: 1, Max: 9}, Value: "3"},
				},
			},
			{Key: "plain", Name: "Plain add-on", Description: "Nothing else."},
		},
		Unknown: []core.AddonUnknown{{Key: "ghost", Enabled: true, UpdatedAt: when}},
	}
}

// TestAddonsPageWithNoAddonsSaysSo: a build with no add-on shows a page, not an error, that says so.
func TestAddonsPageWithNoAddonsSaysSo(t *testing.T) {
	hr, _ := adminHarness(t)
	admin := adminSession(hr)
	rec := hr.do(http.MethodGet, pathAdminAddons, "", admin, nil)
	b := rec.body.String()
	if rec.status() != http.StatusOK || !strings.Contains(b, "No add-ons are built in yet") {
		t.Fatalf("status %d, body lacks the empty-registry text", rec.status())
	}
	if !strings.Contains(b, `<a href="/ui/admin/addons" aria-current="page">Add-ons</a>`) {
		t.Error("the Add-ons link is not marked current in the admin nav")
	}
	if strings.Contains(b, "forced off") || strings.Contains(b, "Unknown add-ons") || strings.Contains(b, "<form") {
		t.Error("an empty page shows a forced-off note, unknown rows or a form")
	}
}

// TestAddonsPageListsEachAddon: each add-on shows its name, description, network and job facts, its state,
// the right switch with the csrf value, and a settings form only when its schema has settings.
func TestAddonsPageListsEachAddon(t *testing.T) {
	hr, fa := adminHarness(t)
	admin := adminSession(hr)
	fa.addonList = demoAddonList()
	rec := hr.do(http.MethodGet, pathAdminAddons, "", admin, nil)
	b := rec.body.String()
	if rec.status() != http.StatusOK {
		t.Fatalf("status %d", rec.status())
	}
	for _, want := range []string{
		"Demo add-on", "Does a demo.", "yes, only while it is on", "nightly", "Runs at night.", "by boss",
		`action="/ui/admin/addons/demo-addon/disable"`, `action="/ui/admin/addons/plain/enable"`,
		`action="/ui/admin/addons/demo-addon/settings"`, `name="csrf" value="` + csrfFor(admin) + `"`,
		`name="set-note" value="hello"`, `name="set-verbose" value="true" checked`, `type="number" id="s-demo-addon-limit"`,
		`min="1" max="9"`, `maxlength="40"`, "One line.", "This add-on has no settings.",
		"Unknown add-ons", "ghost",
	} {
		if !strings.Contains(b, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	// The add-on with no settings has no settings form: only the demo add-on's one.
	if strings.Contains(b, `action="/ui/admin/addons/plain/settings"`) {
		t.Error("an add-on with no settings has a settings form")
	}
	if strings.Contains(b, "disabled") {
		t.Error("a control is disabled although add-ons are not forced off")
	}
}

// TestAddonsPageForcedOffDisablesTheControls: while CAIRNBOOK_ADDONS=off holds every add-on off, the page
// says so, every add-on shows as forced off, and each switch and settings control is drawn disabled.
func TestAddonsPageForcedOffDisablesTheControls(t *testing.T) {
	hr, fa := adminHarness(t)
	admin := adminSession(hr)
	fa.addonList = demoAddonList()
	fa.addonList.ForcedOff = true
	fa.addonList.Unknown[0].Enabled = false
	b := hr.do(http.MethodGet, pathAdminAddons, "", admin, nil).body.String()
	if !strings.Contains(b, "Add-ons are forced off") || !strings.Contains(b, "CAIRNBOOK_ADDONS=off") {
		t.Error("the page does not say that add-ons are forced off")
	}
	// Both registered add-ons (one saved on, one never saved) show as forced off, and none shows as on.
	// The unknown row "ghost" is saved on and always shows its own stored state, so the fixture turns it
	// off here: any "on" pill left on the page would then be a registered add-on drawn wrongly.
	if n := strings.Count(b, `pill-blocked">forced off`); n != len(fa.addonList.Addons) {
		t.Errorf("%d forced-off pills, want %d (one per add-on)", n, len(fa.addonList.Addons))
	}
	if strings.Contains(b, `pill-on">on`) {
		t.Error("an add-on is shown as on while forced off")
	}
	// Two switches, three settings fields and the save button of the one settings form: six controls.
	if n := strings.Count(b, " disabled"); n < 6 {
		t.Errorf("%d disabled controls, want at least 6", n)
	}
}

// TestAddonsPageUnknownRowKeepsItsStoredStateWhileForcedOff: an unknown row (a key saved by another build)
// is not a registered add-on, so CAIRNBOOK_ADDONS=off does not change what it shows. The ghost row saved on
// keeps its "on" pill, and saved off keeps "off", in both cases with no "forced off" pill in the row. The
// check is scoped to the ghost row, so the registered add-ons' own pills cannot satisfy it.
func TestAddonsPageUnknownRowKeepsItsStoredStateWhileForcedOff(t *testing.T) {
	ghostRow := func(enabled bool) string {
		hr, fa := adminHarness(t)
		admin := adminSession(hr)
		fa.addonList = demoAddonList()
		fa.addonList.ForcedOff = true
		fa.addonList.Unknown[0].Enabled = enabled
		b := hr.do(http.MethodGet, pathAdminAddons, "", admin, nil).body.String()
		_, rest, ok := strings.Cut(b, `<tr><td class="id lead">ghost</td>`)
		if !ok {
			t.Fatal("the page has no row for the unknown add-on ghost")
		}
		row, _, _ := strings.Cut(rest, "</tr>")
		return row
	}
	on := ghostRow(true)
	if !strings.Contains(on, `pill-on">on`) || strings.Contains(on, "forced off") {
		t.Errorf("a ghost row saved on, while forced off, is %q; want its stored on pill and no forced-off pill", on)
	}
	off := ghostRow(false)
	if !strings.Contains(off, `pill-off">off`) || strings.Contains(off, "forced off") {
		t.Errorf("a ghost row saved off, while forced off, is %q; want its stored off pill and no forced-off pill", off)
	}
}

// TestAddonSwitchAndSettingsPostsCallCore: the three POST routes pass the key from the address, the
// choice and the client address to core, answer a good change with a 303 to a fixed notice, and pass
// only the prefixed fields as settings (the csrf value and other fields are not settings).
func TestAddonSwitchAndSettingsPostsCallCore(t *testing.T) {
	hr, fa := adminHarness(t)
	admin := adminSession(hr)
	fa.addonList = demoAddonList()

	rec := postAdmin(hr, "/ui/admin/addons/plain/enable", admin, csrfForm(admin), nil)
	if rec.status() != http.StatusSeeOther || rec.Header().Get("Location") != pathAdminAddons+"?done=enable" ||
		len(fa.addonSets) != 1 || fa.addonSets[0].Key != "plain" || !fa.addonSets[0].Enabled {
		t.Errorf("enable: status %d, location %q, calls %+v", rec.status(), rec.Header().Get("Location"), fa.addonSets)
	}
	rec = postAdmin(hr, "/ui/admin/addons/demo-addon/disable", admin, csrfForm(admin), nil)
	if rec.status() != http.StatusSeeOther || rec.Header().Get("Location") != pathAdminAddons+"?done=disable" ||
		len(fa.addonSets) != 2 || fa.addonSets[1].Key != "demo-addon" || fa.addonSets[1].Enabled {
		t.Errorf("disable: status %d, calls %+v", rec.status(), fa.addonSets)
	}
	rec = postAdmin(hr, "/ui/admin/addons/demo-addon/settings", admin,
		csrfForm(admin, "set-note", "hi", "set-limit", "5", "confirm", "yes"), nil)
	if rec.status() != http.StatusSeeOther || rec.Header().Get("Location") != pathAdminAddons+"?done=settings" || len(fa.addonSetting) != 1 {
		t.Fatalf("settings: status %d, calls %+v", rec.status(), fa.addonSetting)
	}
	got := fa.addonSetting[0]
	if got.Key != "demo-addon" || len(got.Values) != 2 || got.Values["note"] != "hi" || got.Values["limit"] != "5" {
		t.Errorf("settings request = %+v, want only note and limit", got)
	}

	if b := hr.do(http.MethodGet, pathAdminAddons+"?done=settings", "", admin, nil).body.String(); !strings.Contains(b, "The settings were saved.") {
		t.Error("the notice of a good save is not shown")
	}
	if b := hr.do(http.MethodGet, pathAdminAddons+"?done=<script>", "", admin, nil).body.String(); strings.Contains(b, "<script>") {
		t.Error("a query reached the page")
	}
}

// TestAddonFailuresAreAnsweredByKind: core's invalid is 400 and refused is 409, each with its message and
// the page; not_found is the 404 page; an ended session and a demoted admin are the 403s of every admin route.
func TestAddonFailuresAreAnsweredByKind(t *testing.T) {
	hr, fa := adminHarness(t)
	admin := adminSession(hr)
	fa.addonList = demoAddonList()
	cases := []struct {
		err    error
		status int
		text   string
	}{
		{core.Invalid("Limit must be a whole number from 1 to 9"), http.StatusBadRequest, "Limit must be a whole number"},
		{core.Refused("Add-ons are forced off by CAIRNBOOK_ADDONS=off"), http.StatusConflict, "forced off by"},
		{core.NotFound("add-on nope is not built into this server"), http.StatusNotFound, ""},
		{core.SessionRequired("the session has ended"), http.StatusForbidden, msgSessionRequired},
		{core.AdminOnly("not an admin"), http.StatusForbidden, msgAdminOnly},
	}
	for _, c := range cases {
		fa.err = c.err
		for _, path := range []string{"/ui/admin/addons/plain/enable", "/ui/admin/addons/plain/disable", "/ui/admin/addons/demo-addon/settings"} {
			rec := postAdmin(hr, path, admin, csrfForm(admin), nil)
			if rec.status() != c.status || !strings.Contains(rec.body.String(), c.text) {
				t.Errorf("%s with %v: status %d, want %d with %q", path, core.KindOf(c.err), rec.status(), c.status, c.text)
			}
		}
	}
}

// reviewAddon is an add-on shaped like the AI review for the page tests: it makes network calls, has a
// choice and a set of projects, and its switch, key state and activity are set by the test.
func reviewAddon(enabled, active bool, keyState, last4 string) core.AddonInfo {
	return core.AddonInfo{
		Key: "ai-review", Name: "AI review", Description: "Suggests.", Network: true,
		Enabled: enabled, Active: active, KeyState: keyState, KeyLast4: last4,
		Settings: []core.AddonSettingValue{
			{Setting: addons.Setting{Key: "provider", Label: "Provider type", Kind: addons.SettingChoice, Options: []string{"anthropic", "openai-compatible"}}, Value: "openai-compatible"},
			{Setting: addons.Setting{Key: "projects", Label: "Projects the review may read", Kind: addons.SettingProjects}, Value: "alpha"},
			{Setting: addons.Setting{Key: "note", Label: "Note", Kind: addons.SettingText}, Value: ""},
		},
	}
}

// reviewHarness is the admin harness with one add-on shaped like the AI review and three projects, one of
// them archived. It returns the signed-in admin's cookie.
func reviewHarness(t *testing.T, a core.AddonInfo) (*harness, *fakeAdmin, *http.Cookie) {
	t.Helper()
	hr, fa := adminHarness(t)
	fa.addonList = &core.AddonListResult{Addons: []core.AddonInfo{a}}
	gone := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	fa.projects = []core.AdminProject{{Name: "alpha"}, {Name: "beta"}, {Name: "old", ArchivedAt: &gone}}
	return hr, fa, adminSession(hr)
}

// TestAddonsPageShowsActiveNotOnlyTheSwitch: the pill and the facts say whether an add-on is active, not only
// whether its stored switch is on: on and active, on but not active because its key cannot be opened, off, and
// forced off (where the page says that once and shows no on state).
func TestAddonsPageShowsActiveNotOnlyTheSwitch(t *testing.T) {
	cases := []struct {
		name         string
		a            core.AddonInfo
		forced       bool
		want, reject []string
	}{
		{"on and active", reviewAddon(true, true, core.KeySet, "7654"), false,
			[]string{`pill-on">on, active`, "on and active: it may run"}, []string{"not active", "needs key"}},
		{"on, needs a key", reviewAddon(true, false, core.KeyNeedsKey, "7654"), false,
			[]string{`pill-blocked">on, not active: needs key`, "switched on, but not active: needs key", "held off until you set the key again"}, []string{`pill-on">on`}},
		{"off", reviewAddon(false, false, core.KeyNotSet, ""), false,
			[]string{`pill-off">off`}, []string{"not active", `pill-on">on`}},
		{"forced off", reviewAddon(true, false, core.KeySet, "7654"), true,
			[]string{`pill-blocked">forced off`}, []string{`pill-on">on`, "on, not active"}},
	}
	for _, c := range cases {
		hr, fa, admin := reviewHarness(t, c.a)
		fa.addonList.ForcedOff = c.forced
		b := hr.do(http.MethodGet, pathAdminAddons, "", admin, nil).body.String()
		for _, w := range c.want {
			if !strings.Contains(b, w) {
				t.Errorf("%s: the page lacks %q", c.name, w)
			}
		}
		for _, w := range c.reject {
			if strings.Contains(b, w) {
				t.Errorf("%s: the page holds %q", c.name, w)
			}
		}
	}
}

// TestAddonsPageDrawsTheKeyFormWriteOnly: the key form is for an add-on that makes network calls, its input is
// a password field with autocomplete="new-password" (browsers ignore "off" there) and no value, each state is named with its token, the last four
// characters show only when stored, and Remove is offered only when a key is stored.
func TestAddonsPageDrawsTheKeyFormWriteOnly(t *testing.T) {
	for _, c := range []struct {
		state, word, last4 string
		remove             bool
		button             string
	}{{core.KeyNotSet, "not stored", "", false, "Store key"}, {core.KeySet, "stored", "7654", true, "Replace key"}, {core.KeyNeedsKey, "needs the key again", "7654", true, "Replace key"}} {
		hr, _, admin := reviewHarness(t, reviewAddon(true, c.state != core.KeyNeedsKey, c.state, c.last4))
		b := hr.do(http.MethodGet, pathAdminAddons, "", admin, nil).body.String()
		for _, w := range []string{
			`action="/ui/admin/addons/ai-review/key"`, `type="password" id="key-ai-review" name="secret" autocomplete="new-password"`,
			`name="csrf" value="` + csrfFor(admin) + `"`, ">" + c.word + "</span>", c.button,
		} {
			if !strings.Contains(b, w) {
				t.Errorf("%s: the page lacks %q", c.state, w)
			}
		}
		// The pill shows words; the raw state token is never drawn as text (it stays in the view model).
		if strings.Contains(b, ">"+c.state+"</span>") {
			t.Errorf("%s: the pill shows the raw token", c.state)
		}
		if strings.Contains(b, `name="secret" value`) || strings.Contains(b, `maxlength="512" value`) {
			t.Errorf("%s: the key input carries a value", c.state)
		}
		if got := strings.Contains(b, `action="/ui/admin/addons/ai-review/key/clear"`); got != c.remove {
			t.Errorf("%s: the Remove form is drawn = %v, want %v", c.state, got, c.remove)
		}
		if got := strings.Contains(b, `ends in <span class="id">7654</span>`); got != (c.last4 != "") {
			t.Errorf("%s: the last four characters are shown = %v, want %v", c.state, got, c.last4 != "")
		}
	}
	// An add-on that makes no network calls has no key form.
	hr, fa, admin := reviewHarness(t, reviewAddon(true, true, core.KeyNotSet, ""))
	fa.addonList.Addons[0].Network = false
	if b := hr.do(http.MethodGet, pathAdminAddons, "", admin, nil).body.String(); strings.Contains(b, "addons/ai-review/key") {
		t.Error("an add-on with no network calls has a key form")
	}
}

// TestAddonKeyPostsCallCoreAndNeverEchoTheKey: set and clear are POSTs behind the admin form checks; core is
// given the key from the form and the add-on from the address; the answer is a 303 to a fixed notice that does
// not hold the key; and a refusal from core is shown without the key, in the page or anywhere in the answer.
func TestAddonKeyPostsCallCoreAndNeverEchoTheKey(t *testing.T) {
	const typed = "sk-TYPED-secret-value-0001"
	hr, fa, admin := reviewHarness(t, reviewAddon(true, true, core.KeyNotSet, ""))

	rec := postAdmin(hr, "/ui/admin/addons/ai-review/key", admin, csrfForm(admin, "secret", typed), nil)
	if rec.status() != http.StatusSeeOther || rec.Header().Get("Location") != pathAdminAddons+"?done=key-set" ||
		len(fa.addonKeys) != 1 || fa.addonKeys[0].Key != "ai-review" || fa.addonKeys[0].Secret != typed {
		t.Fatalf("set: status %d, location %q, calls %v", rec.status(), rec.Header().Get("Location"), len(fa.addonKeys))
	}
	if strings.Contains(rec.body.String(), typed) || strings.Contains(strings.Join(rec.Header().Values("Location"), " "), typed) {
		t.Error("the answer to a set repeats the key")
	}
	if b := hr.do(http.MethodGet, pathAdminAddons+"?done=key-set", "", admin, nil).body.String(); !strings.Contains(b, "The provider key was stored.") || strings.Contains(b, typed) {
		t.Error("the notice of a good set is missing, or the page holds the key")
	}

	rec = postAdmin(hr, "/ui/admin/addons/ai-review/key/clear", admin, csrfForm(admin), nil)
	if rec.status() != http.StatusSeeOther || rec.Header().Get("Location") != pathAdminAddons+"?done=key-clear" ||
		len(fa.addonClears) != 1 || fa.addonClears[0].Key != "ai-review" {
		t.Fatalf("clear: status %d, location %q, calls %+v", rec.status(), rec.Header().Get("Location"), fa.addonClears)
	}
	if b := hr.do(http.MethodGet, pathAdminAddons+"?done=key-clear", "", admin, nil).body.String(); !strings.Contains(b, "The provider key was removed.") {
		t.Error("the notice of a good clear is missing")
	}

	// A refusal answers by kind with core's own message, which holds no key, and the page does not echo the field.
	for _, err := range []error{
		core.Invalid("a provider key is 8 to 512 characters"), core.Refused("No encryption key is configured on the server"),
	} {
		fa.err = err
		rec = postAdmin(hr, "/ui/admin/addons/ai-review/key", admin, csrfForm(admin, "secret", typed), nil)
		want := http.StatusBadRequest
		if core.KindOf(err) == core.KindRefused {
			want = http.StatusConflict
		}
		if rec.status() != want || strings.Contains(rec.body.String(), typed) {
			t.Errorf("a %v refusal: status %d (want %d), the answer holds the key = %v", core.KindOf(err), rec.status(), want, strings.Contains(rec.body.String(), typed))
		}
	}
	// A request with no csrf value never reaches core.
	before := len(fa.addonKeys)
	if rec := postAdmin(hr, "/ui/admin/addons/ai-review/key", admin, url.Values{"secret": {typed}}, nil); rec.status() != http.StatusForbidden || len(fa.addonKeys) != before {
		t.Errorf("a key post with no csrf value: status %d, %d calls to core", rec.status(), len(fa.addonKeys)-before)
	}
}

// TestAddonsPageDrawsTheProjectOptIn: a set of projects is drawn as one tick box per project (an archived one
// marked), with those in the stored set ticked, D48's privacy notice above them, a choice as a select with
// its stored value chosen, and a "select all" button that belongs to the settings form.
func TestAddonsPageDrawsTheProjectOptIn(t *testing.T) {
	hr, _, admin := reviewHarness(t, reviewAddon(true, true, core.KeySet, "7654"))
	b := hr.do(http.MethodGet, pathAdminAddons, "", admin, nil).body.String()
	for _, w := range []string{
		"Privacy notice.", "learnings and close records", "never part of what is sent", "employer", "records you, the admin",
		`<input type="hidden" name="set-projects" value="">`,
		// Each box is inside its label and before the name, so the box and the name share one row.
		`<label class="check" for="s-ai-review-projects-alpha"><input type="checkbox" id="s-ai-review-projects-alpha" name="set-projects" value="alpha" checked>alpha</label>`,
		`<label class="check" for="s-ai-review-projects-beta"><input type="checkbox" id="s-ai-review-projects-beta" name="set-projects" value="beta">beta</label>`,
		`<label class="check" for="s-ai-review-projects-old"><input type="checkbox" id="s-ai-review-projects-old" name="set-projects" value="old">old (archived)</label>`,
		`<option value="openai-compatible" selected>`, `<option value="anthropic">`,
		`<form method="post" action="/ui/admin/addons/ai-review/settings" id="settings-ai-review">`,
		`form="settings-ai-review" class="quiet" name="select-all" value="projects"`,
	} {
		if !strings.Contains(b, w) {
			t.Errorf("the page lacks %q", w)
		}
	}
	// The notice sits above the first tick box, and the select-all button is after the form it submits, so that
	// pressing Enter in a field saves with the ticks as they are and never ticks everything.
	if strings.Index(b, "Privacy notice.") > strings.Index(b, `value="alpha" checked`) {
		t.Error("the privacy notice is not above the tick boxes")
	}
	if strings.Index(b, `name="select-all"`) < strings.Index(b, "</form>\n<p class=\"hint\">Or save the form above") {
		t.Error("the select-all button is inside the settings form, so it would be its default button")
	}
}

// TestAddonsPageDrawsTheScheduleFields: the AI review's real settings schema draws a schedule choice with
// every-hours chosen, the hours, and the daily time and zone as text fields with their defaults, all in the
// settings form and by the same markup as the other fields (no field of its own).
func TestAddonsPageDrawsTheScheduleFields(t *testing.T) {
	a := reviewAddon(true, true, core.KeySet, "7654")
	a.Settings = nil
	for _, s := range addons.AIReview().Settings {
		a.Settings = append(a.Settings, core.AddonSettingValue{Setting: s, Value: s.DefaultText()})
	}
	hr, _, admin := reviewHarness(t, a)
	b := hr.do(http.MethodGet, pathAdminAddons, "", admin, nil).body.String()
	for _, w := range []string{
		`<label for="s-ai-review-schedule">Schedule</label>`,
		`<option value="every-hours" selected>every-hours</option>`, `<option value="daily">daily</option>`,
		`<input type="number" id="s-ai-review-every-hours" name="set-every-hours" value="24"`,
		`<label for="s-ai-review-daily-time">Daily time (HH:MM)</label>`,
		`<input type="text" id="s-ai-review-daily-time" name="set-daily-time" value="03:00" maxlength="5"`,
		`<label for="s-ai-review-time-zone">Time zone</label>`,
		`<input type="text" id="s-ai-review-time-zone" name="set-time-zone" value="UTC" maxlength="64"`,
	} {
		if !strings.Contains(b, w) {
			t.Errorf("the page lacks %q", w)
		}
	}
}

// TestNumberFieldsShareTheTextFieldRule: a whole-number setting (type="number") is drawn by the same top-level
// rule as a text field, so it has the same border, padding, radius, font and height instead of the browser's
// native box. The rule may be followed by a narrower max-width for a short number, and nothing else.
func TestNumberFieldsShareTheTextFieldRule(t *testing.T) {
	shared := false
	for _, r := range readCSSRulesWithContext(t) {
		if len(r.context) != 0 {
			continue
		}
		if strings.Contains(r.selector, `input[type="text"]`) && strings.Contains(r.selector, `input[type="number"]`) {
			shared = true
			for _, want := range []string{"border:", "padding:", "border-radius:", "font:"} {
				if !strings.Contains(r.body, want) {
					t.Errorf("the shared field rule lacks %q", want)
				}
			}
		}
		if r.selector == `input[type="number"]` && strings.TrimSpace(strings.ReplaceAll(r.body, "\n", " ")) != "max-width: 12rem;" {
			t.Errorf(`the own input[type="number"] rule may only narrow max-width, got %q`, r.body)
		}
	}
	if !shared {
		t.Error(`the text-field rule does not name input[type="number"]`)
	}
}

// TestAddonSettingsPostJoinsTicksAndSelectsAll: several ticked projects are passed to core as one
// comma-separated value, the hidden empty value is dropped, an untouched set passes as the empty text, and
// "select all" fills the set with every project that is not archived. A forged select-all for a setting that is
// not a set of projects is refused as invalid and reaches no write.
func TestAddonSettingsPostJoinsTicksAndSelectsAll(t *testing.T) {
	hr, fa, admin := reviewHarness(t, reviewAddon(true, true, core.KeySet, "7654"))
	path := "/ui/admin/addons/ai-review/settings"

	form := csrfForm(admin, "set-provider", "anthropic", "set-note", "x")
	form["set-projects"] = []string{"", "beta", "alpha"}
	if rec := postAdmin(hr, path, admin, form, nil); rec.status() != http.StatusSeeOther {
		t.Fatalf("settings: status %d", rec.status())
	}
	if got := fa.addonSetting[0].Values["projects"]; got != "beta,alpha" {
		t.Errorf("ticked projects = %q, want beta,alpha (core sorts them)", got)
	}

	none := csrfForm(admin, "set-provider", "anthropic", "set-note", "x", "set-projects", "")
	postAdmin(hr, path, admin, none, nil)
	if got, ok := fa.addonSetting[1].Values["projects"]; !ok || got != "" {
		t.Errorf("an untouched set = %q (present %v), want the empty text", got, ok)
	}

	all := csrfForm(admin, "set-provider", "openai-compatible", "set-note", "kept", "set-projects", "", "select-all", "projects")
	if rec := postAdmin(hr, path, admin, all, nil); rec.status() != http.StatusSeeOther {
		t.Fatalf("select all: status %d", rec.status())
	}
	got := fa.addonSetting[2].Values
	if got["projects"] != "alpha,beta" || got["provider"] != "openai-compatible" || got["note"] != "kept" {
		t.Errorf("select all saved %v, want every project that is not archived and the other fields as sent", got)
	}

	writes := len(fa.addonSetting)
	forged := csrfForm(admin, "set-provider", "anthropic", "set-note", "x", "select-all", "note")
	if rec := postAdmin(hr, path, admin, forged, nil); rec.status() != http.StatusBadRequest || len(fa.addonSetting) != writes {
		t.Errorf("a forged select-all: status %d, %d writes", rec.status(), len(fa.addonSetting)-writes)
	}
	forged = csrfForm(admin, "set-note", "x", "select-all", "nope")
	if rec := postAdmin(hr, path, admin, forged, nil); rec.status() != http.StatusBadRequest || len(fa.addonSetting) != writes {
		t.Errorf("a select-all for no setting: status %d, %d writes", rec.status(), len(fa.addonSetting)-writes)
	}
}

// TestAddonSwitchSettingShowsItsBoxBeforeItsLabel: a switch setting (a bool, which no add-on in this build
// declares, so the test uses the fake add-on of demoAddonList) is one row with the box first and its label
// text after it, inside the one label, as the project ticks are, and not a label above a box. The block form
// that holds it has the space after it that the Save settings button and the select-all paragraph need.
func TestAddonSwitchSettingShowsItsBoxBeforeItsLabel(t *testing.T) {
	hr, fa := adminHarness(t)
	admin := adminSession(hr)
	fa.addonList = demoAddonList()
	b := hr.do(http.MethodGet, pathAdminAddons, "", admin, nil).body.String()
	box := strings.Index(b, `<input type="checkbox" id="s-demo-addon-verbose"`)
	text := strings.Index(b, `>Verbose</label>`)
	if box < 0 || text < box {
		t.Fatalf("the Verbose box is not before its label text (box at %d, text at %d)", box, text)
	}
	open := strings.LastIndex(b[:box], "<label")
	if open < 0 || !strings.Contains(b[open:box], `class="check" for="s-demo-addon-verbose"`) {
		t.Errorf("the box is not inside the label that names it")
	}
	if strings.Contains(b, `<label for="s-demo-addon-verbose">`) {
		t.Error("the switch setting still has a label above its box")
	}
	gap := false
	for _, r := range readCSSRulesWithContext(t) {
		if len(r.context) == 0 && strings.Contains(r.selector, ".addon-card > form") && strings.Contains(r.body, "margin-bottom") && spaceToken(r.body) >= 4 {
			gap = true
		}
	}
	if !gap {
		t.Error("app.css has no top-level .addon-card form rule with a margin-bottom of at least --cb-space-4")
	}
}
