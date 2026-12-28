// Package review holds what the AI review (PLAN M6.8, CONTRACT §9 items 95 to 98) shares with the
// plugin's /review-learnings command, so the two cannot drift apart.
//
// Nothing calls this package yet beyond its test: the review's input, output schema and run
// (M6.8 item 6, later cuts) will read Rubric. The package must never import a path to
// LearningDecide or DirectiveRatify (item 95): it only suggests. Its tests import nothing from
// internal/core either; the check that the rubric names every verdict core accepts is
// TestRubricNamesEveryVerdictOnce, an external test in internal/core.
package review

import _ "embed"

// Rubric is the rule text the reviewer judges a proposed learning by: one line for each verdict
// (accept, reject, supersede, defer), as a Markdown list. The source of truth is rubric.md in
// this folder, embedded at build time. The plugin's command file
// plugins/claude-code/commands/review-learnings.md carries the same lines (a go:embed cannot
// reach a parent folder, so the copy lives there and not here); TestRubricIsInThePluginCommand
// fails when the two differ. To change a rule, edit rubric.md and the plugin command together.
//
//go:embed rubric.md
var Rubric string
