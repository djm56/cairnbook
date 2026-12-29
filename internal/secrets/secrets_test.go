package secrets

import (
	"strings"
	"testing"

	"github.com/djm56/cairnbook/internal/auth"
)

// rep repeats s n times. Every fake credential below is built from pieces at run time, so no
// line of this file is a whole credential, and a secret scanner reading the source finds none.
// The pieces are also plainly fake: runs of one letter, or the alphabet.
func rep(s string, n int) string { return strings.Repeat(s, n) }

// cases pairs each kind with a true positive and near misses: text that has the look of the
// kind but is too short, has the wrong prefix or is a different thing, and must not match.
var cases = []struct {
	kind  string
	match string
	miss  []string
}{
	{
		kind:  KindPrivateKey,
		match: "-----BEGIN " + "RSA PRIVATE" + " KEY-----",
		miss: []string{
			"-----BEGIN " + "PUBLIC" + " KEY-----",
			"-----BEGIN " + "CERTIFICATE" + "-----",
			"BEGIN " + "PRIVATE" + " KEY without the dashes",
		},
	},
	{
		kind:  KindPrivateKey,
		match: "-----BEGIN " + "OPENSSH PRIVATE" + " KEY-----",
		miss:  []string{"-----BEGIN " + "OPENSSH PUBLIC" + " KEY-----"},
	},
	{
		kind:  KindAWSAccessKey,
		match: "AKI" + "A" + "ABCDEFGHIJKLMNOP",
		miss: []string{
			"AKI" + "A" + "ABCDEFGHIJKLMNO",   // one character short
			"AKI" + "A" + "ABCDEFGHIJKLMNOPQ", // one too long
			"aki" + "a" + "abcdefghijklmnop",  // lower case
			"AKI" + "B" + "ABCDEFGHIJKLMNOP",  // not an access key prefix
		},
	},
	{
		kind:  KindGitHubToken,
		match: "gh" + "p_" + rep("a", 36),
		miss: []string{
			"gh" + "p_" + rep("a", 35),
			"gh" + "p_" + "short",
			"gh" + "x_" + rep("a", 36),
			"the ghp_ prefix is what GitHub uses",
		},
	},
	{
		kind:  KindGitHubToken,
		match: "gh" + "o_" + rep("B", 40),
		miss:  []string{"gh" + "o_" + rep("B", 10)},
	},
	{
		kind:  KindGitHubToken,
		match: "github_" + "pat_" + rep("A1", 20),
		miss:  []string{"github_" + "pat_" + "tooshort", "github pat " + rep("A1", 20)},
	},
	{
		kind:  KindSlackToken,
		match: "xo" + "xb-" + "1234567890-abcdefghij",
		miss: []string{
			"xo" + "xb-" + "short",
			"xo" + "xz-" + "1234567890-abcdefghij",
			"box-1234567890-abcdefghij",
		},
	},
	{
		kind:  KindSlackToken,
		match: "xa" + "pp-" + "1-A0123456789-abcdefghij",
		miss:  []string{"xa" + "pp-" + "short"},
	},
	{
		kind:  KindAnthropicKey,
		match: "sk-" + "ant-" + "api03-" + rep("a", 30),
		miss:  []string{"sk-" + "ant-" + "short", "task-ant-" + rep("a", 30)},
	},
	{
		kind:  KindOpenAIKey,
		match: "sk-" + "proj-" + rep("b", 40),
		miss:  []string{"sk-" + "proj-" + "short"},
	},
	{
		kind:  KindOpenAIKey,
		match: "sk-" + rep("c", 48),
		miss: []string{
			"sk-" + rep("c", 20),
			"sk-learn-is-a-hyphenated-phrase-with-many-words-in-it",
			"desk-" + rep("c", 48),
		},
	},
	{
		kind:  KindGoogleAPIKey,
		match: "AI" + "za" + rep("e", 35),
		miss:  []string{"AI" + "za" + rep("e", 34), "AI" + "zb" + rep("e", 35)},
	},
	{
		kind:  KindStripeKey,
		match: "sk_" + "live_" + rep("f", 24),
		miss: []string{
			"sk_" + "live_" + "short",
			"pk_" + "live_" + rep("f", 24), // a publishable key is public
			"sk_" + "other_" + rep("f", 24),
		},
	},
	{
		kind:  KindStripeKey,
		match: "rk_" + "test_" + rep("g", 20),
		miss:  []string{"rk_" + "test_" + "short"},
	},
	{
		kind:  KindJWT,
		match: "ey" + "J" + rep("a", 12) + "." + "ey" + "J" + rep("b", 12) + "." + rep("c", 12),
		miss: []string{
			"ey" + "J" + rep("a", 12) + ".notapayload." + rep("c", 12),
			"ey" + "J" + rep("a", 12),
			"version 1.2.3 of the tool",
			"example.com/path.with.dots",
		},
	},
	{
		kind:  KindCairnbookKey,
		match: auth.KeyPrefix + rep("g", 43),
		miss: []string{
			auth.KeyPrefix + rep("g", 42),
			"cairnbook_dir/config",
			"a cairn_ is a pile of stones",
		},
	},
	{
		kind:  KindCairnbookKey,
		match: auth.LegacyKeyPrefix + rep("h", 43),
		miss:  []string{auth.LegacyKeyPrefix + rep("h", 10), "cairn_dir"},
	},
}

// TestEachKindMatchesItsTruePositive checks that every pattern finds its example, as that kind,
// at the right byte range, inside surrounding text.
func TestEachKindMatchesItsTruePositive(t *testing.T) {
	for _, c := range cases {
		text := "before " + c.match + " after"
		got := Scan(text)
		if len(got) != 1 {
			t.Errorf("%s: %d findings in %q, want 1", c.kind, len(got), text)
			continue
		}
		f := got[0]
		if f.Kind != c.kind {
			t.Errorf("%s: kind = %s", c.kind, f.Kind)
		}
		if f.Start != len("before ") || f.End != len("before ")+len(c.match) {
			t.Errorf("%s: range [%d,%d), want [%d,%d)", c.kind, f.Start, f.End, len("before "), len("before ")+len(c.match))
		}
		if !Contains(text) {
			t.Errorf("%s: Contains is false for a text Scan found in", c.kind)
		}
	}
}

// TestEachKindLeavesItsNearMisses checks that text with the look of a credential, but short, in
// a different case or with another prefix, is not reported.
func TestEachKindLeavesItsNearMisses(t *testing.T) {
	for _, c := range cases {
		for _, miss := range c.miss {
			if got := Scan("see " + miss + " here"); len(got) != 0 {
				t.Errorf("%s near miss %q: found %v, want none", c.kind, miss, got)
			}
			if Contains(miss) {
				t.Errorf("%s near miss %q: Contains is true", c.kind, miss)
			}
		}
	}
}

// TestEveryKindIsCovered checks that the table above exercises each kind the package defines,
// so a new pattern cannot be added without a true positive and a near miss.
func TestEveryKindIsCovered(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range cases {
		if len(c.miss) == 0 {
			t.Errorf("%s: a case without a near miss", c.kind)
		}
		seen[c.kind] = true
	}
	for _, d := range detectors {
		if !seen[d.kind] {
			t.Errorf("kind %s has no case", d.kind)
		}
	}
}

// TestAnthropicKeyIsNotAlsoAnOpenAIKey checks the overlap rule: one stretch of text, one finding.
func TestAnthropicKeyIsNotAlsoAnOpenAIKey(t *testing.T) {
	got := Scan("sk-" + "ant-" + rep("a", 40))
	if len(got) != 1 || got[0].Kind != KindAnthropicKey {
		t.Errorf("findings = %v, want one anthropic-api-key", got)
	}
}

// TestSeveralFindingsComeInOrder checks that two different secrets in one text are both found,
// in order of position.
func TestSeveralFindingsComeInOrder(t *testing.T) {
	aws := "AKI" + "A" + "ABCDEFGHIJKLMNOP"
	gh := "gh" + "p_" + rep("a", 36)
	got := Scan("one " + gh + " two " + aws)
	if len(got) != 2 || got[0].Kind != KindGitHubToken || got[1].Kind != KindAWSAccessKey || got[0].Start >= got[1].Start {
		t.Errorf("findings = %v, want github-token then aws-access-key-id, in order", got)
	}
}

// TestMaskReplacesEveryFindingAndKeepsTheRest checks Mask for each kind: the match is gone, the kind
// is named in its place, the text around it is kept, and a scan of the result finds nothing.
func TestMaskReplacesEveryFindingAndKeepsTheRest(t *testing.T) {
	for _, c := range cases {
		got := Mask("before " + c.match + " after")
		want := "before <redacted: " + c.kind + "> after"
		if got != want {
			t.Errorf("%s: Mask = %q, want %q", c.kind, got, want)
		}
		if Contains(got) {
			t.Errorf("%s: the masked text still holds a finding", c.kind)
		}
	}
	for _, miss := range []string{"", "plain text", "the ghp_ prefix is what GitHub uses"} {
		if got := Mask(miss); got != miss {
			t.Errorf("Mask(%q) = %q, want it unchanged", miss, got)
		}
	}
}

// TestMaskCoversMoreMatchesThanOneScanReports checks the rescan: Scan stops at 100 matches of a
// kind, and Mask goes on until none is left.
func TestMaskCoversMoreMatchesThanOneScanReports(t *testing.T) {
	aws := "AKI" + "A" + "ABCDEFGHIJKLMNOP"
	got := Mask(rep(aws+" ", 250))
	if Contains(got) || strings.Contains(got, "AKI"+"A") {
		t.Errorf("a masked text of 250 keys still holds one: %.80q", got)
	}
}

// TestMaskFailsClosedPastThePassLimit checks the cap: 1200 matches of one kind need more passes
// than Mask allows, so the rest of the text is replaced by one truncation marker and no secret
// survives.
func TestMaskFailsClosedPastThePassLimit(t *testing.T) {
	aws := "AKI" + "A" + "ABCDEFGHIJKLMNOP"
	got := Mask("head " + rep(aws+" ", 1200))
	if Contains(got) || strings.Contains(got, "AKI"+"A") {
		t.Errorf("a masked text of 1200 keys still holds one: %.80q", got)
	}
	if !strings.HasSuffix(got, "<redacted: truncated>") {
		t.Errorf("no truncation marker at the end: %.80q", got[max(0, len(got)-80):])
	}
	if !strings.HasPrefix(got, "head ") {
		t.Errorf("text before the first finding was lost: %.40q", got)
	}
	if Contains("<redacted: truncated>") {
		t.Error("the truncation marker matches a pattern")
	}
}

// TestPlainTextAndEmptyTextFindNothing checks the ordinary cases: no findings, and no panic.
func TestPlainTextAndEmptyTextFindNothing(t *testing.T) {
	for _, text := range []string{"", "  ", "A plain learning about retry back-off, with a task id task-20261207-06."} {
		if got := Scan(text); got != nil {
			t.Errorf("Scan(%q) = %v, want nil", text, got)
		}
		if Contains(text) {
			t.Errorf("Contains(%q) = true", text)
		}
	}
}

// TestALargeTextIsScannedQuickly checks that a megabyte of near-miss text does not stall: the
// expressions are RE2, which runs in linear time.
func TestALargeTextIsScannedQuickly(t *testing.T) {
	text := rep("AKI"+"A"+"-sk-"+"ghp"+" ", 1<<17)
	if got := Scan(text); got != nil {
		t.Errorf("found %d in near-miss text, want none", len(got))
	}
}
