// Package review holds what the AI review (PLAN M6.8, CONTRACT §9 items 95 to 98) shares with the
// plugin's /review-learnings command, so the two cannot drift apart.
//
// It holds the rubric, the output schema the provider is asked to follow, and the Provider
// interface with the types of its reply (output.go). Core validates that reply
// (core.ValidateReviewOutput, M6.8 item 6 cut c); nothing here checks it. provider.go holds the two
// HTTP clients (the Anthropic Messages API and an OpenAI-compatible Chat Completions endpoint) behind
// the Completer interface; they send through internal/outbound only. The package must never
// import internal/core, nor a path to LearningDecide or DirectiveRatify (item 95): it only
// suggests. Its tests import nothing from internal/core either; the checks that tie the rubric
// and the schema to core (every verdict, the reason length) are external tests in internal/core.
package review

import _ "embed"

// Rubric is the rule text the reviewer judges a proposed learning by: one line for each verdict
// (accept, reject, supersede, defer), as a Markdown list, then a blank line and the "- Rule: "
// lines for what to cite and how long a reason may be. The source of truth is rubric.md in
// this folder, embedded at build time. The plugin's command file
// plugins/claude-code/commands/review-learnings.md carries the same lines (a go:embed cannot
// reach a parent folder, so the copy lives there and not here); TestRubricIsInThePluginCommand
// fails when the two differ. To change a rule, edit rubric.md and the plugin command together.
// A rule is never copied into Go.
//
//go:embed rubric.md
var Rubric string

// DirectiveRubric is the rule text the reviewer judges a directive in force by (PLAN M6.8 item 7): one line for
// each verdict (reaffirm, retire, merge, reword), as a Markdown list, then a blank line and the "- Rule: "
// lines. The source is directive_rubric.md in this folder. Unlike Rubric it has no copy in the plugin: the
// plugin has no tool that records a suggestion on a directive, so only the server's review reads it.
//
//go:embed directive_rubric.md
var DirectiveRubric string
