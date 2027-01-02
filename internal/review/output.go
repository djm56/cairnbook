package review

import (
	"context"
	_ "embed"
)

// OutputSchema is the JSON Schema text the provider is asked to follow: one entry for each
// learning, holding its id, verdict, reason, cited ids and superseded-by id (which may be left
// out or null unless the verdict is supersede), and optionally directive proposals for groups of
// lessons that say one thing (M6.8 item 6, cut (e)). The source is
// output_schema.json in this folder, embedded at build time, so that a later cut can send it to
// a provider as it stands.
//
// The schema is a request, not a check. Support for it differs between providers, so core
// validates every field itself (core.ValidateReviewOutput) and never relies on the provider to
// have enforced it. The verdict list and the reason length in it are held equal to core's by
// tests in internal/core, as are the scope list and the text budget of a proposal, since this package
// cannot import core (CONTRACT item 95).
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

// ProposalEvidence is what a directive proposal comes from: the learnings and tasks of its group. It has
// the shape of core.Evidence, and is a separate type only because this package must not import core.
type ProposalEvidence struct {
	Learnings []int64  `json:"learnings"`
	Tasks     []string `json:"tasks"`
}

// Proposal is a directive the provider drafts from lessons that repeat in the project, as it returns it. The
// fields are those of core.DirectiveProposeRequest, without the example. Nothing in it is trusted until core
// validates it: Scope is a plain string, and Role is empty unless the scope is agent.
type Proposal struct {
	Scope         string           `json:"scope"`
	Role          string           `json:"role"`
	Title         string           `json:"title"`
	AppliesWhen   string           `json:"applies_when"`
	Rule          string           `json:"rule"`
	Rationale     string           `json:"rationale"`
	ReviewerCheck string           `json:"reviewer_check"`
	Evidence      ProposalEvidence `json:"evidence"`
}

// Output is the whole JSON document the provider returns. DirectiveProposals may be absent, null or empty:
// the model drafts one only for a group of lessons that say one thing.
type Output struct {
	Entries            []Entry    `json:"entries"`
	DirectiveProposals []Proposal `json:"directive_proposals"`
}

// DirectiveOutputSchema is the JSON Schema text the provider is asked to follow for a call that reviews
// directives in force (PLAN M6.8 item 7): one entry for each directive code to review, holding its code, verdict,
// merge-into code (only for the verdict merge), reason and the directive codes it cites. The source is
// directive_output_schema.json in this folder. Like OutputSchema it is a request and not a check: core validates
// every field (core.ValidateDirectiveReviewOutput), and tests in internal/core hold the verdict list and the reason
// length in it equal to core's.
//
//go:embed directive_output_schema.json
var DirectiveOutputSchema string

// DirectiveCites names the directives a directive entry's reason rests on. A directive review is given no
// learning and no task, so there is nothing else to cite.
type DirectiveCites struct {
	Directives []string `json:"directives"`
}

// DirectiveEntry is one directive's suggestion as the provider returns it. Nothing in it is trusted until core
// validates it: Verdict is a plain string for that reason, and MergeInto is empty unless the verdict is merge.
type DirectiveEntry struct {
	Code      string         `json:"code"`
	Verdict   string         `json:"verdict"`
	MergeInto string         `json:"merge_into"`
	Reason    string         `json:"reason"`
	Cites     DirectiveCites `json:"cites"`
}

// DirectiveOutput is the whole JSON document the provider returns for a directive review.
type DirectiveOutput struct {
	Entries []DirectiveEntry `json:"entries"`
}

// Request is what a provider is given for one review call. The model gets no tools: everything
// it may rely on is in Input.
type Request struct {
	// Directives is set for a call that reviews directives in force and not proposed learnings: Prompt then
	// frames the system text for directives. Rubric and Schema are then DirectiveRubric and DirectiveOutputSchema.
	Directives bool
	// Rubric is the rule text the reviewer judges by (Rubric, rubric.md).
	Rubric string
	// Schema is the JSON Schema the reply must match (OutputSchema).
	Schema string
	// Input is the learnings and the evidence the server gathered for each, as the caller
	// encoded them. The review run (internal/reviewrun) encodes it.
	Input string
	// MaxReplyTokens is the limit on the reply, in tokens. 0 leaves it to the provider adapter's default.
	MaxReplyTokens int
}

// Response is a provider's reply: the model's text, which should be one JSON document matching
// OutputSchema. It is raw and unchecked. InputTokens and OutputTokens are the counts the provider
// reported, 0 when it reported none; the run counts them as spend.
type Response struct {
	Text                      string
	InputTokens, OutputTokens int
}

// Provider is the one call the review makes to a model. A real implementation sits behind the outbound
// client of M6.8 item 2 (NewProvider adapts a Completer, provider.go); tests use a fake that makes no network
// call. A provider returns an error only for a failed call; a reply that is wrong is core's to reject. When
// a call fails after the provider has read the request, the returned Response still carries the token counts
// the provider reported, with no text, so the run can count what the call cost: ErrRefused, ErrTruncated and
// ErrBadReply carry counts, and a transport or status error carries none.
//
// The bound on a reply is on the text an implementation hands back. An implementation reads at most
// MaxProviderBody (2 MiB) of the response body, which leaves room for the provider's envelope, so that a
// runaway reply is never held in memory whole; the text inside it is what the run gives core, and
// core.ValidateReviewOutput refuses text over 1 MiB by its size, before it parses a byte. So the bound that
// reaches core is 1 MiB of text, and the bound on what is read is 2 MiB of body. Core's cap is checked only
// after the text is in hand and cannot limit the read, which is why the implementation limits it.
type Provider interface {
	Review(ctx context.Context, req Request) (Response, error)
}

// NewRequest builds the Request for input, with the embedded rubric and schema.
func NewRequest(input string) Request {
	return Request{Rubric: Rubric, Schema: OutputSchema, Input: input}
}

// NewDirectiveRequest builds the Request for a call that reviews directives in force, for input, with the embedded
// directive rubric and schema.
func NewDirectiveRequest(input string) Request {
	return Request{Directives: true, Rubric: DirectiveRubric, Schema: DirectiveOutputSchema, Input: input}
}

// Prompt turns a Request into the two texts a chat model takes: the system text, which holds the role, the
// rubric and the schema, and the user text, which is the input. The framing is the protocol only (what to
// reply with); every rule the reviewer judges by is in the rubric, so the plugin's command and the server's
// review cannot drift apart (item 4).
func Prompt(req Request) (system, user string) {
	if req.Directives {
		system = "You review the directives in force of a software project. You only suggest: a person decides.\n\n" +
			"Judge each directive listed in to_review by these rules:\n\n" + req.Rubric + "\n" +
			"Reply with one JSON document that matches this JSON Schema, and nothing else: no code fence, and no text before or after it.\n\n" +
			req.Schema
		return system, req.Input
	}
	system = "You review the proposed learnings of a software project. You only suggest: a person decides.\n\n" +
		"Judge each learning by these rules:\n\n" + req.Rubric + "\n" +
		"Reply with one JSON document that matches this JSON Schema, and nothing else: no code fence, and no text before or after it.\n\n" +
		req.Schema
	return system, req.Input
}
