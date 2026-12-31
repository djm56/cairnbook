package core

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/addons"
	"github.com/djm56/cairnbook/internal/store"
)

// The paused-job calls (PLAN M6.8 item 2 cut c), on the real core and store with the test add-ons of
// addons_test.go. The refusal of every caller but an admin's password session is in
// TestAPIKeyIsRefusedOnEveryAdminAndOwnAccountAction.

// pauseJob writes a paused job row for key as the scheduler would: a claim, then a finish that pauses it
// with the given failure text.
func (r *addonRig) pauseJob(key, lastError string) {
	r.t.Helper()
	now := r.clk.now()
	r.tx(func(q store.Querier) error {
		claim, ok, err := store.ClaimJob(context.Background(), q, key, "test-owner", now, now, now.Add(time.Hour))
		if err != nil || !ok {
			r.t.Fatalf("claim: ok=%v err=%v", ok, err)
		}
		return store.FinishJob(context.Background(), q, key, claim.RunID, "test-owner", now, store.JobOutcome{
			Result: store.JobError, Error: lastError, NextRunAt: now.Add(time.Hour), Failures: 5, Paused: true,
		})
	})
}

// job reads the jobs row of key.
func (r *addonRig) job(key string) store.JobRow {
	r.t.Helper()
	j, err := store.GetJob(context.Background(), r.st, key)
	if err != nil {
		r.t.Fatal(err)
	}
	return j
}

// TestAddonJobsPausedListsOnlyPausedJobsAndMasksTheError: the list holds the paused jobs of registered
// add-ons with their facts, leaves out an unpaused job and a row no add-on owns, and shows the stored
// error with anything the secret patterns find masked, even when the stored text was not.
func TestAddonJobsPausedListsOnlyPausedJobsAndMasksTheError(t *testing.T) {
	r := newAddonRig(t, false)
	got, err := r.l.AddonJobsPaused(r.ctx)
	if err != nil || len(got) != 0 {
		t.Fatalf("with no job row: %v, %v; want an empty list", got, err)
	}
	token := "gh" + "p_" + strings.Repeat("a", 36) // built from pieces: no whole credential is in the source
	r.pauseJob("demo-addon", "provider said no for "+token)
	// A paused row for a key no build registers is ignored.
	r.pauseJob("ghost", "")
	got, err = r.l.AddonJobsPaused(r.ctx)
	if err != nil || len(got) != 1 {
		t.Fatalf("list = %+v, %v; want the one registered paused job", got, err)
	}
	p := got[0]
	if p.AddonKey != "demo-addon" || p.AddonName != "Demo add-on" || p.Job != "nightly" || p.Failures != 5 || !p.PausedAt.Equal(r.clk.now()) {
		t.Errorf("paused job = %+v", p)
	}
	if strings.Contains(p.LastError, token) || p.LastError != "provider said no for <redacted: github-token>" {
		t.Errorf("last error = %q, want the token masked", p.LastError)
	}
}

// TestAddonJobResumeClearsThePauseAndWritesOneEvent: a resume un-pauses the job, zeroes its failures, sets the
// next run one interval from now, keeps the last error, and writes one event that names the add-on and
// the job only. A second resume is refused and writes nothing.
func TestAddonJobResumeClearsThePauseAndWritesOneEvent(t *testing.T) {
	r := newAddonRig(t, false)
	r.pauseJob("demo-addon", "boom")
	r.clk.advance(5 * time.Minute)
	if err := r.l.AddonJobResume(r.ctx, AddonJobResumeRequest{Key: "demo-addon", RemoteAddr: "192.0.2.9"}); err != nil {
		t.Fatal(err)
	}
	j := r.job("demo-addon")
	if j.Paused || j.PausedAt != nil || j.Failures != 0 || j.LastError != "boom" {
		t.Errorf("job after resume = %+v, want unpaused, no failures and the last error kept", j)
	}
	if want := r.clk.now().Add(addons.DefaultEvery); !j.NextRunAt.Equal(want) {
		t.Errorf("next run = %v, want one interval from now (%v)", j.NextRunAt, want)
	}
	ev := r.oneEvent("addon.job_resume")
	if ev.ActorKind != "user" || ev.ActorUser.Int64 != r.admin || ev.ViaKey.Valid || ev.Detail != `{"addon":"demo-addon","job":"nightly"}` {
		t.Errorf("event = %+v, want the admin, the add-on and the job only", ev)
	}
	if got, _ := r.l.AddonJobsPaused(r.ctx); len(got) != 0 {
		t.Errorf("the job is still listed as paused: %+v", got)
	}
	wantKind(t, r.l.AddonJobResume(r.ctx, AddonJobResumeRequest{Key: "demo-addon"}), KindRefused, "resuming a job that is not paused")
	if n := len(r.acctEvents("addon.job_resume")); n != 1 {
		t.Errorf("%d events after a refused resume, want still 1", n)
	}
}

// TestAddonJobResumeReadsTheSavedSchedule: the next run after a resume is Job.NextAt over the schedule the job
// reports now, not the declared interval: a daily schedule gives the next time of day, an every-hours one gives
// that many hours, and a schedule read after the pause is the one used.
func TestAddonJobResumeReadsTheSavedSchedule(t *testing.T) {
	r := newAddonRig(t, false)
	var every time.Duration
	var daily *addons.DailyAt
	sched := func(context.Context) (time.Duration, *addons.DailyAt, error) { return every, daily, nil }
	if err := r.l.addons.BindJob("demo-addon", func(context.Context) error { return nil }, sched); err != nil {
		t.Fatal(err)
	}
	// resume pauses the job (the clock moves on first, so the claim finds it due) and resumes it, and returns
	// the row and the moment of the resume.
	resume := func(why string) (store.JobRow, time.Time) {
		t.Helper()
		r.clk.advance(48 * time.Hour)
		r.pauseJob("demo-addon", "boom")
		if err := r.l.AddonJobResume(r.ctx, AddonJobResumeRequest{Key: "demo-addon"}); err != nil {
			t.Fatalf("%s: %v", why, err)
		}
		return r.job("demo-addon"), r.clk.now()
	}

	every, daily = 6*time.Hour, nil
	if j, now := resume("every 6 hours"); !j.NextRunAt.Equal(now.Add(6 * time.Hour)) {
		t.Errorf("every-hours: next run = %v, want %v", j.NextRunAt, now.Add(6*time.Hour))
	}
	every, daily = 0, &addons.DailyAt{Minute: 4 * 60, Zone: time.UTC}
	if j, now := resume("daily"); !j.NextRunAt.Equal(daily.Next(now)) {
		t.Errorf("daily: next run = %v, want %v", j.NextRunAt, daily.Next(now))
	}
}

// TestAddonJobResumeRefusals: a key of the wrong form is invalid, a key no add-on has is not_found, an add-on
// with no job is refused, and so is any resume while CAIRNBOOK_ADDONS=off. None writes an event.
func TestAddonJobResumeRefusals(t *testing.T) {
	r := newAddonRig(t, false)
	r.pauseJob("demo-addon", "boom")
	wantKind(t, r.l.AddonJobResume(r.ctx, AddonJobResumeRequest{Key: "Bad Key"}), KindInvalid, "a key of the wrong form")
	wantKind(t, r.l.AddonJobResume(r.ctx, AddonJobResumeRequest{Key: "no-such-addon"}), KindNotFound, "an add-on not built in")
	wantKind(t, r.l.AddonJobResume(r.ctx, AddonJobResumeRequest{Key: "plain"}), KindRefused, "an add-on with no job")

	r.l.SetAddons(r.l.addons, true)
	wantKind(t, r.l.AddonJobResume(r.ctx, AddonJobResumeRequest{Key: "demo-addon"}), KindRefused, "a resume while add-ons are forced off")
	if !r.job("demo-addon").Paused {
		t.Error("a refused resume changed the job")
	}
	if n := len(r.acctEvents("addon.job_resume")); n != 0 {
		t.Errorf("%d events after refused resumes, want none", n)
	}
}
