// Package cli holds the sub-commands that work with a Cairnbook server for a person or an
// agent with only a shell: task, step, event, learning, directive, recall, search and
// prime (issue #87). This file holds the text rules every command and the hook print by:
// a server-derived text is folded to printable form before it reaches a terminal or a
// model's context. The package calls internal/client through a core.Service, never the store.
package cli

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxLineRunes caps a server-derived text that the hook or status prints on one line:
// 200 runes. A longer text is cut and ends in an ellipsis. The hook's block goes into
// a model's context, so the cap is what keeps one long next action from filling it.
const MaxLineRunes = 200

// Plain returns a server-derived text as one printable line, capped at MaxLineRunes.
// Line breaks become spaces, control characters, format characters and escape sequences
// are dropped, and a text that is too long is cut with an ellipsis. Every text the hook or status
// prints from the server goes through it, so a title cannot end a
// line and start another, or move a terminal's cursor, or carry a line into a model's
// context that the hook did not write.
func Plain(s string) string {
	return capRunes(FoldLine(s), MaxLineRunes)
}

// FoldLine returns s as one line of printable text, with no cap. Export uses it for
// the single-line fields of a document: a title, an owner, a file path, an event's
// text. Every line break, tab and separator becomes a space, every other control
// character is dropped, and an escape sequence is removed whole. Edge spaces are
// trimmed. A format character (isFormat) is dropped too.
func FoldLine(s string) string {
	return collapseSpaces(SafePath(s))
}

// SafePath returns s with only the characters a terminal would act on made harmless, and
// every space kept exactly as it is: a path is shown as it is on disk, so a folder name
// with two spaces in a row, or a space at an edge, comes back unchanged. It applies
// FoldLine's character rules and stops before its space step: a line break, tab or
// separator becomes one space, a control character (C0, DEL, C1) is dropped, an escape
// sequence (ESC, CSI) is removed whole, and a format character (isFormat) is dropped. An
// invalid UTF-8 byte comes out as U+FFFD, so it changes the text too. So
// SafePath(s) == s exactly when s holds none of these, which is the test a caller uses
// to decide that a path may be quoted into a command. Nothing is trimmed or capped.
func SafePath(s string) string {
	var b strings.Builder
	rs := []rune(s)
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch {
		case r == 0x1b || r == 0x9b:
			// ESC, or the single-byte CSI: a sequence that changes the terminal. Its
			// parameters are not text, so the whole sequence goes.
			i = skipEscape(rs, i)
		case r == '\r' && i+1 < len(rs) && rs[i+1] == '\n':
			// A CRLF is one line break, not two spaces.
			b.WriteByte(' ')
			i++
		case isLineBreak(r):
			b.WriteByte(' ')
		case unicode.IsControl(r), isFormat(r):
			// Dropped: C0, DEL and C1 controls have no printable form, and a format
			// character reorders or hides text without showing anything.
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// isFormat reports whether r is a Unicode format character, general category Cf. Such a
// character shows nothing of its own but changes how the text around it is shown, or
// hides it: the soft hyphen U+00AD, the bidi marks U+061C, U+200E and U+200F, the bidi
// embeddings and overrides U+202A to U+202E, the zero-width characters U+200B to U+200D,
// the word joiner U+2060, the bidi isolates U+2066 to U+2069, the byte order mark
// U+FEFF, and the tag characters U+E0000 to U+E007F. All of Cf goes, the joiner U+200D
// included, so no emoji sequence survives.
func isFormat(r rune) bool {
	return unicode.Is(unicode.Cf, r)
}

// emptyLine is the line a list prints when it holds nothing: "no" and the name of the list, which is
// the name its --json key carries (tasks, learnings, directives, hits, lessons, mistakes). Every list
// verb prints this one form, so an empty answer is never a blank screen that a person cannot tell
// from a failure.
func emptyLine(list string) string {
	return "no " + list
}

// collapseSpaces turns each run of ASCII spaces in s into one space, and trims the edges.
// A removed control sequence can leave two spaces where one line break was, and a line
// should not read that way. Other spaces are left as they are.
func collapseSpaces(s string) string {
	var b strings.Builder
	space := false
	for _, r := range s {
		if r == ' ' {
			if !space {
				b.WriteRune(r)
			}
			space = true
			continue
		}
		space = false
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

// BlockText returns a text that keeps its line breaks, for the body of a section of a
// document. Carriage returns and the Unicode line separators become line feeds, and
// every control character other than the line feed and the tab is dropped, with any
// escape sequence, and every format character (isFormat) is dropped as well. The
// Markdown structure of the body is the author's, so it stays.
func BlockText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.ReplaceAll(s, " ", "\n")
	s = strings.ReplaceAll(s, " ", "\n")
	var b strings.Builder
	rs := []rune(s)
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch {
		case r == 0x1b || r == 0x9b:
			i = skipEscape(rs, i)
		case r == '\n' || r == '\t':
			b.WriteRune(r)
		case unicode.IsControl(r), isFormat(r):
			// Dropped, as FoldLine drops it.
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// isLineBreak reports whether r ends a line or separates what a person reads as
// separate words: the line feed, the carriage return, the other vertical controls, the
// tab, NEL, and the Unicode line and paragraph separators.
func isLineBreak(r rune) bool {
	switch r {
	case '\n', '\r', '\v', '\f', '\t', 0x85, 0x2028, 0x2029:
		return true
	}
	return false
}

// skipEscape returns the index of the last rune of the escape sequence that starts at
// rs[i], which is ESC or the C1 CSI. A sequence that is cut off by the end of the text
// ends the text. The forms handled are the control sequence (ESC [ ... final), the
// operating system command (ESC ] ... BEL or ESC \), a sequence with intermediate
// bytes, and the two-byte escape (ESC followed by one byte).
func skipEscape(rs []rune, i int) int {
	if rs[i] == 0x9b {
		return csiEnd(rs, i)
	}
	if i+1 >= len(rs) {
		return i
	}
	switch next := rs[i+1]; {
	case next == '[':
		return csiEnd(rs, i+1)
	case next == ']':
		for j := i + 2; j < len(rs); j++ {
			if rs[j] == 0x07 {
				return j
			}
			if rs[j] == 0x1b && j+1 < len(rs) && rs[j+1] == '\\' {
				return j + 1
			}
		}
		return len(rs) - 1
	case next >= 0x20 && next <= 0x2f:
		j := i + 1
		for j < len(rs) && rs[j] >= 0x20 && rs[j] <= 0x2f {
			j++
		}
		if j < len(rs) {
			return j
		}
		return len(rs) - 1
	default:
		return i + 1
	}
}

// csiEnd returns the index of the final byte of the control sequence whose introducer
// is at rs[i]: the first rune after it in 0x40 to 0x7e, or the last rune when there is
// none.
func csiEnd(rs []rune, i int) int {
	for j := i + 1; j < len(rs); j++ {
		if rs[j] >= 0x40 && rs[j] <= 0x7e {
			return j
		}
	}
	return len(rs) - 1
}

// capRunes returns s cut to n runes, the last of them an ellipsis, when s is longer.
func capRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}
