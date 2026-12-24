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
// No scheduler exists yet. A Job is a declaration: a later item starts the job of an add-on that is
// active (on, and not forced off by CAIRNBOOK_ADDONS=off) and does not start the job of one that is not.
package addons

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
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
)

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
		return raw, nil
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

// Job is the background job of an add-on, declared and not yet scheduled. Run is the hook a later
// item's scheduler calls, only while the add-on is active; nothing calls it in this item.
type Job struct {
	// Name and Description say what the job does, in fixed text shown on the add-on's card.
	Name, Description string
	// Run does one run of the job. It must stop when ctx ends. It may be nil until the item that
	// builds the job.
	Run func(ctx context.Context) error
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
}

// validate returns the first fault in a, or nil.
func (a Addon) validate() error {
	if !ValidKey(a.Key) {
		return fmt.Errorf("addons: key %q is not valid: lower-case letters and digits in hyphen-separated groups, at most %d characters", a.Key, MaxKeyLen)
	}
	if strings.TrimSpace(a.Name) == "" || strings.TrimSpace(a.Description) == "" {
		return fmt.Errorf("addons: %s needs a name and a description", a.Key)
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

// Builtin returns the registry of the add-ons compiled into this build. It is empty today: the first
// add-on, the AI review, is registered here by a later item of M6.8, and a registration that fails
// there is a build fault, so it must panic and stop the program at start.
func Builtin() *Registry {
	r := NewRegistry()
	return r
}
