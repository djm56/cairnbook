package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// envPluginCacheDir moves Claude Code's plugins root away from ~/.claude/plugins, as the Claude Code plugin docs give it.
const envPluginCacheDir = "CLAUDE_CODE_PLUGIN_CACHE_DIR"

// installedPluginsFile is the file under the plugins root in which Claude Code records each installed plugin, with its
// scope, installPath and version. The docs name those three fields and give no fuller format, so it is read loosely.
const installedPluginsFile = "installed_plugins.json"

// pluginHooks is what doctor learned about the hooks the enabled cairnbook plugin carries. When read is set, files holds the
// hooks/hooks.json of each recorded install, and carried says, for each file, which hooks it holds, each named as
// claudeHook.checkName names it (the event, or "usage <event>" for the usage collector). When it
// is not set, why says why the hooks could not be read, as a phrase that completes "the plugin's hooks were not read: ".
type pluginHooks struct {
	read    bool
	files   []string
	carried map[string]map[string]bool
	why     string
}

// carries reports whether every recorded install's hooks file holds the cairnbook hook called name (claudeHook.checkName),
// and, when one does not, the first file that lacks it.
func (p pluginHooks) carries(name string) (bool, string) {
	for _, f := range p.files {
		if !p.carried[f][name] {
			return false, f
		}
	}
	return true, ""
}

// pluginsRoot is the directory Claude Code keeps its plugins in: CLAUDE_CODE_PLUGIN_CACHE_DIR when it is set, else
// ~/.claude/plugins.
func pluginsRoot() (string, error) {
	if dir := strings.TrimSpace(os.Getenv(envPluginCacheDir)); dir != "" {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".claude", "plugins"), nil
}

// readPluginHooks finds the installed cairnbook plugin and reads the hooks its hooks/hooks.json carries (#230). It reads
// installed_plugins.json under the plugins root, takes the installPath of every install whose id is pluginName at some
// marketplace, and reads each one's hooks/hooks.json. A plugin loaded with --plugin-dir is not recorded there, so it is
// not found. Files are read as the user's own: a link is followed, and the target must be a regular file under the size
// cap. Nothing is written.
func readPluginHooks() pluginHooks {
	root, err := pluginsRoot()
	if err != nil {
		return pluginHooks{why: "no home directory to find Claude Code's plugins in"}
	}
	record := filepath.Join(root, installedPluginsFile)
	raw, err := readSettingsFile(record, true)
	if errors.Is(err, fs.ErrNotExist) {
		return pluginHooks{why: record + " does not exist, so no install is recorded (a plugin loaded with --plugin-dir is not)"}
	}
	if err != nil {
		return pluginHooks{why: record + " " + err.Error()}
	}
	paths, err := pluginInstallPaths(raw, pluginName)
	if err != nil {
		return pluginHooks{why: record + " " + err.Error()}
	}
	if len(paths) == 0 {
		return pluginHooks{why: record + " records no install of " + pluginName + " (a plugin loaded with --plugin-dir is not recorded)"}
	}
	p := pluginHooks{read: true, carried: map[string]map[string]bool{}}
	for _, dir := range paths {
		file := filepath.Join(dir, "hooks", "hooks.json")
		events, err := pluginHookEvents(file)
		if err != nil {
			return pluginHooks{why: err.Error()}
		}
		p.files = append(p.files, file)
		p.carried[file] = events
	}
	return p
}

// pluginInstallPaths returns the installPath of every install recorded in raw, the bytes of installed_plugins.json, whose
// id's part before the last "@" is plugin. Each id's value may be one install object or an array of them, since the docs
// give no fuller format. An install with no installPath string is skipped. raw that is not a JSON object with a "plugins"
// object is an error whose text completes "<path> ...".
func pluginInstallPaths(raw []byte, plugin string) ([]string, error) {
	var doc struct {
		Plugins map[string]json.RawMessage `json:"plugins"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil || doc.Plugins == nil {
		return nil, errors.New(`is not a JSON object with a "plugins" object`)
	}
	type install struct {
		InstallPath any `json:"installPath"`
	}
	var paths []string
	for id, value := range doc.Plugins {
		at := strings.LastIndex(id, "@")
		if at < 0 || id[:at] != plugin {
			continue
		}
		var many []install
		if json.Unmarshal(value, &many) != nil {
			var one install
			if json.Unmarshal(value, &one) != nil {
				continue
			}
			many = []install{one}
		}
		for _, in := range many {
			if s, ok := in.InstallPath.(string); ok && s != "" {
				paths = append(paths, s)
			}
		}
	}
	return paths, nil
}

// pluginHookEvents reads the plugin's hooks file at path and returns the hooks, among claudeHooks, that it holds, each
// keyed by its checkName. A plugin hook runs the launcher, as "${CLAUDE_PLUGIN_ROOT}"/bin/cairnbook-launch hook <verb>, so a
// command counts when it ends with "cairnbook-launch hook <verb>" for the hook's verb, under the hook's event. The file
// must hold a top-level "hooks" object, which Claude Code requires. An error names the file.
func pluginHookEvents(path string) (map[string]bool, error) {
	raw, err := readSettingsFile(path, true)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("the plugin's hooks file %s does not exist", path)
	}
	if err != nil {
		return nil, fmt.Errorf("the plugin's hooks file %s %s", path, err.Error())
	}
	var doc struct {
		Hooks map[string][]json.RawMessage `json:"hooks"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil || doc.Hooks == nil {
		return nil, fmt.Errorf(`the plugin's hooks file %s is not a JSON object with a "hooks" object`, path)
	}
	events := map[string]bool{}
	for _, h := range claudeHooks {
		verb := strings.TrimPrefix(h.cmdline, "cairnbook ")
		for _, raw := range doc.Hooks[h.event] {
			var entry struct {
				Hooks []struct {
					Command any `json:"command"`
				} `json:"hooks"`
			}
			if json.Unmarshal(raw, &entry) != nil {
				continue
			}
			for _, handler := range entry.Hooks {
				if s, ok := handler.Command.(string); ok && strings.HasSuffix(s, "cairnbook-launch "+verb) {
					events[h.checkName()] = true
				}
			}
		}
	}
	return events, nil
}
