package core

import (
	"context"
	"time"

	"github.com/djm56/cairnbook/internal/secrets"
	"github.com/djm56/cairnbook/internal/store"
)

// Paused add-on jobs (PLAN M6.8 item 2 cut c, DESIGN §10.3). The scheduler (internal/server) pauses a job
// after repeated failures and never starts it again by itself; these two admin calls let an admin see
// which jobs are paused and resume one. Both follow item 81 as the add-on calls do: a key of any scope is
// session_required and a password session that is not an admin's is admin_only, before every other check.

// addonJobResumeAction is the audit action of AddonJobResume. Its detail names the add-on and the job and
// holds nothing else (no error text, no setting).
const addonJobResumeAction = "addon.job_resume"

// PausedJob is one paused job as the dashboard notice shows it. AddonKey and AddonName identify the add-on
// and Job its job (the fixed names its registration declares). PausedAt is when the scheduler paused it and
// Failures how many runs in a row failed. LastError is the text of the failure that last ended a run: the
// scheduler stored it redacted and cut short, and it is masked with the secret patterns again here, so an
// older row written under a narrower rule shows no credential either. It may be empty.
type PausedJob struct {
	AddonKey  string
	AddonName string
	Job       string
	PausedAt  time.Time
	Failures  int
	LastError string
}

// AddonJobResumeRequest resumes the paused job of the add-on Key. RemoteAddr is the client address the
// audit event records.
type AddonJobResumeRequest struct {
	Key        string
	RemoteAddr string
}

// AddonJobsPaused lists the paused jobs of the add-ons registered in this build, in key order (admin call,
// rule 13). A job row whose add-on this build does not register is left out. It reads one snapshot and
// writes nothing. Errors: session_required, admin_only.
func (l *Local) AddonJobsPaused(ctx context.Context) ([]PausedJob, error) {
	c, err := adminFor(ctx)
	if err != nil {
		return nil, err
	}
	out := []PausedJob{}
	err = l.st.WithReadTx(ctx, func(q store.Querier) error {
		if _, err := requireActor(ctx, q, c, true); err != nil {
			return err
		}
		rows, err := store.ListPausedJobs(ctx, q)
		if err != nil {
			return err
		}
		for _, r := range rows {
			a, ok := l.addons.Get(r.Key)
			if !ok || a.Job == nil || r.PausedAt == nil {
				continue
			}
			out = append(out, PausedJob{
				AddonKey: a.Key, AddonName: a.Name, Job: a.Job.Name, PausedAt: *r.PausedAt,
				Failures: r.Failures, LastError: secrets.Mask(r.LastError),
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// AddonJobResume resumes the paused job of an add-on (admin call, rule 13). It clears the pause and the
// failure count and sets the next run to Job.NextAt(now), read from the add-on's settings as they are now: the same due time a
// job gets when its add-on is first turned on. For an every-N-hours job that is one interval from now, which gives the admin time to fix what
// failed (a provider key, a setting) before the job calls out again. For a daily job it is the next time of
// day, which can be minutes away (resumed at 02:59 for 03:00, it runs a minute later): there is no minimum
// wait, so the admin fixes the cause before resuming. One account event, addon.job_resume, names the add-on and the job and nothing else.
// Errors: session_required, admin_only, invalid for a key of the wrong form, refused while CAIRNBOOK_ADDONS=off
// holds every add-on off and when the add-on has no job or its job is not paused, not_found for a key this
// build does not register.
func (l *Local) AddonJobResume(ctx context.Context, req AddonJobResumeRequest) error {
	c, err := adminFor(ctx)
	if err != nil {
		return err
	}
	// The due time is read before the transaction: a job's Schedule reads the add-on's settings, and a read
	// does not belong inside the write transaction. A key that is not valid or not registered is left for
	// addonFor to refuse, after the caller is checked. NextAt falls back on the declaration when the settings
	// cannot be read, and that is kept here: a paused job has no due time worth keeping (resume sets one), and
	// the resume is the admin's own act, so they see the date on the page and can resume again.
	var next time.Time
	if a, ok := l.addons.Get(req.Key); ok && a.Job != nil {
		next = a.Job.NextAt(ctx, l.now())
	}
	return l.st.WithTx(ctx, func(q store.Querier) error {
		now := l.now()
		if _, err := requireActor(ctx, q, c, true); err != nil {
			return err
		}
		// After the caller is read again, as in AddonSet.
		a, err := l.addonFor(req.Key)
		if err != nil {
			return err
		}
		if a.Job == nil {
			return Refused("add-on %s has no job", a.Key)
		}
		resumed, err := store.ResumeJob(ctx, q, a.Key, next)
		if err != nil {
			return err
		}
		if !resumed {
			return Refused("the job of add-on %s is not paused", a.Key)
		}
		return actorOf(c, req.RemoteAddr).emit(ctx, q, now, addonJobResumeAction, 0, 0,
			map[string]any{"addon": a.Key, "job": a.Job.Name})
	})
}
