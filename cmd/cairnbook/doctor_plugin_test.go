package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// shippedPluginHooks is the hooks file the plugin ships, plugins/claude-code/hooks/hooks.json, so the tests check doctor
// against the real file.
func shippedPluginHooks(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "plugins", "claude-code", "hooks", "hooks.json"))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// installPlugin records an install of the cairnbook plugin as Claude Code does, and returns its hooks file's path. The
// plugins root is ~/.claude/plugins under the test's home, or root when it is not "". record, when not "", replaces the
// installed_plugins.json written; it may name the install with %s. hooks is the content of the install's hooks/hooks.json;
// "" writes none.
func installPlugin(t *testing.T, root, hooks string) string {
	t.Helper()
	return installPluginWith(t, root, `{"version":2,"plugins":{"cairnbook@cairnbook":[{"scope":"user","installPath":%q,"version":"0.1.0"}]}}`, hooks)
}

// installPluginWith is installPlugin with the installed_plugins.json given as a format with one %q, the install path.
func installPluginWith(t *testing.T, root, record, hooks string) string {
	t.Helper()
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			t.Fatal(err)
		}
		// The home must be the test's own, set up by agentProject first, so nothing is written to a real ~/.claude.
		if !strings.HasPrefix(home, os.TempDir()) {
			t.Fatalf("installPlugin needs the test's temporary home; HOME is %s: call agentProject first", home)
		}
		root = filepath.Join(home, ".claude", "plugins")
	}
	install := filepath.Join(root, "cache", "cairnbook", "cairnbook", "0.1.0")
	if err := os.MkdirAll(filepath.Join(install, "hooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	hooksPath := filepath.Join(install, "hooks", "hooks.json")
	if hooks != "" {
		if err := os.WriteFile(hooksPath, []byte(hooks), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	quoted := strings.ReplaceAll(record, "%q", `"`+filepath.ToSlash(install)+`"`)
	if err := os.WriteFile(filepath.Join(root, installedPluginsFile), []byte(quoted), 0o644); err != nil {
		t.Fatal(err)
	}
	return hooksPath
}

// enabledPluginChecks sets up the project and the test's home, runs install there, enables the cairnbook plugin in the
// user's settings, with no hook in any settings file, and returns the --agent claude-code checks and the settings file.
func enabledPluginChecks(t *testing.T, install func(t *testing.T)) ([]check, string) {
	t.Helper()
	dir := agentProject(t)
	install(t)
	user := userSettings(t)
	writeSettings(t, user, pluginEnabled)
	return claudeCodeChecks(dir), user
}

// TestDoctorAgentPluginHooksFileLacksAHook checks #230: an enabled plugin whose installed hooks file has no Stop hook is a
// Stop warning naming that file, while SessionStart, which the file carries, stays ok.
func TestDoctorAgentPluginHooksFileLacksAHook(t *testing.T) {
	var hooks string
	checks, user := enabledPluginChecks(t, func(t *testing.T) {
		hooks = installPlugin(t, "", `{"hooks":{"SessionStart":[{"matcher":"startup|resume|clear|compact","hooks":[{"type":"command","command":"\"${CLAUDE_PLUGIN_ROOT}\"/bin/cairnbook-launch hook session-start"}]}]}}`)
	})
	want := "not installed in any settings file read, and the cairnbook plugin enabled in " + user + " does not carry it: " + hooks + " has no Stop hook; update or reinstall the plugin"
	if c := checkNamed(checks, "Stop"); c == nil || c.status != "warn" || c.detail != want {
		t.Errorf("Stop is %v, want warn %q", c, want)
	}
	if c := checkNamed(checks, "SessionStart"); c == nil || c.status != "ok" {
		t.Errorf("SessionStart is %v, want ok: the hooks file carries it", c)
	}
}

// TestDoctorAgentPluginHooksNotRead checks #230 for each reason the plugin's hooks cannot be read: no install record (as
// with --plugin-dir), a record with no cairnbook install, a missing hooks file, and a hooks file without the "hooks"
// wrapper Claude Code requires. Each makes SessionStart and Stop warnings that say why, never ok. A warning does not fail.
func TestDoctorAgentPluginHooksNotRead(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T)
		why   string
	}{
		{"no record", func(t *testing.T) {}, "installed_plugins.json does not exist, so no install is recorded (a plugin loaded with --plugin-dir is not)"},
		{"another plugin only", func(t *testing.T) {
			installPluginWith(t, "", `{"version":2,"plugins":{"other@cairnbook":[{"installPath":%q}]}}`, shippedPluginHooks(t))
		}, "installed_plugins.json records no install of cairnbook"},
		{"no hooks file", func(t *testing.T) { installPlugin(t, "", "") }, "hooks.json does not exist"},
		{"no hooks wrapper", func(t *testing.T) {
			installPlugin(t, "", `{"Stop":[{"hooks":[{"type":"command","command":"cairnbook-launch hook stop"}]}]}`)
		}, `is not a JSON object with a "hooks" object`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			checks, user := enabledPluginChecks(t, tc.setup)
			for _, event := range []string{"SessionStart", "Stop"} {
				c := checkNamed(checks, event)
				if c == nil || c.status != "warn" || !strings.Contains(c.detail, "the cairnbook plugin is enabled in "+user+", but its hooks were not read: ") || !strings.Contains(c.detail, tc.why) {
					t.Errorf("%s is %v, want a warning that the hooks were not read, saying %q", event, c, tc.why)
				}
			}
			if anyFailed(checks) {
				t.Errorf("an unread plugin hooks file failed the check: %v", checks)
			}
		})
	}
}

// TestDoctorAgentPluginRecordForms checks that installed_plugins.json is read in both shapes an id's value may take, an
// array of installs or one install object, and that CLAUDE_CODE_PLUGIN_CACHE_DIR moves the plugins root.
func TestDoctorAgentPluginRecordForms(t *testing.T) {
	cases := map[string]string{
		"array":  `{"version":2,"plugins":{"cairnbook@cairnbook":[{"scope":"user","installPath":%q}]}}`,
		"object": `{"version":1,"plugins":{"cairnbook@some-marketplace":{"installPath":%q,"version":"0.1.0"}}}`,
	}
	for name, record := range cases {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			t.Setenv(envPluginCacheDir, root)
			var hooks string
			checks, _ := enabledPluginChecks(t, func(t *testing.T) { hooks = installPluginWith(t, root, record, shippedPluginHooks(t)) })
			for _, event := range []string{"SessionStart", "Stop"} {
				if c := checkNamed(checks, event); c == nil || c.status != "ok" || !strings.Contains(c.detail, hooks) {
					t.Errorf("%s is %v, want ok naming %s", event, c, hooks)
				}
			}
		})
	}
}
