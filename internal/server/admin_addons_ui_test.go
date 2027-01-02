package server

import (
	"bytes"
	"context"
	"database/sql"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/addons"
	"github.com/djm56/cairnbook/internal/secretbox"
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
	if len(out) != 8 {
		t.Fatalf("the route table has %d add-on routes, want 8: the page and its on, off, settings, key, key-clear, resume-job and test forms", len(out))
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
// build's own, which holds the AI review and no other add-on.
func TestAddonSetupReadsCairnbookAddons(t *testing.T) {
	for env, want := range map[string]bool{"off": true, "OFF": true, " off ": true, "": false, "on": false, "of": false, "0": false} {
		logs := &syncBuffer{}
		got := addonSetup(env, testLogger(logs))
		if got.ForcedOff != want {
			t.Errorf("CAIRNBOOK_ADDONS=%q: ForcedOff = %v, want %v", env, got.ForcedOff, want)
		}
		if got.Registry == nil || len(got.Registry.All()) != 1 || got.Registry.All()[0].Key != addons.AIReviewKey {
			t.Errorf("CAIRNBOOK_ADDONS=%q: the registry is %v, want the build's own, the AI review alone", env, got.Registry)
		}
		warned := strings.Contains(logs.String(), "other than off")
		if warned != (env != "" && !want) {
			t.Errorf("CAIRNBOOK_ADDONS=%q: warned = %v", env, warned)
		}
	}
}

// TestAddonsPageWithNoAddonsOverTheRealServer: a build with an empty registry shows a page that says so.
func TestAddonsPageWithNoAddonsOverTheRealServer(t *testing.T) {
	e := newAdminEnvWith(t, AddonSetup{Registry: addons.NewRegistry()})
	resp, body := e.get(nil, "/ui/admin/addons")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "No add-ons are built in yet") {
		t.Fatalf("status %d; the page does not say that no add-on is built in", resp.StatusCode)
	}
}

// providerKeyText is the provider key the AI review test types into the key form. Its middle must be found
// nowhere but in the request that sets it (not in a page, an event, a log line or a column), and its last four
// characters, "7654", are the only part that may be shown.
const providerKeyText = "sk-TYPED-PROVIDER-middle-7654"

// TestAIReviewSettingsOverTheRealServer: the production registry's AI review, over a real listener with the real
// core, store and an encryption key. It is listed off with no key and no job; an admin stores the key through
// the write-only form (the page shows only its state and last four characters); turns it on and sees it active;
// saves the settings with a bad value (400, nothing written) and a good one (an event that names the settings and
// no value); ticks a project and uses "select all"; and removes the key.
func TestAIReviewSettingsOverTheRealServer(t *testing.T) {
	box, err := secretbox.New(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	e := newAdminEnvWith(t, AddonSetup{Registry: addons.Builtin(), SecretBox: box})
	now := time.Now().UTC()
	for _, p := range []string{"alpha", "beta"} {
		if err := store.EnsureProject(context.Background(), e.st, store.ProjectRow{Name: p, CreatedAt: now, LastSeenAt: now, Settings: `{"parallel_tasks":false}`}); err != nil {
			t.Fatal(err)
		}
	}
	path := "/ui/admin/addons/ai-review/"

	resp, body := e.get(nil, "/ui/admin/addons")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "AI review") || !strings.Contains(body, `class="pill pill-off">off`) ||
		!strings.Contains(body, ">not stored</span>") || !strings.Contains(body, "Privacy notice.") || !strings.Contains(body, "Background job</dt><dd>Review run") {
		t.Fatalf("the page (status %d) does not list the AI review off, with no key, its review job and the privacy notice", resp.StatusCode)
	}
	if addonRows(t, e.st) != 0 {
		t.Fatal("reading the page wrote a row")
	}
	// The OpenCode session header setting is drawn, as a switch, with help that names OpenCode Go.
	if !strings.Contains(body, `name="set-opencode-session"`) || !strings.Contains(body, "OpenCode session header") || !strings.Contains(body, "OpenCode Go") {
		t.Error("the page does not draw the OpenCode session header setting with its help")
	}

	// The write-only key form.
	resp, body = e.post(nil, path+"key", url.Values{"secret": {"short"}})
	if resp.StatusCode != http.StatusBadRequest || strings.Contains(body, "short</") || !strings.Contains(body, "a provider key is") {
		t.Errorf("a short key: status %d", resp.StatusCode)
	}
	resp, _ = e.post(nil, path+"key", url.Values{"secret": {providerKeyText}})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/ui/admin/addons?done=key-set" {
		t.Fatalf("set key: status %d, location %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	resp, body = e.get(nil, "/ui/admin/addons?done=key-set")
	if !strings.Contains(body, ">stored</span>") || !strings.Contains(body, `ends in <span class="id">7654</span>`) || strings.Contains(body, "PROVIDER-middle") || strings.Contains(body, "sk-TYPED") {
		t.Error("the page after a set does not show set and the last four characters alone")
	}

	// On, and active.
	if resp, _ = e.post(nil, path+"enable", url.Values{}); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("enable: status %d", resp.StatusCode)
	}
	if _, body = e.get(nil, "/ui/admin/addons"); !strings.Contains(body, `pill-on">on, active`) {
		t.Error("the add-on that is on, with a key that opens, is not shown as active")
	}

	// Settings: a bad base URL is 400 and writes nothing; a good form saves, with the project ticked.
	form := func(kv ...string) url.Values {
		v := url.Values{
			"set-provider": {"anthropic"}, "set-base-url": {"https://api.anthropic.com"}, "set-model": {"model-TYPED-1"},
			"set-schedule": {"every-hours"}, "set-every-hours": {"24"}, "set-daily-time": {"03:00"}, "set-time-zone": {"UTC"},
			"set-projects": {""}, "set-learnings-per-run": {"50"}, "set-proposals-per-run": {"3"},
			"set-tokens-per-run": {"200000"}, "set-cost-per-day-cents": {"100"}, "set-cost-per-month-cents": {"1000"}, "set-allowed-ranges": {""},
		}
		for i := 0; i+1 < len(kv); i += 2 {
			v.Set(kv[i], kv[i+1])
		}
		return v
	}
	before := eventRows(t, e.st, "addon.settings")
	resp, body = e.post(nil, path+"settings", form("set-base-url", "http://TYPED-public.example.com"))
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "Base URL: must be https, except to this machine") || strings.Contains(body, "TYPED-public") {
		t.Errorf("a plain-http public base URL: status %d", resp.StatusCode)
	}
	resp, body = e.post(nil, path+"settings", form("set-allowed-ranges", "8.8.8.0/24"))
	if resp.StatusCode != http.StatusBadRequest || strings.Contains(body, "8.8.8.0") {
		t.Errorf("a public range: status %d", resp.StatusCode)
	}
	resp, _ = e.post(nil, path+"settings", form("set-projects", "no-such-project"))
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("a project that does not exist: status %d, want 400", resp.StatusCode)
	}
	resp, body = e.post(nil, path+"settings", form("set-schedule", "daily", "set-time-zone", "TYPED/Nowhere"))
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "Time zone: must be the name of a time zone") || strings.Contains(body, "TYPED/Nowhere") {
		t.Errorf("a daily schedule with a zone that is not there: status %d", resp.StatusCode)
	}
	resp, _ = e.post(nil, path+"settings", form("set-schedule", "daily", "set-daily-time", "25:00"))
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("a daily time of 25:00: status %d, want 400", resp.StatusCode)
	}
	if eventRows(t, e.st, "addon.settings") != before {
		t.Error("a refused form wrote an event")
	}

	ticked := form("set-allowed-ranges", "10.5.0.0/16")
	ticked["set-projects"] = []string{"", "alpha"}
	if resp, _ = e.post(nil, path+"settings", ticked); resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/ui/admin/addons?done=settings" {
		t.Fatalf("a good form: status %d", resp.StatusCode)
	}
	_, body = e.get(nil, "/ui/admin/addons")
	if !strings.Contains(body, `value="alpha" checked`) || strings.Contains(body, `value="beta" checked`) || !strings.Contains(body, `value="10.5.0.0/16"`) {
		t.Error("the page does not show alpha opted in, beta not, and the saved range")
	}
	sel := form("set-model", "model-TYPED-1", "select-all", "projects")
	if resp, _ = e.post(nil, path+"settings", sel); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("select all: status %d", resp.StatusCode)
	}
	if _, body = e.get(nil, "/ui/admin/addons"); !strings.Contains(body, `value="alpha" checked`) || !strings.Contains(body, `value="beta" checked`) {
		t.Error("select all did not tick both projects")
	}

	// A daily schedule saves and shows (after the checks of the first settings event, which this save would
	// otherwise be).
	daily := form("set-schedule", "daily", "set-daily-time", "04:30", "set-time-zone", "Etc/GMT-2")
	if resp, _ = e.post(nil, path+"settings", daily); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("a daily schedule: status %d", resp.StatusCode)
	}
	_, body = e.get(nil, "/ui/admin/addons")
	if !strings.Contains(body, `<option value="daily" selected>`) || !strings.Contains(body, `value="04:30"`) || !strings.Contains(body, `value="Etc/GMT-2"`) {
		t.Error("the page does not show the saved daily schedule")
	}

	// Removing the key. (The refusal of a key session and of another role on every add-on route, the key routes
	// included, is walked by TestAddonRoutesRefuseEveryKeyAndOtherRole.)
	if resp, _ = e.post(nil, path+"key/clear", url.Values{}); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("clear key: status %d", resp.StatusCode)
	}
	if _, body = e.get(nil, "/ui/admin/addons"); !strings.Contains(body, ">not stored</span>") {
		t.Error("the page does not show the key as not stored after a clear")
	}
	resp, _ = e.post(nil, path+"key/clear", url.Values{})
	if resp.StatusCode != http.StatusConflict {
		t.Errorf("clearing a key that is not stored: status %d, want 409", resp.StatusCode)
	}

	// The audit trail names the settings and the keys' add-on, and holds no value and no part of the key.
	var detail string
	if err := e.st.QueryRowContext(context.Background(),
		`SELECT detail FROM account_events WHERE action = 'addon.settings' ORDER BY id LIMIT 1`).Scan(&detail); err != nil ||
		detail != `{"addon":"ai-review","settings":["allowed-ranges","model","projects"]}` {
		t.Errorf("first settings event = %q, %v", detail, err)
	}
	var all string
	if err := e.st.QueryRowContext(context.Background(), `SELECT group_concat(detail, ' ') FROM account_events`).Scan(&all); err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{"PROVIDER-middle", "sk-TYPED", "model-TYPED", "10.5.0.0", "alpha"} {
		if strings.Contains(all, leak) || strings.Contains(e.logs.String(), leak) {
			t.Errorf("%q reached an event or the log", leak)
		}
	}
	if eventRows(t, e.st, "addon.key_set") != 1 || eventRows(t, e.st, "addon.key_clear") != 1 || eventRows(t, e.st, "addon.enable") != 1 {
		t.Error("the key set, key clear and enable events are not one each")
	}
	var jobs int
	if err := e.st.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM jobs`).Scan(&jobs); err != nil || jobs != 0 {
		t.Errorf("%d job rows, %v: the AI review declares no job in this cut", jobs, err)
	}
}
