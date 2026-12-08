package plugincheck

import (
	"context"
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/djm56/cairnbook/internal/core"
	cairnbookmcp "github.com/djm56/cairnbook/internal/mcp"
)

// skillFile is the cairnbook skill of the plugin, relative to this package.
const skillFile = pluginDir + "/skills/cairnbook/SKILL.md"

// skillNotArguments are the names the skill writes in backticks that are neither a tool nor a field of any tool's
// InputSchema: the fields of a refused close (missing, active_steps). Every argument name is checked against the schemas
// the server lists (schemaFields), so this list holds no argument and needs no edit when a tool gains a field (#232).
var skillNotArguments = []string{"active_steps", "missing"}

// skillTools are the tools the task loop and the close and insert instructions depend on. The skill must name each one.
var skillTools = []string{
	"directive_list", "event_log", "learning_add", "recall", "step_add", "step_update", "task_close", "task_current", "task_start",
}

// backtickName matches a backticked lowercase name, such as `task_current`. A name with a hyphen or a capital is not one.
var backtickName = regexp.MustCompile("`([a-z][a-z_]*)`")

// jsonToolName matches the "name" of a tool call in an example.
var jsonToolName = regexp.MustCompile(`"name": "([a-z][a-z_]*)"`)

// readSkill returns the text of the skill.
func readSkill(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(skillFile)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// frontValue returns the value of the key line in the frontmatter text front, with the key and the colon removed.
func frontValue(front, key string) string {
	for _, line := range strings.Split(front, "\n") {
		if rest, ok := strings.CutPrefix(line, key+":"); ok {
			return strings.TrimSpace(rest)
		}
	}
	return ""
}

// TestSkillFrontmatter checks the frontmatter the skills docs require: the file opens with the --- line, the name is cairnbook
// (the directory name), the description is present, is one line, is within the 1,536 characters the skill listing keeps,
// and has no angle brackets, which the docs say show escaped. The skill is under 500 lines, as the docs advise.
func TestSkillFrontmatter(t *testing.T) {
	raw := readSkill(t)
	front, body, ok := splitFrontmatter(raw)
	if !ok {
		t.Fatalf("%s has no frontmatter between --- lines", skillFile)
	}
	if name := frontValue(front, "name"); name != "cairnbook" {
		t.Errorf("name is %q, want cairnbook", name)
	}
	desc := frontValue(front, "description")
	switch {
	case desc == "":
		t.Errorf("description is empty; Claude Code loads the skill from it")
	case utf8.RuneCountInString(desc) > 1536:
		t.Errorf("description is %d characters, want at most 1536", utf8.RuneCountInString(desc))
	case strings.ContainsAny(desc, "<>"):
		t.Errorf("description holds an angle bracket, which the docs say to avoid")
	}
	if body == "" {
		t.Errorf("the skill has no text after its frontmatter")
	}
	if n := strings.Count(raw, "\n"); n >= 500 {
		t.Errorf("%s is %d lines, want under 500", skillFile, n)
	}
}

// skillNames returns the tool and argument names the skill cites: each backticked lowercase name outside a code fence, and
// each "name" value in a fenced example. Each name is listed once, in the order the skill gives it.
func skillNames(body string) []string {
	var names []string
	seen := map[string]bool{}
	add := func(name string) {
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	inFence := false
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			inFence = !inFence
			continue
		}
		if inFence {
			for _, m := range jsonToolName.FindAllStringSubmatch(line, -1) {
				add(m[1])
			}
			continue
		}
		for _, m := range backtickName.FindAllStringSubmatch(line, -1) {
			add(m[1])
		}
	}
	return names
}

// registeredTools returns the tools the cairnbook MCP server lists, with their input schemas, read over the protocol with an
// in-memory transport, as the MCP-Tools drift test reads them (internal/mcp/docs_drift_test.go).
func registeredTools(t *testing.T) []*mcpsdk.Tool {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	serverT, clientT := mcpsdk.NewInMemoryTransports()
	srv := cairnbookmcp.New(core.Unimplemented{}, cairnbookmcp.Project{Name: "acme-api"}, "test")
	go func() { _ = srv.Run(ctx, serverT) }()

	mc := mcpsdk.NewClient(&mcpsdk.Implementation{Name: "plugincheck", Version: "0"}, nil)
	cs, err := mc.Connect(ctx, clientT, nil)
	if err != nil {
		t.Fatalf("connect the MCP client: %v", err)
	}
	t.Cleanup(func() { cs.Close() })
	res, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	return res.Tools
}

// toolSchema is the part of a tool's InputSchema the skill test reads: its required fields, and its properties, each of
// which may hold properties of its own or, for an array, an items schema with properties.
type toolSchema struct {
	Required   []string               `json:"required"`
	Properties map[string]*toolSchema `json:"properties"`
	Items      *toolSchema            `json:"items"`
}

// schemaOf decodes a tool's InputSchema, as the server lists it, into a toolSchema.
func schemaOf(t *testing.T, tool *mcpsdk.Tool) toolSchema {
	t.Helper()
	raw, err := json.Marshal(tool.InputSchema)
	if err != nil {
		t.Fatalf("%s: encode the input schema: %v", tool.Name, err)
	}
	var s toolSchema
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatalf("%s: decode the input schema: %v", tool.Name, err)
	}
	return s
}

// collectFields adds every property name in s to fields, at any depth: nested objects such as step's number and id, and the
// items of arrays such as task_close's criteria, lessons and mistakes.
func collectFields(s *toolSchema, fields map[string]bool) {
	if s == nil {
		return
	}
	for name, prop := range s.Properties {
		fields[name] = true
		collectFields(prop, fields)
	}
	collectFields(s.Items, fields)
}

// schemaFields returns every field name in the input schemas of tools.
func schemaFields(t *testing.T, tools []*mcpsdk.Tool) map[string]bool {
	t.Helper()
	fields := map[string]bool{}
	for _, tool := range tools {
		s := schemaOf(t, tool)
		collectFields(&s, fields)
	}
	return fields
}

// toolNames returns the names of tools.
func toolNames(tools []*mcpsdk.Tool) []string {
	names := make([]string, 0, len(tools))
	for _, tool := range tools {
		names = append(names, tool.Name)
	}
	return names
}

// TestSkillNamesOnlyRegisteredTools checks that the skill can only name tools the server registers, so it cannot drift from
// the server. Every name it cites is a registered tool or a field of a tool's input schema, the loop's tools are all named, and the skill
// states no MCP prefix: the prefix is confirmed in a live session (issue #26), not here.
func TestSkillNamesOnlyRegisteredTools(t *testing.T) {
	tools := registeredTools(t)
	registered := toolNames(tools)
	fields := schemaFields(t, tools)
	_, body, ok := splitFrontmatter(readSkill(t))
	if !ok {
		t.Fatalf("%s has no frontmatter", skillFile)
	}
	names := skillNames(body)

	var unknown []string
	for _, name := range names {
		if !slices.Contains(registered, name) && !fields[name] && !slices.Contains(skillNotArguments, name) {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) > 0 {
		t.Errorf("the skill names %s, which is neither a registered tool nor a field of any tool's input schema", strings.Join(unknown, ", "))
	}
	for _, want := range skillTools {
		if !slices.Contains(names, want) {
			t.Errorf("the skill does not name the tool %s", want)
		}
		if !slices.Contains(registered, want) {
			t.Errorf("the server does not register %s, which the skill's task loop names", want)
		}
	}
	if strings.Contains(body, "mcp__") {
		t.Errorf("the skill states an MCP tool prefix; the prefix is not confirmed until the live check (issue #26)")
	}
}

// skillSentences returns the sentences of body outside code fences. A sentence ends at a full stop followed by a space or
// the line's end; a list item or a line is never joined to the next.
func skillSentences(body string) []string {
	var out []string
	inFence := false
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		for _, s := range strings.Split(line, ". ") {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

// TestSkillNamesEachRequiredField checks the skill against each tool's InputSchema (#232): for each tool the task loop names
// (skillTools), one sentence that names the tool also names every field its schema requires, except agent. agent is
// required by every write, and the skill names it once for all of them, which the test checks too. So a field a tool comes
// to require fails here until the skill names it, with no list to edit.
func TestSkillNamesEachRequiredField(t *testing.T) {
	tools := registeredTools(t)
	_, body, ok := splitFrontmatter(readSkill(t))
	if !ok {
		t.Fatalf("%s has no frontmatter", skillFile)
	}
	sentences := skillSentences(body)
	for _, tool := range tools {
		if !slices.Contains(skillTools, tool.Name) {
			continue
		}
		var required []string
		for _, f := range schemaOf(t, tool).Required {
			if f != "agent" {
				required = append(required, f)
			}
		}
		if len(required) == 0 {
			continue
		}
		covered := false
		for _, s := range sentences {
			if !strings.Contains(s, "`"+tool.Name+"`") {
				continue
			}
			all := true
			for _, f := range required {
				if !strings.Contains(s, "`"+f+"`") {
					all = false
					break
				}
			}
			if all {
				covered = true
				break
			}
		}
		if !covered {
			t.Errorf("no sentence of the skill names %s with all the fields its schema requires: %s", tool.Name, strings.Join(required, ", "))
		}
	}
	if !strings.Contains(body, "Pass your own name as `agent` on every write") {
		t.Errorf("the skill does not say to pass agent on every write, which every write's schema requires")
	}
}

// TestSkillStatesTheLearningRules checks the rules that keep learnings worth deciding on (#304): one fact each, still
// true after the task, work still to do kept out, a check of directives and learnings first, and lessons that repeat
// across tasks raised as a learning that names every task. The server's instructions carry the short form.
func TestSkillStatesTheLearningRules(t *testing.T) {
	_, body, ok := splitFrontmatter(readSkill(t))
	if !ok {
		t.Fatalf("%s has no frontmatter", skillFile)
	}
	for _, want := range []string{
		"**One fact per learning.**",
		"**A finding must still be true after your task.**",
		"**Work still to do is not a learning.**",
		"**Check before you propose.**",
		"`directive_list`",
		"`learning_list`",
		"**Raise lessons that repeat.**",
		"name every task it came from in `rationale`",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the skill's learnings section lacks %q", want)
		}
	}
	for _, want := range []string{"one fact", "still true after your task", "close summary", "directive_list and learning_list first", "naming every task it came from"} {
		if !strings.Contains(cairnbookmcp.Instructions, want) {
			t.Errorf("the server instructions lack %q", want)
		}
	}
}
