package auth

import (
	"bytes"
	"strings"
	"testing"
)

// TestOneTimePasswordShape checks DESIGN §5.6.7: 20 symbols of the 31-symbol alphabet, none
// of 0 O 1 I L, shown in four groups of five, with the canonical form the display's symbols
// joined.
func TestOneTimePasswordShape(t *testing.T) {
	if len(OneTimeAlphabet) != 31 || strings.ContainsAny(OneTimeAlphabet, "01OIL") {
		t.Fatalf("alphabet = %q: want 31 symbols and none of 0 O 1 I L", OneTimeAlphabet)
	}
	canonical, display, err := NewOneTimePassword()
	if err != nil {
		t.Fatal(err)
	}
	if len(canonical) != OneTimeLength {
		t.Fatalf("canonical = %q: want %d symbols", canonical, OneTimeLength)
	}
	for _, c := range canonical {
		if !strings.ContainsRune(OneTimeAlphabet, c) {
			t.Fatalf("canonical = %q holds %q, outside the alphabet", canonical, c)
		}
	}
	groups := strings.Split(display, "-")
	if len(groups) != 4 || strings.Join(groups, "") != canonical {
		t.Fatalf("display = %q: want four hyphen-separated groups that join to %q", display, canonical)
	}
	for _, g := range groups {
		if len(g) != 5 {
			t.Fatalf("display = %q: group %q is not five symbols", display, g)
		}
	}
}

// TestOneTimePasswordIsFlat draws many passwords and checks that every symbol turns up about
// as often as every other: rejection sampling leaves no modulo bias. 31 symbols at 2 000 draws
// of 20 each is about 1 290 apiece; the bound is wide enough that a fair source never trips it
// and a bias of one symbol in 31 (the modulo bias of an unrejected byte) would not escape.
func TestOneTimePasswordIsFlat(t *testing.T) {
	const draws = 2000
	counts := map[rune]int{}
	for i := 0; i < draws; i++ {
		c, _, err := NewOneTimePassword()
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range c {
			counts[r]++
		}
	}
	want := draws * OneTimeLength / len(OneTimeAlphabet)
	for _, r := range OneTimeAlphabet {
		if n := counts[r]; n < want*85/100 || n > want*115/100 {
			t.Errorf("symbol %q drawn %d times, want about %d", r, n, want)
		}
	}
}

// TestOneTimePasswordRejectsHighBytes feeds a source of bytes the sampler must throw away and
// then bytes it must take, and checks that only the second are used and that a source that
// runs dry is an error and not a short password.
func TestOneTimePasswordRejectsHighBytes(t *testing.T) {
	src := append(bytes.Repeat([]byte{255, 248}, 40), bytes.Repeat([]byte{0}, 40)...)
	canonical, _, err := newOneTimePassword(bytes.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	if canonical != strings.Repeat(string(OneTimeAlphabet[0]), OneTimeLength) {
		t.Fatalf("canonical = %q, want twenty of the first symbol: the bytes 248 and 255 must be thrown away", canonical)
	}
	if _, _, err := newOneTimePassword(bytes.NewReader([]byte{1, 2, 3})); err == nil {
		t.Fatal("a source with too few bytes gave a password")
	}
}
