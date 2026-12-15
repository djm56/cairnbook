package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// line is one synthetic assistant line; it holds no real transcript text.
const line = `{"type":"assistant","message":{"id":"m1","model":"opus","usage":{"input_tokens":1,"output_tokens":2,"cache_read_input_tokens":3,"cache_creation_input_tokens":4}}}` + "\n"

func TestRunFileAndSubagents(t *testing.T) {
	dir := t.TempDir()
	main := filepath.Join(dir, "main.jsonl")
	sub := filepath.Join(dir, "subs")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]string{
		main:                                    line + line,
		filepath.Join(sub, "agent-a.jsonl"):     line,
		filepath.Join(sub, "agent-a.meta.json"): "{}",
		filepath.Join(sub, "other.jsonl"):       line, // not agent-*: ignored
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var out, errb bytes.Buffer
	if code := run([]string{"-subagents", sub, main}, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	got := out.String()
	for _, want := range []string{"distinct ids 1", "duplicate lines 1", "subagents: 1 files", "model opus: messages 1, input 1, output 2, cache-read 3, cache-write 4"} {
		if !strings.Contains(got, want) {
			t.Errorf("output lacks %q:\n%s", want, got)
		}
	}
}

func TestRunUsage(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run(nil, &out, &errb); code != 2 {
		t.Errorf("no arguments: exit %d, want 2", code)
	}
	if code := run([]string{filepath.Join(t.TempDir(), "missing")}, &out, &errb); code != 1 {
		t.Errorf("missing file: exit %d, want 1", code)
	}
}
