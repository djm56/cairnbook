package reviewrun

import (
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
)

// newTextLogger returns a logger that writes its lines, with their attributes, to w.
func newTextLogger(w io.Writer) *slog.Logger {
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

// source is one Go file of the package under test.
type source struct{ name, body string }

// sourcesOfThisPackage reads the non-test Go files of this package. A test runs in the package's folder.
func sourcesOfThisPackage(t *testing.T) []source {
	t.Helper()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	var out []source
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		b, err := os.ReadFile(e.Name())
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, source{e.Name(), string(b)})
	}
	if len(out) == 0 {
		t.Fatal("no source file found: the guard would check nothing")
	}
	return out
}
