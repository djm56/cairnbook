package outbound

import (
	"errors"
	"testing"
)

// TestParseAllowPrivate: the list an admin typed becomes the list New accepts, and anything New would refuse
// is refused here, with an error that holds no typed text.
func TestParseAllowPrivate(t *testing.T) {
	got, err := ParseAllowPrivate([]string{" 10.1.2.3/16 ", "192.168.1.20", "fd00::/8"})
	if err != nil || len(got) != 3 || got[0].String() != "10.1.0.0/16" || got[1].String() != "192.168.1.20/32" || got[2].String() != "fd00::/8" {
		t.Fatalf("ParseAllowPrivate = %v, %v", got, err)
	}
	if _, err := New(Options{AllowPrivate: got}); err != nil {
		t.Errorf("New refused a list ParseAllowPrivate accepted: %v", err)
	}
	if got, err := ParseAllowPrivate(nil); err != nil || len(got) != 0 {
		t.Errorf("ParseAllowPrivate(nil) = %v, %v; want none", got, err)
	}
	for _, bad := range [][]string{{"8.8.8.0/24"}, {"10.0.0.0/8", "0.0.0.0/0"}, {""}, {"nope"}, {"10.0.0.0/33"}, {"169.254.0.0/16"}} {
		got, err := ParseAllowPrivate(bad)
		if !errors.Is(err, ErrAllowList) || got != nil {
			t.Errorf("ParseAllowPrivate(%q) = %v, %v; want ErrAllowList and no list", bad, got, err)
		}
	}
}
