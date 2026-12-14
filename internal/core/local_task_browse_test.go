package core_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/djm56/cairnbook/internal/core"
)

// intp returns a pointer to n, for the optional offset of a request.
func intp(n int) *int { return &n }

// seedBrowseTasks starts one queued task a title and goal at a time, alternating between two
// projects, and returns the ids newest first. The clock is held still, so the id orders them.
func seedBrowseTasks(t *testing.T, s *core.Local, titles, goals []string) []string {
	t.Helper()
	var ids []string
	for i := range titles {
		project := "acme-api"
		if i%2 == 1 {
			project = "acme-web"
		}
		res := must(s.TaskStart(agent(project, "main"), core.TaskStartRequest{
			Title: titles[i], Goal: goals[i], Queue: true,
		}))(t)
		ids = append(ids, res.ID)
	}
	slices.Reverse(ids)
	return ids
}

// TestTaskBrowseOffsetAndTotal checks paging by offset (#319): pages follow each other, a page
// past the end is empty and not an error, and the total counts the whole filtered set on every
// page. A request with neither offset nor query answers as it did before, with its cursor.
func TestTaskBrowseOffsetAndTotal(t *testing.T) {
	s, _ := openLocal(t)
	clockAt(s, t0)
	titles := []string{"one", "two", "three", "four", "five"}
	ids := seedBrowseTasks(t, s, titles, []string{"g", "g", "g", "g", "g"})

	first := must(s.TaskBrowse(viewerCtx(), core.TaskBrowseRequest{Offset: intp(0), Limit: 2}))(t)
	if got := taskIDs(first.Tasks); !slices.Equal(got, ids[:2]) || first.Total != 5 {
		t.Errorf("offset 0 = %v, total %d; want %v and 5", got, first.Total, ids[:2])
	}
	third := must(s.TaskBrowse(viewerCtx(), core.TaskBrowseRequest{Offset: intp(4), Limit: 2}))(t)
	if got := taskIDs(third.Tasks); !slices.Equal(got, ids[4:]) || third.Total != 5 || third.Next != "" {
		t.Errorf("offset 4 = %v, total %d, next %q; want %v, 5 and no next", got, third.Total, third.Next, ids[4:])
	}
	past := must(s.TaskBrowse(viewerCtx(), core.TaskBrowseRequest{Offset: intp(40), Limit: 2}))(t)
	if len(past.Tasks) != 0 || past.Tasks == nil || past.Total != 5 {
		t.Errorf("offset past the end = %v, total %d; want an empty list and 5", past.Tasks, past.Total)
	}
	web := must(s.TaskBrowse(op(), core.TaskBrowseRequest{Project: "acme-web", Offset: intp(1)}))(t)
	if len(web.Tasks) != 1 || web.Total != 2 {
		t.Errorf("acme-web at offset 1 = %d tasks, total %d; want 1 and 2", len(web.Tasks), web.Total)
	}

	// Without the new fields: the cursor still pages, and the total is there too.
	page := must(s.TaskBrowse(viewerCtx(), core.TaskBrowseRequest{Limit: 2}))(t)
	next := must(s.TaskBrowse(viewerCtx(), core.TaskBrowseRequest{Limit: 2, Cursor: page.Next}))(t)
	if got := taskIDs(next.Tasks); !slices.Equal(got, ids[2:4]) || next.Total != 5 {
		t.Errorf("cursor page 2 = %v, total %d; want %v and 5", got, next.Total, ids[2:4])
	}
}

// TestTaskBrowseOffsetRefusals checks that an offset with a cursor is invalid and the message
// names both, and that a negative offset is invalid. The check comes before any read, so the
// refusal is the same for a cursor that would not decode.
func TestTaskBrowseOffsetRefusals(t *testing.T) {
	s, _ := openLocal(t)
	page := must(s.TaskBrowse(op(), core.TaskBrowseRequest{}))(t)
	for name, req := range map[string]core.TaskBrowseRequest{
		"offset 0 with a cursor": {Offset: intp(0), Cursor: page.Next + "x"},
		"offset with a cursor":   {Offset: intp(2), Cursor: "AAAA"},
	} {
		_, err := s.TaskBrowse(op(), req)
		wantKindLocal(t, err, core.KindInvalid, name)
		if msg := err.Error(); !strings.Contains(msg, "offset") || !strings.Contains(msg, "cursor") {
			t.Errorf("%s: message %q does not name both offset and cursor", name, msg)
		}
	}
	_, err := s.TaskBrowse(op(), core.TaskBrowseRequest{Offset: intp(-1)})
	wantKindLocal(t, err, core.KindInvalid, "a negative offset")
}

// TestTaskBrowseQuery checks the query (#319): every word must appear in the title or the goal,
// in any case and anywhere in a word; % and _ match themselves; extra white space is nothing;
// a blank query is no query; and a query over 200 characters is invalid.
func TestTaskBrowseQuery(t *testing.T) {
	s, _ := openLocal(t)
	clockAt(s, t0)
	ids := seedBrowseTasks(t, s,
		[]string{"Fix Login form", "Save 50% of time", "Save 50 percent", "snake_case names"},
		[]string{"stop the crash", "g", "login words", "g"})
	// ids is newest first: ids[0] is "snake_case names", ids[3] is "Fix Login form".
	for name, tc := range map[string]struct {
		query string
		want  []string
	}{
		"title and goal, any case":  {"LOGIN", []string{ids[1], ids[3]}},
		"every word":                {"login  crash", []string{ids[3]}},
		"inside a word":             {"ogin", []string{ids[1], ids[3]}},
		"a literal percent":         {"50%", []string{ids[2]}},
		"a literal underscore":      {"e_c", []string{ids[0]}},
		"only white space":          {"   \t ", []string{ids[0], ids[1], ids[2], ids[3]}},
		"a word that nothing holds": {"zebra", nil},
	} {
		got := must(s.TaskBrowse(viewerCtx(), core.TaskBrowseRequest{Query: tc.query}))(t)
		if !slices.Equal(taskIDs(got.Tasks), tc.want) {
			t.Errorf("%s: %v, want %v", name, taskIDs(got.Tasks), tc.want)
		}
		if got.Total != len(tc.want) {
			t.Errorf("%s: total %d, want %d", name, got.Total, len(tc.want))
		}
	}
	_, err := s.TaskBrowse(viewerCtx(), core.TaskBrowseRequest{Query: strings.Repeat("a", core.MaxTaskQueryLength)})
	if err != nil {
		t.Errorf("a query of %d characters: %v", core.MaxTaskQueryLength, err)
	}
	_, err = s.TaskBrowse(viewerCtx(), core.TaskBrowseRequest{Query: strings.Repeat("é", core.MaxTaskQueryLength+1)})
	wantKindLocal(t, err, core.KindInvalid, "a query over the cap")
}
