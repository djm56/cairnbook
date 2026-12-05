// Command gen writes ../static/tokens.css from tokens.json. It runs from
// `go generate ./internal/ui/...`, in the tokens directory.
package main

import (
	"fmt"
	"os"

	"github.com/djm56/cairnbook/internal/ui/tokens"
)

func main() {
	css, err := tokens.CSS(tokens.Source)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := os.WriteFile("../static/tokens.css", css, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
