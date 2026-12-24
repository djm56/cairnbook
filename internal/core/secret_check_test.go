package core_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/djm56/cairnbook/internal/core"
	"github.com/djm56/cairnbook/internal/secrets"
)

// fakeToken returns a plainly fake GitHub-style token, built from pieces at run time so no line
// of this file is a whole credential. n varies it, so two calls give two different secrets.
func fakeToken(n string) string {
	return "gh" + "p_" + strings.Repeat(n, 36)
}

// fakeAWS returns a plainly fake AWS-style access key id, built from pieces.
func fakeAWS() string { return "AKI" + "A" + "ABCDEFGHIJKLMNOP" }

// wantWarning fails the test unless ws holds exactly one warning for field and kind.
func wantWarning(t *testing.T, what string, ws []core.Warning, field, kind string) {
	t.Helper()
	n := 0
	for _, w := range ws {
		if w.Field == field && w.Kind == kind && w.Code == core.CodePossibleSecret {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%s: warnings %+v, want exactly one for field %s and kind %s", what, ws, field, kind)
	}
}

// noSecret fails the test if the JSON of v holds secret. It checks a response as it goes on the
// wire, which is what an agent, a log line or a client sees.
func noSecret(t *testing.T, what string, v any, secret string) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("%s: marshal: %v", what, err)
	}
	// The warnings must be free of it. The result itself holds what the agent wrote, so the
	// check is on the warnings alone.
	var probe struct {
		Warnings []core.Warning `json:"warnings"`
	}
	if err := json.Unmarshal(b, &probe); err != nil {
		t.Fatalf("%s: unmarshal: %v", what, err)
	}
	wb, _ := json.Marshal(probe.Warnings)
	if strings.Contains(string(wb), secret) || strings.Contains(string(wb), secret[:12]) {
		t.Errorf("%s: a warning holds the secret: %s", what, wb)
	}
}

// TestEveryAgentWritePathWarnsAndStillWrites drives each write that takes free text with a fake
// secret in one field, and checks three things: the call succeeds, the answer carries a warning
// that names the field and the kind and not the value, and the text is stored as written.
func TestEveryAgentWritePathWarnsAndStillWrites(t *testing.T) {
	s, _ := openLocal(t)
	ctx := agent("acme-api", "main")
	tok := fakeToken("a")

	started, err := s.TaskStart(ctx, core.TaskStartRequest{Title: "t", Goal: "g " + tok, Steps: []core.StepInput{{Title: "one"}, {Title: "two"}}})
	if err != nil {
		t.Fatal(err)
	}
	wantWarning(t, "task_start", started.Warnings, "goal", secrets.KindGitHubToken)
	noSecret(t, "task_start", started, tok)

	id := started.ID
	one := core.NumberRef(1)

	// task_update: a brief field, and a status reason.
	next := "next " + tok
	upd, err := s.TaskUpdate(ctx, core.TaskUpdateRequest{ID: id, NextAction: &next})
	if err != nil {
		t.Fatal(err)
	}
	wantWarning(t, "task_update", upd.Warnings, "next_action", secrets.KindGitHubToken)
	noSecret(t, "task_update", upd, tok)

	// step_add and step_plan: a title.
	added, err := s.StepAdd(ctx, core.StepAddRequest{TaskID: id, Title: "three " + tok})
	if err != nil {
		t.Fatal(err)
	}
	wantWarning(t, "step_add", added.Warnings, "title", secrets.KindGitHubToken)
	noSecret(t, "step_add", added, tok)

	planned, err := s.StepPlan(ctx, core.StepPlanRequest{TaskID: id, Steps: []core.StepInput{{Title: "p1"}, {Title: "p2 " + tok}}})
	if err != nil {
		t.Fatal(err)
	}
	wantWarning(t, "step_plan", planned.Warnings, "steps[2].title", secrets.KindGitHubToken)
	noSecret(t, "step_plan", planned, tok)

	// step_update: the summary.
	if _, err := s.StepUpdate(ctx, core.StepUpdateRequest{TaskID: id, Step: one, Action: core.StepStart}); err != nil {
		t.Fatal(err)
	}
	fin, err := s.StepUpdate(ctx, core.StepUpdateRequest{TaskID: id, Step: one, Action: core.StepFinish, Summary: "done " + tok})
	if err != nil {
		t.Fatal(err)
	}
	wantWarning(t, "step_update", fin.Warnings, "summary", secrets.KindGitHubToken)
	noSecret(t, "step_update", fin, tok)

	// event_log: the text, and the data.
	ev, err := s.EventLog(ctx, core.EventLogRequest{TaskID: id, Kind: core.EventNote, Text: "saw " + tok,
		Data: json.RawMessage(`{"k":"` + fakeAWS() + `"}`)})
	if err != nil {
		t.Fatal(err)
	}
	wantWarning(t, "event_log", ev.Warnings, "text", secrets.KindGitHubToken)
	wantWarning(t, "event_log", ev.Warnings, "data", secrets.KindAWSAccessKey)
	noSecret(t, "event_log", ev, tok)
	noSecret(t, "event_log", ev, fakeAWS())

	// learning_add: each of the five free-text fields.
	for field, l := range map[string]core.LearningAddRequest{
		"title":     {Kind: core.LearningFinding, Title: "t " + tok, Body: "b"},
		"body":      {Kind: core.LearningFinding, Title: "t", Body: "b " + tok},
		"target":    {Kind: core.LearningFinding, Title: "t", Body: "b", Target: tok},
		"rationale": {Kind: core.LearningFinding, Title: "t", Body: "b", Rationale: tok},
		"example":   {Kind: core.LearningFinding, Title: "t", Body: "b", Example: tok},
	} {
		got, err := s.LearningAdd(ctx, l)
		if err != nil {
			t.Fatalf("learning_add %s: %v", field, err)
		}
		wantWarning(t, "learning_add "+field, got.Warnings, field, secrets.KindGitHubToken)
		noSecret(t, "learning_add "+field, got, tok)
	}

	// learning_recommend: the reason.
	prop, err := s.LearningAdd(ctx, core.LearningAddRequest{Kind: core.LearningFinding, Title: "t", Body: "b"})
	if err != nil {
		t.Fatal(err)
	}
	rec, err := s.LearningRecommend(ctx, core.LearningRecommendRequest{ID: prop.ID, Verdict: core.SuggestAccept, Reason: "because " + tok})
	if err != nil {
		t.Fatal(err)
	}
	wantWarning(t, "learning_recommend", rec.Warnings, "reason", secrets.KindGitHubToken)
	noSecret(t, "learning_recommend", rec, tok)

	// directive_propose: a rule.
	dp, err := s.DirectivePropose(ctx, core.DirectiveProposeRequest{Scope: core.ScopeProject, Title: "t", Rule: "r " + tok,
		Evidence: core.Evidence{Learnings: []int64{prop.ID}}})
	if err != nil {
		t.Fatal(err)
	}
	wantWarning(t, "directive_propose", dp.Warnings, "rule", secrets.KindGitHubToken)
	noSecret(t, "directive_propose", dp, tok)

	// task_close: the summary, a lesson and a mistake, named by their place in the list.
	closed, err := s.TaskClose(ctx, core.TaskCloseRequest{
		ID: id, Outcome: core.TaskDone, Summary: "ok " + tok,
		Lessons:  []core.Lesson{{Kind: core.LessonReuse, Text: "fine"}, {Kind: core.LessonReuse, Text: "t", Why: "why " + tok}},
		Mistakes: []core.Mistake{{Agent: "main", Mistake: "m " + tok, Impact: core.ImpactLow}},
	})
	if err != nil {
		t.Fatal(err)
	}
	wantWarning(t, "task_close", closed.Warnings, "summary", secrets.KindGitHubToken)
	wantWarning(t, "task_close", closed.Warnings, "lessons[2].why", secrets.KindGitHubToken)
	wantWarning(t, "task_close", closed.Warnings, "mistakes[1].mistake", secrets.KindGitHubToken)
	noSecret(t, "task_close", closed, tok)

	// The writes succeeded and kept the text as written: the close record and the learnings read
	// back with it.
	d, err := s.TaskGet(ctx, core.TaskGetRequest{ID: id, Section: core.SectionClose})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(d.Task.OutcomeSummary, tok) || d.Task.Status != core.TaskDone {
		t.Errorf("the close record was not stored as written: %+v", d.Task)
	}
	if len(d.Task.Warnings) != 0 {
		t.Errorf("a read carries warnings: %+v", d.Task.Warnings)
	}
	ls, err := s.LearningList(ctx, core.LearningListRequest{})
	if err != nil {
		t.Fatal(err)
	}
	stored := 0
	for _, l := range ls.Learnings {
		if strings.Contains(l.Body, tok) {
			stored++
		}
		if len(l.Warnings) != 0 {
			t.Errorf("learning_list carries warnings: %+v", l.Warnings)
		}
	}
	if stored != 1 {
		t.Errorf("%d stored learnings hold the token in their body, want 1", stored)
	}
}

// TestCleanWritesCarryNoWarnings checks that ordinary text raises nothing, so the key is absent
// from every answer (the wire stays as it was).
func TestCleanWritesCarryNoWarnings(t *testing.T) {
	s, _ := openLocal(t)
	ctx := agent("acme-api", "main")
	res, err := s.TaskStart(ctx, core.TaskStartRequest{Title: "t", Goal: "g", Steps: []core.StepInput{{Title: "one"}}})
	if err != nil {
		t.Fatal(err)
	}
	l, err := s.LearningAdd(ctx, core.LearningAddRequest{Kind: core.LearningPattern, Title: "retry with back-off", Body: "Wait, then retry."})
	if err != nil {
		t.Fatal(err)
	}
	ev, err := s.EventLog(ctx, core.EventLogRequest{TaskID: res.ID, Kind: core.EventNote, Text: "nothing to see"})
	if err != nil {
		t.Fatal(err)
	}
	for what, v := range map[string]any{"task_start": res, "learning_add": l, "event_log": ev} {
		b, _ := json.Marshal(v)
		if strings.Contains(string(b), `"warnings"`) {
			t.Errorf("%s: a clean write has a warnings key: %s", what, b)
		}
	}
}

// TestWarningNeverAddsAnEventOrHoldsTheSecret checks the journal after a warned write: the check
// adds no event of its own, and no stored event carries a warning's message. The one event
// the agent logged holds what the agent wrote, as it always did.
func TestWarningNeverAddsAnEventOrHoldsTheSecret(t *testing.T) {
	s, _ := openLocal(t)
	ctx := agent("acme-api", "main")
	res, err := s.TaskStart(ctx, core.TaskStartRequest{Title: "t", Goal: "g"})
	if err != nil {
		t.Fatal(err)
	}
	tok := fakeToken("b")
	ev, err := s.EventLog(ctx, core.EventLogRequest{TaskID: res.ID, Kind: core.EventNote, Text: "found " + tok})
	if err != nil || len(ev.Warnings) != 1 {
		t.Fatalf("event_log: %+v, %v; want one warning", ev, err)
	}
	d, err := s.TaskGet(ctx, core.TaskGetRequest{ID: res.ID, Section: core.SectionEvents, Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Events) != 1 {
		t.Fatalf("%d events after one note, want 1: the check must not journal", len(d.Events))
	}
	if strings.Contains(d.Events[0].Text, ev.Warnings[0].Message) || len(d.Events[0].Warnings) != 0 {
		t.Errorf("the stored event holds the warning: %+v", d.Events[0])
	}
	b, _ := json.Marshal(ev.Warnings)
	if strings.Contains(string(b), tok) || strings.Contains(string(b), "ghp_") {
		t.Errorf("the warning holds the value or its prefix: %s", b)
	}
	if !strings.Contains(ev.Warnings[0].Message, "github-token") || !strings.Contains(ev.Warnings[0].Message, "Admin > Redact") {
		t.Errorf("the message does not name the kind and the remedy: %q", ev.Warnings[0].Message)
	}
}

// TestOneWarningForEachFieldAndKind checks that the same kind twice in one field is one warning,
// and that two kinds in one field are two.
func TestOneWarningForEachFieldAndKind(t *testing.T) {
	s, _ := openLocal(t)
	ctx := agent("acme-api", "main")
	got, err := s.LearningAdd(ctx, core.LearningAddRequest{Kind: core.LearningFinding, Title: "t",
		Body: fakeToken("a") + " and " + fakeToken("c") + " and " + fakeAWS()})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Warnings) != 2 {
		t.Fatalf("warnings = %+v, want one for github-token and one for aws-access-key-id", got.Warnings)
	}
	wantWarning(t, "body", got.Warnings, "body", secrets.KindGitHubToken)
	wantWarning(t, "body", got.Warnings, "body", secrets.KindAWSAccessKey)
}

// TestHeldBack checks the hold-back from the AI review: a learning whose text matches, in any
// of its five text fields, is held back, and a clean one is kept.
func TestHeldBack(t *testing.T) {
	clean := core.Learning{ID: 1, Title: "retry with back-off", Body: "Wait, then retry.", Target: "internal/x.go", Rationale: "r", Example: "e"}
	if core.HeldBack(clean) {
		t.Error("a clean learning is held back")
	}
	tok := fakeToken("d")
	for field, l := range map[string]core.Learning{
		"title":     {Title: tok, Body: "b"},
		"body":      {Title: "t", Body: tok},
		"target":    {Title: "t", Body: "b", Target: tok},
		"rationale": {Title: "t", Body: "b", Rationale: tok},
		"example":   {Title: "t", Body: "b", Example: tok},
	} {
		if !core.HeldBack(l) {
			t.Errorf("a learning with a token in its %s is not held back", field)
		}
	}
	// A near miss is kept.
	near := core.Learning{ID: 2, Title: "t", Body: "gh" + "p_" + "short"}
	if core.HeldBack(near) {
		t.Error("a near miss is held back")
	}

	leaky := core.Learning{ID: 3, Title: "t", Body: "key " + fakeAWS()}
	kept, held := core.SplitHeldBack([]core.Learning{clean, leaky, near})
	if len(kept) != 2 || kept[0].ID != 1 || kept[1].ID != 2 {
		t.Errorf("kept = %+v, want learnings 1 and 2, in order", kept)
	}
	if len(held) != 1 || held[0].ID != 3 {
		t.Errorf("held = %+v, want learning 3", held)
	}
}

// TestHeldBackFollowsWhatIsStored checks the path the review will take: a learning written with
// a secret, read back through learning_list, is held back, and one written clean is kept.
func TestHeldBackFollowsWhatIsStored(t *testing.T) {
	s, _ := openLocal(t)
	ctx := agent("acme-api", "main")
	if _, err := s.LearningAdd(ctx, core.LearningAddRequest{Kind: core.LearningFinding, Title: "leaky", Body: "token " + fakeToken("e")}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LearningAdd(ctx, core.LearningAddRequest{Kind: core.LearningFinding, Title: "fine", Body: "nothing here"}); err != nil {
		t.Fatal(err)
	}
	ls, err := s.LearningList(ctx, core.LearningListRequest{Status: []core.LearningStatus{core.LearningProposed}})
	if err != nil {
		t.Fatal(err)
	}
	kept, held := core.SplitHeldBack(ls.Learnings)
	if len(kept) != 1 || kept[0].Title != "fine" || len(held) != 1 || held[0].Title != "leaky" {
		t.Errorf("kept %+v, held %+v; want fine kept and leaky held", kept, held)
	}
}
