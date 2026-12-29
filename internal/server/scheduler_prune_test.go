package server

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/auth"
	"github.com/djm56/cairnbook/internal/store"
)

// The scheduler's cut c: the secret patterns in a failed run's stored text, and the prune of old run rows.

// TestSchedulerMasksSecretPatternsInTheStoredErrorText: besides a Cairnbook key and a Bearer token, anything the
// secret patterns find is masked in the text stored for a failed run (on the job row and the run row alike),
// and the text around it is kept. Every credential is built from pieces, so none is whole in this source.
func TestSchedulerMasksSecretPatternsInTheStoredErrorText(t *testing.T) {
	provider := "sk-" + "ant-" + "api03-" + strings.Repeat("a", 30)
	github := "gh" + "p_" + strings.Repeat("b", 36)
	aws := "AKI" + "A" + "ABCDEFGHIJKLMNOP"
	pem := "-----BEGIN " + "RSA PRIVATE" + " KEY-----"
	key := auth.KeyPrefix + "abcdefghijklmnopqrstuvwxyz0123456789"
	for name, c := range map[string]struct {
		text, secret, want string
	}{
		"a provider key":      {"call failed with " + provider + " in the header", provider, "<redacted: anthropic-api-key>"},
		"a GitHub token":      {"clone failed: " + github, github, "<redacted: github-token>"},
		"an AWS key id":       {"denied for " + aws, aws, "<redacted: aws-access-key-id>"},
		"a private key block": {"parse error near " + pem, pem, "<redacted: private-key>"},
		"a Cairnbook key":     {"unauthorized: " + key, key, "<redacted>"},
		"a Bearer token":      {"sent Authorization: Bearer abc.def.ghi", "abc.def.ghi", "Bearer <redacted>"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newSchedRig(t)
			r.job.run = func(ctx context.Context, n int) error { return errors.New(c.text) }
			s := r.scheduler("a", nil)
			r.setAddon(true)
			runDue(s)
			r.clock.Advance(time.Hour)
			runDue(s)
			got := r.jobRow().LastError
			if strings.Contains(got, c.secret) || !strings.Contains(got, c.want) || got == "" {
				t.Fatalf("stored error text = %q, want the secret gone and %q in its place", got, c.want)
			}
			if runs := r.runs(); len(runs) != 1 || runs[0].Error != got {
				t.Errorf("the run row's error differs from the job's: %+v", runs)
			}
			if strings.Contains(r.log.String(), c.secret) {
				t.Error("the log line of the failed run holds the secret")
			}
		})
	}
}

// TestSchedulerMasksASecretThatTheClipWouldHaveCut: the text is masked before it is cut to maxJobError, so a
// credential that straddles the cut is replaced whole and no half of it is stored.
func TestSchedulerMasksASecretThatTheClipWouldHaveCut(t *testing.T) {
	github := "gh" + "p_" + strings.Repeat("c", 36)
	// A space before the token: the pattern needs a word boundary. The token starts 19 bytes before the cut.
	text := strings.Repeat("x", maxJobError-20) + " " + github
	got := clipError(redactJobError(text))
	if strings.Contains(got, "ghp_") || strings.Contains(got, strings.Repeat("c", 8)) {
		t.Errorf("a part of the credential survived the clip: %q", got[len(got)-40:])
	}
	if !strings.Contains(got, "<redacted: ") {
		t.Errorf("the mask is missing near the end of %q", got[len(got)-40:])
	}
	// Cutting first would have left the first ten characters of the token ("ghp_cccccc") in the text.
	if cut := clipError(text); !strings.Contains(cut, "ghp_") {
		t.Error("the fixture does not put the start of the token before the cut")
	}
}

// pruneRunCount counts the run rows of the fake job.
func (r *schedRig) pruneRunCount() int {
	r.t.Helper()
	return len(r.runs())
}

// TestSchedulerPrunesOldRunsFromTheTick: with KeepRuns 3, a job that has run six times is cut to its newest
// three by a tick, once; the job's row is kept; and the next prune waits an hour. A run older than KeepFor is
// pruned whatever its rank.
func TestSchedulerPrunesOldRunsFromTheTick(t *testing.T) {
	r := newSchedRig(t)
	s := r.scheduler("a", func(c *SchedulerConfig) { c.KeepRuns = 3 })
	r.setAddon(true)
	// The first tick makes the job row and prunes an empty table.
	runDue(s)
	for i := 0; i < 6; i++ {
		r.clock.Advance(time.Hour + time.Minute)
		runDue(s)
	}
	r.wantCalls(6, "six hourly runs")
	// Each tick prunes before it starts its run, so the last run is not yet counted: a further prune, an hour
	// on, must leave the newest three.
	r.clock.Advance(pruneEvery)
	s.pruneRuns(context.Background())
	runs := r.runs()
	if len(runs) != 3 {
		t.Fatalf("%d runs after the prune, want the newest 3", len(runs))
	}
	if _, err := store.GetJob(context.Background(), r.st, "fake"); err != nil {
		t.Fatalf("the job row is gone: %v", err)
	}
	for i := 1; i < len(runs); i++ {
		if runs[i].ID >= runs[i-1].ID {
			t.Errorf("runs are not newest first: %+v", runs)
		}
	}

	// The hour gate: a scheduler prunes at its first tick, not again inside the hour, and again after it.
	s2 := r.scheduler("b", func(c *SchedulerConfig) { c.KeepRuns = 1 })
	s2.pruneRuns(context.Background())
	if n := r.pruneRunCount(); n != 1 {
		t.Fatalf("a new scheduler's first prune left %d runs, want 1", n)
	}
	first := s2.lastPrune
	r.clock.Advance(59 * time.Minute)
	s2.pruneRuns(context.Background())
	if !s2.lastPrune.Equal(first) {
		t.Error("a prune ran inside the hour")
	}
	r.clock.Advance(time.Minute)
	s2.pruneRuns(context.Background())
	if !s2.lastPrune.Equal(r.clock.Now()) {
		t.Error("no prune ran an hour after the last")
	}
}

// TestSchedulerPrunesByAgeAndSparesARunningRun: a finished run older than KeepFor goes although it is among
// the newest, and a run still running is kept however old.
func TestSchedulerPrunesByAgeAndSparesARunningRun(t *testing.T) {
	r := newSchedRig(t)
	s := r.scheduler("a", func(c *SchedulerConfig) { c.KeepFor = 24 * time.Hour })
	ctx := context.Background()
	err := r.st.WithTx(ctx, func(q store.Querier) error {
		now := r.clock.Now()
		c, ok, err := store.ClaimJob(ctx, q, "fake", "a", now, now, now.Add(time.Hour))
		if err != nil || !ok {
			t.Fatalf("claim: ok=%v err=%v", ok, err)
		}
		return store.FinishJob(ctx, q, "fake", c.RunID, "a", now, store.JobOutcome{Result: store.JobOK, NextRunAt: now})
	})
	if err != nil {
		t.Fatal(err)
	}
	if n := r.pruneRunCount(); n != 1 {
		t.Fatalf("%d runs before, want 1", n)
	}
	r.clock.Advance(48 * time.Hour)
	// A running run, started now at the advanced time, and then a prune 25 hours on: the old finished run is
	// past KeepFor, the running one is not touched although it is past it too.
	err = r.st.WithTx(ctx, func(q store.Querier) error {
		now := r.clock.Now()
		_, ok, err := store.ClaimJob(ctx, q, "fake", "a", now, now, now.Add(100*time.Hour))
		if !ok {
			t.Fatal("not claimed")
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	r.clock.Advance(25 * time.Hour)
	s.pruneRuns(ctx)
	runs := r.runs()
	if len(runs) != 1 || runs[0].Result != store.JobRunning {
		t.Fatalf("runs after the prune = %+v, want only the running one", runs)
	}
}
