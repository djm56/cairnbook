package ui

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
)

// templateFiles holds the layout and the page templates, embedded so the binary carries
// its own pages. html/template is the only template package used (DESIGN §5.5).
//
//go:embed templates/*.html
var templateFiles embed.FS

// staticFiles holds the files served at /ui/static/{file}: the stylesheets, the fonts and
// the pictures (DESIGN §5.5, Routes). The page's policy allows no inline style, so every
// rule is in app.css and tokens.css. tokens.css is generated from tokens/tokens.json. The
// font licences sit beside the fonts in the repository and are not served.
//
//go:embed static/*.css static/*.js static/fonts/*.woff2 static/img/*.svg static/img/*.webp
var staticFiles embed.FS

// staticTypes gives the Content-Type of each kind of file under /ui/static/. A file of
// another kind is not served.
var staticTypes = map[string]string{
	".css":   "text/css; charset=utf-8",
	".js":    "text/javascript; charset=utf-8",
	".woff2": "font/woff2",
	".svg":   "image/svg+xml",
	".webp":  "image/webp",
}

// serveStatic answers an embedded file under /ui/static/. It needs no session. A path that
// names no embedded file, a directory, or a file of a kind not in staticTypes is 404.
func serveStatic(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("file")
	ctype, ok := staticTypes[path.Ext(name)]
	if !ok || !fs.ValidPath(name) {
		http.NotFound(w, r)
		return
	}
	body, err := fs.ReadFile(staticFiles, "static/"+name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", ctype)
	_, _ = w.Write(body)
}
