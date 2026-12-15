package ui

import (
	"net/url"
	"strconv"
)

// The numbered pager of a list page. It is generic: it holds page numbers and links, and the
// words for what is counted, and nothing about tasks, so any list can use it through the "pager"
// template block (layout.html).

// pagerWindow is how many page numbers show on each side of the current one. The first and last
// page always show, with a gap between them and the window when numbers are left out.
const pagerWindow = 2

// maxPageNumber is the highest page a list page accepts. It keeps (page - 1) * pageSize far from
// overflowing, and no list has so many pages.
const maxPageNumber = 100000

// pageLink is one entry of a pager's row of numbers: a link to a page, the current page (Current,
// no Href), or a gap (Gap), which stands for the numbers left out.
type pageLink struct {
	Number  int
	Href    string
	Current bool
	Gap     bool
}

// pager is the view of a numbered list's paging: where the page is, how many pages and items
// there are, and the links to move. Every link keeps the list's other filters.
type pager struct {
	// Page is the current page, Pages the number of pages (at least 1) and Total the number of
	// items in the whole filtered list.
	Page, Pages, Total int
	// Count is the total in words, "47 tasks".
	Count string
	// First is the link to page 1, kept for a page past the end to link back to.
	First string
	// Prev and Next are the links to the pages either side of the current one, "" at the ends.
	Prev, Next string
	// Links is the row of numbers, with gaps. It is empty when there is one page.
	Links []pageLink
}

// newPager builds the pager of page page of a list of total items, perPage to a page. one and
// many are the singular and plural of what is counted. href returns the link to page n, with the
// list's filters kept. A page past the end gets no Prev, Next or Links, since the list page shows
// its own way back; a total of zero has no page to show, so the pager is nil. A page below 1
// is read as page 1: there is no page 0, so no Prev link and no current number is made for one.
// The list pages reject such a number with 400 before they get here, so this is a guard for the
// next caller and not a path a request takes today.
func newPager(page, total, perPage int, one, many string, href func(n int) string) *pager {
	if total <= 0 || perPage < 1 {
		return nil
	}
	if page < 1 {
		page = 1
	}
	pages := (total + perPage - 1) / perPage
	p := &pager{Page: page, Pages: pages, Total: total, Count: countOf(total, one, many), First: href(1)}
	if page > pages || pages == 1 {
		return p
	}
	if page > 1 {
		p.Prev = href(page - 1)
	}
	if page < pages {
		p.Next = href(page + 1)
	}
	last := 0 // the last number added, so a jump of more than one makes a gap
	for n := 1; n <= pages; n++ {
		if n != 1 && n != pages && (n < page-pagerWindow || n > page+pagerWindow) {
			continue
		}
		// A gap of exactly one number is shown as that number: an ellipsis would hide nothing.
		if last != 0 && n-last == 2 {
			p.Links = append(p.Links, pageLink{Number: last + 1, Href: href(last + 1)})
		} else if last != 0 && n-last > 2 {
			p.Links = append(p.Links, pageLink{Gap: true})
		}
		l := pageLink{Number: n, Href: href(n)}
		if n == page {
			l.Current, l.Href = true, ""
		}
		p.Links = append(p.Links, l)
		last = n
	}
	return p
}

// pageHrefFunc returns a function that builds the link to page n of the list at path. The link
// carries query, with any page and cursor left out and page set to n, and no page parameter for
// page 1, so page 1 is the plain list address.
func pageHrefFunc(path string, query url.Values) func(n int) string {
	return func(n int) string {
		q := url.Values{}
		for k, v := range query {
			if k != "page" && k != "cursor" {
				q[k] = v
			}
		}
		if n > 1 {
			q.Set("page", strconv.Itoa(n))
		}
		if len(q) == 0 {
			return path
		}
		return path + "?" + q.Encode()
	}
}
