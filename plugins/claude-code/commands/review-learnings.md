---
description: Review this project's proposed learnings and suggest a decision on each one. The operator still decides; this changes no status.
argument-hint: [category]
---

Review the proposed learnings of this project with the Cairnbook tools, and suggest a decision on each one with `learning_recommend`. You suggest; the operator decides on the Learnings page. Never call `learning_decide`, and change no file.

1. Call `learning_list` with `status` ["proposed"] and `deferred` false. If `$ARGUMENTS` names a category, pass it as `category`. Skip any learning that already has a `recommendation` from you, unless something it cites has changed.
2. For each learning, gather what it rests on before you judge it:
   - `directive_list`: a directive that already says it means the learning adds nothing.
   - `learning_list` with `status` ["accepted", "applied"], and `search` for its subject: an accepted learning that says the same means this one is a duplicate.
   - its `task_id` with `task_get`, if it names one, to see whether the finding is still true.
3. Choose one verdict:
   - **accept**: one fact, still true, and not said by any directive or accepted learning.
   - **reject**: no longer true, work still to do, a slip of one task only, or already said by a directive.
   - **supersede**: another learning says the same or more. Pass its id as `superseded_by`.
   - **defer**: it may hold, but only later work will show it. Say what would settle it.
4. Call `learning_recommend` with the `id`, the `verdict`, a `reason` of one to three sentences, and `cites`: the `directives`, `learnings` and `tasks` your reason rests on. Cite only what you read in step 2.

When every learning has a suggestion, list them as one line each: the id, the title, the verdict and the reason. Tell the operator to decide on the Learnings page, where each form starts on your suggestion.
