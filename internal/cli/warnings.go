package cli

import (
	"fmt"
	"io"

	"github.com/djm56/cairnbook/internal/core"
)

// writeWarnings prints the warnings a write returned, one line each, to w. A write's result
// goes to standard output and its warnings go to standard error, so a script that reads the
// result is not disturbed by them and a person at a terminal still sees them. With --json the
// warnings are part of the printed object instead (the "warnings" key), and this is not called.
// It prints nothing when there are none. A warning names a field and a kind, never the text
// that matched, so the line is safe to keep in a log.
func writeWarnings(w io.Writer, ws []core.Warning) {
	for _, warn := range ws {
		fmt.Fprintf(w, "warning: %s\n", FoldLine(warn.Message))
	}
}
