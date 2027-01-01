package addons

import (
	"fmt"
	"strings"
	"testing"
)

// The AI review add-on's declaration and the checks its settings carry (PLAN M6.8 item 10). The save path in
// core, which adds the project check and the audit event, is in internal/core.

// TestBuiltinHoldsOnlyTheAIReview: the production registry holds the AI review and nothing else, and the
// declaration is what it promises: it makes network calls, declares its review job with no Run (the server binds
// it at start, so until then the scheduler has nothing to start), has every setting the brief names, and each
// setting's default is valid by its own rule.
func TestBuiltinHoldsOnlyTheAIReview(t *testing.T) {
	all := Builtin().All()
	if len(all) != 1 || all[0].Key != "ai-review" {
		t.Fatalf("Builtin holds %+v, want the AI review alone", all)
	}
	a := all[0]
	if !a.Network {
		t.Error("the AI review does not declare that it makes network calls")
	}
	if a.Job == nil || a.Job.Run != nil || a.Job.Schedule != nil {
		t.Errorf("the AI review's job = %+v, want declared with no Run and no Schedule: the server binds them", a.Job)
	}
	want := map[string]string{
		SettingProvider: "anthropic", SettingBaseURL: "https://api.anthropic.com", SettingModel: "", SettingOpenCodeSession: "false",
		SettingSchedule: "every-hours", SettingEveryHours: "24", SettingDailyTime: "03:00", SettingTimeZone: "UTC",
		SettingProjectsOptedIn: "", SettingLearningsPerRun: "50", SettingProposalsPerRun: "3",
		SettingTokensPerRun: "200000", SettingCostDayCents: "100", SettingCostMonthCents: "1000", SettingAllowedRanges: "",
	}
	if len(a.Settings) != len(want) {
		t.Errorf("%d settings, want %d", len(a.Settings), len(want))
	}
	for _, s := range a.Settings {
		def, ok := want[s.Key]
		if !ok {
			t.Errorf("unexpected setting %s", s.Key)
			continue
		}
		if got := s.DefaultText(); got != def {
			t.Errorf("default of %s = %q, want %q", s.Key, got, def)
		}
		if _, err := s.Check(s.DefaultText()); err != nil {
			t.Errorf("the default of %s fails its own check: %v", s.Key, err)
		}
	}
}

// TestValidateBaseURL: https is accepted anywhere; http only to this machine; and no user name, query,
// fragment, other scheme, blank or space-padded address.
func TestValidateBaseURL(t *testing.T) {
	good := []string{
		"https://api.anthropic.com", "https://gw.example.com/v1", "https://10.1.2.3:8443/v1", "HTTPS://Example.com",
		"http://localhost:11434", "http://127.0.0.1:8080/v1", "http://[::1]:8080", "http://LOCALHOST/v1",
	}
	for _, u := range good {
		if err := ValidateBaseURL(u); err != nil {
			t.Errorf("ValidateBaseURL(%q) = %v, want ok", u, err)
		}
	}
	bad := []string{
		"", " ", " https://example.com", "https://example.com ", "http://example.com", "http://10.0.0.5:8080",
		"http://localhost.example.com", "ftp://example.com", "file:///etc/passwd", "example.com", "//example.com",
		"https://user:pw@example.com", "https://user@example.com", "https://example.com/?a=1", "https://example.com?",
		"https://example.com/#frag", "https:example.com", "https://", "javascript:alert(1)", "https://exa mple.com",
	}
	for _, u := range bad {
		err := ValidateBaseURL(u)
		if err == nil {
			t.Errorf("ValidateBaseURL(%q) accepted it", u)
			continue
		}
		if strings.Contains(err.Error(), "example.com") || strings.Contains(err.Error(), "pw") {
			t.Errorf("the error for %q repeats typed text: %v", u, err)
		}
	}
}

// TestValidateBaseURLWith: with allowed ranges, http passes for a literal private address inside one of them
// (the outbound client's own rule) and for loopback; it fails for a private address outside them, for a
// public address, for link-local and metadata addresses whatever the ranges, and for a private host given by
// name. https is unaffected.
func TestValidateBaseURLWith(t *testing.T) {
	allow, err := ParseAllowedRanges("192.168.1.0/24, fd00::/8")
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{
		"http://192.168.1.10:11434", "http://192.168.1.10/v1", "http://[fd00::5]:8080", "http://127.0.0.1:8080",
		"http://localhost:11434", "https://api.anthropic.com", "https://192.168.9.9",
	} {
		if err := ValidateBaseURLWith(u, allow); err != nil {
			t.Errorf("ValidateBaseURLWith(%q) = %v, want ok", u, err)
		}
	}
	for _, u := range []string{
		"http://192.168.2.10", "http://10.0.0.5", "http://8.8.8.8", "http://169.254.169.254", "http://[fe80::1]",
		"http://llm.lan:11434", "http://192.168.1.10.example.com",
	} {
		if err := ValidateBaseURLWith(u, allow); err == nil {
			t.Errorf("ValidateBaseURLWith(%q) accepted it", u)
		}
	}
	// A public range is never in the list, so a public address over http fails even when the list is full.
	wide, _ := ParseAllowedRanges("10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,100.64.0.0/10,fc00::/7")
	if err := ValidateBaseURLWith("http://8.8.8.8", wide); err == nil {
		t.Error("a public address over http was accepted with every private block allowed")
	}
	// With no ranges the rule is the narrow one.
	if err := ValidateBaseURLWith("http://192.168.1.10", nil); err == nil {
		t.Error("a private address over http was accepted with no allowed range")
	}
}

// TestAIReviewChecksBaseURLAgainstItsRanges: the AI review's cross-setting rule reads the base URL and the
// allowed ranges of the same set of values.
func TestAIReviewChecksBaseURLAgainstItsRanges(t *testing.T) {
	a := AIReview()
	if a.CheckValues == nil {
		t.Fatal("the AI review declares no rule across settings")
	}
	vals := func(u, ranges string) map[string]any {
		return map[string]any{SettingBaseURL: u, SettingAllowedRanges: ranges, SettingSchedule: ScheduleEveryHours, SettingEveryHours: int64(24)}
	}
	if err := a.CheckValues(vals("http://192.168.1.10:11434", "192.168.1.0/24")); err != nil {
		t.Errorf("a private address inside its range: %v", err)
	}
	if err := a.CheckValues(vals("http://192.168.1.10:11434", "")); err == nil {
		t.Error("a private address with no range was accepted")
	}
	if err := a.CheckValues(vals("http://8.8.8.8", "192.168.1.0/24")); err == nil {
		t.Error("a public address over http was accepted")
	}
}

// TestValidateAllowedRanges: empty is none; each entry must be an address or prefix inside the private blocks;
// a public, link-local, whole-space or too-wide range, a word and a blank entry are refused.
func TestValidateAllowedRanges(t *testing.T) {
	for _, ok := range []string{
		"", "   ", "10.0.0.0/8", "10.1.0.0/16, 192.168.0.0/24", "172.16.0.0/12,100.64.0.0/10", "fd00::/8", "fc00::/7",
		"192.168.1.20", "10.1.2.3/16",
	} {
		if err := ValidateAllowedRanges(ok); err != nil {
			t.Errorf("ValidateAllowedRanges(%q) = %v, want ok", ok, err)
		}
	}
	for _, bad := range []string{
		"8.8.8.0/24", "0.0.0.0/0", "::/0", "10.0.0.0/7", "172.16.0.0/11", "192.168.0.0/15", "100.64.0.0/9", "fe80::/10",
		"169.254.0.0/16", "127.0.0.0/8", "10.0.0.0/8,", ",10.0.0.0/8", "10.0.0.0/8,,10.1.0.0/16", "localhost", "10.0.0.0/33",
		"::ffff:10.0.0.1", "11.0.0.1",
	} {
		err := ValidateAllowedRanges(bad)
		if err == nil {
			t.Errorf("ValidateAllowedRanges(%q) accepted it", bad)
		} else if strings.Contains(err.Error(), "8.8.8") {
			t.Errorf("the error for %q repeats typed text: %v", bad, err)
		}
	}
	got, err := ParseAllowedRanges("10.1.2.3/16, 192.168.1.20")
	if err != nil || len(got) != 2 || got[0].String() != "10.1.0.0/16" || got[1].String() != "192.168.1.20/32" {
		t.Errorf("ParseAllowedRanges = %v, %v; want the masked prefix and the host prefix", got, err)
	}
}

// TestChoiceAndProjectsSettings: a choice takes only its options; a set of projects is made canonical (sorted,
// no repeat) and refuses a bad name, a blank entry and more than MaxProjects.
func TestChoiceAndProjectsSettings(t *testing.T) {
	choice := Setting{Key: "c", Label: "C", Kind: SettingChoice, Options: []string{"a", "b"}}
	if choice.DefaultText() != "a" {
		t.Errorf("a choice defaults to %q, want its first option", choice.DefaultText())
	}
	if v, err := choice.Check("b"); err != nil || v != "b" {
		t.Errorf("Check(b) = %v, %v", v, err)
	}
	for _, bad := range []string{"", "c", "A", "a,b", "a "} {
		if _, err := choice.Check(bad); err == nil {
			t.Errorf("a choice accepted %q", bad)
		}
	}

	set := Setting{Key: "p", Label: "P", Kind: SettingProjects}
	if v, err := set.Check("zed,alpha,zed,mid-1"); err != nil || v != "alpha,mid-1,zed" {
		t.Errorf("Check = %v, %v; want the sorted set with no repeat", v, err)
	}
	if v, err := set.Check(""); err != nil || v != "" {
		t.Errorf("Check(\"\") = %v, %v; want the empty set", v, err)
	}
	for _, bad := range []string{",", "a,", ",a", "a,,b", "A", "a b", "a_b", "-a", "a-", strings.Repeat("a", 65), "a\nb"} {
		if _, err := set.Check(bad); err == nil {
			t.Errorf("a set of projects accepted %q", bad)
		}
	}
	var many []string
	for i := 0; i <= MaxProjects; i++ {
		many = append(many, fmt.Sprintf("p%d", i))
	}
	if _, err := set.Check(strings.Join(many, ",")); err == nil {
		t.Errorf("a set of %d projects was accepted, want at most %d", len(many), MaxProjects)
	}
}

// TestRegisterRefusesAChoiceWithNoOptions: a choice with nothing to choose is a build fault.
func TestRegisterRefusesAChoiceWithNoOptions(t *testing.T) {
	a := demo("c")
	a.Settings = []Setting{{Key: "k", Label: "K", Kind: SettingChoice}}
	if err := NewRegistry().Register(a); err == nil {
		t.Error("a choice with no options was registered")
	}
}
