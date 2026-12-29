package addons

import (
	"errors"
	"net/netip"
	"net/url"
	"strings"

	"github.com/djm56/cairnbook/internal/outbound"
)

// AIReviewKey is the key of the AI review add-on (PLAN M6.8 item 10, D47). It is also the name the stored
// settings and the provider key are filed under.
const AIReviewKey = "ai-review"

// The keys of the AI review's settings, in the order the form draws them.
const (
	SettingProvider        = "provider"
	SettingBaseURL         = "base-url"
	SettingModel           = "model"
	SettingEveryHours      = "every-hours"
	SettingProjectsOptedIn = "projects"
	SettingLearningsPerRun = "learnings-per-run"
	SettingProposalsPerRun = "proposals-per-run"
	SettingTokensPerRun    = "tokens-per-run"
	SettingCostDayCents    = "cost-per-day-cents"
	SettingCostMonthCents  = "cost-per-month-cents"
	SettingAllowedRanges   = "allowed-ranges"
)

// The two provider types of the AI review: the Anthropic Messages API, and an OpenAI-compatible Chat
// Completions endpoint, which also covers gateways and local servers such as Ollama.
const (
	ProviderAnthropic        = "anthropic"
	ProviderOpenAICompatible = "openai-compatible"
)

// AIReview returns the declaration of the AI review add-on (PLAN M6.8 item 10). In this cut it is the
// switch, the settings schema and the provider key only: it declares no Job, so the scheduler has nothing to
// start, and nothing in this build calls a provider, so an add-on that is on still makes no outbound call.
// It declares Network, so Admin > Add-ons says it will, and so it may hold a provider key.
func AIReview() Addon {
	return Addon{
		Key:  AIReviewKey,
		Name: "AI review",
		Description: "Reads proposed learnings, and the directives in force, in the projects you choose, and drafts " +
			"suggestions for you to decide. It never decides a learning or ratifies a directive. It sends text to the " +
			"AI provider you configure, so it is off until you turn it on, and each project is off until you opt it in.",
		Network: true,
		Settings: []Setting{
			{Key: SettingProvider, Label: "Provider type", Kind: SettingChoice,
				Options: []string{ProviderAnthropic, ProviderOpenAICompatible},
				Help:    "anthropic is the Anthropic Messages API. openai-compatible is a Chat Completions endpoint: a gateway, or a local server such as Ollama."},
			{Key: SettingBaseURL, Label: "Base URL", Kind: SettingText, Default: "https://api.anthropic.com", Validate: ValidateBaseURL,
				Help: "https only, except to this machine (localhost, 127.0.0.1 or ::1). No user name, query or fragment."},
			{Key: SettingModel, Label: "Model", Kind: SettingText, MaxLen: 100,
				Help: "The model name the provider expects. Left empty until you choose one."},
			{Key: SettingEveryHours, Label: "Run every (hours)", Kind: SettingInt, Min: 1, Max: 720, Default: "24",
				Help: "The time between runs. A daily time with a named time zone is not offered yet."},
			{Key: SettingProjectsOptedIn, Label: "Projects the review may read and send", Kind: SettingProjects,
				Help: "A project is off until you tick it, and a project made later starts off."},
			{Key: SettingLearningsPerRun, Label: "Learnings per run", Kind: SettingInt, Min: 1, Max: 500, Default: "50"},
			{Key: SettingProposalsPerRun, Label: "New directive proposals per run", Kind: SettingInt, Min: 0, Max: 20, Default: "3"},
			{Key: SettingTokensPerRun, Label: "Tokens per run", Kind: SettingInt, Min: 1000, Max: 10000000, Default: "200000"},
			{Key: SettingCostDayCents, Label: "Cost per day (US cents)", Kind: SettingInt, Min: 1, Max: 1000000, Default: "100",
				Help: "100 cents is $1."},
			{Key: SettingCostMonthCents, Label: "Cost per month (US cents)", Kind: SettingInt, Min: 1, Max: 10000000, Default: "1000",
				Help: "1000 cents is $10."},
			{Key: SettingAllowedRanges, Label: "Allowed private address ranges", Kind: SettingText, MaxLen: 500, Validate: ValidateAllowedRanges,
				Help: "Empty by default. Separate with commas. Each range must lie inside 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, 100.64.0.0/10 or fc00::/7."},
		},
	}
}

// ValidateBaseURL checks the base URL of a provider: an absolute https URL with a host, or an http URL
// whose host is the local machine (localhost, or a loopback address), which is the rule of the outbound
// client for clear text. It has no user name or password, no query and no fragment. The name is not looked
// up here: the outbound client checks the address it dials, after resolution, on every call. The errors
// are fixed sentences that hold no typed text.
func ValidateBaseURL(raw string) error {
	if raw == "" || raw != strings.TrimSpace(raw) {
		return errors.New("must be a web address with no space around it")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Opaque != "" {
		return errors.New("must be an absolute address such as https://host/path")
	}
	if u.User != nil {
		return errors.New("must hold no user name or password")
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return errors.New("must hold no query or fragment")
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return nil
	case "http":
		if isLoopbackHost(u.Hostname()) {
			return nil
		}
		return errors.New("must be https, except to this machine")
	}
	return errors.New("must start with https://")
}

// isLoopbackHost reports whether host is "localhost" or a loopback address.
func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	a, err := netip.ParseAddr(host)
	return err == nil && a.IsLoopback()
}

// ValidateAllowedRanges checks the text of the allowed private ranges: "" for none, or ranges separated by
// commas, each inside the private blocks the outbound client allows (outbound.ParseAllowPrivate). A blank
// entry, such as a trailing comma, is refused. The error is a fixed sentence.
func ValidateAllowedRanges(raw string) error {
	if _, err := ParseAllowedRanges(raw); err != nil {
		return errors.New("must be ranges inside 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, 100.64.0.0/10 or fc00::/7, separated by commas")
	}
	return nil
}

// ParseAllowedRanges turns the stored text of the allowed ranges into the list for
// outbound.Options.AllowPrivate. "" is no range. The code that builds the outbound client calls it, so a
// stored list is read by the rule that checked it.
func ParseAllowedRanges(raw string) ([]netip.Prefix, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	return outbound.ParseAllowPrivate(strings.Split(raw, ","))
}
