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
		"tokens-per-run": "10000", "cost-per-day-cents": "9", "cost-per-month-cents": "90", "provider": "openai-compatible",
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
		got.LearningsPerRun != 7 || got.ProposalsPerRun != 0 || got.TokensPerRun != 10000 || got.CostDayCents != 9 ||
		got.CostMonthCents != 90 || got.AllowedRanges != "10.0.0.0/8" {
		t.Errorf("saved settings = %+v", got)
	}
	if every, daily, err := r.l.ReviewSchedule(r.ctx); err != nil || daily != nil || every != 6*time.Hour {
		t.Errorf("ReviewSchedule = %v, %v, %v; want 6h and no daily time", every, daily, err)
	}
	if got.Every != 6*time.Hour || got.Daily != nil || got.BackoffBase() != 6*time.Hour {
		t.Errorf("settings schedule = %v, %v, base %v; want every 6h", got.Every, got.Daily, got.BackoffBase())
	}
}

// TestReviewScheduleReadsADailySchedule: with the schedule saved as daily, ReviewSettings and ReviewSchedule
// give the daily time in its zone and no interval, the back-off counts in 24 hours (a daily job has no interval
// of its own), and a change back to every-hours is seen at once. A learning that fails once on a daily schedule
// is held back for 48 hours, not for twice a stored every-hours value.
func TestReviewScheduleReadsADailySchedule(t *testing.T) {
	r := aiRig(t)
	save := func(over map[string]string) {
		t.Helper()
		if err := r.l.AddonSettingsSet(r.ctx, AddonSettingsRequest{Key: addons.AIReviewKey, Values: aiValues(over)}); err != nil {
			t.Fatal(err)
		}
	}
	save(map[string]string{"schedule": "daily", "daily-time": "04:15", "time-zone": "Etc/GMT+3", "every-hours": "6"})
	every, daily, err := r.l.ReviewSchedule(r.ctx)
	if err != nil || every != 0 || daily == nil || daily.Minute != 255 || daily.Zone.String() != "Etc/GMT+3" {
		t.Fatalf("daily ReviewSchedule = %v, %+v, %v", every, daily, err)
	}
	s, err := r.l.ReviewSettings(r.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if s.Daily == nil || s.EveryHours != 6 || s.BackoffBase() != 24*time.Hour {
		t.Errorf("daily settings: Daily %v, EveryHours %d, base %v; want a daily time, 6 and a base of 24h", s.Daily, s.EveryHours, s.BackoffBase())
	}
	if got := reviewBackoff(1, s.BackoffBase()); got != 48*time.Hour {
		t.Errorf("first back-off on a daily schedule = %v, want 48h", got)
	}
	if got := reviewBackoff(2, s.BackoffBase()); got != 96*time.Hour {
		t.Errorf("second back-off on a daily schedule = %v, want 96h", got)
	}
	save(map[string]string{"schedule": "every-hours", "every-hours": "6"})
	if every, daily, err := r.l.ReviewSchedule(r.ctx); err != nil || daily != nil || every != 6*time.Hour {
		t.Errorf("after a change back, ReviewSchedule = %v, %v, %v; want 6h", every, daily, err)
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
