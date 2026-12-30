package addons

import (
	"context"
	"encoding/json"
	"sync"
)

// A job reports what a run did (counts, tokens, cost) to the scheduler through its context, and the scheduler
// writes it to the detail column of the run row (migration 0016) whatever way the run ends, an error and a
// cancel included. A job that reports nothing leaves {}. The report is data and never text of a prompt, a
// reply or a key: the scheduler stores it as it is, with no redaction, so the job keeps those out (the
// Job.Run comment says so).

type reporterKey struct{}

// Reporter holds the detail a job reported for one run. The scheduler makes one for each run with
// WithReporter and reads it with Detail after the job returns.
type Reporter struct {
	mu     sync.Mutex
	detail map[string]any
}

// WithReporter returns ctx carrying a new Reporter, and the Reporter.
func WithReporter(ctx context.Context) (context.Context, *Reporter) {
	r := &Reporter{}
	return context.WithValue(ctx, reporterKey{}, r), r
}

// Report replaces the detail of the current run with detail, a flat or nested set of counts, flags and
// fixed words. A later call replaces an earlier one, so a job may report as it goes and report again at the
// end. It does nothing when ctx carries no Reporter (a job run by a test, outside the scheduler), and
// it is safe to call from several goroutines. detail is copied: the job may change its map afterwards.
func Report(ctx context.Context, detail map[string]any) {
	r, _ := ctx.Value(reporterKey{}).(*Reporter)
	if r == nil {
		return
	}
	// The copy goes through JSON, so a value that cannot be stored is dropped here and not at the end of the
	// run, where the table would refuse it and the run would repeat.
	text, err := json.Marshal(detail)
	if err != nil {
		return
	}
	var copied map[string]any
	if json.Unmarshal(text, &copied) != nil {
		return
	}
	r.mu.Lock()
	r.detail = copied
	r.mu.Unlock()
}

// Detail returns the reported detail as a JSON object, "{}" when the job reported none.
func (r *Reporter) Detail() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.detail == nil {
		return "{}"
	}
	text, err := json.Marshal(r.detail)
	if err != nil || len(text) == 0 || text[0] != '{' {
		return "{}"
	}
	return string(text)
}
