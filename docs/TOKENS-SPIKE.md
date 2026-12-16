# Token usage spike (issue #325, phase 8a)

Status: spike report, 2026-12-15. It proves the approach. The spike's own tool, `tokenscan`, is not built into the server,
store, API, schema, MCP tools or plugin hooks; its reader, `internal/transcript`, is what the 8c collector uses. The design and
contract that follow it were approved by the operator on 2026-12-15 (D43, milestone M6.5). 8b, the store, API and core, is
built (PR #334), and so are 8c, the plugin collector, and 8d, the web UI; the operator's check of the 8d pages is still to do. The 8c live run on 2026-12-16 checked part of its exit check: the server's totals equal `tokenscan`'s to the token, over all three sessions of a check project, and on the subagent's own `agent_type` row; and a resumed session, which appends to the same transcript, was not counted twice. It also found that the first session was not sent by the hooks on its own (its counts matched once a `Stop` event was fed to `cairnbook hook usage` by hand; the cause is not known). The other checks that DESIGN §9 leaves to 8c are not recorded yet, so the 8c exit check is not recorded as passed as a whole.

The question: can the plugin's hooks read the Claude Code transcript and count input, output, cache-read and
cache-write tokens for each model, once for each message id, sending counts and never transcript text?

Answer: yes. A small reader (`internal/transcript`) does it, and its totals agree with an independent `jq` count on
the real files, to the token. A run costs milliseconds.

**Privacy.** The real files read for this spike are this machine's own transcripts. No transcript text, prompt,
reply, tool input or output, or path from inside a message is in this report, in the tests or in the commit. What is
written below is counts, field names, model names and timings. Test fixtures are synthetic lines written by hand.

**The snapshot.** The session the files come from was still running while the spike was written, so its files grew
between runs. Every figure about the real files in this report (counts, totals, sizes, timings) comes from one frozen
copy, taken at about 06:36 UTC on 2026-12-15: the main transcript (15,683,308 bytes) and a copy of its `subagents`
folder (124 `agent-*.jsonl` files, 79,364,850 bytes), 95,048,158 bytes in all. The reader (`tokenscan`) and the
independent `jq` counts were both run on that copy and on nothing else. Figures from earlier, smaller runs were
dropped. The copy stays on the author's machine and is not in the repository.

## 1. Hook inputs

Source: the Claude Code hooks reference, <https://code.claude.com/docs/en/hooks> (read 2026-12-15). Field names only.

| Event | Fields on stdin |
|-------|-----------------|
| Stop | `session_id`, `transcript_path`, `cwd`, `permission_mode`, `hook_event_name`, `stop_hook_active`, `last_assistant_message`, `background_tasks`, `session_crons` |
| SubagentStop | the Stop fields, plus `agent_id`, `agent_type`, `agent_transcript_path` |
| PreCompact | `session_id`, `transcript_path`, `cwd`, `hook_event_name`, `trigger`, `custom_instructions` |
| SessionEnd | `session_id`, `transcript_path`, `cwd`, `hook_event_name`, `reason` |

- All four carry `session_id` and `transcript_path`. The page notes the transcript file may lag the current turn, so a
  Stop hook can run before the last lines are written. The next hook's read picks them up, because a read starts at a
  saved offset.
- `SubagentStop` is the only one that names the subagent: `agent_id`, and `agent_transcript_path`, the file to read
  for that subagent. Its `transcript_path` is the main session's file.
- The docs also say `agent_id` and `agent_type` appear on other events "when the hook fires inside a subagent". The
  page's common-fields table lists `session_id`, `transcript_path`, `cwd`, `permission_mode`, `hook_event_name`,
  `prompt_id`, `scratchpad_dir` and `effort`.
- SessionEnd has a 1.5 second budget shared by its hooks (stated in the docs), so a read there must be short. The
  timings in section 6 fit.
- Not confirmed: whether a `post-step` style hook, that is a PostToolUse on `step_update`, sees `transcript_path`.
  The common fields say it does; 8c should check on a live event. The 2026-12-16 live run did not check this, so it is
  still open (DESIGN §9, "Checks left to 8c").

**Pattern for 8c.** The existing post-close hook, `cmd/cairnbook/hook_close.go`, is the shape to follow:

- `hookStdin` is a package variable, so a test can hand it an event.
- It reads stdin with `io.ReadAll(io.LimitReader(stdin, 1<<20))`, then `json.Unmarshal`s into a small struct that names
  only the fields it needs (`closeEvent`).
- It fails open: once its arguments are right it exits 0, and a missing event, a missing project, no server or a panic
  prints nothing on stdout and the reason on stderr (`fail`, a deferred `recover`).
- It takes no arguments and returns a code, so `runCloseHook(args, stdin, stdout, stderr)` is testable.

A collector would add a struct with `session_id`, `transcript_path`, `hook_event_name` and, for SubagentStop,
`agent_id` and `agent_transcript_path`, and call `transcript.Read` with the saved offset.

## 2. File layout

Confirmed on the real files:

- Main transcript: `~/.claude/projects/<project-dir>/<session-id>.jsonl`. One JSON object a line.
- Subagent transcripts: `~/.claude/projects/<project-dir>/<session-id>/subagents/agent-<id>.jsonl`, each with an
  `agent-<id>.meta.json` beside it.
- The main file does **not** hold the subagents' assistant lines. In the main file, every assistant line has
  `isSidechain` false and no `agentId`. In the subagent files, every assistant line has `isSidechain` true and an
  `agentId`. A subagent's usage is in its own file and nowhere else.
- The two sets share no message id: 1,757 distinct ids over the main file and the 124 subagent files (377 + 1,380),
  none in more than one file (a `jq` count over all 125 files at once gave 1,757 as well). So summing the main file and the subagent files does not double count.
- `.meta.json` holds: `agentType`, `description`, `finished`, `isBuiltIn`, `launchedWithDefaults`, `model`,
  `modelNotNamed`, `pickedEffortModel`, `requestNonInteractive`, `requestShape`, `spawnDepth`, `toolUseId`. It has no
  token counts and no `agentId`: the id is in the file name. `finished` suggests whether the subagent is done (not
  checked).
- Top-level line `type` values in the main file: `ai-title`, `api-request`, `api-request-blob`, `api-request-route`,
  `api-request-shape`, `artifact-autoreact-ledger`, `artifact-comment-monitor`, `assistant`, `atis-latch`,
  `attachment`, `cost-state`, `file-history-delta`, `file-history-snapshot`, `frame-link`, `last-prompt`, `mode`,
  `permission-mode`, `pr-link`, `queue-operation`, `session-owner`, `system`, `tools-used`, `user`. Only `assistant`
  lines carry `message.usage`. `api-request` and `cost-state` lines exist too; they were not read (see section 7).
- Assistant line fields (top level): `agentId` (subagents only), `apiBlockIndex`, `cwd`, `effort`, `entrypoint`,
  `gitBranch`, `isSidechain`, `message`, `parentUuid`, `requestId`, `requestRef`, `requestedModel`, `sessionId`
  (and `session_id` on main-file lines), `timestamp`, `type`, `userType`, `uuid`, `version`, and others. The reader
  decodes only `type`, `sessionId`, `agentId`, `isSidechain`, `timestamp` and `message`.

## 3. Usage fields

On `type` "assistant" lines, `message` holds `id`, `model`, `role`, `content`, `stop_reason` and `usage`. Fields seen
in `message.usage` on every assistant line of both the main file and the subagent files:

| Field | Seen | Reader uses it |
|-------|------|----------------|
| `input_tokens` | always | yes (input) |
| `output_tokens` | always | yes (output) |
| `cache_read_input_tokens` | always | yes (cache-read) |
| `cache_creation_input_tokens` | always | yes (cache-write) |
| `cache_creation.ephemeral_5m_input_tokens` | always | yes (cache-write 5m) |
| `cache_creation.ephemeral_1h_input_tokens` | always | yes (cache-write 1h) |
| `server_tool_use` (`web_search_requests`, `web_fetch_requests`) | always present, zero on every line | no |
| `service_tier` | always, value `standard` | no |
| `speed`, `inference_geo`, `fallback_credit` | always | no |
| `output_tokens_details.thinking_tokens` | always | no |
| `iterations` | always, one element of type `message` | no |

Checks (`jq`, on the snapshot) on all 776 main-file and 3,380 subagent-file usage objects, one for each assistant
line, duplicates included:

- `cache_creation_input_tokens` equals the 5m plus the 1h count on every line. So the split is a breakdown of the
  total, not extra tokens, and cost must use the split, not both.
- `iterations` always has one element and it repeats the top-level counts exactly on every line. The reader ignores
  it. If a future line has several iterations, the top-level counts may no longer be the whole story (open question).
- `output_tokens_details.thinking_tokens` never exceeds `output_tokens`, so output already includes thinking tokens.
  The reader does not add it.
- `server_tool_use` is zero everywhere on this machine, so web-search and web-fetch counts were not exercised.
- `<synthetic>` model lines: none on these files (the reader skips them and counts them).
- Models seen: `claude-opus-5-5` (main file, and subagents), `claude-sonnet-5-5` and `claude-haiku-5-5` (subagents).
- The main session wrote its cache with the 1h lifetime; every subagent file used the 5m lifetime. The two have
  different prices, so the split is worth keeping.

## 4. De-duplication evidence

Claude Code writes a reply once for each content block, so one `message.id` appears on several lines.

| File set | Assistant lines | Distinct ids | Ids on more than one line | Most lines for one id | Ids whose duplicates differ |
|----------|-----------------|--------------|---------------------------|-----------------------|------------------------------|
| Main file | 776 | 377 | 238 | 6 | 0 |
| 124 subagent files, together | 3,380 | 1,380 | 1,150 | 12 | 0 |

(All from the snapshot, by `jq`. The reader gives the same line and id counts: 776 and 377, 3,380 and 1,380.)

For every id, the whole `usage` object was identical on every line (`jq` `unique` over each id's `usage` objects
gave one object for every id), so `input_tokens`, `output_tokens`, `cache_read_input_tokens`,
`cache_creation_input_tokens`, `cache_creation`, `server_tool_use` and `service_tier` match. No duplicate differs in
any usage field, so "first", "last" and "max" give the same totals on this data.

**The rule the reader uses:** one record for each `message.id`; when an id repeats, keep the occurrence with the
larger `output_tokens`, the earlier one on a tie. Why: output tokens are the only count that grows while a reply
streams, so the larger one is the later and more complete one, and input and cache counts are fixed for a reply.
The rule matches "first" on this data and does not undercount if a partial line were ever written first. The reader
counts duplicates that differ (`Result.Conflicts`); a non-zero count is a sign the data has changed shape.

The reader de-duplicates within one read only. A reply whose lines fall either side of a saved offset is returned by
both reads; the store must de-duplicate across reads by id (open question 2).

## 5. Independent count

The reader (`tokenscan`, section 6) against `jq`, both run on the snapshot (see the top of this report) and on
nothing else. The `jq` count is the one in the brief: `select(.type=="assistant")`, `unique_by(.message.id)` (keeps
the first line of each id, which equals the reader's rule since no duplicates differ), `group_by(.message.model)`,
summed. The `jq` program was kept in a file and run as `jq -s -f <program> <files>`; for the folder, `find` passed all
124 `agent-*.jsonl` files to one `jq` run, so the count is over the whole folder at once.

| File set | Model | Messages (reader / jq) | Input (reader / jq) | Output (reader / jq) | Cache-read (reader / jq) | Cache-write (reader / jq) |
|----------|-------|------------------------|---------------------|----------------------|--------------------------|---------------------------|
| Main file | claude-opus-5-5 | 377 / 377 | 768 / 768 | 317,497 / 317,497 | 96,613,307 / 96,613,307 | 1,246,889 / 1,246,889 |
| 124 subagent files | claude-haiku-5-5 | 383 / 383 | 794 / 794 | 321,297 / 321,297 | 15,960,680 / 15,960,680 | 3,048,466 / 3,048,466 |
| 124 subagent files | claude-opus-5-5 | 448 / 448 | 896 / 896 | 353,063 / 353,063 | 35,167,040 / 35,167,040 | 2,340,788 / 2,340,788 |
| 124 subagent files | claude-sonnet-5-5 | 549 / 549 | 1,106 / 1,106 | 532,402 / 532,402 | 77,772,636 / 77,772,636 | 2,095,806 / 2,095,806 |

The reader and `jq` agree on every count in every row. The cache-write split also matches: the main file's was all 1h
(1,246,889 at 1h, 0 at 5m) and every subagent file's was all 5m (haiku 3,048,466, opus 2,340,788, sonnet 2,095,806, 0
at 1h), by both. A `jq` run over all 125 files at once gave 4,156 assistant lines and 1,757 distinct ids, equal to
776 + 3,380 and 377 + 1,380, and per-model totals equal to the sums of the rows above (claude-opus-5-5 across both
sets: 825 messages, 670,560 output, 131,780,347 cache-read, 3,587,677 cache-write).

In the offset-0 reads of the whole files above, the reader found 0 malformed, 0 oversized, 0 synthetic and 0 no-usage
lines, in the main file and in the folder. (The one malformed line in section 6 is from a read started at a chosen
offset inside a line, not from the files themselves.)

## 6. Cost of a run

Measured with `internal/transcript/tokenscan`, a development tool that is not part of the `cairnbook` command, on this
machine (macOS, Go 1.26, files in the page cache), on the snapshot. Two or three runs each, so the figures are rough.

| Read | Size read | Lines | Wall time |
|------|-----------|-------|-----------|
| Main file, from offset 0 | 15,683,308 bytes | 6,162 | 58 to 82 ms |
| Main file, from offset 15,300,000 (the incremental case) | 383,308 bytes | 194 | about 2 ms |
| 124 subagent files, from offset 0 | 79,364,850 bytes | 14,033 | 314 to 317 ms |

The reader costs about 4 to 5 ms for each MB, mostly JSON decoding of lines that are mostly not usage. A hook that
reads only the new part (a few lines to a few hundred KB) finishes in a few milliseconds, well inside SessionEnd's
1.5 second budget. A first read of a long session is the slow case, and is still under a tenth of a second for a
15 MB file. A pre-filter that skips decoding lines without `"usage"` would be faster, but it would stop counting
malformed lines, and was not needed.

An offset that falls inside a line starts the read mid-line: that fragment is read as one malformed line and skipped.
The offset 15,300,000 read above was a hand-chosen one, and that read counted exactly one malformed line (the
fragment); the offset-0 reads of the same files counted none. A saved offset is always a line end, so this only
happens to a hand-chosen offset. A test pins it (`TestOffsetInsideALine`).

## 7. Open questions for 8b to 8d

1. **Attribution when no task is active.** A hook can run with no active task or in-progress step. Options: count it
   against the project only; hold it until the next task starts; drop it. The reader does not decide this.
2. **A message whose lines straddle two hook runs.** The reader de-duplicates within one read. The same id can come
   back in the next read, possibly with a larger `output_tokens`. The store should key by `(session, message id)`,
   keep the larger output, and never add twice. Not observed on the real files, but the Stop hook may run before the
   last lines are flushed (the docs say the file may lag).
3. **Resumed or forked sessions.** A resumed or forked session may copy earlier message ids into a new `session_id`
   and file. Whether the ids repeat there was not observable here (no such session in the files read). If they do,
   the key must not include the session, or the copy counts again.
4. **Where the saved offset lives.** Per transcript path, on the machine (a file under the plugin's data folder), or
   on the server. A transcript that shrinks or is replaced makes the offset invalid; `Read` returns an error for an
   offset past the end, and the collector must then restart from 0 and rely on id de-duplication. A file replaced by
   a longer one is not caught: the offset is still inside the file, so the read starts mid-line, or at the wrong
   place, with no error. The collector should save the file's size or a checksum of its first bytes with the offset,
   and restart from 0 when they no longer match.
5. **Timestamps and clocks.** Each line has a `timestamp`; it is kept as a string. A step's start and finish come from
   the server's clock. Attributing a message to a step by comparing the two needs both on one clock, or a rule that
   uses the hook's arrival time instead.
6. **Models without a price.** A model name not in the operator's table gets counts and no cost, and the UI should say
   so. Names seen here carry no date suffix; whether others do was not checked, so matching may need a prefix rule.
7. **Subagent attribution.** SubagentStop names `agent_id` and `agent_transcript_path`. A subagent's own tokens are in
   its own file, so the collector must read that file as well as the main one, from its own offset. Whether subagent
   usage counts toward the task and step that launched it (it normally should) is a rule for 8b.
8. **`iterations` and `server_tool_use`.** `iterations` repeated the top-level counts on every line seen, and web
   tool counts were zero. If a line ever has several iterations, or web tool use is billed, the top-level counts may
   not be the whole usage. Not exercised.
9. **`api-request` and `cost-state` lines.** The main file holds these as well. They were not read; whether they carry
   counts, and whether they would be a second source to cross-check, is unknown.
10. **Cache lifetime and price.** The main session used the 1h cache and the subagents the 5m one, and the two are
    priced differently. The store needs both counts, not only the total, to price a write.
11. **Thinking tokens.** `output_tokens` already includes thinking tokens on every line, so the price table needs only
    one output price.
12. **Line size.** The reader skips any line of more than 16 MiB (`MaxLineBytes`, counting the newline) and counts it. No line anywhere near that was
    seen, but a skipped line is lost usage; 8c should log the count.
13. **Hook timing.** SessionEnd has a 1.5 second budget; reads fit. Whether Stop and PreCompact have a similar limit
    was not checked.
14. **A resumed `Read` and a rewritten line.** Claude Code might rewrite earlier lines in place (not seen). If it did,
    reading from a saved offset would miss the change. Not observed; the id-keyed store is the guard.

## 8. Design

The design that follows this spike was approved by the operator on 2026-12-15 (D43, milestone M6.5). Nothing in it is
built yet.

- Store, rules and cost: DESIGN.md §3.8.
- The collector hook: DESIGN.md §4.1 (8c).
- Pages: DESIGN.md §5.5, Token usage pages (8d).
- The operator's answers, including to the spike's open questions: DESIGN.md §9.
- Calls and rules: CONTRACT.md §4 (`usage_report`), §8 (`ModelPriceSet`), §8.1 (`model_price_list`,
  `usage_summary`) and §9 items 64 to 79.
- Milestone and exit checks: PLAN.md §3 (M6.5, phases 8b, 8c, 8d) and D43.
