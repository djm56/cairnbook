package api_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/djm56/cairnbook/internal/api"
	"github.com/djm56/cairnbook/internal/auth"
	"github.com/djm56/cairnbook/internal/core"
)

// usageRig is a real core behind the key resolver, with one key of each scope.
type usageRig struct {
	h        http.Handler
	agent    string
	operator string
	viewer   string
}

// newUsageRig opens a database and serves a real core over it, as cairnbook serve does.
func newUsageRig(t *testing.T) usageRig {
	t.Helper()
	st := openKeyStore(t)
	return usageRig{
		h:        keyedHandler(st, core.NewLocal(st)),
		agent:    addKey(t, st, "ci", auth.ScopeAgent),
		operator: addKey(t, st, "ops", auth.ScopeOperator),
		viewer:   addKey(t, st, "dash", auth.ScopeViewer),
	}
}

// oneRecord is a usage_report body of one valid record.
const oneRecord = `{"records":[{"message_id":"m1","model":"model-a","session_id":"s1","occurred_at":"2026-01-15T10:00:00Z","input_tokens":5}]}`

// priceBody is a ModelPriceSet body with a past day.
const priceBody = `{"model":"model-a","effective_from":"2020-01-01","input_price":"3","output_price":"15","cache_read_price":"0.3","cache_write_5m_price":"3.75","cache_write_1h_price":"6"}`

// TestUsageRoutesRefuseTheWrongKey checks each new route against each scope, with a real core
// behind it. A viewer's write is read_only (403) before the body is read, an agent on an operator
// route is operator_only, an agent and an operator may report, and the two reads serve an operator
// and a viewer but not an agent.
func TestUsageRoutesRefuseTheWrongKey(t *testing.T) {
	rig := newUsageRig(t)
	for _, c := range []struct {
		what   string
		route  string
		body   string
		key    string
		status int
		kind   core.Kind
	}{
		{"a viewer reporting", api.RouteUsageReport, oneRecord, rig.viewer, 403, "read_only"},
		{"a viewer setting a price", api.RouteModelPriceSet, priceBody, rig.viewer, 403, "read_only"},
		{"a viewer with a body that is not JSON", api.RouteUsageReport, "{", rig.viewer, 403, "read_only"},
		{"an agent setting a price", api.RouteModelPriceSet, priceBody, rig.agent, 403, core.KindOperatorOnly},
		{"an agent reading prices", api.RouteModelPriceList, `{}`, rig.agent, 403, core.KindOperatorOnly},
		{"an agent reading usage", api.RouteUsageSummary, `{}`, rig.agent, 403, core.KindOperatorOnly},
		{"an agent reporting", api.RouteUsageReport, oneRecord, rig.agent, 200, ""},
		{"a viewer reading prices", api.RouteModelPriceList, `{}`, rig.viewer, 200, ""},
		{"a viewer reading usage", api.RouteUsageSummary, `{}`, rig.viewer, 200, ""},
		{"an operator reading usage", api.RouteUsageSummary, `{}`, rig.operator, 200, ""},
		{"an operator setting a price", api.RouteModelPriceSet, priceBody, rig.operator, 200, ""},
	} {
		got := serve(rig.h, http.MethodPost, api.Prefix+c.route, c.body, bearer(c.key))
		if got.Code != c.status {
			t.Errorf("%s: status %d, want %d: %s", c.what, got.Code, c.status, got.Body.String())
			continue
		}
		if c.kind != "" {
			if e := errorBody(t, got); e.Kind != c.kind {
				t.Errorf("%s: kind %q, want %q", c.what, e.Kind, c.kind)
			}
		}
	}
	// The refused calls wrote nothing: the one report and the one price are all there is.
	sum := serve(rig.h, http.MethodPost, api.Prefix+api.RouteUsageSummary, `{}`, bearer(rig.viewer))
	if !strings.Contains(sum.Body.String(), `"messages":1`) {
		t.Errorf("usage after the calls = %s, want the one message reported by the agent", sum.Body.String())
	}
}

// TestUsageRoutesRefuseMalformedBodies checks that a body with a key the request does not have, a
// count of the wrong type, a key spelled in the wrong case, a repeated key or bad JSON is invalid
// (400) and writes nothing, and that usage_summary has no cursor key (it pages by offset).
func TestUsageRoutesRefuseMalformedBodies(t *testing.T) {
	rig := newUsageRig(t)
	for _, c := range []struct {
		what  string
		route string
		body  string
	}{
		{"an unknown key on a record", api.RouteUsageReport, `{"records":[{"message_id":"m1","model":"a","session_id":"s","occurred_at":"2026-01-15T10:00:00Z","cost":"1"}]}`},
		{"an unknown top-level key", api.RouteUsageReport, `{"records":[],"project":"acme-web"}`},
		{"a count that is text", api.RouteUsageReport, `{"records":[{"message_id":"m1","model":"a","session_id":"s","occurred_at":"2026-01-15T10:00:00Z","input_tokens":"5"}]}`},
		{"a count with a fraction", api.RouteUsageReport, `{"records":[{"message_id":"m1","model":"a","session_id":"s","occurred_at":"2026-01-15T10:00:00Z","input_tokens":1.5}]}`},
		{"a key in the wrong case", api.RouteUsageReport, `{"records":[{"Message_ID":"m1","model":"a","session_id":"s","occurred_at":"2026-01-15T10:00:00Z"}]}`},
		{"a repeated key", api.RouteUsageReport, `{"records":[{"message_id":"m1","message_id":"m2","model":"a","session_id":"s","occurred_at":"2026-01-15T10:00:00Z"}]}`},
		{"bad JSON", api.RouteUsageReport, `{"records":[`},
		{"a price that is a number", api.RouteModelPriceSet, `{"model":"a","input_price":3,"output_price":"1","cache_read_price":"1","cache_write_5m_price":"1","cache_write_1h_price":"1"}`},
		{"a cursor on usage_summary", api.RouteUsageSummary, `{"cursor":"x"}`},
		{"a group_by that is text", api.RouteUsageSummary, `{"group_by":"model"}`},
	} {
		key := rig.operator
		if c.route == api.RouteUsageReport {
			key = rig.agent
		}
		got := serve(rig.h, http.MethodPost, api.Prefix+c.route, c.body, bearer(key))
		if got.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400: %s", c.what, got.Code, got.Body.String())
			continue
		}
		if e := errorBody(t, got); e.Kind != core.KindInvalid {
			t.Errorf("%s: kind %q, want invalid", c.what, e.Kind)
		}
	}
	sum := serve(rig.h, http.MethodPost, api.Prefix+api.RouteUsageSummary, `{}`, bearer(rig.operator))
	if !strings.Contains(sum.Body.String(), `"messages":0`) {
		t.Errorf("usage after the refused bodies = %s, want no message", sum.Body.String())
	}
	if list := serve(rig.h, http.MethodPost, api.Prefix+api.RouteModelPriceList, `{}`, bearer(rig.operator)); !strings.Contains(list.Body.String(), `"prices":[]`) {
		t.Errorf("price list after the refused bodies = %s, want no price", list.Body.String())
	}
}

// TestUsageSummaryLeavesOutWhatItDoesNotHave checks the wire form of an unpriced, unattributed
// group: a key field that is not part of the grouping, a task that is none and a cost that is not
// known are left out of the JSON rather than written as null, zero or "0".
func TestUsageSummaryLeavesOutWhatItDoesNotHave(t *testing.T) {
	rig := newUsageRig(t)
	if got := serve(rig.h, http.MethodPost, api.Prefix+api.RouteUsageReport, oneRecord, bearer(rig.agent)); got.Code != http.StatusOK {
		t.Fatalf("report: status %d: %s", got.Code, got.Body.String())
	}
	got := serve(rig.h, http.MethodPost, api.Prefix+api.RouteUsageSummary, `{"group_by":["task","model"]}`, bearer(rig.operator))
	if got.Code != http.StatusOK {
		t.Fatalf("summary: status %d: %s", got.Code, got.Body.String())
	}
	body := got.Body.String()
	for _, absent := range []string{`"task_id"`, `"cost"`, `"price"`, `"step_id"`, `null`} {
		if strings.Contains(body, absent) {
			t.Errorf("summary %s carries %s, want it left out", body, absent)
		}
	}
	for _, present := range []string{`"currency":"USD"`, `"model":"model-a"`, `"unpriced_messages":1`, `"input_tokens":5`} {
		if !strings.Contains(body, present) {
			t.Errorf("summary %s lacks %s", body, present)
		}
	}
}

// TestUsageReportSizeLimitsAgree checks that core's limit on an encoded usage_report is the wire
// form's body cap, so a request over the one is over the other, and that a body over the cap is
// refused as a whole with 413.
func TestUsageReportSizeLimitsAgree(t *testing.T) {
	if core.MaxUsageReportBytes != api.MaxBodyBytes {
		t.Errorf("core.MaxUsageReportBytes = %d, api.MaxBodyBytes = %d, want them equal", core.MaxUsageReportBytes, api.MaxBodyBytes)
	}
	rig := newUsageRig(t)
	pad := strings.Repeat("a", api.MaxBodyBytes)
	body := `{"records":[{"message_id":"` + pad + `","model":"a","session_id":"s","occurred_at":"2026-01-15T10:00:00Z"}]}`
	got := serve(rig.h, http.MethodPost, api.Prefix+api.RouteUsageReport, body, bearer(rig.agent))
	if got.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("a body over the cap: status %d, want 413: %s", got.Code, got.Body.String())
	}
	if e := errorBody(t, got); e.Kind != core.KindInvalid {
		t.Errorf("a body over the cap: kind %q, want invalid", e.Kind)
	}
}
