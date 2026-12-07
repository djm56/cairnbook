package mcp_test

import (
	"context"
	"encoding/json"
	"os"
	"regexp"
	"testing"

	"github.com/djm56/cairnbook/internal/core"
)

// exampleAgentName matches a real-looking agent name offered as an example: "main", or "such as" followed by a bare
// word. The live check (#26) showed models copying the example name into every write, so an example is a placeholder
// in angle brackets, such as <your-agent-name>, never a name a model could pass as its own (#233).
var exampleAgentName = regexp.MustCompile(`\bmain\b|such as [a-z]`)

// TestAgentExamplesArePlaceholders checks that no tool's description of its agent argument offers a real-looking
// name, read over the protocol, and that wiki/MCP-Tools.md does not either (#233).
func TestAgentExamplesArePlaceholders(t *testing.T) {
	cs := connect(t, core.Unimplemented{}, acme)
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	for _, tool := range res.Tools {
		raw, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatalf("%s: marshal the schema: %v", tool.Name, err)
		}
		var schema struct {
			Properties map[string]struct {
				Description string `json:"description"`
			} `json:"properties"`
		}
		if err := json.Unmarshal(raw, &schema); err != nil {
			t.Fatalf("%s: read the schema: %v", tool.Name, err)
		}
		agent, ok := schema.Properties["agent"]
		if ok && exampleAgentName.MatchString(agent.Description) {
			t.Errorf("%s: the agent argument's description offers a name a model could copy: %q", tool.Name, agent.Description)
		}
	}

	page, err := os.ReadFile(mcpToolsPage)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range regexp.MustCompile(`"agent": "main"|such as .main.`).FindAll(page, -1) {
		t.Errorf("wiki/MCP-Tools.md offers main as the agent name: %s", bad)
	}
}
