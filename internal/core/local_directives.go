package core

import (
	"context"
	"regexp"
	"slices"
	"time"

	"github.com/djm56/cairnbook/internal/store"
)

// DirectiveCap is the most directives one call returns: task_current, directive_list
// and recall (CONTRACT §5, decision D16). Directives past it are left out and
// counted in omitted.
const DirectiveCap = 12

// DirectiveReviewDays is how many days after ratification a directive is due for
// review, when the ratify call names no review_by (decision D16).
const DirectiveReviewDays = 90

// reviewByLayout is the form of a review_by date in a ratify call: a calendar day
// in UTC, such as 2026-12-31. The stored value is the start of that day.
const reviewByLayout = "2006-01-02"

// directiveCodePattern is the form of a directive code: D- and four or more digits, as
// NextDirectiveCode makes them (CONTRACT §1.3).
var directiveCodePattern = regexp.MustCompile(`^D-[0-9]{4,}$`)

// ValidDirectiveCode reports whether code has the form of a directive code. The web UI
// checks a code in a path with it before the code is read.
func ValidDirectiveCode(code string) bool {
	return directiveCodePattern.MatchString(code)
}

// checkDirectiveCode returns invalid when code is not a directive code, and nil when it is.
// The operator calls that name a directive by its code, retire and reaffirm, check it with
// this before the row is read, so both give the same answer for the same bad code (CONTRACT
// §8, issue #163).
func checkDirectiveCode(code string) error {
	if !ValidDirectiveCode(code) {
		return Invalid("a directive code is required, such as D-0001: %q is not one", code)
	}
	return nil
}

// directiveFromRow converts a stored directive to the core form. A ratified
// time that is absent is the zero time; every stored directive has one.
func directiveFromRow(r store.DirectiveRow) Directive {
	d := Directive{
		ID: r.ID, Code: r.Code, Scope: DirectiveScope(r.Scope), Project: r.Project,
		Agent: r.Agent, Title: r.Title, AppliesWhen: r.AppliesWhen, Rule: r.Rule,
		Rationale: r.Rationale, ReviewerCheck: r.ReviewerCheck, Example: r.Example,
		Status: DirectiveStatus(r.Status), SourceLearning: r.SourceLearning, SourceProposal: r.SourceProposal,
		RatifiedBy: r.RatifiedBy, RetiredAt: r.RetiredAt, ReviewBy: r.ReviewBy,
	}
	if r.RatifiedAt != nil {
		d.RatifiedAt = *r.RatifiedAt
	}
	return d
}

// directiveScopeRank orders the scopes for ranking: agent first, then project,
// then global (CONTRACT §5).
func directiveScopeRank(s DirectiveScope) int {
	switch s {
	case ScopeAgent:
		return 0
	case ScopeProject:
		return 1
	default:
		return 2
	}
}

// rankDirectives orders two directives for the cap: scope rank first, then the
// newer ratification, then the higher id. The id breaks a tie, so the order is
// total and the same on every call.
func rankDirectives(a, b Directive) int {
	if ra, rb := directiveScopeRank(a.Scope), directiveScopeRank(b.Scope); ra != rb {
		return ra - rb
	}
	if !a.RatifiedAt.Equal(b.RatifiedAt) {
		if a.RatifiedAt.After(b.RatifiedAt) {
			return -1
		}
		return 1
	}
	switch {
	case a.ID > b.ID:
		return -1
	case a.ID < b.ID:
		return 1
	}
	return 0
}

// directiveSet is what the three directive reads return: the ranked directives
// within the cap, how many applicable ones are expired, and how many were omitted
// by the cap.
type directiveSet struct {
	Directives []Directive
	Expired    int
	Omitted    int
	// OmittedList is the directives the cap left out, in rank order, so len(OmittedList)
	// is Omitted. The three reads ignore it; the directive_browse cap view names them.
	OmittedList []Directive
}

// directivesFor returns the directives that apply to a caller in project, as the
// three directive reads give them. The agent-scoped ones are those of agent, the
// caller's role. With allAgents set, every role's agent-scoped directives are
// included instead, which only directive_list with no agent asks for. With it
// unset and agent empty, no agent-scoped directive is included (CONTRACT §5,
// §9 item 49).
//
// A directive whose review_by is before now is expired: it is left out and
// counted. A review_by is stored as 00:00 UTC of its day, so the directive is
// expired from the start of that day (CONTRACT §8), and one whose review_by is
// equal to now is still live. A retired directive is never listed and is not counted as expired.
// The rest are ranked (rankDirectives) and capped at DirectiveCap; the number
// beyond the cap is omitted.
//
// Read function: call it on the store or inside a transaction.
func directivesFor(ctx context.Context, q store.Querier, project, agent string, allAgents bool, now time.Time) (directiveSet, error) {
	rows, err := store.ListActiveDirectives(ctx, q, project, agent, allAgents)
	if err != nil {
		return directiveSet{}, err
	}
	var set directiveSet
	live := make([]Directive, 0, len(rows))
	for _, r := range rows {
		d := directiveFromRow(r)
		if d.ReviewBy != nil && d.ReviewBy.Before(now) {
			set.Expired++
			continue
		}
		live = append(live, d)
	}
	slices.SortFunc(live, rankDirectives)
	if len(live) > DirectiveCap {
		set.Omitted = len(live) - DirectiveCap
		set.OmittedList = live[DirectiveCap:]
		live = live[:DirectiveCap]
	}
	set.Directives = live
	return set, nil
}

// directiveCapGroups finds, for every project and every role, the active directives the
// cap leaves out, and returns one group for each project and role that has any. It makes
// no ranking of its own: each project and role pair goes through directivesFor, the
// function the three directive reads use, so the groups are exactly what those reads omit
// (decision D16). The roles are the ones that have an agent-scoped directive, plus the
// empty role, which stands for a caller whose role has none: it sees the global and
// project directives only. Projects are the ones that are not archived. Groups come in
// project name order, the empty role first, then the roles by name, then the all-roles
// group. now is the time that decides which directives are expired, as for the other reads.
//
// The all-roles group is the listing of directive_list with no agent: every role's
// agent-scoped directives compete for the slots together (directivesFor with allAgents
// set), so they can push project and global directives out that no single role's group
// does. Its DirectiveCapGroup has AllRoles set and no Agent.
//
// Cost: one read for the roles, then one directivesFor (one store read) for each project
// and role, plus one for the all-roles group of each project. The pairs are not loaded
// once and ranked in memory, because that would repeat the store's filter (which rows
// apply to a project and role) in Go, a second copy to keep equal to the SQL. The caller
// that does not use the groups skips the call (DirectiveBrowseRequest.IncludeCap).
//
// Read function: call it on the store or inside a transaction.
func directiveCapGroups(ctx context.Context, q store.Querier, now time.Time) ([]DirectiveCapGroup, error) {
	// With allAgents set and no project, the rows are the global directives and every
	// role's agent-scoped ones; the role names are read from the latter.
	rows, err := store.ListActiveDirectives(ctx, q, "", "", true)
	if err != nil {
		return nil, err
	}
	roles := []string{""}
	for _, r := range rows {
		if DirectiveScope(r.Scope) == ScopeAgent && !slices.Contains(roles, r.Agent) {
			roles = append(roles, r.Agent)
		}
	}
	slices.Sort(roles) // the empty role sorts first

	var groups []DirectiveCapGroup
	var after *string
	for {
		page, more, err := store.ListProjects(ctx, q, after, MaxLimit)
		if err != nil {
			return nil, err
		}
		for _, p := range page {
			// The roles in order, then one more pass (all) for the listing with no agent.
			for i := 0; i <= len(roles); i++ {
				all := i == len(roles)
				role := ""
				if !all {
					role = roles[i]
				}
				set, err := directivesFor(ctx, q, p.Name, role, all, now)
				if err != nil {
					return nil, err
				}
				if len(set.OmittedList) == 0 {
					continue
				}
				g := DirectiveCapGroup{Project: p.Name, Agent: role, AllRoles: all}
				for _, d := range set.OmittedList {
					g.Omitted = append(g.Omitted, DirectiveRef{
						Code: d.Code, Title: d.Title, Scope: d.Scope, Project: d.Project, Agent: d.Agent,
					})
				}
				groups = append(groups, g)
			}
		}
		if !more || len(page) == 0 {
			return groups, nil
		}
		after = &page[len(page)-1].Name
	}
}

// DirectiveList returns the active directives the caller's project applies:
// every global one, the project's own, and the agent-scoped ones. req.Agent
// narrows the agent-scoped ones to that role; with it empty, every role's are
// included. Retired directives are never listed. The list is ranked and capped at
// DirectiveCap; expired and omitted directives are counted.
func (l *Local) DirectiveList(ctx context.Context, req DirectiveListRequest) (*DirectiveList, error) {
	c, err := callerFor(ctx, false)
	if err != nil {
		return nil, err
	}
	if err := l.ensureReadProject(ctx, c); err != nil {
		return nil, err
	}
	// An empty agent asks for every role: that is the explicit listing (CONTRACT §5).
	set, err := directivesFor(ctx, l.st, c.Project, req.Agent, req.Agent == "", l.now())
	if err != nil {
		return nil, err
	}
	return &DirectiveList{Directives: set.Directives, Expired: set.Expired, Omitted: set.Omitted}, nil
}
