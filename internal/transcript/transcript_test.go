package transcript

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// asst builds one synthetic assistant line. It holds no real transcript text; "content" is a placeholder.
func asst(id, model string, in, out, cr, cw int64) string {
	return `{"type":"assistant","sessionId":"s1","timestamp":"2026-12-15T10:00:00.000Z","isSidechain":false,` +
		`"message":{"id":"` + id + `","model":"` + model + `","content":[{"type":"text","text":"x"}],"usage":{` +
		`"input_tokens":` + itoa(in) + `,"output_tokens":` + itoa(out) +
		`,"cache_read_input_tokens":` + itoa(cr) + `,"cache_creation_input_tokens":` + itoa(cw) + `}}}` + "\n"
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func scan(t *testing.T, s string) Result {
	t.Helper()
	res, err := Scan(strings.NewReader(s), 0)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	return res
}

func TestDuplicatesCollapse(t *testing.T) {
	in := asst("m1", "opus", 1, 10, 100, 5) + asst("m1", "opus", 1, 10, 100, 5) + asst("m1", "opus", 1, 10, 100, 5) +
		asst("m2", "opus", 2, 20, 0, 0)
	res := scan(t, in)
	if len(res.Records) != 2 {
		t.Fatalf("records = %d, want 2", len(res.Records))
	}
	if res.Assistant != 4 || res.Duplicates != 2 || res.Conflicts != 0 {
		t.Errorf("assistant %d duplicates %d conflicts %d, want 4 2 0", res.Assistant, res.Duplicates, res.Conflicts)
	}
	got := SumByModel(res.Records)["opus"]
	want := Totals{Messages: 2, Input: 3, Output: 30, CacheRead: 100, CacheWrite: 5}
	if got != want {
		t.Errorf("totals = %+v, want %+v", got, want)
	}
}

// TestDifferingDuplicatesKeepLargerOutput pins the rule: the larger output_tokens wins, the earlier on a tie, and
// the id keeps the position it first took.
func TestDifferingDuplicatesKeepLargerOutput(t *testing.T) {
	in := asst("m1", "opus", 1, 5, 0, 0) + asst("m2", "opus", 1, 7, 0, 0) +
		asst("m1", "opus", 1, 9, 0, 0) + // later and larger: wins
		asst("m2", "opus", 1, 3, 0, 0) // later and smaller: loses
	res := scan(t, in)
	if len(res.Records) != 2 || res.Records[0].MessageID != "m1" || res.Records[1].MessageID != "m2" {
		t.Fatalf("records = %+v, want m1 then m2", res.Records)
	}
	if res.Records[0].Output != 9 || res.Records[1].Output != 7 {
		t.Errorf("outputs = %d, %d, want 9, 7", res.Records[0].Output, res.Records[1].Output)
	}
	if res.Conflicts != 2 {
		t.Errorf("conflicts = %d, want 2", res.Conflicts)
	}

	tie := scan(t, asst("m1", "first", 1, 5, 0, 0)+asst("m1", "second", 1, 5, 0, 0))
	if len(tie.Records) != 1 || tie.Records[0].Model != "first" {
		t.Errorf("tie kept %+v, want the first occurrence", tie.Records)
	}
}

// TestOffsetResume reads half, then the rest from the returned offset, and checks nothing is lost or counted twice.
func TestOffsetResume(t *testing.T) {
	full := asst("m1", "opus", 1, 10, 0, 0) + asst("m2", "opus", 2, 20, 0, 0) + asst("m3", "sonnet", 3, 30, 0, 0)
	path := filepath.Join(t.TempDir(), "t.jsonl")
	cut := len(asst("m1", "opus", 1, 10, 0, 0)) + len(asst("m2", "opus", 2, 20, 0, 0))/2 // inside line two

	if err := os.WriteFile(path, []byte(full[:cut]), 0o600); err != nil {
		t.Fatal(err)
	}
	first, err := Read(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	if want := int64(len(asst("m1", "opus", 1, 10, 0, 0))); first.Offset != want {
		t.Errorf("offset after the half read = %d, want %d (end of line one)", first.Offset, want)
	}
	if len(first.Records) != 1 {
		t.Fatalf("first read: %d records, want 1", len(first.Records))
	}

	if err := os.WriteFile(path, []byte(full), 0o600); err != nil {
		t.Fatal(err)
	}
	second, err := Read(path, first.Offset)
	if err != nil {
		t.Fatal(err)
	}
	if second.Offset != int64(len(full)) {
		t.Errorf("final offset = %d, want %d", second.Offset, len(full))
	}
	both := append(append([]Usage{}, first.Records...), second.Records...)
	whole := scan(t, full)
	if got, want := SumByModel(both), SumByModel(whole.Records); len(got) != len(want) || got["opus"] != want["opus"] || got["sonnet"] != want["sonnet"] {
		t.Errorf("resumed totals %+v differ from a whole read %+v", got, want)
	}
	if len(both) != 3 {
		t.Errorf("records across both reads = %d, want 3", len(both))
	}

	again, err := Read(path, second.Offset)
	if err != nil {
		t.Fatal(err)
	}
	if len(again.Records) != 0 || again.Offset != second.Offset {
		t.Errorf("a read at the end gave %d records, offset %d", len(again.Records), again.Offset)
	}
}

func TestPartialLastLineLeftUnread(t *testing.T) {
	whole := asst("m1", "opus", 1, 10, 0, 0)
	partial := asst("m2", "opus", 2, 20, 0, 0)
	partial = partial[:len(partial)-1] // a complete JSON object, but no newline yet
	res := scan(t, whole+partial)
	if len(res.Records) != 1 || res.Offset != int64(len(whole)) {
		t.Errorf("records %d, offset %d; want 1, %d", len(res.Records), res.Offset, len(whole))
	}
	if res.Malformed != 0 {
		t.Errorf("an unfinished line was counted malformed")
	}
}

func TestMalformedLineSkippedAndCounted(t *testing.T) {
	in := asst("m1", "opus", 1, 10, 0, 0) + "{not json\n" + asst("m2", "opus", 2, 20, 0, 0)
	res := scan(t, in)
	if len(res.Records) != 2 || res.Malformed != 1 {
		t.Errorf("records %d, malformed %d; want 2, 1", len(res.Records), res.Malformed)
	}
	if res.Offset != int64(len(in)) {
		t.Errorf("a malformed line must be consumed: offset %d, want %d", res.Offset, len(in))
	}
}

func TestSyntheticAndOtherLinesSkipped(t *testing.T) {
	in := asst("m0", "<synthetic>", 0, 0, 0, 0) +
		`{"type":"user","message":{"content":"x"}}` + "\n" +
		`{"type":"assistant","message":{"id":"m9","model":"opus"}}` + "\n" + // no usage
		"\n" + // blank
		asst("m1", "opus", 1, 10, 0, 0)
	res := scan(t, in)
	if len(res.Records) != 1 || res.Synthetic != 1 || res.NoUsage != 1 {
		t.Errorf("records %d synthetic %d no-usage %d; want 1 1 1", len(res.Records), res.Synthetic, res.NoUsage)
	}
	if res.Lines != 4 {
		t.Errorf("lines = %d, want 4 (the blank line is not counted)", res.Lines)
	}
}

func TestSumByModel(t *testing.T) {
	recs := []Usage{
		{Model: "a", Input: 1, Output: 2, CacheRead: 3, CacheWrite: 4, CacheWrite5m: 1, CacheWrite1h: 3},
		{Model: "b", Input: 10},
		{Model: "a", Input: 1, Output: 2, CacheRead: 3, CacheWrite: 4, CacheWrite5m: 4},
	}
	got := SumByModel(recs)
	if got["a"] != (Totals{Messages: 2, Input: 2, Output: 4, CacheRead: 6, CacheWrite: 8, CacheWrite5m: 5, CacheWrite1h: 3}) {
		t.Errorf("a = %+v", got["a"])
	}
	if got["b"] != (Totals{Messages: 1, Input: 10}) {
		t.Errorf("b = %+v", got["b"])
	}
	if len(SumByModel(nil)) != 0 {
		t.Errorf("nil records should sum to an empty map")
	}
}

func TestEmptyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "empty.jsonl")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := Read(path, 0)
	if err != nil || len(res.Records) != 0 || res.Offset != 0 || res.Lines != 0 {
		t.Errorf("empty file: %+v, %v", res, err)
	}
}

func TestOffsetPastEndIsAnError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.jsonl")
	if err := os.WriteFile(path, []byte(asst("m1", "opus", 1, 1, 0, 0)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(path, 1<<20); err == nil {
		t.Error("an offset past the end of the file should be an error")
	}
	if _, err := Read(filepath.Join(t.TempDir(), "missing.jsonl"), 0); err == nil {
		t.Error("a missing file should be an error")
	}
}

// TestFieldsAndCacheSplit checks the ids and the 5m/1h split come through, and that a subagent line is marked.
func TestFieldsAndCacheSplit(t *testing.T) {
	in := `{"type":"assistant","sessionId":"sess","agentId":"ag1","isSidechain":true,"timestamp":"2026-12-15T10:00:00Z",` +
		`"message":{"id":"m1","model":"opus","usage":{"input_tokens":1,"output_tokens":2,"cache_read_input_tokens":3,` +
		`"cache_creation_input_tokens":9,"cache_creation":{"ephemeral_5m_input_tokens":4,"ephemeral_1h_input_tokens":5}}}}` + "\n"
	res := scan(t, in)
	want := Usage{MessageID: "m1", Model: "opus", SessionID: "sess", AgentID: "ag1", Sidechain: true,
		Timestamp: "2026-12-15T10:00:00Z", Input: 1, Output: 2, CacheRead: 3, CacheWrite: 9, CacheWrite5m: 4, CacheWrite1h: 5,
		EndOffset: int64(len(in))}
	if len(res.Records) != 1 || res.Records[0] != want {
		t.Errorf("record = %+v, want %+v", res.Records, want)
	}
}

// TestCRLFLines checks a line ending in \r\n is decoded, and that the offset counts both bytes of the ending.
func TestCRLFLines(t *testing.T) {
	l1 := strings.TrimSuffix(asst("m1", "opus", 1, 10, 0, 0), "\n") + "\r\n"
	l2 := strings.TrimSuffix(asst("m2", "opus", 2, 20, 0, 0), "\n") + "\r\n"
	res := scan(t, l1+l2)
	if len(res.Records) != 2 || res.Malformed != 0 {
		t.Errorf("records %d malformed %d; want 2, 0", len(res.Records), res.Malformed)
	}
	if want := int64(len(l1) + len(l2)); res.Offset != want {
		t.Errorf("offset = %d, want %d (the \\r bytes count)", res.Offset, want)
	}
}

// TestOffsetInsideALine starts a read in the middle of a line, as a hand-chosen offset would. The fragment is one
// malformed line, the lines after it are read, and the offset still ends at the file's end.
func TestOffsetInsideALine(t *testing.T) {
	l1 := asst("m1", "opus", 1, 10, 0, 0)
	l2 := asst("m2", "opus", 2, 20, 0, 0)
	path := filepath.Join(t.TempDir(), "t.jsonl")
	if err := os.WriteFile(path, []byte(l1+l2), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := Read(path, int64(len(l1)/2))
	if err != nil {
		t.Fatal(err)
	}
	if res.Malformed != 1 || len(res.Records) != 1 || res.Records[0].MessageID != "m2" {
		t.Errorf("malformed %d records %+v; want 1 and only m2", res.Malformed, res.Records)
	}
	if res.Offset != int64(len(l1)+len(l2)) {
		t.Errorf("offset = %d, want %d", res.Offset, len(l1)+len(l2))
	}
}

// TestNegativeOffsetIsAnError checks Read refuses an offset below zero, as it does one past the end.
func TestNegativeOffsetIsAnError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.jsonl")
	if err := os.WriteFile(path, []byte(asst("m1", "opus", 1, 1, 0, 0)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(path, -1); err == nil {
		t.Error("a negative offset should be an error")
	}
}

// TestUnfinishedLongLineLeftUnread checks a long line with no newline yet is left unread, with the offset where it
// began: one longer than the 64 KiB read chunk, and one past MaxLineBytes. Neither may be counted as malformed or
// oversized, since the line is not finished.
func TestUnfinishedLongLineLeftUnread(t *testing.T) {
	whole := asst("m1", "opus", 1, 1, 0, 0)
	for name, tail := range map[string]string{
		"past the chunk size": `{"type":"user","message":{"content":"` + strings.Repeat("a", 200<<10), // no newline
		"past MaxLineBytes":   strings.Repeat("b", MaxLineBytes+10),                                   // no newline
		"just past one chunk": strings.Repeat("c", 64<<10+1),
	} {
		res := scan(t, whole+tail)
		if len(res.Records) != 1 || res.Offset != int64(len(whole)) || res.Malformed != 0 || res.Oversized != 0 {
			t.Errorf("%s: records %d offset %d malformed %d oversized %d; want 1, %d, 0, 0",
				name, len(res.Records), res.Offset, res.Malformed, res.Oversized, len(whole))
		}
	}
}

// TestNoTextInRecords checks that text in a line's content and in an unlisted top-level field reaches neither the
// records nor their printed form.
func TestNoTextInRecords(t *testing.T) {
	const marker = "MARKER-TEXT-MUST-NOT-APPEAR"
	in := `{"type":"assistant","sessionId":"s1","cwd":"` + marker + `","timestamp":"2026-12-15T10:00:00Z",` +
		`"message":{"id":"m1","model":"opus","content":[{"type":"text","text":"` + marker + `"}],` +
		`"usage":{"input_tokens":1,"output_tokens":2,"cache_read_input_tokens":3,"cache_creation_input_tokens":4}}}` + "\n"
	res := scan(t, in)
	if len(res.Records) != 1 {
		t.Fatalf("records = %d, want 1", len(res.Records))
	}
	if got := fmt.Sprintf("%+v", res); strings.Contains(got, marker) {
		t.Errorf("the result holds text from the line: %s", got)
	}
}

// TestLongLine checks a line past the chunk size is read whole, and one past MaxLineBytes is skipped and counted.
func TestLongLine(t *testing.T) {
	pad := strings.Repeat("a", 200<<10) // three buffer-fulls of the 64 KiB reader
	long := `{"type":"user","message":{"content":"` + pad + `"}}` + "\n"
	res := scan(t, long+asst("m1", "opus", 1, 1, 0, 0))
	if len(res.Records) != 1 || res.Malformed != 0 || res.Offset != int64(len(long)+len(asst("m1", "opus", 1, 1, 0, 0))) {
		t.Errorf("long line: records %d malformed %d offset %d", len(res.Records), res.Malformed, res.Offset)
	}

	huge := strings.Repeat("b", MaxLineBytes+1) + "\n"
	res = scan(t, huge+asst("m2", "opus", 1, 1, 0, 0))
	if res.Oversized != 1 || len(res.Records) != 1 || res.Offset != int64(len(huge)+len(asst("m2", "opus", 1, 1, 0, 0))) {
		t.Errorf("oversized line: oversized %d records %d offset %d", res.Oversized, len(res.Records), res.Offset)
	}
}

// TestEndOffsetKeepsTheFirstLinesEnd pins EndOffset on a file of interleaved ids in which a later duplicate has a
// larger output (DESIGN §4.1, "An 8c change to the reader"): the record's counts come from the winning line, but its
// EndOffset stays at the end of the id's first line, so saving it never skips a record that began after that line.
func TestEndOffsetKeepsTheFirstLinesEnd(t *testing.T) {
	a1 := asst("m1", "opus", 1, 5, 0, 0)
	b1 := asst("m2", "opus", 1, 7, 0, 0)
	a2 := asst("m1", "opus", 1, 9, 0, 0) // a later duplicate of m1 with a larger output: wins the counts
	c1 := asst("m3", "opus", 1, 2, 0, 0)
	b2 := asst("m2", "opus", 1, 3, 0, 0) // a later duplicate of m2 with a smaller output: loses
	res := scan(t, a1+b1+a2+c1+b2)

	if len(res.Records) != 3 {
		t.Fatalf("records = %d, want 3", len(res.Records))
	}
	ends := []int64{
		int64(len(a1)),
		int64(len(a1) + len(b1)),
		int64(len(a1) + len(b1) + len(a2) + len(c1)),
	}
	for i, want := range ends {
		if got := res.Records[i].EndOffset; got != want {
			t.Errorf("record %d (%s) EndOffset = %d, want %d", i, res.Records[i].MessageID, got, want)
		}
	}
	if res.Records[0].Output != 9 {
		t.Errorf("m1 output = %d, want 9: the later, larger line wins the counts", res.Records[0].Output)
	}
	// The end of m1's winning line lies beyond the first line of m2. Saving it would skip m2.
	if res.Records[0].EndOffset >= int64(len(a1)+len(b1)) {
		t.Errorf("m1 EndOffset %d reaches past m2's first line", res.Records[0].EndOffset)
	}
	if res.Offset != int64(len(a1)+len(b1)+len(a2)+len(c1)+len(b2)) {
		t.Errorf("Offset = %d, want the end of the last complete line", res.Offset)
	}
}

// TestEndOffsetIsAbsolute checks that a read from a saved offset gives EndOffsets in the file's own bytes, not the
// bytes of the part read.
func TestEndOffsetIsAbsolute(t *testing.T) {
	first := asst("m1", "opus", 1, 1, 0, 0)
	second := asst("m2", "opus", 1, 1, 0, 0)
	path := filepath.Join(t.TempDir(), "t.jsonl")
	if err := os.WriteFile(path, []byte(first+second), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := Read(path, int64(len(first)))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Records) != 1 || res.Records[0].EndOffset != int64(len(first)+len(second)) {
		t.Errorf("records %+v, want one with EndOffset %d", res.Records, len(first)+len(second))
	}
}
