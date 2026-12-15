// Package transcript reads token usage out of a Claude Code JSONL transcript (issue #325, phase 8a).
//
// A transcript is one JSON object a line. The lines that matter here have "type" "assistant" and carry the
// model's reply, with the tokens it used under message.usage. The reader takes the counts, the ids and the model
// name from them and nothing else: no field that can hold text is ever decoded into a record, so a caller that
// sends records on sends only counts.
//
// Claude Code writes one reply on several lines, one for each content block, all with the same message.id and
// the same usage. Read keeps one record for each id (see Read for the rule), so a reply is counted once.
//
// A hook reads the new part of a growing file. Read starts at a byte offset and returns the offset to start the
// next read from, which is the end of the last complete line. A line still being written is left for next time.
package transcript

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
)

// MaxLineBytes is the longest line Scan decodes: 16 MiB, counting the line's newline. Transcript lines hold whole
// tool results and can run to a few MiB, so this leaves a wide margin and still bounds memory. A longer line is
// skipped without being decoded and counted in Result.Oversized.
const MaxLineBytes = 16 << 20

// syntheticModel is the model name Claude Code gives lines it wrote itself, such as a reply to an interrupt. No
// tokens were billed for them, so they are never counted.
const syntheticModel = "<synthetic>"

// Usage is the token usage of one assistant message. It holds ids, a model name, a time and counts, never text.
type Usage struct {
	// MessageID is message.id, the key replies are de-duplicated by.
	MessageID string
	// Model is message.model, for example "claude-opus-5-5".
	Model string
	// SessionID is the line's sessionId.
	SessionID string
	// AgentID is the line's agentId. Subagent lines carry it; main-session lines do not, and it is then empty.
	AgentID string
	// Sidechain is the line's isSidechain: true for a subagent's line.
	Sidechain bool
	// Timestamp is the line's timestamp as written, an RFC 3339 string. It is not parsed.
	Timestamp string

	// Input is message.usage.input_tokens: input not read from or written to the cache.
	Input int64
	// Output is message.usage.output_tokens.
	Output int64
	// CacheRead is message.usage.cache_read_input_tokens.
	CacheRead int64
	// CacheWrite is message.usage.cache_creation_input_tokens, the sum of the two lifetimes below when both are given.
	CacheWrite int64
	// CacheWrite5m is message.usage.cache_creation.ephemeral_5m_input_tokens, zero when the line has no split.
	CacheWrite5m int64
	// CacheWrite1h is message.usage.cache_creation.ephemeral_1h_input_tokens, zero when the line has no split.
	CacheWrite1h int64

	// EndOffset is the byte offset just past the line on which MessageID first appeared (the first line, not the
	// last, and not the line that won a duplicate). A collector that has sent this record and every one before it
	// in a Result may save it as the place to read on from: every record after this one began on a later line, so
	// nothing unsent lies behind it. Lines of different ids can interleave, so the end of a record's last line may
	// lie beyond the first line of a later record; saving that would skip the later record. When a later line of
	// the same id has a larger Output and replaces the counts, EndOffset keeps the first line's end.
	EndOffset int64
}

// Totals is a sum of usage, in tokens, for one model.
type Totals struct {
	// Messages is how many records were added.
	Messages     int64
	Input        int64
	Output       int64
	CacheRead    int64
	CacheWrite   int64
	CacheWrite5m int64
	CacheWrite1h int64
}

// Result is what one read found.
type Result struct {
	// Records holds one Usage for each distinct message id read, in the order each id first appeared.
	Records []Usage
	// Offset is where the next read starts: the byte offset just past the last complete line consumed. It equals
	// the offset the read started at when no complete line was read.
	Offset int64

	// Lines is how many non-blank complete lines were read.
	Lines int
	// Assistant is how many of them were assistant lines with usage and a countable model, before de-duplication.
	Assistant int
	// Duplicates is how many of those repeated an id already seen in this read.
	Duplicates int
	// Conflicts is how many duplicates differed in any count from the record kept so far for their id (the first
	// occurrence, or a later one that had won). The spike's real files had none; a non-zero value means the
	// "larger output wins" rule was used.
	Conflicts int
	// Synthetic is how many assistant lines were skipped for the <synthetic> model.
	Synthetic int
	// NoUsage is how many assistant lines were skipped for holding no message.usage or no message.id.
	NoUsage int
	// Malformed is how many lines were skipped because they are not valid JSON.
	Malformed int
	// Oversized is how many lines were skipped for being longer than MaxLineBytes.
	Oversized int
}

// Read reads the transcript at path from the byte offset and returns its usage records. See Scan.
//
// An offset past the end of the file is an error, since it means the file shrank or was replaced and the caller's
// saved offset no longer points into it. A missing or unreadable file is an error too. It writes nothing.
func Read(path string, offset int64) (Result, error) {
	f, err := os.Open(path)
	if err != nil {
		return Result{Offset: offset}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return Result{Offset: offset}, err
	}
	if offset < 0 || offset > st.Size() {
		return Result{Offset: offset}, fmt.Errorf("transcript: offset %d is outside the file (%d bytes)", offset, st.Size())
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return Result{Offset: offset}, err
	}
	return Scan(f, offset)
}

// Scan reads usage records from r, whose first byte is at absolute byte offset start in the file, and returns
// them with the offset after the last complete line.
//
// Only a line that ends in a newline is consumed. Bytes after the last newline are a line still being written,
// and are left unread, so the returned Offset stops before them. A line that is not valid JSON is skipped and
// counted in Result.Malformed; it is consumed, so it is not read again. Lines that are not assistant lines, that
// hold no usage, or that name the <synthetic> model are skipped.
//
// De-duplication rule: one record for each message.id. When an id comes again, the occurrence with the larger
// output_tokens is kept, and the earlier one on a tie, in the position the id first took. Output tokens are the
// one count that grows while a reply streams, so the larger value is the later, more complete one; input and
// cache counts are fixed for a reply. On the spike's real files every duplicate was identical, so any rule gives
// the same totals there, and this one costs nothing and stays right if a partial line were ever written first.
//
// De-duplication holds within one Scan only. A reply whose lines fall on both sides of an offset is returned by
// both reads; the caller that stores records must de-duplicate by id across reads.
//
// The error is non-nil only for a failure of r, and the Result then holds what was read before it.
func Scan(r io.Reader, start int64) (Result, error) {
	br := bufio.NewReaderSize(r, 64<<10)
	res := Result{Offset: start}
	seen := map[string]int{} // message id -> index in res.Records

	var (
		line      []byte // the current line so far, newline included
		consumed  int64  // bytes of the current line read from r, kept or not
		oversized bool   // the current line is past MaxLineBytes and is being skipped
	)
	for {
		chunk, err := br.ReadSlice('\n')
		consumed += int64(len(chunk))
		if !oversized {
			if len(line)+len(chunk) > MaxLineBytes {
				oversized = true
				line = line[:0]
			} else {
				line = append(line, chunk...) // a copy: chunk is only valid until the next read
			}
		}
		switch {
		case err == nil:
			if oversized {
				res.Oversized++
			} else {
				res.add(line, res.Offset+consumed, seen)
			}
			res.Offset += consumed
			line, consumed, oversized = line[:0], 0, false
		case errors.Is(err, bufio.ErrBufferFull):
			// A long line: keep reading until its newline.
		case errors.Is(err, io.EOF):
			// Whatever is left has no newline yet: leave it for the next read.
			return res, nil
		default:
			return res, err
		}
	}
}

// add decodes one complete line and records its usage, or counts why it was skipped. end is the byte offset just
// past the line, which becomes the record's EndOffset when the line is the first of its message id.
func (res *Result) add(line []byte, end int64, seen map[string]int) {
	line = bytes.TrimRight(line, "\r\n")
	if len(bytes.TrimSpace(line)) == 0 {
		return
	}
	res.Lines++
	var l wireLine
	if err := json.Unmarshal(line, &l); err != nil {
		res.Malformed++
		return
	}
	if l.Type != "assistant" {
		return
	}
	if l.Message == nil || l.Message.Usage == nil || l.Message.ID == "" {
		res.NoUsage++
		return
	}
	if l.Message.Model == syntheticModel {
		res.Synthetic++
		return
	}
	u := l.Message.Usage
	rec := Usage{
		MessageID:  l.Message.ID,
		Model:      l.Message.Model,
		SessionID:  l.SessionID,
		AgentID:    l.AgentID,
		Sidechain:  l.IsSidechain,
		Timestamp:  l.Timestamp,
		Input:      u.InputTokens,
		Output:     u.OutputTokens,
		CacheRead:  u.CacheReadInputTokens,
		CacheWrite: u.CacheCreationInputTokens,
		EndOffset:  end,
	}
	if cc := u.CacheCreation; cc != nil {
		rec.CacheWrite5m = cc.Ephemeral5m
		rec.CacheWrite1h = cc.Ephemeral1h
	}
	res.Assistant++
	i, dup := seen[rec.MessageID]
	if !dup {
		seen[rec.MessageID] = len(res.Records)
		res.Records = append(res.Records, rec)
		return
	}
	res.Duplicates++
	first := res.Records[i]
	if !sameCounts(first, rec) {
		res.Conflicts++
	}
	if rec.Output > first.Output {
		rec.EndOffset = first.EndOffset // the first line's end, so no record that began after it can be skipped
		res.Records[i] = rec
	}
}

// sameCounts reports whether two records hold the same token counts.
func sameCounts(a, b Usage) bool {
	return a.Input == b.Input && a.Output == b.Output && a.CacheRead == b.CacheRead &&
		a.CacheWrite == b.CacheWrite && a.CacheWrite5m == b.CacheWrite5m && a.CacheWrite1h == b.CacheWrite1h
}

// SumByModel adds records up for each model name. It does not de-duplicate: pass it records that already hold one
// for each message id. A nil or empty slice gives an empty map.
func SumByModel(records []Usage) map[string]Totals {
	out := map[string]Totals{}
	for _, r := range records {
		t := out[r.Model]
		t.Messages++
		t.Input += r.Input
		t.Output += r.Output
		t.CacheRead += r.CacheRead
		t.CacheWrite += r.CacheWrite
		t.CacheWrite5m += r.CacheWrite5m
		t.CacheWrite1h += r.CacheWrite1h
		out[r.Model] = t
	}
	return out
}

// wireLine is the part of a transcript line the reader decodes. It names no text field, so none is ever copied.
type wireLine struct {
	Type        string       `json:"type"`
	SessionID   string       `json:"sessionId"`
	AgentID     string       `json:"agentId"`
	IsSidechain bool         `json:"isSidechain"`
	Timestamp   string       `json:"timestamp"`
	Message     *wireMessage `json:"message"`
}

// wireMessage is a line's message object, without its content.
type wireMessage struct {
	ID    string     `json:"id"`
	Model string     `json:"model"`
	Usage *wireUsage `json:"usage"`
}

// wireUsage is message.usage.
type wireUsage struct {
	InputTokens              int64 `json:"input_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
	CacheCreation            *struct {
		Ephemeral5m int64 `json:"ephemeral_5m_input_tokens"`
		Ephemeral1h int64 `json:"ephemeral_1h_input_tokens"`
	} `json:"cache_creation"`
}
