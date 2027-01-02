package reviewrun

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/djm56/cairnbook/internal/addons"
	"github.com/djm56/cairnbook/internal/core"
	"github.com/djm56/cairnbook/internal/outbound"
	"github.com/djm56/cairnbook/internal/review"
)

// The OpenCode session header and the missing-header message (PLAN M6.8 item 7, directed 2027-01-01), over a fake
// provider on a loopback server.

// echoBody is text a provider puts in an error body. No result, sentence, error or log line may hold it.
const echoBody = "PROVIDER-WORDS-do-not-echo"

// TestConnectionSendsTheSessionHeaderOnlyWhenOn: with the setting on the one call carries x-opencode-session (a
// cairnbook- id of random hex, with no host or user data); with it off, none. The User-Agent is sent either way.
func TestConnectionSendsTheSessionHeaderOnlyWhenOn(t *testing.T) {
	re := regexp.MustCompile("^cairnbook-[0-9a-f]{16}$")
	for _, on := range []bool{true, false} {
		p := newProvider(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(openAIReply)) })
		rig := newTestRig(addons.ProviderOpenAICompatible, p.URL)
		rig.core.settings.OpenCodeSession = on
		if res := rig.tt.TestConnection(context.Background()); !res.OK() {
			t.Fatalf("on=%v: result %+v", on, res)
		}
		got := p.last.Header.Get("x-opencode-session")
		if on && !re.MatchString(got) {
			t.Errorf("on: session header = %q, want cairnbook- and 16 hex characters", got)
		}
		if !on {
			if _, sent := p.last.Header["X-Opencode-Session"]; sent {
				t.Errorf("off: a session header was sent: %q", got)
			}
		}
		if ua := p.last.Header.Get("User-Agent"); !strings.HasPrefix(ua, "cairnbook/") {
			t.Errorf("on=%v: User-Agent = %q", on, ua)
		}
	}
}

// TestCompletionOptionsMakeOneIdPerRun: one call of completerOptions gives one id that every call of the client it
// builds carries; a second call (another run) gives another; the setting off, or the anthropic type, gives none.
func TestCompletionOptionsMakeOneIdPerRun(t *testing.T) {
	p := newProvider(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(openAIReply)) })
	doer, err := outbound.New(outbound.Options{MaxResponseBytes: review.MaxProviderBody})
	if err != nil {
		t.Fatal(err)
	}
	s := core.ReviewSettings{Provider: addons.ProviderOpenAICompatible, BaseURL: p.URL, Model: "m", OpenCodeSession: true}
	ids := map[string]bool{}
	for run := 0; run < 2; run++ {
		opts, err := completerOptions(s)
		if err != nil || len(opts) != 1 {
			t.Fatalf("completerOptions = %v, %v", opts, err)
		}
		c, err := review.NewCompleter(s.Provider, s.BaseURL, "k", doer, opts...)
		if err != nil {
			t.Fatal(err)
		}
		var first string
		for call := 0; call < 3; call++ {
			if _, err := c.Complete(context.Background(), review.CompletionRequest{Model: "m", User: "u", MaxTokens: 5}); err != nil {
				t.Fatal(err)
			}
			got := p.last.Header.Get("x-opencode-session")
			if call == 0 {
				first = got
			}
			if got == "" || got != first {
				t.Errorf("run %d call %d: id %q, first %q: want one stable id in a run", run, call, got, first)
			}
		}
		ids[first] = true
	}
	if len(ids) != 2 {
		t.Errorf("two runs gave %d distinct ids, want 2", len(ids))
	}
	s.OpenCodeSession = false
	if opts, _ := completerOptions(s); len(opts) != 0 {
		t.Error("the setting off still gave an option")
	}
	s.OpenCodeSession, s.Provider = true, addons.ProviderAnthropic
	if opts, _ := completerOptions(s); len(opts) != 0 {
		t.Error("the anthropic type still gave an option")
	}
}

// TestMissingHeaderFourHundredIsItsOwnSentence: a 400 that names MissingSessionID is the missing-header class with
// its fixed sentence; any other 400 keeps the not-found class; nothing from the body reaches the text or the log.
func TestMissingHeaderFourHundredIsItsOwnSentence(t *testing.T) {
	body := `{"type":"error","error":{"type":"MissingSessionID","message":"` + echoBody + `"}}`
	p := newProvider(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(400)
		_, _ = w.Write([]byte(body))
	})
	rig := newTestRig(addons.ProviderOpenAICompatible, p.URL)
	res := rig.tt.TestConnection(context.Background())
	if res.Class != addons.ConnMissingHeader || res.OK() {
		t.Fatalf("class %q, want %q", res.Class, addons.ConnMissingHeader)
	}
	want := "The provider refused the call because a required header is missing. For OpenCode Go, turn on the OpenCode session header setting, with the openai-compatible provider type, and save."
	if res.Text() != want {
		t.Errorf("text = %q", res.Text())
	}
	for _, s := range []string{res.Text(), rig.logs.String()} {
		if strings.Contains(s, echoBody) || strings.Contains(s, "MissingSessionID") || strings.Contains(s, testKeyText) {
			t.Errorf("text from the body or the key is in %q", s)
		}
	}

	other := newProvider(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(400)
		_, _ = w.Write([]byte(`{"error":"` + echoBody + `"}`))
	})
	res = newTestRig(addons.ProviderOpenAICompatible, other.URL).tt.TestConnection(context.Background())
	if res.Class != addons.ConnNotFound {
		t.Errorf("another 400: class %q, want %q", res.Class, addons.ConnNotFound)
	}
}

// TestJobErrorForAMissingHeader: the run's error for the same 400 is a fixed sentence with no text from the body,
// and a plain 400 keeps "answered HTTP 400".
func TestJobErrorForAMissingHeader(t *testing.T) {
	got := jobError(&review.StatusError{Provider: addons.ProviderOpenAICompatible, Status: 400, MissingHeader: true})
	if !strings.Contains(got.Error(), "required header is missing") || !strings.Contains(got.Error(), "OpenCode session header") {
		t.Errorf("missing header: %q", got)
	}
	plain := jobError(&review.StatusError{Provider: addons.ProviderOpenAICompatible, Status: 400})
	if plain.Error() != "the AI provider answered HTTP 400" {
		t.Errorf("plain 400: %q", plain)
	}
}
