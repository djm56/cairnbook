package conformance

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/djm56/cairnbook/internal/core"
)

// The cases of token usage and prices: usage_report (CONTRACT §4), ModelPriceSet (§8),
// model_price_list and usage_summary (§8.1), and items 64 to 79 of §9. They are the 8b exit check of
// docs/PLAN.md. A case that needs a price date uses a day far in the past or far ahead, never a day
// near today, since the suite cannot move the server's clock and a case must not fail near UTC
// midnight. A case that needs the viewer's refusal of a write is in internal/api, since core does not
// see a viewer's write and the wire form does.

// Names and days the cases share. Every price day is in the past, so every price is in force when it is
// added, and a day far ahead is refused whatever day the suite runs.
const (
	modelA   = "model-a"
	modelB   = "model-b"
	dayOne   = "2020-01-01"
	dayTwo   = "2021-01-01"
	dayAhead = "2999-01-01"
	// stamp is the message time of most records, a fixed UTC time. It only decides the day a message
	// is grouped under.
	stamp = "2026-01-15T10:00:00Z"
)

// The fixed reasons of CONTRACT §8 and §9 item 72.
const (
	reasonFuture    = "effective_from must not be after today (UTC)"
	reasonBackdated = "effective_from must not be earlier than the latest price date for this model"
)

// The costs of one message made by usageRec, in US dollars with nine decimal places. A message has
// 1,000,000 input, 2,000,000 cache read, 400,000 five-minute and 100,000 one-hour cache-write tokens, and
// the output tokens its name says. At price A (3.00, 15.00, 0.30, 3.75 and 6.00) a message with 100,000
// output tokens costs 3.00 + 1.50 + 0.60 + 1.50 + 0.60. Price B is twice price A.
const (
	costA100k = "7.200000000"
	costA200k = "8.700000000"
	costB100k = "14.400000000"
)

// usageRec returns a usage record of message id for model with out output tokens, in session sess-1.
func usageRec(id, model string, out int64) core.UsageRecord {
	return core.UsageRecord{
		MessageID: id, Model: model, SessionID: "sess-1", OccurredAt: stamp,
		InputTokens: core.NewCount(1_000_000), OutputTokens: core.NewCount(out), CacheReadTokens: core.NewCount(2_000_000),
		CacheWrite5mTokens: core.NewCount(400_000), CacheWrite1hTokens: core.NewCount(100_000),
	}
}

// withCount returns r with the count of field (a key of CONTRACT §4, such as input_tokens) set to the
// JSON number lit, written exactly so, which may be a number that is not a whole count. lit and field
// are constants of the cases, so a mistake in one is a fault in the suite and panics.
func withCount(r core.UsageRecord, field, lit string) core.UsageRecord {
	c, err := core.ParseCount(lit)
	if err != nil {
		panic(err)
	}
	switch field {
	case "input_tokens":
		r.InputTokens = c
	case "output_tokens":
		r.OutputTokens = c
	case "cache_read_tokens":
		r.CacheReadTokens = c
	case "cache_write_5m_tokens":
		r.CacheWrite5mTokens = c
	case "cache_write_1h_tokens":
		r.CacheWrite1hTokens = c
	default:
		panic("conformance: no count field " + field)
	}
	return r
}

// report sends one usage_report of recs as ctx and fails the case on an error.
func report(t T, s core.Service, ctx context.Context, recs ...core.UsageRecord) *core.UsageReportResult {
	t.Helper()
	return must(s.UsageReport(ctx, core.UsageReportRequest{Records: recs}))(t)
}

// priceRequest returns the ModelPriceSet request of model on day at price A, or at price B when double.
func priceRequest(model, day string, double bool) core.ModelPriceSetRequest {
	if double {
		return core.ModelPriceSetRequest{
			Model: model, EffectiveFrom: day, InputPrice: "6.00", OutputPrice: "30.00",
			CacheReadPrice: "0.60", CacheWrite5mPrice: "7.50", CacheWrite1hPrice: "12.00",
		}
	}
	return core.ModelPriceSetRequest{
		Model: model, EffectiveFrom: day, InputPrice: "3.00", OutputPrice: "15.00",
		CacheReadPrice: "0.30", CacheWrite5mPrice: "3.75", CacheWrite1hPrice: "6.00",
	}
}

// setPrice adds a price for model on day as the operator and fails the case on an error.
func setPrice(t T, s core.Service, model, day string, double bool) *core.ModelPrice {
	t.Helper()
	return must(s.ModelPriceSet(op(), priceRequest(model, day, double)))(t)
}

// summarize reads usage_summary as the operator.
func summarize(t T, s core.Service, req core.UsageSummaryRequest) *core.UsageSummary {
	t.Helper()
	return must(s.UsageSummary(op(), req))(t)
}

// totals reads the figures over every message, as the operator.
func totals(t T, s core.Service) core.UsageFigures {
	t.Helper()
	return summarize(t, s, core.UsageSummaryRequest{}).Totals
}

// abandon abandons task id, which frees the project's active slot for another task.
func abandon(t T, s core.Service, id string) {
	t.Helper()
	must(s.TaskUpdate(mainCtx(), core.TaskUpdateRequest{ID: id, Status: ptr(core.TaskAbandoned), Reason: "next task"}))(t)
}

// startStep starts step number n of task id.
func startStep(t T, s core.Service, id string, n int) {
	t.Helper()
	must(s.StepUpdate(mainCtx(), core.StepUpdateRequest{TaskID: id, Step: core.NumberRef(n), Action: core.StepStart}))(t)
}

// messageOf returns the message of a core error, or "" for any other error.
func messageOf(err error) string {
	var ce *core.Error
	if errors.As(err, &ce) {
		return ce.Message
	}
	return ""
}

// wantCost fails the case unless the cost of f is exactly want. An empty want means no cost at all.
func wantCost(t T, what string, f core.UsageFigures, want string) {
	t.Helper()
	if f.Cost != want {
		t.Errorf("%s: cost %q, want %q", what, f.Cost, want)
	}
}

// rowForModel returns the group of the summary whose model is model, or nil.
func rowForModel(sum *core.UsageSummary, model string) *core.UsageSummaryRow {
	for i := range sum.Rows {
		if m := sum.Rows[i].Model; m != nil && *m == model {
			return &sum.Rows[i]
		}
	}
	return nil
}

// rowForTask returns the group of the summary with task id (an empty id means the group with no task),
// or nil.
func rowForTask(sum *core.UsageSummary, id string) *core.UsageSummaryRow {
	for i := range sum.Rows {
		r := &sum.Rows[i]
		if (id == "" && r.TaskID == nil) || (r.TaskID != nil && *r.TaskID == id) {
			return r
		}
	}
	return nil
}

// strOf returns the text behind a key pointer, or "<none>" for a field left out.
func strOf(p *string) string {
	if p == nil {
		return "<none>"
	}
	return *p
}

var usageCases = []Case{
	{"usage/resent_batch_adds_no_row", func(t T, s core.Service) {
		// CONTRACT §9 item 66: a message id is reported once. A batch sent again gives accepted 0, and an
		// id twice in one call is handled in order, as if sent in two calls.
		first := report(t, s, mainCtx(), usageRec("m1", modelA, 100), usageRec("m2", modelA, 100))
		if first.Accepted != 2 || first.Updated+first.Ignored+first.Rejected != 0 {
			t.Fatalf("first report = %+v, want 2 accepted", first)
		}
		again := report(t, s, mainCtx(), usageRec("m1", modelA, 100), usageRec("m2", modelA, 100))
		if again.Accepted != 0 || again.Ignored != 2 || again.Updated != 0 || again.Rejected != 0 {
			t.Errorf("the same batch again = %+v, want accepted 0 and ignored 2", again)
		}
		twice := report(t, s, mainCtx(), usageRec("m3", modelA, 100), usageRec("m3", modelA, 100))
		if twice.Accepted != 1 || twice.Ignored != 1 {
			t.Errorf("an id twice in one call = %+v, want one accepted and one ignored", twice)
		}
		if got := totals(t, s).Messages; got != 3 {
			t.Errorf("messages after the reports = %d, want 3: a resent id made a row", got)
		}
	}},
	{"usage/larger_output_replaces_the_counts", func(t T, s core.Service) {
		// CONTRACT §9 item 67: a larger output replaces all five counts and counts as updated; an equal or
		// smaller one is ignored; the row's task and step stay where they were first attributed.
		one := startTask(t, s, mainCtx(), "first", "build")
		startStep(t, s, one.ID, 1)
		report(t, s, mainCtx(), usageRec("m1", modelA, 100))

		bigger := usageRec("m1", modelA, 200)
		bigger.InputTokens, bigger.CacheReadTokens = core.NewCount(5), core.NewCount(6)
		bigger.CacheWrite5mTokens, bigger.CacheWrite1hTokens = core.NewCount(7), core.NewCount(8)
		if got := report(t, s, mainCtx(), bigger); got.Updated != 1 || got.Accepted != 0 || got.TaskID != "" {
			t.Errorf("a larger output = %+v, want updated 1, accepted 0, and no task named (no new row)", got)
		}
		f := totals(t, s)
		if f.Messages != 1 || f.InputTokens != 5 || f.OutputTokens != 200 || f.CacheReadTokens != 6 || f.CacheWrite5mTokens != 7 || f.CacheWrite1hTokens != 8 {
			t.Errorf("counts after the larger output = %+v, want all five replaced together", f)
		}
		for _, out := range []int64{200, 150} {
			if got := report(t, s, mainCtx(), usageRec("m1", modelA, out)); got.Ignored != 1 || got.Updated != 0 {
				t.Errorf("output %d against a held 200 = %+v, want ignored: the earlier one wins a tie", out, got)
			}
		}
		if f := totals(t, s); f.OutputTokens != 200 || f.InputTokens != 5 {
			t.Errorf("counts after the ignored reports = %+v, want them unchanged", f)
		}

		// The task moves on, and a still larger output replaces the counts of the same row: its task and
		// step stay with the first task.
		abandon(t, s, one.ID)
		two := startTask(t, s, mainCtx(), "second", "other")
		startStep(t, s, two.ID, 1)
		if got := report(t, s, mainCtx(), usageRec("m1", modelA, 300)); got.Updated != 1 {
			t.Fatalf("a larger output after the task moved on = %+v, want updated", got)
		}
		byTask := summarize(t, s, core.UsageSummaryRequest{GroupBy: []string{"task"}})
		if len(byTask.Rows) != 1 || rowForTask(byTask, one.ID) == nil || byTask.Rows[0].OutputTokens != 300 {
			t.Errorf("usage by task = %+v, want the one row on the first task with the new counts", byTask.Rows)
		}
		byStep := summarize(t, s, core.UsageSummaryRequest{GroupBy: []string{"step"}})
		if len(byStep.Rows) != 1 || byStep.Rows[0].StepID == nil || *byStep.Rows[0].StepID != one.Steps[0].ID {
			t.Errorf("usage by step = %+v, want the one row on the first task's step", byStep.Rows)
		}
	}},
	{"usage/attributed_at_report_time", func(t T, s core.Service) {
		// CONTRACT §9 items 68, 69 and 70: a new row goes to the project's active task and that task's
		// active step at the moment the report arrives, and has neither with none; a pending step is not
		// current; a subagent's usage goes to the same step; and nothing is attributed again later.
		none := report(t, s, mainCtx(), usageRec("u0", modelA, 100))
		if none.Accepted != 1 || none.TaskID != "" || none.StepID != nil {
			t.Errorf("with no active task = %+v, want an unattributed row and no task or step named", none)
		}
		task := startTask(t, s, mainCtx(), "work", "one", "two")
		noStep := report(t, s, mainCtx(), usageRec("u1", modelA, 100))
		if noStep.TaskID != task.ID || noStep.StepID != nil {
			t.Errorf("with a task and no active step = %+v, want task %s and no step: a pending step is not current", noStep, task.ID)
		}
		startStep(t, s, task.ID, 1)
		sub := usageRec("u3", modelA, 100)
		sub.AgentID, sub.AgentType = "agent-1", "reviewer"
		on := report(t, s, mainCtx(), usageRec("u2", modelA, 100), sub)
		if on.Accepted != 2 || on.TaskID != task.ID || on.StepID == nil || *on.StepID != task.Steps[0].ID {
			t.Errorf("with an active step = %+v, want task %s and step %d", on, task.ID, task.Steps[0].ID)
		}
		// The first step is finished and the second started: the next row goes to the second.
		must(s.StepUpdate(mainCtx(), core.StepUpdateRequest{TaskID: task.ID, Step: core.NumberRef(1), Action: core.StepFinish, Summary: "done"}))(t)
		startStep(t, s, task.ID, 2)
		later := report(t, s, mainCtx(), usageRec("u4", modelA, 100))
		if later.StepID == nil || *later.StepID != task.Steps[1].ID {
			t.Errorf("after the second step started = %+v, want step %d", later, task.Steps[1].ID)
		}
		// A message reported again is not attributed again.
		if again := report(t, s, mainCtx(), usageRec("u0", modelA, 100)); again.Ignored != 1 {
			t.Errorf("an unattributed row reported again = %+v, want ignored", again)
		}

		byStep := summarize(t, s, core.UsageSummaryRequest{GroupBy: []string{"step"}})
		got := map[string]int64{}
		for _, r := range byStep.Rows {
			key := "none"
			if r.StepID != nil {
				key = fmt.Sprint(*r.StepID)
			}
			got[key] = r.Messages
		}
		want := map[string]int64{"none": 2, fmt.Sprint(task.Steps[0].ID): 2, fmt.Sprint(task.Steps[1].ID): 1}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("messages by step = %v, want %v (u0 and u1 have no step)", got, want)
		}
		byTask := summarize(t, s, core.UsageSummaryRequest{GroupBy: []string{"task"}})
		if r := rowForTask(byTask, task.ID); r == nil || r.Messages != 4 {
			t.Errorf("task row = %+v, want 4 messages", r)
		}
		if r := rowForTask(byTask, ""); r == nil || r.Messages != 1 {
			t.Errorf("row with no task = %+v, want the one message reported before the task", r)
		}
		byAgent := summarize(t, s, core.UsageSummaryRequest{GroupBy: []string{"agent_type"}})
		if len(byAgent.Rows) != 2 || strOf(byAgent.Rows[0].AgentType) != "reviewer" || byAgent.Rows[0].Messages != 1 ||
			byAgent.Rows[1].AgentType != nil || byAgent.Rows[1].Messages != 4 {
			t.Errorf("messages by agent type = %+v, want reviewer 1, then the main session (no agent_type field) 4", byAgent.Rows)
		}
	}},
	{"usage/batch_limits_and_malformed_requests", func(t T, s core.Service) {
		// CONTRACT §4 and §9 item 65: a call is invalid only when the request as a whole is malformed:
		// no records, more than 500, or a body over 1 MiB. Nothing is written then. 500 records pass.
		_, err := s.UsageReport(mainCtx(), core.UsageReportRequest{})
		wantKind(t, err, core.KindInvalid, "usage_report with no records")
		_, err = s.UsageReport(mainCtx(), core.UsageReportRequest{Records: []core.UsageRecord{}})
		wantKind(t, err, core.KindInvalid, "usage_report with an empty list")

		many := make([]core.UsageRecord, 0, 501)
		for i := 0; i < 501; i++ {
			many = append(many, usageRec(fmt.Sprintf("many-%03d", i), modelA, 1))
		}
		_, err = s.UsageReport(mainCtx(), core.UsageReportRequest{Records: many})
		wantKind(t, err, core.KindInvalid, "usage_report with 501 records")

		// 500 valid records with long ids and models made of less-than signs, which JSON writes as six
		// bytes each: the body is about 1.2 MB, a little over the 1 MiB cap. (A body far over the cap
		// could make the server answer before the client has sent it all.)
		wide := strings.Repeat("<", 150)
		big := make([]core.UsageRecord, 0, 500)
		for i := 0; i < 500; i++ {
			big = append(big, usageRec(fmt.Sprintf("%s%03d", wide, i), strings.Repeat("<", 200), 1))
		}
		_, err = s.UsageReport(mainCtx(), core.UsageReportRequest{Records: big})
		wantKind(t, err, core.KindInvalid, "usage_report over 1 MiB")
		if got := totals(t, s).Messages; got != 0 {
			t.Fatalf("messages after the refused calls = %d, want 0: nothing is written for a malformed request", got)
		}

		if got := report(t, s, mainCtx(), many[:500]...); got.Accepted != 500 {
			t.Errorf("500 records = %+v, want 500 accepted", got)
		}
		if got := totals(t, s).Messages; got != 500 {
			t.Errorf("messages after 500 records = %d, want 500", got)
		}
	}},
	{"usage/bad_records_are_rejected_alone", func(t T, s core.Service) {
		// CONTRACT §4 and §9 item 65: a record that breaks a field rule is rejected, counted and listed
		// with a fixed reason, and the records around it are written. The limits are in bytes. The
		// reason never carries the record's content.
		long := func(n int) string { return strings.Repeat("a", n) }
		withTime := func(r core.UsageRecord, at string) core.UsageRecord { r.OccurredAt = at; return r }
		for _, c := range []struct {
			name   string
			rec    core.UsageRecord
			field  string
			reason string
		}{
			{"a missing message id", usageRec("", modelA, 1), "message_id", "is required"},
			{"a missing model", usageRec("x", "", 1), "model", "is required"},
			{"a missing session id", func() core.UsageRecord { r := usageRec("x", modelA, 1); r.SessionID = ""; return r }(), "session_id", "is required"},
			{"a message id of 201 bytes", usageRec(long(201), modelA, 1), "message_id", "is longer than 200 bytes"},
			{"a model of 101 two-byte characters", usageRec("x", strings.Repeat("é", 101), 1), "model", "is longer than 200 bytes"},
			{"a control character", func() core.UsageRecord { r := usageRec("x", modelA, 1); r.SessionID = "secret\ntext"; return r }(), "session_id", "has a control character"},
			{"a space at the start of an agent id", func() core.UsageRecord { r := usageRec("x", modelA, 1); r.AgentID = " secret"; return r }(), "agent_id", "has a space at an end"},
			{"a space at the end of an agent type", func() core.UsageRecord { r := usageRec("x", modelA, 1); r.AgentType = "secret "; return r }(), "agent_type", "has a space at an end"},
			{"a negative count", func() core.UsageRecord { r := usageRec("x", modelA, 1); r.InputTokens = core.NewCount(-1); return r }(), "input_tokens", "is not from 0 to 1000000000"},
			{"a count over the limit", func() core.UsageRecord {
				r := usageRec("x", modelA, 1)
				r.CacheWrite1hTokens = core.NewCount(1_000_000_001)
				return r
			}(), "cache_write_1h_tokens", "is not from 0 to 1000000000"},
			{"a count with a fraction", withCount(usageRec("x", modelA, 1), "output_tokens", "1.5"), "output_tokens", "is not from 0 to 1000000000"},
			{"a count of 1.0000000001", withCount(usageRec("x", modelA, 1), "input_tokens", "1.0000000001"), "input_tokens", "is not from 0 to 1000000000"},
			{"a count of 1e-1", withCount(usageRec("x", modelA, 1), "cache_read_tokens", "1e-1"), "cache_read_tokens", "is not from 0 to 1000000000"},
			{"a count beyond any integer", withCount(usageRec("x", modelA, 1), "cache_write_5m_tokens", "99999999999999999999"), "cache_write_5m_tokens", "is not from 0 to 1000000000"},
			{"a count of 1e1000", withCount(usageRec("x", modelA, 1), "input_tokens", "1e1000"), "input_tokens", "is not from 0 to 1000000000"},
			{"an output over the limit", usageRec("x", modelA, 1_000_000_001), "output_tokens", "is not from 0 to 1000000000"},
			{"no time", withTime(usageRec("x", modelA, 1), ""), "occurred_at", "is required"},
			{"a time of 65 bytes", withTime(usageRec("x", modelA, 1), "2026-12-15T10:00:00."+strings.Repeat("0", 44)+"Z"), "occurred_at", "is longer than 64 bytes"},
			{"a time that is not RFC 3339", withTime(usageRec("x", modelA, 1), "yesterday"), "occurred_at", "is not an RFC 3339 time"},
			{"a day with no time", withTime(usageRec("x", modelA, 1), "2026-12-15"), "occurred_at", "is not an RFC 3339 time"},
		} {
			got := report(t, s, mainCtx(), usageRec("good-before-"+c.name, modelA, 1), c.rec, usageRec("good-after-"+c.name, modelA, 1))
			if got.Accepted != 2 || got.Rejected != 1 || len(got.Errors) != 1 {
				t.Errorf("%s: result %+v, want 2 accepted and 1 rejected with one error", c.name, got)
				continue
			}
			if e := got.Errors[0]; e.Index != 1 || e.Field != c.field || e.Reason != c.reason {
				t.Errorf("%s: error %+v, want index 1, field %s, reason %q", c.name, e, c.field, c.reason)
			}
			if strings.Contains(fmt.Sprintf("%+v", got), "secret") {
				t.Errorf("%s: the result carries the record's content: %+v", c.name, got)
			}
		}

		// The limits themselves pass: 200 bytes of text and a 64-byte time.
		edge := usageRec(long(200), long(200), 1)
		edge.SessionID, edge.OccurredAt = long(200), "2026-12-15T10:00:00."+strings.Repeat("0", 43)+"Z"
		if got := report(t, s, mainCtx(), edge); got.Accepted != 1 || got.Rejected != 0 {
			t.Errorf("a record at the limits = %+v, want accepted", got)
		}

		// More than 20 bad records: rejected is the full count and errors lists the first 20, in order.
		batch := make([]core.UsageRecord, 0, 31)
		for i := 0; i < 30; i++ {
			batch = append(batch, usageRec("", modelA, 1))
		}
		batch = append(batch, usageRec("last-one", modelA, 1))
		got := report(t, s, mainCtx(), batch...)
		if got.Rejected != 30 || got.Accepted != 1 || len(got.Errors) != 20 || got.Errors[0].Index != 0 || got.Errors[19].Index != 19 {
			t.Errorf("30 bad records = rejected %d, accepted %d, %d errors; want 30, 1 and the first 20", got.Rejected, got.Accepted, len(got.Errors))
		}
		if got.Accepted+got.Updated+got.Ignored+got.Rejected != len(batch) {
			t.Errorf("the four counts of %+v do not add up to the %d records sent", got, len(batch))
		}
		// No error list at all when nothing was rejected.
		if ok := report(t, s, mainCtx(), usageRec("clean", modelA, 1)); ok.Errors != nil {
			t.Errorf("errors on a clean report = %+v, want none", ok.Errors)
		}
	}},
	{"usage/counts_written_as_whole_numbers_are_accepted", func(t T, s core.Service) {
		// CONTRACT §4: a count is a whole number from 0 to 1,000,000,000, however the JSON writes it. 1e3 and
		// 2.0 are 1000 and 2, with no rounding, and a rejected count beside them costs the others nothing.
		odd := usageRec("odd", modelA, 1)
		odd = withCount(odd, "input_tokens", "1e3")
		odd = withCount(odd, "output_tokens", "2.0")
		odd = withCount(odd, "cache_read_tokens", "1.5e1")
		odd = withCount(odd, "cache_write_5m_tokens", "0")
		odd = withCount(odd, "cache_write_1h_tokens", "0.0e5")
		got := report(t, s, mainCtx(), usageRec("good", modelA, 7), odd, withCount(usageRec("bad", modelA, 1), "input_tokens", "1.5"))
		if got.Accepted != 2 || got.Rejected != 1 || len(got.Errors) != 1 || got.Errors[0].Index != 2 || got.Errors[0].Field != "input_tokens" {
			t.Fatalf("a good record, one written 1e3 and 2.0, and one with 1.5 = %+v, want 2 accepted and the third rejected", got)
		}
		f := totals(t, s)
		if f.Messages != 2 || f.InputTokens != 1_001_000 || f.OutputTokens != 9 || f.CacheReadTokens != 2_000_015 ||
			f.CacheWrite5mTokens != 400_000 || f.CacheWrite1hTokens != 100_000 {
			t.Errorf("totals = %+v, want the counts as written: input 1001000, output 9, cache read 2000015", f)
		}
	}},
	{"usage/another_projects_message_is_ignored", func(t T, s core.Service) {
		// CONTRACT §9 item 77: a record names no project, so a new row is the caller's. An id held by
		// another project is ignored, whatever its counts, and is never moved or changed.
		task := startTask(t, s, as(projA, "main"), "work", "one")
		report(t, s, as(projA, "main"), usageRec("shared", modelA, 100))
		got := report(t, s, as(projB, "main"), usageRec("shared", modelA, 999_999), usageRec("own", modelA, 5))
		if got.Ignored != 1 || got.Accepted != 1 || got.Updated != 0 {
			t.Errorf("project B reporting A's id = %+v, want it ignored and its own message accepted", got)
		}
		a := summarize(t, s, core.UsageSummaryRequest{Project: projA})
		if a.Totals.Messages != 1 || a.Totals.OutputTokens != 100 {
			t.Errorf("project A usage = %+v, want its one message with the counts it was reported with", a.Totals)
		}
		b := summarize(t, s, core.UsageSummaryRequest{Project: projB, GroupBy: []string{"task"}})
		if b.Totals.Messages != 1 || b.Totals.OutputTokens != 5 || rowForTask(b, "") == nil || rowForTask(b, task.ID) != nil {
			t.Errorf("project B usage = %+v, want only its own message, with no task (project A's task is not its)", b.Rows)
		}
		// The ignored record in B's call did not take A's attribution, and a larger output from A's own
		// project still updates it.
		if again := report(t, s, as(projA, "main"), usageRec("shared", modelA, 200)); again.Updated != 1 {
			t.Errorf("a larger output from the owner = %+v, want updated", again)
		}
	}},
	{"usage/cost_comes_from_the_locked_price", func(t T, s core.Service) {
		// CONTRACT §9 items 73, 74 and 78: a message of a task costs its task's locked price for its
		// model, exact, as text with nine decimal places. A model with no price shows its tokens and no
		// cost, never zero, and counts in unpriced_messages. The price object is on a row grouped by
		// model and task only, and carries the locked price.
		price := setPrice(t, s, modelA, dayOne, false)
		task := startTask(t, s, mainCtx(), "work", "one")
		startStep(t, s, task.ID, 1)
		report(t, s, mainCtx(), usageRec("a1", modelA, 100_000), usageRec("a2", modelA, 200_000), usageRec("b1", modelB, 100_000))

		byModel := summarize(t, s, core.UsageSummaryRequest{})
		if byModel.Currency != "USD" || byModel.Total != 2 || len(byModel.Rows) != 2 {
			t.Fatalf("by model = %+v, want USD and two groups", byModel)
		}
		a, b := byModel.Rows[0], byModel.Rows[1]
		if strOf(a.Model) != modelA || strOf(b.Model) != modelB {
			t.Fatalf("groups = %s, %s; want model-a then model-b, in order", strOf(a.Model), strOf(b.Model))
		}
		wantCost(t, "model-a", a.UsageFigures, "15.900000000") // 7.2 + 8.7
		if a.Messages != 2 || a.UnpricedMessages != 0 || a.InputTokens != 2_000_000 || a.OutputTokens != 300_000 || a.CacheReadTokens != 4_000_000 ||
			a.CacheWrite5mTokens != 800_000 || a.CacheWrite1hTokens != 200_000 {
			t.Errorf("model-a figures = %+v", a.UsageFigures)
		}
		wantCost(t, "model-b (no price)", b.UsageFigures, "")
		if b.Messages != 1 || b.UnpricedMessages != 1 || b.OutputTokens != 100_000 {
			t.Errorf("model-b figures = %+v, want its tokens and one unpriced message", b.UsageFigures)
		}
		wantCost(t, "totals", byModel.Totals, "15.900000000")
		if byModel.Totals.Messages != 3 || byModel.Totals.UnpricedMessages != 1 {
			t.Errorf("totals = %+v, want 3 messages and 1 unpriced", byModel.Totals)
		}
		if a.Price != nil {
			t.Errorf("a model-only grouping carries a price object %+v, want none", a.Price)
		}

		byTaskModel := summarize(t, s, core.UsageSummaryRequest{GroupBy: []string{"task", "model"}})
		if len(byTaskModel.Rows) != 2 {
			t.Fatalf("by task and model = %d groups, want 2", len(byTaskModel.Rows))
		}
		p := byTaskModel.Rows[0].Price
		if p == nil || p.PriceID != price.ID || p.InputPrice != "3.00" || p.OutputPrice != "15.00" || p.CacheReadPrice != "0.30" ||
			p.CacheWrite5mPrice != "3.75" || p.CacheWrite1hPrice != "6.00" || p.LockedAt.IsZero() {
			t.Errorf("price object of model-a = %+v, want the locked price %d at 3.00, 15.00, 0.30, 3.75 and 6.00 with a lock time", p, price.ID)
		}
		if byTaskModel.Rows[1].Price != nil {
			t.Errorf("price object of the unpriced model = %+v, want none", byTaskModel.Rows[1].Price)
		}
		byFilter := summarize(t, s, core.UsageSummaryRequest{TaskID: task.ID})
		if r := rowForModel(byFilter, modelA); r == nil || r.Price == nil || r.Price.PriceID != price.ID {
			t.Errorf("model grouping under a task filter = %+v, want the price object", r)
		}
		byStep := summarize(t, s, core.UsageSummaryRequest{GroupBy: []string{"step", "model"}})
		for _, r := range byStep.Rows {
			if r.Price != nil {
				t.Errorf("a grouping with a step carries a price object %+v, want none", r.Price)
			}
		}
	}},
	{"usage/later_price_leaves_a_locked_task_unchanged", func(t T, s core.Service) {
		// CONTRACT §9 item 78, the operator's requirement: a price added after a task's lock never
		// changes that task's cost, and a task that locks after it uses it.
		priceA := setPrice(t, s, modelA, dayOne, false)
		one := startTask(t, s, mainCtx(), "first", "one")
		report(t, s, mainCtx(), usageRec("x1", modelA, 100_000))

		priceB := setPrice(t, s, modelA, dayTwo, true)
		if priceB.ID == priceA.ID {
			t.Fatalf("the second price has the first's id %d", priceA.ID)
		}
		report(t, s, mainCtx(), usageRec("x2", modelA, 100_000))
		first := summarize(t, s, core.UsageSummaryRequest{TaskID: one.ID})
		wantCost(t, "the first task, two messages", first.Totals, "14.400000000") // 2 x 7.2 at the locked price A
		if r := rowForModel(first, modelA); r == nil || r.Price == nil || r.Price.PriceID != priceA.ID {
			t.Errorf("the first task's price = %+v, want its lock on price %d, which the later price did not change", r, priceA.ID)
		}

		abandon(t, s, one.ID)
		two := startTask(t, s, mainCtx(), "second", "one")
		report(t, s, mainCtx(), usageRec("y1", modelA, 100_000))
		second := summarize(t, s, core.UsageSummaryRequest{TaskID: two.ID})
		wantCost(t, "the second task, one message", second.Totals, costB100k)
		if r := rowForModel(second, modelA); r == nil || r.Price == nil || r.Price.PriceID != priceB.ID || r.Price.InputPrice != "6.00" {
			t.Errorf("the second task's price = %+v, want the later price %d", r, priceB.ID)
		}
		// The first task's cost is as it was.
		again := summarize(t, s, core.UsageSummaryRequest{TaskID: one.ID})
		wantCost(t, "the first task after the second locked", again.Totals, "14.400000000")
		wantCost(t, "every task", totals(t, s), "28.800000000")
	}},
	{"usage/unpriced_model_locks_when_its_first_price_is_added", func(t T, s core.Service) {
		// CONTRACT §9 items 74 and 78: usage of a model with no price has no cost. When its first price is
		// added, with a day in the past, the tasks with usage of the model are locked to the row just
		// added, and the rows with no task get it as their own price. A later price changes neither.
		report(t, s, mainCtx(), usageRec("n1", modelA, 100_000)) // no task
		task := startTask(t, s, mainCtx(), "work", "one")
		report(t, s, mainCtx(), usageRec("t1", modelA, 100_000))
		before := summarize(t, s, core.UsageSummaryRequest{})
		wantCost(t, "before any price", before.Totals, "")
		if before.Totals.UnpricedMessages != 2 || before.Totals.Messages != 2 {
			t.Errorf("totals before any price = %+v, want 2 messages, both unpriced", before.Totals)
		}
		list := must(s.ModelPriceList(op(), core.ModelPriceListRequest{}))(t)
		if len(list.Prices) != 0 || len(list.Unpriced) != 1 || list.Unpriced[0] != (core.UnpricedModel{Model: modelA, Messages: 2, Tokens: 7_200_000}) {
			t.Errorf("price list before any price = %+v, want no price and model-a unpriced with 2 messages and 7200000 tokens", list)
		}

		first := setPrice(t, s, modelA, dayOne, false)
		after := summarize(t, s, core.UsageSummaryRequest{GroupBy: []string{"task", "model"}})
		for _, id := range []string{task.ID, ""} {
			r := rowForTask(after, id)
			if r == nil {
				t.Fatalf("no row for task %q after the price", id)
			}
			wantCost(t, "task "+id+" after its model's first price", r.UsageFigures, costA100k)
			if r.UnpricedMessages != 0 {
				t.Errorf("task %q still has %d unpriced messages", id, r.UnpricedMessages)
			}
		}
		if r := rowForTask(after, task.ID); r.Price == nil || r.Price.PriceID != first.ID {
			t.Errorf("the task's lock = %+v, want the row just added, %d, though its day is in the past", r.Price, first.ID)
		}
		if r := rowForTask(after, ""); r.Price != nil {
			t.Errorf("the no-task row has a price object %+v, want none: only a task has a lock", r.Price)
		}
		if list := must(s.ModelPriceList(op(), core.ModelPriceListRequest{}))(t); len(list.Unpriced) != 0 {
			t.Errorf("unpriced models after the price = %+v, want none", list.Unpriced)
		}

		// A later price changes neither the lock nor the no-task row's price. A no-task row recorded
		// after it takes it.
		setPrice(t, s, modelA, dayTwo, true)
		abandon(t, s, task.ID)
		report(t, s, mainCtx(), usageRec("n2", modelA, 100_000))
		final := summarize(t, s, core.UsageSummaryRequest{GroupBy: []string{"task"}})
		wantCost(t, "the task after a later price", rowForTask(final, task.ID).UsageFigures, costA100k)
		wantCost(t, "no-task rows: n1 at the first price and n2 at the later one", rowForTask(final, "").UsageFigures, "21.600000000")
	}},
	{"usage/racing_reports_make_one_lock", func(t T, s core.Service) {
		// CONTRACT §9 item 78: two reports of one task and model racing make one lock, and the second
		// finds the first's. A second lock would fail the unique (task, model) and the call, so every
		// report must succeed and every message must be priced at the one price.
		price := setPrice(t, s, modelA, dayOne, false)
		task := startTask(t, s, mainCtx(), "work", "one")
		const racers = 8
		var wg sync.WaitGroup
		errs := make(chan error, racers)
		for i := 0; i < racers; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				_, err := s.UsageReport(mainCtx(), core.UsageReportRequest{Records: []core.UsageRecord{usageRec(fmt.Sprintf("race-%d", i), modelA, 100_000)}})
				errs <- err
			}(i)
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Errorf("a racing report failed: %v", err)
			}
		}
		sum := summarize(t, s, core.UsageSummaryRequest{GroupBy: []string{"task", "model"}})
		r := rowForTask(sum, task.ID)
		if r == nil || r.Messages != racers || r.UnpricedMessages != 0 || r.Price == nil || r.Price.PriceID != price.ID {
			t.Fatalf("usage of the task = %+v, want %d messages, all priced at the one lock on price %d", r, racers, price.ID)
		}
		wantCost(t, "the racing messages", r.UsageFigures, "57.600000000") // 8 x 7.2
	}},
	{"price/backdated_row_refused_and_same_day_accepted", func(t T, s core.Service) {
		// CONTRACT §8 and §9 item 72: for a model that has a price, a day earlier than its latest
		// effective_from is invalid, with the fixed reason, and writes no row; the same day is accepted;
		// a model with no price may take any past day.
		setPrice(t, s, modelA, "2021-06-01", false)
		_, err := s.ModelPriceSet(op(), priceRequest(modelA, "2021-05-31", true))
		wantKind(t, err, core.KindInvalid, "a price a day before the model's latest")
		if got := messageOf(err); got != reasonBackdated {
			t.Errorf("backdated refusal = %q, want the fixed reason %q", got, reasonBackdated)
		}
		list := must(s.ModelPriceList(op(), core.ModelPriceListRequest{Model: modelA}))(t)
		if len(list.Prices) != 1 {
			t.Errorf("prices of model-a after the refusal = %d, want 1: the refused call wrote a row", len(list.Prices))
		}
		same := setPrice(t, s, modelA, "2021-06-01", true)
		later := setPrice(t, s, modelA, "2021-07-01", false)
		if got := must(s.ModelPriceList(op(), core.ModelPriceListRequest{Model: modelA}))(t); len(got.Prices) != 3 || got.Prices[0].ID != later.ID || got.Prices[1].ID != same.ID {
			t.Errorf("prices of model-a = %+v, want three, newest first", got.Prices)
		}
		// The rule is for one model: another model, with no price, takes any past day.
		setPrice(t, s, modelB, "2000-01-01", false)
		_, err = s.ModelPriceSet(op(), priceRequest(modelA, "2021-06-30", false))
		wantKind(t, err, core.KindInvalid, "a price earlier than the latest of three")
	}},
	{"price/future_effective_from_refused", func(t T, s core.Service) {
		// CONTRACT §8 and §9 item 72 (a v1 limit, operator-approved 2026-12-15): a day after today in UTC
		// is invalid, with the fixed reason, and writes no row. The day is far ahead, so the case does not
		// depend on the day it runs.
		_, err := s.ModelPriceSet(op(), priceRequest(modelA, dayAhead, false))
		wantKind(t, err, core.KindInvalid, "a price dated far ahead")
		if got := messageOf(err); got != reasonFuture {
			t.Errorf("future refusal = %q, want the fixed reason %q", got, reasonFuture)
		}
		if list := must(s.ModelPriceList(op(), core.ModelPriceListRequest{}))(t); len(list.Prices) != 0 {
			t.Errorf("prices after the refusal = %+v, want none", list.Prices)
		}
		// The same model takes a past day afterwards: the refusal left no row to be earlier than.
		setPrice(t, s, modelA, dayOne, false)
	}},
	{"price/refused_set_writes_nothing", func(t T, s core.Service) {
		// CONTRACT §9 item 78: a refused ModelPriceSet leaves an unpriced task with no lock and an
		// unattributed row with no price. A refused call is one with a future day, a bad price or a
		// bad model, and the usage shows no cost afterwards, so no lock or price was made.
		report(t, s, mainCtx(), usageRec("n1", modelA, 100_000))
		task := startTask(t, s, mainCtx(), "work", "one")
		report(t, s, mainCtx(), usageRec("t1", modelA, 100_000))

		future := priceRequest(modelA, dayAhead, false)
		badPrice := priceRequest(modelA, dayOne, false)
		badPrice.OutputPrice = "15.0001"
		badModel := priceRequest(" "+modelA, dayOne, false)
		for name, req := range map[string]core.ModelPriceSetRequest{"a future day": future, "a fourth decimal": badPrice, "a model with a space at its start": badModel} {
			_, err := s.ModelPriceSet(op(), req)
			wantKind(t, err, core.KindInvalid, name)
		}
		sum := summarize(t, s, core.UsageSummaryRequest{GroupBy: []string{"task", "model"}})
		for _, id := range []string{task.ID, ""} {
			r := rowForTask(sum, id)
			if r == nil {
				t.Fatalf("no row for task %q", id)
			}
			wantCost(t, "task "+id+" after refused prices", r.UsageFigures, "")
			if r.Price != nil || r.UnpricedMessages != 1 {
				t.Errorf("task %q = %+v, want no lock or price and 1 unpriced message", id, r)
			}
		}
		list := must(s.ModelPriceList(op(), core.ModelPriceListRequest{}))(t)
		if len(list.Prices) != 0 || len(list.Unpriced) != 1 || list.Unpriced[0].Messages != 2 {
			t.Errorf("price list after refused prices = %+v, want no price and 2 unpriced messages", list)
		}
		// A valid price still locks both afterwards.
		setPrice(t, s, modelA, dayOne, false)
		wantCost(t, "after a valid price", totals(t, s), "14.400000000")
	}},
	{"price/set_checks_the_request", func(t T, s core.Service) {
		// CONTRACT §8, ModelPriceSet: the row comes back with the prices as decimal text, set_by and
		// set_at; the model is at most 200 characters with no control character or edge space; every
		// price is required, 0 to 10000, with at most three decimal places, never rounded; effective_from
		// is a YYYY-MM-DD day, today when left out. A refused call writes no row.
		row := must(s.ModelPriceSet(op(), core.ModelPriceSetRequest{
			Model: modelA, EffectiveFrom: dayOne, InputPrice: "3", OutputPrice: "15.0",
			CacheReadPrice: "0.3", CacheWrite5mPrice: "3.75", CacheWrite1hPrice: "1.005",
		}))(t)
		if row.ID < 1 || row.Model != modelA || row.EffectiveFrom != dayOne || row.SetBy != operator || row.SetAt.IsZero() ||
			row.InputPrice != "3.00" || row.OutputPrice != "15.00" || row.CacheReadPrice != "0.30" ||
			row.CacheWrite5mPrice != "3.75" || row.CacheWrite1hPrice != "1.005" {
			t.Errorf("price row = %+v, want the prices as text with at least two decimals and set_by %q", row, operator)
		}
		edge := must(s.ModelPriceSet(op(), core.ModelPriceSetRequest{
			Model: strings.Repeat("m", 200), EffectiveFrom: dayOne, InputPrice: "0", OutputPrice: "10000",
			CacheReadPrice: "0.000", CacheWrite5mPrice: "9999.999", CacheWrite1hPrice: "00010",
		}))(t)
		if edge.InputPrice != "0.00" || edge.OutputPrice != "10000.00" || edge.CacheReadPrice != "0.00" || edge.CacheWrite5mPrice != "9999.999" || edge.CacheWrite1hPrice != "10.00" {
			t.Errorf("limit prices = %+v", edge)
		}

		// Today by default: the server's day, read around the call, so a call at midnight cannot fail it.
		dayBefore := time.Now().UTC().Format("2006-01-02")
		def := must(s.ModelPriceSet(op(), core.ModelPriceSetRequest{
			Model: modelB, InputPrice: "1", OutputPrice: "1", CacheReadPrice: "1", CacheWrite5mPrice: "1", CacheWrite1hPrice: "1",
		}))(t)
		if dayAfter := time.Now().UTC().Format("2006-01-02"); def.EffectiveFrom != dayBefore && def.EffectiveFrom != dayAfter {
			t.Errorf("default effective_from = %s, want today (%s)", def.EffectiveFrom, dayAfter)
		}

		with := func(change func(*core.ModelPriceSetRequest)) core.ModelPriceSetRequest {
			r := priceRequest("model-c", dayOne, false)
			change(&r)
			return r
		}
		for name, req := range map[string]core.ModelPriceSetRequest{
			"no model":                   with(func(r *core.ModelPriceSetRequest) { r.Model = "" }),
			"a model of 201 characters":  with(func(r *core.ModelPriceSetRequest) { r.Model = strings.Repeat("m", 201) }),
			"a model with a control":     with(func(r *core.ModelPriceSetRequest) { r.Model = "mod\nel" }),
			"a model with a trailing sp": with(func(r *core.ModelPriceSetRequest) { r.Model = "model " }),
			"no input price":             with(func(r *core.ModelPriceSetRequest) { r.InputPrice = "" }),
			"no output price":            with(func(r *core.ModelPriceSetRequest) { r.OutputPrice = "" }),
			"no cache read price":        with(func(r *core.ModelPriceSetRequest) { r.CacheReadPrice = "" }),
			"no 5m price":                with(func(r *core.ModelPriceSetRequest) { r.CacheWrite5mPrice = "" }),
			"no 1h price":                with(func(r *core.ModelPriceSetRequest) { r.CacheWrite1hPrice = "" }),
			"a fourth decimal":           with(func(r *core.ModelPriceSetRequest) { r.InputPrice = "3.7555" }),
			"a fourth decimal of zero":   with(func(r *core.ModelPriceSetRequest) { r.InputPrice = "3.7550" }),
			"over 10000":                 with(func(r *core.ModelPriceSetRequest) { r.OutputPrice = "10000.001" }),
			"far over 10000":             with(func(r *core.ModelPriceSetRequest) { r.OutputPrice = "99999999999999999999999" }),
			"a negative price":           with(func(r *core.ModelPriceSetRequest) { r.InputPrice = "-1" }),
			"words":                      with(func(r *core.ModelPriceSetRequest) { r.InputPrice = "free" }),
			"an exponent":                with(func(r *core.ModelPriceSetRequest) { r.InputPrice = "1e3" }),
			"no digits before the point": with(func(r *core.ModelPriceSetRequest) { r.InputPrice = ".5" }),
			"no digits after the point":  with(func(r *core.ModelPriceSetRequest) { r.InputPrice = "5." }),
			"a space in a price":         with(func(r *core.ModelPriceSetRequest) { r.InputPrice = " 5" }),
			"a day with no zeros":        with(func(r *core.ModelPriceSetRequest) { r.EffectiveFrom = "2021-1-5" }),
			"a day with slashes":         with(func(r *core.ModelPriceSetRequest) { r.EffectiveFrom = "2021/01/05" }),
			"a day that does not exist":  with(func(r *core.ModelPriceSetRequest) { r.EffectiveFrom = "2021-02-30" }),
			"a word for a day":           with(func(r *core.ModelPriceSetRequest) { r.EffectiveFrom = "tomorrow" }),
		} {
			_, err := s.ModelPriceSet(op(), req)
			wantKind(t, err, core.KindInvalid, name)
		}
		if got := must(s.ModelPriceList(op(), core.ModelPriceListRequest{Model: "model-c"}))(t); len(got.Prices) != 0 {
			t.Errorf("rows for model-c after the refused calls = %+v, want none", got.Prices)
		}
		// A refused price names its field and never rounds.
		_, err := s.ModelPriceSet(op(), with(func(r *core.ModelPriceSetRequest) { r.CacheWrite5mPrice = "1.2345" }))
		if msg := messageOf(err); !strings.Contains(msg, "cache_write_5m_price") || !strings.Contains(msg, "decimal") {
			t.Errorf("a fourth decimal: %q, want it to name the field and the decimal places", msg)
		}
	}},
	{"price/set_and_reads_refuse_agents_and_viewers", func(t T, s core.Service) {
		// CONTRACT §8, §8.1 and §9 items 72 and 75: ModelPriceSet is the operator's, and the two reads are
		// for an operator or a viewer. An agent is operator_only on all three, checked before the shape.
		// A viewer's write is refused too: core answers operator_only, and the wire form read_only, before
		// core is reached, so either is the refusal.
		setPrice(t, s, modelA, dayOne, false)
		bad := core.ModelPriceSetRequest{Model: "model with no prices"}
		for name, ctx := range map[string]context.Context{"an agent": mainCtx(), "a caller with no role": context.Background()} {
			_, err := s.ModelPriceSet(ctx, priceRequest(modelB, dayOne, false))
			wantKind(t, err, core.KindOperatorOnly, "ModelPriceSet by "+name)
			_, err = s.ModelPriceSet(ctx, bad)
			wantKind(t, err, core.KindOperatorOnly, "ModelPriceSet by "+name+" with a bad request")
			_, err = s.ModelPriceList(ctx, core.ModelPriceListRequest{})
			wantKind(t, err, core.KindOperatorOnly, "ModelPriceList by "+name)
			_, err = s.UsageSummary(ctx, core.UsageSummaryRequest{})
			wantKind(t, err, core.KindOperatorOnly, "UsageSummary by "+name)
			_, err = s.UsageSummary(ctx, core.UsageSummaryRequest{GroupBy: []string{"colour"}})
			wantKind(t, err, core.KindOperatorOnly, "UsageSummary by "+name+" with a bad request")
		}
		_, err := s.ModelPriceSet(viewer(), priceRequest(modelB, dayOne, false))
		if err == nil || (core.KindOf(err) != core.KindOperatorOnly && core.KindOf(err) != "read_only") {
			t.Errorf("ModelPriceSet by a viewer: error %v, want operator_only or read_only", err)
		}
		if got := must(s.ModelPriceList(op(), core.ModelPriceListRequest{}))(t); len(got.Prices) != 1 {
			t.Errorf("prices after the refused calls = %d, want the one set before them", len(got.Prices))
		}
		// An operator and a viewer read, with no project, and no read makes a project row.
		for _, ctx := range []context.Context{op(), viewer()} {
			must(s.ModelPriceList(ctx, core.ModelPriceListRequest{}))(t)
			must(s.UsageSummary(ctx, core.UsageSummaryRequest{}))(t)
		}
		if list := must(s.ProjectList(op(), core.ProjectListRequest{}))(t); len(list.Projects) != 0 {
			t.Errorf("projects after the usage reads = %+v, want none", list.Projects)
		}
	}},
	{"price/list_orders_pages_and_lists_unpriced", func(t T, s core.Service) {
		// CONTRACT §8.1, model_price_list: newest first, paged by cursor, and on the first page only the
		// models with messages that have no locked price, most messages first. A model filter limits both.
		first := setPrice(t, s, modelA, dayOne, false)
		second := setPrice(t, s, modelA, dayTwo, true)
		third := setPrice(t, s, modelB, dayOne, false)
		report(t, s, mainCtx(), usageRec("z1", "model-z", 1), usageRec("z2", "model-z", 1), usageRec("y1", "model-y", 1))

		page := must(s.ModelPriceList(viewer(), core.ModelPriceListRequest{Limit: 2}))(t)
		ids := func(l *core.ModelPriceList) []int64 {
			var out []int64
			for _, p := range l.Prices {
				out = append(out, p.ID)
			}
			return out
		}
		if got := ids(page); len(got) != 2 || got[0] != third.ID || got[1] != second.ID || page.Next == "" {
			t.Fatalf("first page = %v, next %q; want %d and %d, newest first, and a next cursor", got, page.Next, third.ID, second.ID)
		}
		if len(page.Unpriced) != 2 || page.Unpriced[0] != (core.UnpricedModel{Model: "model-z", Messages: 2, Tokens: 7_000_002}) ||
			page.Unpriced[1].Model != "model-y" || page.Unpriced[1].Messages != 1 {
			t.Errorf("unpriced = %+v, want model-z (2 messages) then model-y (1)", page.Unpriced)
		}
		rest := must(s.ModelPriceList(op(), core.ModelPriceListRequest{Limit: 2, Cursor: page.Next}))(t)
		if got := ids(rest); len(got) != 1 || got[0] != first.ID || rest.Next != "" || len(rest.Unpriced) != 0 {
			t.Errorf("second page = %v, next %q, unpriced %+v; want %d, no next and no unpriced list", got, rest.Next, rest.Unpriced, first.ID)
		}
		onlyA := must(s.ModelPriceList(op(), core.ModelPriceListRequest{Model: modelA}))(t)
		if got := ids(onlyA); len(got) != 2 || len(onlyA.Unpriced) != 0 {
			t.Errorf("model-a filter = %v, unpriced %+v; want its two rows and no unpriced model", got, onlyA.Unpriced)
		}
		onlyY := must(s.ModelPriceList(op(), core.ModelPriceListRequest{Model: "model-y"}))(t)
		if len(onlyY.Prices) != 0 || len(onlyY.Unpriced) != 1 || onlyY.Unpriced[0].Model != "model-y" {
			t.Errorf("model-y filter = %+v, want no row and model-y unpriced", onlyY)
		}
		for name, req := range map[string]core.ModelPriceListRequest{
			"a negative limit":     {Limit: -1},
			"a limit over 100":     {Limit: 101},
			"a cursor that is not": {Cursor: "not a cursor"},
			"a model with a space": {Model: "model-a "},
		} {
			_, err := s.ModelPriceList(op(), req)
			wantKind(t, err, core.KindInvalid, "model_price_list with "+name)
		}
	}},
	{"usage/summary_groups_filters_and_pages", func(t T, s core.Service) {
		// CONTRACT §8.1 and §9 item 76: up to three group keys in the order given, ascending but day
		// newest first and null last; the day range is inclusive and by the UTC day of occurred_at; a
		// project and a task filter; numbered paging with total and totals over every match; and the
		// refusals.
		setPrice(t, s, modelA, dayOne, false)
		task := startTask(t, s, as(projA, "main"), "work", "build", "test")
		must(s.StepUpdate(as(projA, "main"), core.StepUpdateRequest{TaskID: task.ID, Step: core.NumberRef(2), Action: core.StepStart}))(t)
		// A time in the evening of one UTC day, written in a zone five hours behind, is the next UTC day.
		evening := usageRec("e1", modelA, 100_000)
		evening.OccurredAt = "2026-01-15T23:30:00-05:00"
		earlier := usageRec("d1", modelA, 100_000)
		earlier.OccurredAt = "2026-01-14T08:00:00Z"
		sub := usageRec("s1", modelB, 100_000)
		sub.AgentID, sub.AgentType = "ag-1", "reviewer"
		report(t, s, as(projA, "main"), usageRec("m1", modelA, 100_000), earlier, evening, sub)
		opencode := core.WithCaller(context.Background(), core.Caller{Project: projB, Agent: "main", Client: "opencode", Role: core.RoleAgent})
		report(t, s, opencode, usageRec("o1", modelA, 100_000))

		byDay := summarize(t, s, core.UsageSummaryRequest{GroupBy: []string{"day"}})
		var days []string
		for _, r := range byDay.Rows {
			days = append(days, strOf(r.Day))
		}
		if strings.Join(days, ",") != "2026-01-16,2026-01-15,2026-01-14" {
			t.Errorf("days = %v, want newest first, with the evening of the 15th in -05:00 on the 16th (UTC)", days)
		}
		byHarness := summarize(t, s, core.UsageSummaryRequest{GroupBy: []string{"harness"}})
		if len(byHarness.Rows) != 2 || strOf(byHarness.Rows[0].Harness) != "conformance" || byHarness.Rows[0].Messages != 4 ||
			strOf(byHarness.Rows[1].Harness) != "opencode" || byHarness.Rows[1].Messages != 1 {
			t.Errorf("by harness = %+v, want the caller's client name: conformance 4, then opencode 1", byHarness.Rows)
		}
		byTask := summarize(t, s, core.UsageSummaryRequest{GroupBy: []string{"task"}})
		if len(byTask.Rows) != 2 || rowForTask(byTask, task.ID) == nil || byTask.Rows[0].TaskID == nil || byTask.Rows[1].TaskID != nil {
			t.Errorf("by task = %+v, want the task, then the group with no task last", byTask.Rows)
		}
		byStep := summarize(t, s, core.UsageSummaryRequest{GroupBy: []string{"step"}})
		if len(byStep.Rows) != 2 {
			t.Fatalf("by step = %+v, want the second step, then the rows with no step", byStep.Rows)
		}
		k := byStep.Rows[0]
		if k.StepID == nil || *k.StepID != task.Steps[1].ID || k.StepNumber == nil || *k.StepNumber != 2 || strOf(k.StepTitle) != "test" || strOf(k.TaskID) != task.ID {
			t.Errorf("step group = %+v, want step %d, number 2, title test and its task", k, task.Steps[1].ID)
		}
		if n := byStep.Rows[1]; n.StepID != nil || n.StepNumber != nil || n.StepTitle != nil || n.TaskID != nil || n.Messages != 1 {
			t.Errorf("group with no step = %+v, want no step or task field and the one message of the other project", n)
		}
		three := summarize(t, s, core.UsageSummaryRequest{GroupBy: []string{"model", "day", "harness"}})
		if three.Total != 5 || three.Totals.Messages != 5 {
			t.Errorf("three keys: %d groups, %d messages; want 5 groups and 5 messages", three.Total, three.Totals.Messages)
		}

		// Filters.
		ranges := []struct {
			from, to string
			want     int64
		}{
			{"2026-01-15", "2026-01-15", 3}, {"2026-01-16", "", 1}, {"", "2026-01-14", 1}, {"2026-01-14", "2026-01-16", 5}, {"2027-01-01", "", 0},
		}
		for _, r := range ranges {
			got := summarize(t, s, core.UsageSummaryRequest{From: r.from, To: r.to}).Totals.Messages
			if got != r.want {
				t.Errorf("days %q to %q: %d messages, want %d", r.from, r.to, got, r.want)
			}
		}
		if got := summarize(t, s, core.UsageSummaryRequest{Project: projB}).Totals.Messages; got != 1 {
			t.Errorf("project filter: %d messages, want 1", got)
		}
		if got := summarize(t, s, core.UsageSummaryRequest{TaskID: task.ID}).Totals.Messages; got != 4 {
			t.Errorf("task filter: %d messages, want 4", got)
		}
		if got := summarize(t, s, core.UsageSummaryRequest{Project: projA, TaskID: task.ID}).Totals.Messages; got != 4 {
			t.Errorf("project and task filter: %d messages, want 4", got)
		}

		// Paging by number: total and totals cover every match, and a page past the end is empty.
		page := summarize(t, s, core.UsageSummaryRequest{GroupBy: []string{"day"}, Limit: 1, Offset: 1})
		if len(page.Rows) != 1 || strOf(page.Rows[0].Day) != "2026-01-15" || page.Total != 3 || page.Totals.Messages != 5 {
			t.Errorf("page 2 of days = %+v, total %d, totals %+v; want 2026-01-15, 3 groups and 5 messages", page.Rows, page.Total, page.Totals)
		}
		for _, off := range []int{50, math.MaxInt} {
			past := summarize(t, s, core.UsageSummaryRequest{GroupBy: []string{"day"}, Limit: 100, Offset: off})
			if len(past.Rows) != 0 || past.Total != 3 || past.Totals.Messages != 5 {
				t.Errorf("offset %d = %d rows, total %d; want an empty page, 3 groups and totals as before", off, len(past.Rows), past.Total)
			}
		}
		empty := summarize(t, s, core.UsageSummaryRequest{From: "2027-01-01"})
		if empty.Currency != "USD" || len(empty.Rows) != 0 || empty.Total != 0 || empty.Totals.Messages != 0 || empty.Totals.Cost != "" {
			t.Errorf("a summary of nothing = %+v, want USD, no rows and no cost", empty)
		}

		// The refusals.
		for name, c := range map[string]struct {
			req  core.UsageSummaryRequest
			kind core.Kind
		}{
			"four group keys":          {core.UsageSummaryRequest{GroupBy: []string{"task", "step", "model", "day"}}, core.KindInvalid},
			"a repeated key":           {core.UsageSummaryRequest{GroupBy: []string{"model", "model"}}, core.KindInvalid},
			"an unknown key":           {core.UsageSummaryRequest{GroupBy: []string{"colour"}}, core.KindInvalid},
			"a limit over 100":         {core.UsageSummaryRequest{Limit: 101}, core.KindInvalid},
			"a negative limit":         {core.UsageSummaryRequest{Limit: -1}, core.KindInvalid},
			"a negative offset":        {core.UsageSummaryRequest{Offset: -1}, core.KindInvalid},
			"a from after a to":        {core.UsageSummaryRequest{From: "2026-02-01", To: "2026-01-01"}, core.KindInvalid},
			"a day with no zeros":      {core.UsageSummaryRequest{From: "2026-1-5"}, core.KindInvalid},
			"a day that is not":        {core.UsageSummaryRequest{To: "soon"}, core.KindInvalid},
			"a bad project name":       {core.UsageSummaryRequest{Project: "Not Valid"}, core.KindInvalid},
			"a bad task id":            {core.UsageSummaryRequest{TaskID: "task-1"}, core.KindInvalid},
			"a project with no row":    {core.UsageSummaryRequest{Project: "nobody"}, core.KindNotFound},
			"a task that is not there": {core.UsageSummaryRequest{TaskID: "task-20200101-01"}, core.KindNotFound},
			"a task of another project": {
				core.UsageSummaryRequest{Project: projB, TaskID: task.ID}, core.KindNotFound,
			},
		} {
			_, err := s.UsageSummary(op(), c.req)
			wantKind(t, err, c.kind, "usage_summary with "+name)
		}
	}},
	{"usage/collector_name_is_reserved", func(t T, s core.Service) {
		// CONTRACT §1.1 and §9 item 79: usage_report accepts the reserved name usage-collector, and no
		// other write may name it. The server never falls back to it: a report with no agent name is
		// invalid, since the fallback is the collector's own.
		collector := as(projA, core.CollectorAgent)
		if got := report(t, s, collector, usageRec("c1", modelA, 1)); got.Accepted != 1 {
			t.Errorf("a report as the collector = %+v, want accepted", got)
		}
		_, err := s.UsageReport(as(projA, ""), core.UsageReportRequest{Records: []core.UsageRecord{usageRec("c2", modelA, 1)}})
		wantKind(t, err, core.KindInvalid, "a report with no agent name")

		_, err = s.TaskStart(collector, core.TaskStartRequest{Title: "t", Goal: "g"})
		wantKind(t, err, core.KindInvalid, "task_start as the collector")
		_, err = s.LearningAdd(collector, core.LearningAddRequest{Kind: core.LearningFinding, Title: "t", Body: "b"})
		wantKind(t, err, core.KindInvalid, "learning_add as the collector")
		if err != nil && !strings.Contains(err.Error(), core.CollectorAgent) {
			t.Errorf("the refusal %q does not name the reserved name", err)
		}
		_, err = s.EventLog(collector, core.EventLogRequest{TaskID: "task-20260101-01", Kind: core.EventNote, Text: "x"})
		wantKind(t, err, core.KindInvalid, "event_log as the collector")
		asOperator := core.WithCaller(context.Background(), core.Caller{Agent: core.CollectorAgent, Role: core.RoleOperator})
		_, err = s.ModelPriceSet(asOperator, priceRequest(modelA, dayOne, false))
		wantKind(t, err, core.KindInvalid, "ModelPriceSet by an operator named as the collector")
		// A read by that name is not a write.
		must(s.TaskCurrent(collector))(t)
		if got := totals(t, s).Messages; got != 1 {
			t.Errorf("messages = %d, want the one the collector reported", got)
		}
		if list := must(s.ModelPriceList(op(), core.ModelPriceListRequest{}))(t); len(list.Prices) != 0 {
			t.Errorf("prices after the refused operator call = %+v, want none", list.Prices)
		}
	}},
}
