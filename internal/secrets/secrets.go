// Package secrets finds text that looks like a credential: an API key, a token or a private
// key. It is a pattern check, a net and not a control. It misses secrets that have no fixed
// shape (a password, a key a vendor has not given a prefix), and it matches innocent text now
// and then (a documentation example, a test fixture, a long random-looking identifier).
// Admin > Redact is the remedy for a secret that really leaked.
//
// The package answers where and what kind, never what. A Finding holds a kind and a byte
// range of the scanned text, and nothing of the matched text, so a caller that logs or returns
// a Finding cannot leak the secret by doing so.
package secrets

import (
	"regexp"
	"sort"
	"strings"

	"github.com/djm56/cairnbook/internal/auth"
)

// The kinds a Finding can have. They are stable words: a warning names the kind, and a test or
// a reader may match on it.
const (
	KindPrivateKey   = "private-key"
	KindAWSAccessKey = "aws-access-key-id"
	KindGitHubToken  = "github-token"
	KindSlackToken   = "slack-token"
	KindAnthropicKey = "anthropic-api-key"
	KindOpenAIKey    = "openai-api-key"
	KindGoogleAPIKey = "google-api-key"
	KindStripeKey    = "stripe-secret-key"
	KindJWT          = "jwt"
	KindCairnbookKey = "cairnbook-api-key"
)

// maxScannedPerKind bounds the matches Scan collects for one pattern.
const maxScannedPerKind = 100

// Finding is one match: its kind, and where it sits in the scanned text as byte offsets, Start
// inclusive and End exclusive. It carries none of the matched text.
type Finding struct {
	Kind  string
	Start int
	End   int
}

// pattern pairs a kind with the expression that finds it. When two matches overlap, Scan keeps
// the one that starts first, and at the same start the one from the earlier pattern in
// detectors, so an Anthropic key is not also reported as an OpenAI one.
type pattern struct {
	kind string
	re   *regexp.Regexp
}

// detectors is the list of patterns. Each is anchored on a fixed prefix and a minimum length,
// so ordinary words and short identifiers do not match.
var detectors = []pattern{
	// PEM header of any private key: RSA, EC, OPENSSH, ENCRYPTED, DSA, PGP ("PRIVATE KEY BLOCK").
	// A public key or a certificate header is not matched.
	{KindPrivateKey, regexp.MustCompile(`-----BEGIN (?:[A-Z0-9]+ )*PRIVATE KEY(?: BLOCK)?-----`)},
	// AWS access key id: a four-letter type prefix and sixteen upper-case letters or digits.
	// The closing boundary keeps a longer upper-case word from matching.
	{KindAWSAccessKey, regexp.MustCompile(`\b(?:AKIA|ASIA)[A-Z0-9]{16}\b`)},
	// GitHub personal, OAuth, user, server and refresh tokens, and fine-grained tokens.
	{KindGitHubToken, regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{36,})`)},
	// Slack bot, user, app, legacy, refresh and config tokens, and app-level tokens.
	{KindSlackToken, regexp.MustCompile(`\b(?:xox[abeoprs]-[0-9A-Za-z-]{10,}|xapp-[0-9]+-[0-9A-Za-z-]{10,})`)},
	{KindAnthropicKey, regexp.MustCompile(`\bsk-ant-[A-Za-z0-9_-]{20,}`)},
	// OpenAI project, service-account and admin keys, and the older plain form. The plain form
	// allows no hyphen, so a hyphenated phrase that begins "sk-" does not match.
	{KindOpenAIKey, regexp.MustCompile(`\bsk-(?:(?:proj|svcacct|admin)-[A-Za-z0-9_-]{32,}|[A-Za-z0-9]{32,})`)},
	{KindGoogleAPIKey, regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}`)},
	// Stripe secret and restricted keys. A publishable key (pk_) is public by design.
	{KindStripeKey, regexp.MustCompile(`\b(?:sk|rk)_(?:live|test)_[0-9A-Za-z]{16,}`)},
	// A signed JWT: a header and a payload (both start "eyJ", which is base64 of `{"`) and a
	// signature.
	{KindJWT, regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`)},
	// Cairnbook's own key: either prefix the server removes from its log (internal/server
	// handler.go keyPattern), then the 43 characters of a whole key. The log rule is wider
	// (any length) because it removes; this one warns, and a name such as cairn_dir is not a key.
	{KindCairnbookKey, regexp.MustCompile(`\b(?:` + regexp.QuoteMeta(auth.KeyPrefix) + `|` + regexp.QuoteMeta(auth.LegacyKeyPrefix) + `)[A-Za-z0-9_-]{43}`)},
}

// Scan returns every finding in text, in order of position. Findings never overlap: see
// pattern for which of two overlapping matches is kept. It returns nil when nothing matches.
// Each pattern is reported at most maxScannedPerKind times, which bounds the work on a large
// text full of one kind.
func Scan(text string) []Finding {
	var found []Finding
	for _, d := range detectors {
		for _, loc := range d.re.FindAllStringIndex(text, maxScannedPerKind) {
			found = append(found, Finding{Kind: d.kind, Start: loc[0], End: loc[1]})
		}
	}
	if len(found) < 2 {
		return found
	}
	// Order by position, and by pattern order at the same position, then drop any finding that
	// overlaps one already kept.
	order := map[string]int{}
	for i, d := range detectors {
		order[d.kind] = i
	}
	sort.SliceStable(found, func(i, j int) bool {
		if found[i].Start != found[j].Start {
			return found[i].Start < found[j].Start
		}
		return order[found[i].Kind] < order[found[j].Kind]
	})
	kept := found[:0]
	for _, f := range found {
		if n := len(kept); n > 0 && f.Start < kept[n-1].End {
			continue
		}
		kept = append(kept, f)
	}
	return kept
}

// maxMaskPasses bounds the rescans of Mask. Scan reports a kind at most maxScannedPerKind times, so a
// text with more matches of one kind than that needs another pass; ten passes cover a thousand.
const maxMaskPasses = 10

// Mask returns text with every finding of Scan replaced by "<redacted: kind>", where kind is the
// Finding's Kind. The marker holds none of the matched text and matches no pattern, so a second
// scan of the result finds nothing it has already replaced. Text with no finding is returned as it is.
// Mask fails closed: it rescans at most maxMaskPasses times, and if a finding is still left after
// the last pass (a text with more than about a thousand matches of one kind) it replaces everything
// from the first remaining finding to the end of the text with the single marker
// "<redacted: truncated>", which matches no pattern. No finding of Scan survives in the result.
// Like Scan it is a net, not a control: a secret with no fixed shape is left in.
func Mask(text string) string {
	for pass := 0; pass < maxMaskPasses; pass++ {
		found := Scan(text)
		if len(found) == 0 {
			return text
		}
		var b strings.Builder
		at := 0
		for _, f := range found { // in order of position, and never overlapping
			b.WriteString(text[at:f.Start])
			b.WriteString("<redacted: " + f.Kind + ">")
			at = f.End
		}
		b.WriteString(text[at:])
		text = b.String()
	}
	// The passes ran out. Anything still found is dropped with all that follows it, so the cap
	// can never hand back an unmasked secret.
	if found := Scan(text); len(found) > 0 {
		return text[:found[0].Start] + "<redacted: truncated>"
	}
	return text
}

// Contains reports whether text holds at least one finding.
func Contains(text string) bool {
	for _, d := range detectors {
		if d.re.MatchString(text) {
			return true
		}
	}
	return false
}
