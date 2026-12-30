package core

import (
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/addons"
)

// The two doors the AI review's run reads the add-on through (review_run.go): its settings, and its provider key.

// TestReviewSettingsReadsDefaultsAndSavedValues: before anything is saved the run reads the defaults of the
// schema; after an admin saves a form it reads those values, as numbers and as a sorted project list; and the
// schedule is the Run every setting, in hours.
func TestReviewSettingsReadsDefaultsAndSavedValues(t *testing.T) {
	r := aiRig(t)
	got, err := r.l.ReviewSettings(r.ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := ReviewSettings{
		Provider: addons.ProviderAnthropic, BaseURL: "https://api.anthropic.com", EveryHours: 24, LearningsPerRun: 50,
		ProposalsPerRun: 3, TokensPerRun: 200000, CostDayCents: 100, CostMonthCents: 1000,
	}
	if got.Provider != want.Provider || got.BaseURL != want.BaseURL || got.Model != "" || got.EveryHours != 24 || len(got.Projects) != 0 ||
		got.LearningsPerRun != 50 || got.ProposalsPerRun != 3 || got.TokensPerRun != 200000 || got.CostDayCents != 100 ||
		got.CostMonthCents != 1000 || got.AllowedRanges != "" {
		t.Errorf("default settings = %+v, want %+v", got, want)
	}

	seedAIProject(t, r.st, "alpha")
	seedAIProject(t, r.st, "beta")
	err = r.l.AddonSettingsSet(r.ctx, AddonSettingsRequest{Key: addons.AIReviewKey, Values: aiValues(map[string]string{
		"projects": "beta,alpha", "every-hours": "6", "model": "a-model", "learnings-per-run": "7", "proposals-per-run": "0",
		"tokens-per-run": "5000", "cost-per-day-cents": "9", "cost-per-month-cents": "90", "provider": "openai-compatible",
		"base-url": "http://127.0.0.1:11434/v1", "allowed-ranges": "10.0.0.0/8",
	})})
	if err != nil {
		t.Fatal(err)
	}
	got, err = r.l.ReviewSettings(r.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.Provider != addons.ProviderOpenAICompatible || got.BaseURL != "http://127.0.0.1:11434/v1" || got.Model != "a-model" ||
		got.EveryHours != 6 || len(got.Projects) != 2 || got.Projects[0] != "alpha" || got.Projects[1] != "beta" ||
		got.LearningsPerRun != 7 || got.ProposalsPerRun != 0 || got.TokensPerRun != 5000 || got.CostDayCents != 9 ||
		got.CostMonthCents != 90 || got.AllowedRanges != "10.0.0.0/8" {
		t.Errorf("saved settings = %+v", got)
	}
	if every, err := r.l.ReviewEvery(r.ctx); err != nil || every != 6*time.Hour {
		t.Errorf("ReviewEvery = %v, %v; want 6h", every, err)
	}
}

// TestReviewSettingsNeedsTheAddonToBeBuilt: a Local with no AI review registered answers not_found, so a build
// without the add-on has no run to configure.
func TestReviewSettingsNeedsTheAddonToBeBuilt(t *testing.T) {
	r := newAddonRig(t, false) // the demo registry
	if _, err := r.l.ReviewSettings(r.ctx); KindOf(err) != KindNotFound {
		t.Errorf("error = %v, want not_found", err)
	}
}

// TestReviewProviderKeyIsTheOneDoor: none stored gives no key and no error; the key an admin stored comes back
// as it was; after a clear there is none again; and a key sealed under another encryption key (a restore onto
// another host) is reported as none, not as an error.
func TestReviewProviderKeyIsTheOneDoor(t *testing.T) {
	r := aiRig(t)
	if key, ok, err := r.l.ReviewProviderKey(r.ctx); key != "" || ok || err != nil {
		t.Fatalf("with none stored: %q, %v, %v; want empty, false, nil", key, ok, err)
	}
	if _, err := r.l.AddonKeySet(r.ctx, AddonKeySetRequest{Key: addons.AIReviewKey, Secret: fakeProviderKey, RemoteAddr: "192.0.2.4"}); err != nil {
		t.Fatal(err)
	}
	if key, ok, err := r.l.ReviewProviderKey(r.ctx); key != fakeProviderKey || !ok || err != nil {
		t.Errorf("with one stored: %v, %v; want the key, true, nil", ok, err)
	}
	r.l.SetSecretBox(boxWith(t, 2))
	if key, ok, err := r.l.ReviewProviderKey(r.ctx); key != "" || ok || err != nil {
		t.Errorf("with the wrong encryption key: %q, %v, %v; want empty, false, nil", key, ok, err)
	}
	r.l.SetSecretBox(boxWith(t, 1))
	if err := r.l.AddonKeyClear(r.ctx, AddonKeyClearRequest{Key: addons.AIReviewKey, RemoteAddr: "192.0.2.4"}); err != nil {
		t.Fatal(err)
	}
	if key, ok, err := r.l.ReviewProviderKey(r.ctx); key != "" || ok || err != nil {
		t.Errorf("after a clear: %q, %v, %v; want empty, false, nil", key, ok, err)
	}
}
