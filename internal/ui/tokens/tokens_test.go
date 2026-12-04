package tokens

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

// TestTokensCSSIsCurrent fails when static/tokens.css is not what tokens.json generates.
func TestTokensCSSIsCurrent(t *testing.T) {
	want, err := CSS(Source)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile("../static/tokens.css")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Error("internal/ui/static/tokens.css is out of date with tokens.json; run: go generate ./internal/ui/...")
	}
}

// TestTokensCSSHasTheCarbonTokens checks a few tokens the stylesheet depends on.
func TestTokensCSSHasTheCarbonTokens(t *testing.T) {
	css, err := CSS(Source)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"--cb-paper: #f2f1ec;", "--cb-carbon: #2840b8;", "--cb-margin: #d43a2a;", "--cb-radius-lg: 16px;", "--font-display:", `url("fonts/geist-latin-wght-normal.woff2")`} {
		if !strings.Contains(string(css), want) {
			t.Errorf("tokens.css has no %q", want)
		}
	}
}

// TestCSSRefusesAValueThatEndsTheRule checks that a token value cannot carry CSS of its own.
func TestCSSRefusesAValueThatEndsTheRule(t *testing.T) {
	for _, bad := range []string{
		`{"color":{"tokens":[{"name":"cb-x","value":"red; } body { display: none"}]}}`,
		`{"color":{"tokens":[{"name":"cb x","value":"red"}]}}`,
		`{"color":{"tokens":[{"name":"cb-x","value":"red /* x"}]}}`,
	} {
		if _, err := CSS([]byte(bad)); err == nil {
			t.Errorf("CSS accepted %s", bad)
		}
	}
}
