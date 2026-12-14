package store

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"
)

// seedBrowse writes tasks to two projects, one a minute after the other, and returns their ids
// oldest first. Each entry of titles and goals makes one task, alternating between acme-api and
// acme-web, so the tasks of the two projects interleave.
func seedBrowse(t *testing.T, s *Store, titles, goals []string) []string {
	t.Helper()
	seedProjects(t, s, "acme-api", "acme-web")
	var ids []string
	for i, title := range titles {
		project := "acme-api"
		if i%2 == 1 {
			project = "acme-web"
		}
		task := newTask(fmt.Sprintf("task-20261028-%02d", i+1), project, t0.Add(time.Duration(i)*time.Minute))
		task.Title, task.Goal = title, goals[i]
		insertTask(t, s, task)
		ids = append(ids, task.ID)
	}
	return ids
}

// browseIDs returns the ids of the tasks BrowseTasks gives for f, and whether more follow.
func browseIDs(t *testing.T, s *Store, f TaskBrowseFilter) ([]string, bool) {
	t.Helper()
	rows, more, err := BrowseTasks(context.Background(), s, f)
	if err != nil {
		t.Fatalf("BrowseTasks(%+v): %v", f, err)
	}
	var ids []string
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	return ids, more
}

// TestBrowseTasksSearch checks the search terms: every term must appear in the title or the goal,
// a term may be anywhere in a word, case is ignored, and no term means no search.
func TestBrowseTasksSearch(t *testing.T) {
	s := openTemp(t)
	ids := seedBrowse(t, s,
		[]string{"Fix the Login form", "Add search", "Rename a helper", "Login throttle"},
		[]string{"stop the crash", "match the Login words", "tidy", "rate limit"})
	for name, tc := range map[string]struct {
		terms []string
		want  []string // newest first
	}{
		"title, any case":         {[]string{"login"}, []string{ids[3], ids[1], ids[0]}},
		"goal only":               {[]string{"crash"}, []string{ids[0]}},
		"inside a word":           {[]string{"ogi"}, []string{ids[3], ids[1], ids[0]}},
		"every term":              {[]string{"login", "crash"}, []string{ids[0]}},
		"terms in title and goal": {[]string{"search", "words"}, []string{ids[1]}},
		"no match":                {[]string{"login", "tidy"}, nil},
		"no terms":                {nil, []string{ids[3], ids[2], ids[1], ids[0]}},
	} {
		got, _ := browseIDs(t, s, TaskBrowseFilter{Terms: tc.terms, Limit: 10})
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
		n, err := CountBrowseTasks(context.Background(), s, TaskBrowseFilter{Terms: tc.terms})
		if err != nil || n != len(tc.want) {
			t.Errorf("%s: count %d, err %v; want %d", name, n, err, len(tc.want))
		}
	}
}

// TestBrowseTasksSearchTakesWildcardsLiterally checks that %, _ and the escape character in a
// term match themselves, and not any text.
func TestBrowseTasksSearchTakesWildcardsLiterally(t *testing.T) {
	s := openTemp(t)
	ids := seedBrowse(t, s,
		[]string{"Save 50% of time", "Save 50 percent", "snake_case names", "snakeXcase names", `path a\b`, "path ab"},
		[]string{"g", "g", "g", "g", "g", "g"})
	for name, tc := range map[string]struct {
		term string
		want []string
	}{
		"percent":   {"50%", []string{ids[0]}},
		"only %":    {"%", []string{ids[0]}},
		"underline": {"e_c", []string{ids[2]}},
		"backslash": {`a\b`, []string{ids[4]}},
	} {
		got, _ := browseIDs(t, s, TaskBrowseFilter{Terms: []string{tc.term}, Limit: 10})
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}

// TestBrowseTasksOffsetAndTotal checks paging by offset: pages follow each other with no gap or
// overlap, an offset past the end is empty, and the total is the whole filtered set whatever the
// page, with the project and the search narrowing it.
func TestBrowseTasksOffsetAndTotal(t *testing.T) {
	s := openTemp(t)
	titles := make([]string, 7)
	goals := make([]string, 7)
	for i := range titles {
		titles[i], goals[i] = fmt.Sprintf("task %d", i), "g"
	}
	ids := seedBrowse(t, s, titles, goals)
	newest := slices.Clone(ids)
	slices.Reverse(newest)

	var paged []string
	for off, wantMore := 0, true; wantMore; off += 3 {
		got, more := browseIDs(t, s, TaskBrowseFilter{Offset: off, Limit: 3})
		paged = append(paged, got...)
		wantMore = more
	}
	if !slices.Equal(paged, newest) {
		t.Errorf("pages by offset = %v, want %v", paged, newest)
	}
	if got, more := browseIDs(t, s, TaskBrowseFilter{Offset: 7, Limit: 3}); len(got) != 0 || more {
		t.Errorf("offset at the end = %v, more %v; want none", got, more)
	}
	if got, more := browseIDs(t, s, TaskBrowseFilter{Offset: 6, Limit: 3}); len(got) != 1 || more {
		t.Errorf("offset 6 = %v, more %v; want the last one and no more", got, more)
	}
	if _, _, err := BrowseTasks(context.Background(), s, TaskBrowseFilter{Offset: -1, Limit: 3}); err == nil {
		t.Error("a negative offset is accepted")
	}
	for name, tc := range map[string]struct {
		f    TaskBrowseFilter
		want int
	}{
		"all":                   {TaskBrowseFilter{}, 7},
		"all, on a later page":  {TaskBrowseFilter{Offset: 6, Limit: 1}, 7},
		"one project":           {TaskBrowseFilter{Project: "acme-web"}, 3},
		"search and project":    {TaskBrowseFilter{Project: "acme-api", Terms: []string{"task 0"}}, 1},
		"a status with no task": {TaskBrowseFilter{Statuses: []string{"done"}}, 0},
	} {
		if n, err := CountBrowseTasks(context.Background(), s, tc.f); err != nil || n != tc.want {
			t.Errorf("%s: total %d, err %v; want %d", name, n, err, tc.want)
		}
	}
}
