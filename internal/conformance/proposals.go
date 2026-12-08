package conformance

import (
	"strings"

	"github.com/djm56/cairnbook/internal/core"
)

// proposalCases cover directive proposals (#306, CONTRACT §5, §8): an agent drafts a directive
// from its evidence, and the operator ratifies it, which applies the evidence learnings, or
// declines it with a note, which leaves them alone.
var proposalCases = []Case{
	{"proposals/propose_and_list", func(t T, s core.Service) {
		a := must(s.LearningAdd(mainCtx(), core.LearningAddRequest{Kind: core.LearningFinding, Title: "low contrast", Body: "b"}))(t)
		task := must(s.TaskStart(mainCtx(), core.TaskStartRequest{Title: "t", Goal: "g"}))(t)
		p := must(s.DirectivePropose(mainCtx(), core.DirectiveProposeRequest{
			Scope: core.ScopeProject, Title: "Check contrast", Rule: "Check text contrast with a tool.",
			Evidence: core.Evidence{Learnings: []int64{a.ID}, Tasks: []string{task.ID}},
		}))(t)
		if p.Status != core.ProposalProposed || p.Project != projA || p.Agent != "main" ||
			p.Budget != core.DirectiveBudget || p.Length != len("Check contrast")+len("Check text contrast with a tool.") ||
			len(p.Evidence.Learnings) != 1 || len(p.Evidence.Tasks) != 1 {
			t.Errorf("propose = %+v, want a proposed proposal of %s by main with its evidence, length and budget", p, projA)
		}
		list := must(s.DirectiveProposalList(mainCtx(), core.DirectiveProposalListRequest{Status: []core.ProposalStatus{core.ProposalProposed}}))(t)
		if len(list.Proposals) != 1 || list.Proposals[0].ID != p.ID {
			t.Errorf("directive_proposal_list = %+v, want the one proposal", list.Proposals)
		}
		other := must(s.DirectiveProposalList(as(projB, "main"), core.DirectiveProposalListRequest{}))(t)
		if len(other.Proposals) != 0 {
			t.Errorf("another project's list = %+v, want none", other.Proposals)
		}
		all := must(s.DirectiveProposalList(op(), core.DirectiveProposalListRequest{AllProjects: true}))(t)
		if len(all.Proposals) != 1 {
			t.Errorf("the operator's all-projects list = %+v, want the proposal", all.Proposals)
		}
		d := must(s.Dashboard(op()))(t)
		if d.Waiting.ProposedDirectives != 1 {
			t.Errorf("dashboard waiting.proposed_directives = %d, want 1", d.Waiting.ProposedDirectives)
		}
	}},
	{"proposals/propose_rules", func(t T, s core.Service) {
		a := must(s.LearningAdd(mainCtx(), core.LearningAddRequest{Kind: core.LearningFinding, Title: "a", Body: "b"}))(t)
		gone := must(s.LearningAdd(mainCtx(), core.LearningAddRequest{Kind: core.LearningFinding, Title: "g", Body: "b"}))(t)
		must(s.LearningDecide(op(), core.LearningDecideRequest{ID: gone.ID, Status: core.LearningRejected}))(t)
		other := must(s.LearningAdd(as(projB, "main"), core.LearningAddRequest{Kind: core.LearningFinding, Title: "o", Body: "b"}))(t)
		ok := core.Evidence{Learnings: []int64{a.ID}}
		prop := func(req core.DirectiveProposeRequest) error {
			if req.Title == "" {
				req.Title = "t"
			}
			if req.Rule == "" {
				req.Rule = "r"
			}
			_, err := s.DirectivePropose(mainCtx(), req)
			return err
		}
		wantKind(t, prop(core.DirectiveProposeRequest{Scope: "team", Evidence: ok}), core.KindInvalid, "an unknown scope")
		wantKind(t, prop(core.DirectiveProposeRequest{Scope: core.ScopeGlobal, Role: "reviewer", Evidence: ok}), core.KindInvalid, "a role with scope global")
		wantKind(t, prop(core.DirectiveProposeRequest{Scope: core.ScopeAgent, Evidence: ok}), core.KindInvalid, "scope agent with no role")
		wantKind(t, prop(core.DirectiveProposeRequest{Scope: core.ScopeGlobal, Title: " ", Evidence: ok}), core.KindInvalid, "a blank title")
		wantKind(t, prop(core.DirectiveProposeRequest{Scope: core.ScopeGlobal, Rule: " ", Evidence: ok}), core.KindInvalid, "a blank rule")
		wantKind(t, prop(core.DirectiveProposeRequest{Scope: core.ScopeGlobal}), core.KindInvalid, "no evidence")
		wantKind(t, prop(core.DirectiveProposeRequest{Scope: core.ScopeGlobal, Evidence: core.Evidence{Learnings: []int64{a.ID, a.ID}}}), core.KindInvalid, "a learning twice")
		wantKind(t, prop(core.DirectiveProposeRequest{Scope: core.ScopeGlobal, Evidence: core.Evidence{Tasks: []string{"t1"}}}), core.KindInvalid, "a bad task id")
		many := make([]int64, 21)
		for i := range many {
			many[i] = int64(i + 1)
		}
		wantKind(t, prop(core.DirectiveProposeRequest{Scope: core.ScopeGlobal, Evidence: core.Evidence{Learnings: many}}), core.KindInvalid, "more than 20 items of evidence")
		wantKind(t, prop(core.DirectiveProposeRequest{Scope: core.ScopeGlobal, Evidence: core.Evidence{Learnings: []int64{other.ID}}}), core.KindNotFound, "another project's learning")
		wantKind(t, prop(core.DirectiveProposeRequest{Scope: core.ScopeGlobal, Evidence: core.Evidence{Tasks: []string{"task-20200101-01"}}}), core.KindNotFound, "an unknown task")
		wantKind(t, prop(core.DirectiveProposeRequest{Scope: core.ScopeGlobal, Evidence: core.Evidence{Learnings: []int64{gone.ID}}}), core.KindRefused, "a rejected learning")
		must(s.DirectivePropose(mainCtx(), core.DirectiveProposeRequest{
			Scope: core.ScopeAgent, Role: "reviewer", Title: "t", Rule: "r", Evidence: ok,
		}))(t)
	}},
	{"proposals/ratify_applies_the_evidence", func(t T, s core.Service) {
		// Ratifying from a proposal makes the directive with source_proposal, marks the proposal
		// ratified with the directive's code, and applies each evidence learning still proposed or
		// accepted. One decided otherwise since is left alone.
		proposed := must(s.LearningAdd(mainCtx(), core.LearningAddRequest{Kind: core.LearningFinding, Title: "p", Body: "b"}))(t)
		accepted := must(s.LearningAdd(mainCtx(), core.LearningAddRequest{Kind: core.LearningFinding, Title: "a", Body: "b"}))(t)
		later := must(s.LearningAdd(mainCtx(), core.LearningAddRequest{Kind: core.LearningFinding, Title: "l", Body: "b"}))(t)
		must(s.LearningDecide(op(), core.LearningDecideRequest{ID: accepted.ID, Status: core.LearningAccepted}))(t)
		p := must(s.DirectivePropose(mainCtx(), core.DirectiveProposeRequest{
			Scope: core.ScopeProject, Title: "t", Rule: "r",
			Evidence: core.Evidence{Learnings: []int64{proposed.ID, accepted.ID, later.ID}},
		}))(t)
		must(s.LearningDecide(op(), core.LearningDecideRequest{ID: later.ID, Status: core.LearningRejected}))(t)
		wantKind(t, ignore(s.DirectiveRatify(op(), core.DirectiveRatifyRequest{
			Scope: core.ScopeProject, Project: projA, Title: "t", Rule: "r", FromProposal: &p.ID, FromLearning: &accepted.ID,
		})), core.KindInvalid, "from_learning and from_proposal together")
		d := must(s.DirectiveRatify(op(), core.DirectiveRatifyRequest{
			Scope: core.ScopeProject, Project: projA, Title: "Edited title", Rule: "r", FromProposal: &p.ID,
		}))(t)
		if d.SourceProposal == nil || *d.SourceProposal != p.ID || d.Title != "Edited title" {
			t.Errorf("ratify = %+v, want source_proposal %d and the operator's title", d, p.ID)
		}
		status := map[int64]core.LearningStatus{}
		for _, l := range must(s.LearningList(mainCtx(), core.LearningListRequest{}))(t).Learnings {
			status[l.ID] = l.Status
		}
		if status[proposed.ID] != core.LearningApplied || status[accepted.ID] != core.LearningApplied || status[later.ID] != core.LearningRejected {
			t.Errorf("after ratify the learnings are %v, want the proposed and accepted ones applied and the rejected one kept", status)
		}
		list := must(s.DirectiveProposalList(mainCtx(), core.DirectiveProposalListRequest{}))(t)
		if len(list.Proposals) != 1 || list.Proposals[0].Status != core.ProposalRatified || list.Proposals[0].Directive != d.Code {
			t.Errorf("the proposal = %+v, want ratified as %s", list.Proposals, d.Code)
		}
		wantKind(t, ignore(s.DirectiveRatify(op(), core.DirectiveRatifyRequest{
			Scope: core.ScopeGlobal, Title: "t", Rule: "r", FromProposal: &p.ID,
		})), core.KindRefused, "ratifying a proposal twice")
		missing := int64(9999)
		wantKind(t, ignore(s.DirectiveRatify(op(), core.DirectiveRatifyRequest{
			Scope: core.ScopeGlobal, Title: "t", Rule: "r", FromProposal: &missing,
		})), core.KindNotFound, "an unknown proposal")
		if n := must(s.Dashboard(op()))(t).Waiting.ProposedDirectives; n != 0 {
			t.Errorf("dashboard waiting.proposed_directives = %d after ratify, want 0", n)
		}
	}},
	{"proposals/decline_keeps_the_learnings", func(t T, s core.Service) {
		a := must(s.LearningAdd(mainCtx(), core.LearningAddRequest{Kind: core.LearningFinding, Title: "a", Body: "b"}))(t)
		p := must(s.DirectivePropose(mainCtx(), core.DirectiveProposeRequest{
			Scope: core.ScopeGlobal, Title: "t", Rule: "r", Evidence: core.Evidence{Learnings: []int64{a.ID}},
		}))(t)
		wantKind(t, ignore(s.DirectiveProposalDecline(mainCtx(), core.DirectiveProposalDeclineRequest{ID: p.ID, Note: "n"})), core.KindOperatorOnly, "an agent declining")
		wantKind(t, ignore(s.DirectiveProposalDecline(op(), core.DirectiveProposalDeclineRequest{ID: p.ID, Note: " "})), core.KindInvalid, "a blank note")
		wantKind(t, ignore(s.DirectiveProposalDecline(op(), core.DirectiveProposalDeclineRequest{ID: 9999, Note: "n"})), core.KindNotFound, "an unknown proposal")
		got := must(s.DirectiveProposalDecline(op(), core.DirectiveProposalDeclineRequest{ID: p.ID, Note: "Too narrow."}))(t)
		if got.Status != core.ProposalDeclined || got.DecisionNote != "Too narrow." || got.DecidedBy == "" || got.DecidedAt == nil {
			t.Errorf("decline = %+v, want declined with the note, the operator and the time", got)
		}
		l := must(s.LearningList(mainCtx(), core.LearningListRequest{}))(t)
		if len(l.Learnings) != 1 || l.Learnings[0].Status != core.LearningProposed {
			t.Errorf("after decline the learning is %+v, want it still proposed", l.Learnings)
		}
		wantKind(t, ignore(s.DirectiveProposalDecline(op(), core.DirectiveProposalDeclineRequest{ID: p.ID, Note: "n"})), core.KindRefused, "declining twice")
		wantKind(t, ignore(s.DirectiveRatify(op(), core.DirectiveRatifyRequest{
			Scope: core.ScopeGlobal, Title: "t", Rule: "r", FromProposal: &p.ID,
		})), core.KindRefused, "ratifying a declined proposal")
	}},
	{"proposals/over_budget_is_kept", func(t T, s core.Service) {
		// The budget is advice: a proposal past it is stored, and its length says so.
		a := must(s.LearningAdd(mainCtx(), core.LearningAddRequest{Kind: core.LearningFinding, Title: "a", Body: "b"}))(t)
		p := must(s.DirectivePropose(mainCtx(), core.DirectiveProposeRequest{
			Scope: core.ScopeGlobal, Title: "t", Rule: strings.Repeat("é", core.DirectiveBudget),
			Evidence: core.Evidence{Learnings: []int64{a.ID}},
		}))(t)
		if p.Length != core.DirectiveBudget+1 || p.Length <= p.Budget {
			t.Errorf("length = %d, budget = %d; want %d, counted in characters, over the budget", p.Length, p.Budget, core.DirectiveBudget+1)
		}
	}},
}
