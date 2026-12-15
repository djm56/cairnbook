package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/djm56/cairnbook/internal/cli"
	"github.com/djm56/cairnbook/internal/core"
	"github.com/djm56/cairnbook/internal/identity"
)

// settingsFileName is the shared settings file of a project, which Claude Code may commit. enable does not write it,
// but a hook installed there runs, so doctor reads it.
const settingsFileName = "settings.json"

// settingsFile is one settings file doctor reads: its path, and whether it is the user's file, which doctor follows through a
// link and whose refusals carry no note that enable refuses it, since enable never writes it.
type settingsFile struct {
	path string
	user bool
}

// installedHook is one cairnbook hook found in a settings file: the file, the event it is registered under, the command
// line it runs, and the matcher of the entry that holds it. An entry with no matcher has "". The command line tells the
// usage collector from the other hooks under the same event. notString is set when the entry has a matcher that is not a
// string, which the settings format does not allow: doctor cannot read such a matcher, and says so.
type installedHook struct {
	path      string
	event     string
	cmdline   string
	matcher   string
	notString bool
}

// claudeCodeChecks is the section cairnbook doctor --agent claude-code adds after its own checks. It reads the Claude Code
// settings files that can hold cairnbook's hooks, and never writes one: the project's .claude/settings.local.json, then the
// project's .claude/settings.json, then the user's ~/.claude/settings.json. It reports each cairnbook hook it finds under
// its event, with the file it is in and its matcher. A hook that is not installed is a warning, not a failure: the
// hooks are optional, and a project that has not run enable is not broken. A file that enable would refuse is a
// warning with its reason, and the other files are still read. When the cairnbook plugin is enabled, a cairnbook hook in a project
// file, or in the user's file, is a warning as well, since it runs next to the plugin's (duplicateHooksCheck). A project file that is a link, is
// not a regular file, or is larger than maxSettingsBytes is not read at all. The user's file is the exception to the link
// rule: it is followed, since the user owns that path and a dotfiles link is common, and its target must still be a regular
// file under the cap. A user's link that leads to nothing is one warning that names it. wd is the directory the command runs
// from, which finds the project as the other commands do.
func claudeCodeChecks(wd string) []check {
	var checks []check
	var files []settingsFile
	project, err := identity.Resolve(wd)
	switch {
	case err == nil && project.Path != "":
		root := filepath.Dir(project.Path)
		files = append(files, settingsFile{path: filepath.Join(root, settingsDir, settingsName)}, settingsFile{path: filepath.Join(root, settingsDir, settingsFileName)})
	case err == nil:
		// CAIRNBOOK_PROJECT names the project, and the project directory is found from a file, so with no file there is none.
		checks = append(checks, check{name: "settings", status: "skip", detail: "CAIRNBOOK_PROJECT names the project, but there is no project file to find its settings from, so the project's settings are not read"})
	case errors.Is(err, core.ErrNoProject):
		checks = append(checks, check{name: "settings", status: "skip", detail: "no project file, so the project's settings are not read"})
	default:
		checks = append(checks, check{name: "settings", status: "skip", detail: "the project file could not be read, so the project's settings are not read: " + reason(err)})
	}
	if home, err := os.UserHomeDir(); err == nil {
		files = append(files, settingsFile{path: filepath.Join(home, ".claude", settingsFileName), user: true})
	} else {
		checks = append(checks, check{name: "settings", status: "skip", detail: "no home directory, so the user's settings are not read"})
	}

	var found []installedHook
	for _, f := range files {
		hooks, err := readSettingsHooks(f.path, f.user)
		if err != nil {
			checks = append(checks, check{name: "settings", status: "warn", detail: f.path + " " + err.Error()})
			continue
		}
		found = append(found, hooks...)
	}
	// D34: an enabled cairnbook plugin carries the hooks, and enable adds none then, so a missing hook is not a fault when
	// the plugin's own hooks file carries it. That file is read from the plugin's install (#230).
	plugin, _ := cairnbookPluginIn(files)
	var carried pluginHooks
	if plugin != "" {
		carried = readPluginHooks()
	}
	if old := legacyPluginIn(files); old != "" {
		checks = append(checks, check{name: "plugin", status: "warn", detail: legacyPluginNote(old)})
	}
	for _, h := range claudeHooks {
		count := 0
		for _, f := range found {
			// An event holds more than one cairnbook hook now, so the command line picks the line's own hook.
			if f.event == h.event && f.cmdline == h.cmdline {
				checks = append(checks, hookLine(f))
				count++
			}
		}
		if count == 0 {
			checks = append(checks, absentHookLine(h, plugin, carried))
		}
	}
	if plugin != "" {
		if c, ok := duplicateHooksCheck(found, files, plugin); ok {
			checks = append(checks, c)
		}
	}
	if project.Path != "" {
		checks = append(checks, usageSettingCheck(wd))
	}
	return checks
}

// usageSettingCheck is the line for the usage key of the project file (DESIGN §4.1): the value the usage collector
// reads, which is on when the key is missing. A value that is neither "on" nor "off" is a warning that names the reason,
// since the collector takes it as on. Nothing is written.
func usageSettingCheck(wd string) check {
	setting, err := identity.ResolveUsage(wd)
	switch {
	case err != nil:
		return check{name: "usage", status: "warn", detail: reason(err) + "; the usage collector takes it as usage = \"on\""}
	case setting == identity.UsageOff:
		return check{name: "usage", status: "ok", detail: "usage = \"off\" in the project file: the usage hooks read no transcript and report nothing"}
	}
	return check{name: "usage", status: "ok", detail: "usage = \"on\" (the default when the key is missing): the usage hooks report each session's token counts to the server"}
}

// duplicateHooksCheck is the warning for cairnbook hooks in a settings file while the cairnbook plugin is enabled (D34). The
// plugin carries the same hooks, so each one would run twice. plugin is the settings file that enables the plugin. It
// names every file, from files, that holds a cairnbook hook among found, the project's files and the user's
// ~/.claude/settings.json alike, in the order files gives them, and says to remove those entries. It returns false when
// no file holds one.
func duplicateHooksCheck(found []installedHook, files []settingsFile, plugin string) (check, bool) {
	var paths []string
	for _, f := range files {
		for _, h := range found {
			if h.path == f.path {
				paths = append(paths, f.path)
				break
			}
		}
	}
	if len(paths) == 0 {
		return check{}, false
	}
	list := strings.Join(paths, ", ")
	return check{name: "plugin", status: "warn", detail: "the cairnbook plugin is enabled in " + plugin + ", which carries the cairnbook hooks, but cairnbook hooks are also in " + list + ", so each hook runs twice: remove the cairnbook hook entries from " + list}, true
}

// absentHookLine is the line for a cairnbook hook that no settings file read holds. A missing hook is a warning, and enable
// is the fix. plugin is the settings file that enables the cairnbook plugin, or "" when none does. Then the plugin may carry
// the hook (D34): the line is ok, naming the plugin's hooks file, only when that file carries it, and a warning when it does
// not or could not be read (#230). PreCompact is an operator decision (D15), so its absence is ok, with the same note
// hookLine gives (preCompactNote).
func absentHookLine(h claudeHook, plugin string, carried pluginHooks) check {
	name := h.checkName()
	forUsage := ""
	if h.cmdline == usageCmdline {
		forUsage = " for the usage collector"
	}
	// The note is about the pre-compact hook alone: the usage collector on PreCompact is not an operator decision.
	if h.event == "PreCompact" && h.cmdline != usageCmdline {
		return check{name: name, status: "ok", detail: "not installed in any settings file read; " + preCompactNote}
	}
	if plugin != "" {
		if !carried.read {
			return check{name: name, status: "warn", detail: "not installed in any settings file read; the cairnbook plugin is enabled in " + plugin + ", but its hooks were not read: " + carried.why}
		}
		if ok, lacking := carried.carries(name); !ok {
			return check{name: name, status: "warn", detail: "not installed in any settings file read, and the cairnbook plugin enabled in " + plugin + " does not carry it: " + lacking + " has no " + h.event + " hook" + forUsage + "; update or reinstall the plugin"}
		}
		return check{name: name, status: "ok", detail: "not installed in any settings file read; the cairnbook plugin is enabled in " + plugin + ", and its hooks file " + strings.Join(carried.files, ", ") + " carries it"}
	}
	return check{name: name, status: "warn", detail: "not installed in any settings file read: run cairnbook enable --agent claude-code"}
}

// dryRunChecks runs each cairnbook hook once, in-process, and reports what each printed (dryRunCheck). The hooks read the
// active task and write no file. The server may still create the project's row on the first read, as the hooks do
// (TaskCurrent), so the dry run is not read-only on the server.
func dryRunChecks() []check {
	hooks := dryRunHooks()
	checks := make([]check, 0, len(hooks))
	for _, h := range hooks {
		checks = append(checks, dryRunCheck(h))
	}
	return checks
}

// dryRunHooks is the hook of claudeHooks that the dry run runs for each distinct command: the usage collector is
// registered under five events but is one command, so it runs once, as its first registration.
func dryRunHooks() []claudeHook {
	var hooks []claudeHook
	seen := map[string]bool{}
	for _, h := range claudeHooks {
		if !seen[h.cmdline] {
			seen[h.cmdline] = true
			hooks = append(hooks, h)
		}
	}
	return hooks
}

// dryRunCheck runs one cairnbook hook through the same code its client runs, with stdout and stderr captured, against the
// server the command is configured for. It reports the exit code and the byte count of what the hook printed, and the
// first line of it, folded to one printable line: the rest of the output, the context a hook adds, is not printed. The
// hook exits 0 whatever happens, so any other exit code is a fault. stop must print one JSON object with a systemMessage,
// or nothing, and that is checked. A hook that prints nothing and says why on stderr is a warning, since a hook that
// cannot reach the server prints nothing.
func dryRunCheck(h claudeHook) check {
	arg := strings.TrimPrefix(h.cmdline, "cairnbook hook ")
	if arg == "post-close" || arg == "usage" {
		// post-close reads a task_close event on stdin, and usage reads a hook event. The dry run has none to give, so it
		// hands them an empty object rather than let them wait on doctor's own stdin. It then checks only that the hook
		// runs: usage finds no transcript in an empty event, so it stops before any call, read or write.
		old := hookStdin
		hookStdin = strings.NewReader("{}")
		defer func() { hookStdin = old }()
	}
	var stdout, stderr bytes.Buffer
	code := runHook([]string{arg}, &stdout, &stderr)
	return judgeDryRun(arg, code, stdout.Bytes(), stderr.Bytes())
}

// judgeDryRun is the check for one hook's dry run, given the hook's name, its exit code, and what it printed on each
// stream. session-start, pre-compact and prompt-submit always print their block when they work (prompt-submit unless the
// project sets track = "off"), so printing nothing is a warning, with stderr or without it. stop and pre-tool-use print
// nothing when they have nothing to say, and that is ok when stderr is empty too.
func judgeDryRun(arg string, code int, out, errOut []byte) check {
	status := "ok"
	parts := []string{fmt.Sprintf("%s: exit %d, %d bytes", arg, code, len(out))}
	switch {
	case code != 0:
		status = "fail"
		parts = append(parts, "the hook exits 0 whatever happens, so this exit is a fault")
	case arg == "stop" && len(out) > 0 && stopOutputOK(out):
		parts = append(parts, "valid JSON with systemMessage")
	case arg == "stop" && len(out) > 0:
		status = "fail"
		parts = append(parts, "not one JSON object with a systemMessage")
	case arg == "pre-tool-use" && len(out) > 0 && guardOutputOK(out):
		parts = append(parts, "valid JSON that denies the tool: no task is active and the project sets track = \"enforce\"")
	case arg == "pre-tool-use" && len(out) > 0:
		status = "fail"
		parts = append(parts, "not one JSON object with a PreToolUse deny")
	case arg == "post-close":
		// It runs only after task_close, and the dry run gives it no close, so what it prints is not judged.
		parts = append(parts, "it runs only after task_close; the dry run gives it no close, so only the exit is checked")
		errOut = nil
	case arg == "usage" && len(out) > 0:
		// The collector prints nothing, on success or not: anything on stdout would reach the model or the user.
		status = "fail"
		parts = append(parts, "the usage hook prints nothing, so this output is a fault")
	case arg == "usage":
		// It reports a transcript, and the dry run gives it none, so its stderr (the missing transcript) is not judged.
		parts = append(parts, "it reports a session's transcript; the dry run names none, so only the exit and the empty stdout are checked")
		errOut = nil
	case len(out) == 0 && arg != "stop" && arg != "pre-tool-use":
		status = "warn"
		parts = append(parts, "nothing printed, but the block is always printed when the hook works")
	case len(out) == 0 && len(errOut) > 0:
		status = "warn"
		parts = append(parts, "nothing printed")
	case len(out) == 0:
		parts = append(parts, "nothing printed")
	}
	if len(out) > 0 {
		parts = append(parts, "first line: "+cli.Plain(firstLine(out)))
	}
	if len(errOut) > 0 {
		parts = append(parts, "stderr: "+cli.Plain(firstLine(errOut)))
	}
	return check{name: "dry run", status: status, detail: strings.Join(parts, ", ")}
}

// guardOutputOK reports whether out is one JSON object that denies a tool for PreToolUse with a reason, which is the
// one thing pre-tool-use prints (#299).
func guardOutputOK(out []byte) bool {
	var d guardDecision
	if json.Unmarshal(out, &d) != nil {
		return false
	}
	h := d.HookSpecificOutput
	return h.HookEventName == "PreToolUse" && h.PermissionDecision == "deny" && strings.TrimSpace(h.PermissionDecisionReason) != ""
}

// stopOutputOK reports whether out is one JSON object whose systemMessage is text that is not empty. Claude Code shows
// that message to the user, so it is the one thing a stop hook must print.
func stopOutputOK(out []byte) bool {
	var v struct {
		SystemMessage *string `json:"systemMessage"`
	}
	if json.Unmarshal(bytes.TrimSpace(out), &v) != nil {
		return false
	}
	return v.SystemMessage != nil && *v.SystemMessage != ""
}

// firstLine returns the text of b up to its first line break.
func firstLine(b []byte) string {
	line, _, _ := strings.Cut(string(b), "\n")
	return line
}

// maxSettingsBytes caps the read of one settings file. A settings file is a few kilobytes, so a larger one is not read,
// and the check says so.
const maxSettingsBytes = 1 << 20

// tailRefused ends the message for a settings file that enable refuses as well, so the check says what enable does.
const tailRefused = ": cairnbook enable refuses it and leaves it as it is"

// readSettingsHooks reads the settings file at path and returns each cairnbook hook under the three events. A file that is
// not there has none. A file that cannot be read, or that enable refuses, is an error whose text completes the sentence
// "<path> ...": readSettingsFile gives the reasons for the file itself, and the merge refusals are enable's own. For a
// project file the refusals end by saying enable refuses the file; for the user's file they do not, since enable never
// writes it. Entries that are not shaped as the settings format gives them are not matches, as in enable.
func readSettingsHooks(path string, user bool) ([]installedHook, error) {
	tail := tailRefused
	if user {
		tail = ""
	}
	raw, err := readSettingsFile(path, user)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !json.Valid(raw) {
		return nil, errors.New("is not plain JSON (comments or a syntax error)" + tail)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil || doc == nil {
		return nil, errors.New("is not a JSON object" + tail)
	}
	var byEvent map[string]json.RawMessage
	if hooksRaw, ok := doc["hooks"]; ok {
		if err := json.Unmarshal(hooksRaw, &byEvent); err != nil || byEvent == nil {
			return nil, errors.New(`has a "hooks" key that is not a JSON object` + tail)
		}
	}
	var found []installedHook
	for _, h := range claudeHooks {
		eventRaw, ok := byEvent[h.event]
		if !ok {
			continue
		}
		var entries []json.RawMessage
		if err := json.Unmarshal(eventRaw, &entries); err != nil || entries == nil {
			return nil, fmt.Errorf(`has a "hooks" entry for %s that is not a JSON array%s`, h.event, tail)
		}
		for _, e := range commandEntries(entries, h.cmdline) {
			found = append(found, installedHook{path: path, event: h.event, cmdline: h.cmdline, matcher: e.matcher, notString: e.notString})
		}
	}
	return found, nil
}

// readCheckedFile returns the bytes of the project file at path, which enable merges, or the reason doctor does not read it.
// It is readSettingsFile for a file enable writes: a link is refused, and the refusal says so.
func readCheckedFile(path string) ([]byte, error) {
	return readSettingsFile(path, false)
}

// readSettingsFile returns the bytes of the file at path, or the reason doctor does not read it. The path is looked at with
// Lstat before it is opened, so a symbolic link, a FIFO, a device or a directory is not opened: opening a FIFO or a device
// can block, and a link would take doctor to a file enable does not touch. The open file is checked again, and the read
// stops one byte past the cap, so a file that changes between the two looks is still refused. A file that is not there is
// fs.ErrNotExist, unchanged, so the caller can treat it as having no hooks.
//
// For the user's file (user is set) the path is looked at with Stat instead, so a link is followed to its target, which must
// still be a regular file under the cap. The refusals then carry no note that enable refuses the file. A link that leads to
// nothing is an error that names the link and its target, not fs.ErrNotExist, so the caller warns about it rather than
// reading the file as absent.
func readSettingsFile(path string, user bool) ([]byte, error) {
	tail := tailRefused
	stat := os.Lstat
	if user {
		tail = ""
		stat = os.Stat
	}
	info, err := stat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			// The user's link that leads nowhere is named, so a dotfiles link that is broken does not read as a missing hook with no
			// reason given. A link is named only for the user's file, since a project file that is a link is refused already.
			if user {
				if target, lerr := os.Readlink(path); lerr == nil {
					return nil, fmt.Errorf("is a symbolic link to %s, which does not exist, so doctor reads no hooks from it", target)
				}
			}
			return nil, err
		}
		return nil, fmt.Errorf("could not be read: %w%s", err, tail)
	}
	switch {
	case info.Mode()&fs.ModeSymlink != 0:
		return nil, errors.New("is a symbolic link, which doctor does not follow" + tail)
	case !info.Mode().IsRegular():
		return nil, errors.New("is not a regular file" + tail)
	case info.Size() > maxSettingsBytes:
		return nil, fmt.Errorf("is larger than %d bytes, so doctor does not read it", maxSettingsBytes)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("could not be read: %w%s", err, tail)
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("could not be read: %w%s", err, tail)
	}
	if !opened.Mode().IsRegular() {
		return nil, errors.New("is not a regular file" + tail)
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxSettingsBytes+1))
	if err != nil {
		return nil, fmt.Errorf("could not be read: %w%s", err, tail)
	}
	if len(raw) > maxSettingsBytes {
		return nil, fmt.Errorf("is larger than %d bytes, so doctor does not read it", maxSettingsBytes)
	}
	return raw, nil
}

// hookLine is the line for one cairnbook hook found in a settings file. A SessionStart hook whose matcher does not name
// compact is a warning, since compact is what carries a task across /compact, and enable leaves an existing entry as
// it is, so the matcher has to be edited by hand. A PreCompact hook's line carries preCompactNote: what the hooks
// reference says its output does, and that keeping it is an operator decision. The usage collector's lines are named
// "usage <event>" (hookCheckName) and carry no such note.
func hookLine(f installedHook) check {
	where := "installed in " + f.path + ", "
	name := hookCheckName(f.event, f.cmdline)
	matcher := "no matcher"
	if f.matcher != "" {
		matcher = "matcher " + shownMatcher(f.matcher)
	}
	switch {
	case f.notString:
		return check{name: name, status: "warn", detail: where + "its matcher is not a string, so doctor cannot read it: edit the entry by hand, since enable leaves an existing entry as it is"}
	case f.event == "SessionStart" && !coversCompact(f.matcher):
		return check{name: name, status: "warn", detail: where + "matcher " + shownMatcher(f.matcher) + " does not name compact, so the task is not carried across /compact: edit the matcher to startup|resume|clear|compact, since enable leaves an existing entry as it is"}
	case f.event == "PreCompact" && f.cmdline != usageCmdline:
		return check{name: name, status: "ok", detail: where + matcher + "; " + preCompactNote}
	}
	return check{name: name, status: "ok", detail: where + matcher}
}

// coversCompact reports whether a session-start matcher lets the hook run after /compact. A matcher that is omitted, or
// is "" or "*", matches every source. A matcher made only of names, with | or , between them, matches the names it
// lists. Any other matcher is a pattern doctor does not evaluate, so it does not count as covering compact.
func coversCompact(matcher string) bool {
	if matcher == "" || matcher == "*" {
		return true
	}
	for _, r := range matcher {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' || r == ' ' || r == ',' || r == '|') {
			return false
		}
	}
	for _, name := range strings.FieldsFunc(matcher, func(r rune) bool { return r == '|' || r == ',' }) {
		if strings.TrimSpace(name) == "compact" {
			return true
		}
	}
	return false
}
