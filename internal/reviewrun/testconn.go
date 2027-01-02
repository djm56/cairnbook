package reviewrun

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/djm56/cairnbook/internal/addons"
	"github.com/djm56/cairnbook/internal/core"
	"github.com/djm56/cairnbook/internal/outbound"
	"github.com/djm56/cairnbook/internal/review"
)

// The "Test connection" action of the AI review's card (PLAN M6.8 item 10; DESIGN §10.4). Tester makes one
// minimal call to the provider with the saved settings and the stored key, through the same client the run uses
// (review.NewCompleter over outbound.New with the allowed ranges of the settings), so the address rules are the
// run's. It asks for a reply of a few tokens, and what comes back is a class (addons.ConnectionResult), never
// text from the provider: the card's sentence is built from the class. The key goes into the client and nowhere
// else, and the one log line holds the add-on, the class and the time taken.
//
// Spend: the test call is not written to review_spend and does not count against the run's limits. It is one call
// of about twenty input tokens and a reply capped at testReplyTokens, it is held to one at a time with a
// cooldown, and a record of it would need the run's reserve and settle path, which is the run's own. It still
// goes through the outbound client and the same checks.

// The bounds of the test call.
const (
	// testReplyTokens is the reply limit of the test call: the smallest that still shows the model answers.
	testReplyTokens = 8
	// testTimeout bounds the whole test call. It is shorter than a run's call: the answer to "ok" is short. It
	// is also well under the HTTP server's 30 s write timeout (writeTimeout in its handler.go), which starts when the
	// request's headers are read and so also covers the core reads and the page render: at 30 s the "No
	// answer" result of a timeout could never be written to the admin. 15 s leaves the other half of the window
	// for those.
	testTimeout = 15 * time.Second
	// DefaultTestCooldown is the time after one test ends before the next may start.
	DefaultTestCooldown = 10 * time.Second
	// testPrompt is the user text of the test call.
	testPrompt = "Reply with the single word ok."
)

// TestCore is what the test reads from core. *core.Local is one. It is the settings and the key, and nothing
// that writes.
type TestCore interface {
	AddonActive(ctx context.Context, key string) (bool, error)
	ReviewSettings(ctx context.Context) (core.ReviewSettings, error)
	ReviewProviderKey(ctx context.Context) (string, bool, error)
}

// Tester runs the connection test of the AI review. Make one with a Core; the zero values of the other fields
// are the production behaviour, and a test sets them to fake the clock. One test runs at a time, server-wide,
// and the next may start Cooldown after the last ended: a second press in that time makes no call and says so
// (addons.ConnBusy). A Tester is safe for concurrent use.
type Tester struct {
	// Core is where the settings and the key are read.
	Core TestCore
	// Log receives one line for each test. Nil logs nothing.
	Log *slog.Logger
	// Cooldown is the time between the end of one test and the start of the next. 0 means DefaultTestCooldown.
	Cooldown time.Duration
	// NewDoer builds the outbound client from the allowed private ranges. Nil builds outbound.New with the
	// provider clients' response limit and testTimeout.
	NewDoer func(allow []netip.Prefix) (outbound.Doer, error)
	// Now is the clock. Nil means time.Now.
	Now func() time.Time

	mu      sync.Mutex
	running bool
	last    time.Time // when the last test ended, zero for none
}

var _ addons.ConnectionTester = (*Tester)(nil)

// now reads the clock.
func (t *Tester) now() time.Time {
	if t.Now != nil {
		return t.Now()
	}
	return time.Now()
}

// begin takes the one place for a test. It reports false while a test runs or while the cooldown after the last
// one has not passed.
func (t *Tester) begin() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	cool := t.Cooldown
	if cool <= 0 {
		cool = DefaultTestCooldown
	}
	if t.running || (!t.last.IsZero() && t.now().Sub(t.last) < cool) {
		return false
	}
	t.running = true
	return true
}

// finish frees the place and starts the cooldown.
func (t *Tester) finish() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.running = false
	t.last = t.now()
}

// TestConnection makes one minimal call to the provider and reports its class. It makes no call, and returns
// ConnBusy, while another test runs or the cooldown has not passed. With no key stored it makes no call
// (ConnNoKey) unless the base URL is a local server, by the rule the run uses (addons.IsLocalServer). It makes no call, and returns
// ConnOff, while the add-on is not active (CONTRACT item 94). It logs one line: the add-on, the class and the
// time taken. The place is freed by a defer, so a panic in the test (which net/http recovers for the request)
// does not leave the tester busy until the server restarts.
func (t *Tester) TestConnection(ctx context.Context) addons.ConnectionResult {
	if !t.begin() {
		res := addons.ConnectionResult{Class: addons.ConnBusy}
		t.log(res, 0)
		return res
	}
	defer t.finish()
	start := t.now()
	res := t.test(ctx)
	took := t.now().Sub(start)
	if res.OK() {
		res.Latency = took
	}
	t.log(res, took)
	return res
}

// test is TestConnection's body, after the one-at-a-time check.
func (t *Tester) test(ctx context.Context) addons.ConnectionResult {
	setup := addons.ConnectionResult{Class: addons.ConnSetup}
	// An add-on that is off makes no outbound call (CONTRACT item 94), the test included: it is asked first.
	on, err := t.Core.AddonActive(ctx, addons.AIReviewKey)
	if err != nil {
		return setup
	}
	if !on {
		return addons.ConnectionResult{Class: addons.ConnOff}
	}
	s, err := t.Core.ReviewSettings(ctx)
	if err != nil || strings.TrimSpace(s.Model) == "" {
		return setup
	}
	allow, err := addons.ParseAllowedRanges(s.AllowedRanges)
	if err != nil {
		return setup
	}
	key, stored, err := t.Core.ReviewProviderKey(ctx)
	if err != nil {
		return setup
	}
	// The run's rule: no key goes out as no auth header, which a provider on the internet answers with a 401
	// at every call, so only a local server is called without one.
	if !stored && !addons.IsLocalServer(s.BaseURL, allow) {
		return addons.ConnectionResult{Class: addons.ConnNoKey}
	}
	doer, err := t.newDoer(allow)
	if err != nil {
		return setup
	}
	// The session id is made once for this test and is the same for its one call.
	opts, err := completerOptions(s)
	if err != nil {
		return setup
	}
	c, err := review.NewCompleter(s.Provider, s.BaseURL, key, doer, opts...)
	if err != nil {
		return setup
	}
	cctx, cancel := context.WithTimeout(ctx, testTimeout)
	defer cancel()
	_, err = c.Complete(cctx, review.CompletionRequest{Model: s.Model, User: testPrompt, MaxTokens: testReplyTokens})
	res := classify(err)
	res.Model = s.Model
	return res
}

// classify turns the error of a provider call into a result. It reads the kind of the error and the numbers it
// carries (an HTTP status, a wait) and never its text. A reply cut off at the token limit, or one the model
// declined, is a good connection: the provider took the key and the model name and answered.
func classify(err error) addons.ConnectionResult {
	if err == nil {
		return addons.ConnectionResult{Class: addons.ConnOK}
	}
	var status *review.StatusError
	if errors.As(err, &status) {
		res := addons.ConnectionResult{Status: status.Status}
		switch status.Status {
		case http.StatusUnauthorized, http.StatusForbidden:
			res.Class = addons.ConnUnauthorised
		case http.StatusBadRequest, http.StatusNotFound, http.StatusUnprocessableEntity:
			res.Class = addons.ConnNotFound
			if status.MissingHeader {
				res.Class = addons.ConnMissingHeader
			}
		case http.StatusTooManyRequests, http.StatusServiceUnavailable:
			res.Class = addons.ConnRateLimited
			var wait *addons.RetryAfterError
			if errors.As(err, &wait) {
				res.RetryAfter = wait.After
			}
		default:
			res.Class = addons.ConnFailed
		}
		return res
	}
	switch {
	case errors.Is(err, review.ErrTruncated), errors.Is(err, review.ErrRefused):
		return addons.ConnectionResult{Class: addons.ConnOK}
	case errors.Is(err, outbound.ErrBlockedAddress), errors.Is(err, outbound.ErrInsecureScheme):
		return addons.ConnectionResult{Class: addons.ConnAddress}
	case errors.Is(err, review.ErrBadReply), errors.Is(err, review.ErrReplyTooLarge), errors.Is(err, outbound.ErrContentEncoding):
		return addons.ConnectionResult{Class: addons.ConnBadReply}
	}
	return addons.ConnectionResult{Class: addons.ConnNetwork}
}

// newDoer builds the outbound client for allow.
func (t *Tester) newDoer(allow []netip.Prefix) (outbound.Doer, error) {
	if t.NewDoer != nil {
		return t.NewDoer(allow)
	}
	return outbound.New(outbound.Options{AllowPrivate: allow, MaxResponseBytes: review.MaxProviderBody, Timeout: testTimeout})
}

// log writes the one line of a test: the add-on, the class and the time taken. Nothing else goes in it: not the
// key, a request or reply body, an error's text or the settings.
func (t *Tester) log(res addons.ConnectionResult, took time.Duration) {
	if t.Log == nil {
		return
	}
	t.Log.Info("AI review connection test", "addon", addons.AIReviewKey, "result", res.Class, "duration_ms", took.Milliseconds())
}
