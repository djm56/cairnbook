package core

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/addons"
	"github.com/djm56/cairnbook/internal/store"
)

// The AI review add-on's settings on the real core and store (PLAN M6.8 item 10): the production registry, off
// by default, every value checked in core, the per-project opt-in checked against the projects that exist, and
// the audit event that names the settings changed and never a value.

// aiRig is the add-on rig with the production registry and an encryption key loaded.
func aiRig(t *testing.T) *addonRig {
	t.Helper()
	r := newAddonRig(t, false)
	r.l.SetAddons(addons.Builtin(), false)
	r.l.SetSecretBox(boxWith(t, 1))
	return r
}

// aiValues returns a complete, valid settings form for the AI review, with the overrides applied. Every
// setting is given, since core saves every declared setting.
func aiValues(over map[string]string) map[string]string {
	v := map[string]string{
		"provider": "anthropic", "base-url": "https://api.anthropic.com", "model": "a-model", "schedule": "every-hours", "every-hours": "24",
		"daily-time": "03:00", "time-zone": "UTC", "projects": "", "learnings-per-run": "50", "proposals-per-run": "3", "tokens-per-run": "200000",
		"cost-per-day-cents": "100", "cost-per-month-cents": "1000", "allowed-ranges": "",
	}
	for k, x := range over {
		v[k] = x
	}
	return v
}

// seedAIProject makes a project row.
func seedAIProject(t *testing.T, st *store.Store, name string) {
	t.Helper()
	now := time.Now().UTC()
	if err := store.EnsureProject(context.Background(), st, store.ProjectRow{
		Name: name, CreatedAt: now, LastSeenAt: now, Settings: `{"parallel_tasks":false}`,
	}); err != nil {
		t.Fatalf("seed project %s: %v", name, err)
	}
}

// TestAIReviewIsRegisteredOffWithDefaults: in the production registry the add-on is listed, off, not active,
// makes network calls, declares its review job, has no project opted in and the budget of $1 a day and $10 a
// month. Reading the list writes nothing.
func TestAIReviewIsRegisteredOffWithDefaults(t *testing.T) {
	r := aiRig(t)
	a := r.addon("ai-review")
	if a.Enabled || a.Active || !a.Network || a.Job != "Review run" || a.KeyState != KeyNotSet {
		t.Fatalf("ai-review = %+v, want off, inactive, with network calls, its review job and no key", a)
	}
	got := map[string]string{}
	for _, s := range a.Settings {
		got[s.Key] = s.Value
	}
	if got["projects"] != "" || got["cost-per-day-cents"] != "100" || got["cost-per-month-cents"] != "1000" ||
		got["schedule"] != "every-hours" || got["every-hours"] != "24" || got["daily-time"] != "03:00" || got["time-zone"] != "UTC" ||
		got["allowed-ranges"] != "" || got["provider"] != "anthropic" {
		t.Errorf("default settings = %v", got)
	}
	if r.rows() != 0 {
		t.Error("reading the list wrote a row")
	}
}

// TestAIReviewSettingsAreCheckedInCore: each bad value is refused as invalid by core itself, with a message
// that repeats nothing typed, and nothing is written. A good complete form is saved.
func TestAIReviewSettingsAreCheckedInCore(t *testing.T) {
	r := aiRig(t)
	seedAIProject(t, r.st, "alpha")
	bad := map[string]map[string]string{
		"http to a public host":       {"base-url": "http://TYPED-HOST.example.com"},
		"credentials in the url":      {"base-url": "https://TYPED:pw@example.com"},
		"a query in the url":          {"base-url": "https://example.com/?key=TYPED"},
		"an empty url":                {"base-url": ""},
		"an unknown provider":         {"provider": "TYPED"},
		"a public range":              {"allowed-ranges": "8.8.8.0/24"},
		"the whole space":             {"allowed-ranges": "0.0.0.0/0"},
		"a range wider than a block":  {"allowed-ranges": "10.0.0.0/7"},
		"a range with a blank entry":  {"allowed-ranges": "10.0.0.0/8,"},
		"link-local":                  {"allowed-ranges": "169.254.0.0/16"},
		"a project that is not there": {"projects": "alpha,TYPED-nope"},
		"a bad project name":          {"projects": "Bad Name"},
		"hours below the minimum":     {"every-hours": "0"},
		"hours above the maximum":     {"every-hours": "721"},
		"an unknown schedule":         {"schedule": "TYPED"},
		"a daily time of 24:00":       {"schedule": "daily", "daily-time": "24:00"},
		"a daily time of 23:60":       {"schedule": "daily", "daily-time": "23:60"},
		"a daily time without zeros":  {"schedule": "daily", "daily-time": "3:00"},
		"an empty daily time":         {"schedule": "daily", "daily-time": ""},
		"a bad time kept while every": {"daily-time": "TYPED"},
		"a zone that is not there":    {"schedule": "daily", "time-zone": "TYPED/Nowhere"},
		"an empty zone":               {"schedule": "daily", "time-zone": ""},
		"the host's own zone":         {"schedule": "daily", "time-zone": "Local"},
		"a zone path":                 {"schedule": "daily", "time-zone": "../TYPED"},
		"no learnings":                {"learnings-per-run": "0"},
		"too many proposals":          {"proposals-per-run": "21"},
		"too few tokens":              {"tokens-per-run": "10"},
		"a zero daily cost":           {"cost-per-day-cents": "0"},
		"text for a number":           {"cost-per-month-cents": "ten"},
		"a model on two lines":        {"model": "a\nb"},
		"a model that is too long":    {"model": strings.Repeat("m", 101)},
	}
	for name, over := range bad {
		err := r.l.AddonSettingsSet(r.ctx, AddonSettingsRequest{Key: "ai-review", Values: aiValues(over)})
		wantKind(t, err, KindInvalid, name)
		if strings.Contains(err.Error(), "TYPED") {
			t.Errorf("%s: the message repeats typed text: %v", name, err)
		}
	}
	// A name the schema does not declare, and a setting left out, are refused as for any add-on.
	wantKind(t, r.l.AddonSettingsSet(r.ctx, AddonSettingsRequest{Key: "ai-review", Values: aiValues(map[string]string{"extra": "x"})}), KindInvalid, "an undeclared setting")
	short := aiValues(nil)
	delete(short, "model")
	wantKind(t, r.l.AddonSettingsSet(r.ctx, AddonSettingsRequest{Key: "ai-review", Values: short}), KindInvalid, "a missing setting")
	if r.rows() != 0 || len(r.acctEvents("addon.settings")) != 0 {
		t.Fatal("a refused form wrote a row or an event")
	}

	good := aiValues(map[string]string{
		"provider": "openai-compatible", "base-url": "http://localhost:11434/v1", "projects": "alpha",
		"allowed-ranges": "10.1.0.0/16, fd00::/8", "cost-per-day-cents": "50",
		"schedule": "daily", "daily-time": "04:30", "time-zone": "Etc/GMT-2",
	})
	if err := r.l.AddonSettingsSet(r.ctx, AddonSettingsRequest{Key: "ai-review", Values: good}); err != nil {
		t.Fatalf("a good form was refused: %v", err)
	}
	got := map[string]string{}
	for _, s := range r.addon("ai-review").Settings {
		got[s.Key] = s.Value
	}
	if got["provider"] != "openai-compatible" || got["base-url"] != "http://localhost:11434/v1" || got["projects"] != "alpha" || got["cost-per-day-cents"] != "50" ||
		got["schedule"] != "daily" || got["daily-time"] != "04:30" || got["time-zone"] != "Etc/GMT-2" {
		t.Errorf("saved settings = %v", got)
	}
}

// TestAIReviewStoredTokensBelowTheMinimumAreReadNotRefused: the setting's Min is checked when a form is saved
// (Setting.Check in checkAddonSettings) and not when the stored row is read. A row saved under an earlier,
// lower Min (1000) is still read by ReviewSettings, so the run gets the value the admin saved and stops cleanly
// on its token limit when one call does not fit; a form that sends 1000 again is refused until it is raised.
func TestAIReviewStoredTokensBelowTheMinimumAreReadNotRefused(t *testing.T) {
	r := aiRig(t)
	if err := r.st.WithTx(r.ctx, func(q store.Querier) error {
		return store.SetAddon(r.ctx, q, store.AddonRow{Key: "ai-review", Settings: `{"tokens-per-run":1000}`, UpdatedAt: time.Now().UTC()})
	}); err != nil {
		t.Fatal(err)
	}
	s, err := r.l.ReviewSettings(r.ctx)
	if err != nil || s.TokensPerRun != 1000 {
		t.Fatalf("ReviewSettings = tokens %d, %v; want the stored 1000 read without an error", s.TokensPerRun, err)
	}
	wantKind(t, r.l.AddonSettingsSet(r.ctx, AddonSettingsRequest{Key: "ai-review", Values: aiValues(map[string]string{"tokens-per-run": "1000"})}), KindInvalid, "a save of 1000")
}

// TestAIReviewProjectOptIn: a project is off until it is in the set; the set is stored sorted without a
// repeat, so the same set in another order is no change; a project made afterwards, and an archived one that
// was not ticked, are off; an archived project may be in the set.
func TestAIReviewProjectOptIn(t *testing.T) {
	r := aiRig(t)
	for _, p := range []string{"alpha", "beta", "gamma"} {
		seedAIProject(t, r.st, p)
	}
	save := func(projects string) error {
		return r.l.AddonSettingsSet(r.ctx, AddonSettingsRequest{Key: "ai-review", Values: aiValues(map[string]string{"projects": projects})})
	}
	opted := func() string {
		for _, s := range r.addon("ai-review").Settings {
			if s.Key == "projects" {
				return s.Value
			}
		}
		return "?"
	}
	if opted() != "" {
		t.Fatalf("projects opted in at the start = %q, want none", opted())
	}
	if err := save("gamma,alpha,gamma"); err != nil {
		t.Fatal(err)
	}
	if opted() != "alpha,gamma" {
		t.Errorf("stored set = %q, want alpha,gamma", opted())
	}
	if n := len(r.acctEvents("addon.settings")); n != 1 {
		t.Fatalf("%d settings events, want 1", n)
	}
	if err := save("alpha,gamma"); err != nil || len(r.acctEvents("addon.settings")) != 1 {
		t.Errorf("the same set in another order wrote an event or failed: %v", err)
	}
	seedAIProject(t, r.st, "delta") // a project made later
	if strings.Contains(opted(), "delta") || strings.Contains(opted(), "beta") {
		t.Errorf("a project nobody ticked is opted in: %q", opted())
	}
	if err := r.l.ProjectArchive(r.ctx, ProjectArchiveRequest{Project: "gamma"}); err != nil {
		t.Fatal(err)
	}
	if err := save("alpha,gamma"); err != nil {
		t.Errorf("an archived project may stay in the set: %v", err)
	}
	if err := save(""); err != nil || opted() != "" {
		t.Errorf("clearing the set: %v, %q", err, opted())
	}
}

// TestAIReviewSettingsEventNamesNoValue: a change writes one addon.settings event that names the add-on and
// the settings changed, in order, and holds none of the values typed, the project names included.
func TestAIReviewSettingsEventNamesNoValue(t *testing.T) {
	r := aiRig(t)
	seedAIProject(t, r.st, "alpha")
	err := r.l.AddonSettingsSet(r.ctx, AddonSettingsRequest{Key: "ai-review", RemoteAddr: "192.0.2.4", Values: aiValues(map[string]string{
		"model": "model-TYPED-123", "projects": "alpha", "allowed-ranges": "10.9.0.0/16", "cost-per-day-cents": "77",
	})})
	if err != nil {
		t.Fatal(err)
	}
	ev := r.oneEvent("addon.settings")
	want := `{"addon":"ai-review","settings":["allowed-ranges","cost-per-day-cents","model","projects"]}`
	if ev.ActorKind != "user" || ev.ActorUser.Int64 != r.admin || ev.Detail != want {
		t.Errorf("event = %+v, want the admin and %s", ev, want)
	}
	for _, leak := range []string{"TYPED", "alpha", "10.9.0.0", "77"} {
		if strings.Contains(ev.Detail, leak) {
			t.Errorf("the event holds a value: %q", leak)
		}
	}
}

// TestAIReviewActiveFollowsTheKey: turned on with no key, it is on and active (no key is needed until a call
// is made, and none is made yet); with a key it stays active and shows set and the last four characters; when
// the encryption key is not the one the key was sealed under it is on, not active, and needs_key, and setting
// the key again brings it back. The key is in no field of the list.
func TestAIReviewActiveFollowsTheKey(t *testing.T) {
	r := aiRig(t)
	if err := r.l.AddonSet(r.ctx, AddonSetRequest{Key: "ai-review", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if a := r.addon("ai-review"); !a.Enabled || !a.Active || a.KeyState != KeyNotSet {
		t.Fatalf("on with no key: %+v", a)
	}
	info, err := r.l.AddonKeySet(r.ctx, AddonKeySetRequest{Key: "ai-review", Secret: fakeProviderKey})
	if err != nil || info.State != KeySet || info.Last4 != "7654" {
		t.Fatalf("AddonKeySet = %+v, %v", info, err)
	}
	if a := r.addon("ai-review"); !a.Active || a.KeyState != KeySet || a.KeyLast4 != "7654" {
		t.Fatalf("with a key: %+v", a)
	}
	r.l.SetSecretBox(boxWith(t, 2)) // a restore onto a host with another encryption key
	a := r.addon("ai-review")
	if !a.Enabled || a.Active || a.KeyState != KeyNeedsKey {
		t.Fatalf("with a key that cannot be opened: %+v, want on, not active, needs_key", a)
	}
	if _, err := r.l.AddonKeySet(r.ctx, AddonKeySetRequest{Key: "ai-review", Secret: fakeProviderKey}); err != nil {
		t.Fatal(err)
	}
	if a := r.addon("ai-review"); !a.Active || a.KeyState != KeySet {
		t.Errorf("after setting the key again: %+v", a)
	}
	if hits := r.whereIs("PROVIDER-key-middle"); len(hits) != 0 {
		t.Errorf("the provider key is stored in clear text in %v", hits)
	}
}

// saveAI saves a complete AI review form with the overrides applied.
func (r *addonRig) saveAI(over map[string]string) error {
	return r.l.AddonSettingsSet(r.ctx, AddonSettingsRequest{Key: "ai-review", RemoteAddr: "192.0.2.4", Values: aiValues(over)})
}

// TestAIReviewBaseURLChangeClearsTheKey: a stored key is tied to the base URL it was entered for (DESIGN
// §8.1). Saving other settings, or the same URL again, keeps it. Changing the URL deletes it in the same save,
// the list then shows it as not set, and one addon.key_clear event, the one the clear call writes, records it
// with the add-on's name and no key text. A URL change with no key stored writes no key_clear event.
func TestAIReviewBaseURLChangeClearsTheKey(t *testing.T) {
	r := aiRig(t)
	if _, err := r.l.AddonKeySet(r.ctx, AddonKeySetRequest{Key: "ai-review", Secret: fakeProviderKey}); err != nil {
		t.Fatal(err)
	}
	if err := r.saveAI(map[string]string{"model": "other-model", "cost-per-day-cents": "42"}); err != nil {
		t.Fatal(err)
	}
	if err := r.saveAI(map[string]string{"model": "other-model", "cost-per-day-cents": "42"}); err != nil {
		t.Fatal(err)
	}
	if a := r.addon("ai-review"); a.KeyState != KeySet || r.secretRows() != 1 || len(r.acctEvents("addon.key_clear")) != 0 {
		t.Fatalf("other changes touched the key: %+v, %d rows, %d clear events", a, r.secretRows(), len(r.acctEvents("addon.key_clear")))
	}

	if err := r.saveAI(map[string]string{"base-url": "https://gateway.example.com/v1", "model": "other-model", "cost-per-day-cents": "42"}); err != nil {
		t.Fatal(err)
	}
	if a := r.addon("ai-review"); a.KeyState != KeyNotSet || a.KeyLast4 != "" || r.secretRows() != 0 {
		t.Fatalf("after a URL change the key is %+v with %d rows, want not set", a, r.secretRows())
	}
	ev := r.oneEvent("addon.key_clear")
	if ev.ActorKind != "user" || ev.ActorUser.Int64 != r.admin || ev.Detail != `{"addon":"ai-review"}` {
		t.Errorf("key_clear event = %+v, want the admin and the add-on name only", ev)
	}
	if hits := r.whereIs("PROVIDER"); len(hits) != 0 {
		t.Errorf("key text is in %v", hits)
	}
	for _, e := range r.acctEvents("addon.settings") {
		if strings.Contains(e.Detail, "PROVIDER") || strings.Contains(e.Detail, "7654") {
			t.Errorf("a settings event holds key text: %s", e.Detail)
		}
	}

	// With no key stored, a URL change writes no clear event.
	if err := r.saveAI(map[string]string{"base-url": "https://other.example.com", "model": "other-model", "cost-per-day-cents": "42"}); err != nil {
		t.Fatal(err)
	}
	if n := len(r.acctEvents("addon.key_clear")); n != 1 {
		t.Errorf("%d key_clear events after a change with no key, want the 1 from before", n)
	}
}

// TestAIReviewOpenCodeSessionKeepsTheKey: the OpenCode session header setting is off until saved, turning it on
// and off again is read by ReviewSettings, and neither save deletes the stored key or writes a key_clear event.
func TestAIReviewOpenCodeSessionKeepsTheKey(t *testing.T) {
	r := aiRig(t)
	if s, err := r.l.ReviewSettings(r.ctx); err != nil || s.OpenCodeSession {
		t.Fatalf("default: %+v, %v; want off", s, err)
	}
	if _, err := r.l.AddonKeySet(r.ctx, AddonKeySetRequest{Key: "ai-review", Secret: fakeProviderKey}); err != nil {
		t.Fatal(err)
	}
	for _, on := range []string{"true", "false"} {
		if err := r.saveAI(map[string]string{"provider": "openai-compatible", "opencode-session": on}); err != nil {
			t.Fatal(err)
		}
		s, err := r.l.ReviewSettings(r.ctx)
		if err != nil || s.OpenCodeSession != (on == "true") {
			t.Fatalf("saved %s: %+v, %v", on, s, err)
		}
		if a := r.addon("ai-review"); a.KeyState != KeySet || r.secretRows() != 1 || len(r.acctEvents("addon.key_clear")) != 0 {
			t.Fatalf("saved %s: the key is %+v with %d rows and %d clear events, want it kept", on, a, r.secretRows(), len(r.acctEvents("addon.key_clear")))
		}
	}
}

// TestAIReviewClearTextToAPrivateAddress: http is saved for a literal private address that is inside the
// allowed ranges of the same request, and for loopback; it is refused for a private address outside them, for a
// public address with or without ranges, and for a private host given by name (a name is not looked up at save
// time). The messages repeat nothing typed.
func TestAIReviewClearTextToAPrivateAddress(t *testing.T) {
	r := aiRig(t)
	lan := "http://192.168.1.10:11434"
	if err := r.saveAI(map[string]string{"base-url": lan, "allowed-ranges": "192.168.1.0/24"}); err != nil {
		t.Fatalf("a private address inside the allowed range was refused: %v", err)
	}
	if err := r.saveAI(map[string]string{"base-url": "http://[::1]:11434"}); err != nil {
		t.Fatalf("loopback was refused: %v", err)
	}
	bad := map[string]map[string]string{
		"private, no ranges":        {"base-url": lan},
		"private, other range":      {"base-url": lan, "allowed-ranges": "10.0.0.0/8"},
		"public, with a range":      {"base-url": "http://8.8.8.8:80", "allowed-ranges": "192.168.0.0/16"},
		"public, no range":          {"base-url": "http://8.8.8.8"},
		"link-local, wide range":    {"base-url": "http://169.254.169.254", "allowed-ranges": "192.168.0.0/16"},
		"private name, with range":  {"base-url": "http://TYPED.lan:11434", "allowed-ranges": "192.168.0.0/16"},
		"private, bad ranges field": {"base-url": lan, "allowed-ranges": "8.8.8.0/24"},
	}
	for name, over := range bad {
		err := r.saveAI(over)
		wantKind(t, err, KindInvalid, name)
		if strings.Contains(err.Error(), "TYPED") || strings.Contains(err.Error(), "192.168.1.10") || strings.Contains(err.Error(), "8.8.8.") {
			t.Errorf("%s: the message repeats typed text: %v", name, err)
		}
	}
}

// TestProjectNamePatternMatchesCore holds the copy of the project-name pattern in internal/addons to core's
// own rule, so the two cannot drift: a name addons accepts is a name core accepts, and the other way round.
func TestProjectNamePatternMatchesCore(t *testing.T) {
	set := addons.Setting{Key: "p", Label: "P", Kind: addons.SettingProjects}
	for _, name := range []string{
		"a", "a-b", "abc123", "1", "a--b", "-a", "a-", "A", "a_b", "a b", "", strings.Repeat("a", 64), strings.Repeat("a", 65),
		"ünï", "a.b", "a/b",
	} {
		_, err := set.Check(name)
		accepted := err == nil && name != "" // "" is the empty set in addons, and no name in core
		if accepted != ValidProjectName(name) {
			t.Errorf("name %q: addons accepts it = %v, core.ValidProjectName = %v", name, accepted, ValidProjectName(name))
		}
	}
}
