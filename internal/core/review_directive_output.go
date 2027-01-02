package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"unicode/utf8"

	"github.com/djm56/cairnbook/internal/review"
)

// ReviewDirectiveTarget is one directive put to the directive review, with the evidence supplied for it: the
// codes of the directives in force that the model was given in this call (at most 12 of ReviewDirectiveInputs.InForce,
// chosen by the run; not necessarily all of them). A reply may cite, and merge into, only those.
type ReviewDirectiveTarget struct {
	Code     string
	Evidence []string
}

// ReviewDirectiveResult is what ValidateReviewDirectiveOutput found.
type ReviewDirectiveResult struct {
	// Entries holds the validated suggestions, in the model's order. It is empty whenever Faults is not.
	Entries []ReviewDirectiveEntry
	// Faults lists every refused entry, or the one fault in the response as a whole. A fault's LearningID is 0 and
	// its message may quote model text (clipped), so the run stores none of it, as for a learning's reply.
	Faults []ReviewFault
	// Missing lists the directive codes the output gave no entry for. It is not a fault: those directives get no
	// suggestion in this run and are put to the review again in the next.
	Missing []string
}

// OK reports whether the output was accepted: no fault, so Entries may be written.
func (r ReviewDirectiveResult) OK() bool { return len(r.Faults) == 0 }

// ValidateReviewDirectiveOutput checks the provider's raw reply to a directive review against targets, the
// directives put to it and the evidence supplied for each, and returns what may be written. It never relies on the
// provider having followed review.DirectiveOutputSchema: every rule is checked here (CONTRACT item 97). It writes
// nothing and makes no call.
//
// A reply is refused when it is not one JSON document of the schema's shape (unknown or misspelled fields,
// trailing data and a reply over 1 MiB included), or has no entries array (an empty array is accepted). An entry is
// refused when:
//   - it lacks a required field: code, verdict, reason or cites, or the directives list in cites (a key that is
//     absent or null). merge_into is optional;
//   - its code is not one of targets, or another entry already has it;
//   - its verdict is not one of DirectiveSuggestions();
//   - its reason is blank or over MaxReasonRunes runes;
//   - a cited code is malformed, is named more than maxCites times, or is not in that directive's evidence;
//   - the verdict is merge and merge_into is missing, is the directive itself, is malformed or is not in that
//     directive's evidence; or merge_into is set with any other verdict.
//
// The whole-response rule of ValidateReviewOutput holds: if any entry is refused, or the reply is malformed,
// nothing is accepted, Entries is empty and Faults lists every fault found. An entry for only some of the targets is
// not a fault; the rest are in Missing.
func ValidateReviewDirectiveOutput(targets []ReviewDirectiveTarget, raw []byte) ReviewDirectiveResult {
	refuse := func(msg string) ReviewDirectiveResult {
		return ReviewDirectiveResult{Faults: []ReviewFault{{Message: msg}}}
	}
	if len(raw) > maxReviewOutputBytes {
		return refuse(fmt.Sprintf("the output is %d bytes: the most accepted is %d", len(raw), maxReviewOutputBytes))
	}
	var out review.DirectiveOutput
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil {
		// The decoder's message can quote a key of the reply, so it is clipped.
		return refuse("the output is not valid JSON of the directive review schema: " + clip(err.Error(), 200))
	}
	if _, err := dec.Token(); err != io.EOF {
		return refuse("the output holds more than one JSON document")
	}
	if out.Entries == nil {
		return refuse("the output has no entries array")
	}
	// Key presence cannot be read from the typed decode, so the keys are read again.
	var keys struct {
		Entries []map[string]json.RawMessage `json:"entries"`
	}
	if err := json.Unmarshal(raw, &keys); err != nil || len(keys.Entries) != len(out.Entries) {
		return refuse("the output is not valid JSON of the directive review schema")
	}

	byCode := make(map[string][]string, len(targets))
	for _, t := range targets {
		byCode[t.Code] = t.Evidence
	}
	var res ReviewDirectiveResult
	seen := make(map[string]bool, len(out.Entries))
	for i, e := range out.Entries {
		ev, known := byCode[e.Code]
		msg := missingDirectiveField(keys.Entries[i])
		if msg == "" {
			msg = checkReviewDirectiveEntry(e, ev, known, seen[e.Code])
		}
		if msg != "" {
			res.Faults = append(res.Faults, ReviewFault{Message: fmt.Sprintf("entry %d: %s", i+1, msg)})
		}
		seen[e.Code] = true
		res.Entries = append(res.Entries, ReviewDirectiveEntry{
			Code: e.Code, Verdict: DirectiveSuggestion(e.Verdict), MergeInto: e.MergeInto, Reason: e.Reason,
			Cites: Cites{Directives: e.Cites.Directives, Learnings: []int64{}, Tasks: []string{}},
		})
	}
	if len(res.Faults) > 0 {
		res.Entries = nil
		return res
	}
	for _, t := range targets {
		if !seen[t.Code] {
			res.Missing = append(res.Missing, t.Code)
		}
	}
	return res
}

// missingDirectiveField returns the fault for an entry that lacks a field the schema requires (code, verdict,
// reason and cites, and the directives list in cites), or "" when all are there. A key that is present and null
// counts as missing. merge_into is optional. fields holds the entry's keys as the reply wrote them.
func missingDirectiveField(fields map[string]json.RawMessage) string {
	absent := func(m map[string]json.RawMessage, k string) bool {
		v, ok := m[k]
		return !ok || string(bytes.TrimSpace(v)) == "null"
	}
	for _, k := range []string{"code", "verdict", "reason", "cites"} {
		if absent(fields, k) {
			return fmt.Sprintf("the entry has no %s", k)
		}
	}
	var cites map[string]json.RawMessage
	if err := json.Unmarshal(fields["cites"], &cites); err != nil {
		return "cites is not an object"
	}
	if absent(cites, "directives") {
		return "cites has no directives"
	}
	return ""
}

// checkReviewDirectiveEntry returns why entry e is refused, or "" when it is good. known says whether e's code is
// one of the targets, ev is that target's evidence, and duplicate says an earlier entry had the same code. The
// first failing rule is the one reported.
func checkReviewDirectiveEntry(e review.DirectiveEntry, ev []string, known, duplicate bool) string {
	switch {
	case !known:
		return fmt.Sprintf("the code %s is not one of the directives put to the review", clip(e.Code, 40))
	case duplicate:
		return "a second entry for the same directive"
	case !validDirectiveSuggestion(DirectiveSuggestion(e.Verdict)):
		return fmt.Sprintf("the verdict %q is not one of %v", clip(e.Verdict, 40), DirectiveSuggestions())
	case blank(e.Reason):
		return "the reason is blank"
	case utf8.RuneCountInString(e.Reason) > MaxReasonRunes:
		return fmt.Sprintf("the reason is %d characters: the most accepted is %d", utf8.RuneCountInString(e.Reason), MaxReasonRunes)
	}
	if err := checkCites(Cites{Directives: e.Cites.Directives}); err != nil {
		return "cites: " + clip(err.Error(), 200)
	}
	for _, d := range e.Cites.Directives {
		if !slices.Contains(ev, d) {
			return fmt.Sprintf("cites directive %s, which is not in the evidence supplied for this directive", clip(d, 40))
		}
	}
	merge := DirectiveSuggestion(e.Verdict) == SuggestMerge
	switch {
	case merge && e.MergeInto == "":
		return "the verdict is merge and merge_into is missing"
	case !merge && e.MergeInto != "":
		return "merge_into is set with a verdict other than merge"
	case merge && !ValidDirectiveCode(e.MergeInto):
		return fmt.Sprintf("merge_into %s is not a directive code", clip(e.MergeInto, 40))
	case merge && e.MergeInto == e.Code:
		return "a directive cannot be merged into itself"
	case merge && !slices.Contains(ev, e.MergeInto):
		return fmt.Sprintf("merge_into names directive %s, which is not in the evidence supplied for this directive", e.MergeInto)
	}
	return ""
}
