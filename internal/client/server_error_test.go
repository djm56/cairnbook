package client_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"testing"

	"github.com/djm56/cairnbook/internal/api"
	"github.com/djm56/cairnbook/internal/client"
	"github.com/djm56/cairnbook/internal/core"
)

// clientCalls is every call the client makes, by its method name. Each one is driven with
// an empty request: the server under test answers before reading it.
var clientCalls = map[string]func(context.Context, *client.Client) error{
	"TaskCurrent": func(ctx context.Context, c *client.Client) error { _, err := c.TaskCurrent(ctx); return err },
	"TaskStart": func(ctx context.Context, c *client.Client) error {
		_, err := c.TaskStart(ctx, core.TaskStartRequest{})
		return err
	},
	"TaskGet": func(ctx context.Context, c *client.Client) error {
		_, err := c.TaskGet(ctx, core.TaskGetRequest{})
		return err
	},
	"TaskList": func(ctx context.Context, c *client.Client) error {
		_, err := c.TaskList(ctx, core.TaskListRequest{})
		return err
	},
	"TaskUpdate": func(ctx context.Context, c *client.Client) error {
		_, err := c.TaskUpdate(ctx, core.TaskUpdateRequest{})
		return err
	},
	"TaskClose": func(ctx context.Context, c *client.Client) error {
		_, err := c.TaskClose(ctx, core.TaskCloseRequest{})
		return err
	},
	"StepPlan": func(ctx context.Context, c *client.Client) error {
		_, err := c.StepPlan(ctx, core.StepPlanRequest{})
		return err
	},
	"StepAdd": func(ctx context.Context, c *client.Client) error {
		_, err := c.StepAdd(ctx, core.StepAddRequest{})
		return err
	},
	"StepUpdate": func(ctx context.Context, c *client.Client) error {
		_, err := c.StepUpdate(ctx, core.StepUpdateRequest{})
		return err
	},
	"EventLog": func(ctx context.Context, c *client.Client) error {
		_, err := c.EventLog(ctx, core.EventLogRequest{})
		return err
	},
	"LearningAdd": func(ctx context.Context, c *client.Client) error {
		_, err := c.LearningAdd(ctx, core.LearningAddRequest{})
		return err
	},
	"LearningList": func(ctx context.Context, c *client.Client) error {
		_, err := c.LearningList(ctx, core.LearningListRequest{})
		return err
	},
	"LearningRecommend": func(ctx context.Context, c *client.Client) error {
		_, err := c.LearningRecommend(ctx, core.LearningRecommendRequest{})
		return err
	},
	"DirectiveList": func(ctx context.Context, c *client.Client) error {
		_, err := c.DirectiveList(ctx, core.DirectiveListRequest{})
		return err
	},
	"Recall": func(ctx context.Context, c *client.Client) error {
		_, err := c.Recall(ctx, core.RecallRequest{})
		return err
	},
	"Search": func(ctx context.Context, c *client.Client) error {
		_, err := c.Search(ctx, core.SearchRequest{})
		return err
	},
	"LearningDecide": func(ctx context.Context, c *client.Client) error {
		_, err := c.LearningDecide(ctx, core.LearningDecideRequest{})
		return err
	},
	"DirectiveRatify": func(ctx context.Context, c *client.Client) error {
		_, err := c.DirectiveRatify(ctx, core.DirectiveRatifyRequest{})
		return err
	},
	"DirectiveRetire": func(ctx context.Context, c *client.Client) error {
		_, err := c.DirectiveRetire(ctx, core.DirectiveRetireRequest{})
		return err
	},
	"DirectivePropose": func(ctx context.Context, c *client.Client) error {
		_, err := c.DirectivePropose(ctx, core.DirectiveProposeRequest{})
		return err
	},
	"DirectiveProposalList": func(ctx context.Context, c *client.Client) error {
		_, err := c.DirectiveProposalList(ctx, core.DirectiveProposalListRequest{})
		return err
	},
	"DirectiveProposalDecline": func(ctx context.Context, c *client.Client) error {
		_, err := c.DirectiveProposalDecline(ctx, core.DirectiveProposalDeclineRequest{})
		return err
	},
	"DirectiveReaffirm": func(ctx context.Context, c *client.Client) error {
		_, err := c.DirectiveReaffirm(ctx, core.DirectiveReaffirmRequest{})
		return err
	},
	"ProjectSettingsSet": func(ctx context.Context, c *client.Client) error {
		_, err := c.ProjectSettingsSet(ctx, core.ProjectSettingsRequest{})
		return err
	},
	"ProjectList": func(ctx context.Context, c *client.Client) error {
		_, err := c.ProjectList(ctx, core.ProjectListRequest{})
		return err
	},
	"TaskBrowse": func(ctx context.Context, c *client.Client) error {
		_, err := c.TaskBrowse(ctx, core.TaskBrowseRequest{})
		return err
	},
	"DirectiveBrowse": func(ctx context.Context, c *client.Client) error {
		_, err := c.DirectiveBrowse(ctx, core.DirectiveBrowseRequest{})
		return err
	},
	"Dashboard": func(ctx context.Context, c *client.Client) error { _, err := c.Dashboard(ctx); return err },
	"UsageReport": func(ctx context.Context, c *client.Client) error {
		_, err := c.UsageReport(ctx, core.UsageReportRequest{})
		return err
	},
	"ModelPriceSet": func(ctx context.Context, c *client.Client) error {
		_, err := c.ModelPriceSet(ctx, core.ModelPriceSetRequest{})
		return err
	},
	"ModelPriceList": func(ctx context.Context, c *client.Client) error {
		_, err := c.ModelPriceList(ctx, core.ModelPriceListRequest{})
		return err
	},
	"UsageSummary": func(ctx context.Context, c *client.Client) error {
		_, err := c.UsageSummary(ctx, core.UsageSummaryRequest{})
		return err
	},
}

// TestClientCallsListsEveryCall checks that clientCalls names every method of the client
// that makes a call (one whose first parameter is a context), so a new call cannot miss
// TestEveryDecodedServerErrorIsMarked.
func TestClientCallsListsEveryCall(t *testing.T) {
	ctxType := reflect.TypeOf((*context.Context)(nil)).Elem()
	ct := reflect.TypeOf(&client.Client{})
	var missing []string
	for i := 0; i < ct.NumMethod(); i++ {
		m := ct.Method(i)
		if m.Type.NumIn() > 1 && m.Type.In(1) == ctxType {
			if _, ok := clientCalls[m.Name]; !ok {
				missing = append(missing, m.Name)
			}
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("clientCalls does not drive %v: add each call to the table", missing)
	}
}

// TestEveryDecodedServerErrorIsMarked checks that every call returns a *client.ServerError
// for each error kind whose message the client takes from the server's body, so the CLI
// caps and strips that text (reason in cmd/cairnbook). The core error is still beneath it.
// A no_route answer is decoded too, but the client writes its own message for it, naming
// the base URL, so it is not marked; the test checks that as well (#192).
func TestEveryDecodedServerErrorIsMarked(t *testing.T) {
	const message = "text the server wrote"
	status := map[core.Kind]int{
		core.KindInvalid:             http.StatusBadRequest,
		core.KindNotFound:            http.StatusNotFound,
		core.KindRefused:             http.StatusConflict,
		core.KindOperatorOnly:        http.StatusForbidden,
		api.KindUnsupportedMediaType: http.StatusUnsupportedMediaType,
		api.KindNoRoute:              http.StatusNotFound,
	}
	for kind, code := range status {
		c := answering(t, code, kind, message)
		for name, call := range clientCalls {
			err := call(agentCtx(), c)
			var se *client.ServerError
			marked := errors.As(err, &se)
			if core.KindOf(err) != kind {
				t.Errorf("%s, %s: kind %q (err %v), want %q", name, kind, core.KindOf(err), err, kind)
			}
			if kind == api.KindNoRoute {
				if marked {
					t.Errorf("%s: a no_route answer, whose message the client writes, is marked as server text: %v", name, err)
				}
				continue
			}
			if !marked {
				t.Errorf("%s, %s: the error arrived as %T, want a *client.ServerError", name, kind, err)
				continue
			}
			if se.Err.Message != message {
				t.Errorf("%s, %s: message %q, want the server's %q", name, kind, se.Err.Message, message)
			}
		}
	}
}

// answering starts a server that answers every call with HTTP code and a wire error of
// kind and message, and returns a client of it.
func answering(t *testing.T, code int, kind core.Kind, message string) *client.Client {
	t.Helper()
	body, err := json.Marshal(api.ErrorBody{Error: &core.Error{Kind: kind, Message: message}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	c, err := client.New(srv.URL, srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	return c
}
