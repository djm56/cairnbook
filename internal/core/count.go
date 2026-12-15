package core

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// Count is one token count of a usage record (CONTRACT §4). It holds any JSON number a client
// sent, so that a number that is not a whole number from 0 to MaxUsageCount rejects its own
// record and not the whole call (CONTRACT §9 item 65). A whole number counts however it is
// written: 1000, 1e3 and 1.0e3 are the same count. The zero Count is 0, and is left out of a
// record's JSON.
//
// Build one in Go with NewCount, or from number text with ParseCount. Value reads it back.
type Count struct {
	n   int64  // the count, when ok
	lit string // the number as written on the wire, "" for a count made by NewCount
	bad bool   // the number is not a whole number from 0 to MaxUsageCount
}

// NewCount returns the count n. A negative n, or one above MaxUsageCount, is a count its record
// is rejected for, the same as on the wire.
func NewCount(n int64) Count {
	return Count{n: n, bad: n < 0 || n > MaxUsageCount}
}

// ParseCount returns the count written as lit, which must be a JSON number: an optional minus
// sign, digits, and an optional fraction and exponent, with nothing around it. A number that is
// not a whole number from 0 to MaxUsageCount is still a Count, and its record is rejected; the
// error is for text that is not a JSON number at all. The text is kept, so a client sends the
// number as it was written.
func ParseCount(lit string) (Count, error) {
	if lit == "" || !(lit[0] == '-' || (lit[0] >= '0' && lit[0] <= '9')) ||
		lit[len(lit)-1] < '0' || lit[len(lit)-1] > '9' || !json.Valid([]byte(lit)) {
		return Count{}, fmt.Errorf("core: %q is not a JSON number", lit)
	}
	n, ok := wholeCount(lit)
	return Count{n: n, lit: lit, bad: !ok}, nil
}

// Value returns the count, and false when it is not a whole number from 0 to MaxUsageCount.
func (c Count) Value() (int64, bool) {
	if c.bad {
		return 0, false
	}
	return c.n, true
}

// MarshalJSON writes the number as it was written, or the count as a plain integer when it was
// made by NewCount.
func (c Count) MarshalJSON() ([]byte, error) {
	if c.lit != "" {
		return []byte(c.lit), nil
	}
	return []byte(strconv.FormatInt(c.n, 10)), nil
}

// UnmarshalJSON reads a count. A JSON number of any form is kept, and judged later, per record.
// null leaves the count as it was, as for a plain integer. Anything else (text, true or false,
// an object, an array) is the wrong JSON type, and fails the decode, which refuses the whole
// call.
func (c *Count) UnmarshalJSON(data []byte) error {
	lit := string(data)
	if lit == "null" {
		return nil
	}
	got, err := ParseCount(lit)
	if err != nil {
		kind := "text"
		switch lit[0] {
		case '"':
		case 't', 'f':
			kind = "a boolean"
		case '{':
			kind = "an object"
		case '[':
			kind = "an array"
		default:
			kind = "not a number"
		}
		return fmt.Errorf("a token count is a JSON number, got %s", kind)
	}
	*c = got
	return nil
}

// wholeCount reads a JSON number, already known to be well formed, as an exact decimal and
// returns it as an int64 when it is a whole number from 0 to MaxUsageCount, however it is
// written (1.0, 1e3, -0). There is no floating point: the digits and the exponent are worked as
// text, so 1.0000000001 is a fraction and is never rounded to 1, and a huge exponent costs
// nothing.
func wholeCount(lit string) (int64, bool) {
	s := strings.TrimPrefix(lit, "-")
	negative := len(s) != len(lit)
	mantissa, expText, _ := strings.Cut(strings.ToLower(s), "e")
	whole, frac, _ := strings.Cut(mantissa, ".")
	digits := strings.TrimLeft(whole+frac, "0")
	if digits == "" {
		return 0, true // zero however it is written, "-0" and "0.000e9" included
	}
	if negative {
		return 0, false
	}
	var exp int64
	if expText != "" {
		e, err := strconv.ParseInt(expText, 10, 64)
		// A non-zero value with an exponent past ±2^40 is far out of range or a fraction far
		// below 1. The bound also keeps the sums below clear of overflow.
		if err != nil || e > 1<<40 || e < -(1<<40) {
			return 0, false
		}
		exp = e
	}
	// The value is digits times 10 to the scale. Trailing zeros of the digits move to the scale.
	trimmed := strings.TrimRight(digits, "0")
	scale := exp - int64(len(frac)) + int64(len(digits)-len(trimmed))
	if scale < 0 || int64(len(trimmed))+scale > 10 {
		return 0, false // a fraction, or more than ten digits: over MaxUsageCount either way
	}
	n, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil {
		return 0, false
	}
	for ; scale > 0; scale-- {
		n *= 10
	}
	return n, n <= MaxUsageCount
}
