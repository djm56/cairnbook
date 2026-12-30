// Package shellquote quotes a string as one word for a POSIX shell. It is its own package so
// that both cmd/cairnbook (the rename command init prints) and internal/server (the restore
// commands) use one definition: cmd must not import the server for init, since only the
// commands that open the database may (see the reach guard test in internal/core).
package shellquote

import "strings"

// Quote returns s as one word for a POSIX shell: wrapped in single quotes. Each single quote
// in s becomes a close quote, an escaped quote, and a reopened quote. Nothing else in the word is
// special inside single quotes.
func Quote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
