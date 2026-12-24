package core

import (
	"fmt"

	"github.com/djm56/cairnbook/internal/secrets"
)

// CodePossibleSecret is the Code of a Warning raised by the secret pattern check.
const CodePossibleSecret = "possible_secret"

// maxWarnings caps the warnings one write returns, so a text full of keys cannot make a
// response without bound. The first ones are the ones kept.
const maxWarnings = 20

// Warning is a note an answer carries next to its result: the call succeeded, and something
// in it deserves a look (CONTRACT §9 item 109, proposed). It is not an error and it changes
// nothing that was written.
//
// A warning from the secret pattern check names the field and the kind of credential the text
// looks like, and never the text itself, so a warning is safe to log and to show. Pattern
// checks miss things and match innocent text; see the package secrets.
type Warning struct {
	// Code is the class of warning: CodePossibleSecret for the secret pattern check.
	Code string `json:"code"`
	// Field names where it was found, as the request spells it: "body", "lessons[2].why".
	Field string `json:"field"`
	// Kind is the kind of credential the text looks like, one of the secrets.Kind words.
	Kind string `json:"kind"`
	// Message is the sentence a person or an agent reads. It names Field and Kind only.
	Message string `json:"message"`
}

// textField is one free-text field of a write, to be checked: its name as the request spells it,
// and its text.
type textField struct {
	name string
	text string
}

// secretWarnings checks each field for text that looks like a credential, and returns one
// warning for each field and kind that matches, in the order the fields are given. It returns
// nil when nothing matches. It reads the text and keeps none of it: a Warning holds the field
// and the kind, and the position the detector reports is dropped.
//
// Call it after the write has committed, with the request's own text. The check never refuses
// a write and never changes one (operator decision, 2026-12-24: warn, and hold a learning back
// from the AI review).
func secretWarnings(fields ...textField) []Warning {
	var out []Warning
	for _, f := range fields {
		if f.text == "" {
			continue
		}
		seen := map[string]bool{}
		for _, hit := range secrets.Scan(f.text) {
			if seen[hit.Kind] {
				continue
			}
			seen[hit.Kind] = true
			if len(out) == maxWarnings {
				return out
			}
			out = append(out, Warning{
				Code: CodePossibleSecret, Field: f.name, Kind: hit.Kind,
				Message: fmt.Sprintf("%s looks like it holds a secret (%s). It was saved as written. If it is a real secret, "+
					"rotate it, and ask an admin to remove it from the data with Admin > Redact. This check is a net: it misses "+
					"secrets and it can match text that is not one.", f.name, hit.Kind),
			})
		}
	}
	return out
}

// numbered names item i (counting from 0) of a list field as the contract numbers it, from 1:
// numbered("lessons", 0, "text") is "lessons[1].text".
func numbered(list string, i int, sub string) string {
	return fmt.Sprintf("%s[%d].%s", list, i+1, sub)
}

// learningFields are the free-text fields of a learning that the secret check reads.
func learningFields(l Learning) []textField {
	return []textField{
		{"title", l.Title}, {"body", l.Body}, {"target", l.Target},
		{"rationale", l.Rationale}, {"example", l.Example},
	}
}

// HeldBack reports whether a learning's text matches a secret pattern, which holds it back from
// the AI review (PLAN M6.8 item 5, DESIGN §8.1). Whether it was held back is computed from the
// text each time, so nothing is stored, and the answer follows the pattern list as it stands.
// The status is not looked at: the review reads proposed learnings, and the caller picks those.
//
// It is a net, not the control: a learning the check misses is still read by the review, which
// is opt-in per project (DESIGN §8.1).
func HeldBack(l Learning) bool {
	for _, f := range learningFields(l) {
		if secrets.Contains(f.text) {
			return true
		}
	}
	return false
}

// SplitHeldBack splits learnings into those the AI review may read and those held back, each
// in the order given. The review's input must come through it (or HeldBack).
func SplitHeldBack(ls []Learning) (kept, held []Learning) {
	for _, l := range ls {
		if HeldBack(l) {
			held = append(held, l)
		} else {
			kept = append(kept, l)
		}
	}
	return kept, held
}

// learningWarnings checks the text of a learning an agent wrote: title, body, target, rationale
// and example.
func learningWarnings(l Learning) []Warning {
	return secretWarnings(learningFields(l)...)
}
