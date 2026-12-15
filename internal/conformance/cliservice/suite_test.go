package cliservice

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/djm56/cairnbook/internal/conformance"
	"github.com/djm56/cairnbook/internal/core"
	"github.com/djm56/cairnbook/internal/store"
)

// deferral is one case the CLI adapter does not pass: its name, why, and the failure text each of its failures
// must contain (conformance.Deferral).
type deferral struct {
	name   string
	reason string
	match  []string
}

// deferrals is the list the deferred map is made from. Each reason names what the case checks that the CLI
// cannot give, and each match is the text the adapter's failure for that gap carries, so a failure for any
// other reason fails the run.
//
// The three identity cases are permanent by operator decision (PLAN §8, D33; issue #220): the CLI carries no
// viewer role, client name or session, so it cannot send what they check.
//
// The three empty step reference cases and the two all_projects cases are permanent by operator decision
// (PLAN §8, D30 and D31; issues #198 and #199): the CLI will not add a flag for them. The two cases added
// with #320 rest on D31 too: they read over all projects.
var deferrals = []deferral{
	// Permanent: D33 (#220) for this case and the next two.
	{
		name:   "identity/viewer_first_read_is_not_found",
		reason: "a viewer's read: the CLI calls as an agent only and cannot carry the viewer role",
		match:  []string{`cannot carry role "viewer"`},
	},
	{
		name:   "identity/client_name_refused",
		reason: "the caller's client name is not carried: the CLI names itself cairnbook-cli",
		// The label and the failure together, for each client name the case sends: the CLI sends its own name, so
		// nothing is refused. A crash or a wrong kind under the same label does not match (#194).
		match: []string{
			"with the client name claude\tcode: got no error, want invalid",
			"with the client name  claude-code: got no error, want invalid",
		},
	},
	{
		name:   "identity/session_name_refused",
		reason: "the caller's session is not carried: the CLI sends no session",
		// The label and the failure together, for each session the case sends: the CLI sends none, so nothing is
		// refused (#194).
		match: []string{
			"with the session sess\nion: got no error, want invalid",
			"with the session  session: got no error, want invalid",
		},
	},

	// Permanent: D30 (#198) for this case and the next two.
	{
		name:   "step/empty_ref_is_invalid",
		reason: "step add --after an empty step reference: an absent --after means last, so no flag carries an empty reference; and step update on number 0 is refused by the CLI as a usage error before the call, which carries no kind",
		// The CLI's own refusal texts, not the adapter's usage-error wrapper, which every usage error carries (#194).
		match: []string{"an empty after reference has no flag", "the step is a number, 1 or more"},
	},

	{
		name:   "event/step_refs_must_name_a_step",
		reason: "an empty step reference on event log and on task get: an absent --step means the task, so no flag carries an empty reference",
		match:  []string{"an empty step reference"},
	},

	{
		name:   "task_get/bad_paging_refused",
		reason: "task get by an empty step reference: an absent --step means every step, so no flag carries an empty reference",
		match:  []string{"an empty step reference"},
	},

	// Permanent: D31 (#199) for this case and the next.
	{
		name:   "learning/operator_decides",
		reason: "learning list over all projects: the CLI lists one project and does not offer all_projects, by its own documented choice",
		match:  []string{"all_projects is not offered"},
	},
	{
		name:   "web/learning_all_projects_for_readers",
		reason: "learning list over all projects by an operator or a viewer: the CLI lists one project and cannot carry a reader role",
		match:  []string{"all_projects is not offered"},
	},

	// The two cases of #320 read learnings over all projects, as the web page does, with an offset or an
	// id the CLI does not offer: the same permanent gap as the case above (D31, #199).
	{
		name:   "web/learning_list_offset_and_total",
		reason: "learning list over all projects with an offset, by an operator or a viewer: the CLI lists one project, offers no offset and cannot carry a reader role",
		match:  []string{"all_projects is not offered"},
	},
	{
		name:   "web/learning_read_by_id_carries_history",
		reason: "learning list over all projects by id, by an operator or a viewer: the CLI lists one project, offers no id and cannot carry a reader role",
		match:  []string{"all_projects is not offered"},
	},
}

// deferred is the map RunWith reads: each deferred case with its reason and the text its failure must contain.
// RunWith fails a name that is not in the suite, a case that passes, and a failure that matches none of its text,
// so an entry cannot outlive its gap or hide another fault.
var deferred = deferredMap(deferrals)

// deferredMap returns the map of list, name to deferral. A name listed twice keeps the later entry, and
// TestCLIConformance fails on that, so it cannot pass unnoticed.
func deferredMap(list []deferral) map[string]conformance.Deferral {
	m := make(map[string]conformance.Deferral, len(list))
	for _, d := range list {
		m[d.name] = conformance.Deferral{Reason: d.reason, Match: d.match}
	}
	return m
}

// newLocal returns a core.Local over a new database in a temporary directory.
func newLocal(t *testing.T) core.Service {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "cairnbook.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	return core.NewLocal(st)
}

// TestCLIConformance runs the whole suite with every agent call made by the cairnbook binary, and the
// operator and web calls made over HTTP to the same server.
func TestCLIConformance(t *testing.T) {
	if len(deferred) != len(deferrals) {
		t.Errorf("the deferred list has %d entries for %d names: a name is listed twice", len(deferrals), len(deferred))
	}
	conformance.RunWith(t, func(t *testing.T) core.Service {
		return New(t, newLocal(t))
	}, deferred)
}

// TestDeferralsMatchTheFailureNotTheLabel checks #194: the deferrals that once matched only a case's label, or the
// adapter's usage-error wrapper, now match the failure itself. A failure under the same label with another cause, such
// as an error of the wrong kind, and a usage error about something else, match none of them.
func TestDeferralsMatchTheFailureNotTheLabel(t *testing.T) {
	cases := map[string][]string{
		"identity/client_name_refused": {
			"TaskCurrent with the client name claude\tcode: got error cliservice: exit status 2 (kind \"\"), want kind \"invalid\"",
			"LearningAdd with the client name  claude-code: got error database is locked (kind \"\"), want kind \"invalid\"",
		},
		"identity/session_name_refused": {
			"TaskCurrent with the session sess\nion: got error cliservice: exit status 2 (kind \"\"), want kind \"invalid\"",
		},
		"step/empty_ref_is_invalid": {
			"step_update on number 0: got error cliservice: the CLI refused its arguments with a usage error, which carries no kind: cairnbook step update: --action is required (kind \"\"), want kind \"invalid\"",
		},
	}
	for name, failures := range cases {
		d, ok := deferred[name]
		if !ok {
			t.Fatalf("%s is not deferred", name)
		}
		for _, msg := range failures {
			if matches := len(conformanceUnmatched(d.Match, msg)) == 0; matches {
				t.Errorf("%s: the deferral %q matches a failure with another cause: %s", name, d.Match, msg)
			}
		}
	}
}

// conformanceUnmatched returns msg when it contains none of match, as RunWith's rule reads a deferred failure.
func conformanceUnmatched(match []string, msg string) []string {
	for _, want := range match {
		if strings.Contains(msg, want) {
			return nil
		}
	}
	return []string{msg}
}
