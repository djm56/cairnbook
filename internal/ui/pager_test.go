package ui

import (
	"net/url"
	"slices"
	"strconv"
	"testing"
)

// linkLabels flattens a pager's row of numbers to strings: "1", "[5]" for the current page and
// "..." for a gap, so a test can compare the whole row at once.
func linkLabels(p *pager) []string {
	var out []string
	for _, l := range p.Links {
		switch {
		case l.Gap:
			out = append(out, "...")
		case l.Current:
			out = append(out, "["+strconv.Itoa(l.Number)+"]")
		default:
			out = append(out, strconv.Itoa(l.Number))
		}
	}
	return out
}

// TestNewPagerWindow checks the row of numbers: the first and last page always show, a window
// of two either side of the current page shows, a gap stands for the rest, and a gap that would
// hide one number shows that number instead.
func TestNewPagerWindow(t *testing.T) {
	href := pageHrefFunc("/ui/tasks", nil)
	for name, tc := range map[string]struct {
		page, total int
		want        []string
	}{
		"three pages":       {2, 41, []string{"1", "[2]", "3"}},
		"first of many":     {1, 200, []string{"[1]", "2", "3", "...", "10"}},
		"middle of many":    {6, 400, []string{"1", "...", "4", "5", "[6]", "7", "8", "...", "20"}},
		"last of many":      {10, 200, []string{"1", "...", "8", "9", "[10]"}},
		"one hidden number": {5, 180, []string{"1", "2", "3", "4", "[5]", "6", "7", "8", "9"}},
		"one page":          {1, 20, nil},
	} {
		p := newPager(tc.page, tc.total, 20, "task", "tasks", href)
		if got := linkLabels(p); !slices.Equal(got, tc.want) {
			t.Errorf("%s: links %v, want %v", name, got, tc.want)
		}
	}
}

// TestNewPagerLinks checks the prev and next links, the current number having no link, the page
// numbers and the count in words, and a pager for no item or a page past the end.
func TestNewPagerLinks(t *testing.T) {
	href := pageHrefFunc("/ui/tasks", nil)
	p := newPager(2, 41, 20, "task", "tasks", href)
	if p.Page != 2 || p.Pages != 3 || p.Total != 41 || p.Count != "41 tasks" {
		t.Errorf("pager = %+v, want page 2 of 3 and 41 tasks", p)
	}
	if p.Prev != "/ui/tasks" || p.Next != "/ui/tasks?page=3" || p.First != "/ui/tasks" {
		t.Errorf("prev %q, next %q, first %q", p.Prev, p.Next, p.First)
	}
	for _, l := range p.Links {
		if l.Current && l.Href != "" {
			t.Errorf("the current page links to %q, want no link", l.Href)
		}
		if !l.Current && !l.Gap && l.Href == "" {
			t.Errorf("page %d has no link", l.Number)
		}
	}
	if one := newPager(1, 1, 20, "task", "tasks", href); one.Count != "1 task" || one.Pages != 1 || one.Prev != "" || one.Next != "" {
		t.Errorf("one item = %+v, want 1 task on 1 page and no prev or next", one)
	}
	if none := newPager(1, 0, 20, "task", "tasks", href); none != nil {
		t.Errorf("a pager for no item = %+v, want nil", none)
	}
	past := newPager(9, 41, 20, "task", "tasks", href)
	if past.Pages != 3 || past.Prev != "" || past.Next != "" || len(past.Links) != 0 || past.First != "/ui/tasks" {
		t.Errorf("a page past the end = %+v, want 3 pages, no prev, next or numbers, and a link to page 1", past)
	}
}

// TestNewPagerClampsAPageBelowOne checks the guard of the review of #319: a page of 0 or less is
// read as page 1, so the pager has a current number and no Prev link, and never builds a link to
// a page below 1.
func TestNewPagerClampsAPageBelowOne(t *testing.T) {
	href := pageHrefFunc("/ui/learnings", nil)
	want := newPager(1, 41, 20, "learning", "learnings", href)
	for _, page := range []int{0, -1, -100} {
		p := newPager(page, 41, 20, "learning", "learnings", href)
		if p.Page != 1 || p.Prev != "" || p.Next != "/ui/learnings?page=2" {
			t.Errorf("page %d = %+v, want page 1 with no prev and next to page 2", page, p)
		}
		if got, wantLabels := linkLabels(p), linkLabels(want); !slices.Equal(got, wantLabels) {
			t.Errorf("page %d links %v, want %v, as page 1 gives", page, got, wantLabels)
		}
	}
}

// TestPageHrefKeepsFilters checks that a page link carries every other parameter, repeated ones
// included, drops a cursor and the old page, and leaves page off for page 1.
func TestPageHrefKeepsFilters(t *testing.T) {
	query := url.Values{
		"project": {"acme-api"}, "status": {"open", "done"}, "q": {"50% off"},
		"cursor": {"x"}, "page": {"7"},
	}
	href := pageHrefFunc("/ui/tasks", query)
	u, err := url.Parse(href(3))
	if err != nil {
		t.Fatal(err)
	}
	got := u.Query()
	if u.Path != "/ui/tasks" || got.Get("page") != "3" || got.Get("project") != "acme-api" ||
		got.Get("q") != "50% off" || !slices.Equal(got["status"], []string{"open", "done"}) || got.Has("cursor") {
		t.Errorf("page 3 link = %q, want the filters kept, page 3 and no cursor", href(3))
	}
	if u, _ := url.Parse(href(1)); u.Query().Has("page") {
		t.Errorf("page 1 link = %q, want no page parameter", href(1))
	}
	if got := pageHrefFunc("/ui/tasks", nil)(1); got != "/ui/tasks" {
		t.Errorf("page 1 with no filter = %q, want the plain address", got)
	}
}
