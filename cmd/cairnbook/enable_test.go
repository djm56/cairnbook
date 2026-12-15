package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// enableClock is the UTC time every backup in these tests is named for.
var enableClock = time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)

// backupName is the name of the backup that a run at enableClock makes of a settings file. It lives in the cache
// directory, not the project (backupIn).
const backupName = "settings.local.json.20261105T120000Z"

// backupIn is the backup a run at enableClock makes of the settings file of the project called name. It is under the
// user's cache directory, which useDir points at a fresh directory.
func backupIn(t *testing.T, name string) string {
	t.Helper()
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(cache, "cairnbook", "backups", name, backupName)
}

// existingSettings is a settings file with keys and hooks that enable does not add to, and a cairnbook hook with a
// different command, which enable must keep. The number and the characters an encoder would escape by default are
// there, so a rewrite that changed a value would show.
const existingSettings = `{
  "permissions": {"allow": ["Bash(ls:*)"]},
  "env": {"NOTE": "a < b && c > d"},
  "count": 12345678901234567890,
  "hooks": {
    "PostToolUse": [{"matcher": "Edit|Write", "hooks": [{"type": "command", "command": "/usr/bin/lint.sh"}]}],
    "Stop": [
      {"hooks": [{"type": "command", "command": "notify-send done"}]},
      {"hooks": [{"type": "command", "command": "cairnbook hook stop --verbose"}]}
    ]
  }
}
`

// allAdded and allPresent are the outcomes of a run that added every hook, and of one that found them all.
// The usage collector's registrations are keyed "usage <event>", as outcomes names them, since each event holds another hook too.
var (
	allAdded = map[string]string{
		"SessionStart": "added", "PreCompact": "added", "Stop": "added", "UserPromptSubmit": "added", "PreToolUse": "added", "PostToolUse": "added",
		"usage Stop": "added", "usage SubagentStop": "added", "usage PreCompact": "added", "usage SessionEnd": "added", "usage PreToolUse": "added",
	}
	allPresent = map[string]string{
		"SessionStart": "already present", "PreCompact": "already present", "Stop": "already present", "UserPromptSubmit": "already present", "PreToolUse": "already present", "PostToolUse": "already present",
		"usage Stop": "already present", "usage SubagentStop": "already present", "usage PreCompact": "already present", "usage SessionEnd": "already present", "usage PreToolUse": "already present",
	}
)

// enableProject makes a project with a project file, runs the commands from it, and fixes the backup clock. It
// returns the project root. Every path a test writes is under it, and useDir points HOME at a fresh directory, so
// no settings file of the machine is reachable. cairnbookOnPath makes the command findable, so a success prints nothing
// on stderr.
func enableProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, dir, ".cairnbook.toml", "project = \"acme-api\"\n")
	useDir(t, dir)
	setEnableClock(t)
	cairnbookOnPath(t)
	return dir
}

// cairnbookOnPath makes a file named cairnbook in a fresh directory, and makes that directory the whole PATH for the test, so
// enable finds the command.
func cairnbookOnPath(t *testing.T) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "cairnbook"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
}

// setEnableClock fixes the clock a backup's name is read from, until the test ends.
func setEnableClock(t *testing.T) {
	t.Helper()
	prev := enableNow
	enableNow = func() time.Time { return enableClock }
	t.Cleanup(func() { enableNow = prev })
}

// settingsIn is the settings file enable writes for the project at root.
func settingsIn(root string) string {
	return filepath.Join(root, ".claude", settingsName)
}

// writeSettings writes content as the settings file at path, making its directory first.
func writeSettings(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Dir(path), filepath.Base(path), content)
}

// listDir returns the names in dir, sorted. A directory that does not exist has none.
func listDir(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	slices.Sort(names)
	return names
}

// entryJSON is the entry enable writes for one command, as decodeJSON reads it back.
func entryJSON(matcher, cmdline string) map[string]any {
	entry := map[string]any{"hooks": []any{map[string]any{"type": "command", "command": cmdline}}}
	if matcher != "" {
		entry["matcher"] = matcher
	}
	return entry
}

// usageEntryJSON is the entry enable writes for the usage collector: entryJSON with the usage hook's timeout, which
// decodeJSON reads back as the number's text.
func usageEntryJSON(matcher string) map[string]any {
	entry := entryJSON(matcher, "cairnbook hook usage")
	entry["hooks"].([]any)[0].(map[string]any)["timeout"] = json.Number("5")
	return entry
}

// freshHooks is the hooks object enable writes into a file that had none. The usage collector carries a timeout under
// every event but SessionEnd.
func freshHooks() map[string]any {
	return map[string]any{
		"SessionStart":     []any{entryJSON("startup|resume|clear|compact", "cairnbook hook session-start")},
		"PreCompact":       []any{entryJSON("", "cairnbook hook pre-compact"), usageEntryJSON("")},
		"Stop":             []any{entryJSON("", "cairnbook hook stop"), usageEntryJSON("")},
		"SubagentStop":     []any{usageEntryJSON("")},
		"SessionEnd":       []any{entryJSON("", "cairnbook hook usage")},
		"UserPromptSubmit": []any{entryJSON("", "cairnbook hook prompt-submit")},
		"PreToolUse":       []any{entryJSON("Write|Edit|MultiEdit|NotebookEdit", "cairnbook hook pre-tool-use"), usageEntryJSON(usageToolMatcher)},
		"PostToolUse":      []any{entryJSON(closeToolMatcher, "cairnbook hook post-close")},
	}
}

// decodeJSON decodes a JSON object with its numbers kept as their text, so a value is compared as it is written.
func decodeJSON(t *testing.T, data []byte) map[string]any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v map[string]any
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("decode %q: %v", data, err)
	}
	return v
}

// outcomes reads the hook lines of enable's output: for each hook, what happened to it. A hook is keyed by its event, and
// the usage collector, which shares its events with other hooks, by "usage <event>" (checkName).
func outcomes(stdout string) map[string]string {
	out := map[string]string{}
	for _, h := range claudeHooks {
		for _, line := range strings.Split(stdout, "\n") {
			if strings.HasPrefix(line, h.checkName()+" ") && strings.HasSuffix(line, h.cmdline) {
				out[h.checkName()] = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(line, h.checkName()), h.cmdline))
			}
		}
	}
	return out
}

// TestEnableWritesTheHooksIntoAFreshProject checks that a project with no settings file gets the three hooks in
// the documented shape. The file is created, with no backup, since there was nothing to copy.
func TestEnableWritesTheHooksIntoAFreshProject(t *testing.T) {
	dir := enableProject(t)

	code, stdout, stderr := runCmd(t, "enable", "--agent", "claude-code")
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d, stderr %q: want 0 and nothing on stderr", code, stderr)
	}
	path := settingsIn(dir)
	if got := decodeJSON(t, readBytes(t, path)); !reflect.DeepEqual(got, map[string]any{"hooks": freshHooks()}) {
		t.Errorf("settings file holds %v, want only the three hooks", got)
	}
	if got := outcomes(stdout); !reflect.DeepEqual(got, allAdded) {
		t.Errorf("outcomes %v, want every hook added", got)
	}
	if !strings.Contains(stdout, "wrote "+path+"\n") {
		t.Errorf("stdout does not name the file written:\n%s", stdout)
	}
	if got := listDir(t, filepath.Join(dir, ".claude")); !slices.Equal(got, []string{settingsName}) {
		t.Errorf(".claude holds %v, want the settings file and nothing else", got)
	}
}

// TestEnableGivesANewFileTheUmaskAppliedMode checks that a file enable creates has the mode 0644 before the umask, as
// cairnbook init makes its file. The expected mode is read from a probe made at 0644 beside the test's directory, so the
// check holds under whatever umask the test runs with.
func TestEnableGivesANewFileTheUmaskAppliedMode(t *testing.T) {
	dir := enableProject(t)
	probe := filepath.Join(t.TempDir(), "probe")
	f, err := os.OpenFile(probe, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	want, err := os.Stat(probe)
	if err != nil {
		t.Fatal(err)
	}

	if code, _, stderr := runCmd(t, "enable", "--agent", "claude-code"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	info, err := os.Stat(settingsIn(dir))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != want.Mode().Perm() {
		t.Errorf("new file has mode %o, want %o (0644 before the umask)", info.Mode().Perm(), want.Mode().Perm())
	}
}

// TestEnableKeepsEveryOtherKeyAndEntry checks a file with keys and hooks that enable does not add to: each is kept
// with its value, the cairnbook hook with another command stays, and the original is copied to a backup first.
func TestEnableKeepsEveryOtherKeyAndEntry(t *testing.T) {
	dir := enableProject(t)
	path := settingsIn(dir)
	writeSettings(t, path, existingSettings)
	before := decodeJSON(t, []byte(existingSettings))
	beforeHooks := before["hooks"].(map[string]any)

	code, stdout, stderr := runCmd(t, "enable", "--agent", "claude-code")
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d, stderr %q: want 0 and nothing on stderr", code, stderr)
	}
	after := decodeJSON(t, readBytes(t, path))
	for _, key := range []string{"permissions", "env", "count"} {
		if !reflect.DeepEqual(after[key], before[key]) {
			t.Errorf("%s is %v, was %v", key, after[key], before[key])
		}
	}
	if !strings.Contains(string(readBytes(t, path)), `"a < b && c > d"`) {
		t.Errorf("a character of a kept value was escaped:\n%s", readBytes(t, path))
	}
	hooks := after["hooks"].(map[string]any)
	wantPost := append(slices.Clone(beforeHooks["PostToolUse"].([]any)), entryJSON(closeToolMatcher, "cairnbook hook post-close"))
	if !reflect.DeepEqual(hooks["PostToolUse"], wantPost) {
		t.Errorf("PostToolUse is %v, want the entry it had and then the cairnbook hook", hooks["PostToolUse"])
	}
	wantStop := append(slices.Clone(beforeHooks["Stop"].([]any)), entryJSON("", "cairnbook hook stop"), usageEntryJSON(""))
	if !reflect.DeepEqual(hooks["Stop"], wantStop) {
		t.Errorf("Stop is %v, want the two entries it had and then the cairnbook hooks, the usage collector last", hooks["Stop"])
	}
	fresh := freshHooks()
	if !reflect.DeepEqual(hooks["SessionStart"], fresh["SessionStart"]) || !reflect.DeepEqual(hooks["PreCompact"], fresh["PreCompact"]) {
		t.Errorf("SessionStart and PreCompact are %v and %v, want the cairnbook hooks", hooks["SessionStart"], hooks["PreCompact"])
	}
	if got := outcomes(stdout); !reflect.DeepEqual(got, allAdded) {
		t.Errorf("outcomes %v, want every hook added (the existing Stop hook is another command)", got)
	}
	backup := backupIn(t, "acme-api")
	if !bytes.Equal(readBytes(t, backup), []byte(existingSettings)) {
		t.Errorf("the backup is not the original file:\n%s", readBytes(t, backup))
	}
	if !strings.Contains(stdout, "backup "+backup+"\n") {
		t.Errorf("stdout does not name the backup:\n%s", stdout)
	}
}

// TestEnableLeavesAnIdenticalEntryAlone checks a file that already registers every hook. It is not written:
// the bytes stay as they were, nothing is backed up, and each hook is reported present. The file is compact on
// purpose, so a rewrite would change its bytes.
func TestEnableLeavesAnIdenticalEntryAlone(t *testing.T) {
	dir := enableProject(t)
	path := settingsIn(dir)
	existing := `{"hooks":{"SessionStart":[{"matcher":"startup|resume|clear|compact","hooks":[{"type":"command","command":"cairnbook hook session-start"}]}],"PreCompact":[{"hooks":[{"type":"command","command":"cairnbook hook pre-compact"}]},{"hooks":[{"type":"command","command":"cairnbook hook usage"}]}],"Stop":[{"hooks":[{"type":"command","command":"cairnbook hook stop"}]},{"hooks":[{"type":"command","command":"cairnbook hook usage"}]}],"SubagentStop":[{"hooks":[{"type":"command","command":"cairnbook hook usage"}]}],"SessionEnd":[{"hooks":[{"type":"command","command":"cairnbook hook usage"}]}],"UserPromptSubmit":[{"hooks":[{"type":"command","command":"cairnbook hook prompt-submit"}]}],"PreToolUse":[{"matcher":"Write|Edit|MultiEdit|NotebookEdit","hooks":[{"type":"command","command":"cairnbook hook pre-tool-use"}]},{"matcher":"^mcp__(plugin_cairnbook_)?cairnbook__(step_update|task_close)$","hooks":[{"type":"command","command":"cairnbook hook usage"}]}],"PostToolUse":[{"matcher":"mcp__(plugin_cairnbook_)?cairnbook__task_close","hooks":[{"type":"command","command":"cairnbook hook post-close"}]}]}}`
	writeSettings(t, path, existing)

	code, stdout, stderr := runCmd(t, "enable", "--agent", "claude-code")
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d, stderr %q: want 0 and nothing on stderr", code, stderr)
	}
	if string(readBytes(t, path)) != existing {
		t.Errorf("the file changed:\n%s", readBytes(t, path))
	}
	if got := outcomes(stdout); !reflect.DeepEqual(got, allPresent) {
		t.Errorf("outcomes %v, want every hook already present", got)
	}
	if !strings.Contains(stdout, "unchanged: "+path) {
		t.Errorf("stdout does not say the file is unchanged:\n%s", stdout)
	}
	if got := listDir(t, filepath.Join(dir, ".claude")); !slices.Equal(got, []string{settingsName}) {
		t.Errorf(".claude holds %v, want no backup", got)
	}
}

// TestEnableAddsOnlyTheUsageHooksToAnOlderInstall checks the upgrade: a file that holds the six hooks enable wrote before
// the usage collector gets the five usage registrations and nothing else changes. The old entries keep their place, the
// usage entry follows each as a second entry under its event, and SubagentStop and SessionEnd are new events. A second
// run then finds everything present and writes nothing.
func TestEnableAddsOnlyTheUsageHooksToAnOlderInstall(t *testing.T) {
	dir := enableProject(t)
	path := settingsIn(dir)
	writeSettings(t, path, `{"hooks":{"SessionStart":[{"matcher":"startup|resume|clear|compact","hooks":[{"type":"command","command":"cairnbook hook session-start"}]}],"PreCompact":[{"hooks":[{"type":"command","command":"cairnbook hook pre-compact"}]}],"Stop":[{"hooks":[{"type":"command","command":"cairnbook hook stop"}]}],"UserPromptSubmit":[{"hooks":[{"type":"command","command":"cairnbook hook prompt-submit"}]}],"PreToolUse":[{"matcher":"Write|Edit|MultiEdit|NotebookEdit","hooks":[{"type":"command","command":"cairnbook hook pre-tool-use"}]}],"PostToolUse":[{"matcher":"mcp__(plugin_cairnbook_)?cairnbook__task_close","hooks":[{"type":"command","command":"cairnbook hook post-close"}]}]}}`)

	code, stdout, stderr := runCmd(t, "enable", "--agent", "claude-code")
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d, stderr %q: want 0 and nothing on stderr", code, stderr)
	}
	want := map[string]string{}
	for name, state := range allPresent {
		want[name] = state
		if strings.HasPrefix(name, "usage ") {
			want[name] = "added"
		}
	}
	if got := outcomes(stdout); !reflect.DeepEqual(got, want) {
		t.Errorf("outcomes %v, want only the usage hooks added", got)
	}
	if got := decodeJSON(t, readBytes(t, path)); !reflect.DeepEqual(got, map[string]any{"hooks": freshHooks()}) {
		t.Errorf("settings file holds %v, want the six old hooks in place and the usage hooks beside them", got)
	}

	code, stdout, stderr = runCmd(t, "enable", "--agent", "claude-code")
	if code != 0 || stderr != "" || !strings.Contains(stdout, "unchanged: "+path) {
		t.Errorf("second run: exit %d, stderr %q, stdout %q: want unchanged", code, stderr, stdout)
	}
	if got := outcomes(stdout); !reflect.DeepEqual(got, allPresent) {
		t.Errorf("second run outcomes %v, want every hook already present", got)
	}
}

// TestEnableMatchesTheCommandNotTheMatcher checks the rule for an existing entry: a cairnbook command under its event
// counts as present whatever its matcher, and the entry is left as it is. A SessionStart entry without the compact
// matcher is therefore not widened here, and the line names its matcher so the operator can see it.
func TestEnableMatchesTheCommandNotTheMatcher(t *testing.T) {
	dir := enableProject(t)
	path := settingsIn(dir)
	writeSettings(t, path, `{"hooks":{"SessionStart":[{"matcher":"startup","hooks":[{"type":"command","command":"cairnbook hook session-start"}]}]}}`)

	code, stdout, stderr := runCmd(t, "enable", "--agent", "claude-code")
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d, stderr %q: want 0 and nothing on stderr", code, stderr)
	}
	if got := outcomes(stdout)["SessionStart"]; got != "already present, matcher is startup, not startup|resume|clear|compact" {
		t.Errorf("SessionStart is %q, want the matcher named", got)
	}
	got := decodeJSON(t, readBytes(t, path))["hooks"].(map[string]any)["SessionStart"]
	want := []any{entryJSON("startup", "cairnbook hook session-start")}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("SessionStart is %v, want the entry left as it was", got)
	}
}

// TestEnableReportsAMatcherThatDiffers checks the line for an existing SessionStart entry. An entry with the matcher
// enable writes gets the bare "already present". A matcher that still covers compact is named, without "not": no
// matcher, "*" and a reordering. A matcher that does not cover it is named with "not". Every entry is kept as it was.
func TestEnableReportsAMatcherThatDiffers(t *testing.T) {
	cases := []struct {
		name  string
		entry string
		want  string
	}{
		{"the same matcher", `{"matcher":"startup|resume|clear|compact","hooks":[{"type":"command","command":"cairnbook hook session-start"}]}`, "already present"},
		{"no matcher", `{"hooks":[{"type":"command","command":"cairnbook hook session-start"}]}`, "already present, matcher is (none)"},
		{"a wildcard", `{"matcher":"*","hooks":[{"type":"command","command":"cairnbook hook session-start"}]}`, "already present, matcher is *"},
		{"a reordering that names compact", `{"matcher":"compact|startup","hooks":[{"type":"command","command":"cairnbook hook session-start"}]}`, "already present, matcher is compact|startup"},
		{"a matcher without compact", `{"matcher":"startup","hooks":[{"type":"command","command":"cairnbook hook session-start"}]}`, "already present, matcher is startup, not startup|resume|clear|compact"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := enableProject(t)
			writeSettings(t, settingsIn(dir), `{"hooks":{"SessionStart":[`+tc.entry+`]}}`)

			code, stdout, stderr := runCmd(t, "enable", "--agent", "claude-code")
			if code != 0 || stderr != "" {
				t.Fatalf("exit %d, stderr %q: want 0 and nothing on stderr", code, stderr)
			}
			if got := outcomes(stdout)["SessionStart"]; got != tc.want {
				t.Errorf("SessionStart is %q, want %q", got, tc.want)
			}
			got := decodeJSON(t, readBytes(t, settingsIn(dir)))["hooks"].(map[string]any)["SessionStart"]
			if want := []any{decodeJSON(t, []byte(tc.entry))}; !reflect.DeepEqual(got, want) {
				t.Errorf("SessionStart is %v, want the entry left as it was: %v", got, want)
			}
		})
	}
}

// TestEnableSaysAMatcherIsNotAString checks an existing entry whose matcher is a number: enable says the matcher is not a
// string, and does not name it as none, which would be false.
func TestEnableSaysAMatcherIsNotAString(t *testing.T) {
	dir := enableProject(t)
	writeSettings(t, settingsIn(dir), `{"hooks": {"SessionStart": [{"matcher": 5, "hooks": [{"type": "command", "command": "cairnbook hook session-start"}]}]}}`)

	code, stdout, stderr := runCmd(t, "enable", "--agent", "claude-code")
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d, stderr %q: want 0 and nothing on stderr", code, stderr)
	}
	if want := reportLine("SessionStart", "already present, matcher is not a string", "cairnbook hook session-start"); !strings.Contains(stdout, want) {
		t.Errorf("stdout lacks %q:\n%s", want, stdout)
	}
	if strings.Contains(stdout, "matcher is (none)") {
		t.Errorf("stdout names a non-string matcher as none:\n%s", stdout)
	}
}

// TestEnableRunTwiceGivesTheSameFile checks idempotence from both starting points. A second run writes nothing:
// the file keeps the bytes the first run left, and no second backup is made.
func TestEnableRunTwiceGivesTheSameFile(t *testing.T) {
	cases := []struct {
		name      string
		existing  string
		wantFiles []string
	}{
		{"a fresh project", "", []string{settingsName}},
		{"an existing file", existingSettings, []string{settingsName}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := enableProject(t)
			path := settingsIn(dir)
			if tc.existing != "" {
				writeSettings(t, path, tc.existing)
			}
			if code, _, stderr := runCmd(t, "enable", "--agent", "claude-code"); code != 0 {
				t.Fatalf("first run: exit %d, stderr %q", code, stderr)
			}
			first := readBytes(t, path)

			code, stdout, stderr := runCmd(t, "enable", "--agent", "claude-code")
			if code != 0 || stderr != "" {
				t.Fatalf("second run: exit %d, stderr %q", code, stderr)
			}
			if !bytes.Equal(readBytes(t, path), first) {
				t.Errorf("the second run changed the file:\n%s", readBytes(t, path))
			}
			if got := outcomes(stdout); !reflect.DeepEqual(got, allPresent) {
				t.Errorf("second run outcomes %v, want every hook already present", got)
			}
			if got := listDir(t, filepath.Join(dir, ".claude")); !slices.Equal(got, tc.wantFiles) {
				t.Errorf(".claude holds %v, want %v", got, tc.wantFiles)
			}
			if tc.existing != "" {
				if got := listDir(t, filepath.Dir(backupIn(t, "acme-api"))); !slices.Equal(got, []string{backupName}) {
					t.Errorf("the backup directory holds %v, want only the backup of the first run", got)
				}
			}
		})
	}
}

// TestEnableRefusesAFileItCannotMerge checks that a file which is not plain JSON, or not the shape enable merges
// into, is refused with exit 1. The file is left as it was, and nothing else is written beside it.
func TestEnableRefusesAFileItCannotMerge(t *testing.T) {
	cases := []struct {
		name    string
		content string
	}{
		{"not plain JSON", `{"hooks": `},
		{"an empty file", ``},
		{"a top level that is an array", `[]`},
		{"hooks that is an array", `{"hooks": []}`},
		{"hooks that is null", `{"hooks": null}`},
		{"an event that is an object", `{"hooks": {"Stop": {"hooks": []}}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := enableProject(t)
			path := settingsIn(dir)
			writeSettings(t, path, tc.content)

			code, stdout, stderr := runCmd(t, "enable", "--agent", "claude-code")
			if code != 1 || stdout != "" {
				t.Errorf("exit %d, stdout %q: want 1 and nothing on stdout", code, stdout)
			}
			if !strings.Contains(stderr, path) || !strings.Contains(stderr, "Nothing was changed") {
				t.Errorf("stderr %q does not name the file and say nothing was changed", stderr)
			}
			if string(readBytes(t, path)) != tc.content {
				t.Errorf("the file changed:\n%s", readBytes(t, path))
			}
			if got := listDir(t, filepath.Join(dir, ".claude")); !slices.Equal(got, []string{settingsName}) {
				t.Errorf(".claude holds %v, want the file and nothing else", got)
			}
		})
	}
}

// TestEnableKeepsAPrivateFilePrivate checks a settings file that is 0600: the file keeps 0600, and its backup, which is
// 0600 too, holds the original bytes. The backup is 0600 whatever the mode of the file it copies, so a file that is not
// private is checked by TestEnableBacksUpAWorldReadableFileAs0600, not here.
func TestEnableKeepsAPrivateFilePrivate(t *testing.T) {
	dir := enableProject(t)
	path := settingsIn(dir)
	writeSettings(t, path, existingSettings)
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}

	if code, _, stderr := runCmd(t, "enable", "--agent", "claude-code"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	backup := backupIn(t, "acme-api")
	if !bytes.Equal(readBytes(t, backup), []byte(existingSettings)) {
		t.Errorf("the backup is not the original:\n%s", readBytes(t, backup))
	}
	for _, p := range []string{path, backup} {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("%s has mode %o, want 600", p, info.Mode().Perm())
		}
	}
}

// TestEnableBacksUpAWorldReadableFileAs0600 checks that a backup is 0600 even when the file it copies is 0644: the
// backup may hold secrets. The settings file keeps its own 0644.
func TestEnableBacksUpAWorldReadableFileAs0600(t *testing.T) {
	dir := enableProject(t)
	path := settingsIn(dir)
	writeSettings(t, path, existingSettings)
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}

	if code, _, stderr := runCmd(t, "enable", "--agent", "claude-code"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	for p, want := range map[string]fs.FileMode{path: 0o644, backupIn(t, "acme-api"): 0o600} {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != want {
			t.Errorf("%s has mode %o, want %o", p, info.Mode().Perm(), want)
		}
	}
}

// TestEnableBacksUpOutsideTheProject checks that the backup of an existing settings file is not under the project,
// so no command that reads the project's tree can find a copy of a local settings file there. The backup is in the
// cache directory, and the project's .claude holds the settings file alone.
func TestEnableBacksUpOutsideTheProject(t *testing.T) {
	dir := enableProject(t)
	writeSettings(t, settingsIn(dir), existingSettings)

	code, stdout, stderr := runCmd(t, "enable", "--agent", "claude-code")
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d, stderr %q: want 0 and nothing on stderr", code, stderr)
	}
	backup := backupIn(t, "acme-api")
	if rel, err := filepath.Rel(dir, backup); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		t.Errorf("the backup %s is inside the project %s", backup, dir)
	}
	if !strings.Contains(stdout, "backup "+backup+"\n") {
		t.Errorf("stdout does not print the backup's path:\n%s", stdout)
	}
	if got := listDir(t, filepath.Join(dir, ".claude")); !slices.Equal(got, []string{settingsName}) {
		t.Errorf(".claude holds %v, want the settings file and nothing else", got)
	}
}

// TestEnableRefusesWhenNoCacheDirectoryIsKnown checks that an existing file is not written when the backup has no
// place to go: with no home directory and no cache directory set, enable exits 1 and changes nothing.
func TestEnableRefusesWhenNoCacheDirectoryIsKnown(t *testing.T) {
	dir := enableProject(t)
	path := settingsIn(dir)
	writeSettings(t, path, existingSettings)
	t.Setenv("HOME", "")
	t.Setenv("XDG_CACHE_HOME", "")

	code, stdout, stderr := runCmd(t, "enable", "--agent", "claude-code")
	if code != 1 || stdout != "" || !strings.Contains(stderr, "nothing was changed") {
		t.Errorf("exit %d, stdout %q, stderr %q: want 1, nothing on stdout and nothing changed", code, stdout, stderr)
	}
	if !strings.Contains(stderr, "set HOME or XDG_CACHE_HOME") {
		t.Errorf("stderr %q does not name the fix", stderr)
	}
	if string(readBytes(t, path)) != existingSettings {
		t.Errorf("the file changed:\n%s", readBytes(t, path))
	}
	if got := listDir(t, filepath.Join(dir, ".claude")); !slices.Equal(got, []string{settingsName}) {
		t.Errorf(".claude holds %v, want the settings file and nothing else", got)
	}
}

// TestEnableNeedsNoCacheDirectoryForANewFile checks that a file enable creates has nothing to back up, so the cache
// directory is not needed: a project with no settings file is written even when no cache directory is known.
func TestEnableNeedsNoCacheDirectoryForANewFile(t *testing.T) {
	dir := enableProject(t)
	t.Setenv("HOME", "")
	t.Setenv("XDG_CACHE_HOME", "")

	code, _, stderr := runCmd(t, "enable", "--agent", "claude-code")
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d, stderr %q: want 0 and nothing on stderr", code, stderr)
	}
	if got := decodeJSON(t, readBytes(t, settingsIn(dir))); !reflect.DeepEqual(got, map[string]any{"hooks": freshHooks()}) {
		t.Errorf("settings file holds %v, want only the three hooks", got)
	}
}

// TestEnableDryRunWritesNothing checks --dry-run in both starting points: it prints what would be added, and
// creates no directory, file or backup.
func TestEnableDryRunWritesNothing(t *testing.T) {
	t.Run("a fresh project", func(t *testing.T) {
		dir := enableProject(t)

		code, stdout, stderr := runCmd(t, "enable", "--agent", "claude-code", "--dry-run")
		if code != 0 || stderr != "" {
			t.Fatalf("exit %d, stderr %q: want 0 and nothing on stderr", code, stderr)
		}
		if got := outcomes(stdout); !reflect.DeepEqual(got, allAdded) {
			t.Errorf("outcomes %v, want every hook added", got)
		}
		if !strings.Contains(stdout, "dry run: nothing written to "+settingsIn(dir)) {
			t.Errorf("stdout does not say nothing was written:\n%s", stdout)
		}
		if _, err := os.Stat(filepath.Join(dir, ".claude")); !os.IsNotExist(err) {
			t.Errorf("the dry run created .claude (stat error %v)", err)
		}
	})
	t.Run("an existing file", func(t *testing.T) {
		dir := enableProject(t)
		path := settingsIn(dir)
		writeSettings(t, path, existingSettings)

		code, stdout, stderr := runCmd(t, "enable", "--agent", "claude-code", "--dry-run")
		if code != 0 || stderr != "" {
			t.Fatalf("exit %d, stderr %q: want 0 and nothing on stderr", code, stderr)
		}
		if got := outcomes(stdout); !reflect.DeepEqual(got, allAdded) {
			t.Errorf("outcomes %v, want every hook added", got)
		}
		if string(readBytes(t, path)) != existingSettings {
			t.Errorf("the dry run changed the file:\n%s", readBytes(t, path))
		}
		if got := listDir(t, filepath.Join(dir, ".claude")); !slices.Equal(got, []string{settingsName}) {
			t.Errorf(".claude holds %v, want no backup", got)
		}
	})
}

// TestEnableWarnsWhenCairnbookIsNotOnThePath checks that a write with cairnbook off the PATH still exits 0 and writes the file,
// and that the warning goes to stderr and names the PATH.
func TestEnableWarnsWhenCairnbookIsNotOnThePath(t *testing.T) {
	dir := enableProject(t)
	t.Setenv("PATH", t.TempDir())

	code, stdout, stderr := runCmd(t, "enable", "--agent", "claude-code")
	if code != 0 {
		t.Fatalf("exit %d, stderr %q: want 0, since the warning does not change the exit code", code, stderr)
	}
	if !strings.Contains(stderr, "not on the PATH") {
		t.Errorf("stderr %q does not warn about the PATH", stderr)
	}
	if !strings.Contains(stdout, "wrote "+settingsIn(dir)+"\n") {
		t.Errorf("stdout does not say the file was written:\n%s", stdout)
	}
	if _, err := os.Stat(settingsIn(dir)); err != nil {
		t.Errorf("the settings file was not written: %v", err)
	}
}

// TestEnableWithNoProjectFileExitsOne checks that a directory with no project file is not a project: enable exits 1,
// names the fix, and creates nothing.
func TestEnableWithNoProjectFileExitsOne(t *testing.T) {
	dir := t.TempDir()
	useDir(t, dir)

	code, stdout, stderr := runCmd(t, "enable", "--agent", "claude-code")
	if code != 1 || stdout != "" || stderr == "" {
		t.Errorf("exit %d, stdout %q, stderr %q: want 1, nothing on stdout and a message", code, stdout, stderr)
	}
	if _, err := os.Stat(filepath.Join(dir, ".claude")); !os.IsNotExist(err) {
		t.Errorf("enable created .claude without a project (stat error %v)", err)
	}
}

// TestEnableWithOnlyCairnbookProjectSetExitsOne checks that CAIRNBOOK_PROJECT alone is refused: the project directory is
// found from the file, and with no file there is nowhere to write.
func TestEnableWithOnlyCairnbookProjectSetExitsOne(t *testing.T) {
	dir := t.TempDir()
	useDir(t, dir)
	t.Setenv("CAIRNBOOK_PROJECT", "acme-api")

	code, stdout, stderr := runCmd(t, "enable", "--agent", "claude-code")
	if code != 1 || stdout != "" || !strings.Contains(stderr, "unset CAIRNBOOK_PROJECT") {
		t.Errorf("exit %d, stdout %q, stderr %q: want 1 and the fix named", code, stdout, stderr)
	}
	if _, err := os.Stat(filepath.Join(dir, ".claude")); !os.IsNotExist(err) {
		t.Errorf("enable created .claude without a project file (stat error %v)", err)
	}
}

// TestEnableUsageErrors checks the usage errors: no agent, an agent that is not built, an unknown agent, a
// positional argument and an unknown flag all exit 2, print nothing on stdout and write nothing.
func TestEnableUsageErrors(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"no agent", []string{"enable"}, "needs --agent"},
		{"an unknown agent", []string{"enable", "--agent", "nope"}, "unknown agent"},
		{"an argument after the flags", []string{"enable", "--agent", "claude-code", "extra"}, "takes flags only"},
		{"an unknown flag", []string{"enable", "--agent", "claude-code", "--nope"}, "run cairnbook enable --help"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := enableProject(t)

			code, stdout, stderr := runCmd(t, tc.args...)
			if code != 2 || stdout != "" || !strings.Contains(stderr, tc.want) {
				t.Errorf("exit %d, stdout %q, stderr %q: want 2, nothing on stdout and %q on stderr", code, stdout, stderr, tc.want)
			}
			if _, err := os.Stat(filepath.Join(dir, ".claude")); !os.IsNotExist(err) {
				t.Errorf("a usage error created .claude (stat error %v)", err)
			}
		})
	}
}

// TestEnableHelpAndRegistry checks that enable is in the dispatch table and the help, and that --help prints its
// usage on stdout and exits 0.
func TestEnableHelpAndRegistry(t *testing.T) {
	code, stdout, stderr := runCmd(t, "enable", "--help")
	if code != 0 || stderr != "" || !strings.Contains(stdout, "Usage: cairnbook enable --agent <name> [--dry-run]") {
		t.Errorf("enable --help: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if _, ok := commands["enable"]; !ok {
		t.Errorf("enable is not in the dispatch table")
	}
	_, help, _ := runCmd(t, "help")
	if !strings.Contains(help, "  enable ") {
		t.Errorf("help does not list enable:\n%s", help)
	}
}

// TestEnableHelpSaysWhatItRewritesAndWhere checks the help sentences that tell a person what enable changes: the file is
// laid out again, the backup holds the original text, and cairnbook must be on the PATH Claude Code uses.
func TestEnableHelpSaysWhatItRewritesAndWhere(t *testing.T) {
	_, stdout, _ := runCmd(t, "enable", "--help")
	for _, want := range []string{
		"The file is rewritten in a new layout",
		"The backup holds the original text.",
		"cairnbook must be on the PATH Claude Code uses",
		"copies the original to cairnbook/backups/<project> in the user's cache directory",
		"The backup is not kept for good",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("help lacks %q:\n%s", want, stdout)
		}
	}
}

// TestEnableHelpStatesThePluginRule checks that the help gives the rule pluginKeyIn and cairnbookPluginIn apply, as
// wiki/CLI-Reference.md states it (#234): only a cairnbook@<marketplace> key with a true or false value decides, and a
// key with any other value lets the next file decide.
func TestEnableHelpStatesThePluginRule(t *testing.T) {
	_, stdout, _ := runCmd(t, "enable", "--help")
	for _, want := range []string{
		"cairnbook@<marketplace> key with a true or false value decides",
		"A cairnbook key with any other value does not decide, and the next file is read.",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("help lacks %q:\n%s", want, stdout)
		}
	}
}

// TestEnableBackupDirectoriesArePrivate checks that the directories a backup is made in are private, so no other user
// can list the backups. A umask can only narrow a mode, so the check is that no bit outside 0700 is set.
func TestEnableBackupDirectoriesArePrivate(t *testing.T) {
	dir := enableProject(t)
	writeSettings(t, settingsIn(dir), existingSettings)
	if code, _, stderr := runCmd(t, "enable", "--agent", "claude-code"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	project := filepath.Dir(backupIn(t, "acme-api"))
	for _, d := range []string{project, filepath.Dir(project), filepath.Dir(filepath.Dir(project))} {
		info, err := os.Stat(d)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm()&^0o700 != 0 {
			t.Errorf("%s has mode %o, want no bits outside 0700", d, info.Mode().Perm())
		}
	}
}

// TestEnableWritesToTheProjectAboveTheWorkingDirectory checks that enable finds the project file as init and doctor
// do, walking up from the working directory, and writes the settings file beside that file.
func TestEnableWritesToTheProjectAboveTheWorkingDirectory(t *testing.T) {
	root := enableProject(t)
	sub := filepath.Join(root, "internal", "deep")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	useDir(t, sub)

	if code, _, stderr := runCmd(t, "enable", "--agent", "claude-code"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if _, err := os.Stat(settingsIn(root)); err != nil {
		t.Errorf("the settings file is not beside the project file: %v", err)
	}
	if _, err := os.Stat(filepath.Join(sub, ".claude")); !os.IsNotExist(err) {
		t.Errorf("enable wrote into the working directory (stat error %v)", err)
	}
}

// TestEnableFollowsALinkToADirectoryInsideTheProject checks a directory that is a link to another directory of the same
// project: enable follows it, the file lands in the directory the link names, and the link is left as it is. It runs for
// each directory enable writes into: .pi for pi, .cairnbook for OpenCode and .claude for Claude Code.
func TestEnableFollowsALinkToADirectoryInsideTheProject(t *testing.T) {
	cases := []struct {
		name, link, target, agent, file string
	}{
		{"pi, through .pi", ".pi", "pi-config", "pi", "mcp.json"},
		{"opencode, through .cairnbook", ".cairnbook", "cairnbook-store", "opencode", "instructions.md"},
		{"claude code, through .claude", ".claude", "claude-config", "claude-code", settingsName},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := enableProject(t)
			if err := os.MkdirAll(filepath.Join(dir, tc.target), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(tc.target, filepath.Join(dir, tc.link)); err != nil {
				t.Skipf("this system cannot make a symbolic link: %v", err)
			}

			if code, _, stderr := runCmd(t, "enable", "--agent", tc.agent); code != 0 {
				t.Fatalf("exit %d, stderr %q: want 0, a link that stays inside the project is allowed", code, stderr)
			}
			if _, err := os.Stat(filepath.Join(dir, tc.target, tc.file)); err != nil {
				t.Errorf("the file did not land in the directory the link names: %v", err)
			}
			if info, err := os.Lstat(filepath.Join(dir, tc.link)); err != nil || info.Mode()&fs.ModeSymlink == 0 {
				t.Errorf("the link %s was replaced: %v, %v", tc.link, info, err)
			}
		})
	}
}

// TestEnableRefusesASettingsPathThatIsADirectory checks a directory where the project's settings file goes: enable refuses it
// while it plans the file, so exit 1 comes with nothing written and the refusal names the path.
func TestEnableRefusesASettingsPathThatIsADirectory(t *testing.T) {
	dir := enableProject(t)
	if err := os.MkdirAll(settingsIn(dir), 0o755); err != nil {
		t.Fatal(err)
	}

	code, stdout, stderr := runCmd(t, "enable", "--agent", "claude-code")
	if code != 1 || stdout != "" || !strings.Contains(stderr, settingsIn(dir)+" is not a regular file") {
		t.Errorf("exit %d, stdout %q, stderr %q: want 1, nothing on stdout and the directory named", code, stdout, stderr)
	}
	if got := listDir(t, filepath.Join(dir, settingsDir)); !slices.Equal(got, []string{settingsName}) {
		t.Errorf(".claude holds %v, want the directory and nothing else", got)
	}
}

// TestEnableCapsTheFileItReads checks the cap enable applies to a file it merges, the cap doctor applies: a file of exactly
// maxSettingsBytes is merged, and one byte more is refused, with the file left as it was and no backup made.
func TestEnableCapsTheFileItReads(t *testing.T) {
	t.Run("at the cap", func(t *testing.T) {
		dir := enableProject(t)
		writeSettings(t, settingsIn(dir), `{`+strings.Repeat(" ", maxSettingsBytes-2)+`}`)
		if code, _, stderr := runCmd(t, "enable", "--agent", "claude-code"); code != 0 {
			t.Fatalf("exit %d, stderr %q: want a file at the cap merged", code, stderr)
		}
	})
	t.Run("one byte over", func(t *testing.T) {
		dir := enableProject(t)
		over := `{` + strings.Repeat(" ", maxSettingsBytes-1) + `}`
		writeSettings(t, settingsIn(dir), over)

		code, stdout, stderr := runCmd(t, "enable", "--agent", "claude-code")
		if code != 1 || stdout != "" || !strings.Contains(stderr, settingsIn(dir)+" is larger than 1048576 bytes") {
			t.Errorf("exit %d, stdout %q, stderr %q: want 1, nothing on stdout and the cap named", code, stdout, stderr)
		}
		if string(readBytes(t, settingsIn(dir))) != over {
			t.Errorf("the file over the cap changed")
		}
		if _, err := os.Stat(backupIn(t, "acme-api")); !os.IsNotExist(err) {
			t.Errorf("a backup was made of a file enable refused (stat error %v)", err)
		}
	})
}

// TestEnableRefusesASymlinkAndTouchesItsTarget checks that a settings file which is a symbolic link is refused: a
// rename would replace the link, so the file it names is left alone.
func TestEnableRefusesASymlinkAndTouchesItsTarget(t *testing.T) {
	dir := enableProject(t)
	path := settingsIn(dir)
	writeFile(t, dir, "elsewhere.json", existingSettings)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "elsewhere.json"), path); err != nil {
		t.Skipf("this system cannot make a symbolic link: %v", err)
	}

	code, stdout, stderr := runCmd(t, "enable", "--agent", "claude-code")
	if code != 1 || stdout != "" || !strings.Contains(stderr, "symbolic link") {
		t.Errorf("exit %d, stdout %q, stderr %q: want 1 and the link named", code, stdout, stderr)
	}
	if string(readBytes(t, filepath.Join(dir, "elsewhere.json"))) != existingSettings {
		t.Errorf("the file the link names was changed")
	}
}

// onBeforeRename runs f at the moment before the check and the rename, until the test ends. It stands in for another
// writer that saves the settings file while enable is writing it.
func onBeforeRename(t *testing.T, f func()) {
	t.Helper()
	prev := beforeRename
	beforeRename = f
	t.Cleanup(func() { beforeRename = prev })
}

// TestEnableRefusesAFileThatChangesWhileItIsWritten checks that a settings file another writer saves between enable's
// read and its rename is not replaced. enable exits 1, the other writer's file is kept, the temporary file is removed,
// and the backup holds the original.
func TestEnableRefusesAFileThatChangesWhileItIsWritten(t *testing.T) {
	dir := enableProject(t)
	path := settingsIn(dir)
	writeSettings(t, path, existingSettings)
	other := "{\"permissions\":{\"allow\":[]}}\n"
	onBeforeRename(t, func() {
		if err := os.WriteFile(path, []byte(other), 0o600); err != nil {
			t.Fatal(err)
		}
	})

	code, stdout, stderr := runCmd(t, "enable", "--agent", "claude-code")
	if code != 1 || !strings.Contains(stderr, "changed after enable read it") || !strings.Contains(stderr, "this file was not replaced") {
		t.Errorf("exit %d, stderr %q: want 1 and the refusal named", code, stderr)
	}
	if stdout != "" {
		t.Errorf("stdout is %q, want nothing: the refusal came after the lines were ready, and they are printed only on success", stdout)
	}
	if string(readBytes(t, path)) != other {
		t.Errorf("the other writer's file was replaced:\n%s", readBytes(t, path))
	}
	if got := listDir(t, filepath.Join(dir, ".claude")); !slices.Equal(got, []string{settingsName}) {
		t.Errorf(".claude holds %v, want the settings file and no temporary file", got)
	}
	if !bytes.Equal(readBytes(t, backupIn(t, "acme-api")), []byte(existingSettings)) {
		t.Errorf("the backup is not the original file")
	}
}

// TestEnableRefusesAFileThatAppearsWhileItIsWritten checks the other case: a project with no settings file, where
// another writer creates one between enable's check and its rename. The rename would replace it, so it is refused.
func TestEnableRefusesAFileThatAppearsWhileItIsWritten(t *testing.T) {
	dir := enableProject(t)
	path := settingsIn(dir)
	other := "{\"permissions\":{\"allow\":[]}}\n"
	onBeforeRename(t, func() {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(other), 0o600); err != nil {
			t.Fatal(err)
		}
	})

	code, _, stderr := runCmd(t, "enable", "--agent", "claude-code")
	if code != 1 || !strings.Contains(stderr, "changed after enable read it") {
		t.Errorf("exit %d, stderr %q: want 1 and the refusal named", code, stderr)
	}
	if string(readBytes(t, path)) != other {
		t.Errorf("the file that appeared was replaced:\n%s", readBytes(t, path))
	}
}

// TestEnableRefusesABackupNameThatIsTaken checks that a backup is never written over an earlier one. The name a run
// would give its backup is already a file, so enable exits 1 before it changes the settings file, and the earlier
// file is kept.
func TestEnableRefusesABackupNameThatIsTaken(t *testing.T) {
	dir := enableProject(t)
	path := settingsIn(dir)
	writeSettings(t, path, existingSettings)
	backup := backupIn(t, "acme-api")
	if err := os.MkdirAll(filepath.Dir(backup), 0o700); err != nil {
		t.Fatal(err)
	}
	const earlier = "an earlier backup\n"
	writeFile(t, filepath.Dir(backup), filepath.Base(backup), earlier)

	code, stdout, stderr := runCmd(t, "enable", "--agent", "claude-code")
	if code != 1 || stdout != "" || !strings.Contains(stderr, "nothing was changed") {
		t.Errorf("exit %d, stdout %q, stderr %q: want 1, nothing on stdout and nothing changed", code, stdout, stderr)
	}
	if string(readBytes(t, path)) != existingSettings {
		t.Errorf("the settings file changed:\n%s", readBytes(t, path))
	}
	if string(readBytes(t, backup)) != earlier {
		t.Errorf("the earlier backup was written over:\n%s", readBytes(t, backup))
	}
	if got := listDir(t, filepath.Join(dir, ".claude")); !slices.Equal(got, []string{settingsName}) {
		t.Errorf(".claude holds %v, want the settings file and nothing else", got)
	}
}

// TestEnableKeepsTheFileWhenTheRenameFails checks a rename that fails: the old file is intact, no temporary file is
// left beside it, and the backup holds the original.
func TestEnableKeepsTheFileWhenTheRenameFails(t *testing.T) {
	dir := enableProject(t)
	path := settingsIn(dir)
	writeSettings(t, path, existingSettings)
	prev := renameFile
	renameFile = func(string, string) error { return errors.New("injected rename failure") }
	t.Cleanup(func() { renameFile = prev })

	code, stdout, stderr := runCmd(t, "enable", "--agent", "claude-code")
	if code != 1 || !strings.Contains(stderr, "the file was not replaced") {
		t.Errorf("exit %d, stderr %q: want 1 and the file named as not replaced", code, stderr)
	}
	if stdout != "" {
		t.Errorf("stdout is %q, want nothing: the hook lines are printed only once the file is in place", stdout)
	}
	if string(readBytes(t, path)) != existingSettings {
		t.Errorf("the old file is not intact:\n%s", readBytes(t, path))
	}
	if got := listDir(t, filepath.Join(dir, ".claude")); !slices.Equal(got, []string{settingsName}) {
		t.Errorf(".claude holds %v, want the settings file and no temporary file", got)
	}
	if !bytes.Equal(readBytes(t, backupIn(t, "acme-api")), []byte(existingSettings)) {
		t.Errorf("the backup is not the original file")
	}
}

// pluginEnabled is a settings file that enables the cairnbook plugin, from a marketplace the tests name, as Claude Code writes it.
const pluginEnabled = `{"enabledPlugins": {"cairnbook@cairnbook": true}}`

// pluginScope is one of the three settings files Claude Code reads enabledPlugins from, and the path a test writes it to.
type pluginScope struct {
	name string
	path func(t *testing.T, dir string) string
}

// pluginScopes are the project's local file, the project's shared file, and the user's file (D34).
var pluginScopes = []pluginScope{
	{name: "project local file", path: func(_ *testing.T, dir string) string { return settingsIn(dir) }},
	{name: "project shared file", path: func(_ *testing.T, dir string) string { return filepath.Join(dir, settingsDir, settingsFileName) }},
	{name: "user file", path: func(t *testing.T, _ string) string { return userSettings(t) }},
}

// pluginLine is the one line enable prints when the plugin is enabled in the settings file at path.
func pluginLine(path string) string {
	return "cairnbook enable: the cairnbook plugin is enabled in " + path + ", and the plugin carries the hooks, so enable adds none. Nothing was written.\n"
}

// TestEnableSeesThePluginAtEachScope checks that the cairnbook plugin enabled in any of the three settings files stops enable
// before it writes: it names the file, exits 0, and changes nothing in the project or in that file.
func TestEnableSeesThePluginAtEachScope(t *testing.T) {
	for _, sc := range pluginScopes {
		t.Run(sc.name, func(t *testing.T) {
			dir := enableProject(t)
			path := sc.path(t, dir)
			writeSettings(t, path, pluginEnabled)

			code, stdout, stderr := runCmd(t, "enable", "--agent", "claude-code")
			if code != 0 || stderr != "" || stdout != pluginLine(path) {
				t.Fatalf("exit %d, stdout %q, stderr %q: want 0, the plugin line naming %s, and nothing on stderr", code, stdout, stderr, path)
			}
			if got := readBytes(t, path); string(got) != pluginEnabled {
				t.Errorf("the file the plugin is in changed:\n%s", got)
			}
			// Only the file the test wrote is in the project's .claude directory, so enable created no file there.
			var want []string
			if filepath.Dir(path) == filepath.Join(dir, settingsDir) {
				want = []string{filepath.Base(path)}
			}
			if got := listDir(t, filepath.Join(dir, settingsDir)); !slices.Equal(got, want) {
				t.Errorf(".claude holds %v, want %v", got, want)
			}
		})
	}
}

// TestEnableDryRunSaysThePluginIsEnabled checks that --dry-run reports the plugin the same way and writes nothing, at each
// scope.
func TestEnableDryRunSaysThePluginIsEnabled(t *testing.T) {
	for _, sc := range pluginScopes {
		t.Run(sc.name, func(t *testing.T) {
			dir := enableProject(t)
			path := sc.path(t, dir)
			writeSettings(t, path, pluginEnabled)

			code, stdout, stderr := runCmd(t, "enable", "--agent", "claude-code", "--dry-run")
			if code != 0 || stderr != "" || stdout != pluginLine(path) {
				t.Fatalf("exit %d, stdout %q, stderr %q: want 0, the plugin line naming %s, and nothing on stderr", code, stdout, stderr, path)
			}
			if got := readBytes(t, path); string(got) != pluginEnabled {
				t.Errorf("the dry run changed the file:\n%s", got)
			}
			if _, err := os.Stat(settingsIn(dir)); err == nil && path != settingsIn(dir) {
				t.Errorf("the dry run created %s", settingsIn(dir))
			}
		})
	}
}

// TestEnableAddsTheHooksWhenThePluginIsNotEnabled checks the entries that do not enable the plugin: a false value, another
// plugin, a key with no marketplace, and a name that only ends in cairnbook. enable then adds the three hooks to the project's
// local file as it does without the plugin, and keeps what the file already holds.
func TestEnableAddsTheHooksWhenThePluginIsNotEnabled(t *testing.T) {
	cases := []struct {
		name    string
		content string
		user    bool // the entry is in the user's file; otherwise it is in the project's local file, which enable merges
	}{
		{name: "value false", content: `{"enabledPlugins": {"cairnbook@cairnbook": false}}`},
		{name: "another plugin", content: `{"enabledPlugins": {"cairnbook-foo@x": true}}`, user: true},
		{name: "no marketplace part", content: `{"enabledPlugins": {"cairnbook": true}}`, user: true},
		{name: "a name that ends in cairnbook", content: `{"enabledPlugins": {"my-cairnbook@x": true}}`, user: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := enableProject(t)
			path := settingsIn(dir)
			if c.user {
				path = userSettings(t)
			}
			writeSettings(t, path, c.content)

			code, stdout, stderr := runCmd(t, "enable", "--agent", "claude-code")
			if code != 0 || stderr != "" {
				t.Fatalf("exit %d, stderr %q: want 0 and nothing on stderr", code, stderr)
			}
			if got := outcomes(stdout); !reflect.DeepEqual(got, allAdded) {
				t.Errorf("outcomes %v, want every hook added", got)
			}
			want := map[string]any{"hooks": freshHooks()}
			if !c.user {
				want = decodeJSON(t, []byte(c.content))
				want["hooks"] = freshHooks()
			}
			if got := decodeJSON(t, readBytes(t, settingsIn(dir))); !reflect.DeepEqual(got, want) {
				t.Errorf("settings file holds %v, want %v", got, want)
			}
			if c.user && string(readBytes(t, path)) != c.content {
				t.Errorf("enable changed the user's file:\n%s", readBytes(t, path))
			}
		})
	}
}

// TestEnableTreatsAMalformedSettingsFileAsNotEnabled checks that a settings file which is not plain JSON, or whose
// enabledPlugins is not an object, does not stop enable: it is read as not enabling the plugin, and enable adds the hooks.
// The file itself is left as it is.
func TestEnableTreatsAMalformedSettingsFileAsNotEnabled(t *testing.T) {
	cases := map[string]string{
		"a missing brace":                `{"enabledPlugins": {"cairnbook@cairnbook": true}`,
		"enabledPlugins is an array":     `{"enabledPlugins": ["cairnbook@cairnbook"]}`,
		"a comment, which JSON does not": "{\n  // the plugin\n  \"enabledPlugins\": {\"cairnbook@cairnbook\": true}\n}\n",
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			dir := enableProject(t)
			path := userSettings(t)
			writeSettings(t, path, content)

			code, stdout, stderr := runCmd(t, "enable", "--agent", "claude-code")
			if code != 0 || stderr != "" {
				t.Fatalf("exit %d, stderr %q: want 0 and nothing on stderr", code, stderr)
			}
			if got := outcomes(stdout); !reflect.DeepEqual(got, allAdded) {
				t.Errorf("outcomes %v, want every hook added", got)
			}
			if got := decodeJSON(t, readBytes(t, settingsIn(dir))); !reflect.DeepEqual(got, map[string]any{"hooks": freshHooks()}) {
				t.Errorf("settings file holds %v, want only the three hooks", got)
			}
			if string(readBytes(t, path)) != content {
				t.Errorf("enable changed the malformed file:\n%s", readBytes(t, path))
			}
		})
	}
}

// TestPluginKeyIn checks the match on the key and the value, on the text of a settings file alone. has says the file holds
// a cairnbook key with a boolean value; on says one of those keys is true.
func TestPluginKeyIn(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		has, on bool
	}{
		{"enabled from a marketplace", `{"enabledPlugins": {"cairnbook@cairnbook": true}}`, true, true},
		{"enabled from any marketplace", `{"enabledPlugins": {"cairnbook@somewhere-else": true}}`, true, true},
		{"one enabled key among others", `{"enabledPlugins": {"cairnbook-foo@x": true, "cairnbook@cairnbook": true}}`, true, true},
		{"a false and a true in one file", `{"enabledPlugins": {"cairnbook@a": false, "cairnbook@b": true}}`, true, true},
		{"value false", `{"enabledPlugins": {"cairnbook@cairnbook": false}}`, true, false},
		{"value is the string true", `{"enabledPlugins": {"cairnbook@cairnbook": "true"}}`, false, false},
		{"another plugin", `{"enabledPlugins": {"cairnbook-foo@x": true}}`, false, false},
		{"no marketplace part", `{"enabledPlugins": {"cairnbook": true}}`, false, false},
		{"an earlier @ only", `{"enabledPlugins": {"cairnbook@x@y": true}}`, false, false},
		{"no enabledPlugins key", `{"hooks": {}}`, false, false},
		{"enabledPlugins is not an object", `{"enabledPlugins": true}`, false, false},
		{"not plain JSON", `{"enabledPlugins": {"cairnbook@cairnbook": true},}`, false, false},
		{"JSON null", `null`, false, false},
		{"empty file", ``, false, false},
	}
	for _, c := range cases {
		if has, on := pluginKeyIn([]byte(c.raw), pluginName); has != c.has || on != c.on {
			t.Errorf("%s: pluginKeyIn(%q) = %v, %v, want %v, %v", c.name, c.raw, has, on, c.has, c.on)
		}
	}
}

// TestEnableNarrowerScopeDecides checks that the first settings file with a cairnbook key holding true or false decides, as
// Claude Code reads it, and that a key with any other value lets the next file decide: a
// false in the project's local file stops the plugin there, though the user's file enables it, so enable adds the hooks to
// the local file. A true in the local file, with a false in the user's, names the local file.
func TestEnableNarrowerScopeDecides(t *testing.T) {
	t.Run("local false overrides user true", func(t *testing.T) {
		dir := enableProject(t)
		writeSettings(t, userSettings(t), pluginEnabled)
		writeSettings(t, settingsIn(dir), `{"enabledPlugins": {"cairnbook@cairnbook": false}}`)

		code, stdout, stderr := runCmd(t, "enable", "--agent", "claude-code")
		if code != 0 || stderr != "" {
			t.Fatalf("exit %d, stderr %q: want 0 and nothing on stderr", code, stderr)
		}
		if got := outcomes(stdout); !reflect.DeepEqual(got, allAdded) {
			t.Errorf("outcomes %v, want every hook added", got)
		}
		want := map[string]any{"enabledPlugins": map[string]any{"cairnbook@cairnbook": false}, "hooks": freshHooks()}
		if got := decodeJSON(t, readBytes(t, settingsIn(dir))); !reflect.DeepEqual(got, want) {
			t.Errorf("settings file holds %v, want %v", got, want)
		}
	})
	t.Run("local and user both true name the local file", func(t *testing.T) {
		dir := enableProject(t)
		writeSettings(t, userSettings(t), pluginEnabled)
		writeSettings(t, settingsIn(dir), pluginEnabled)

		code, stdout, stderr := runCmd(t, "enable", "--agent", "claude-code")
		if code != 0 || stderr != "" || stdout != pluginLine(settingsIn(dir)) {
			t.Fatalf("exit %d, stdout %q, stderr %q: want 0 and the plugin line naming the local file", code, stdout, stderr)
		}
	})
	t.Run("a local key with no true or false value does not decide", func(t *testing.T) {
		dir := enableProject(t)
		writeSettings(t, userSettings(t), pluginEnabled)
		writeSettings(t, settingsIn(dir), `{"enabledPlugins": {"cairnbook@cairnbook": "yes"}}`)

		code, stdout, stderr := runCmd(t, "enable", "--agent", "claude-code")
		if code != 0 || stderr != "" || stdout != pluginLine(userSettings(t)) {
			t.Fatalf("exit %d, stdout %q, stderr %q: want 0 and the plugin line naming the user's file, since the local key holds no boolean (#234)", code, stdout, stderr)
		}
	})
	t.Run("local true and user false names the local file", func(t *testing.T) {
		dir := enableProject(t)
		writeSettings(t, userSettings(t), `{"enabledPlugins": {"cairnbook@cairnbook": false}}`)
		writeSettings(t, settingsIn(dir), pluginEnabled)

		code, stdout, stderr := runCmd(t, "enable", "--agent", "claude-code")
		if code != 0 || stderr != "" || stdout != pluginLine(settingsIn(dir)) {
			t.Fatalf("exit %d, stdout %q, stderr %q: want 0 and the plugin line naming the local file", code, stdout, stderr)
		}
	})
}

// TestEnableIgnoresAMalformedOrLinkedProjectFile checks the project files that enable cannot read as settings. A malformed
// file enables nothing, and the next file is read, so the plugin in the user's file is still found. A project file that is a
// symbolic link is skipped for the plugin, and enable then refuses to write through the link, as it does without the plugin.
func TestEnableIgnoresAMalformedOrLinkedProjectFile(t *testing.T) {
	t.Run("malformed local file, plugin in the user's file", func(t *testing.T) {
		dir := enableProject(t)
		user := userSettings(t)
		writeSettings(t, user, pluginEnabled)
		writeSettings(t, settingsIn(dir), `{"enabledPlugins": {"cairnbook@cairnbook": true},}`)

		code, stdout, stderr := runCmd(t, "enable", "--agent", "claude-code")
		if code != 0 || stderr != "" || stdout != pluginLine(user) {
			t.Fatalf("exit %d, stdout %q, stderr %q: want 0 and the plugin line naming %s", code, stdout, stderr, user)
		}
	})
	t.Run("malformed shared file, plugin in the user's file", func(t *testing.T) {
		dir := enableProject(t)
		user := userSettings(t)
		writeSettings(t, user, pluginEnabled)
		shared := filepath.Join(dir, settingsDir, settingsFileName)
		writeSettings(t, shared, "{\n  // not JSON\n}\n")

		code, stdout, stderr := runCmd(t, "enable", "--agent", "claude-code")
		if code != 0 || stderr != "" || stdout != pluginLine(user) {
			t.Fatalf("exit %d, stdout %q, stderr %q: want 0 and the plugin line naming %s", code, stdout, stderr, user)
		}
	})
	t.Run("symbolic link holding the plugin key", func(t *testing.T) {
		dir := enableProject(t)
		writeFile(t, dir, "elsewhere.json", pluginEnabled)
		if err := os.MkdirAll(filepath.Join(dir, settingsDir), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(dir, "elsewhere.json"), settingsIn(dir)); err != nil {
			t.Skipf("this system cannot make a symbolic link: %v", err)
		}

		code, stdout, stderr := runCmd(t, "enable", "--agent", "claude-code")
		if code != 1 || stdout != "" || !strings.Contains(stderr, "symbolic link") {
			t.Errorf("exit %d, stdout %q, stderr %q: want 1 and the link refused, so the plugin in the target is not read", code, stdout, stderr)
		}
		if string(readBytes(t, filepath.Join(dir, "elsewhere.json"))) != pluginEnabled {
			t.Errorf("the file the link names was changed")
		}
	})
}
