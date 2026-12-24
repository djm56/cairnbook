package ui

import (
	"net/http"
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
