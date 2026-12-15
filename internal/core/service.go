package core

import (
	"context"
	"errors"
)

// Service is the contract every backend satisfies. A behaviour exists when
// the conformance suite (internal/conformance) says so.
type Service interface {
	Agent
	Operator
	Reader
}

// Agent is the MCP tool surface (DESIGN.md §4), one method per tool, and UsageReport, an
// agent call that is not a tool. Every call needs a Caller with a project; every write
// also needs an agent.
type Agent interface {
	TaskCurrent(ctx context.Context) (*TaskCurrent, error)
	TaskStart(ctx context.Context, req TaskStartRequest) (*TaskStartResult, error)
	TaskGet(ctx context.Context, req TaskGetRequest) (*TaskDetail, error)
	TaskList(ctx context.Context, req TaskListRequest) (*TaskList, error)
	TaskUpdate(ctx context.Context, req TaskUpdateRequest) (*Task, error)
	TaskClose(ctx context.Context, req TaskCloseRequest) (*Task, error)

	StepPlan(ctx context.Context, req StepPlanRequest) (*StepList, error)
	StepAdd(ctx context.Context, req StepAddRequest) (*Step, error)
	StepUpdate(ctx context.Context, req StepUpdateRequest) (*Step, error)

	EventLog(ctx context.Context, req EventLogRequest) (*Event, error)

	LearningAdd(ctx context.Context, req LearningAddRequest) (*Learning, error)
	LearningList(ctx context.Context, req LearningListRequest) (*LearningList, error)
	LearningRecommend(ctx context.Context, req LearningRecommendRequest) (*Learning, error)
	DirectiveList(ctx context.Context, req DirectiveListRequest) (*DirectiveList, error)
	DirectivePropose(ctx context.Context, req DirectiveProposeRequest) (*DirectiveProposal, error)
	DirectiveProposalList(ctx context.Context, req DirectiveProposalListRequest) (*DirectiveProposalList, error)

	Recall(ctx context.Context, req RecallRequest) (*RecallResult, error)
	Search(ctx context.Context, req SearchRequest) (*SearchResult, error)

	// UsageReport is an agent call that is not an MCP tool: the plugin's usage collector makes
	// it through the client (CONTRACT §4, DESIGN §4.1).
	UsageReport(ctx context.Context, req UsageReportRequest) (*UsageReportResult, error)
}

// Operator holds the decisions only an operator makes (DESIGN.md §3.4,
// §3.7). Each refuses a caller without RoleOperator with KindOperatorOnly.
// None is ever exposed as an MCP tool.
type Operator interface {
	LearningDecide(ctx context.Context, req LearningDecideRequest) (*Learning, error)
	DirectiveRatify(ctx context.Context, req DirectiveRatifyRequest) (*Directive, error)
	DirectiveRetire(ctx context.Context, req DirectiveRetireRequest) (*Directive, error)
	DirectiveReaffirm(ctx context.Context, req DirectiveReaffirmRequest) (*Directive, error)
	DirectiveProposalDecline(ctx context.Context, req DirectiveProposalDeclineRequest) (*DirectiveProposal, error)
	ProjectSettingsSet(ctx context.Context, req ProjectSettingsRequest) (*Project, error)
	// ModelPriceSet appends one price row for a model (CONTRACT §8, §9 items 72 and 78).
	ModelPriceSet(ctx context.Context, req ModelPriceSetRequest) (*ModelPrice, error)
}

// Reader holds the reads of the web UI (CONTRACT §8.1). An operator or a viewer may
// make each one, and an agent is refused with KindOperatorOnly, checked before anything
// else. None is an MCP tool. They need no project and create no project row.
type Reader interface {
	ProjectList(ctx context.Context, req ProjectListRequest) (*ProjectList, error)
	TaskBrowse(ctx context.Context, req TaskBrowseRequest) (*TaskBrowse, error)
	DirectiveBrowse(ctx context.Context, req DirectiveBrowseRequest) (*DirectiveBrowse, error)
	Dashboard(ctx context.Context) (*Dashboard, error)
	ModelPriceList(ctx context.Context, req ModelPriceListRequest) (*ModelPriceList, error)
	UsageSummary(ctx context.Context, req UsageSummaryRequest) (*UsageSummary, error)
}

// ErrNotImplemented is returned by every Unimplemented call.
var ErrNotImplemented = errors.New("not implemented")

// Unimplemented is a Service that fails every call with ErrNotImplemented. It is
// for the conformance harness only: the suite runs against it to show that every
// case can fail. No production path returns ErrNotImplemented.
type Unimplemented struct{}

var _ Service = Unimplemented{}

func (Unimplemented) TaskCurrent(context.Context) (*TaskCurrent, error) {
	return nil, ErrNotImplemented
}
func (Unimplemented) TaskStart(context.Context, TaskStartRequest) (*TaskStartResult, error) {
	return nil, ErrNotImplemented
}
func (Unimplemented) TaskGet(context.Context, TaskGetRequest) (*TaskDetail, error) {
	return nil, ErrNotImplemented
}
func (Unimplemented) TaskList(context.Context, TaskListRequest) (*TaskList, error) {
	return nil, ErrNotImplemented
}
func (Unimplemented) TaskUpdate(context.Context, TaskUpdateRequest) (*Task, error) {
	return nil, ErrNotImplemented
}
func (Unimplemented) TaskClose(context.Context, TaskCloseRequest) (*Task, error) {
	return nil, ErrNotImplemented
}
func (Unimplemented) StepPlan(context.Context, StepPlanRequest) (*StepList, error) {
	return nil, ErrNotImplemented
}
func (Unimplemented) StepAdd(context.Context, StepAddRequest) (*Step, error) {
	return nil, ErrNotImplemented
}
func (Unimplemented) StepUpdate(context.Context, StepUpdateRequest) (*Step, error) {
	return nil, ErrNotImplemented
}
func (Unimplemented) EventLog(context.Context, EventLogRequest) (*Event, error) {
	return nil, ErrNotImplemented
}
func (Unimplemented) LearningAdd(context.Context, LearningAddRequest) (*Learning, error) {
	return nil, ErrNotImplemented
}
func (Unimplemented) LearningList(context.Context, LearningListRequest) (*LearningList, error) {
	return nil, ErrNotImplemented
}
func (Unimplemented) LearningRecommend(context.Context, LearningRecommendRequest) (*Learning, error) {
	return nil, ErrNotImplemented
}
func (Unimplemented) DirectiveList(context.Context, DirectiveListRequest) (*DirectiveList, error) {
	return nil, ErrNotImplemented
}
func (Unimplemented) DirectivePropose(context.Context, DirectiveProposeRequest) (*DirectiveProposal, error) {
	return nil, ErrNotImplemented
}
func (Unimplemented) DirectiveProposalList(context.Context, DirectiveProposalListRequest) (*DirectiveProposalList, error) {
	return nil, ErrNotImplemented
}
func (Unimplemented) DirectiveProposalDecline(context.Context, DirectiveProposalDeclineRequest) (*DirectiveProposal, error) {
	return nil, ErrNotImplemented
}
func (Unimplemented) Recall(context.Context, RecallRequest) (*RecallResult, error) {
	return nil, ErrNotImplemented
}
func (Unimplemented) Search(context.Context, SearchRequest) (*SearchResult, error) {
	return nil, ErrNotImplemented
}
func (Unimplemented) LearningDecide(context.Context, LearningDecideRequest) (*Learning, error) {
	return nil, ErrNotImplemented
}
func (Unimplemented) DirectiveRatify(context.Context, DirectiveRatifyRequest) (*Directive, error) {
	return nil, ErrNotImplemented
}
func (Unimplemented) DirectiveRetire(context.Context, DirectiveRetireRequest) (*Directive, error) {
	return nil, ErrNotImplemented
}
func (Unimplemented) DirectiveReaffirm(context.Context, DirectiveReaffirmRequest) (*Directive, error) {
	return nil, ErrNotImplemented
}
func (Unimplemented) ProjectSettingsSet(context.Context, ProjectSettingsRequest) (*Project, error) {
	return nil, ErrNotImplemented
}
func (Unimplemented) ProjectList(context.Context, ProjectListRequest) (*ProjectList, error) {
	return nil, ErrNotImplemented
}
func (Unimplemented) TaskBrowse(context.Context, TaskBrowseRequest) (*TaskBrowse, error) {
	return nil, ErrNotImplemented
}
func (Unimplemented) DirectiveBrowse(context.Context, DirectiveBrowseRequest) (*DirectiveBrowse, error) {
	return nil, ErrNotImplemented
}
func (Unimplemented) Dashboard(context.Context) (*Dashboard, error) {
	return nil, ErrNotImplemented
}
func (Unimplemented) UsageReport(context.Context, UsageReportRequest) (*UsageReportResult, error) {
	return nil, ErrNotImplemented
}
func (Unimplemented) ModelPriceSet(context.Context, ModelPriceSetRequest) (*ModelPrice, error) {
	return nil, ErrNotImplemented
}
func (Unimplemented) ModelPriceList(context.Context, ModelPriceListRequest) (*ModelPriceList, error) {
	return nil, ErrNotImplemented
}
func (Unimplemented) UsageSummary(context.Context, UsageSummaryRequest) (*UsageSummary, error) {
	return nil, ErrNotImplemented
}
