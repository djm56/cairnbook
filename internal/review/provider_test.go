package review

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/addons"
	"github.com/djm56/cairnbook/internal/outbound"
)

// testKey is a made-up provider key. No test or error text may hold it.
const testKey = "zz-fake-provider-key-0123456789"

// bodyEcho is what a hostile or chatty server puts in an error answer. No error text may hold it.
const bodyEcho = "ECHOED-BODY-TEXT"

// seen is what the fake server recorded about the last request.
type seen struct {
	method, path string
	header       http.Header
	body         []byte
	calls        int
}

// fakeServer starts a loopback http server that records each request and answers with answer. The outbound
// client allows clear text to loopback, so no test hook is needed and no production rule is weakened.
func fakeServer(t *testing.T, answer http.HandlerFunc) (*httptest.Server, *seen) {
	t.Helper()
	s := &seen{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		s.method, s.path, s.header, s.body = r.Method, r.URL.Path, r.Header.Clone(), b
		s.calls++
		answer(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, s
}

// reply returns a handler that answers 200 with a JSON body.
func reply(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	}
}

// status returns a handler that answers code with headers and a body that echoes bodyEcho and the key.
func status(code int, headers map[string]string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		for k, v := range headers {
			w.Header().Set(k, v)
		}
		w.WriteHeader(code)
		_, _ = io.WriteString(w, `{"error":"`+bodyEcho+" "+testKey+`"}`)
	}
}

// newDoer returns the production outbound client with the review's size limit.
func newDoer(t *testing.T, timeout time.Duration) *outbound.Client {
	t.Helper()
	c, err := outbound.New(outbound.Options{MaxResponseBytes: MaxProviderBody, Timeout: timeout})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// completer builds the client of provider against base with testKey.
func completer(t *testing.T, provider, base string, doer outbound.Doer) Completer {
	t.Helper()
	c, err := NewCompleter(provider, base, testKey, doer)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

var req = CompletionRequest{Model: "m-1", System: "sys text", User: "user text", MaxTokens: 123}

const anthropicOK = `{"id":"x","type":"message","content":[{"type":"text","text":"{\"entries\":"},{"type":"text","text":"[]}"}],"stop_reason":"end_turn","usage":{"input_tokens":11,"output_tokens":7}}`
const openaiOK = `{"choices":[{"message":{"role":"assistant","content":"{\"entries\":[]}"},"finish_reason":"stop"}],"usage":{"prompt_tokens":13,"completion_tokens":5}}`

// both runs f for each provider with that provider's success body.
func both(t *testing.T, f func(t *testing.T, provider, okBody string)) {
	t.Helper()
	t.Run("anthropic", func(t *testing.T) { f(t, addons.ProviderAnthropic, anthropicOK) })
	t.Run("openai-compatible", func(t *testing.T) { f(t, addons.ProviderOpenAICompatible, openaiOK) })
}

// noKey fails when the text holds the key or the echoed body.
func noKey(t *testing.T, what, text string) {
	t.Helper()
	if strings.Contains(text, testKey) || strings.Contains(text, bodyEcho) {
		t.Errorf("%s holds the key or a response body: %q", what, text)
	}
}

// TestAnthropicSuccess: the Messages API request has the right path, headers and body, the key is only in
// x-api-key, the text blocks are joined, and the token counts are returned.
func TestAnthropicSuccess(t *testing.T) {
	srv, s := fakeServer(t, reply(anthropicOK))
	got, err := completer(t, addons.ProviderAnthropic, srv.URL, newDoer(t, 0)).Complete(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if got.Text != `{"entries":[]}` || got.InputTokens != 11 || got.OutputTokens != 7 {
		t.Errorf("got %+v", got)
	}
	if s.method != "POST" || s.path != "/v1/messages" {
		t.Errorf("request %s %s", s.method, s.path)
	}
	if s.header.Get("x-api-key") != testKey || s.header.Get("anthropic-version") != anthropicVersion || s.header.Get("Authorization") != "" {
		t.Errorf("headers %v", s.header)
	}
	if strings.Contains(string(s.body), testKey) {
		t.Error("the key is in the request body")
	}
	var b struct {
		Model     string `json:"model"`
		MaxTokens int    `json:"max_tokens"`
		System    string `json:"system"`
		Messages  []struct{ Role, Content string }
	}
	if err := json.Unmarshal(s.body, &b); err != nil {
		t.Fatal(err)
	}
	if b.Model != "m-1" || b.MaxTokens != 123 || b.System != "sys text" || len(b.Messages) != 1 || b.Messages[0].Role != "user" || b.Messages[0].Content != "user text" {
		t.Errorf("body %+v", b)
	}
}

// TestOpenAISuccess: the Chat Completions request has the right path, a bearer header, the system and user
// turns and max_tokens, and the reply's text and token counts come back.
func TestOpenAISuccess(t *testing.T) {
	srv, s := fakeServer(t, reply(openaiOK))
	got, err := completer(t, addons.ProviderOpenAICompatible, srv.URL, newDoer(t, 0)).Complete(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if got.Text != `{"entries":[]}` || got.InputTokens != 13 || got.OutputTokens != 5 {
		t.Errorf("got %+v", got)
	}
	if s.method != "POST" || s.path != "/v1/chat/completions" {
		t.Errorf("request %s %s", s.method, s.path)
	}
	if s.header.Get("Authorization") != "Bearer "+testKey || s.header.Get("x-api-key") != "" {
		t.Errorf("headers %v", s.header)
	}
	if strings.Contains(string(s.body), testKey) {
		t.Error("the key is in the request body")
	}
	var b struct {
		Model     string `json:"model"`
		MaxTokens int    `json:"max_tokens"`
		Messages  []struct{ Role, Content string }
	}
	if err := json.Unmarshal(s.body, &b); err != nil {
		t.Fatal(err)
	}
	if b.Model != "m-1" || b.MaxTokens != 123 || len(b.Messages) != 2 ||
		b.Messages[0].Role != "system" || b.Messages[0].Content != "sys text" ||
		b.Messages[1].Role != "user" || b.Messages[1].Content != "user text" {
		t.Errorf("body %+v", b)
	}
}

// TestNoKeySendsNoAuthHeader: a local server that needs no key gets no auth header, for both providers.
func TestNoKeySendsNoAuthHeader(t *testing.T) {
	both(t, func(t *testing.T, provider, ok string) {
		srv, s := fakeServer(t, reply(ok))
		c, err := NewCompleter(provider, srv.URL, "", newDoer(t, 0))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Complete(context.Background(), req); err != nil {
			t.Fatal(err)
		}
		if s.header.Get("Authorization") != "" || s.header.Get("x-api-key") != "" {
			t.Errorf("an auth header was sent: %v", s.header)
		}
	})
}

// TestBaseURLJoin: a base with or without a trailing slash, with or without /v1, and with a gateway prefix,
// reaches the documented path, for both providers.
func TestBaseURLJoin(t *testing.T) {
	cases := []struct{ name, suffix, wantPrefix string }{
		{"bare", "", "/v1"},
		{"trailing slash", "/", "/v1"},
		{"v1", "/v1", "/v1"},
		{"v1 trailing slash", "/v1/", "/v1"},
		{"prefix", "/gw", "/gw/v1"},
		{"prefix trailing slash", "/gw/", "/gw/v1"},
		{"prefix v1", "/gw/v1", "/gw/v1"},
	}
	for _, c := range cases {
		both(t, func(t *testing.T, provider, ok string) {
			srv, s := fakeServer(t, reply(ok))
			last := "/messages"
			if provider == addons.ProviderOpenAICompatible {
				last = "/chat/completions"
			}
			if _, err := completer(t, provider, srv.URL+c.suffix, newDoer(t, 0)).Complete(context.Background(), req); err != nil {
				t.Fatalf("%s: %v", c.name, err)
			}
			if want := c.wantPrefix + last; s.path != want {
				t.Errorf("%s: path %q, want %q", c.name, s.path, want)
			}
		})
	}
}

// TestJoinURLDropsQueryAndRefusesNonHTTP: nothing typed after the path is sent, and a base that is not an
// absolute http or https URL is refused with a sentence that does not echo it.
func TestJoinURLDropsQueryAndRefusesNonHTTP(t *testing.T) {
	got, err := joinURL("https://example.test/gw/?token=abc#frag", "messages")
	if err != nil || got != "https://example.test/gw/v1/messages" {
		t.Errorf("joinURL = %q, %v", got, err)
	}
	for _, bad := range []string{"", "example.test", "ftp://example.test", "https://", "://x"} {
		if _, err := joinURL(bad, "messages"); err == nil || (bad != "" && strings.Contains(err.Error(), bad)) {
			t.Errorf("joinURL(%q) = %v", bad, err)
		}
	}
}

// TestUnauthorizedIsAStatusError: a 401 is a StatusError that names the provider and the code, is not a
// RetryAfter, and holds neither the key nor the body of the answer.
func TestUnauthorizedIsAStatusError(t *testing.T) {
	both(t, func(t *testing.T, provider, _ string) {
		srv, _ := fakeServer(t, status(401, nil))
		_, err := completer(t, provider, srv.URL, newDoer(t, 0)).Complete(context.Background(), req)
		var se *StatusError
		if !errors.As(err, &se) || se.Status != 401 || se.Provider != provider {
			t.Fatalf("err = %v", err)
		}
		var ra *addons.RetryAfterError
		if errors.As(err, &ra) {
			t.Error("a 401 must not ask for a retry")
		}
		noKey(t, "error", err.Error())
	})
}

// TestRateLimitMapsToRetryAfter: a 429 or 503 with Retry-After is an addons.RetryAfter of that many seconds
// with the StatusError inside; without the header, or with an unreadable one, it is a plain StatusError; a 500
// never asks for a wait.
func TestRateLimitMapsToRetryAfter(t *testing.T) {
	cases := []struct {
		code    int
		header  string
		want    time.Duration
		wantErr bool
	}{
		{429, "7", 7 * time.Second, true},
		{503, "120", 2 * time.Minute, true},
		{429, "", 0, false},
		{429, "soon", 0, false},
		{500, "7", 0, false},
	}
	for _, c := range cases {
		both(t, func(t *testing.T, provider, _ string) {
			h := map[string]string{}
			if c.header != "" {
				h["Retry-After"] = c.header
			}
			srv, _ := fakeServer(t, status(c.code, h))
			_, err := completer(t, provider, srv.URL, newDoer(t, 0)).Complete(context.Background(), req)
			var se *StatusError
			if !errors.As(err, &se) || se.Status != c.code {
				t.Fatalf("%d %q: err = %v", c.code, c.header, err)
			}
			var ra *addons.RetryAfterError
			if got := errors.As(err, &ra); got != c.wantErr || (got && ra.After != c.want) {
				t.Errorf("%d %q: RetryAfter = %v %v, want %v %v", c.code, c.header, got, ra, c.wantErr, c.want)
			}
			noKey(t, "error", err.Error())
		})
	}
}

// TestParseRetryAfter: seconds, an HTTP date, a past date, and values that are refused or capped.
func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	cases := []struct {
		in   string
		want time.Duration
		ok   bool
	}{
		{"30", 30 * time.Second, true},
		{" 30 ", 30 * time.Second, true},
		{"0", 0, true},
		{now.Add(90 * time.Second).Format(http.TimeFormat), 90 * time.Second, true},
		{now.Add(-time.Hour).Format(http.TimeFormat), 0, true},
		{"-5", 0, false},
		{"", 0, false},
		{"tomorrow", 0, false},
		{"99999999999999999999", 0, false},
		{"9999999999", maxRetryAfter, true},
		{now.Add(1000 * time.Hour).Format(http.TimeFormat), maxRetryAfter, true},
	}
	for _, c := range cases {
		got, ok := parseRetryAfter(c.in, now)
		if got != c.want || ok != c.ok {
			t.Errorf("parseRetryAfter(%q) = %v, %v; want %v, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}

// bigDoer is a Doer that returns a body over the limit, as a Doer that did not cap the read might.
type bigDoer struct{}

func (bigDoer) Do(context.Context, outbound.Request) (*outbound.Response, error) {
	return &outbound.Response{StatusCode: 200, Body: []byte(strings.Repeat("x", int(MaxProviderBody)+1))}, nil
}

// TestOversizedBody: a body over the outbound client's limit, and one a Doer returned over the client's own
// limit, are ErrReplyTooLarge and hold no body text.
func TestOversizedBody(t *testing.T) {
	both(t, func(t *testing.T, provider, _ string) {
		srv, _ := fakeServer(t, reply(`{"pad":"`+strings.Repeat("x", 4096)+`"}`))
		small, err := outbound.New(outbound.Options{MaxResponseBytes: 1024})
		if err != nil {
			t.Fatal(err)
		}
		_, err = completer(t, provider, srv.URL, small).Complete(context.Background(), req)
		if !errors.Is(err, ErrReplyTooLarge) {
			t.Errorf("outbound limit: err = %v", err)
		}
		_, err = completer(t, provider, "https://example.test", bigDoer{}).Complete(context.Background(), req)
		if !errors.Is(err, ErrReplyTooLarge) {
			t.Errorf("client limit: err = %v", err)
		}
	})
}

// TestMalformedReply: a reply that is not the documented JSON, has trailing data or holds no text is
// ErrBadReply, never a panic, and its error holds none of the reply.
func TestMalformedReply(t *testing.T) {
	bad := map[string][]string{
		addons.ProviderAnthropic: {
			`not json ` + bodyEcho, `{"content":[`, `[]`, `{}`, `{"content":[]}`,
			`{"content":[{"type":"tool_use"}]}`, `{"content":[{"type":"text","text":"  "}]}`,
			anthropicOK + ` ` + bodyEcho, `{"content":"` + bodyEcho + `"}`,
		},
		addons.ProviderOpenAICompatible: {
			`not json ` + bodyEcho, `{"choices":[`, `[]`, `{}`, `{"choices":[]}`,
			`{"choices":[{"message":{"content":null},"finish_reason":"stop"}]}`,
			`{"choices":[{"message":{"content":""},"finish_reason":"stop"}]}`,
			openaiOK + ` ` + bodyEcho, `{"choices":"` + bodyEcho + `"}`,
		},
	}
	for provider, bodies := range bad {
		for i, b := range bodies {
			srv, _ := fakeServer(t, reply(b))
			_, err := completer(t, provider, srv.URL, newDoer(t, 0)).Complete(context.Background(), req)
			if !errors.Is(err, ErrBadReply) {
				t.Errorf("%s case %d: err = %v, want ErrBadReply", provider, i, err)
				continue
			}
			noKey(t, provider+" error", err.Error())
		}
	}
}

// TestRefusedAndTruncatedKeepTheCounts: a refusal or a reply cut at the token limit is an error with no text,
// and still carries the token counts the provider reported.
func TestRefusedAndTruncatedKeepTheCounts(t *testing.T) {
	cases := []struct {
		provider, body string
		want           error
		in, out        int
	}{
		{addons.ProviderAnthropic, `{"content":[],"stop_reason":"refusal","usage":{"input_tokens":4,"output_tokens":1}}`, ErrRefused, 4, 1},
		{addons.ProviderAnthropic, `{"content":[{"type":"text","text":"{\"ent"}],"stop_reason":"max_tokens","usage":{"input_tokens":6,"output_tokens":123}}`, ErrTruncated, 6, 123},
		{addons.ProviderOpenAICompatible, `{"choices":[{"message":{"content":null,"refusal":"no"},"finish_reason":"stop"}],"usage":{"prompt_tokens":4,"completion_tokens":1}}`, ErrRefused, 4, 1},
		{addons.ProviderOpenAICompatible, `{"choices":[{"message":{"content":""},"finish_reason":"content_filter"}],"usage":{"prompt_tokens":4,"completion_tokens":1}}`, ErrRefused, 4, 1},
		{addons.ProviderOpenAICompatible, `{"choices":[{"message":{"content":"{\"ent"},"finish_reason":"length"}],"usage":{"prompt_tokens":6,"completion_tokens":123}}`, ErrTruncated, 6, 123},
	}
	for i, c := range cases {
		srv, _ := fakeServer(t, reply(c.body))
		got, err := completer(t, c.provider, srv.URL, newDoer(t, 0)).Complete(context.Background(), req)
		if !errors.Is(err, c.want) || got.Text != "" || got.InputTokens != c.in || got.OutputTokens != c.out {
			t.Errorf("case %d: got %+v, %v; want %v with %d and %d tokens", i, got, err, c.want, c.in, c.out)
		}
	}
}

// TestMissingUsageIsZero: a server that reports no usage (a local one may not) gives zero counts and still
// succeeds.
func TestMissingUsageIsZero(t *testing.T) {
	srv, _ := fakeServer(t, reply(`{"choices":[{"message":{"content":"hi"},"finish_reason":"stop"}]}`))
	got, err := completer(t, addons.ProviderOpenAICompatible, srv.URL, newDoer(t, 0)).Complete(context.Background(), req)
	if err != nil || got.Text != "hi" || got.InputTokens != 0 || got.OutputTokens != 0 {
		t.Errorf("got %+v, %v", got, err)
	}
}

// TestKeyNeverInAnyError: whatever fails (a status, a bad reply, a refused redirect, a closed server, a
// private address the outbound rules refuse), the key is in no error text, and not in the client's printed form
// under any verb either.
func TestKeyNeverInAnyError(t *testing.T) {
	both(t, func(t *testing.T, provider, ok string) {
		redirect, _ := fakeServer(t, func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "http://127.0.0.1:1/?k="+testKey, http.StatusFound)
		})
		failing := map[string]string{
			"500":      fakeURL(t, status(500, nil)),
			"bad":      fakeURL(t, reply("{"+bodyEcho)),
			"redirect": redirect.URL,
		}
		closed := httptest.NewServer(http.NotFoundHandler())
		closed.Close()
		failing["closed"] = closed.URL
		failing["private"] = "http://10.0.0.5"
		for name, base := range failing {
			c := completer(t, provider, base, newDoer(t, 5*time.Second))
			_, err := c.Complete(context.Background(), req)
			if err == nil {
				t.Errorf("%s: no error", name)
				continue
			}
			noKey(t, name+" error", err.Error())
			for _, verb := range []string{"%v", "%+v", "%#v", "%s"} {
				noKey(t, name+" client "+verb, fmt.Sprintf(verb, c))
			}
		}
		_ = ok
	})
}

// fakeURL starts a fake server and returns its URL.
func fakeURL(t *testing.T, h http.HandlerFunc) string {
	t.Helper()
	srv, _ := fakeServer(t, h)
	return srv.URL
}

// TestOutboundRulesApply: an http call to a private address is refused by the outbound client's own rule
// (nothing here weakens it), and a redirect is ErrRedirect.
func TestOutboundRulesApply(t *testing.T) {
	both(t, func(t *testing.T, provider, _ string) {
		_, err := completer(t, provider, "http://10.0.0.5", newDoer(t, 5*time.Second)).Complete(context.Background(), req)
		if !errors.Is(err, outbound.ErrBlockedAddress) {
			t.Errorf("private address: err = %v", err)
		}
		srv, _ := fakeServer(t, func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "http://127.0.0.1:1/", http.StatusFound)
		})
		_, err = completer(t, provider, srv.URL, newDoer(t, 0)).Complete(context.Background(), req)
		if !errors.Is(err, outbound.ErrRedirect) {
			t.Errorf("redirect: err = %v", err)
		}
	})
}

// TestTimeoutAndCancel: a server that is slower than the client's time limit gives outbound.ErrTimeout, and a
// cancelled context stops the call with the context's error.
func TestTimeoutAndCancel(t *testing.T) {
	both(t, func(t *testing.T, provider, _ string) {
		srv, _ := fakeServer(t, func(_ http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
			}
		})
		_, err := completer(t, provider, srv.URL, newDoer(t, 100*time.Millisecond)).Complete(context.Background(), req)
		if !errors.Is(err, outbound.ErrTimeout) {
			t.Errorf("timeout: err = %v", err)
		}
		noKey(t, "timeout error", fmt.Sprint(err))
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err = completer(t, provider, srv.URL, newDoer(t, 0)).Complete(ctx, req)
		if !errors.Is(err, context.Canceled) {
			t.Errorf("cancel: err = %v", err)
		}
	})
}

// countDoer counts calls.
type countDoer struct{ calls int }

func (c *countDoer) Do(context.Context, outbound.Request) (*outbound.Response, error) {
	c.calls++
	return nil, errors.New("should not be called")
}

// TestBadRequestMakesNoCall: a request with no model, no user text or no token limit is refused before any
// call.
func TestBadRequestMakesNoCall(t *testing.T) {
	both(t, func(t *testing.T, provider, _ string) {
		d := &countDoer{}
		c := completer(t, provider, "https://example.test", d)
		for _, r := range []CompletionRequest{
			{User: "u", MaxTokens: 1},
			{Model: "m", MaxTokens: 1},
			{Model: "m", User: " ", MaxTokens: 1},
			{Model: "m", User: "u"},
			{Model: "m", User: "u", MaxTokens: -1},
		} {
			if _, err := c.Complete(context.Background(), r); err == nil {
				t.Errorf("%+v: no error", r)
			}
		}
		if d.calls != 0 {
			t.Errorf("%d calls made", d.calls)
		}
	})
}

// TestNewCompleterRefusals: an unknown provider, a nil Doer, a bad base URL and a key with a space or a control
// character are refused, and the error does not hold the key.
func TestNewCompleterRefusals(t *testing.T) {
	d := newDoer(t, 0)
	if _, err := NewCompleter("other", "https://example.test", testKey, d); err == nil {
		t.Error("unknown provider accepted")
	}
	if _, err := NewCompleter(addons.ProviderAnthropic, "https://example.test", testKey, nil); err == nil {
		t.Error("nil doer accepted")
	}
	if _, err := NewCompleter(addons.ProviderAnthropic, "nope", testKey, d); err == nil {
		t.Error("bad base URL accepted")
	}
	for _, k := range []string{testKey + " x", testKey + "\n", testKey + "\u00e9"} {
		_, err := NewCompleter(addons.ProviderOpenAICompatible, "https://example.test", k, d)
		if err == nil {
			t.Errorf("key %q accepted", k)
			continue
		}
		noKey(t, "error", err.Error())
	}
}
