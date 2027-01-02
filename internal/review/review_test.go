package review

import (
	"encoding/json"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// commandFile is the plugin command that carries the rubric for an agent in a session, relative
// to this package.
const commandFile = "../../plugins/claude-code/commands/review-learnings.md"

// verdictLine matches a verdict bullet, "- **<word>**: ", and captures the word.
var verdictLine = regexp.MustCompile(`^- \*\*([a-z]+)\*\*: `)

// trimmedLines splits text into lines with the white space at each edge removed and the empty
// lines dropped, so the plugin's indentation under a numbered step does not count as a difference.
func trimmedLines(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}

// containsRun reports whether run appears in lines as consecutive entries.
func containsRun(lines, run []string) bool {
	for i := 0; i+len(run) <= len(lines); i++ {
		if slices.Equal(lines[i:i+len(run)], run) {
			return true
		}
	}
	return false
}

// readCommand returns the plugin command's lines, trimmed and without the empty ones.
func readCommand(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile(commandFile)
	if err != nil {
		t.Fatal(err)
	}
	return trimmedLines(string(raw))
}

// ruleLine matches a rule bullet, "- Rule: ", the shape of the rubric's rules that are not verdicts
// (what to cite, how long a reason may be).
var ruleLine = regexp.MustCompile(`^- Rule: `)

// shapedLines returns the lines of lines that match re, in order.
func shapedLines(lines []string, re *regexp.Regexp) []string {
	var out []string
	for _, line := range lines {
		if re.MatchString(line) {
			out = append(out, line)
		}
	}
	return out
}

// rubricBlocks splits Rubric into its blocks: runs of lines with no blank line between them. The
// verdict bullets are one block and the rule bullets another.
func rubricBlocks() [][]string {
	var blocks [][]string
	for _, chunk := range strings.Split(Rubric, "\n\n") {
		if lines := trimmedLines(chunk); len(lines) > 0 {
			blocks = append(blocks, lines)
		}
	}
	return blocks
}

// TestRubricIsInThePluginCommand checks that the plugin's /review-learnings command carries
// every block of Rubric, each in order and word for word (indentation aside), as consecutive
// lines. A block is a run of lines with no blank line in rubric.md, so the verdict bullets and the
// rule bullets may sit apart in the command. It fails when a rubric line is edited in one copy
// only. It does not check the rest of the command; TestPluginHasNoOtherVerdictLine covers a
// bullet added to the command alone.
func TestRubricIsInThePluginCommand(t *testing.T) {
	blocks := rubricBlocks()
	if len(blocks) != 2 {
		t.Fatalf("the rubric has %d blocks, want the verdict bullets and the rule bullets", len(blocks))
	}
	command := readCommand(t)
	for _, block := range blocks {
		if !containsRun(command, block) {
			t.Errorf("%s does not carry this part of internal/review/rubric.md word for word:\n%s", commandFile, strings.Join(block, "\n"))
		}
	}
}

// TestPluginHasNoOtherVerdictLine checks that the verdict bullets anywhere in the plugin command
// are exactly the rubric's, in order, and so are its "- Rule: " bullets, so a verdict or a rule
// added to the command alone (after the rubric or elsewhere in the file) fails. It reads only
// lines of those two shapes; a rule written in another shape is not checked.
func TestPluginHasNoOtherVerdictLine(t *testing.T) {
	command, rubric := readCommand(t), trimmedLines(Rubric)
	for _, shape := range []*regexp.Regexp{verdictLine, ruleLine} {
		got, want := shapedLines(command, shape), shapedLines(rubric, shape)
		if len(want) == 0 {
			t.Errorf("the rubric has no line of the shape %s", shape)
		}
		if !slices.Equal(got, want) {
			t.Errorf("the %s lines in %s differ from rubric.md\ncommand:\n%s\nrubric:\n%s",
				shape, commandFile, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
}

// jsonTags returns the sorted json field names of struct type typ, read by reflection.
func jsonTags(typ reflect.Type) []string {
	var tags []string
	for i := 0; i < typ.NumField(); i++ {
		if name, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ","); name != "" && name != "-" {
			tags = append(tags, name)
		}
	}
	slices.Sort(tags)
	return tags
}

// TestOutputSchemaIsOneDocument checks that the output schema is JSON and that its properties
// equal the json tags of Output, Entry and Cites, read by reflection, so a field added to a Go
// type and not to the schema, or the reverse, fails. It also pins which fields are required:
// all of them, except superseded_by, which may be absent or null; for a directive proposal, all
// except role, and directive_proposals itself is optional. The verdict list and the reason
// length are checked against core in internal/core, which this package cannot import.
func TestOutputSchemaIsOneDocument(t *testing.T) {
	// object is the part of a schema object this test reads. Properties stay raw so that a
	// property can be read as an object in turn.
	type object struct {
		Required   []string                   `json:"required"`
		Properties map[string]json.RawMessage `json:"properties"`
	}
	var top struct {
		object
		Defs struct {
			Entry    object `json:"entry"`
			Proposal object `json:"proposal"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal([]byte(OutputSchema), &top); err != nil {
		t.Fatalf("the output schema is not JSON: %v", err)
	}
	var cites object
	if err := json.Unmarshal(top.Defs.Entry.Properties["cites"], &cites); err != nil {
		t.Fatalf("the entry's cites property is not a schema object: %v", err)
	}
	var evidence object
	if err := json.Unmarshal(top.Defs.Proposal.Properties["evidence"], &evidence); err != nil {
		t.Fatalf("the proposal's evidence property is not a schema object: %v", err)
	}
	check := func(what string, o object, typ reflect.Type, wantRequired []string) {
		t.Helper()
		var got []string
		for k := range o.Properties {
			got = append(got, k)
		}
		slices.Sort(got)
		if want := jsonTags(typ); !slices.Equal(got, want) {
			t.Errorf("%s: schema properties %v, json tags of %s %v", what, got, typ.Name(), want)
		}
		slices.Sort(o.Required)
		if !slices.Equal(o.Required, wantRequired) {
			t.Errorf("%s: required %v, want %v", what, o.Required, wantRequired)
		}
	}
	check("output", top.object, reflect.TypeOf(Output{}), []string{"entries"})
	check("entry", top.Defs.Entry, reflect.TypeOf(Entry{}), []string{"cites", "learning_id", "reason", "verdict"})
	check("cites", cites, reflect.TypeOf(Cites{}), []string{"directives", "learnings", "tasks"})
	check("proposal", top.Defs.Proposal, reflect.TypeOf(Proposal{}),
		[]string{"applies_when", "evidence", "rationale", "reviewer_check", "rule", "scope", "title"})
	check("proposal evidence", evidence, reflect.TypeOf(ProposalEvidence{}), []string{"learnings", "tasks"})
}

// TestRubricNamesOnlySchemaFields checks that every proposal field the rubric's text-budget rule
// names is a property of the schema's proposal. The schema allows no other key and core refuses a
// reply that carries one, so a rule that invited a field the schema lacks (an example) would
// make a model that obeys it lose its whole reply.
func TestRubricNamesOnlySchemaFields(t *testing.T) {
	var s struct {
		Defs struct {
			Proposal struct {
				Properties map[string]json.RawMessage `json:"properties"`
			} `json:"proposal"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal([]byte(OutputSchema), &s); err != nil {
		t.Fatalf("the output schema is not JSON: %v", err)
	}
	const start, end = "a directive proposal's ", " are at most"
	var rule string
	for _, line := range trimmedLines(Rubric) {
		if strings.Contains(line, start+"title,") {
			rule = line
		}
	}
	if rule == "" {
		t.Fatal("the rubric has no rule that gives the proposal's text budget")
	}
	list, _, _ := strings.Cut(rule[strings.Index(rule, start)+len(start):], end)
	names := strings.FieldsFunc(list, func(r rune) bool { return r == ',' || r == ' ' })
	for _, name := range names {
		if name == "and" {
			continue
		}
		if _, ok := s.Defs.Proposal.Properties[name]; !ok {
			t.Errorf("the rubric names %q as a proposal field, but the schema has no such property", name)
		}
	}
	if len(names) < 5 {
		t.Errorf("read %v from the budget rule, want its five fields", names)
	}
}

// TestNewDirectiveRequestIsFramedForDirectives checks that a directive request carries the directive rubric, the
// directive schema and the flag, that its system text names directives and not learnings and holds both the rubric
// and the schema, and that a learning request is framed as before (PLAN M6.8 item 7).
func TestNewDirectiveRequestIsFramedForDirectives(t *testing.T) {
	r := NewDirectiveRequest("input")
	if !r.Directives || r.Rubric != DirectiveRubric || r.Schema != DirectiveOutputSchema || r.Input != "input" {
		t.Errorf("request %+v does not carry the directive rubric, schema and flag", r)
	}
	system, user := Prompt(r)
	if user != "input" || !strings.Contains(system, DirectiveRubric) || !strings.Contains(system, DirectiveOutputSchema) ||
		!strings.Contains(system, "directives in force") || strings.Contains(system, "proposed learnings") {
		t.Errorf("the directive system text is wrong: %.120s", system)
	}
	learning, _ := Prompt(NewRequest("input"))
	if !strings.Contains(learning, "proposed learnings") || strings.Contains(learning, "directives in force of") {
		t.Errorf("the learning system text changed: %.120s", learning)
	}
}

// TestNewRequestCarriesTheRubricAndSchema checks that a request holds the embedded rubric and
// schema and the caller's input, which is what a provider is given.
func TestNewRequestCarriesTheRubricAndSchema(t *testing.T) {
	r := NewRequest("input")
	if r.Rubric != Rubric || r.Schema != OutputSchema || r.Input != "input" {
		t.Errorf("request %+v does not carry the rubric, the schema and the input", r)
	}
}
