// Package client is a core.Service that sends each call to a Cairnbook server over
// HTTP, in the wire form of internal/api (DESIGN.md §5.4). It holds no rules.
// The server applies them, and an error comes back as the core.Error the
// server returned, with the same kind, message and missing list.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/djm56/cairnbook/internal/api"
	"github.com/djm56/cairnbook/internal/core"
)

// DefaultTimeout bounds one call when New is given no HTTP client. The default
// client of net/http has no timeout, so a server that stops answering would hang
// a caller for ever.
const DefaultTimeout = 30 * time.Second

// MaxResponseBytes caps the body of a successful answer. The server does not cap
// its answers, so this is the client's guard: an answer of up to this many bytes
// is read and decoded, and a larger one is an error. The client reads up to
// MaxResponseBytes+1 bytes of an answer into memory, the one byte more being how it
// knows the answer is larger, and reads no further. A failed answer is capped by
// api.MaxBodyBytes.
const MaxResponseBytes = 16 << 20

// Client is a core.Service over HTTP. Build one with New or NewWithKey; the zero value
// has no server to call.
type Client struct {
	base string
	key  string // the API key, sent as the bearer on every call; "" sends none
	hc   *http.Client
}

var _ core.Service = (*Client)(nil)

// New returns a Client for the server at base, such as http://127.0.0.1:8788, that sends
// no API key. A server that keeps keys refuses its calls with 401; a caller of such a
// server uses NewWithKey. base must be an absolute http or https URL with a host, and no
// query or fragment. hc is the HTTP client the calls use. nil means a client with
// DefaultTimeout, not http.DefaultClient, which has no timeout. A caller that passes its
// own client should give it a timeout too. Redirects are never followed, whatever hc is:
// the client copies hc and refuses them (refuseRedirects).
func New(base string, hc *http.Client) (*Client, error) {
	return NewWithKey(base, "", hc)
}

// NewWithKey is New for a client that sends key as Authorization: Bearer <key> on every
// call. An empty key sends no header, as New does. A key that holds a character a header
// cannot carry, a space or a control character, is refused, and the refusal does not
// print it.
func NewWithKey(base, key string, hc *http.Client) (*Client, error) {
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("client: base %s is not an http or https URL with a host", DisplayURL(base))
	}
	if strings.ContainsFunc(key, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return nil, errors.New("client: the API key holds a character a request header cannot carry: check CAIRNBOOK_API_KEY or the client.env file for a space or a line break")
	}
	return &Client{base: strings.TrimRight(base, "/"), key: key, hc: keyedClient(hc)}, nil
}

// refuseRedirects is the CheckRedirect of every client this package builds. A redirect is an
// answer and is not followed. net/http keeps the Authorization header across a redirect to the
// same host on another port or scheme, so following one would send the key to wherever the
// server pointed. The API never redirects, so refusing costs nothing.
func refuseRedirects(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}

// keyedClient returns the HTTP client a Client calls with: hc with redirects refused, or a
// client with DefaultTimeout when hc is nil. A caller's client is copied, not changed, so its
// transport and timeout are kept as the caller set them.
func keyedClient(hc *http.Client) *http.Client {
	if hc == nil {
		return &http.Client{Timeout: DefaultTimeout, CheckRedirect: refuseRedirects}
	}
	c := *hc
	c.CheckRedirect = refuseRedirects
	return &c
}

// DisplayURL returns a server URL as it may be printed: with its user name and password
// removed. A server URL with credentials must not reach a terminal, a log or a committed
// file, so every message that names the URL goes through here. A URL that does not parse is
// shown as a fixed phrase, since its credentials cannot be told apart from the rest.
func DisplayURL(base string) string {
	u, err := url.Parse(base)
	if err != nil {
		return "(not a URL)"
	}
	u.User = nil
	return u.String()
}

// SendsKeyInClear reports whether a key sent to base would cross the network in clear text: base
// is http, and its host is not on loopback. localhost and an IP address in a loopback range are
// on loopback. The host is judged by its name and is not resolved, so a name that resolves to a
// loopback or a LAN address is judged as the name reads.
func SendsKeyInClear(base string) bool {
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "http" {
		return false
	}
	// Host names are case-insensitive, and a trailing dot names the same host. localhost and
	// any name under it are loopback by RFC 6761.
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return false
	}
	if ip, err := netip.ParseAddr(host); err == nil && ip.IsLoopback() {
		return false
	}
	return true
}

// TaskCurrent sends the task_current call.
func (c *Client) TaskCurrent(ctx context.Context) (*core.TaskCurrent, error) {
	return post[core.TaskCurrent](ctx, c, api.RouteTaskCurrent, struct{}{})
}

// TaskStart sends the task_start call.
func (c *Client) TaskStart(ctx context.Context, req core.TaskStartRequest) (*core.TaskStartResult, error) {
	return post[core.TaskStartResult](ctx, c, api.RouteTaskStart, req)
}

// TaskGet sends the task_get call.
func (c *Client) TaskGet(ctx context.Context, req core.TaskGetRequest) (*core.TaskDetail, error) {
	return post[core.TaskDetail](ctx, c, api.RouteTaskGet, req)
}

// TaskList sends the task_list call.
func (c *Client) TaskList(ctx context.Context, req core.TaskListRequest) (*core.TaskList, error) {
	return post[core.TaskList](ctx, c, api.RouteTaskList, req)
}

// TaskUpdate sends the task_update call.
func (c *Client) TaskUpdate(ctx context.Context, req core.TaskUpdateRequest) (*core.Task, error) {
	return post[core.Task](ctx, c, api.RouteTaskUpdate, req)
}

// TaskClose sends the task_close call.
func (c *Client) TaskClose(ctx context.Context, req core.TaskCloseRequest) (*core.Task, error) {
	return post[core.Task](ctx, c, api.RouteTaskClose, req)
}

// StepPlan sends the step_plan call.
func (c *Client) StepPlan(ctx context.Context, req core.StepPlanRequest) (*core.StepList, error) {
	return post[core.StepList](ctx, c, api.RouteStepPlan, req)
}

// StepAdd sends the step_add call.
func (c *Client) StepAdd(ctx context.Context, req core.StepAddRequest) (*core.Step, error) {
	return post[core.Step](ctx, c, api.RouteStepAdd, req)
}

// StepUpdate sends the step_update call.
func (c *Client) StepUpdate(ctx context.Context, req core.StepUpdateRequest) (*core.Step, error) {
	return post[core.Step](ctx, c, api.RouteStepUpdate, req)
}

// EventLog sends the event_log call. Data that is not JSON cannot be written into
// a request body, so the client does not send it. It refuses the call with the
// message core gives for that data in process, so the message is the same on both
// paths. With several faults the order differs: in process a missing
// task id, an unknown kind or empty text comes first; here the data does.
func (c *Client) EventLog(ctx context.Context, req core.EventLogRequest) (*core.Event, error) {
	if len(req.Data) > 0 && !json.Valid(req.Data) {
		if err := core.CheckEventData(req.Kind, req.Data); err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("client: %s: the data is not JSON", api.RouteEventLog)
	}
	return post[core.Event](ctx, c, api.RouteEventLog, req)
}

// LearningAdd sends the learning_add call.
func (c *Client) LearningAdd(ctx context.Context, req core.LearningAddRequest) (*core.Learning, error) {
	return post[core.Learning](ctx, c, api.RouteLearningAdd, req)
}

// LearningList sends the learning_list call.
func (c *Client) LearningList(ctx context.Context, req core.LearningListRequest) (*core.LearningList, error) {
	return post[core.LearningList](ctx, c, api.RouteLearningList, req)
}

// LearningRecommend sends the learning_recommend call (#305).
func (c *Client) LearningRecommend(ctx context.Context, req core.LearningRecommendRequest) (*core.Learning, error) {
	return post[core.Learning](ctx, c, api.RouteLearningRecommend, req)
}

// DirectiveList sends the directive_list call.
func (c *Client) DirectiveList(ctx context.Context, req core.DirectiveListRequest) (*core.DirectiveList, error) {
	return post[core.DirectiveList](ctx, c, api.RouteDirectiveList, req)
}

// Recall sends the recall call.
func (c *Client) Recall(ctx context.Context, req core.RecallRequest) (*core.RecallResult, error) {
	return post[core.RecallResult](ctx, c, api.RouteRecall, req)
}

// Search sends the search call.
func (c *Client) Search(ctx context.Context, req core.SearchRequest) (*core.SearchResult, error) {
	return post[core.SearchResult](ctx, c, api.RouteSearch, req)
}

// UsageReport sends the usage_report call (CONTRACT §4). It is an agent call that is not an
// MCP tool: the plugin's usage collector makes it. The client sends the request as it is, so a
// request over the wire's body cap is refused by the server with the kind invalid.
func (c *Client) UsageReport(ctx context.Context, req core.UsageReportRequest) (*core.UsageReportResult, error) {
	return post[core.UsageReportResult](ctx, c, api.RouteUsageReport, req)
}

// LearningDecide sends the learning_decide operator call.
func (c *Client) LearningDecide(ctx context.Context, req core.LearningDecideRequest) (*core.Learning, error) {
	return post[core.Learning](ctx, c, api.RouteLearningDecide, req)
}

// DirectiveRatify sends the directive_ratify operator call.
func (c *Client) DirectiveRatify(ctx context.Context, req core.DirectiveRatifyRequest) (*core.Directive, error) {
	return post[core.Directive](ctx, c, api.RouteDirectiveRatify, req)
}

// DirectiveRetire sends the directive_retire operator call.
func (c *Client) DirectiveRetire(ctx context.Context, req core.DirectiveRetireRequest) (*core.Directive, error) {
	return post[core.Directive](ctx, c, api.RouteDirectiveRetire, req)
}

// DirectivePropose sends the directive_propose call (#306).
func (c *Client) DirectivePropose(ctx context.Context, req core.DirectiveProposeRequest) (*core.DirectiveProposal, error) {
	return post[core.DirectiveProposal](ctx, c, api.RouteDirectivePropose, req)
}

// DirectiveProposalList sends the directive_proposal_list call (#306).
func (c *Client) DirectiveProposalList(ctx context.Context, req core.DirectiveProposalListRequest) (*core.DirectiveProposalList, error) {
	return post[core.DirectiveProposalList](ctx, c, api.RouteProposalList, req)
}

// DirectiveProposalDecline sends the directive_proposal_decline operator call (#306).
func (c *Client) DirectiveProposalDecline(ctx context.Context, req core.DirectiveProposalDeclineRequest) (*core.DirectiveProposal, error) {
	return post[core.DirectiveProposal](ctx, c, api.RouteProposalDecline, req)
}

// DirectiveReaffirm sends the directive_reaffirm operator call.
func (c *Client) DirectiveReaffirm(ctx context.Context, req core.DirectiveReaffirmRequest) (*core.Directive, error) {
	return post[core.Directive](ctx, c, api.RouteDirectiveReaffirm, req)
}

// ProjectSettingsSet sends the project_settings_set operator call.
func (c *Client) ProjectSettingsSet(ctx context.Context, req core.ProjectSettingsRequest) (*core.Project, error) {
	return post[core.Project](ctx, c, api.RouteProjectSettingsSet, req)
}

// ModelPriceSet sends the model_price_set operator call.
func (c *Client) ModelPriceSet(ctx context.Context, req core.ModelPriceSetRequest) (*core.ModelPrice, error) {
	return post[core.ModelPrice](ctx, c, api.RouteModelPriceSet, req)
}

// ProjectList sends the project_list web UI read.
func (c *Client) ProjectList(ctx context.Context, req core.ProjectListRequest) (*core.ProjectList, error) {
	return post[core.ProjectList](ctx, c, api.RouteProjectList, req)
}

// TaskBrowse sends the task_browse web UI read.
func (c *Client) TaskBrowse(ctx context.Context, req core.TaskBrowseRequest) (*core.TaskBrowse, error) {
	return post[core.TaskBrowse](ctx, c, api.RouteTaskBrowse, req)
}

// DirectiveBrowse sends the directive_browse web UI read.
func (c *Client) DirectiveBrowse(ctx context.Context, req core.DirectiveBrowseRequest) (*core.DirectiveBrowse, error) {
	return post[core.DirectiveBrowse](ctx, c, api.RouteDirectiveBrowse, req)
}

// Dashboard sends the dashboard web UI read. The call takes no request, so the body is
// the empty object.
func (c *Client) Dashboard(ctx context.Context) (*core.Dashboard, error) {
	return post[core.Dashboard](ctx, c, api.RouteDashboard, struct{}{})
}

// ModelPriceList sends the model_price_list web UI read.
func (c *Client) ModelPriceList(ctx context.Context, req core.ModelPriceListRequest) (*core.ModelPriceList, error) {
	return post[core.ModelPriceList](ctx, c, api.RouteModelPriceList, req)
}

// UsageSummary sends the usage_summary web UI read.
func (c *Client) UsageSummary(ctx context.Context, req core.UsageSummaryRequest) (*core.UsageSummary, error) {
	return post[core.UsageSummary](ctx, c, api.RouteUsageSummary, req)
}

// post sends one call: req as the JSON body of route, with the caller that ctx
// carries in the Cairnbook headers. It returns the result the server answers with,
// or the error the call failed with.
func post[Res any](ctx context.Context, c *Client, route string, req any) (*Res, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("client: encode %s: %w", route, err)
	}
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+api.Prefix+route, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("client: %s: %w", route, err)
	}
	hreq.Header.Set("Content-Type", "application/json")
	if c.key != "" {
		hreq.Header.Set("Authorization", "Bearer "+c.key)
	}
	if err := setCaller(ctx, hreq.Header); err != nil {
		return nil, err
	}
	resp, err := c.hc.Do(hreq)
	if err != nil {
		// net/http names the URL in its error, with the password hidden but the user
		// name kept. The URL is shown without its credentials.
		var ue *url.Error
		if errors.As(err, &ue) {
			ue.URL = DisplayURL(ue.URL)
		}
		return nil, fmt.Errorf("client: %s: %w", route, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, failure(c.base, route, resp)
	}
	answer, err := io.ReadAll(io.LimitReader(resp.Body, MaxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("client: %s: read the answer: %w", route, err)
	}
	if len(answer) > MaxResponseBytes {
		return nil, fmt.Errorf("client: %s: the answer is larger than %d bytes", route, MaxResponseBytes)
	}
	var out Res
	if err := json.Unmarshal(answer, &out); err != nil {
		return nil, fmt.Errorf("client: %s: the answer is not the call's result: %w", route, err)
	}
	return &out, nil
}

// setCaller writes the caller that ctx carries into h, as the Cairnbook headers. A
// field the caller leaves empty is not sent, so the server sees it as absent. A
// context with no caller sends no headers, and the server then finds no project.
// A name the headers cannot carry unchanged is refused here, with core's message
// (core.CheckCaller), and nothing is sent.
func setCaller(ctx context.Context, h http.Header) error {
	caller, ok := core.CallerFrom(ctx)
	if !ok {
		return nil
	}
	if err := core.CheckCaller(caller); err != nil {
		return err
	}
	set := func(name, value string) {
		if value != "" {
			h.Set(name, value)
		}
	}
	set(api.HeaderProject, caller.Project)
	set(api.HeaderAgent, caller.Agent)
	set(api.HeaderSession, caller.Session)
	set(api.HeaderClient, caller.Client)
	set(api.HeaderRole, string(caller.Role))
	return nil
}

// ServerError is a core error the server wrote into its answer. Its message is server
// text, so a person reading it (the CLI's doctor, status and export) gets it capped and
// stripped. An error that the client or a local resolver builds is not a ServerError,
// even when it is a core.Error, so the caller can cap the one and print the other whole.
// errors.As finds the core.Error beneath it as before.
type ServerError struct {
	Err *core.Error
}

// Error returns the text of the core error, as core.Error gives it.
func (e *ServerError) Error() string { return e.Err.Error() }

// Unwrap returns the core error, so a caller that asks for a *core.Error still gets it.
func (e *ServerError) Unwrap() error { return e.Err }

// failure reads the error of an answer that is not a success. When the answer
// carries a core error kind, the error is the core.Error it names. A no_route
// answer names the base URL the client was given, since a mis-set base is the
// usual cause. So does a 404 whose body is not the wire form, such as a reverse
// proxy's page, which is the same fault, so it has the kind no_route too; its
// message says the body was not a cairnbook answer. A 401 has the kind
// unauthenticated, with the client's own message, and a viewer's write keeps the
// kind read_only the server gives it, so the CLI exits with their codes and not as
// an internal failure (#195). Anything else, such as an internal failure, is a
// plain error that names the route and the status, and is not a core.Error. A
// redirect is refused with its own message, and its Location is not printed.
func failure(base, route string, resp *http.Response) error {
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		// The redirect is not followed, and its Location is not printed: it may carry what the
		// server should not show. A Cairnbook server does not redirect a call.
		return fmt.Errorf("client: %s: the server answered HTTP %d with a redirect, which a call does not follow: check the server URL", route, resp.StatusCode)
	}
	if resp.StatusCode == http.StatusUnauthorized {
		// The server answers 401 for a key that is missing, malformed, unknown or revoked, and
		// says nothing finer, so the message says only that. It names no key.
		return &core.Error{Kind: api.KindUnauthenticated, Message: fmt.Sprintf(
			"client: %s: the server refused the API key: check CAIRNBOOK_API_KEY or the client.env file", route)}
	}
	var body api.ErrorBody
	if err := json.NewDecoder(io.LimitReader(resp.Body, api.MaxBodyBytes)).Decode(&body); err == nil && body.Error != nil {
		switch {
		case body.Error.Kind == api.KindNoRoute:
			// The path is the one the client sent: the base URL, then the prefix and the route.
			return &core.Error{Kind: api.KindNoRoute, Message: fmt.Sprintf(
				"no call at %s%s%s: check the server base URL", DisplayURL(base), api.Prefix, route)}
		case isCoreKind(body.Error.Kind):
			return &ServerError{Err: body.Error}
		}
	}
	if resp.StatusCode == http.StatusNotFound {
		// A 404 that is not the wire form is usually another server's page, such as a reverse
		// proxy's, so the base URL is the likely fault (#121). It names the base URL the client
		// was given, as the no_route answer does, and says the body was not a cairnbook answer.
		return &core.Error{Kind: api.KindNoRoute, Message: fmt.Sprintf(
			"client: %s: the server answered HTTP 404 with a body that is not a cairnbook answer: check the server base URL, which the client was given as %s", route, DisplayURL(base))}
	}
	return fmt.Errorf("client: %s: the server answered HTTP %d", route, resp.StatusCode)
}

// isCoreKind reports whether kind is one a failed call returns as its core.Error:
// a core kind the caller can act on, or one of the wire kinds the caller can fix
// by changing the request, the key or the base URL (api.KindNoRoute,
// api.KindUnsupportedMediaType, api.KindReadOnly). The wire-only kind internal is
// not. A 401 is answered before the body is read, so unauthenticated is not here.
func isCoreKind(kind core.Kind) bool {
	switch kind {
	case core.KindInvalid, core.KindNotFound, core.KindRefused, core.KindOperatorOnly,
		api.KindNoRoute, api.KindUnsupportedMediaType, api.KindReadOnly:
		return true
	}
	return false
}
