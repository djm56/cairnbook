package review

import (
	"context"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/djm56/cairnbook/internal/addons"
)

// TestSessionHeader: with WithSession the openai-compatible client sends the same x-opencode-session value on
// every call; without it none is sent; the anthropic client never sends it.
func TestSessionHeader(t *testing.T) {
	ctx := context.Background()
	id, err := NewSessionID()
	if err != nil {
		t.Fatal(err)
	}
	srv, s := fakeServer(t, reply(openaiOK))
	on, err := NewCompleter(addons.ProviderOpenAICompatible, srv.URL, testKey, newDoer(t, 0), WithSession(id))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := on.Complete(ctx, req); err != nil {
			t.Fatal(err)
		}
		if got := s.header.Get("x-opencode-session"); got != id {
			t.Errorf("call %d: session header = %q, want %q", i, got, id)
		}
	}

	off := completer(t, addons.ProviderOpenAICompatible, srv.URL, newDoer(t, 0))
	if _, err := off.Complete(ctx, req); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.header["X-Opencode-Session"]; ok {
		t.Errorf("a session header was sent with the setting off: %v", s.header)
	}

	asrv, as := fakeServer(t, reply(anthropicOK))
	anth, err := NewCompleter(addons.ProviderAnthropic, asrv.URL, testKey, newDoer(t, 0), WithSession(id))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := anth.Complete(ctx, req); err != nil {
		t.Fatal(err)
	}
	if _, ok := as.header["X-Opencode-Session"]; ok {
		t.Errorf("the anthropic client sent a session header: %v", as.header)
	}
}

// TestSessionIDHoldsNothingAboutThisHost: the id is the fixed prefix and random hex, differs between two ids,
// and WithSession ignores a value with a space or control character.
func TestSessionIDHoldsNothingAboutThisHost(t *testing.T) {
	re := regexp.MustCompile("^cairnbook-[0-9a-f]{16}$")
	a, err := NewSessionID()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := NewSessionID()
	if !re.MatchString(a) || !re.MatchString(b) || a == b {
		t.Errorf("ids %q and %q: want the cairnbook- prefix and 16 random hex characters, different each time", a, b)
	}
	srv, s := fakeServer(t, reply(openaiOK))
	c, err := NewCompleter(addons.ProviderOpenAICompatible, srv.URL, testKey, newDoer(t, 0), WithSession("bad value\r\nX: y"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.header["X-Opencode-Session"]; ok {
		t.Error("a session value with a line break was sent")
	}
}

// TestUserAgentIsAlwaysSent: both providers send "cairnbook/<version>", the version set by SetClientVersion, and
// a version with a character outside the safe set becomes dev.
func TestUserAgentIsAlwaysSent(t *testing.T) {
	SetClientVersion("v1.2.3-rc.1+x")
	t.Cleanup(func() { SetClientVersion("dev") })
	both(t, func(t *testing.T, provider, ok string) {
		srv, s := fakeServer(t, reply(ok))
		if _, err := completer(t, provider, srv.URL, newDoer(t, 0)).Complete(context.Background(), req); err != nil {
			t.Fatal(err)
		}
		if got := s.header.Get("User-Agent"); got != "cairnbook/v1.2.3-rc.1+x" {
			t.Errorf("User-Agent = %q", got)
		}
	})
	SetClientVersion("v1\r\nX-Evil: 1")
	if got := UserAgent(); got != "cairnbook/dev" {
		t.Errorf("a version with a line break gave %q", got)
	}
}

// TestMissingHeaderIsReadFromA400: a 400 whose body holds MissingSessionID sets MissingHeader; another 400 and
// another status do not; and no text of the body is in the error.
func TestMissingHeaderIsReadFromA400(t *testing.T) {
	missing := func(code int, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(code)
			_, _ = io.WriteString(w, body)
		}
	}
	cases := []struct {
		name string
		code int
		body string
		want bool
	}{
		{"opencode 400", 400, `{"type":"error","error":{"type":"MissingSessionID","message":"Request is missing ` + bodyEcho + `"}}`, true},
		{"names the header only", 400, `{"error":"send x-opencode-session ` + bodyEcho + `"}`, true},
		{"another 400", 400, `{"error":"` + bodyEcho + `"}`, false},
		{"token in a 500", 500, `{"type":"MissingSessionID"}`, false},
		{"token in a 404", 404, `{"type":"MissingSessionID"}`, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv, _ := fakeServer(t, missing(c.code, c.body))
			_, err := completer(t, addons.ProviderOpenAICompatible, srv.URL, newDoer(t, 0)).Complete(context.Background(), req)
			var se *StatusError
			if !errors.As(err, &se) || se.Status != c.code {
				t.Fatalf("err = %v, want a StatusError %d", err, c.code)
			}
			if se.MissingHeader != c.want {
				t.Errorf("MissingHeader = %v, want %v", se.MissingHeader, c.want)
			}
			noKey(t, "the error", err.Error())
			if strings.Contains(err.Error(), "MissingSessionID") || strings.Contains(err.Error(), "x-opencode-session") {
				t.Errorf("the error holds text of the body: %q", err)
			}
		})
	}
}

// TestMissingHeaderTokenBeyondTheCheckedPrefixIsIgnored: only the first maxErrorBodyCheck bytes are searched.
func TestMissingHeaderTokenBeyondTheCheckedPrefixIsIgnored(t *testing.T) {
	if namesMissingHeader([]byte(strings.Repeat("a", maxErrorBodyCheck) + "MissingSessionID")) {
		t.Error("a token past the checked prefix was found")
	}
	if !namesMissingHeader([]byte("MissingSessionID")) {
		t.Error("a token at the start was not found")
	}
}
