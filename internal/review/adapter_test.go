package review

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// fakeCompleter is a Completer that records its request and answers as the test says.
type fakeCompleter struct {
	got  CompletionRequest
	resp Completion
	err  error
}

// Complete records req and returns the canned answer.
func (f *fakeCompleter) Complete(_ context.Context, req CompletionRequest) (Completion, error) {
	f.got = req
	return f.resp, f.err
}

// TestPromptHoldsTheRubricAndTheSchemaAndNothingElseOfTheRules: the system text carries the rubric and the
// schema as they are, the user text is the input, and every line of the rubric (the verdict lines and the
// rules) is in the system text word for word, so the server's review judges by what the plugin's does.
func TestPromptHoldsTheRubricAndTheSchemaAndNothingElseOfTheRules(t *testing.T) {
	system, user := Prompt(NewRequest(`{"learnings":[]}`))
	if user != `{"learnings":[]}` {
		t.Errorf("user text = %q, want the input as it is", user)
	}
	if !strings.Contains(system, Rubric) || !strings.Contains(system, OutputSchema) {
		t.Error("the system text does not hold the rubric and the schema whole")
	}
	for _, line := range trimmedLines(Rubric) {
		if !strings.Contains(system, line) {
			t.Errorf("the system text lacks the rubric line %q", line)
		}
	}
}

// TestNewProviderPassesTheTextsAndLimitAndKeepsCountsWithTheError: the adapter sends the prompt's two texts and
// the model, uses the request's reply limit or its own default, returns the text and token counts, and on an
// error returns the counts with the error unchanged, so the run counts the spend of a reply it cannot use.
func TestNewProviderPassesTheTextsAndLimitAndKeepsCountsWithTheError(t *testing.T) {
	c := &fakeCompleter{resp: Completion{Text: "{}", InputTokens: 120, OutputTokens: 7}}
	p, err := NewProvider(c, "a-model", 4000)
	if err != nil {
		t.Fatal(err)
	}
	req := NewRequest("the input")
	got, err := p.Review(context.Background(), req)
	if err != nil || got.Text != "{}" || got.InputTokens != 120 || got.OutputTokens != 7 {
		t.Fatalf("Review = %+v, %v", got, err)
	}
	sys, usr := Prompt(req)
	if c.got.Model != "a-model" || c.got.System != sys || c.got.User != usr || c.got.MaxTokens != 4000 {
		t.Errorf("the completer got %+v, want the model, both texts and the default limit of 4000", c.got)
	}
	req.MaxReplyTokens = 900
	if _, err := p.Review(context.Background(), req); err != nil || c.got.MaxTokens != 900 {
		t.Errorf("limit = %d, %v; want the request's 900", c.got.MaxTokens, err)
	}

	c.resp, c.err = Completion{InputTokens: 50, OutputTokens: 3}, ErrTruncated
	got, err = p.Review(context.Background(), req)
	if !errors.Is(err, ErrTruncated) || got.Text != "" || got.InputTokens != 50 || got.OutputTokens != 3 {
		t.Errorf("on an error: %+v, %v; want the counts and the error kept, with no text", got, err)
	}
}

// TestNewProviderRefusesWhatCannotWork: a nil client, a blank model and a limit below 1 are refused.
func TestNewProviderRefusesWhatCannotWork(t *testing.T) {
	c := &fakeCompleter{}
	for name, f := range map[string]func() (Provider, error){
		"a nil client":   func() (Provider, error) { return NewProvider(nil, "m", 10) },
		"a blank model":  func() (Provider, error) { return NewProvider(c, " ", 10) },
		"a zero limit":   func() (Provider, error) { return NewProvider(c, "m", 0) },
		"a negative one": func() (Provider, error) { return NewProvider(c, "m", -1) },
	} {
		if _, err := f(); err == nil {
			t.Errorf("NewProvider accepted %s", name)
		}
	}
}
