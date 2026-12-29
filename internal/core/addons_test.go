package core

import (
	"context"
	"strings"
	"testing"

	"github.com/djm56/cairnbook/internal/addons"
	"github.com/djm56/cairnbook/internal/store"
)

// The add-on calls (CONTRACT §9 item 93, PLAN M6.8 item 1 and D49), on the real core and store with a
// test-only add-on registered: production registers none yet. The refusal of every caller but an admin's
// password session, on all three calls, is in TestAPIKeyIsRefusedOnEveryAdminAndOwnAccountAction.

// secretNote is the value the tests save in a text setting. It stands for anything an admin types: an
// audit event may name that the setting changed and never what it was changed to.
const secretNote = "hunter2-do-not-log"

// addonRig is the sign-in rig with an admin and a registry of two test add-ons: "demo-addon", which makes
// network calls, declares a job and has one setting of each kind, and "plain", which has none of those.
type addonRig struct {
	*siRig
	admin int64
	ctx   context.Context
}

// newAddonRig makes the rig. forcedOff is CAIRNBOOK_ADDONS=off.
func newAddonRig(t *testing.T, forcedOff bool) *addonRig {
	t.Helper()
	r := &addonRig{siRig: newSiRig(t, 0)}
	r.admin = r.addUser("boss", "admin")
	r.ctx = adminCtx(r.admin)
	reg := addons.NewRegistry()
	for _, a := range []addons.Addon{
		{
			Key: "demo-addon", Name: "Demo add-on", Description: "A test add-on.", Network: true,
			Job: &addons.Job{Name: "nightly", Description: "Runs at night."}, Panel: "Demo",
			Settings: []addons.Setting{
				{Key: "note", Label: "Note", Kind: addons.SettingText, MaxLen: 40},
				{Key: "verbose", Label: "Verbose", Kind: addons.SettingBool},
				{Key: "limit", Label: "Limit", Kind: addons.SettingInt, Min: 1, Max: 9, Default: "3"},
			},
		},
		{Key: "plain", Name: "Plain", Description: "No settings, no network."},
	} {
		if err := reg.Register(a); err != nil {
			t.Fatal(err)
		}
	}
	r.l.SetAddons(reg, forcedOff)
	return r
}

// addon returns the page entry of key from a list.
func (r *addonRig) addon(key string) AddonInfo {
	r.t.Helper()
	res, err := r.l.AddonList(r.ctx)
	if err != nil {
		r.t.Fatal(err)
	}
	for _, a := range res.Addons {
		if a.Key == key {
			return a
		}
	}
	r.t.Fatalf("add-on %s is not in the list %+v", key, res.Addons)
	return AddonInfo{}
}

// rows counts the rows of the addons table.
func (r *addonRig) rows() int {
	r.t.Helper()
	var n int
	if err := r.st.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM addons`).Scan(&n); err != nil {
		r.t.Fatal(err)
	}
	return n
}

// TestAddonsAreOffByDefault: with nothing stored, every registered add-on is off and not active, with its
// declared facts and default settings, and nobody has changed it. Reading the list writes no row.
func TestAddonsAreOffByDefault(t *testing.T) {
	r := newAddonRig(t, false)
	res, err := r.l.AddonList(r.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if res.ForcedOff || len(res.Unknown) != 0 || len(res.Addons) != 2 || res.Addons[0].Key != "demo-addon" || res.Addons[1].Key != "plain" {
		t.Fatalf("list = %+v, want the two add-ons in key order and nothing else", res)
	}
	for _, a := range res.Addons {
		if a.Enabled || a.Active || a.UpdatedAt != nil || a.UpdatedBy != "" {
			t.Errorf("%s is %+v, want off, inactive and never changed", a.Key, a)
		}
	}
	d := res.Addons[0]
	if !d.Network || d.Job != "nightly" || d.Panel != "Demo" || len(d.Settings) != 3 {
		t.Errorf("declared facts of demo-addon = %+v", d)
	}
	want := map[string]string{"note": "", "verbose": "false", "limit": "3"}
	for _, s := range d.Settings {
		if s.Value != want[s.Key] {
			t.Errorf("default of %s = %q, want %q", s.Key, s.Value, want[s.Key])
		}
	}
	if r.rows() != 0 {
		t.Error("reading the list wrote a row")
	}
}

// TestAddonToggleWritesAnEventWithNoSecret: turning an add-on on and off changes the stored switch, names the
// admin and writes one event each way that holds the add-on's key and nothing else, however the settings were
// set. Off keeps the settings. A repeat of the state it is in is refused and writes nothing.
func TestAddonToggleWritesAnEventWithNoSecret(t *testing.T) {
	r := newAddonRig(t, false)
	if err := r.l.AddonSettingsSet(r.ctx, AddonSettingsRequest{Key: "demo-addon",
		Values: map[string]string{"note": secretNote, "limit": "7", "verbose": "true"}}); err != nil {
		t.Fatal(err)
	}
	if err := r.l.AddonSet(r.ctx, AddonSetRequest{Key: "demo-addon", Enabled: true, RemoteAddr: "192.0.2.4"}); err != nil {
		t.Fatal(err)
	}
	a := r.addon("demo-addon")
	if !a.Enabled || !a.Active || a.UpdatedBy != "boss" || a.UpdatedAt == nil {
		t.Fatalf("after turning on: %+v", a)
	}
	ev := r.oneEvent("addon.enable")
	if ev.ActorKind != "user" || ev.ActorUser.Int64 != r.admin || ev.ViaKey.Valid || ev.Detail != `{"addon":"demo-addon"}` {
		t.Errorf("enable event = %+v, want the admin and the key of the add-on only", ev)
	}

	wantKind(t, r.l.AddonSet(r.ctx, AddonSetRequest{Key: "demo-addon", Enabled: true}), KindRefused, "turning on an add-on that is on")

	if err := r.l.AddonSet(r.ctx, AddonSetRequest{Key: "demo-addon", Enabled: false}); err != nil {
		t.Fatal(err)
	}
	a = r.addon("demo-addon")
	if a.Enabled || a.Active {
		t.Errorf("after turning off: %+v", a)
	}
	got := map[string]string{}
	for _, s := range a.Settings {
		got[s.Key] = s.Value
	}
	if got["note"] != secretNote || got["limit"] != "7" || got["verbose"] != "true" {
		t.Errorf("turning off lost the settings: %v", got)
	}
	if ev := r.oneEvent("addon.disable"); ev.Detail != `{"addon":"demo-addon"}` {
		t.Errorf("disable event = %+v", ev)
	}
	wantKind(t, r.l.AddonSet(r.ctx, AddonSetRequest{Key: "demo-addon", Enabled: false}), KindRefused, "turning off an add-on that is off")

	if n := len(r.acctEvents("addon.enable")) + len(r.acctEvents("addon.disable")) + len(r.acctEvents("addon.settings")); n != 3 {
		t.Errorf("%d add-on events, want 3: a refused call wrote one", n)
	}
	for _, e := range r.acctEvents("") {
		if strings.Contains(e.Detail, secretNote) {
			t.Errorf("event %s holds a setting's value: %s", e.Action, e.Detail)
		}
	}
}

// TestAddonSettingsAreCheckedAgainstTheSchema: each value is checked before anything is written, a name the
// schema does not declare is invalid, a save that changes nothing writes nothing, and a save that changes
// something writes one event naming the settings and never a value.
func TestAddonSettingsAreCheckedAgainstTheSchema(t *testing.T) {
	r := newAddonRig(t, false)
	set := func(key string, v map[string]string) error {
		return r.l.AddonSettingsSet(r.ctx, AddonSettingsRequest{Key: key, Values: v})
	}
	good := map[string]string{"note": "n1", "limit": "4", "verbose": "true"}

	for name, v := range map[string]map[string]string{
		"a number out of range":  {"note": "n", "limit": "10"},
		"text over its limit":    {"note": strings.Repeat("x", 41), "limit": "2"},
		"a name not declared":    {"note": "n", "limit": "2", "extra": "1"},
		"a text left out":        {"limit": "2"},
		"a switch with no sense": {"note": "n", "limit": "2", "verbose": "maybe"},
	} {
		wantKind(t, set("demo-addon", v), KindInvalid, name)
	}
	if r.rows() != 0 || len(r.acctEvents("addon.settings")) != 0 {
		t.Fatal("a refused save wrote a row or an event")
	}

	if err := set("demo-addon", good); err != nil {
		t.Fatal(err)
	}
	if r.rows() != 1 {
		t.Fatalf("a save wrote %d rows, want 1", r.rows())
	}
	// The row is saved while the add-on is off: it stays off.
	if a := r.addon("demo-addon"); a.Enabled || a.Settings[0].Value != "n1" || a.Settings[2].Value != "4" {
		t.Errorf("after the save: %+v", a)
	}
	if ev := r.oneEvent("addon.settings"); ev.Detail != `{"addon":"demo-addon","settings":["limit","note","verbose"]}` {
		t.Errorf("settings event = %s, want the names of the three that changed", ev.Detail)
	}

	// The same values again change nothing and write nothing; an unticked switch counts as false.
	if err := set("demo-addon", good); err != nil {
		t.Fatal(err)
	}
	if n := len(r.acctEvents("addon.settings")); n != 1 {
		t.Errorf("a save that changed nothing wrote an event: %d in all", n)
	}
	if err := set("demo-addon", map[string]string{"note": "n1", "limit": "4"}); err != nil {
		t.Fatal(err)
	}
	evs := r.acctEvents("addon.settings")
	if len(evs) != 2 || evs[1].Detail != `{"addon":"demo-addon","settings":["verbose"]}` {
		t.Errorf("events after unticking the switch = %+v", evs)
	}

	// An add-on with no schema takes no setting.
	wantKind(t, set("plain", map[string]string{"x": "1"}), KindInvalid, "a setting of an add-on that has none")
	if err := set("plain", nil); err != nil {
		t.Errorf("an empty save of an add-on with no settings: %v", err)
	}
}

// TestAddonsForcedOffByTheEnvironment: with CAIRNBOOK_ADDONS=off every add-on is off whatever its row says,
// the list says so, and a switch or a settings change is refused and writes nothing. What was stored before
// is kept, and the add-on comes back as it was when the server starts without the variable.
func TestAddonsForcedOffByTheEnvironment(t *testing.T) {
	r := newAddonRig(t, false)
	if err := r.l.AddonSet(r.ctx, AddonSetRequest{Key: "plain", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if !r.addon("plain").Active {
		t.Fatal("an add-on that is on is not active")
	}
	events := len(r.acctEvents(""))

	reg := r.l.addons
	r.l.SetAddons(reg, true) // the server restarted with CAIRNBOOK_ADDONS=off
	res, err := r.l.AddonList(r.ctx)
	if err != nil || !res.ForcedOff {
		t.Fatalf("list = %+v, %v; want ForcedOff", res, err)
	}
	for _, a := range res.Addons {
		if a.Active {
			t.Errorf("%s is active while every add-on is forced off", a.Key)
		}
	}
	if a := r.addon("plain"); !a.Enabled {
		t.Error("forcing off changed the stored switch: it must be kept")
	}
	wantKind(t, r.l.AddonSet(r.ctx, AddonSetRequest{Key: "plain", Enabled: false}), KindRefused, "a switch while forced off")
	wantKind(t, r.l.AddonSet(r.ctx, AddonSetRequest{Key: "demo-addon", Enabled: true}), KindRefused, "turning on while forced off")
	wantKind(t, r.l.AddonSettingsSet(r.ctx, AddonSettingsRequest{Key: "plain"}), KindRefused, "settings while forced off")
	if len(r.acctEvents("")) != events {
		t.Error("a refused change wrote an event")
	}

	r.l.SetAddons(reg, false)
	if a := r.addon("plain"); !a.Enabled || !a.Active {
		t.Errorf("after the variable is gone: %+v, want on and active as before", a)
	}
}

// TestAddonActiveAgreesWithTheListAndNeedsNoSession: AddonActive, which the scheduler asks with no session,
// gives for every add-on the same answer as the Active of AddonList, in each state: no row, on, off again,
// forced off, and a key no build registers (not active, and not an error). It writes nothing.
func TestAddonActiveAgreesWithTheListAndNeedsNoSession(t *testing.T) {
	r := newAddonRig(t, false)
	check := func(state string, want bool) {
		t.Helper()
		for _, key := range []string{"plain", "demo-addon"} {
			got, err := r.l.AddonActive(context.Background(), key) // no admin in this context
			if err != nil || got != r.addon(key).Active {
				t.Errorf("%s: AddonActive(%s) = %v, %v; the list says %v", state, key, got, err, r.addon(key).Active)
			}
		}
		if got, _ := r.l.AddonActive(context.Background(), "plain"); got != want {
			t.Errorf("%s: AddonActive(plain) = %v, want %v", state, got, want)
		}
	}
	check("no row", false)
	if err := r.l.AddonSet(r.ctx, AddonSetRequest{Key: "plain", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	check("on", true)
	r.l.SetAddons(r.l.addons, true)
	check("forced off", false)
	r.l.SetAddons(r.l.addons, false)
	if err := r.l.AddonSet(r.ctx, AddonSetRequest{Key: "plain", Enabled: false}); err != nil {
		t.Fatal(err)
	}
	check("off again", false)

	// A row for an add-on this build does not register is not active, whatever it says.
	if err := r.st.WithTx(context.Background(), func(q store.Querier) error {
		return store.SetAddon(context.Background(), q, store.AddonRow{Key: "ghost", Enabled: true, UpdatedAt: r.l.now()})
	}); err != nil {
		t.Fatal(err)
	}
	if got, err := r.l.AddonActive(context.Background(), "ghost"); err != nil || got {
		t.Errorf("AddonActive(ghost) = %v, %v; want false and no error", got, err)
	}
}

// TestAddonUnknownKeyIsIgnoredAndReported: a row whose key no add-on of the build registers is not an error.
// The list reports it apart from the add-ons, the start-up read names it, and a change to it is not_found.
func TestAddonUnknownKeyIsIgnoredAndReported(t *testing.T) {
	r := newAddonRig(t, false)
	r.tx(func(q store.Querier) error {
		return store.SetAddon(context.Background(), q, store.AddonRow{Key: "ghost", Enabled: true, Settings: `{"a":1}`, UpdatedBy: r.admin, UpdatedAt: r.clk.now()})
	})
	res, err := r.l.AddonList(r.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Addons) != 2 || len(res.Unknown) != 1 || res.Unknown[0].Key != "ghost" || !res.Unknown[0].Enabled {
		t.Fatalf("list = %+v, want two add-ons and the one unknown row", res)
	}
	keys, err := r.l.AddonUnknownKeys(context.Background())
	if err != nil || len(keys) != 1 || keys[0] != "ghost" {
		t.Errorf("AddonUnknownKeys = %v, %v", keys, err)
	}
	wantKind(t, r.l.AddonSet(r.ctx, AddonSetRequest{Key: "ghost", Enabled: false}), KindNotFound, "a switch of an unknown add-on")
	wantKind(t, r.l.AddonSettingsSet(r.ctx, AddonSettingsRequest{Key: "ghost"}), KindNotFound, "settings of an unknown add-on")
	if r.rows() != 1 {
		t.Errorf("the unknown row was changed or others were added: %d rows", r.rows())
	}
}

// TestAddonKeyFormIsChecked: a key that is not of the form of an add-on key is invalid, before anything is
// looked up.
func TestAddonKeyFormIsChecked(t *testing.T) {
	r := newAddonRig(t, false)
	for _, key := range []string{"", "Demo", "a b", "../x", strings.Repeat("a", addons.MaxKeyLen+1)} {
		wantKind(t, r.l.AddonSet(r.ctx, AddonSetRequest{Key: key, Enabled: true}), KindInvalid, "key "+key)
		wantKind(t, r.l.AddonSettingsSet(r.ctx, AddonSettingsRequest{Key: key}), KindInvalid, "settings of key "+key)
	}
}

// TestAddonsWithNoneRegistered: a Local that was never given a registry is a build with no add-on, which is
// what production is today: the list is empty, and a switch names nothing that exists.
func TestAddonsWithNoneRegistered(t *testing.T) {
	r := newSiRig(t, 0)
	admin := r.addUser("boss", "admin")
	res, err := r.l.AddonList(adminCtx(admin))
	if err != nil || len(res.Addons) != 0 || len(res.Unknown) != 0 || res.ForcedOff {
		t.Fatalf("list = %+v, %v; want nothing", res, err)
	}
	wantKind(t, r.l.AddonSet(adminCtx(admin), AddonSetRequest{Key: "ai-review", Enabled: true}), KindNotFound, "turning on an add-on that is not built in")
	if keys, err := r.l.AddonUnknownKeys(context.Background()); err != nil || len(keys) != 0 {
		t.Errorf("AddonUnknownKeys = %v, %v", keys, err)
	}
}

// TestAddonChangeIsRefusedForAUserWhoIsNoLongerAnAdmin: the role is read again inside the transaction, so a
// session whose user was demoted after the adapter read its role changes nothing.
func TestAddonChangeIsRefusedForAUserWhoIsNoLongerAnAdmin(t *testing.T) {
	r := newAddonRig(t, false)
	other := r.addUser("other", "admin")
	if _, err := r.l.UserRoleSet(r.ctx, UserRoleSetRequest{UserID: other, Role: "viewer"}); err != nil {
		t.Fatal(err)
	}
	stale := adminCtx(other) // the adapter's word about the role is the old one
	wantKind(t, r.l.AddonSet(stale, AddonSetRequest{Key: "plain", Enabled: true}), KindAdminOnly, "a demoted admin")
	if _, err := r.l.AddonList(stale); KindOf(err) != KindAdminOnly {
		t.Errorf("a demoted admin's list: %v, want admin_only", err)
	}
	if r.rows() != 0 {
		t.Error("a refused call wrote a row")
	}
}
