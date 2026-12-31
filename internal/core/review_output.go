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

// MaxReasonRunes is the longest reason a recommendation may carry, in runes. It is the cap
// LearningRecommend enforces (maxReasonRunes), exported so that tests can hold the review's
// rubric and output schema to the same number.
const MaxReasonRunes = maxReasonRunes

// maxReviewOutputBytes bounds the provider's reply before it is parsed, so that a runaway reply
// is refused and not decoded.
const maxReviewOutputBytes = 1 << 20

// ReviewEvidence is what the server supplied to the model for one learning: the only ids the
// model's entry for that learning may cite or name as its replacement.
type ReviewEvidence struct {
	Directives []string
	Learnings  []int64
	Tasks      []string
}

// ReviewTarget is one learning put to the review, with the evidence supplied for it. The
// evidence is held for each learning, so a cite that is in another learning's evidence is still
// refused.
type ReviewTarget struct {
	LearningID int64
	Evidence   ReviewEvidence
}

// ReviewFault is one reason the provider's output was refused. LearningID is the entry's
// learning id, or 0 when the fault is in the response as a whole (malformed JSON, too large).
//
// Some fault messages quote text the model wrote: the decoder's error (a key of the reply), the
// verdict, a directive code and a task id (each clipped, but not checked for secrets). The review run
// (internal/reviewrun) decides that no Message is stored or logged: a run row holds the number of faults
// and nothing of what they say, because the text is model output, not Cairnbook's own wording, and the
// model was given the project's learnings and close records.
type ReviewFault struct {
	LearningID int64
	Message    string
}

// ReviewEntry is a validated suggestion, ready for ReviewRecommend, which writes it through the same
// checks as LearningRecommend. Its verdict, cites and superseded-by id have passed every check here.
type ReviewEntry struct {
	LearningID   int64
	Verdict      Suggestion
	Reason       string
	Cites        Cites
	SupersededBy *int64
}

// ReviewResult is what ValidateReviewOutput found.
type ReviewResult struct {
	// Entries holds the validated suggestions, in the model's order. It is empty whenever Faults
	// is not: see ValidateReviewOutput for the whole-response rule.
	Entries []ReviewEntry
	// Faults lists every refused entry, or the one fault in the response as a whole.
	Faults []ReviewFault
	// Missing lists the targets the output gave no entry for. It is not a fault: those
	// learnings get no suggestion in this run and are put to the review again in the next.
	Missing []int64
}

// OK reports whether the output was accepted: no fault, so Entries may be written.
func (r ReviewResult) OK() bool { return len(r.Faults) == 0 }

// ValidateReviewOutput checks the provider's raw reply against targets, the learnings put to the
// review and the evidence supplied for each, and returns what may be written. It never relies on
// the provider having followed review.OutputSchema: every rule is checked here (CONTRACT item 97).
// It writes nothing and makes no call.
//
// targets and the evidence in them must come through SplitHeldBack and the secret check of the
// evidence (ReviewInputs does both): a learning held back is never a target, and no text of the
// evidence that matched a secret pattern is in the input the model saw. This function checks the ids
// a reply cites against the evidence it is given; it does not look at any text, so it cannot make a
// target or its evidence safe.
//
// A reply is refused when it is not one JSON document of the schema's shape (unknown or
// misspelled fields, trailing data and a reply over 1 MiB included), or has no entries array
// (null, {} and {"entries":null}; an empty array is accepted). An entry is refused when:
//   - it lacks a required field: learning_id, verdict, reason or cites, or a list in cites
//     (a key that is absent or null). superseded_by is optional, as in the schema;
//   - its learning id is not one of targets, or another entry already has it (a duplicate);
//   - its verdict is not one of Verdicts();
//   - its reason is blank or over MaxReasonRunes runes;
//   - a cited directive code, learning id or task id is malformed or is not in that learning's
//     evidence;
//   - the verdict is supersede and superseded_by is missing, is the learning itself, or is not
//     in that learning's evidence; or superseded_by is set with any other verdict.
//
// The whole-response rule: if any entry is refused, or the reply is malformed, nothing is
// accepted. Entries is empty and Faults lists every fault found, so a run records why. This is
// CONTRACT item 97 ("nothing from that output is written"), and it is the safer side of the
// trade: a model that breaks the schema once cannot be trusted for the rest of that reply, and
// the cost of refusing is only that the learnings are put to the review again in the next run
// (a learning with no suggestion keeps its input hash unchanged). An entry is never partly
// accepted, and a good entry is never written beside a bad one.
//
// An output with an entry for only some of the targets is not a fault; the rest are in Missing.
func ValidateReviewOutput(targets []ReviewTarget, raw []byte) ReviewResult {
	if len(raw) > maxReviewOutputBytes {
		return refusedReview(ReviewFault{Message: fmt.Sprintf("the output is %d bytes: the most accepted is %d", len(raw), maxReviewOutputBytes)})
	}
	var out review.Output
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil {
		// The decoder's message can quote a key of the reply, so it is clipped.
		return refusedReview(ReviewFault{Message: "the output is not valid JSON of the review schema: " + clip(err.Error(), 200)})
	}
	if _, err := dec.Token(); err != io.EOF {
		return refusedReview(ReviewFault{Message: "the output holds more than one JSON document"})
	}
	// null, {} and {"entries":null} all leave Entries nil; a present array, even empty, is not nil.
	if out.Entries == nil {
		return refusedReview(ReviewFault{Message: "the output has no entries array"})
	}
	// Key presence cannot be read from the typed decode (a missing key and a zero value look the
	// same), so the keys are read again. The reply is known to be one valid document by now.
	var keys struct {
		Entries []map[string]json.RawMessage `json:"entries"`
	}
	if err := json.Unmarshal(raw, &keys); err != nil || len(keys.Entries) != len(out.Entries) {
		return refusedReview(ReviewFault{Message: "the output is not valid JSON of the review schema"})
	}

	byID := make(map[int64]ReviewEvidence, len(targets))
	for _, t := range targets {
		byID[t.LearningID] = t.Evidence
	}
	var res ReviewResult
	seen := make(map[int64]bool, len(out.Entries))
	for i, e := range out.Entries {
		ev, known := byID[e.LearningID]
		msg := missingReviewField(keys.Entries[i])
		if msg == "" {
			msg = checkReviewEntry(e, ev, known, seen[e.LearningID])
		}
		if msg != "" {
			res.Faults = append(res.Faults, ReviewFault{LearningID: e.LearningID, Message: msg})
		}
		// A fault does not stop the later entries being checked, so every fault of the reply
		// is listed.
		seen[e.LearningID] = true
		res.Entries = append(res.Entries, ReviewEntry{
			LearningID: e.LearningID, Verdict: Suggestion(e.Verdict), Reason: e.Reason,
			Cites:        Cites{Directives: e.Cites.Directives, Learnings: e.Cites.Learnings, Tasks: e.Cites.Tasks},
			SupersededBy: e.SupersededBy,
		})
	}
	if len(res.Faults) > 0 {
		res.Entries = nil
		return res
	}
	for _, t := range targets {
		if !seen[t.LearningID] {
			res.Missing = append(res.Missing, t.LearningID)
		}
	}
	return res
}

// refusedReview is the result for a reply refused as a whole.
func refusedReview(f ReviewFault) ReviewResult {
	return ReviewResult{Faults: []ReviewFault{f}}
}

// missingReviewField returns the fault for an entry that lacks a field the schema requires
// (learning_id, verdict, reason and cites, and the three lists in cites), or "" when all are
// there. A key that is present and null counts as missing. superseded_by is optional: absent and
// null both mean none. fields holds the entry's keys as the reply wrote them.
func missingReviewField(fields map[string]json.RawMessage) string {
	absent := func(m map[string]json.RawMessage, k string) bool {
		v, ok := m[k]
		return !ok || string(bytes.TrimSpace(v)) == "null"
	}
	for _, k := range []string{"learning_id", "verdict", "reason", "cites"} {
		if absent(fields, k) {
			return fmt.Sprintf("the entry has no %s", k)
		}
	}
	var cites map[string]json.RawMessage
	if err := json.Unmarshal(fields["cites"], &cites); err != nil {
		return "cites is not an object"
	}
	for _, k := range []string{"directives", "learnings", "tasks"} {
		if absent(cites, k) {
			return fmt.Sprintf("cites has no %s", k)
		}
	}
	return ""
}

// checkReviewEntry returns why entry e is refused, or "" when it is good. known says whether e's
// learning id is one of the targets, ev is that target's evidence, and duplicate says an earlier
// entry had the same id. The first failing rule is the one reported.
func checkReviewEntry(e review.Entry, ev ReviewEvidence, known, duplicate bool) string {
	switch {
	case !known:
		return "the learning id is not one of the learnings put to the review"
	case duplicate:
		return "a second entry for the same learning"
	case !validSuggestion(Suggestion(e.Verdict)):
		return fmt.Sprintf("the verdict %q is not one of %v", clip(e.Verdict, 40), Verdicts())
	case blank(e.Reason):
		return "the reason is blank"
	case utf8.RuneCountInString(e.Reason) > MaxReasonRunes:
		return fmt.Sprintf("the reason is %d characters: the most accepted is %d", utf8.RuneCountInString(e.Reason), MaxReasonRunes)
	}
	cites := Cites{Directives: e.Cites.Directives, Learnings: e.Cites.Learnings, Tasks: e.Cites.Tasks}
	if err := checkCites(cites); err != nil {
		return "cites: " + clip(err.Error(), 200)
	}
	for _, d := range cites.Directives {
		if !slices.Contains(ev.Directives, d) {
			return fmt.Sprintf("cites directive %s, which is not in the evidence supplied for this learning", clip(d, 40))
		}
	}
	for _, id := range cites.Learnings {
		if !slices.Contains(ev.Learnings, id) {
			return fmt.Sprintf("cites learning %d, which is not in the evidence supplied for this learning", id)
		}
	}
	for _, t := range cites.Tasks {
		if !slices.Contains(ev.Tasks, t) {
			return fmt.Sprintf("cites task %s, which is not in the evidence supplied for this learning", clip(t, 40))
		}
	}
	supersede := Suggestion(e.Verdict) == SuggestSupersede
	switch {
	case supersede && e.SupersededBy == nil:
		return "the verdict is supersede and superseded_by is missing"
	case !supersede && e.SupersededBy != nil:
		return "superseded_by is set with a verdict other than supersede"
	case supersede && *e.SupersededBy == e.LearningID:
		return "a learning cannot be superseded by itself"
	case supersede && !slices.Contains(ev.Learnings, *e.SupersededBy):
		return fmt.Sprintf("superseded_by names learning %d, which is not in the evidence supplied for this learning", *e.SupersededBy)
	}
	return ""
}

// clip returns s cut to at most n runes, with "..." after a cut one. A fault message holds text
// the model wrote, so it is bounded before it is recorded.
func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "..."
}
