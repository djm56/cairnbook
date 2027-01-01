package reviewrun

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/addons"
	"github.com/djm56/cairnbook/internal/core"
)

// The connection test of the AI review (PLAN M6.8 item 10) over a fake provider on a loopback server, which the
// outbound client may call over http without an allowance.

// testKeyText is the stored key of these tests. It must appear in no result, sentence or log line.
const testKeyText = "sk-TESTKEY-do-not-leak-7654"

// fakeTestCore is the settings and key a Tester reads.
type fakeTestCore struct {
	active   bool
	settings core.ReviewSettings
	key      string
	stored   bool
	err      error
}

func (f *fakeTestCore) AddonActive(context.Context, string) (bool, error) { return f.active, f.err }
func (f *fakeTestCore) ReviewSettings(context.Context) (core.ReviewSettings, error) {
	return f.settings, f.err
}
func (f *fakeTestCore) ReviewProviderKey(context.Context) (string, bool, error) {
	return f.key, f.stored, f.err
}

// testClock is a clock a test moves by hand.
type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// testRig is a Tester over a fake core, a log buffer and a clock.
type testRig struct {
	core  *fakeTestCore
	tt    *Tester
	logs  *bytes.Buffer
	clock *testClock
}

// newTestRig returns a rig whose settings call baseURL with the given provider type.
func newTestRig(provider, baseURL string) *testRig {
	logs := &bytes.Buffer{}
	clock := &testClock{t: time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)}
	c := &fakeTestCore{
		active: true, key: testKeyText, stored: true,
		settings: core.ReviewSettings{Provider: provider, BaseURL: baseURL, Model: "test-model"},
	}
	return &testRig{core: c, logs: logs, clock: clock, tt: &Tester{
		Core: c, Log: slog.New(slog.NewTextHandler(logs, nil)), Now: clock.now,
	}}
}

// provider is a fake provider: it counts requests, keeps the last one, and answers with h.
type provider struct {
	*httptest.Server
	calls atomic.Int32
	mu    sync.Mutex
	last  *http.Request
	body  string
}

func newProvider(t *testing.T, h http.HandlerFunc) *provider {
	t.Helper()
	p := &provider{}
	p.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.calls.Add(1)
		buf := new(bytes.Buffer)
		_, _ = buf.ReadFrom(r.Body)
		p.mu.Lock()
		p.last, p.body = r, buf.String()
		p.mu.Unlock()
		h(w, r)
	}))
	t.Cleanup(p.Close)
	return p
}

const openAIReply = `{"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":9,"completion_tokens":1}}`

// TestConnectionOKOverBothProviders: a good answer is ok with the model name; the request is one POST with the
// key in the provider's own header, the smallest reply limit and the short prompt. An Anthropic reply cut off at
// the token limit (what a reply limit of 8 usually gives) is a good connection too.
func TestConnectionOKOverBothProviders(t *testing.T) {
	for _, c := range []struct {
		name, provider, reply, header, want string
	}{
		{"openai-compatible", addons.ProviderOpenAICompatible, openAIReply, "Authorization", "Bearer " + testKeyText},
		{"anthropic cut off", addons.ProviderAnthropic, `{"content":[{"type":"text","text":"o"}],"stop_reason":"max_tokens","usage":{"input_tokens":9,"output_tokens":8}}`, "x-api-key", testKeyText},
	} {
		p := newProvider(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(c.reply)) })
		rig := newTestRig(c.provider, p.URL)
		res := rig.tt.TestConnection(context.Background())
		if !res.OK() || res.Model != "test-model" || p.calls.Load() != 1 {
			t.Fatalf("%s: result %+v, %d calls", c.name, res, p.calls.Load())
		}
		if got := p.last.Header.Get(c.header); got != c.want {
			t.Errorf("%s: header %s = %q", c.name, c.header, got)
		}
		if !strings.Contains(p.body, `"max_tokens":8`) || !strings.Contains(p.body, `"model":"test-model"`) || len(p.body) > 300 {
			t.Errorf("%s: the request is not the minimal one: %s", c.name, p.body)
		}
		if !strings.HasPrefix(res.Text(), "OK: the provider answered for model test-model in ") {
			t.Errorf("%s: text %q", c.name, res.Text())
		}
	}
}

// TestConnectionClasses: each failure of the provider is its class, with the numbers it carries and no text of
// its own.
func TestConnectionClasses(t *testing.T) {
	for _, c := range []struct {
		name  string
		serve http.HandlerFunc
		want  string
	}{
		{"401", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(401) }, addons.ConnUnauthorised},
		{"403", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(403) }, addons.ConnUnauthorised},
		{"404", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(404) }, addons.ConnNotFound},
		{"400", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(400) }, addons.ConnNotFound},
		{"500", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(500) }, addons.ConnFailed},
		{"not JSON", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<html>hello</html>")) }, addons.ConnBadReply},
		{"no choices", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"choices":[]}`)) }, addons.ConnBadReply},
		{"redirect", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "http://127.0.0.1:1/x", 302) }, addons.ConnNetwork},
	} {
		p := newProvider(t, c.serve)
		res := newTestRig(addons.ProviderOpenAICompatible, p.URL).tt.TestConnection(context.Background())
		if res.Class != c.want || res.OK() {
			t.Errorf("%s: class %q, want %q", c.name, res.Class, c.want)
		}
	}
	if got := (addons.ConnectionResult{Class: addons.ConnFailed, Status: 500}).Text(); got != "The provider answered HTTP 500." {
		t.Errorf("text of a failed status = %q", got)
	}
	// A 400 is not always a wrong address or model name, so its sentence must not claim that alone.
	nf := (addons.ConnectionResult{Class: addons.ConnNotFound}).Text()
	if !strings.Contains(nf, "HTTP 400, 404 or 422") || !strings.Contains(nf, "problem with the provider account") || strings.Contains(nf, "does not know") {
		t.Errorf("text of the not-found class = %q", nf)
	}
}

// TestTestTimeoutIsWellUnderTheWriteTimeout pins the bound of the test call below half the server's 30 s write
// timeout (writeTimeout in the HTTP server's handler.go), so a timeout result can still be written to the admin.
func TestTestTimeoutIsWellUnderTheWriteTimeout(t *testing.T) {
	if testTimeout > 15*time.Second {
		t.Errorf("testTimeout = %s, want at most 15s (half the 30s write timeout)", testTimeout)
	}
}

// panicCore is a TestCore whose AddonActive panics while boom is set.
type panicCore struct {
	*fakeTestCore
	boom bool
}

func (p *panicCore) AddonActive(ctx context.Context, key string) (bool, error) {
	if p.boom {
		panic("core failed")
	}
	return p.fakeTestCore.AddonActive(ctx, key)
}

// TestConnectionPanicFreesTheTester: a panic inside the test (net/http recovers it for the request) must not
// leave the tester busy for good: after the cooldown the next test runs.
func TestConnectionPanicFreesTheTester(t *testing.T) {
	p := newProvider(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(openAIReply)) })
	rig := newTestRig(addons.ProviderOpenAICompatible, p.URL)
	pc := &panicCore{fakeTestCore: rig.core, boom: true}
	rig.tt.Core = pc
	func() {
		defer func() {
			if recover() == nil {
				t.Error("the test did not panic")
			}
		}()
		rig.tt.TestConnection(context.Background())
	}()
	pc.boom = false
	rig.clock.advance(DefaultTestCooldown + time.Second)
	if res := rig.tt.TestConnection(context.Background()); !res.OK() || p.calls.Load() != 1 {
		t.Errorf("the test after a panic and the cooldown: %+v, %d calls", res, p.calls.Load())
	}
}

// TestConnectionRateLimitedCarriesTheWait: a 429 with Retry-After is rate limited with the wait; a 503 without
// one is too.
func TestConnectionRateLimitedCarriesTheWait(t *testing.T) {
	p := newProvider(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "7")
		w.WriteHeader(429)
	})
	res := newTestRig(addons.ProviderOpenAICompatible, p.URL).tt.TestConnection(context.Background())
	if res.Class != addons.ConnRateLimited || res.RetryAfter != 7*time.Second || !strings.Contains(res.Text(), "about 7 seconds") {
		t.Errorf("429 with Retry-After: %+v, %q", res, res.Text())
	}
	p = newProvider(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(503) })
	res = newTestRig(addons.ProviderOpenAICompatible, p.URL).tt.TestConnection(context.Background())
	if res.Class != addons.ConnRateLimited || res.RetryAfter != 0 {
		t.Errorf("503 with no Retry-After: %+v", res)
	}
}

// TestConnectionAddressRefusedByOutbound: an address the outbound client refuses (a private one nobody allowed,
// and clear text to a public host) is the address class, and nothing is sent: the client is the run's, with the
// rules of the allowed ranges.
func TestConnectionAddressRefusedByOutbound(t *testing.T) {
	for _, base := range []string{"https://192.168.1.10", "http://203.0.113.9", "https://169.254.169.254"} {
		rig := newTestRig(addons.ProviderOpenAICompatible, base)
		res := rig.tt.TestConnection(context.Background())
		if res.Class != addons.ConnAddress {
			t.Errorf("%s: class %q, want address", base, res.Class)
		}
	}
	// The same private address with its range allowed is let through to the dial, which fails at once or later:
	// the point is that it is not an address refusal.
	rig := newTestRig(addons.ProviderOpenAICompatible, "http://192.168.1.10:1")
	rig.core.settings.AllowedRanges = "192.168.1.0/24"
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if res := rig.tt.TestConnection(ctx); res.Class == addons.ConnAddress {
		t.Error("an allowed private range is refused as an address")
	}
}

// TestConnectionNoKeyMakesNoCallUnlessLocal: with no key stored and a base URL that is not a local server, no
// call is made; with a local server (loopback here, the run's rule) the call goes, with no auth header. An
// add-on that is not active makes no call either.
func TestConnectionNoKeyMakesNoCallUnlessLocal(t *testing.T) {
	p := newProvider(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(openAIReply)) })

	rig := newTestRig(addons.ProviderOpenAICompatible, "https://api.example.com")
	rig.core.key, rig.core.stored = "", false
	if res := rig.tt.TestConnection(context.Background()); res.Class != addons.ConnNoKey || !strings.HasPrefix(res.Text(), "No key stored") {
		t.Errorf("no key, internet URL: %+v %q", res, res.Text())
	}

	rig = newTestRig(addons.ProviderOpenAICompatible, p.URL)
	rig.core.key, rig.core.stored = "", false
	if res := rig.tt.TestConnection(context.Background()); !res.OK() || p.calls.Load() != 1 {
		t.Fatalf("no key, local server: %+v, %d calls", res, p.calls.Load())
	}
	if p.last.Header.Get("Authorization") != "" {
		t.Error("a call with no key carried an Authorization header")
	}

	rig = newTestRig(addons.ProviderOpenAICompatible, p.URL)
	rig.core.active = false
	if res := rig.tt.TestConnection(context.Background()); res.Class != addons.ConnOff || p.calls.Load() != 1 {
		t.Errorf("add-on off: %+v, %d calls", res, p.calls.Load())
	}

	rig = newTestRig(addons.ProviderOpenAICompatible, p.URL)
	rig.core.settings.Model = " "
	if res := rig.tt.TestConnection(context.Background()); res.Class != addons.ConnSetup || p.calls.Load() != 1 {
		t.Errorf("no model: %+v, %d calls", res, p.calls.Load())
	}
	rig = newTestRig(addons.ProviderOpenAICompatible, p.URL)
	rig.core.err = errors.New("db down")
	if res := rig.tt.TestConnection(context.Background()); res.Class != addons.ConnSetup || p.calls.Load() != 1 {
		t.Errorf("a failed read: %+v, %d calls", res, p.calls.Load())
	}
}

// TestConnectionIsOneAtATimeWithACooldown: while a test is under way a second makes no call (busy); after one
// ends, the next is refused until the cooldown has passed, and then goes.
func TestConnectionIsOneAtATimeWithACooldown(t *testing.T) {
	release := make(chan struct{})
	entered := make(chan struct{}, 4)
	p := newProvider(t, func(w http.ResponseWriter, _ *http.Request) {
		entered <- struct{}{}
		<-release
		_, _ = w.Write([]byte(openAIReply))
	})
	rig := newTestRig(addons.ProviderOpenAICompatible, p.URL)
	first := make(chan addons.ConnectionResult, 1)
	go func() { first <- rig.tt.TestConnection(context.Background()) }()
	<-entered
	if res := rig.tt.TestConnection(context.Background()); res.Class != addons.ConnBusy {
		t.Errorf("a test while one runs: %+v", res)
	}
	close(release)
	if res := <-first; !res.OK() {
		t.Fatalf("the first test: %+v", res)
	}
	if res := rig.tt.TestConnection(context.Background()); res.Class != addons.ConnBusy {
		t.Errorf("a test inside the cooldown: %+v", res)
	}
	rig.clock.advance(DefaultTestCooldown + time.Second)
	if res := rig.tt.TestConnection(context.Background()); !res.OK() {
		t.Errorf("a test after the cooldown: %+v", res)
	}
	if n := p.calls.Load(); n != 2 {
		t.Errorf("%d provider calls, want 2 (the two held back made none)", n)
	}
}

// TestConnectionKeepsTheKeyOutOfResultAndLog: a provider that reflects the key in its error body, in its
// headers and in its reply text leaves the key in no result field, no sentence and no log line, whatever the
// class. The log has the add-on, the class and the duration.
func TestConnectionKeepsTheKeyOutOfResultAndLog(t *testing.T) {
	reflect := func(status int) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			echo := r.Header.Get("Authorization") + " " + testKeyText
			w.Header().Set("X-Echo", echo)
			w.Header().Set("Retry-After", echo)
			w.WriteHeader(status)
			_, _ = fmt.Fprintf(w, `{"error":{"message":"bad key %s","type":"%s"}}`, testKeyText, echo)
		}
	}
	reflectOK := func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintf(w, `{"choices":[{"message":{"content":"%s"},"finish_reason":"stop"}]}`, testKeyText)
	}
	for name, h := range map[string]http.HandlerFunc{
		"401": reflect(401), "404": reflect(404), "429": reflect(429), "500": reflect(500), "200 with the key as text": reflectOK,
	} {
		p := newProvider(t, h)
		rig := newTestRig(addons.ProviderOpenAICompatible, p.URL)
		res := rig.tt.TestConnection(context.Background())
		for what, got := range map[string]string{"result": fmt.Sprintf("%+v %#v", res, res), "text": res.Text(), "log": rig.logs.String()} {
			if strings.Contains(got, testKeyText) || strings.Contains(got, "TESTKEY") {
				t.Errorf("%s: the %s holds the key: %s", name, what, got)
			}
		}
		line := rig.logs.String()
		if strings.Count(line, "\n") != 1 || !strings.Contains(line, "addon=ai-review") || !strings.Contains(line, "result="+res.Class) || !strings.Contains(line, "duration_ms=") {
			t.Errorf("%s: the log is not the one line of add-on, result and duration: %q", name, line)
		}
	}
}
