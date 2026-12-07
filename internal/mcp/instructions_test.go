package mcp_test

import (
	"strings"
	"testing"

	"github.com/djm56/cairnbook/internal/core"
	cairnbookmcp "github.com/djm56/cairnbook/internal/mcp"
)

// TestServerSendsTheTaskLoopAsInstructions checks that the initialize result carries the instructions, which Claude
// Code loads at session start, so the task loop is followed with no prompt that asks for it (#299). Claude Code caps
// server instructions at 4,096 characters, so the text stays under half of that, and it names every call of the loop.
func TestServerSendsTheTaskLoopAsInstructions(t *testing.T) {
	cs := connect(t, core.Unimplemented{}, acme)
	got := cs.InitializeResult().Instructions
	if got != cairnbookmcp.Instructions {
		t.Fatalf("instructions %q, want the package's Instructions", got)
	}
	if n := len(got); n > 2048 {
		t.Errorf("instructions are %d bytes; keep them well under Claude Code's 4,096-character cap", n)
	}
	for _, want := range []string{"task_current", "recall", "task_start", "step_update", "task_close", "learning_add", "finding", "pattern", "agent-note", "needs no task", "Pass your own name as agent"} {
		if !strings.Contains(got, want) {
			t.Errorf("instructions do not name %q", want)
		}
	}
	if strings.Contains(got, "main") {
		t.Errorf("instructions offer main as a name a model could copy (#233)")
	}
}
