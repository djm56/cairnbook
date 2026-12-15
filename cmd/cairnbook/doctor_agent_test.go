package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/djm56/cairnbook/internal/core"
)

// agentProject makes a project with a project file, and runs the commands from it. useDir points HOME at a fresh
// directory, so the user's settings file is one the test writes beneath it. It returns the project root.
func agentProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, dir, ".cairnbook.toml", "project = \"acme-api\"\n")
	useDir(t, dir)
	return dir
}

// sharedSettings is the project's settings.json, which Claude Code may commit, beside the local settings file.
func sharedSettings(root string) string {
	return filepath.Join(root, settingsDir, settingsFileName)
}

// userSettings is the user's settings file, under the home directory that useDir made.
func userSettings(t *testing.T) string {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(home, ".claude", settingsFileName)
}

// checkLine is the line the --agent section prints for a check.
func checkLine(c check) string {
	return fmt.Sprintf("%-12s %-5s %s", c.name, c.status, c.detail)
}

// The entries a settings file holds for each cairnbook hook, one per event, with the matcher given.
const (
	sessionStartCompact = `{"hooks":{"SessionStart":[{"matcher":"startup|resume|clear|compact","hooks":[{"type":"command","command":"cairnbook hook session-start"}]}]}}`
	sessionStartOnly    = `{"hooks":{"SessionStart":[{"matcher":"startup","hooks":[{"type":"command","command":"cairnbook hook session-start"}]}]}}`
	preCompactEntry     = `{"hooks":{"PreCompact":[{"hooks":[{"type":"command","command":"cairnbook hook pre-compact"}]}]}}`
	stopEntry           = `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"cairnbook hook stop"}]}]}}`
)

// usageOnDetail and usageOffDetail are what doctor says of the usage setting when it is on, by default or as written, and off.
const (
	usageOnDetail  = `usage = "on" (the default when the key is missing): the usage hooks report each session's token counts to the server`
	usageOffDetail = `usage = "off" in the project file: the usage hooks read no transcript and report nothing`
)

// usageEntries is a settings file with the usage collector under all five of its registrations, as enable writes them.
const usageEntries = `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"cairnbook hook usage"}]}],"SubagentStop":[{"hooks":[{"type":"command","command":"cairnbook hook usage"}]}],"PreCompact":[{"hooks":[{"type":"command","command":"cairnbook hook usage"}]}],"SessionEnd":[{"hooks":[{"type":"command","command":"cairnbook hook usage"}]}],"PreToolUse":[{"matcher":"^mcp__(plugin_cairnbook_)?cairnbook__(step_update|task_close)$","hooks":[{"type":"command","command":"cairnbook hook usage"}]}]}}`

// TestDoctorAgentReportsTheUsageHooks checks the usage collector's lines. Each registration is reported under its own name,
// "usage <event>", with the file it is in and its matcher, and a hook of the same event that is not the collector is
// reported on its own line: a Stop hook is not read as the usage collector's Stop. The collector under PreCompact does not
// carry the pre-compact note, which is about another hook.
func TestDoctorAgentReportsTheUsageHooks(t *testing.T) {
	dir := agentProject(t)
	local := settingsIn(dir)
	writeSettings(t, local, usageEntries)
	writeSettings(t, userSettings(t), stopEntry)

	checks := claudeCodeChecks(dir)
	want := []check{
		{name: "Stop", status: "ok", detail: "installed in " + userSettings(t) + ", no matcher"},
		{name: "usage Stop", status: "ok", detail: "installed in " + local + ", no matcher"},
		{name: "usage SubagentStop", status: "ok", detail: "installed in " + local + ", no matcher"},
		{name: "usage PreCompact", status: "ok", detail: "installed in " + local + ", no matcher"},
		{name: "usage SessionEnd", status: "ok", detail: "installed in " + local + ", no matcher"},
		{name: "usage PreToolUse", status: "ok", detail: "installed in " + local + ", matcher ^mcp__(plugin_cairnbook_)?cairnbook__(step_update|task_close)$"},
	}
	for _, w := range want {
		c := checkNamed(checks, w.name)
		if c == nil || *c != w {
			t.Errorf("%s is %+v, want %+v", w.name, c, w)
		}
	}
	if c := checkNamed(checks, "PreCompact"); c == nil || c.status != "ok" || !strings.HasPrefix(c.detail, "not installed") {
		t.Errorf("PreCompact is %+v, want the pre-compact hook reported as not installed, whatever the usage hook is", c)
	}
	if anyFailed(checks) {
		t.Errorf("a usage hook failed the check: %v", checks)
	}
}

// TestDoctorAgentReportsTheUsageSetting checks the usage line: on by default and as written, off when the project file says
// so, and a warning for a value that is neither, which the collector takes as on. A project with no file has no line.
func TestDoctorAgentReportsTheUsageSetting(t *testing.T) {
	cases := []struct {
		name   string
		file   string
		status string
		detail string
	}{
		{"missing key", "project = \"acme-api\"\n", "ok", usageOnDetail},
		{"on", "project = \"acme-api\"\nusage = \"on\"\n", "ok", usageOnDetail},
		{"off", "project = \"acme-api\"\nusage = \"off\"\n", "ok", usageOffDetail},
		{"another value", "project = \"acme-api\"\nusage = \"maybe\"\n", "warn", `usage = maybe: use "on" or "off"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := agentProject(t)
			writeFile(t, dir, ".cairnbook.toml", tc.file)

			c := checkNamed(claudeCodeChecks(dir), "usage")
			if c == nil || c.status != tc.status {
				t.Fatalf("usage is %+v, want %s", c, tc.status)
			}
			if tc.status == "ok" && c.detail != tc.detail {
				t.Errorf("usage detail is %q, want %q", c.detail, tc.detail)
			}
			if tc.status == "warn" && (!strings.Contains(c.detail, tc.detail) || !strings.HasSuffix(c.detail, `the usage collector takes it as usage = "on"`)) {
				t.Errorf("usage detail is %q, want the bad value, the rule, and that the collector takes it as on", c.detail)
			}
		})
	}
	t.Run("no project file", func(t *testing.T) {
		dir := t.TempDir()
		useDir(t, dir)
		if c := checkNamed(claudeCodeChecks(dir), "usage"); c != nil {
			t.Errorf("usage is %+v with no project file, want no line", c)
		}
	})
}

// TestDoctorAgentPluginCarriesTheUsageHooks checks the plugin route for the usage hooks (D34): with the plugin enabled and
// its hooks file carrying every usage registration, each is ok, naming the hooks file. A plugin whose hooks file has the
// Stop hook but not the usage hook (an older plugin) is a warning for "usage Stop" alone, and says so.
func TestDoctorAgentPluginCarriesTheUsageHooks(t *testing.T) {
	t.Run("the shipped hooks file", func(t *testing.T) {
		dir := agentProject(t)
		writeSettings(t, userSettings(t), pluginEnabled)
		hooks := installPlugin(t, "", shippedPluginHooks(t))

		checks := claudeCodeChecks(dir)
		for _, name := range []string{"usage Stop", "usage SubagentStop", "usage PreCompact", "usage SessionEnd", "usage PreToolUse"} {
			c := checkNamed(checks, name)
			if c == nil || c.status != "ok" || !strings.HasSuffix(c.detail, "its hooks file "+hooks+" carries it") {
				t.Errorf("%s is %+v, want ok, carried by %s", name, c, hooks)
			}
		}
	})
	t.Run("an older plugin", func(t *testing.T) {
		dir := agentProject(t)
		user := userSettings(t)
		writeSettings(t, user, pluginEnabled)
		hooks := installPlugin(t, "", `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"\"${CLAUDE_PLUGIN_ROOT}\"/bin/cairnbook-launch hook stop"}]}]}}`)

		checks := claudeCodeChecks(dir)
		if c := checkNamed(checks, "Stop"); c == nil || c.status != "ok" {
			t.Errorf("Stop is %+v, want ok: the older plugin carries it", c)
		}
		want := "not installed in any settings file read, and the cairnbook plugin enabled in " + user + " does not carry it: " + hooks + " has no Stop hook for the usage collector; update or reinstall the plugin"
		if c := checkNamed(checks, "usage Stop"); c == nil || c.status != "warn" || c.detail != want {
			t.Errorf("usage Stop is %+v, want a warning %q", c, want)
		}
	})
}

// TestDoctorAgentFindsEachLocation checks that each cairnbook hook is reported under its event, with the file it is in and
// its matcher, when the three settings files hold one hook each.
func TestDoctorAgentFindsEachLocation(t *testing.T) {
	dir := agentProject(t)
	local := settingsIn(dir)
	shared := sharedSettings(dir)
	user := userSettings(t)
	writeSettings(t, local, sessionStartCompact)
	writeSettings(t, shared, preCompactEntry)
	writeSettings(t, user, stopEntry)

	want := []check{
		{name: "SessionStart", status: "ok", detail: "installed in " + local + ", matcher startup|resume|clear|compact"},
		{name: "PreCompact", status: "ok", detail: "installed in " + shared + ", no matcher; installed per D15; the Claude Code hooks reference says its output becomes instructions for the compaction summary, which is not confirmed in a live session (#26), so keeping it is an operator decision"},
		{name: "Stop", status: "ok", detail: "installed in " + user + ", no matcher"},
		{name: "UserPromptSubmit", status: "warn", detail: "not installed in any settings file read: run cairnbook enable --agent claude-code"},
		{name: "PreToolUse", status: "warn", detail: "not installed in any settings file read: run cairnbook enable --agent claude-code"},
		{name: "PostToolUse", status: "warn", detail: "not installed in any settings file read: run cairnbook enable --agent claude-code"},
		// The usage collector is five registrations of one command, each its own line, named "usage <event>".
		{name: "usage Stop", status: "warn", detail: "not installed in any settings file read: run cairnbook enable --agent claude-code"},
		{name: "usage SubagentStop", status: "warn", detail: "not installed in any settings file read: run cairnbook enable --agent claude-code"},
		{name: "usage PreCompact", status: "warn", detail: "not installed in any settings file read: run cairnbook enable --agent claude-code"},
		{name: "usage SessionEnd", status: "warn", detail: "not installed in any settings file read: run cairnbook enable --agent claude-code"},
		{name: "usage PreToolUse", status: "warn", detail: "not installed in any settings file read: run cairnbook enable --agent claude-code"},
		{name: "usage", status: "ok", detail: usageOnDetail},
	}
	if got := claudeCodeChecks(dir); !reflect.DeepEqual(got, want) {
		t.Errorf("checks %v, want %v", got, want)
	}
	_, stdout, _ := runCmd(t, "doctor", "--agent", "claude-code")
	for _, c := range want {
		if !strings.Contains(stdout, checkLine(c)+"\n") {
			t.Errorf("output lacks %q:\n%s", checkLine(c), stdout)
		}
	}
}

// TestDoctorAgentNoneInstalled checks that a project with no cairnbook hooks reports SessionStart and Stop as not installed,
// as a warning. PreCompact is an operator decision, so its absence is ok, with the note. No check fails.
func TestDoctorAgentNoneInstalled(t *testing.T) {
	dir := agentProject(t)

	checks := claudeCodeChecks(dir)
	for _, event := range []string{"SessionStart", "PreCompact", "Stop"} {
		var found bool
		for _, c := range checks {
			if c.name == event {
				found = true
				want := "warn"
				if event == "PreCompact" {
					want = "ok"
				}
				if c.status != want || !strings.HasPrefix(c.detail, "not installed") {
					t.Errorf("%s is %s %q, want %s, saying it is not installed", event, c.status, c.detail, want)
				}
			}
		}
		if !found {
			t.Errorf("no line for %s", event)
		}
	}
	if anyFailed(checks) {
		t.Errorf("a missing hook failed the check: %v", checks)
	}
}

// TestDoctorAgentMissingHookIsAWarning checks the exit code for a missing hook: a warning, so with a server that
// answers and the project found, the command exits 0 and prints the warning.
func TestDoctorAgentMissingHookIsAWarning(t *testing.T) {
	_, url := newServer(t, nil)
	dir := agentProject(t)
	writeFile(t, dir, ".cairnbook.toml", "project = \"acme-api\"\nserver = \""+url+"\"\n")

	code, stdout, stderr := runCmd(t, "doctor", "--agent", "claude-code")
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d, stderr %q: want 0 with a missing hook, which is a warning", code, stderr)
	}
	if want := checkLine(check{name: "Stop", status: "warn", detail: "not installed in any settings file read: run cairnbook enable --agent claude-code"}); !strings.Contains(stdout, want+"\n") {
		t.Errorf("output lacks %q:\n%s", want, stdout)
	}
}

// TestDoctorAgentPluginEnabledCarriesMissingHooks checks that a cairnbook hook missing from every settings file is ok, not a
// warning, when the cairnbook plugin is enabled in one of them and its installed hooks file carries the hook (D34, #230):
// enable adds none then. The plugin installed is the shipped hooks file. The line names the settings file and the hooks file.
func TestDoctorAgentPluginEnabledCarriesMissingHooks(t *testing.T) {
	dir := agentProject(t)
	user := userSettings(t)
	writeSettings(t, user, pluginEnabled)
	hooks := installPlugin(t, "", shippedPluginHooks(t))

	checks := claudeCodeChecks(dir)
	for _, event := range []string{"SessionStart", "Stop"} {
		c := checkNamed(checks, event)
		if c == nil {
			t.Fatalf("no line for %s in %v", event, checks)
		}
		wantDetail := "not installed in any settings file read; the cairnbook plugin is enabled in " + user + ", and its hooks file " + hooks + " carries it"
		if c.status != "ok" || c.detail != wantDetail {
			t.Errorf("%s is %s %q, want ok %q", event, c.status, c.detail, wantDetail)
		}
	}
	for _, c := range checks {
		if c.status == "warn" || c.status == "fail" {
			t.Errorf("%s is %s %q, want no warning when the plugin is enabled", c.name, c.status, c.detail)
		}
	}
}

// TestDoctorAgentFlagsAMatcherThatDoesNotNameCompact checks that a SessionStart matcher which does not name compact is
// a warning that says why. It also checks which matchers cover compact.
func TestDoctorAgentFlagsAMatcherThatDoesNotNameCompact(t *testing.T) {
	cases := []struct {
		matcher string
		covers  bool
	}{
		{"", true},
		{"*", true},
		{"startup|resume|clear|compact", true},
		{"startup, compact", true},
		{"compact", true},
		{"startup", false},
		{"startup|resume|clear", false},
		{"compact.*", false},
		{"^compact$", false},
	}
	for _, tc := range cases {
		if got := coversCompact(tc.matcher); got != tc.covers {
			t.Errorf("coversCompact(%q) = %v, want %v", tc.matcher, got, tc.covers)
		}
	}

	dir := agentProject(t)
	local := settingsIn(dir)
	writeSettings(t, local, sessionStartOnly)
	var session check
	for _, c := range claudeCodeChecks(dir) {
		if c.name == "SessionStart" {
			session = c
		}
	}
	if session.status != "warn" || !strings.Contains(session.detail, "matcher startup does not name compact") {
		t.Errorf("SessionStart is %s %q, want a warning that the matcher does not name compact", session.status, session.detail)
	}
	if !strings.Contains(session.detail, local) {
		t.Errorf("the warning does not name the file: %q", session.detail)
	}
}

// TestDoctorAgentWarnsOnANonStringMatcher checks a matcher that is there but is not a string: doctor cannot read it, so
// the line is a warning that says why. A matcher that is null is no matcher, as the settings format reads it.
func TestDoctorAgentWarnsOnANonStringMatcher(t *testing.T) {
	cases := []struct {
		name   string
		entry  string
		status string
	}{
		{"a number", `"matcher":5,`, "warn"},
		{"an object", `"matcher":{"x":1},`, "warn"},
		{"null", `"matcher":null,`, "ok"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := agentProject(t)
			writeSettings(t, settingsIn(dir), `{"hooks":{"SessionStart":[{`+tc.entry+`"hooks":[{"type":"command","command":"cairnbook hook session-start"}]}]}}`)

			session := checkNamed(claudeCodeChecks(dir), "SessionStart")
			if session == nil || session.status != tc.status {
				t.Fatalf("SessionStart is %+v, want %s", session, tc.status)
			}
			if tc.status == "warn" && !strings.Contains(session.detail, "its matcher is not a string") {
				t.Errorf("the warning lacks the reason: %q", session.detail)
			}
		})
	}
}

// settingsSkip returns the settings check that skips, or nil when there is none.
func settingsSkip(checks []check) *check {
	for i := range checks {
		if checks[i].name == "settings" && checks[i].status == "skip" {
			return &checks[i]
		}
	}
	return nil
}

// TestDoctorAgentNamesWhyThereAreNoProjectSettings checks the skip line for the project's settings. A directory with no
// project file says so. CAIRNBOOK_PROJECT with no file says that. A project file that cannot be read gives its reason, and
// does not say there is no project file.
func TestDoctorAgentNamesWhyThereAreNoProjectSettings(t *testing.T) {
	t.Run("no project file", func(t *testing.T) {
		dir := t.TempDir()
		useDir(t, dir)
		want := "no project file, so the project's settings are not read"
		if c := settingsSkip(claudeCodeChecks(dir)); c == nil || c.detail != want {
			t.Errorf("skip is %+v, want %q", c, want)
		}
	})
	t.Run("CAIRNBOOK_PROJECT with no file", func(t *testing.T) {
		dir := t.TempDir()
		useDir(t, dir)
		t.Setenv("CAIRNBOOK_PROJECT", "acme-api")
		want := "CAIRNBOOK_PROJECT names the project, but there is no project file to find its settings from, so the project's settings are not read"
		if c := settingsSkip(claudeCodeChecks(dir)); c == nil || c.detail != want {
			t.Errorf("skip is %+v, want %q", c, want)
		}
	})
	t.Run("a project file that is broken", func(t *testing.T) {
		dir := agentProject(t)
		writeFile(t, dir, ".cairnbook.toml", "project = 5\n")
		c := settingsSkip(claudeCodeChecks(dir))
		if c == nil || strings.Contains(c.detail, "no project file") || !strings.Contains(c.detail, "could not be read") {
			t.Errorf("skip is %+v, want the reason the file could not be read, not no project file", c)
		}
	})
}

// TestJudgeDryRunWarnsOnSilence checks the rule for a dry run that prints nothing. session-start and pre-compact always
// print their block when they work, so silence is a warning, with stderr or without it. stop may print nothing and be
// ok, unless stderr says why.
func TestJudgeDryRunWarnsOnSilence(t *testing.T) {
	cases := []struct {
		arg    string
		errOut []byte
		status string
	}{
		{"session-start", nil, "warn"},
		{"pre-compact", nil, "warn"},
		{"session-start", []byte("cairnbook: no server\n"), "warn"},
		{"stop", nil, "ok"},
		{"stop", []byte("cairnbook: no server\n"), "warn"},
	}
	for _, tc := range cases {
		if c := judgeDryRun(tc.arg, 0, nil, tc.errOut); c.status != tc.status {
			t.Errorf("%s with stderr %q is %s %q, want %s", tc.arg, tc.errOut, c.status, c.detail, tc.status)
		}
	}
}

// TestJudgeDryRunOfTheUsageHook checks the rule for the usage collector's dry run: it prints nothing, so anything on stdout
// is a fault, a non-zero exit is a fault, and the stderr that says no transcript was named is not a warning.
func TestJudgeDryRunOfTheUsageHook(t *testing.T) {
	cases := []struct {
		name   string
		code   int
		out    string
		errOut string
		status string
	}{
		{"silent", 0, "", "", "ok"},
		{"silent with the missing transcript on stderr", 0, "", "cairnbook hook usage: no usage reported: transcript_path: is empty\n", "ok"},
		{"output", 0, "usage reported\n", "", "fail"},
		{"a failing exit", 1, "", "", "fail"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := judgeDryRun("usage", tc.code, []byte(tc.out), []byte(tc.errOut))
			if c.status != tc.status {
				t.Errorf("usage dry run is %s %q, want %s", c.status, c.detail, tc.status)
			}
			if strings.Contains(c.detail, "stderr:") {
				t.Errorf("the detail %q names the stderr of a dry run that names no transcript", c.detail)
			}
		})
	}
}

// TestDoctorAgentReportsAMalformedFile checks that a settings file enable would refuse is reported with its reason, as
// a warning. It is not fatal: the other files are still read, and the command does not fail on it.
func TestDoctorAgentReportsAMalformedFile(t *testing.T) {
	cases := []struct {
		name    string
		content string
		reason  string
	}{
		{"not plain JSON", `{"hooks": `, "is not plain JSON (comments or a syntax error)"},
		{"an empty file", ``, "is not plain JSON (comments or a syntax error)"},
		{"a top level that is an array", `[]`, "is not a JSON object"},
		{"hooks that is an array", `{"hooks": []}`, `has a "hooks" key that is not a JSON object`},
		{"an event that is an object", `{"hooks": {"SessionStart": {}}}`, `has a "hooks" entry for SessionStart that is not a JSON array`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := agentProject(t)
			local := settingsIn(dir)
			writeSettings(t, local, tc.content)
			writeSettings(t, sharedSettings(dir), preCompactEntry)
			writeSettings(t, userSettings(t), stopEntry)

			checks := claudeCodeChecks(dir)
			var malformed, pre, stop *check
			for i := range checks {
				c := &checks[i]
				switch {
				case c.name == "settings":
					malformed = c
				case c.name == "PreCompact":
					pre = c
				case c.name == "Stop":
					stop = c
				}
			}
			if malformed == nil || malformed.status != "warn" || !strings.Contains(malformed.detail, local+" "+tc.reason) {
				t.Errorf("malformed check is %+v, want a warning with %q", malformed, local+" "+tc.reason)
			}
			if pre == nil || pre.status != "ok" {
				t.Errorf("PreCompact in the other file is %+v, want it still read", pre)
			}
			if stop == nil || stop.status != "ok" {
				t.Errorf("Stop in the user's file is %+v, want it still read", stop)
			}
			if anyFailed(checks) {
				t.Errorf("a malformed file failed the check: %v", checks)
			}
		})
	}
}

// assertSettingsWarning fails the test unless checks holds a settings warning whose detail is exactly want.
func assertSettingsWarning(t *testing.T, checks []check, want string) {
	t.Helper()
	for _, c := range checks {
		if c.name == "settings" && c.status == "warn" && c.detail == want {
			return
		}
	}
	t.Errorf("no settings warning %q in %v", want, checks)
}

// checkNamed returns the check with the name, or nil when there is none.
func checkNamed(checks []check, name string) *check {
	for i := range checks {
		if checks[i].name == name {
			return &checks[i]
		}
	}
	return nil
}

// TestDoctorAgentDoesNotReadALinkOrANonRegularFile checks a settings file that is a symbolic link, or a directory. Each is
// a warning with its reason, and the file it names is not read: the link's target holds a Stop hook, which is then not
// found.
func TestDoctorAgentDoesNotReadALinkOrANonRegularFile(t *testing.T) {
	t.Run("a symbolic link", func(t *testing.T) {
		dir := agentProject(t)
		target := writeFile(t, dir, "elsewhere.json", stopEntry)
		path := settingsIn(dir)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, path); err != nil {
			t.Skipf("this system cannot make a symbolic link: %v", err)
		}

		checks := claudeCodeChecks(dir)
		assertSettingsWarning(t, checks, path+" is a symbolic link, which doctor does not follow"+tailRefused)
		if stop := checkNamed(checks, "Stop"); stop == nil || stop.status != "warn" {
			t.Errorf("Stop is %+v, want a warning: the link's target is not read", stop)
		}
	})
	t.Run("a directory", func(t *testing.T) {
		dir := agentProject(t)
		path := settingsIn(dir)
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}

		assertSettingsWarning(t, claudeCodeChecks(dir), path+" is not a regular file"+tailRefused)
	})
}

// TestDoctorAgentFollowsTheUsersSettingsLink checks the user's settings file when it is a link, as a dotfiles repository
// makes it: the link is followed, and the hook in its target is found with no warning. A target that is not a regular file
// is still a warning, and the warning does not say enable refuses the file, since enable never writes the user's file.
func TestDoctorAgentFollowsTheUsersSettingsLink(t *testing.T) {
	t.Run("a link to a file with a Stop hook", func(t *testing.T) {
		dir := agentProject(t)
		target := writeFile(t, dir, "dotfiles-settings.json", stopEntry)
		user := userSettings(t)
		if err := os.MkdirAll(filepath.Dir(user), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, user); err != nil {
			t.Skipf("this system cannot make a symbolic link: %v", err)
		}

		checks := claudeCodeChecks(dir)
		if stop := checkNamed(checks, "Stop"); stop == nil || stop.status != "ok" {
			t.Errorf("Stop is %+v, want it found through the link", stop)
		}
		for _, c := range checks {
			if c.name == "settings" {
				t.Errorf("a link the user owns is warned about: %+v", c)
			}
		}
	})
	t.Run("a link to a directory", func(t *testing.T) {
		dir := agentProject(t)
		target := filepath.Join(dir, "a-directory")
		if err := os.MkdirAll(target, 0o755); err != nil {
			t.Fatal(err)
		}
		user := userSettings(t)
		if err := os.MkdirAll(filepath.Dir(user), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, user); err != nil {
			t.Skipf("this system cannot make a symbolic link: %v", err)
		}

		assertSettingsWarning(t, claudeCodeChecks(dir), user+" is not a regular file")
	})
}

// TestDoctorAgentNamesADanglingUsersSettingsLink checks the user's settings file when it is a link that leads to nothing: doctor
// gives one warning line, which names the dead link and its target, and reads no hook from it.
func TestDoctorAgentNamesADanglingUsersSettingsLink(t *testing.T) {
	dir := agentProject(t)
	user := userSettings(t)
	if err := os.MkdirAll(filepath.Dir(user), 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "no-such-settings.json")
	if err := os.Symlink(target, user); err != nil {
		t.Skipf("this system cannot make a symbolic link: %v", err)
	}

	checks := claudeCodeChecks(dir)
	var warnings []check
	for _, c := range checks {
		if c.name == "settings" {
			warnings = append(warnings, c)
		}
	}
	want := user + " is a symbolic link to " + target + ", which does not exist, so doctor reads no hooks from it"
	if len(warnings) != 1 || warnings[0].status != "warn" || warnings[0].detail != want {
		t.Errorf("settings checks are %+v, want one warning: %q", warnings, want)
	}
	if stop := checkNamed(checks, "Stop"); stop == nil || stop.status != "warn" {
		t.Errorf("Stop is %+v, want a warning that no hook is installed", stop)
	}
}

// TestDoctorAgentDoesNotReadAFileLargerThanTheCap checks the cap. A file of exactly maxSettingsBytes is read, with no
// warning. One byte more is a warning that says doctor does not read it, and enable is not named as refusing it.
func TestDoctorAgentDoesNotReadAFileLargerThanTheCap(t *testing.T) {
	dir := agentProject(t)
	local := settingsIn(dir)

	writeSettings(t, local, `{`+strings.Repeat(" ", maxSettingsBytes-2)+`}`)
	for _, c := range claudeCodeChecks(dir) {
		if c.name == "settings" {
			t.Errorf("a file at the cap is refused: %+v", c)
		}
	}

	writeSettings(t, local, `{`+strings.Repeat(" ", maxSettingsBytes-1)+`}`)
	assertSettingsWarning(t, claudeCodeChecks(dir), local+" is larger than 1048576 bytes, so doctor does not read it")
}

// TestDoctorAgentWithNoProjectReadsTheUsersFile checks a directory with no project file: the project's settings are
// skipped with the reason, the user's file is still read, and nothing fails.
func TestDoctorAgentWithNoProjectReadsTheUsersFile(t *testing.T) {
	dir := t.TempDir()
	useDir(t, dir)
	writeSettings(t, userSettings(t), stopEntry)

	checks := claudeCodeChecks(dir)
	var skipped, stop bool
	for _, c := range checks {
		if c.name == "settings" && c.status == "skip" && strings.Contains(c.detail, "no project file") {
			skipped = true
		}
		if c.name == "Stop" && c.status == "ok" {
			stop = true
		}
	}
	if !skipped || !stop {
		t.Errorf("checks %v: want the project's settings skipped and the user's Stop read", checks)
	}
	if anyFailed(checks) {
		t.Errorf("a missing project failed the hook check: %v", checks)
	}
}

// TestDoctorAgentSectionFollowsTheExistingChecks checks that the section comes after every check doctor ran before, and
// that a failing existing check still sets the exit code.
func TestDoctorAgentSectionFollowsTheExistingChecks(t *testing.T) {
	agentProject(t)

	code, stdout, _ := runCmd(t, "doctor", "--agent", "claude-code")
	header := strings.Index(stdout, "hooks for claude-code\n")
	if header < 0 {
		t.Fatalf("no hooks section:\n%s", stdout)
	}
	if last := strings.LastIndex(stdout[:header], "reach"); last < 0 {
		t.Errorf("the section does not follow the reach check:\n%s", stdout)
	}
	if code != 1 {
		t.Errorf("exit %d, want 1 from the server check, which has no server here", code)
	}
}

// TestDoctorUsageErrors checks the usage errors. Each exits 2, and prints nothing on stdout, since a usage error is
// found before any check runs.
func TestDoctorUsageErrors(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"an unknown agent", []string{"doctor", "--agent", "nope"}, "unknown agent"},
		{"an argument after the flags", []string{"doctor", "--agent", "claude-code", "extra"}, "takes flags only"},
		{"an unknown flag", []string{"doctor", "--nope"}, "run cairnbook doctor --help"},
		{"an agent with no value", []string{"doctor", "--agent"}, "run cairnbook doctor --help"},
		{"an empty agent", []string{"doctor", "--agent", ""}, "needs a name"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			agentProject(t)

			code, stdout, stderr := runCmd(t, tc.args...)
			if code != 2 || stdout != "" || !strings.Contains(stderr, tc.want) {
				t.Errorf("exit %d, stdout %q, stderr %q: want 2, nothing on stdout and %q on stderr", code, stdout, stderr, tc.want)
			}
		})
	}
}

// serverProject is agentProject with a server: the project file names url, so the hooks and the reach check call it.
func serverProject(t *testing.T, url string) string {
	t.Helper()
	dir := agentProject(t)
	writeFile(t, dir, ".cairnbook.toml", "project = \"acme-api\"\nserver = \""+url+"\"\n")
	return dir
}

// TestDoctorDryRunWithAnActiveTask checks the dry run of the three hooks against a server with an active task. Each
// hook exits 0 and prints something; the session-start and pre-compact lines show the first line of the block, and the
// stop hook prints one JSON object with a systemMessage. Each hook makes one read of the active task, and the project's
// tree is left as it was.
func TestDoctorDryRunWithAnActiveTask(t *testing.T) {
	var seen []string
	local, url := newServer(t, &seen)
	dir := serverProject(t, url)
	id := seedTask(t, local, "acme-api")
	seen = nil

	checks := dryRunChecks()
	if len(checks) != len(dryRunHooks()) || len(checks) != 7 {
		t.Fatalf("%d dry runs, want one per command (the usage collector's five registrations run once): %v", len(checks), checks)
	}
	if want := "usage: exit 0, 0 bytes, it reports a session's transcript; the dry run names none, so only the exit and the empty stdout are checked"; checks[6].status != "ok" || checks[6].detail != want {
		t.Errorf("usage dry run is %s %q, want ok %q", checks[6].status, checks[6].detail, want)
	}
	for i, prefix := range []string{"session-start: exit 0, ", "pre-compact: exit 0, ", "stop: exit 0, ", "prompt-submit: exit 0, ", "pre-tool-use: exit 0, 0 bytes, nothing printed"} {
		if checks[i].status != "ok" || !strings.HasPrefix(checks[i].detail, prefix) {
			t.Errorf("dry run %d is %s %q, want ok and the prefix %q", i, checks[i].status, checks[i].detail, prefix)
		}
	}
	firstLine := "first line: Cairnbook task: \"Wire the export\" (" + id + ", active) in acme-api."
	for i := 0; i < 2; i++ {
		if !strings.Contains(checks[i].detail, firstLine) {
			t.Errorf("dry run %d lacks the first line of the block:\n%q", i, checks[i].detail)
		}
	}
	if !strings.Contains(checks[2].detail, "valid JSON with systemMessage") {
		t.Errorf("stop lacks the JSON check: %q", checks[2].detail)
	}
	// pre-tool-use makes no call at the default track, nudge: it reads only the project file (#299).
	if len(seen) != 4 {
		t.Errorf("the hooks made %d calls, want one read each from all but pre-tool-use: %q", len(seen), seen)
	}
	for _, p := range seen {
		if !strings.HasPrefix(p, "/v1/agent/task_current") {
			t.Errorf("a hook made a call other than a read: %q", p)
		}
	}
	if got := listDir(t, dir); !slices.Equal(got, []string{".cairnbook.toml"}) {
		t.Errorf("the project holds %v after the dry run, want the project file alone", got)
	}

	_, stdout, _ := runCmd(t, "doctor", "--agent", "claude-code")
	for _, c := range checks {
		if !strings.Contains(stdout, checkLine(c)+"\n") {
			t.Errorf("output lacks the dry run line %q:\n%s", checkLine(c), stdout)
		}
	}
}

// TestDoctorDryRunWithNoActiveTask checks the dry run against a server with no active task: session-start and
// pre-compact print the one line for that, and stop prints nothing, which is ok.
func TestDoctorDryRunWithNoActiveTask(t *testing.T) {
	_, url := newServer(t, nil)
	serverProject(t, url)

	checks := dryRunChecks()
	if len(checks) != len(dryRunHooks()) {
		t.Fatalf("%d dry runs, want one per command: %v", len(checks), checks)
	}
	for i := 0; i < 2; i++ {
		if checks[i].status != "ok" || !strings.Contains(checks[i].detail, "first line: Cairnbook: no task is active in acme-api.") {
			t.Errorf("dry run %d is %s %q, want ok and the no-task line", i, checks[i].status, checks[i].detail)
		}
	}
	if checks[2].status != "ok" || !strings.Contains(checks[2].detail, "0 bytes, nothing printed") {
		t.Errorf("stop is %s %q, want ok and nothing printed", checks[2].status, checks[2].detail)
	}
}

// projectNames lists the names of the projects the server holds, as an operator reads the list. It is the server's own
// answer, so a test sees a row the hooks created.
func projectNames(t *testing.T, local *core.Local) []string {
	t.Helper()
	ctx := core.WithCaller(context.Background(), core.Caller{Role: core.RoleOperator})
	list, err := local.ProjectList(ctx, core.ProjectListRequest{})
	if err != nil {
		t.Fatalf("project list: %v", err)
	}
	names := []string{}
	for _, p := range list.Projects {
		names = append(names, p.Name)
	}
	return names
}

// TestDoctorDryRunCreatesTheProjectRow pins what the dry run does on the server. The server has never seen acme-api, so
// the first read of it creates the project's row, as the hooks do. The project list is read before and after.
func TestDoctorDryRunCreatesTheProjectRow(t *testing.T) {
	local, url := newServer(t, nil)
	serverProject(t, url)
	if before := projectNames(t, local); len(before) != 0 {
		t.Fatalf("the server lists %v before the dry run, want none", before)
	}

	dryRunChecks()

	if after := projectNames(t, local); !slices.Equal(after, []string{"acme-api"}) {
		t.Errorf("the server lists %v after the dry run, want the row the hooks create", after)
	}
}

// TestDoctorHelpSaysWhatTheDryRunWrites checks that the help says the dry run's first read can create the project's row,
// and that the command without --agent changes nothing.
func TestDoctorHelpSaysWhatTheDryRunWrites(t *testing.T) {
	_, stdout, _ := runCmd(t, "doctor", "--help")
	for _, want := range []string{"Without --agent it changes nothing.", "creates the project's row, as the hooks do."} {
		if !strings.Contains(stdout, want) {
			t.Errorf("help lacks %q:\n%s", want, stdout)
		}
	}
}

// TestDoctorDryRunWithNoServer checks the dry run with no server configured: each hook prints nothing and says why on
// stderr, so each is a warning, not a failure.
func TestDoctorDryRunWithNoServer(t *testing.T) {
	agentProject(t)

	checks := dryRunChecks()
	for i, c := range checks {
		if strings.HasPrefix(c.detail, "pre-tool-use:") {
			// At the default track, nudge, pre-tool-use returns before any call, so it has no server to miss.
			if c.status != "ok" || !strings.Contains(c.detail, "nothing printed") {
				t.Errorf("dry run %d is %s %q, want ok with nothing printed", i, c.status, c.detail)
			}
			continue
		}
		if strings.HasPrefix(c.detail, "usage:") {
			// The dry run names no transcript, so the collector stops before any call; only its exit and empty stdout are checked.
			if c.status != "ok" || !strings.Contains(c.detail, "only the exit and the empty stdout are checked") {
				t.Errorf("dry run %d is %s %q, want ok with only the exit and stdout checked", i, c.status, c.detail)
			}
			continue
		}
		if strings.HasPrefix(c.detail, "post-close:") {
			// The dry run gives post-close no task to read, so it stops before any call; only its exit is checked.
			if c.status != "ok" || !strings.Contains(c.detail, "only the exit is checked") {
				t.Errorf("dry run %d is %s %q, want ok with only the exit checked", i, c.status, c.detail)
			}
			continue
		}
		if c.status != "warn" || !strings.Contains(c.detail, "nothing printed") || !strings.Contains(c.detail, "stderr: ") {
			t.Errorf("dry run %d is %s %q, want a warning that says why on stderr", i, c.status, c.detail)
		}
		if anyFailed([]check{c}) {
			t.Errorf("dry run %d failed with no server: %q", i, c.detail)
		}
	}
}

// TestMatcherWithControlCharactersIsOneLine checks a matcher from a settings file, which a cloned repository may supply.
// A line feed in it would forge a line, and an escape sequence would move the terminal. The JSON escapes below decode to
// a line feed and an escape character. Doctor and enable each print one line per entry, with no escape character.
func TestMatcherWithControlCharactersIsOneLine(t *testing.T) {
	const hostile = `"matcher":"startup\nStop ok forged\u001b[2J"`
	const sessionStart = `{"hooks":{"SessionStart":[{` + hostile + `,"hooks":[{"type":"command","command":"cairnbook hook session-start"}]}]}}`
	assertOneLine := func(t *testing.T, stdout string) {
		t.Helper()
		if strings.Contains(stdout, "\x1b") {
			t.Errorf("output holds an escape character:\n%q", stdout)
		}
		if n := countLines(stdout, "SessionStart"); n != 1 {
			t.Errorf("%d SessionStart lines, want one:\n%s", n, stdout)
		}
		if n := countLines(stdout, "Stop"); n != 1 {
			t.Errorf("%d Stop lines, want one: a matcher forged a line:\n%s", n, stdout)
		}
		if !strings.Contains(stdout, "startup Stop ok forged") {
			t.Errorf("the matcher is not shown as one line:\n%s", stdout)
		}
	}

	t.Run("doctor", func(t *testing.T) {
		_, url := newServer(t, nil)
		dir := serverProject(t, url)
		writeSettings(t, settingsIn(dir), sessionStart)
		_, stdout, _ := runCmd(t, "doctor", "--agent", "claude-code")
		assertOneLine(t, stdout)
	})
	t.Run("enable", func(t *testing.T) {
		dir := enableProject(t)
		writeSettings(t, settingsIn(dir), sessionStart)
		code, stdout, stderr := runCmd(t, "enable", "--agent", "claude-code")
		if code != 0 || stderr != "" {
			t.Fatalf("exit %d, stderr %q", code, stderr)
		}
		assertOneLine(t, stdout)
	})
}

// countLines returns how many lines of s start with prefix.
func countLines(s, prefix string) int {
	n := 0
	for _, line := range strings.Split(s, "\n") {
		if strings.HasPrefix(line, prefix) {
			n++
		}
	}
	return n
}

// TestStopOutputOK checks the JSON rule for the stop hook: one object with a systemMessage that is text. Anything else
// is refused, including JSON that is valid but has no such message.
func TestStopOutputOK(t *testing.T) {
	cases := []struct {
		out  string
		want bool
	}{
		{`{"systemMessage":"Cairnbook warning: a step has no summary."}`, true},
		{"{\"systemMessage\":\"x\"}\n", true},
		{`{"systemMessage":""}`, false},
		{`{"systemMessage":5}`, false},
		{`{}`, false},
		{`null`, false},
		{`[]`, false},
		{`"systemMessage"`, false},
		{`{"systemMessage":"x"} trailing`, false},
		{`not json`, false},
	}
	for _, tc := range cases {
		if got := stopOutputOK([]byte(tc.out)); got != tc.want {
			t.Errorf("stopOutputOK(%q) = %v, want %v", tc.out, got, tc.want)
		}
	}
}

// TestDoctorHelp checks that the help prints the usage and the flags on stdout, and exits 0.
func TestDoctorHelp(t *testing.T) {
	for _, flag := range []string{"--help", "-h"} {
		code, stdout, stderr := runCmd(t, "doctor", flag)
		if code != 0 || stderr != "" || !strings.Contains(stdout, "Usage: cairnbook doctor [--agent claude-code|opencode|pi]") || !strings.Contains(stdout, "-agent string") {
			t.Errorf("doctor %s: exit %d, stdout %q, stderr %q", flag, code, stdout, stderr)
		}
	}
}

// hooksSettings is the text of a settings file that holds the three cairnbook hooks, as enable writes them.
func hooksSettings(t *testing.T) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"hooks": freshHooks()})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// duplicateDetail is the detail of the plugin warning when the plugin is enabled in plugin and the hooks are in hooks.
func duplicateDetail(plugin, hooks string) string {
	return "the cairnbook plugin is enabled in " + plugin + ", which carries the cairnbook hooks, but cairnbook hooks are also in " + hooks + ", so each hook runs twice: remove the cairnbook hook entries from " + hooks
}

// TestDoctorAgentWarnsOnDuplicateHooksWithThePluginEnabled checks that cairnbook hooks in a project settings file, with the
// cairnbook plugin enabled in one of the settings files, give a warning that names the file holding the hooks and says to remove
// them (D34). It runs for each place the plugin and the hooks can be in, the same file included. The hook lines stay ok.
func TestDoctorAgentWarnsOnDuplicateHooksWithThePluginEnabled(t *testing.T) {
	cases := []struct {
		name   string
		plugin func(t *testing.T, dir string) string
		hooks  func(dir string) string
	}{
		{"plugin in the user's file, hooks in the local file", func(t *testing.T, _ string) string { return userSettings(t) }, settingsIn},
		{"plugin in the shared file, hooks in the local file", func(_ *testing.T, dir string) string { return sharedSettings(dir) }, settingsIn},
		{"plugin in the local file, hooks in the shared file", func(_ *testing.T, dir string) string { return settingsIn(dir) }, sharedSettings},
		{"plugin and hooks in the local file", func(_ *testing.T, dir string) string { return settingsIn(dir) }, settingsIn},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := agentProject(t)
			plugin := c.plugin(t, dir)
			hooks := c.hooks(dir)
			writeSettings(t, plugin, pluginEnabled)
			if hooks == plugin {
				writeSettings(t, hooks, `{"enabledPlugins": {"cairnbook@cairnbook": true}, "hooks": `+hooksJSON(t)+`}`)
			} else {
				writeSettings(t, hooks, hooksSettings(t))
			}

			checks := claudeCodeChecks(dir)
			dup := checkNamed(checks, "plugin")
			if dup == nil || dup.status != "warn" || dup.detail != duplicateDetail(plugin, hooks) {
				t.Fatalf("plugin check is %v, want a warn naming %s as the file holding the hooks", dup, hooks)
			}
			for _, event := range []string{"SessionStart", "PreCompact", "Stop"} {
				if hc := checkNamed(checks, event); hc == nil || hc.status != "ok" {
					t.Errorf("%s is %v, want the hook line ok", event, hc)
				}
			}
		})
	}
}

// TestDoctorAgentNamesTheUserFileWithDuplicateHooks checks that cairnbook hooks in the user's settings file, ~/.claude/settings.json,
// give the duplicate warning while the plugin is enabled, and that the warning names that file (D34). It runs with the plugin
// in a project file, and with the plugin and the hooks both in the user's file.
func TestDoctorAgentNamesTheUserFileWithDuplicateHooks(t *testing.T) {
	t.Run("plugin in the local file, hooks in the user's file", func(t *testing.T) {
		dir := agentProject(t)
		plugin := settingsIn(dir)
		writeSettings(t, plugin, pluginEnabled)
		user := userSettings(t)
		writeSettings(t, user, hooksSettings(t))

		checks := claudeCodeChecks(dir)
		dup := checkNamed(checks, "plugin")
		if dup == nil || dup.status != "warn" || dup.detail != duplicateDetail(plugin, user) {
			t.Fatalf("plugin check is %v, want a warn naming %s as the file holding the hooks", dup, user)
		}
		for _, event := range []string{"SessionStart", "PreCompact", "Stop"} {
			if hc := checkNamed(checks, event); hc == nil || hc.status != "ok" {
				t.Errorf("%s is %v, want the hook line ok", event, hc)
			}
		}
	})

	t.Run("plugin and hooks in the user's file", func(t *testing.T) {
		dir := agentProject(t)
		user := userSettings(t)
		writeSettings(t, user, `{"enabledPlugins": {"cairnbook@cairnbook": true}, "hooks": `+hooksJSON(t)+`}`)

		checks := claudeCodeChecks(dir)
		dup := checkNamed(checks, "plugin")
		if dup == nil || dup.status != "warn" || dup.detail != duplicateDetail(user, user) {
			t.Fatalf("plugin check is %v, want a warn naming %s as the file holding the hooks", dup, user)
		}
	})
}

// hooksJSON is the value of the hooks key that enable writes, as JSON text.
func hooksJSON(t *testing.T) string {
	t.Helper()
	raw, err := json.Marshal(freshHooks())
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// TestDoctorAgentPluginInAProjectFile checks the plugin enabled in a project file, with no hooks written anywhere: no
// duplicate warning, each missing hook is ok and names that file, and the PreCompact line keeps its D15 note (D34).
func TestDoctorAgentPluginInAProjectFile(t *testing.T) {
	dir := agentProject(t)
	shared := sharedSettings(dir)
	writeSettings(t, shared, pluginEnabled)
	hooks := installPlugin(t, "", shippedPluginHooks(t))

	checks := claudeCodeChecks(dir)
	if dup := checkNamed(checks, "plugin"); dup != nil {
		t.Errorf("a duplicate warning with no hooks written: %v", dup)
	}
	wantStop := "not installed in any settings file read; the cairnbook plugin is enabled in " + shared + ", and its hooks file " + hooks + " carries it"
	for _, event := range []string{"SessionStart", "Stop"} {
		if c := checkNamed(checks, event); c == nil || c.status != "ok" || c.detail != wantStop {
			t.Errorf("%s is %v, want ok naming %s", event, c, shared)
		}
	}
	wantPreCompact := "not installed in any settings file read; installed per D15; the Claude Code hooks reference says its output becomes instructions for the compaction summary, which is not confirmed in a live session (#26), so keeping it is an operator decision"
	if c := checkNamed(checks, "PreCompact"); c == nil || c.status != "ok" || c.detail != wantPreCompact {
		t.Errorf("PreCompact is %v, want ok with the D15 note %q", c, wantPreCompact)
	}
}

// TestDoctorAgentWarnsOfThePluginUnderItsOldName checks that a user settings file which enables the plugin as cairn,
// its name before the rename, is a plugin warning that names that file and says to uninstall the plugin, then install
// cairnbook@cairnbook. The expected text is written out here, not read from legacyPluginNote, so a wrong note fails.
func TestDoctorAgentWarnsOfThePluginUnderItsOldName(t *testing.T) {
	dir := agentProject(t)
	user := userSettings(t)
	writeSettings(t, user, `{"enabledPlugins": {"cairn@cairn-memory": true}}`)

	want := "the plugin is enabled under its old name cairn in " + user + "; its hooks run the old binary name: uninstall it, then install cairnbook@cairnbook (see the wiki's Upgrade page)"
	c := checkNamed(claudeCodeChecks(dir), "plugin")
	if c == nil || c.status != "warn" || c.detail != want {
		t.Errorf("plugin check is %+v, want warn %q", c, want)
	}
}
