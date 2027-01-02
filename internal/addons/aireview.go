package addons

import (
	"errors"
	"fmt"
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
	SettingOpenCodeSession = "opencode-session"
	SettingSchedule        = "schedule"
	SettingEveryHours      = "every-hours"
	SettingDailyTime       = "daily-time"
	SettingTimeZone        = "time-zone"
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

// AIReview returns the declaration of the AI review add-on (PLAN M6.8 items 6 and 10): the switch, the
// settings schema, the provider key and one job, the review run. The job is declared here with no Run: the
// run needs the store and the provider key, which this package cannot import, so the server binds it at start
// (Registry.BindJob, internal/reviewrun). Until it is bound the scheduler has nothing to start. It declares
// Network, so Admin > Add-ons says it makes outbound calls, and so it may hold a provider key.
func AIReview() Addon {
	return Addon{
		Key:  AIReviewKey,
		Name: "AI review",
		Job: &Job{
			Name: "Review run",
			Description: "On the schedule you set (every N hours, or once a day at a time), reads the proposed learnings of the projects you ticked, and the directives in force that are due for review, and " +
				"drafts a suggestion for each, within the limits below. It changes no status and no directive.",
		},
		Description: "Reads proposed learnings, and the directives in force, in the projects you choose, and drafts " +
			"suggestions for you to decide. It never decides a learning or ratifies a directive. It sends text to the " +
			"AI provider you configure, so it is off until you turn it on, and each project is off until you opt it in.",
		Network:     true,
		CheckValues: checkAIReviewValues,
		Settings: []Setting{
			{Key: SettingProvider, Label: "Provider type", Kind: SettingChoice,
				Options: []string{ProviderAnthropic, ProviderOpenAICompatible},
				Help:    "anthropic is the Anthropic Messages API. openai-compatible is a Chat Completions endpoint: a gateway, or a local server such as Ollama."},
			{Key: SettingBaseURL, Label: "Base URL", Kind: SettingText, Default: "https://api.anthropic.com",
				Help: "https only, except to this machine (localhost, 127.0.0.1 or ::1) or to an address written as numbers that is inside the allowed ranges below. No user name, query or fragment. Changing it clears the stored key."},
			{Key: SettingModel, Label: "Model", Kind: SettingText, MaxLen: 100,
				Help: "The model name the provider expects. Left empty until you choose one."},
			{Key: SettingOpenCodeSession, Label: "OpenCode session header", Kind: SettingBool,
				Help: "Off by default. Turn it on for OpenCode Go (opencode.ai), which refuses a call that has no x-opencode-session header. Used only with the openai-compatible provider type. The value is a random id made for each run or test, and holds no host, user, project or key. Changing it does not clear the stored key."},
			{Key: SettingSchedule, Label: "Schedule", Kind: SettingChoice,
				Options: []string{ScheduleEveryHours, ScheduleDaily},
				Help:    "every-hours runs the review the number of hours below after the last run ended. daily runs it once a day at the time and in the time zone below. A change that makes the next run sooner applies within a minute; one that makes it later applies after the run already due."},
			{Key: SettingEveryHours, Label: "Run every (hours)", Kind: SettingInt, Min: 1, Max: 720, Default: "24",
				Help: "Used when the schedule is every-hours. The time between runs."},
			{Key: SettingDailyTime, Label: "Daily time (HH:MM)", Kind: SettingText, MaxLen: 5, Default: "03:00", Validate: validateTimeOfDay,
				Help: "Used when the schedule is daily. 24-hour clock, 00:00 to 23:59, in the time zone below. When a clock change skips this time the run is made when the clock jumps, and when it shows the time twice the run is made once."},
			{Key: SettingTimeZone, Label: "Time zone", Kind: SettingText, MaxLen: 64, Default: "UTC", Validate: validateZone,
				Help: "Used when the schedule is daily. A time zone name from the time zone database, written Area/Location, or UTC. It is not read from the host's own settings."},
			{Key: SettingProjectsOptedIn, Label: "Projects the review may read and send", Kind: SettingProjects,
				Help: "A project is off until you tick it, and a project made later starts off."},
			{Key: SettingLearningsPerRun, Label: "Learnings per run", Kind: SettingInt, Min: 1, Max: 500, Default: "50"},
			{Key: SettingProposalsPerRun, Label: "New directive proposals per run", Kind: SettingInt, Min: 0, Max: 20, Default: "3"},
			{Key: SettingTokensPerRun, Label: "Tokens per run", Kind: SettingInt, Min: 10000, Max: 10000000, Default: "200000",
				Help: "The most tokens one run may use, counting each call at its worst case before it is sent (a token for every byte of text, a margin of 256, and the reply limit). One call with one small learning and no directives needs about 6800, and the project's directives, similar learnings and close records add to that. The learning calls come first; a call that reviews directives is sized in the same way, takes what is left, and is skipped, without stopping the run, when it does not fit. A learning call that does not fit, for any ticked project, stops the run with token_limit, and then no directive call is made (the run history shows it as no directive review). If directive suggestions never appear, raise Tokens per run or lower Learnings per run."},
			{Key: SettingCostDayCents, Label: "Cost per day (US cents)", Kind: SettingInt, Min: 1, Max: 1000000, Default: "100",
				Help: "100 cents is $1."},
			{Key: SettingCostMonthCents, Label: "Cost per month (US cents)", Kind: SettingInt, Min: 1, Max: 10000000, Default: "1000",
				Help: "1000 cents is $10."},
			{Key: SettingAllowedRanges, Label: "Allowed private address ranges", Kind: SettingText, MaxLen: 500, Validate: ValidateAllowedRanges,
				Help: "Empty by default. Separate with commas. Each range must lie inside 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, 100.64.0.0/10 or fc00::/7."},
		},
	}
}

// ValidateBaseURL checks the base URL of a provider with no allowed private range: see ValidateBaseURLWith.
func ValidateBaseURL(raw string) error {
	return ValidateBaseURLWith(raw, nil)
}

// checkAIReviewValues is the AI review's rule across settings (Addon.CheckValues): the schedule must build
// (ScheduleFromValues), and the base URL is checked
// against the allowed ranges saved in the same request, so an http URL to a private address passes only when
// its address is inside one of them. The errors are fixed sentences.
func checkAIReviewValues(values map[string]any) error {
	// The schedule is read the way the job will read it, so a daily schedule that cannot be built is refused
	// here and never stored. Each field has passed its own check already; this is the rule across them.
	if _, _, err := ScheduleFromValues(values); err != nil {
		return fmt.Errorf("Schedule: %w", err)
	}
	rawURL, _ := values[SettingBaseURL].(string)
	rawRanges, _ := values[SettingAllowedRanges].(string)
	allow, err := ParseAllowedRanges(rawRanges)
	if err != nil {
		return nil // the ranges setting reports its own fault
	}
	if err := ValidateBaseURLWith(rawURL, allow); err != nil {
		return fmt.Errorf("Base URL: %w", err)
	}
	return nil
}

// ValidateBaseURLWith checks the base URL of a provider: an absolute https URL with a host, or an http URL
// to this machine (localhost, or a loopback address) or to a literal private address that is inside one of
// allow (the allowed ranges), which is the outbound client's own rule for clear text
// (outbound.AllowsClearText). A private host given by name is refused over http, since a name is not looked
// up at save time: the address it resolves to is not known until a call is made. The URL has no user name
// or password, no query and no fragment. The outbound client checks the address it dials, after
// resolution, on every call. The errors are fixed sentences that hold no typed text.
func ValidateBaseURLWith(raw string, allow []netip.Prefix) error {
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
		if clearTextHost(u.Hostname(), allow) {
			return nil
		}
		return errors.New("must be https, except to this machine or to an address inside the allowed private ranges")
	}
	return errors.New("must start with https://")
}

// clearTextHost reports whether host may be reached over http: "localhost", or a literal address the
// outbound client would dial over clear text with allow (loopback, or private and inside allow).
func clearTextHost(host string, allow []netip.Prefix) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	a, err := netip.ParseAddr(host)
	return err == nil && outbound.AllowsClearText(a, allow)
}

// IsLocalServer reports whether the host of baseURL is a local server: "localhost", a loopback address, or a
// literal address inside one of allow (the allowed private ranges). It is the case in which a provider needs
// no key (Ollama on this machine, a gateway on the private network). A host given by name, other than
// localhost, is not one: a name is not looked up here, so it is never taken for a local server. An
// unreadable URL is not one.
func IsLocalServer(baseURL string, allow []netip.Prefix) bool {
	u, err := url.Parse(baseURL)
	if err != nil || u.Host == "" {
		return false
	}
	return clearTextHost(u.Hostname(), allow)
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
