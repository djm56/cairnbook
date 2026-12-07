// Package tokens turns the Carbon 3 design tokens into the web UI's tokens.css.
//
// tokens.json is a copy of the Cairnbook Carbon design system's tokens file, the one
// source of the colours, spacing, radii, shadows, sizes and font families
// (docs/WEB-UI-DESIGN.md, Sources). ../static/tokens.css is generated from it by
// `go generate ./internal/ui/...` and is never edited by hand; TestTokensCSSIsCurrent fails
// when the two differ.
package tokens

//go:generate go run ./gen

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
)

// Source is the embedded tokens.json.
//
//go:embed tokens.json
var Source []byte

// fontFaces are the embedded fonts, served beside tokens.css in /ui/static/fonts/. Only the
// upright faces ship: the web UI sets no italic.
var fontFaces = []struct{ family, file string }{
	{"Fraunces", "fraunces-latin-full-normal.woff2"},
	{"Geist", "geist-latin-wght-normal.woff2"},
	{"Geist Mono", "geist-mono-latin-wght-normal.woff2"},
}

// ease is the one easing curve of the UI (docs/WEB-UI-DESIGN.md, Motion).
const ease = "cubic-bezier(.22, 1, .36, 1)"

type token struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type group struct {
	Tokens []token `json:"tokens"`
}

type file struct {
	Name    string `json:"name"`
	Version int    `json:"version"`
	Color   group  `json:"color"`
	Spacing group  `json:"spacing"`
	Radius  group  `json:"radius"`
	Shadow  group  `json:"shadow"`
	Size    group  `json:"size"`
	Type    struct {
		Families map[string]string `json:"families"`
	} `json:"type"`
}

// CSS renders tokens.css from the contents of a tokens.json file.
func CSS(src []byte) ([]byte, error) {
	var f file
	if err := json.Unmarshal(src, &f); err != nil {
		return nil, fmt.Errorf("tokens.json: %w", err)
	}
	if len(f.Color.Tokens) == 0 {
		return nil, fmt.Errorf("tokens.json: no colour tokens")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "/* %s %d (Trailhead). Generated from internal/ui/tokens/tokens.json by\n", f.Name, f.Version)
	b.WriteString("   go generate ./internal/ui/...; do not edit. */\n:root {\n")
	for _, g := range []group{f.Color, f.Spacing, f.Radius, f.Shadow, f.Size} {
		for _, t := range g.Tokens {
			if err := check(t.Name, t.Value); err != nil {
				return nil, err
			}
			fmt.Fprintf(&b, "  --%s: %s;\n", t.Name, t.Value)
		}
	}
	for _, k := range []string{"display", "head", "prose", "mono"} {
		v, ok := f.Type.Families[k]
		if !ok {
			return nil, fmt.Errorf("tokens.json: no %q font family", k)
		}
		if err := check("font-"+k, v); err != nil {
			return nil, err
		}
		fmt.Fprintf(&b, "  --font-%s: %s;\n", k, v)
	}
	fmt.Fprintf(&b, "  --cb-ease: %s;\n}\n", ease)
	for _, ff := range fontFaces {
		fmt.Fprintf(&b, "@font-face { font-family: %q; src: url(\"fonts/%s\") format(\"woff2\"); font-weight: 100 900; font-style: normal; font-display: swap; }\n", ff.family, ff.file)
	}
	return []byte(b.String()), nil
}

// check refuses a name or value that could end the declaration or the rule it sits in, so a
// changed tokens.json cannot inject CSS.
func check(name, value string) error {
	for _, c := range name {
		if !(c == '-' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9') {
			return fmt.Errorf("tokens.json: token name %q is not lower-case letters, digits and hyphens", name)
		}
	}
	if value == "" || strings.ContainsAny(value, ";{}<>\\\n") || strings.Contains(value, "/*") {
		return fmt.Errorf("tokens.json: token %s has a value that is not a plain CSS value: %q", name, value)
	}
	return nil
}
