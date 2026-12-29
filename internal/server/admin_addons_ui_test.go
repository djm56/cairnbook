package server

import (
	"context"
	"database/sql"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/addons"
	"github.com/djm56/cairnbook/internal/store"
)

// The Admin > Add-ons page over a real listener, the real core and the real store, with a test-only add-on
// registered (production registers none yet): CONTRACT §9 item 93 (admin password session only, a key of any
// scope refused on every add-on route), the off-by-default rule, the audit event with no secret,
// CAIRNBOOK_ADDONS=off, and an unknown row that is ignored and reported.

// addonSecret is what the tests save in a text setting. No event, and no log line, may hold it.
const addonSecret = "s3cr3t-note-value"

// testAddons returns the add-ons a test server is built with: "demo-addon", which makes network calls and
// has a text setting, a switch and a number, and "plain", which has no setting. forcedOff is
// CAIRNBOOK_ADDONS=off.
func testAddons(t *testing.T, forcedOff bool) AddonSetup {
	t.Helper()
	reg := addons.NewRegistry()
	for _, a := range []addons.Addon{
		{
			Key: "demo-addon", Name: "Demo add-on", Description: "A test add-on.", Network: true,
			Job: &addons.Job{Name: "nightly", Description: "Runs at night."},
			Settings: []addons.Setting{
				{Key: "note", Label: "Note", Kind: addons.SettingText, MaxLen: 40},
				{Key: "verbose", Label: "Verbose", Kind: addons.SettingBool},
				{Key: "limit", Label: "Limit", Kind: addons.SettingInt, Min: 1, Max: 9, Default: "3"},
			},
		},
		{Key: "plain", Name: "Plain add-on", Description: "No settings."},
	} {
		if err := reg.Register(a); err != nil {
			t.Fatal(err)
		}
	}
	return AddonSetup{Registry: reg, ForcedOff: forcedOff}
}

// addonRows counts the rows of the addons table.
func addonRows(t *testing.T, st *store.Store) int {
	t.Helper()
	var n int
	if err := st.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM addons`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// addonEventCount counts the add-on events in the trail.
func addonEventCount(t *testing.T, st *store.Store) int {
	t.Helper()
	return eventRows(t, st, "addon.enable") + eventRows(t, st, "addon.disable") + eventRows(t, st, "addon.settings")
}

// addonRoutes returns the add-on routes of the UI's route table, with the key of the test add-on filled in.
func addonRoutes(t *testing.T) []adminRoute {
	t.Helper()
	var out []adminRoute
	for _, r := range uiAdminRoutes(t) {
		if strings.HasPrefix(r.pattern, "/ui/admin/addons") {
			out = append(out, adminRoute{r.method, strings.Replace(r.pattern, "{key}", "demo-addon", 1)})
		}
	}
	if len(out) != 5 {
		t.Fatalf("the route table has %d add-on routes, want 5: the page and its on, off, settings and resume-job forms", len(out))
	}
	return out
}

// TestAddonRoutesRefuseEveryKeyAndOtherRole: on every add-on route, GET and POST, with an add-on registered,
// no session and an Authorization header are the 303 to sign-in, a key session of any scope (an admin
// owner's key included) is 403 session_required, an operator's and a viewer's password session are 403
// admin_only, and none of them changes a row or writes an event. An admin's session is answered.
func TestAddonRoutesRefuseEveryKeyAndOtherRole(t *testing.T) {
	e := newAdminEnvWith(t, testAddons(t, false))
	boss := e.stored("boss").ID
	e.user("ana", "operator")
	e.user("vera", "viewer")
	opKey, _ := e.key(boss, "boss-op", "operator")
	viewKey, _ := e.key(boss, "boss-view", "viewer")
	agentKey, _ := e.key(boss, "boss-agent", "agent")

	keySessions := map[string]*http.Cookie{"operator key (admin owner)": e.keySession(opKey), "viewer key (admin owner)": e.keySession(viewKey)}
	passwords := map[string]*http.Cookie{"operator": signedIn(t, e.c, e.base, "ana", adminPW), "viewer": signedIn(t, e.c, e.base, "vera", adminPW)}
	form := url.Values{"set-note": {addonSecret}, "set-limit": {"4"}}

	try := func(rt adminRoute, session *http.Cookie, hdr map[string]string) (*http.Response, string) {
		if session != nil {
			if rt.method == http.MethodGet {
				return e.get(session, rt.pattern)
			}
			return e.post(session, rt.pattern, cloneValues(form))
		}
		if rt.method == http.MethodGet {
			resp, body := send(t, e.c, http.MethodGet, e.base+rt.pattern, "", hdr)
			return resp, string(body)
		}
		h := map[string]string{"Origin": e.base}
		for k, v := range hdr {
			h[k] = v
		}
		resp, body := postForm(t, e.c, e.base+rt.pattern, form, h)
		return resp, string(body)
	}

	for _, rt := range addonRoutes(t) {
		label := rt.method + " " + rt.pattern
		for name, hdr := range map[string]map[string]string{
			"no session":                  nil,
			"an operator key as a header": {"Authorization": "Bearer " + opKey},
			"an agent key as a header":    {"Authorization": "Bearer " + agentKey},
		} {
			if resp, _ := try(rt, nil, hdr); resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/ui/signin" {
				t.Errorf("%s, %s: status %d, location %q; want 303 to sign-in", label, name, resp.StatusCode, resp.Header.Get("Location"))
			}
		}
		for name, s := range keySessions {
			if resp, body := try(rt, s, nil); resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "This needs a signed-in password session.") {
				t.Errorf("%s, %s: status %d, want 403 session_required", label, name, resp.StatusCode)
			}
		}
		for name, s := range passwords {
			if resp, body := try(rt, s, nil); resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "This needs an admin.") {
				t.Errorf("%s, %s session: status %d, want 403 admin_only", label, name, resp.StatusCode)
			}
		}
	}
	if addonRows(t, e.st) != 0 || addonEventCount(t, e.st) != 0 {
		t.Fatal("a refused request changed an add-on or wrote an event")
	}
	for _, rt := range addonRoutes(t) {
		if rt.method == http.MethodGet {
			if resp, _ := try(rt, e.admin, nil); resp.StatusCode != http.StatusOK {
				t.Errorf("GET %s as an admin: status %d, want 200", rt.pattern, resp.StatusCode)
			}
		}
	}
}

// TestAddonIsOffByDefaultAndTheSwitchWritesAnEvent: the page lists the add-ons off; an admin turns one on and
// off; each change is a row, an event that names the admin, the address and the add-on and nothing more, and a
// 303 to a notice. A text setting saved with a secret-looking value reaches no event and no log line.
func TestAddonIsOffByDefaultAndTheSwitchWritesAnEvent(t *testing.T) {
	e := newAdminEnvWith(t, testAddons(t, false))
	boss := e.stored("boss").ID

	resp, body := e.get(nil, "/ui/admin/addons")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Demo add-on") || !strings.Contains(body, "Plain add-on") ||
		strings.Count(body, `class="pill pill-off">off`) != 2 || strings.Contains(body, `class="pill pill-on">on`) {
		t.Fatalf("the page (status %d) does not list both add-ons as off", resp.StatusCode)
	}
	if addonRows(t, e.st) != 0 {
		t.Fatal("reading the page wrote a row: an add-on with no row is off")
	}

	resp, _ = e.post(nil, "/ui/admin/addons/demo-addon/enable", url.Values{})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/ui/admin/addons?done=enable" {
		t.Fatalf("enable: status %d, location %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	resp, _ = e.post(nil, "/ui/admin/addons/demo-addon/settings", url.Values{"set-note": {addonSecret}, "set-limit": {"4"}, "set-verbose": {"true"}})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/ui/admin/addons?done=settings" {
		t.Fatalf("settings: status %d, location %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if _, body := e.get(nil, "/ui/admin/addons?done=enable"); !strings.Contains(body, "The add-on was turned on.") ||
		strings.Count(body, `class="pill pill-on">on`) != 1 || !strings.Contains(body, `value="`+addonSecret+`"`) {
		t.Error("the page does not show the add-on on, with its saved setting and the notice")
	}
	resp, _ = e.post(nil, "/ui/admin/addons/demo-addon/disable", url.Values{})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/ui/admin/addons?done=disable" {
		t.Fatalf("disable: status %d", resp.StatusCode)
	}
	// Off keeps the row and its settings.
	row, err := store.GetAddon(context.Background(), e.st, "demo-addon")
	if err != nil || row.Enabled || !strings.Contains(row.Settings, addonSecret) || row.UpdatedBy != boss {
		t.Fatalf("stored row after turning off = %+v, %v", row, err)
	}

	for _, action := range []string{"addon.enable", "addon.settings", "addon.disable"} {
		var actor, via, target sql.NullInt64
		var addr sql.NullString
		var detail string
		if err := e.st.QueryRowContext(context.Background(),
			`SELECT actor_user_id, via_key_id, target_user_id, remote_addr, detail FROM account_events WHERE action = ?`, action).
			Scan(&actor, &via, &target, &addr, &detail); err != nil {
			t.Fatalf("%s: %v", action, err)
		}
		if actor.Int64 != boss || via.Valid || target.Valid || !addr.Valid || addr.String == "" || !strings.Contains(detail, `"addon":"demo-addon"`) {
			t.Errorf("%s event: actor %v, via %v, target %v, addr %v, detail %s", action, actor, via, target, addr, detail)
		}
	}
	var all string
	if err := e.st.QueryRowContext(context.Background(), `SELECT group_concat(detail, ' ') FROM account_events`).Scan(&all); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(all, addonSecret) || strings.Contains(e.logs.String(), addonSecret) {
		t.Error("a setting's value reached an event or the log")
	}
	var settingsDetail string
	if err := e.st.QueryRowContext(context.Background(), `SELECT detail FROM account_events WHERE action = 'addon.settings'`).Scan(&settingsDetail); err != nil ||
		settingsDetail != `{"addon":"demo-addon","settings":["limit","note","verbose"]}` {
		t.Errorf("settings event detail = %q, %v; want the names of the three settings that changed", settingsDetail, err)
	}

	// A bad value is 400 with the page, writes nothing, and does not echo what was typed.
	before := addonEventCount(t, e.st)
	resp, body = e.post(nil, "/ui/admin/addons/demo-addon/settings", url.Values{"set-note": {"<b>x</b>"}, "set-limit": {"99"}})
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "Limit must be a whole number from 1 to 9") || strings.Contains(body, "<b>x</b>") {
		t.Errorf("a bad value: status %d", resp.StatusCode)
	}
	if resp, _ := e.post(nil, "/ui/admin/addons/nope/enable", url.Values{}); resp.StatusCode != http.StatusNotFound {
		t.Errorf("an add-on this build does not have: status %d, want 404", resp.StatusCode)
	}
	if resp, _ := e.post(nil, "/ui/admin/addons/plain/disable", url.Values{}); resp.StatusCode != http.StatusConflict {
		t.Errorf("turning off an add-on that is off: status %d, want 409", resp.StatusCode)
	}
	if addonEventCount(t, e.st) != before {
		t.Error("a refused change wrote an event")
	}
}

// TestAddonsForcedOffOverTheRealServer: a server started with CAIRNBOOK_ADDONS=off shows every add-on as
// forced off with the controls disabled, refuses a switch and a settings change with 409, and writes nothing.
func TestAddonsForcedOffOverTheRealServer(t *testing.T) {
	e := newAdminEnvWith(t, testAddons(t, true))
	resp, body := e.get(nil, "/ui/admin/addons")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Add-ons are forced off") || strings.Count(body, `pill-blocked">forced off`) != 2 ||
		!strings.Contains(body, "disabled") {
		t.Fatalf("the page (status %d) does not show every add-on forced off with disabled controls", resp.StatusCode)
	}
	for _, path := range []string{"/ui/admin/addons/demo-addon/enable", "/ui/admin/addons/demo-addon/settings", "/ui/admin/addons/plain/enable"} {
		if resp, body := e.post(nil, path, url.Values{"set-note": {"x"}, "set-limit": {"2"}}); resp.StatusCode != http.StatusConflict || !strings.Contains(body, "forced off") {
			t.Errorf("POST %s while forced off: status %d, want 409", path, resp.StatusCode)
		}
	}
	if addonRows(t, e.st) != 0 || addonEventCount(t, e.st) != 0 {
		t.Error("a change was written while every add-on is forced off")
	}
	if !strings.Contains(e.logs.String(), "forced off by CAIRNBOOK_ADDONS=off") {
		t.Errorf("the start-up log does not say that add-ons are forced off:\n%s", e.logs.String())
	}
}

// TestAddonUnknownRowIsLoggedAtStartAndShown: a row for an add-on this build does not have does not stop the
// server. It is logged once at start with its key, shown on the page as unknown, and left as it is.
func TestAddonUnknownRowIsLoggedAtStartAndShown(t *testing.T) {
	st := openStore(t)
	addPasswordUser(t, st, "boss", "admin", adminPW)
	if err := st.WithTx(context.Background(), func(q store.Querier) error {
		return store.SetAddon(context.Background(), q, store.AddonRow{Key: "ghost-addon", Enabled: true, UpdatedAt: time.Now().UTC()})
	}); err != nil {
		t.Fatal(err)
	}
	e := newAdminEnvOver(t, st, testAddons(t, false))

	if log := e.logs.String(); strings.Count(log, "ghost-addon") != 1 || !strings.Contains(log, "this build does not have") {
		t.Errorf("the start-up log names the unknown add-on %d times:\n%s", strings.Count(log, "ghost-addon"), log)
	}
	resp, body := e.get(nil, "/ui/admin/addons")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Unknown add-ons") || !strings.Contains(body, "ghost-addon") {
		t.Fatalf("the page (status %d) does not show the unknown row", resp.StatusCode)
	}
	if strings.Contains(body, `action="/ui/admin/addons/ghost-addon`) {
		t.Error("the page offers a switch for an add-on this build does not have")
	}
	if resp, _ := e.post(nil, "/ui/admin/addons/ghost-addon/disable", url.Values{}); resp.StatusCode != http.StatusNotFound {
		t.Errorf("changing the unknown add-on: status %d, want 404", resp.StatusCode)
	}
	if addonRows(t, st) != 1 {
		t.Error("the unknown row was changed")
	}
}

// TestAddonSetupReadsCairnbookAddons: the value of CAIRNBOOK_ADDONS that serve passes on forces the add-ons
// off only when it is "off"; any other non-empty value is logged and changes nothing; the registry is the
// build's own, which holds no add-on yet.
func TestAddonSetupReadsCairnbookAddons(t *testing.T) {
	for env, want := range map[string]bool{"off": true, "OFF": true, " off ": true, "": false, "on": false, "of": false, "0": false} {
		logs := &syncBuffer{}
		got := addonSetup(env, testLogger(logs))
		if got.ForcedOff != want {
			t.Errorf("CAIRNBOOK_ADDONS=%q: ForcedOff = %v, want %v", env, got.ForcedOff, want)
		}
		if got.Registry == nil || len(got.Registry.All()) != 0 {
			t.Errorf("CAIRNBOOK_ADDONS=%q: the registry is %v, want the build's empty one", env, got.Registry)
		}
		warned := strings.Contains(logs.String(), "other than off")
		if warned != (env != "" && !want) {
			t.Errorf("CAIRNBOOK_ADDONS=%q: warned = %v", env, warned)
		}
	}
}

// TestAddonsPageWithNoAddonsOverTheRealServer: the production build registers none, so the page says so.
func TestAddonsPageWithNoAddonsOverTheRealServer(t *testing.T) {
	e := newAdminEnvWith(t, AddonSetup{Registry: addons.Builtin()})
	resp, body := e.get(nil, "/ui/admin/addons")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "No add-ons are built in yet") {
		t.Fatalf("status %d; the page does not say that no add-on is built in", resp.StatusCode)
	}
}
