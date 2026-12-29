package addons

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// demo returns a valid add-on to register, with the key given.
func demo(key string) Addon {
	return Addon{Key: key, Name: "Demo", Description: "A test add-on."}
}

func TestValidKey(t *testing.T) {
	for _, ok := range []string{"ai-review", "a", "demo2", "a-b-c"} {
		if !ValidKey(ok) {
			t.Errorf("ValidKey(%q) = false, want true", ok)
		}
	}
	for _, bad := range []string{"", "Demo", "-a", "a-", "a--b", "1a", "a_b", "a b", "a/b", strings.Repeat("a", MaxKeyLen+1)} {
		if ValidKey(bad) {
			t.Errorf("ValidKey(%q) = true, want false", bad)
		}
	}
}

func TestForcedOffReadsOnlyOff(t *testing.T) {
	for v, want := range map[string]bool{"off": true, "OFF": true, " Off ": true, "": false, "on": false, "0": false, "offf": false} {
		if got := ForcedOff(v); got != want {
			t.Errorf("ForcedOff(%q) = %v, want %v", v, got, want)
		}
	}
}

func TestRegistryRegistersAndListsInKeyOrder(t *testing.T) {
	r := NewRegistry()
	for _, k := range []string{"zed", "alpha"} {
		if err := r.Register(demo(k)); err != nil {
			t.Fatal(err)
		}
	}
	all := r.All()
	if len(all) != 2 || all[0].Key != "alpha" || all[1].Key != "zed" {
		t.Fatalf("All = %+v, want alpha then zed", all)
	}
	if a, ok := r.Get("zed"); !ok || a.Name != "Demo" {
		t.Errorf("Get(zed) = %+v, %v", a, ok)
	}
	if _, ok := r.Get("nope"); ok {
		t.Error("Get(nope) found an add-on that was never registered")
	}
}

// TestNilAndEmptyRegistryHoldNothing: a nil registry and a new one are a build with no add-on. The production
// registry holds the AI review and nothing else (TestBuiltinHoldsOnlyTheAIReview).
func TestNilAndEmptyRegistryHoldNothing(t *testing.T) {
	var nilReg *Registry
	for name, r := range map[string]*Registry{"nil": nilReg, "empty": NewRegistry()} {
		if len(r.All()) != 0 {
			t.Errorf("%s registry lists add-ons", name)
		}
		if _, ok := r.Get("ai-review"); ok {
			t.Errorf("%s registry finds an add-on", name)
		}
	}
}

func TestRegisterRefusals(t *testing.T) {
	r := NewRegistry()
	if err := r.Register(demo("dup")); err != nil {
		t.Fatal(err)
	}
	bad := map[string]Addon{
		"twice":           demo("dup"),
		"bad key":         demo("Bad Key"),
		"no name":         {Key: "x", Description: "d"},
		"no description":  {Key: "x", Name: "n"},
		"bad setting key": {Key: "x", Name: "n", Description: "d", Settings: []Setting{{Key: "Bad", Label: "L", Kind: SettingText}}},
		"setting twice": {Key: "x", Name: "n", Description: "d", Settings: []Setting{
			{Key: "a", Label: "L", Kind: SettingText}, {Key: "a", Label: "M", Kind: SettingText}}},
		"setting no label": {Key: "x", Name: "n", Description: "d", Settings: []Setting{{Key: "a", Kind: SettingText}}},
		"min above max":    {Key: "x", Name: "n", Description: "d", Settings: []Setting{{Key: "a", Label: "L", Kind: SettingInt, Min: 5, Max: 1}}},
		"default out":      {Key: "x", Name: "n", Description: "d", Settings: []Setting{{Key: "a", Label: "L", Kind: SettingInt, Min: 1, Max: 3, Default: "9"}}},
		"unknown kind":     {Key: "x", Name: "n", Description: "d", Settings: []Setting{{Key: "a", Label: "L", Kind: "blob"}}},
	}
	for name, a := range bad {
		if err := r.Register(a); err == nil {
			t.Errorf("%s: Register accepted it", name)
		}
	}
	if len(r.All()) != 1 {
		t.Errorf("a refused registration left %d add-ons, want 1", len(r.All()))
	}
}

func TestSettingCheck(t *testing.T) {
	text := Setting{Key: "t", Label: "Label", Kind: SettingText, MaxLen: 5}
	num := Setting{Key: "n", Label: "Count", Kind: SettingInt, Min: 1, Max: 10}
	sw := Setting{Key: "b", Label: "Switch", Kind: SettingBool}

	if v, err := text.Check("hello"); err != nil || v != "hello" {
		t.Errorf("text at its limit = %v, %v", v, err)
	}
	for _, bad := range []string{"toolong", "a\nb", "a\x00b"} {
		if _, err := text.Check(bad); err == nil {
			t.Errorf("text %q was accepted", bad)
		}
	}
	if v, err := num.Check(" 7 "); err != nil || v != int64(7) {
		t.Errorf("int 7 = %v, %v", v, err)
	}
	for _, bad := range []string{"0", "11", "x", "", "1.5"} {
		if _, err := num.Check(bad); err == nil {
			t.Errorf("int %q was accepted", bad)
		}
	}
	if v, err := sw.Check("true"); err != nil || v != true {
		t.Errorf("bool true = %v, %v", v, err)
	}
	if v, err := sw.Check("false"); err != nil || v != false {
		t.Errorf("bool false = %v, %v", v, err)
	}
	if _, err := sw.Check("yes"); err == nil {
		t.Error("bool yes was accepted")
	}
	// The default text length applies when the schema gives none.
	if _, err := (Setting{Label: "L", Kind: SettingText}).Check(strings.Repeat("a", DefaultTextLen+1)); err == nil {
		t.Error("a text over the default length was accepted")
	}
	// A refusal says what is wrong and never repeats what was typed.
	if _, err := text.Check("secret-value"); err == nil || strings.Contains(err.Error(), "secret-value") {
		t.Errorf("the refusal repeats the typed text: %v", err)
	}
}

func TestFormatReadsStoredJSONValues(t *testing.T) {
	for in, want := range map[any]string{"a": "a", true: "true", false: "false", float64(12): "12", int64(3): "3", nil: "", struct{}{}: ""} {
		if got := Format(in); got != want {
			t.Errorf("Format(%v) = %q, want %q", in, got, want)
		}
	}
}

// TestJobIntervalDefaultsTo24Hours: a job that declares no interval runs daily, and a declared one is used.
func TestJobIntervalDefaultsTo24Hours(t *testing.T) {
	if got := (Job{}).Interval(); got != DefaultEvery || DefaultEvery != 24*time.Hour {
		t.Errorf("Interval of a job with none = %v, want 24h", got)
	}
	if got := (Job{Every: 90 * time.Minute}).Interval(); got != 90*time.Minute {
		t.Errorf("Interval = %v, want 90m", got)
	}
}

// TestRegisterRefusesANegativeJobInterval: a job may not declare a negative interval.
func TestRegisterRefusesANegativeJobInterval(t *testing.T) {
	a := demo("neg")
	a.Job = &Job{Name: "j", Every: -time.Second}
	if err := NewRegistry().Register(a); err == nil {
		t.Error("an add-on with a negative job interval was registered")
	}
}

// TestRetryAfterWrapsAndUnwraps: RetryAfter keeps the cause visible to errors.Is, is found by errors.As
// even when wrapped again, and wraps nothing for a nil error.
func TestRetryAfterWrapsAndUnwraps(t *testing.T) {
	cause := errors.New("provider busy")
	err := fmt.Errorf("call failed: %w", RetryAfter(2*time.Minute, cause))
	var ra *RetryAfterError
	if !errors.As(err, &ra) || ra.After != 2*time.Minute {
		t.Fatalf("errors.As = %v, %v; want a RetryAfterError of 2m", ra, errors.As(err, &ra))
	}
	if !errors.Is(err, cause) {
		t.Error("the cause is not visible through the wrapper")
	}
	if !strings.Contains(RetryAfter(time.Minute, cause).Error(), "provider busy") {
		t.Error("the text of the wrapper lost the cause")
	}
	if RetryAfter(time.Minute, nil) != nil {
		t.Error("RetryAfter of nil is not nil")
	}
}
