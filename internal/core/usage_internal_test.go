package core

import (
	"math/big"
	"testing"

	"github.com/djm56/cairnbook/internal/store"
)

// TestParseAndFormatPrice checks that a price text becomes nano-dollars exactly, comes back with two
// decimals and a third only when it is not zero, and that no text outside the form is read.
func TestParseAndFormatPrice(t *testing.T) {
	for _, c := range []struct {
		in   string
		nano int64
		out  string
	}{
		{"0", 0, "0.00"}, {"3", 3000, "3.00"}, {"3.7", 3700, "3.70"}, {"3.75", 3750, "3.75"},
		{"0.3", 300, "0.30"}, {"1.005", 1005, "1.005"}, {"0.001", 1, "0.001"}, {"00010", 10000, "10.00"},
		{"10000", store.MaxPriceNano, "10000.00"}, {"9999.999", 9_999_999, "9999.999"}, {"0.000", 0, "0.00"},
	} {
		got, err := parsePrice("input_price", c.in)
		if err != nil || got != c.nano {
			t.Errorf("parsePrice(%q) = %d, %v; want %d", c.in, got, err, c.nano)
			continue
		}
		if out := formatPrice(got); out != c.out {
			t.Errorf("formatPrice(%d) = %q, want %q", got, out, c.out)
		}
	}
	for _, in := range []string{
		"", " ", "-1", "+1", ".5", "5.", "1e3", "1,5", "0x10", "1.2345", "1.0000", "10000.001", "10001",
		"99999999999999999999999999", "0000000000000000000000000000099999", "３", "1 ", "free", "NaN",
	} {
		if got, err := parsePrice("input_price", in); err == nil {
			t.Errorf("parsePrice(%q) = %d, want an error", in, got)
		}
	}
}

// TestFormatNanoUSD checks the nine-decimal form of a cost, including a cost far above int64.
func TestFormatNanoUSD(t *testing.T) {
	huge, _ := new(big.Int).SetString("123456789012345678901234567890", 10)
	for _, c := range []struct {
		in   *big.Int
		want string
	}{
		{big.NewInt(0), "0.000000000"}, {big.NewInt(1), "0.000000001"}, {big.NewInt(999_999_999), "0.999999999"},
		{big.NewInt(1_000_000_000), "1.000000000"}, {big.NewInt(412_318_807_500), "412.318807500"},
		{huge, "123456789012345678901.234567890"},
	} {
		if got := formatNanoUSD(c.in); got != c.want {
			t.Errorf("formatNanoUSD(%s) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestCheckUsageRecordPassesWhatTheStoreAccepts checks that a record core passes is one the store's
// own rules accept (the store's rules are a subset of core's), at the edges of every field.
func TestCheckUsageRecordPassesWhatTheStoreAccepts(t *testing.T) {
	long := make([]byte, MaxUsageTextBytes)
	for i := range long {
		long[i] = 'a'
	}
	base := UsageRecord{MessageID: "m", Model: "x", SessionID: "s", OccurredAt: "2026-01-15T10:00:00Z"}
	for name, mod := range map[string]func(*UsageRecord){
		"plain": func(r *UsageRecord) {},
		"the longest text": func(r *UsageRecord) {
			r.MessageID, r.Model, r.SessionID, r.AgentID, r.AgentType = string(long), string(long), string(long), string(long), string(long)
		},
		"the largest": func(r *UsageRecord) {
			top := NewCount(MaxUsageCount)
			r.InputTokens, r.OutputTokens, r.CacheReadTokens, r.CacheWrite5mTokens, r.CacheWrite1hTokens = top, top, top, top, top
		},
		"the largest as 1e9": func(r *UsageRecord) { r.InputTokens, _ = ParseCount("1e9") },

		"first year":  func(r *UsageRecord) { r.OccurredAt = "0001-01-01T00:00:01Z" },
		"last year":   func(r *UsageRecord) { r.OccurredAt = "9999-12-31T23:59:59.999999999Z" },
		"offset zone": func(r *UsageRecord) { r.OccurredAt = "2026-01-15T23:30:00-05:00" },
		"nanoseconds": func(r *UsageRecord) { r.OccurredAt = "2026-01-15T10:00:00.123456789Z" },
	} {
		r := base
		mod(&r)
		rec, field, reason := checkUsageRecord(r)
		if reason != "" {
			t.Errorf("%s: rejected at %s: %s", name, field, reason)
			continue
		}
		if rec.OccurredAt.IsZero() {
			t.Errorf("%s: core passed a zero time", name)
		}
	}
	// Times that parse but that the store's fixed-width form cannot hold or that mean "no time".
	for name, at := range map[string]string{
		"the zero time":           "0001-01-01T00:00:00Z",
		"the zero time in a zone": "0001-01-01T05:00:00+05:00",
		"before year one in UTC":  "0001-01-01T00:30:00+01:00",
		"after year 9999 in UTC":  "9999-12-31T23:30:00-01:00",
	} {
		r := base
		r.OccurredAt = at
		if _, field, reason := checkUsageRecord(r); reason == "" || field != "occurred_at" {
			t.Errorf("%s (%s): passed, want a rejection of occurred_at", name, at)
		}
	}
}
