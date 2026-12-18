package auth

import (
	"crypto/rand"
	"fmt"
	"io"
	"strings"
)

// The one-time password (DESIGN §5.6.7): 20 characters from a 31-symbol alphabet, about 99
// bits, shown in four groups of five.
const (
	// OneTimeAlphabet is the digits and upper-case letters without the five look-alikes 0, O,
	// 1, I and L.
	OneTimeAlphabet = "23456789ABCDEFGHJKMNPQRSTUVWXYZ"
	// OneTimeLength is the number of symbols of a one-time password.
	OneTimeLength = 20

	// oneTimeGroup is the size of the groups it is shown in.
	oneTimeGroup = 5
	// oneTimeReject is the first byte value thrown away: 31 x 8 = 248, so a byte below it
	// taken modulo 31 makes every symbol equally likely.
	oneTimeReject = 248
)

// NewOneTimePassword returns a new one-time password in its two forms: the canonical form,
// the 20 upper-case symbols with no hyphen, which is what is hashed and stored, and the
// display form, four groups of five separated by hyphens, which is what the admin is shown
// once. Each symbol is drawn from crypto/rand by rejection sampling: a random byte of 248 or
// more is thrown away and another drawn, so there is no modulo bias. It returns an error only
// when the system's entropy cannot be read.
func NewOneTimePassword() (canonical, display string, err error) {
	return newOneTimePassword(rand.Reader)
}

// newOneTimePassword is NewOneTimePassword over the byte source r, so a test can feed it.
func newOneTimePassword(r io.Reader) (string, string, error) {
	out := make([]byte, 0, OneTimeLength)
	buf := make([]byte, 2*OneTimeLength) // a little over the 20 / (248/256) bytes it usually takes
	for len(out) < OneTimeLength {
		if _, err := io.ReadFull(r, buf); err != nil {
			return "", "", fmt.Errorf("auth: read entropy for a one-time password: %w", err)
		}
		for _, b := range buf {
			if b >= oneTimeReject {
				continue
			}
			out = append(out, OneTimeAlphabet[int(b)%len(OneTimeAlphabet)])
			if len(out) == OneTimeLength {
				break
			}
		}
	}
	canonical := string(out)
	groups := make([]string, 0, OneTimeLength/oneTimeGroup)
	for i := 0; i < OneTimeLength; i += oneTimeGroup {
		groups = append(groups, canonical[i:i+oneTimeGroup])
	}
	return canonical, strings.Join(groups, "-"), nil
}
