package addons

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"testing"
	"time"
)

// TestNextAtReadsTheScheduleFirst: a job with a Schedule that gives an interval or a daily time is due on it;
// one that gives 0, a negative or an error, and one with no Schedule, fall back to the declaration (Daily, else
// Every, else DefaultEvery), so an unreadable setting cannot stop the scheduler. The one NextAt serves both
// models of the schedule.
func TestNextAtReadsTheScheduleFirst(t *testing.T) {
	ctx := context.Background()
	from := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	daily := &DailyAt{Minute: 3 * 60, Zone: time.UTC}
	at := func(d time.Duration, daily *DailyAt, err error) ScheduleFunc {
		return func(context.Context) (time.Duration, *DailyAt, error) { return d, daily, err }
	}
	for _, c := range []struct {
		name string
		job  Job
		want time.Time
	}{
		{"no schedule, no every", Job{}, from.Add(DefaultEvery)},
		{"no schedule, every", Job{Every: 90 * time.Minute}, from.Add(90 * time.Minute)},
		{"an interval schedule", Job{Every: time.Hour, Schedule: at(6*time.Hour, nil, nil)}, from.Add(6 * time.Hour)},
		{"a daily schedule", Job{Every: time.Hour, Schedule: at(0, daily, nil)}, time.Date(2026, 12, 31, 3, 0, 0, 0, time.UTC)},
		{"a daily schedule over a declared interval", Job{Schedule: at(5*time.Hour, daily, nil)}, time.Date(2026, 12, 31, 3, 0, 0, 0, time.UTC)},
		{"a schedule of zero", Job{Every: time.Hour, Schedule: at(0, nil, nil)}, from.Add(time.Hour)},
		{"a negative schedule", Job{Schedule: at(-time.Hour, nil, nil)}, from.Add(DefaultEvery)},
		{"a schedule that fails", Job{Every: 2 * time.Hour, Schedule: at(time.Hour, nil, errors.New("no"))}, from.Add(2 * time.Hour)},
		{"a schedule that fails, a declared daily", Job{Daily: daily, Schedule: at(time.Hour, nil, errors.New("no"))}, time.Date(2026, 12, 31, 3, 0, 0, 0, time.UTC)},
	} {
		if got := c.job.NextAt(ctx, from); !got.Equal(c.want) {
			t.Errorf("%s: NextAt = %v, want %v", c.name, got, c.want)
		}
	}
}

// TestCadenceNowSaysWhereTheScheduleCameFrom: the stored flag is true only when Schedule gave a value (an
// interval above 0 or a daily time); a nil Schedule, an error and (0, nil, nil) give the declaration with stored
// false. Unread is true only when Schedule returned an error: a job with no Schedule is declared, and a Schedule
// that gives no value without an error (0, nil, nil) leaves the declaration in force, neither stored nor unread (the
// Job.Schedule contract). Next of the cadence is the due time NextAt returns.
func TestCadenceNowSaysWhereTheScheduleCameFrom(t *testing.T) {
	ctx := context.Background()
	from := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	daily := &DailyAt{Minute: 3 * 60, Zone: time.UTC}
	at := func(d time.Duration, daily *DailyAt, err error) ScheduleFunc {
		return func(context.Context) (time.Duration, *DailyAt, error) { return d, daily, err }
	}
	for _, c := range []struct {
		name   string
		job    Job
		want   time.Time
		stored bool
		unread bool
	}{
		{"Schedule nil", Job{Every: 2 * time.Hour}, from.Add(2 * time.Hour), false, false},
		{"an error", Job{Every: 2 * time.Hour, Schedule: at(720*time.Hour, nil, errors.New("no"))}, from.Add(2 * time.Hour), false, true},
		{"no value", Job{Every: 2 * time.Hour, Schedule: at(0, nil, nil)}, from.Add(2 * time.Hour), false, false},
		{"a negative interval", Job{Every: 2 * time.Hour, Schedule: at(-time.Hour, nil, nil)}, from.Add(2 * time.Hour), false, false},
		{"no value, a declared daily", Job{Daily: daily, Schedule: at(0, nil, nil)}, time.Date(2026, 12, 31, 3, 0, 0, 0, time.UTC), false, false},
		{"an error with a value", Job{Every: 2 * time.Hour, Schedule: at(time.Hour, daily, errors.New("no"))}, from.Add(2 * time.Hour), false, true},
		{"an interval", Job{Every: 2 * time.Hour, Schedule: at(720*time.Hour, nil, nil)}, from.Add(720 * time.Hour), true, false},
		{"a daily time", Job{Every: 2 * time.Hour, Schedule: at(0, daily, nil)}, time.Date(2026, 12, 31, 3, 0, 0, 0, time.UTC), true, false},
	} {
		if got := c.job.NextAt(ctx, from); !got.Equal(c.want) {
			t.Errorf("%s: NextAt = %v, want %v", c.name, got, c.want)
		}
		cad := c.job.CadenceNow(ctx)
		if cad.Stored != c.stored || cad.Unread != c.unread || !cad.Next(from).Equal(c.want) {
			t.Errorf("%s: CadenceNow = %+v (next %v), want stored %v, unread %v, next %v", c.name, cad, cad.Next(from), c.stored, c.unread, c.want)
		}
	}
}

// TestBindJobGivesADeclaredJobItsRun: BindJob sets Run and Schedule on the job an add-on declares, on a copy, so
// a job already handed out is not changed; it refuses an unregistered key, an add-on with no job, a nil run and
// a nil registry.
func TestBindJobGivesADeclaredJobItsRun(t *testing.T) {
	reg := Builtin()
	before, _ := reg.Get(AIReviewKey)
	run := func(context.Context) error { return nil }
	sched := func(context.Context) (time.Duration, *DailyAt, error) { return 3 * time.Hour, nil, nil }
	if err := reg.BindJob(AIReviewKey, run, sched); err != nil {
		t.Fatal(err)
	}
	after, _ := reg.Get(AIReviewKey)
	if after.Job == nil || after.Job.Run == nil || after.Job.Schedule == nil || after.Job.Name != before.Job.Name {
		t.Fatalf("job after binding = %+v, want the declared job with its Run and Schedule", after.Job)
	}
	if before.Job.Run != nil {
		t.Error("the Job a caller held before the binding was changed under it")
	}
	from := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	if got := after.Job.NextAt(context.Background(), from); !got.Equal(from.Add(3 * time.Hour)) {
		t.Errorf("NextAt after binding = %v, want 3h after %v", got, from)
	}

	plain := NewRegistry()
	if err := plain.Register(Addon{Key: "plain", Name: "Plain", Description: "No job."}); err != nil {
		t.Fatal(err)
	}
	for name, err := range map[string]error{
		"an unregistered key":   reg.BindJob("nope", run, nil),
		"an add-on with no job": plain.BindJob("plain", run, nil),
		"a nil run":             reg.BindJob(AIReviewKey, nil, nil),
		"a nil registry":        (*Registry)(nil).BindJob(AIReviewKey, run, nil),
	} {
		if err == nil {
			t.Errorf("BindJob accepted %s", name)
		}
	}
}

// TestReportCollectsADetailObject: a job's report is kept as a JSON object, a later report replaces an earlier
// one, a value that cannot be stored drops the report and leaves the earlier one, and with no Reporter in the
// context Report does nothing.
func TestReportCollectsADetailObject(t *testing.T) {
	ctx, rep := WithReporter(context.Background())
	if got := rep.Detail(); got != "{}" {
		t.Errorf("detail before any report = %q, want {}", got)
	}
	m := map[string]any{"calls": 2, "stopped": "token_limit"}
	Report(ctx, m)
	m["calls"] = 99 // the job changes its map afterwards: the report is a copy
	if got := rep.Detail(); got != `{"calls":2,"stopped":"token_limit"}` {
		t.Errorf("detail = %q", got)
	}
	Report(ctx, map[string]any{"bad": make(chan int)})
	if got := rep.Detail(); !strings.Contains(got, `"calls":2`) {
		t.Errorf("a report that cannot be stored replaced the earlier one: %q", got)
	}
	Report(ctx, map[string]any{"calls": 3})
	if got := rep.Detail(); got != `{"calls":3}` {
		t.Errorf("detail after a second report = %q, want it replaced", got)
	}
	Report(context.Background(), map[string]any{"x": 1}) // no Reporter: a no-op, and no panic
}

// TestIsLocalServer: localhost and loopback are local, a literal private address is local only inside an
// allowed range, and a name other than localhost, a public address, an https address of the public internet and
// a URL that is not one are not.
func TestIsLocalServer(t *testing.T) {
	allow := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	for _, c := range []struct {
		url  string
		want bool
	}{
		{"http://localhost:11434", true}, {"http://127.0.0.1:8080/v1", true}, {"http://[::1]:8080", true},
		{"http://10.1.2.3:8080", true}, {"https://10.1.2.3/v1", true},
		{"http://192.168.1.5:8080", false}, // private, but not in the allowed range
		{"https://api.anthropic.com", false}, {"https://ollama.lan", false}, {"http://8.8.8.8", false},
		{"", false}, {"not a url", false}, {"http://", false},
	} {
		if got := IsLocalServer(c.url, allow); got != c.want {
			t.Errorf("IsLocalServer(%q) = %v, want %v", c.url, got, c.want)
		}
	}
	if IsLocalServer("http://10.1.2.3", nil) {
		t.Error("a private address with no allowed range was taken for a local server")
	}
}
