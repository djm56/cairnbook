package ui

import (
	"fmt"
	"html/template"
	"strings"
)

// The elevation profile is the web UI's one chart form (docs/WEB-UI-DESIGN.md, Wayfinding):
// one measure, a smooth line over a flat wash, a cairn at each point that matters, drawn on
// the server as SVG so it needs no script and passes the page policy. The SVG carries no
// text: the page states every figure beside it in HTML, and the SVG is hidden from screen
// readers. Its colours come from app.css through its classes.

// chartPoint is one point of a profile: its value, and whether a cairn marks it.
type chartPoint struct {
	Value int
	Cairn bool
}

// The profile's box, in SVG units. Points sit at the centres of equal columns, so a grid of
// labels with one column per point lines up under them at any width.
const (
	chartW   = 640
	chartH   = 180
	chartTop = 30 // room above the highest point for its cairn
	chartBot = 8
)

// elevation draws the profile of points. It is empty for fewer than two points. Values
// below zero are drawn at zero; a profile of zeros is a flat line on the floor.
func elevation(points []chartPoint) template.HTML {
	n := len(points)
	if n < 2 {
		return ""
	}
	top := 0
	for _, p := range points {
		top = max(top, p.Value)
	}
	if top == 0 {
		top = 1
	}
	floor := float64(chartH - chartBot)
	xy := make([][2]float64, n)
	for i, p := range points {
		x := (float64(i) + 0.5) * chartW / float64(n)
		y := floor - float64(max(p.Value, 0))/float64(top)*(floor-chartTop)
		xy[i] = [2]float64{x, y}
	}
	line := smoothPath(xy, floor)
	var b strings.Builder
	fmt.Fprintf(&b, `<svg class="profile" viewBox="0 0 %d %d" aria-hidden="true" focusable="false">`, chartW, chartH)
	fmt.Fprintf(&b, `<line class="profile-floor" x1="0" x2="%d" y1="%.1f" y2="%.1f"/>`, chartW, floor, floor)
	fmt.Fprintf(&b, `<path class="profile-wash" d="%s L%.1f,%.1f L%.1f,%.1f Z"/>`, line, xy[n-1][0], floor, xy[0][0], floor)
	fmt.Fprintf(&b, `<path class="profile-line" d="%s"/>`, line)
	for i, p := range xy {
		fmt.Fprintf(&b, `<circle class="profile-point" cx="%.1f" cy="%.1f" r="4"/>`, p[0], p[1])
		if points[i].Cairn {
			b.WriteString(cairnAt(p[0], p[1]-6))
		}
	}
	b.WriteString(`</svg>`)
	// The only template.HTML in the web UI: every byte above is a fixed string or a
	// formatted number, never stored text.
	return template.HTML(b.String())
}

// cairnAt draws the cairn glyph standing on (x, y): three stones, the widest at the foot.
func cairnAt(x, y float64) string {
	return fmt.Sprintf(`<g class="profile-cairn" transform="translate(%.1f,%.1f)">`+
		`<ellipse cx="0" cy="-3.2" rx="7" ry="3.2"/><ellipse cx=".8" cy="-9.4" rx="5" ry="2.6"/>`+
		`<ellipse cx="-.4" cy="-14.4" rx="3.2" ry="2"/></g>`, x, y)
}

// smoothPath joins the points with a Catmull-Rom curve written as cubic Béziers, so the line
// passes through every point. Two equal points are joined flat, and no control point goes
// below floor, so the line never shows a rise or a dip the figures do not have.
func smoothPath(pts [][2]float64, floor float64) string {
	var b strings.Builder
	fmt.Fprintf(&b, "M%.1f,%.1f", pts[0][0], pts[0][1])
	last := len(pts) - 1
	for i := 0; i < last; i++ {
		p0, p1, p2, p3 := pts[max(i-1, 0)], pts[i], pts[i+1], pts[min(i+2, last)]
		y1, y2 := p1[1]+(p2[1]-p0[1])/6, p2[1]-(p3[1]-p1[1])/6
		if p1[1] == p2[1] {
			y1, y2 = p1[1], p2[1]
		}
		fmt.Fprintf(&b, " C%.1f,%.1f %.1f,%.1f %.1f,%.1f",
			p1[0]+(p2[0]-p0[0])/6, min(y1, floor),
			p2[0]-(p3[0]-p1[0])/6, min(y2, floor),
			p2[0], p2[1])
	}
	return b.String()
}

// monthNames are the short month names the chart labels use.
var monthNames = [...]string{"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"}

// shortMonth turns a YYYY-MM month into its short name, or returns it as it is when it is
// not one.
func shortMonth(month string) string {
	var y, m int
	if len(month) == 7 && month[4] == '-' {
		if _, err := fmt.Sscanf(month, "%4d-%2d", &y, &m); err == nil && m >= 1 && m <= 12 {
			return monthNames[m-1]
		}
	}
	return month
}
