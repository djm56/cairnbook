package ui

import (
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/djm56/cairnbook/internal/core"
)

// TestElevationDrawsOneMeasure checks the profile (docs/WEB-UI-DESIGN.md, Wayfinding): one
// line and one wash, a point for each value, a cairn only where asked, no text in the SVG,
// and hidden from screen readers, since the page states the figures.
func TestElevationDrawsOneMeasure(t *testing.T) {
	svg := string(elevation([]chartPoint{{Value: 2}, {Value: 5, Cairn: true}, {Value: 0}, {Value: 3}, {Value: 3}, {Value: 8, Cairn: true}}))
	for want, n := range map[string]int{
		`class="profile-line"`: 1, `class="profile-wash"`: 1, `class="profile-point"`: 6, `class="profile-cairn"`: 2,
	} {
		if got := strings.Count(svg, want); got != n {
			t.Errorf("%s: %d, want %d", want, got, n)
		}
	}
	if !strings.HasPrefix(svg, `<svg class="profile" viewBox="0 0 640 180" aria-hidden="true"`) {
		t.Errorf("the profile does not open as a hidden SVG: %.80s", svg)
	}
	for _, bad := range []string{"<text", "style=", "<script", "<rect"} {
		if strings.Contains(svg, bad) {
			t.Errorf("the profile carries %q", bad)
		}
	}
}

// TestElevationStaysInItsBox checks that every coordinate of the line, its control points
// included, lies inside the box and never below the floor, for rises, falls and zeros.
func TestElevationStaysInItsBox(t *testing.T) {
	cases := [][]int{{0, 0, 0, 0, 0, 0}, {9, 0, 0, 9, 0, 9}, {0, 1}, {5, 0, 0, 0, 0, 1}, {-3, 4}}
	num := regexp.MustCompile(`-?[0-9]+(?:\.[0-9]+)?`)
	path := regexp.MustCompile(`class="profile-line" d="([^"]*)"`)
	for _, vals := range cases {
		pts := make([]chartPoint, len(vals))
		for i, v := range vals {
			pts[i] = chartPoint{Value: v}
		}
		m := path.FindStringSubmatch(string(elevation(pts)))
		if m == nil {
			t.Fatalf("%v: no line", vals)
		}
		for i, s := range num.FindAllString(m[1], -1) {
			v, _ := strconv.ParseFloat(s, 64)
			limit := float64(chartW)
			if i%2 == 1 {
				limit = chartH - chartBot
			}
			if v < 0 || v > limit {
				t.Errorf("%v: coordinate %v is outside 0 to %v", vals, v, limit)
			}
		}
	}
}

// TestElevationNeedsTwoPoints checks that a profile of fewer than two points is not drawn.
func TestElevationNeedsTwoPoints(t *testing.T) {
	if elevation(nil) != "" || elevation([]chartPoint{{Value: 4}}) != "" {
		t.Error("a profile of fewer than two points was drawn")
	}
}

// TestShortMonth checks the labels under the profile.
func TestShortMonth(t *testing.T) {
	for in, want := range map[string]string{"2026-01": "Jan", "2026-12": "Dec", "2026-13": "2026-13", "June": "June", "": ""} {
		if got := shortMonth(in); got != want {
			t.Errorf("shortMonth(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestDashboardStatesTheProfileAsText checks that the dashboard draws the six months and
// states each month's figure beside the chart, and leaves a rate out when it has no base.
func TestDashboardStatesTheProfileAsText(t *testing.T) {
	d := &core.Dashboard{Monthly: []core.DashboardMonth{
		{Month: "2026-07", Closed: 0, Done: 0}, {Month: "2026-08", Closed: 4, Done: 3, DirectivesRatified: 1},
	}}
	p := dashboardOf(d)
	if p.Profile == "" || !p.AnyRatified {
		t.Fatal("the profile is not drawn, or the ratified month is not marked")
	}
	if p.Monthly[0].Short != "Jul" || p.Monthly[0].DonePct != "" || p.Monthly[1].DonePct != "75%" {
		t.Errorf("month rows = %+v", p.Monthly)
	}
	if p.CriteriaPct != "" || p.DonePct != "" {
		t.Error("a rate with no base is shown")
	}
}
