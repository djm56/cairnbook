// Package addons is the registry of the add-ons built into the binary (docs/PLAN.md D49, M6.8
// item 1; docs/DESIGN.md §10.3). An add-on is a feature with a switch: it is compiled in, registered
// at start, and off until an admin turns it on in Admin > Add-ons. It is not code loaded at run time.
//
// This package holds only what an add-on declares about itself: a key, a name, a description, a
// settings schema, whether it makes network calls, its background job if it has one, and the title
// of its Admin panel. Whether an add-on is on, and the values of its settings, live in the database
// (the addons table, migration 0015) and are read and changed by internal/core. The package imports
// no store and opens no listener, so the reach guard keeps it clean.
//
// A Job is a declaration. The scheduler in internal/server (migration 0016, the jobs table) starts the job
// of an add-on that is active (on, and not forced off by CAIRNBOOK_ADDONS=off) and does not start the job
// of one that is not.
package addons

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// EnvAddons is the environment variable that disables every add-on, for recovery when an add-on stops
// the server working. The value "off" (any case, spaces ignored) forces every add-on off; no other
// value changes anything.
const EnvAddons = "CAIRNBOOK_ADDONS"

// ForcedOff reports whether the value of EnvAddons forces every add-on off.
func ForcedOff(value string) bool {
	return strings.EqualFold(strings.TrimSpace(value), "off")
}

// MaxKeyLen is the longest add-on key.
const MaxKeyLen = 32

// keyPattern is the form of an add-on key and of a setting key: lower-case letters and digits in
// hyphen-separated groups, starting with a letter, as "ai-review" is.
var keyPattern = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)

// ValidKey reports whether key has the form of an add-on key.
func ValidKey(key string) bool {
	return len(key) <= MaxKeyLen && keyPattern.MatchString(key)
}

// SettingKind is the type of one setting's value.
type SettingKind string

// The kinds of setting a schema may declare.
const (
	// SettingText is a line of text, at most Setting.MaxLen bytes (DefaultTextLen when 0).
	SettingText SettingKind = "text"
	// SettingBool is a switch, stored as true or false.
	SettingBool SettingKind = "bool"
	// SettingInt is a whole number from Setting.Min to Setting.Max, both included.
	SettingInt SettingKind = "int"
	// SettingChoice is one of Setting.Options, drawn as a list to pick from.
	SettingChoice SettingKind = "choice"
	// SettingProjects is a set of project names, stored as a sorted, comma-separated list with no repeat
	// ("" is none). A project that does not exist is refused by core, which can read the projects; this
	// package checks only the form of each name. A project made later is not in the set, so it starts off.
	SettingProjects SettingKind = "projects"
)

// MaxProjects is the most projects a SettingProjects value may name.
const MaxProjects = 1000

// projectNamePattern is the form of a project name, the same as core.ValidProjectName (core has a test that
// holds the two together): lower-case letters and digits in hyphen-separated groups, at most 64 bytes.
var projectNamePattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// ProjectNames splits the stored text of a SettingProjects value into its names, in order. "" is none.
func ProjectNames(text string) []string {
	if text == "" {
		return nil
	}
	return strings.Split(text, ",")
}

// DefaultTextLen is the longest text setting when the schema gives no MaxLen.
const DefaultTextLen = 200

// Setting is one entry of an add-on's settings schema. A setting holds no secret: a key or a token is
// not a setting (the provider key of M6.8 item 3 has its own storage), and an audit event names the
// settings that changed, never their values.
type Setting struct {
	// Key names the setting in the stored JSON and in the form. It has the form of ValidKey.
	Key string
	// Label is the name the form shows, and Help is one line under it. Both are fixed text.
	Label, Help string
	Kind        SettingKind
	// Default is the value in the form of Format, used until an admin saves one. Empty means the zero of
	// the kind: "" for a text, "false" for a bool and Min for an int (see DefaultText).
	Default string
	// Min and Max bound an int. MaxLen bounds a text, in bytes, and is DefaultTextLen when 0.
	Min, Max int
	MaxLen   int
	// Options are the values a SettingChoice takes, the first being the default when Default is empty.
	Options []string
	// Validate, when set, is an extra rule for a text: Check calls it with the text once the length and
	// line rules have passed, and its error text is shown as it is, so it must hold no typed text.
	Validate func(raw string) error
}

// DefaultText returns the value the setting has until an admin saves one, in the text form of Format:
// Default when it is set, else "" for a text, "false" for a switch and Min for a number.
func (s Setting) DefaultText() string {
	switch {
	case s.Default != "":
		return s.Default
	case s.Kind == SettingBool:
		return "false"
	case s.Kind == SettingInt:
		return strconv.Itoa(s.Min)
	case s.Kind == SettingChoice && len(s.Options) > 0:
		return s.Options[0]
	}
	return ""
}

// maxLen returns the longest value a text setting takes.
func (s Setting) maxLen() int {
	if s.MaxLen > 0 {
		return s.MaxLen
	}
	return DefaultTextLen
}

// Check validates the text of a form field for s and returns the value to store: a string for a text, a
// bool for a switch, an int64 for a number. A bool is the text "true" or "false" (a form maps an unticked
// box to "false" before it calls). The error says what is wrong in a fixed sentence that holds no typed text.
func (s Setting) Check(raw string) (any, error) {
	switch s.Kind {
	case SettingText:
		if len(raw) > s.maxLen() {
			return nil, fmt.Errorf("%s is too long: at most %d bytes", s.Label, s.maxLen())
		}
		if strings.ContainsAny(raw, "\r\n\x00") {
			return nil, fmt.Errorf("%s must be one line", s.Label)
		}
		if s.Validate != nil {
			if err := s.Validate(raw); err != nil {
				return nil, fmt.Errorf("%s: %w", s.Label, err)
			}
		}
		return raw, nil
	case SettingChoice:
		for _, o := range s.Options {
			if raw == o {
				return raw, nil
			}
		}
		return nil, fmt.Errorf("%s must be one of the choices offered", s.Label)
	case SettingProjects:
		return s.checkProjects(raw)
	case SettingBool:
		switch raw {
		case "true":
			return true, nil
		case "false":
			return false, nil
		}
		return nil, fmt.Errorf("%s must be on or off", s.Label)
	case SettingInt:
		n, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
		if err != nil || n < int64(s.Min) || n > int64(s.Max) {
			return nil, fmt.Errorf("%s must be a whole number from %d to %d", s.Label, s.Min, s.Max)
		}
		return n, nil
	}
	return nil, fmt.Errorf("%s has an unknown kind", s.Label)
}

// checkProjects checks a SettingProjects value: comma-separated project names, each of the form of a project
// name, at most MaxProjects of them. It returns the canonical text (sorted, no repeat), so two orders of the
// same set are the same value and do not read as a change.
func (s Setting) checkProjects(raw string) (any, error) {
	if raw == "" {
		return "", nil
	}
	seen := map[string]bool{}
	var names []string
	for _, n := range strings.Split(raw, ",") {
		if len(n) > 64 || !projectNamePattern.MatchString(n) {
			return nil, fmt.Errorf("%s must list project names, separated by commas", s.Label)
		}
		if !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	if len(names) > MaxProjects {
		return nil, fmt.Errorf("%s names too many projects: at most %d", s.Label, MaxProjects)
	}
	sort.Strings(names)
	return strings.Join(names, ","), nil
}

// Format returns v, a value as it comes back from stored JSON (a string, a bool or a float64), in the
// text form a field shows and Check reads. A value of another type, or none, is "".
func Format(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case bool:
		return strconv.FormatBool(x)
	case float64:
		return strconv.FormatInt(int64(x), 10)
	case int64:
		return strconv.FormatInt(x, 10)
	}
	return ""
}

// DefaultEvery is the time between two runs of a job that declares none: 24 hours (PLAN M6.8 item 10).
const DefaultEvery = 24 * time.Hour

// Job is the background job of an add-on. Run is the hook the scheduler of cairnbook serve
// (internal/server, M6.8 item 2 cut b) calls, in the background and never inside a request, only while the
// add-on is active (on, and not forced off). A job whose Run is nil is declared and never started.
type Job struct {
	// Name and Description say what the job does, in fixed text shown on the add-on's card.
	Name, Description string
	// Every is the time from the end of one run to the next one's due time; 0 means DefaultEvery.
	Every time.Duration
	// Daily, when set, replaces Every: the job runs once a day at a time of day in a named time zone, and Next
	// reads it. Nil means the interval Every.
	Daily *DailyAt
	// Run does one run of the job. It must stop when ctx ends: ctx ends when the server stops, when the
	// add-on is turned off while the run is under way, and when the run has taken longer than the
	// scheduler allows. A returned error is a failed run and is backed off from; wrap it with RetryAfter
	// to say how long to wait at least. The text of the error is stored in the database and shown to an
	// admin, and the scheduler removes only Cairnbook keys, Bearer tokens and what the secret patterns of
	// internal/secrets find in it: it must never contain a prompt, a model response body, a provider key or any other agent text. A job that makes outbound calls
	// must check that its add-on is still active before each call. It may be nil until the item that builds the job,
	// or until the server binds it (Registry.BindJob). What the run did goes to the run row through Report, which
	// the scheduler stores as given: counts and fixed words only, none of the text above.
	Run func(ctx context.Context) error
	// Schedule, when set, gives the schedule of the job from the add-on's settings, read each time the scheduler
	// makes a scheduling decision, so a changed setting is seen at the next tick. It is what ScheduleFromValues
	// returns over the stored values: either an interval or a daily time, and an error for a value it
	// cannot read. Two results fall back on the declared Every or Daily, and they differ in what the scheduler does:
	//   - no value (a nil error, with a zero or negative interval and no daily time): the declaration is in force, and
	//     the job runs on it (Cadence.Stored and Cadence.Unread are both false);
	//   - an error: Cadence.Unread is true, so the scheduler does not start the job until a later read succeeds.
	//     The declaration fills Cadence.Every and Cadence.Daily, which only NextAt (the admin's resume) uses.
	// It is the one place the schedule of a job is read: the scheduler reads every due time through CadenceNow, and
	// only the admin's resume of a paused job (core AddonJobResume) asks NextAt, which is CadenceNow and Next in one call.
	Schedule ScheduleFunc
}

// ScheduleFunc reads the schedule of a job from the add-on's stored settings: every, the time between runs, for
// an every-hours schedule, or daily, the time of day, for a daily one (exactly one is meaningful). It has the
// shape of ScheduleFromValues, which it is meant to call over the stored values.
type ScheduleFunc func(ctx context.Context) (every time.Duration, daily *DailyAt, err error)

// Interval returns the time between runs of the job from its declaration alone: Every, or DefaultEvery when
// Every is not above 0. The scheduler uses CadenceNow, which reads Schedule first.
func (j Job) Interval() time.Duration {
	if j.Every > 0 {
		return j.Every
	}
	return DefaultEvery
}

// Next returns when the job is due after from, which is the moment a run ended (or the scheduler looked), from
// its declaration alone: for a daily job the next time of day in its zone strictly after from (DailyAt.Next),
// else from plus Interval. The scheduler uses CadenceNow and Cadence.Next, which read Schedule first.
func (j Job) Next(from time.Time) time.Time {
	if j.Daily != nil {
		return j.Daily.Next(from)
	}
	return from.Add(j.Interval())
}

// ScheduleAt returns the schedule of the job now: what Schedule reports when it is set and gives a value
// (a daily time, or an interval above 0), else the declaration (Daily, else Interval). A Schedule that fails is
// not a failure of the job: its error is dropped and the declaration is used, so an unreadable setting cannot
// stop this call. Exactly one of the two results is meaningful: daily when it is not nil, else every.
func (j Job) ScheduleAt(ctx context.Context) (every time.Duration, daily *DailyAt) {
	every, daily, _, _ = j.scheduleAt(ctx)
	return every, daily
}

// scheduleAt is ScheduleAt that also says where the schedule came from. stored is true when it came from Schedule.
// Otherwise it is the declaration, and unread says why: true when Schedule returned an error, false when Schedule
// is nil or returned no value (a nil error, with no daily time and an interval of 0 or less), which leaves the
// declaration in force as Job.Schedule says.
func (j Job) scheduleAt(ctx context.Context) (every time.Duration, daily *DailyAt, stored, unread bool) {
	if j.Schedule != nil {
		e, d, err := j.Schedule(ctx)
		switch {
		case err != nil:
			return j.Interval(), j.Daily, false, true
		case d != nil || e > 0:
			return e, d, true, false
		}
	}
	return j.Interval(), j.Daily, false, false
}

// NextAt returns when the job is due after from, under the schedule it has now (ScheduleAt): the next time of
// day for a daily schedule, else from plus the interval. It reads the schedule once and falls back on the
// declaration when that read fails. Only the admin's resume of a paused job (core AddonJobResume) uses it, since
// the resume is the admin's own act and no stored due time is lost. The scheduler does not: it reads every due
// time through CadenceNow, so that it can tell a stored schedule from a declaration that stood in, and an
// unreadable one from both.
func (j Job) NextAt(ctx context.Context, from time.Time) time.Time {
	return j.CadenceNow(ctx).Next(from)
}

// Cadence is the schedule of a job as read at one moment (CadenceNow), kept so the scheduler can tell a schedule
// it could not read from one that is simply declared, and can use the same reading again later (at the end of a
// run that began with it).
type Cadence struct {
	// Every and Daily are the schedule, as in ScheduleAt: Daily when not nil, else Every.
	Every time.Duration
	Daily *DailyAt
	// Stored is true when the schedule was read from the add-on's settings (Job.Schedule gave a value).
	Stored bool
	// Unread is true only when the job's Schedule returned an error, so Every and Daily are the declaration
	// standing in for a setting the admin may have set to something else. It is false for a job with no Schedule,
	// whose declaration is the whole schedule, and for a Schedule that returned no value without an error, which
	// leaves the declaration in force (Stored is false then too).
	Unread bool
}

// CadenceNow reads the schedule of the job now, through the same rules as ScheduleAt, and says where it came from.
func (j Job) CadenceNow(ctx context.Context) Cadence {
	every, daily, stored, unread := j.scheduleAt(ctx)
	return Cadence{Every: every, Daily: daily, Stored: stored, Unread: unread}
}

// Next returns when the job is due after from under the cadence: the next time of day for a daily one, else from
// plus the interval. It is always after from.
func (c Cadence) Next(from time.Time) time.Time {
	if c.Daily != nil {
		return c.Daily.Next(from)
	}
	return from.Add(c.Every)
}

// RetryAfterError is an error from a job's Run that asks the scheduler not to start the job again
// before After has passed, as a provider's Retry-After header does. The scheduler waits at least After
// (cut to its own ceiling) and at least its own back-off, whichever is longer.
type RetryAfterError struct {
	After time.Duration
	Err   error
}

// Error returns the wrapped error's text, with the wait.
func (e *RetryAfterError) Error() string {
	return fmt.Sprintf("%v (retry after %s)", e.Err, e.After)
}

// Unwrap returns the wrapped error, so errors.Is and errors.As see through it.
func (e *RetryAfterError) Unwrap() error { return e.Err }

// RetryAfter wraps err so the scheduler waits at least after before it runs the job again. A nil err
// is returned as nil: a run that did not fail asks for no wait. The scheduler finds the wrapper with
// errors.As, so it may itself be wrapped further.
func RetryAfter(after time.Duration, err error) error {
	if err == nil {
		return nil
	}
	return &RetryAfterError{After: after, Err: err}
}

// Addon is what an add-on declares about itself. Key, Name and Description are required.
type Addon struct {
	// Key is the stable identifier stored in the database; it has the form of ValidKey and never changes.
	Key string
	// Name and Description are fixed text for the Admin > Add-ons page.
	Name, Description string
	// Settings is the schema of the add-on's settings, which Admin > Add-ons edits. Empty for none.
	Settings []Setting
	// Network is true when the add-on makes outbound network calls. The page says so, and an add-on
	// that is off makes none (CONTRACT item 94).
	Network bool
	// Job is the add-on's background job, or nil.
	Job *Job
	// Panel is the title of the add-on's own Admin panel, or "" for none. This item draws only the common
	// card, and routes no panel.
	Panel string
	// CheckValues, when set, is a rule across settings, for a value whose validity depends on another one.
	// core calls it once every setting has passed its own Setting.Check, with the checked values (a string
	// for a text or choice, a bool, an int64), in the same request and so in one view of them. Its error
	// text is shown as it is, so it must hold no typed text.
	CheckValues func(values map[string]any) error
}

// validate returns the first fault in a, or nil.
func (a Addon) validate() error {
	if !ValidKey(a.Key) {
		return fmt.Errorf("addons: key %q is not valid: lower-case letters and digits in hyphen-separated groups, at most %d characters", a.Key, MaxKeyLen)
	}
	if strings.TrimSpace(a.Name) == "" || strings.TrimSpace(a.Description) == "" {
		return fmt.Errorf("addons: %s needs a name and a description", a.Key)
	}
	if a.Job != nil && a.Job.Every < 0 {
		return fmt.Errorf("addons: %s: the job's interval is negative", a.Key)
	}
	if a.Job != nil && a.Job.Daily != nil && (a.Job.Daily.Zone == nil || a.Job.Daily.Minute < 0 || a.Job.Daily.Minute > 1439) {
		return fmt.Errorf("addons: %s: the job's daily time needs a zone and a minute from 0 to 1439", a.Key)
	}
	seen := map[string]bool{}
	for _, s := range a.Settings {
		switch {
		case !ValidKey(s.Key):
			return fmt.Errorf("addons: %s: setting key %q is not valid", a.Key, s.Key)
		case seen[s.Key]:
			return fmt.Errorf("addons: %s: setting %s is declared twice", a.Key, s.Key)
		case strings.TrimSpace(s.Label) == "":
			return fmt.Errorf("addons: %s: setting %s needs a label", a.Key, s.Key)
		case s.Kind == SettingInt && s.Min > s.Max:
			return fmt.Errorf("addons: %s: setting %s has a minimum above its maximum", a.Key, s.Key)
		case s.Kind == SettingChoice && len(s.Options) == 0:
			return fmt.Errorf("addons: %s: setting %s is a choice with no options", a.Key, s.Key)
		}
		if _, err := s.Check(s.DefaultText()); err != nil {
			return fmt.Errorf("addons: %s: the default of setting %s is not valid: %w", a.Key, s.Key, err)
		}
		seen[s.Key] = true
	}
	return nil
}

// Registry is the set of add-ons registered at start. It is safe for concurrent use. A registry made
// by NewRegistry is empty; Builtin makes the one the server runs with.
type Registry struct {
	mu    sync.RWMutex
	items map[string]Addon
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry {
	return &Registry{items: map[string]Addon{}}
}

// Register adds a to the registry. It returns an error when a is not valid or its key is taken.
func (r *Registry) Register(a Addon) error {
	if err := a.validate(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, dup := r.items[a.Key]; dup {
		return fmt.Errorf("addons: %s is registered twice", a.Key)
	}
	r.items[a.Key] = a
	return nil
}

// Get returns the add-on with key, and whether it is registered. A nil registry holds none.
func (r *Registry) Get(key string) (Addon, bool) {
	if r == nil {
		return Addon{}, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	a, ok := r.items[key]
	return a, ok
}

// All returns every registered add-on in key order. A nil registry holds none.
func (r *Registry) All() []Addon {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Addon, 0, len(r.items))
	for _, a := range r.items {
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// BindJob gives the job that add-on key declares its Run and its Schedule. A declaration cannot hold them for
// an add-on whose job needs the server's services (the store, the provider key), which this package cannot
// import, so the server binds them once at start, before the scheduler runs and before it serves. It returns
// an error for a key that is not registered, an add-on that declares no job, or a nil run. Binding again
// replaces the earlier binding.
func (r *Registry) BindJob(key string, run func(ctx context.Context) error, schedule ScheduleFunc) error {
	if r == nil {
		return fmt.Errorf("addons: no registry to bind the job of %s in", key)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	a, ok := r.items[key]
	switch {
	case !ok:
		return fmt.Errorf("addons: %s is not registered", key)
	case a.Job == nil:
		return fmt.Errorf("addons: %s declares no job to bind", key)
	case run == nil:
		return fmt.Errorf("addons: the job of %s needs a run", key)
	}
	job := *a.Job // a copy: a caller of All or Get that holds the old Job is not changed under it
	job.Run, job.Schedule = run, schedule
	a.Job = &job
	r.items[key] = a
	return nil
}

// Builtin returns the registry of the add-ons compiled into this build: the AI review (aireview.go). A
// registration that fails is a build fault, so it panics and stops the program at start.
func Builtin() *Registry {
	r := NewRegistry()
	if err := r.Register(AIReview()); err != nil {
		panic(err)
	}
	return r
}
