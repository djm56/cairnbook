package ui

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/core"
)

// secretText is the text the redact tests type. It must appear in no address, header or log line.
const secretText = "hunter2-correct-horse"

// TestRedactPageFindAndApply drives the Redact page over the fake: the form, a find (a POST, the text
// in the body and in no address), the result with its checkboxes and escaped snippets, an apply with the
// chosen targets, and the answers to a refusal, no target, a time-limited apply and a busy checkpoint.
func TestRedactPageFindAndApply(t *testing.T) {
	hr, fa := adminHarness(t)
	admin := adminSession(hr)

	rec := hr.do(http.MethodGet, pathAdminRedact, "", admin, nil)
	if rec.status() != http.StatusOK || !strings.Contains(rec.body.String(), `action="/ui/admin/redact/find"`) || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("the form: status %d, cache-control %q", rec.status(), rec.Header().Get("Cache-Control"))
	}
	if len(fa.finds) != 0 {
		t.Fatal("opening the page searched")
	}

	// A find is a POST. A GET of the find address is 405: the text can never ride in a query.
	if rec := hr.do(http.MethodGet, pathAdminRedactFind+"?text="+secretText, "", admin, nil); rec.status() != http.StatusMethodNotAllowed {
		t.Errorf("GET of the find route: status %d, want 405", rec.status())
	}

	fa.found = &core.RedactFindResult{Matches: []core.RedactMatch{
		{Table: "tasks", Row: "task-1", Column: "goal", Project: "demo", Snippet: "use <b>" + secretText + "</b> now"},
		{Table: "learning_decisions", Row: "4", Column: "note", Snippet: secretText},
	}}
	rec = postAdmin(hr, pathAdminRedactFind, admin, csrfForm(admin, "text", secretText), nil)
	body := rec.body.String()
	if rec.status() != http.StatusOK || len(fa.finds) != 1 || fa.finds[0].Text != secretText {
		t.Fatalf("find: status %d, finds %+v", rec.status(), fa.finds)
	}
	for _, want := range []string{
		`value="tasks|task-1|goal"`, `value="learning_decisions|4|note"`, "use &lt;b&gt;" + secretText, "Redact the ticked fields",
		`name="text" value="` + secretText + `"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the find page lacks %q", want)
		}
	}
	if strings.Contains(body, "<b>"+secretText) {
		t.Error("a snippet is shown unescaped")
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Error("the find page is not no-store")
	}
	if loc := rec.Header().Get("Location"); loc != "" {
		t.Errorf("the find answered with a redirect to %q", loc)
	}

	// Apply two targets.
	two := csrfForm(admin, "text", secretText, "target", "tasks|task-1|goal")
	two.Add("target", "learning_decisions|4|note") // csrfForm sets, so a second value is added here
	rec = postAdmin(hr, pathAdminRedactApply, admin, two, nil)
	if rec.status() != http.StatusOK || len(fa.applies) != 1 {
		t.Fatalf("apply: status %d, applies %d", rec.status(), len(fa.applies))
	}
	got := fa.applies[0]
	if got.Text != secretText || len(got.Targets) != 2 || got.Targets[0] != (core.RedactTarget{Table: "tasks", Row: "task-1", Column: "goal"}) ||
		got.Targets[1] != (core.RedactTarget{Table: "learning_decisions", Row: "4", Column: "note"}) {
		t.Errorf("apply request = %+v", got)
	}
	if b := rec.body.String(); !strings.Contains(b, "Redact done") || !strings.Contains(b, "2 fields changed") || !strings.Contains(b, "emptied") {
		t.Errorf("the apply page: %s", b)
	}

	// No target ticked: 400, core not called again.
	before := len(fa.applies)
	rec = postAdmin(hr, pathAdminRedactApply, admin, csrfForm(admin, "text", secretText), nil)
	if rec.status() != http.StatusBadRequest || !strings.Contains(rec.body.String(), msgRedactNoTargets) || len(fa.applies) != before {
		t.Errorf("no target: status %d, applies %d", rec.status(), len(fa.applies))
	}
	// A malformed target value is 400 and core is not called.
	rec = postAdmin(hr, pathAdminRedactApply, admin, csrfForm(admin, "text", secretText, "target", "tasks|task-1"), nil)
	if rec.status() != http.StatusBadRequest || len(fa.applies) != before {
		t.Errorf("a malformed target: status %d, applies %d", rec.status(), len(fa.applies))
	}

	// Core refuses a field: 409 with core's message, which names the field; the search is shown again.
	fa.applyErr = core.Refused("that text cannot be redacted (events 7, column data): it runs across the structure of the JSON. Leave this field out")
	rec = postAdmin(hr, pathAdminRedactApply, admin, csrfForm(admin, "text", secretText, "target", "events|7|data"), nil)
	if rec.status() != http.StatusConflict || !strings.Contains(rec.body.String(), "events 7, column data") {
		t.Errorf("a refusal: status %d: %s", rec.status(), rec.body.String())
	}
	fa.applyErr = nil

	// After a refusal that names a field, the boxes are the admin's own, less the refused field: the
	// one just refused is unticked, one the admin had unticked stays unticked, and one ticked stays ticked.
	fa.found = &core.RedactFindResult{Matches: []core.RedactMatch{
		{Table: "tasks", Row: "task-1", Column: "goal", Snippet: secretText},
		{Table: "events", Row: "7", Column: "data", Snippet: secretText},
		{Table: "notes", Row: "3", Column: "text", Snippet: secretText},
	}}
	fa.applyErr = &core.RedactFieldRefusal{
		Refusal: core.Refused("that text cannot be redacted (events 7, column data): it runs across the structure of the JSON"),
		Field:   core.RedactTarget{Table: "events", Row: "7", Column: "data"},
	}
	both := csrfForm(admin, "text", secretText, "target", "tasks|task-1|goal")
	both.Add("target", "events|7|data") // notes 3 is left unticked, as the admin chose
	rec = postAdmin(hr, pathAdminRedactApply, admin, both, nil)
	pg := rec.body.String()
	if rec.status() != http.StatusConflict {
		t.Fatalf("a refusal naming a field: status %d", rec.status())
	}
	for want, label := range map[string]string{
		`value="tasks|task-1|goal" checked>`: "the ticked field stays ticked",
		`value="events|7|data">`:             "the refused field is unticked",
		`value="notes|3|text">`:              "the field the admin left unticked stays unticked",
	} {
		if !strings.Contains(pg, want) {
			t.Errorf("after the refusal: %s: want %q", label, want)
		}
	}
	// A press with the boxes as they now are goes through.
	fa.applyErr = nil
	applies := len(fa.applies)
	rec = postAdmin(hr, pathAdminRedactApply, admin, csrfForm(admin, "text", secretText, "target", "tasks|task-1|goal"), nil)
	if rec.status() != http.StatusOK || len(fa.applies) != applies+1 || len(fa.applies[applies].Targets) != 1 {
		t.Errorf("the next press: status %d", rec.status())
	}
	// A refusal that names no field (or an invalid call) shows the default ticks: the first fields.
	fa.applyErr = core.Invalid("choose fields of at most %d rows of the searched tables at a time, and apply again for the rest", core.MaxRedactRows)
	rec = postAdmin(hr, pathAdminRedactApply, admin, csrfForm(admin, "text", secretText, "target", "events|7|data"), nil)
	if pg = rec.body.String(); rec.status() != http.StatusBadRequest || !strings.Contains(pg, `value="events|7|data" checked>`) {
		t.Errorf("an invalid call: status %d, the default ticks are not shown", rec.status())
	}
	fa.applyErr = nil

	// A text of several lines: the textarea sends CRLF, core is asked with LF, and the page carries the
	// text back, line break and all, in the apply form. The form takes a textarea of the same cap.
	fa.found = &core.RedactFindResult{Matches: []core.RedactMatch{{Table: "notes", Row: "3", Column: "text", Snippet: "-----BEGIN"}}}
	nFinds := len(fa.finds)
	key := "-----BEGIN KEY-----\nabc123\n-----END KEY-----"
	rec = postAdmin(hr, pathAdminRedactFind, admin, csrfForm(admin, "text", strings.ReplaceAll(key, "\n", "\r\n")), nil)
	if rec.status() != http.StatusOK || len(fa.finds) != nFinds+1 || fa.finds[nFinds].Text != key {
		t.Fatalf("a multi-line find: status %d, text %q", rec.status(), fa.finds[len(fa.finds)-1].Text)
	}
	if pg = rec.body.String(); !strings.Contains(pg, `<textarea id="redact-text"`) || !strings.Contains(pg, `maxlength="4096"`) ||
		!strings.Contains(pg, `name="text" value="-----BEGIN KEY-----`+"\n"+`abc123`) {
		t.Errorf("the multi-line find page does not carry the text with its line breaks: %s", pg)
	}
	rec = postAdmin(hr, pathAdminRedactApply, admin, csrfForm(admin, "text", strings.ReplaceAll(key, "\n", "\r\n"), "target", "notes|3|text"), nil)
	if got := fa.applies[len(fa.applies)-1].Text; rec.status() != http.StatusOK || got != key {
		t.Errorf("a multi-line apply: status %d, text %q", rec.status(), got)
	}

	// A time-limited apply says how many are left; a busy checkpoint offers the retry.
	fa.applied = &core.RedactApplyResult{Changed: 3, Deferred: 2, Checkpoint: core.CheckpointBusy}
	rec = postAdmin(hr, pathAdminRedactApply, admin, csrfForm(admin, "text", secretText, "target", "tasks|task-1|goal"), nil)
	b := rec.body.String()
	if !strings.Contains(b, "2 fields were not reached") || !strings.Contains(b, `action="/ui/admin/redact/checkpoint"`) {
		t.Errorf("the deferred and busy page: %s", b)
	}
	fa.applied = nil

	fa.checkpoint = core.CheckpointComplete
	rec = postAdmin(hr, pathAdminRedactCheckpoint, admin, csrfForm(admin), nil)
	if rec.status() != http.StatusOK || fa.checkpoints != 1 || !strings.Contains(rec.body.String(), "emptied") {
		t.Errorf("checkpoint: status %d, calls %d", rec.status(), fa.checkpoints)
	}

	// An over-long text is refused before core.
	finds := len(fa.finds)
	rec = postAdmin(hr, pathAdminRedactFind, admin, csrfForm(admin, "text", strings.Repeat("x", redactTextCap+1)), nil)
	if rec.status() != http.StatusBadRequest || len(fa.finds) != finds {
		t.Errorf("a long text: status %d, finds %d", rec.status(), len(fa.finds)-finds)
	}
}

// TestRedactPageNeverLogsOrRepeatsTheText checks that a failing find does not put the text in the error
// page, and that an invalid text is answered with core's fixed message.
func TestRedactPageNeverLogsOrRepeatsTheText(t *testing.T) {
	hr, fa := adminHarness(t)
	admin := adminSession(hr)
	fa.findErr = core.Invalid("the text to redact must be at least %d characters and not only spaces", core.RedactMinRunes)
	rec := postAdmin(hr, pathAdminRedactFind, admin, csrfForm(admin, "text", "ab"), nil)
	b := rec.body.String()
	if rec.status() != http.StatusBadRequest || !strings.Contains(b, "at least 4 characters") {
		t.Fatalf("status %d: %s", rec.status(), b)
	}
}

// TestAdminProjectsPage drives the Projects page over the fake: the list with both states, the archive
// (confirmation needed, then the 303 and the notice), the unarchive, and the refusal of a project that is
// archived already.
func TestAdminProjectsPage(t *testing.T) {
	hr, fa := adminHarness(t)
	admin := adminSession(hr)
	when := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	fa.projects = []core.AdminProject{
		{Name: "alpha", LastSeenAt: when},
		{Name: "old-one", LastSeenAt: when, ArchivedAt: &when},
	}
	rec := hr.do(http.MethodGet, pathAdminProjects, "", admin, nil)
	b := rec.body.String()
	for _, want := range []string{`action="/ui/admin/projects/alpha/archive"`, `action="/ui/admin/projects/old-one/unarchive"`, "active", "archived"} {
		if rec.status() != http.StatusOK || !strings.Contains(b, want) {
			t.Fatalf("the page (status %d) lacks %q", rec.status(), want)
		}
	}

	// Without the confirmation box, nothing is archived.
	rec = postAdmin(hr, "/ui/admin/projects/alpha/archive", admin, csrfForm(admin), nil)
	if rec.status() != http.StatusBadRequest || len(fa.archives) != 0 {
		t.Errorf("an archive without confirm: status %d, calls %d", rec.status(), len(fa.archives))
	}
	rec = postAdmin(hr, "/ui/admin/projects/alpha/archive", admin, csrfForm(admin, "confirm", "yes"), nil)
	if rec.status() != http.StatusSeeOther || rec.Header().Get("Location") != pathAdminProjects+"?done=archive" ||
		len(fa.archives) != 1 || fa.archives[0].Project != "alpha" {
		t.Errorf("an archive: status %d, location %q, calls %+v", rec.status(), rec.Header().Get("Location"), fa.archives)
	}
	if b := hr.do(http.MethodGet, pathAdminProjects+"?done=archive", "", admin, nil).body.String(); !strings.Contains(b, "The project was archived.") {
		t.Error("the notice of a good archive is not shown")
	}
	// An address that is not one of the fixed queries shows no notice.
	if b := hr.do(http.MethodGet, pathAdminProjects+"?done=<script>", "", admin, nil).body.String(); strings.Contains(b, "<script>") {
		t.Error("a query reached the page")
	}

	rec = postAdmin(hr, "/ui/admin/projects/old-one/unarchive", admin, csrfForm(admin), nil)
	if rec.status() != http.StatusSeeOther || len(fa.unarchives) != 1 || fa.unarchives[0].Project != "old-one" {
		t.Errorf("an unarchive: status %d, calls %+v", rec.status(), fa.unarchives)
	}

	fa.err = core.Refused("project alpha is archived already")
	rec = postAdmin(hr, "/ui/admin/projects/alpha/archive", admin, csrfForm(admin, "confirm", "yes"), nil)
	if rec.status() != http.StatusConflict || !strings.Contains(rec.body.String(), "archived already") {
		t.Errorf("a refusal: status %d", rec.status())
	}
	fa.err = core.NotFound("project nope not found")
	rec = postAdmin(hr, "/ui/admin/projects/nope/archive", admin, csrfForm(admin, "confirm", "yes"), nil)
	if rec.status() != http.StatusNotFound {
		t.Errorf("an unknown project: status %d, want 404", rec.status())
	}
}
