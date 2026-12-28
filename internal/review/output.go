package review

import (
	"context"
	_ "embed"
)

// OutputSchema is the JSON Schema text the provider is asked to follow: one entry for each
// learning, holding its id, verdict, reason, cited ids and superseded-by id (which may be left
// out or null unless the verdict is supersede). The source is
// output_schema.json in this folder, embedded at build time, so that a later cut can send it to
// a provider as it stands.
//
// The schema is a request, not a check. Support for it differs between providers, so core
// validates every field itself (core.ValidateReviewOutput) and never relies on the provider to
// have enforced it. The verdict list and the reason length in it are held equal to core's by
// tests in internal/core, since this package cannot import core (CONTRACT item 95).
//
//go:embed output_schema.json
var OutputSchema string

// Cites names what an entry's reason rests on. It has the shape of core.Cites, and is a separate
// type only because this package must not import core.
type Cites struct {
	Directives []string `json:"directives"`
	Learnings  []int64  `json:"learnings"`
	Tasks      []string `json:"tasks"`
}

// Entry is one learning's suggestion as the provider returns it. Nothing in it is trusted until
// core validates it: Verdict is a plain string for that reason, and SupersededBy is nil unless
// the verdict is supersede.
type Entry struct {
	LearningID   int64  `json:"learning_id"`
	Verdict      string `json:"verdict"`
	Reason       string `json:"reason"`
	Cites        Cites  `json:"cites"`
	SupersededBy *int64 `json:"superseded_by"`
}

// Output is the whole JSON document the provider returns.
type Output struct {
	Entries []Entry `json:"entries"`
}

// Request is what a provider is given for one review call. The model gets no tools: everything
// it may rely on is in Input.
type Request struct {
	// Rubric is the rule text the reviewer judges by (Rubric, rubric.md).
	Rubric string
	// Schema is the JSON Schema the reply must match (OutputSchema).
	Schema string
	// Input is the learnings and the evidence the server gathered for each, as the caller
	// encoded them. The encoding belongs to the cut that gathers the evidence.
	Input string
}

// Response is a provider's reply: the model's text, which should be one JSON document matching
// OutputSchema. It is raw and unchecked.
type Response struct {
	Text string
}

// Provider is the one call the review makes to a model. A real implementation (a later cut) sits
// behind the outbound client of M6.8 item 2; tests use a fake that makes no network call. A
// provider returns an error only for a failed call; a reply that is wrong is core's to reject.
//
// An implementation must bound the reply before it returns it: read at most 1 MiB + 1 byte of the
// response body (for example through io.LimitReader), so that a runaway reply is never held in
// memory whole, and a reply over 1 MiB still reaches core, which refuses it by its size. Core's
// own cap is checked only after the text is in hand and cannot limit the read.
type Provider interface {
	Review(ctx context.Context, req Request) (Response, error)
}

// NewRequest builds the Request for input, with the embedded rubric and schema.
func NewRequest(input string) Request {
	return Request{Rubric: Rubric, Schema: OutputSchema, Input: input}
}
