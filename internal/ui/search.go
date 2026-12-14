package ui

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/djm56/cairnbook/internal/core"
)

// The search page, /ui/search (DESIGN §5.5, M5b): one GET form that reads through the search
// call across projects. It works with the script off; the palette of app.js only submits to it.

// hitKinds are the kinds a search can be narrowed to, in the order the form shows them.
var hitKinds = []core.HitKind{
	core.HitTask, core.HitEvent, core.HitLearning, core.HitDirective,
	core.HitNote, core.HitLesson, core.HitMistake,
}

// kindBox is one kind checkbox of the search form.
type kindBox struct {
	Value   string
	Checked bool
}

// snippetPart is one run of a hit's snippet: Hit marks the words the query matched, which the
// store puts in square brackets.
type snippetPart struct {
	Text string
	Hit  bool
}

// hitRow is one search hit, with the page it opens: the task for a task or for what sits on a
// task, the project's learnings for a learning, and the directive's own page for a directive (the
// directives list when its code is not valid). Href is "" when no page fits.
type hitRow struct {
	Kind, Title, Project, Ref, Href string
	Snippet                         []snippetPart
}

// searchPage is the search form, with its hits when a query was given.
type searchPage struct {
	Query    string
	Kinds    []kindBox
	Searched bool
	Hits     []hitRow
	Next     string
}

// search answers the search page. A blank query shows the form alone, so the page never asks
// core a question it refuses.
func (u *ui) search(w http.ResponseWriter, r *http.Request, s signedIn) {
	q := r.URL.Query()
	query := strings.TrimSpace(q.Get("q"))
	chosen := map[string]bool{}
	for _, k := range q["kind"] {
		chosen[k] = true
	}
	out := searchPage{Query: query}
	req := core.SearchRequest{Query: query, AllProjects: true, Cursor: q.Get("cursor"), Limit: pageSize}
	for _, k := range hitKinds {
		out.Kinds = append(out.Kinds, kindBox{Value: string(k), Checked: chosen[string(k)]})
		if chosen[string(k)] {
			req.Kinds = append(req.Kinds, k)
		}
	}
	ctx := readerCtx(r, s, "")
	if query != "" {
		res, err := u.cfg.Service.Search(ctx, req)
		if err != nil {
			u.pageError(ctx, w, r, s, err)
			return
		}
		out.Searched = true
		for _, h := range res.Hits {
			out.Hits = append(out.Hits, hitRowOf(h))
		}
		out.Next = pageHref(r, pathSearch, res.Next)
	}
	u.render(w, http.StatusOK, "search", view{Title: "Search", Nav: u.navFor(ctx, s), Page: out})
}

// hitRowOf converts a hit to a row with the page it opens.
func hitRowOf(h core.SearchHit) hitRow {
	row := hitRow{Kind: string(h.Kind), Title: h.Title, Project: h.Project, Snippet: snippetParts(h.Snippet)}
	switch h.Kind {
	case core.HitTask:
		row.Ref = h.ID
		row.Href = taskHref(h.Project, h.ID)
	case core.HitLearning:
		row.Ref = "#" + h.ID
		if href := projectLearningsHref(h.Project); href != "" {
			row.Href = href + "?" + url.Values{"status": {"all"}}.Encode()
		}
	case core.HitDirective:
		row.Ref = h.ID
		// The list is paged, so a plain link may land on a page without the hit.
		row.Href = pathDirectives
		if core.ValidDirectiveCode(h.ID) {
			row.Href = directivePageHref(h.ID)
		}
	default:
		row.Ref = h.TaskID
		row.Href = taskHref(h.Project, h.TaskID)
	}
	if row.Title == "" {
		row.Title = row.Ref
	}
	return row
}

// snippetParts splits a snippet at the square brackets the store puts round the matched words.
// An unmatched bracket is kept as text.
func snippetParts(s string) []snippetPart {
	var out []snippetPart
	for s != "" {
		open := strings.IndexByte(s, '[')
		if open < 0 {
			break
		}
		end := strings.IndexByte(s[open+1:], ']')
		if end < 0 {
			break
		}
		if open > 0 {
			out = append(out, snippetPart{Text: s[:open]})
		}
		out = append(out, snippetPart{Text: s[open+1 : open+1+end], Hit: true})
		s = s[open+2+end:]
	}
	if s != "" {
		out = append(out, snippetPart{Text: s})
	}
	return out
}
