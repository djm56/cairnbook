package core

import (
	"encoding/json"
	"testing"
)

// TestParseCountReadsNumbersExactly checks which JSON numbers are a count: a whole number from 0 to
// MaxUsageCount however it is written, read exactly with no rounding, and nothing else.
func TestParseCountReadsNumbersExactly(t *testing.T) {
	for _, c := range []struct {
		in   string
		want int64
	}{
		{"0", 0}, {"-0", 0}, {"0.0", 0}, {"0e5", 0}, {"0.000e999999999999", 0}, {"1", 1}, {"1.0", 1}, {"1e3", 1000},
		{"1E3", 1000}, {"1e+3", 1000}, {"1.0e3", 1000}, {"0.5e1", 5}, {"12.50e2", 1250}, {"100e-2", 1},
		{"1000000000", 1_000_000_000}, {"1e9", 1_000_000_000}, {"1.000000000e9", 1_000_000_000},
		{"999999999", 999_999_999}, {"0.999999999e9", 999_999_999},
	} {
		got, err := ParseCount(c.in)
		if err != nil {
			t.Errorf("ParseCount(%q): %v", c.in, err)
			continue
		}
		if n, ok := got.Value(); !ok || n != c.want {
			t.Errorf("ParseCount(%q).Value() = %d, %v; want %d, true", c.in, n, ok, c.want)
		}
	}
	for _, in := range []string{
		"1.5", "1.0000000001", "-1", "-0.5", "1e-1", "1e-9999999999999999999", "1000000001", "1.000000001e9", "1e10", "1e1000000",
		"99999999999999999999", "9223372036854775808", "1e99999999999999999999", "123456789012345678901234567890e-20",
		"0.1e0", "10e-2",
	} {
		got, err := ParseCount(in)
		if err != nil {
			t.Errorf("ParseCount(%q): %v, want a count that is out of range", in, err)
			continue
		}
		if n, ok := got.Value(); ok {
			t.Errorf("ParseCount(%q).Value() = %d, true; want it refused", in, n)
		}
	}
	for _, in := range []string{"", " 1", "1 ", `"5"`, "true", "null", "{}", "[]", "+1", ".5", "5.", "1e", "0x10", "01", "NaN"} {
		if _, err := ParseCount(in); err == nil {
			t.Errorf("ParseCount(%q) succeeded, want an error: it is not a JSON number", in)
		}
	}
}

// TestCountJSON checks that a count decodes from any JSON number, keeps its text when it is
// written back, leaves null alone, and that a value that is not a number fails the decode.
func TestCountJSON(t *testing.T) {
	var r UsageRecord
	body := `{"input_tokens":1e3,"output_tokens":1.5,"cache_read_tokens":null,"cache_write_5m_tokens":-3}`
	if err := json.Unmarshal([]byte(body), &r); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if n, ok := r.InputTokens.Value(); !ok || n != 1000 {
		t.Errorf("input_tokens = %d, %v; want 1000", n, ok)
	}
	for name, c := range map[string]Count{"output_tokens": r.OutputTokens, "cache_write_5m_tokens": r.CacheWrite5mTokens} {
		if _, ok := c.Value(); ok {
			t.Errorf("%s was read as a count, want it refused", name)
		}
	}
	if n, ok := r.CacheReadTokens.Value(); !ok || n != 0 {
		t.Errorf("a null count = %d, %v; want 0", n, ok)
	}
	out, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"message_id":"","model":"","session_id":"","input_tokens":1e3,"output_tokens":1.5,"cache_write_5m_tokens":-3,"occurred_at":""}`; string(out) != want {
		t.Errorf("encoded = %s, want %s", out, want)
	}
	for _, bad := range []string{`"5"`, `true`, `{}`, `[1]`} {
		if err := json.Unmarshal([]byte(`{"input_tokens":`+bad+`}`), new(UsageRecord)); err == nil {
			t.Errorf("a count of %s decoded, want the decode to fail", bad)
		}
	}
	if out, _ := json.Marshal(NewCount(7)); string(out) != "7" {
		t.Errorf("NewCount(7) encodes as %s, want 7", out)
	}
	if _, ok := NewCount(-1).Value(); ok {
		t.Error("NewCount(-1) is a count, want it refused")
	}
}
