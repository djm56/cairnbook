package server

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/djm56/cairnbook/internal/core"
)

// dataSecret is the text the end-to-end tests redact.
const dataSecret = "hunter2-correct-horse"

// seedDataProjects makes two projects through core, each with one task whose goal holds the secret, and
// returns the task ids (acme-api first, acme-web second).
func seedDataProjects(t *testing.T, e *adminEnv) (apiTask, webTask string) {
	t.Helper()
	svc := core.NewLocal(e.st)
	start := func(project string) string {
		ctx := core.WithCaller(context.Background(), core.Caller{Project: project, Agent: "main", Role: core.RoleAgent})
		res, err := svc.TaskStart(ctx, core.TaskStartRequest{Title: "A task of " + project, Goal: "deploy with the key " + dataSecret + " today"})
		if err != nil {
			t.Fatalf("task_start %s: %v", project, err)
		}
		return res.ID
	}
	return start("acme-api"), start("acme-web")
}

// TestRedactThroughTheUIHidesTheTextEverywhere finds a text through the Redact page and applies it, over
// the real server, core and store, then reads the task through the page, the search page and core: the
// text is in none of them, the marker is, the audit row names the place and not the text, and the log
// holds no text. The find is a POST, so no address carries the text.
func TestRedactThroughTheUIHidesTheTextEverywhere(t *testing.T) {
	e := newAdminEnv(t)
	apiTask, _ := seedDataProjects(t, e)

	resp, body := e.post(nil, "/ui/admin/redact/find", url.Values{"text": {dataSecret}})
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `value="tasks|`+apiTask+`|goal"`) || resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("find: status %d, cache-control %q", resp.StatusCode, resp.Header.Get("Cache-Control"))
	}

	// The reads that are checked before and after. Each negative check after the redact pairs with the
	// same read before it, which must show the text or the link: a read that could never show it would
	// pass for nothing. The page's own search echoes the query typed, so it is checked for the task's
	// link only. The API is reached over HTTP with a key of each scope (the wire layer and the routes).
	taskLink := "/ui/p/acme-api/tasks/" + apiTask
	boss := e.stored("boss").ID
	agentKey, _ := e.key(boss, "boss-agent", "agent")
	opKey, _ := e.key(boss, "boss-op", "operator")
	apiGet := func() string { // the agent's task_get of the task, as JSON text
		resp, out := send(t, e.c, http.MethodPost, e.base+"/v1/agent/task_get", `{"id":"`+apiTask+`"}`, callHeaders(agentKey))
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("task_get over HTTP: status %d: %s", resp.StatusCode, out)
		}
		return string(out)
	}
	apiBrowse := func(query string) string { // the operator's task_browse of a word, as JSON text
		resp, out := send(t, e.c, http.MethodPost, e.base+"/v1/operator/task_browse", `{"query":"`+query+`"}`, callHeaders(opKey))
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("task_browse over HTTP: status %d: %s", resp.StatusCode, out)
		}
		return string(out)
	}
	_, pageBefore := e.get(nil, taskLink)
	_, searchBefore := e.get(nil, "/ui/search?q=correct")
	if !strings.Contains(pageBefore, "deploy with the key "+dataSecret) {
		t.Fatal("before the redact the task page does not show the text: the checks after it would prove nothing")
	}
	if !strings.Contains(searchBefore, taskLink) {
		t.Fatal("before the redact the search page does not link the task: the search check after it would prove nothing")
	}
	if got := apiGet(); !strings.Contains(got, dataSecret) {
		t.Fatalf("before the redact the API task_get does not hold the text: %s", got)
	}
	if got := apiBrowse("hunter2"); !strings.Contains(got, apiTask) {
		t.Fatalf("before the redact the API task_browse does not find the task by the text: %s", got)
	}

	resp, body = e.post(nil, "/ui/admin/redact/apply", url.Values{"text": {dataSecret}, "target": {"tasks|" + apiTask + "|goal"}})
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Redact done") || !strings.Contains(body, "1 field changed") {
		t.Fatalf("apply: status %d: %s", resp.StatusCode, body)
	}

	// The task page, the search and the API, over HTTP. acme-web's task still holds the text (it was
	// not chosen), so every check is on acme-api's task.
	resp, got := e.get(nil, taskLink)
	if resp.StatusCode != http.StatusOK || strings.Contains(got, dataSecret) || !strings.Contains(got, "[redacted]") {
		t.Errorf("the task page after the redact: status %d, holds the text %v, shows the marker %v",
			resp.StatusCode, strings.Contains(got, dataSecret), strings.Contains(got, "[redacted]"))
	}
	if _, got := e.get(nil, "/ui/search?q=correct"); strings.Contains(got, taskLink) {
		t.Error("the search still finds the redacted task by a word of the text")
	}
	if got := apiGet(); strings.Contains(got, dataSecret) || !strings.Contains(got, "[redacted]") {
		t.Errorf("the API task_get after the redact: %s", got)
	}
	if got := apiBrowse("hunter2"); strings.Contains(got, apiTask) || strings.Contains(got, dataSecret) {
		t.Errorf("the API task_browse still finds the redacted task by the text: %s", got)
	}
	// The task is still listed: a redact keeps the row and its id (the list shows the title, which
	// never held the text, so this is a check that the row survives, not that the text is gone).
	if got := apiBrowse("task"); !strings.Contains(got, apiTask) {
		t.Errorf("the redacted task left the API list: %s", got)
	}

	// The audit row names the place and never the text.
	var detail string
	if err := e.st.QueryRowContext(context.Background(), `SELECT detail FROM account_events WHERE action = 'text.redact'`).Scan(&detail); err != nil {
		t.Fatalf("no text.redact event: %v", err)
	}
	if strings.Contains(detail, "hunter2") || !strings.Contains(detail, apiTask) {
		t.Errorf("event detail = %s", detail)
	}
	if strings.Contains(e.logs.String(), dataSecret) || strings.Contains(e.logs.String(), "hunter2") {
		t.Error("the log holds the text")
	}
	// A second find lists only the task that was not chosen.
	if _, body := e.post(nil, "/ui/admin/redact/find", url.Values{"text": {dataSecret}}); strings.Contains(body, `value="tasks|`+apiTask+`|goal"`) {
		t.Error("a second find still finds the redacted field")
	}
}

// TestRedactIsForAnAdminOnlyOverTheRealServer repeats the role check on the three redact posts with a
// real operator session, which must be 403 with nothing written.
func TestRedactIsForAnAdminOnlyOverTheRealServer(t *testing.T) {
	e := newAdminEnv(t)
	apiTask, _ := seedDataProjects(t, e)
	e.user("ana", "operator")
	ana := signedIn(t, e.c, e.base, "ana", adminPW)
	for _, p := range []string{"/ui/admin/redact/find", "/ui/admin/redact/apply", "/ui/admin/redact/checkpoint"} {
		resp, body := e.post(ana, p, url.Values{"text": {dataSecret}, "target": {"tasks|" + apiTask + "|goal"}})
		if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "This needs an admin.") || strings.Contains(body, dataSecret) {
			t.Errorf("POST %s as an operator: status %d", p, resp.StatusCode)
		}
	}
	if n := eventRows(t, e.st, "text.redact"); n != 0 {
		t.Errorf("%d text.redact events after refused posts", n)
	}
}

// TestArchiveHidesAProjectAndKeepsItsRows archives a project through the Projects page and reads the
// project lists through the page, the menu, core (the operator API and the CLI call it) and the named
// read: the project is in none of the lists, every row is still there, and unarchiving puts it back.
func TestArchiveHidesAProjectAndKeepsItsRows(t *testing.T) {
	e := newAdminEnv(t)
	_, webTask := seedDataProjects(t, e)
	count := func(q string) int {
		var n int
		if err := e.st.QueryRowContext(context.Background(), q).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	rows := func() [3]int {
		return [3]int{count(`SELECT COUNT(*) FROM tasks WHERE project = 'acme-web'`), count(`SELECT COUNT(*) FROM events WHERE project = 'acme-web'`),
			count(`SELECT COUNT(*) FROM projects`)}
	}
	before := rows()
	svc := core.NewLocal(e.st)
	op := core.WithCaller(context.Background(), core.Caller{Agent: "ops", Role: core.RoleOperator})
	names := func() []string {
		list, err := svc.ProjectList(op, core.ProjectListRequest{})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, p := range list.Projects {
			out = append(out, p.Name)
		}
		return out
	}
	if got := names(); len(got) != 2 {
		t.Fatalf("projects before = %v", got)
	}
	// Positive controls: before the archive, each page below does link the project, so the absence
	// checks after it can fail. The menu lists a project as a link to its learnings; the Projects page
	// links its settings. Over HTTP, the operator API lists both projects and no page says "archived".
	menuLink, settingsLink := "/ui/p/acme-web/learnings", "/ui/projects/acme-web/settings"
	listPages := []string{"/ui/projects", "/ui/", "/ui/tasks"}
	for _, path := range listPages {
		if _, got := e.get(nil, path); !strings.Contains(got, menuLink) && !strings.Contains(got, settingsLink) {
			t.Fatalf("before the archive GET %s does not link the project: its absence after would prove nothing", path)
		}
	}
	boss := e.stored("boss").ID
	opKey, _ := e.key(boss, "boss-op", "operator")
	apiProjects := func() string {
		resp, out := send(t, e.c, http.MethodPost, e.base+"/v1/operator/project_list", `{}`, callHeaders(opKey))
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("project_list over HTTP: status %d: %s", resp.StatusCode, out)
		}
		return string(out)
	}
	if got := apiProjects(); !strings.Contains(got, "acme-web") || !strings.Contains(got, "acme-api") {
		t.Fatalf("before the archive the API project_list lacks a project: %s", got)
	}
	// The pages of the project itself, which carry the archived mark once it is archived.
	webPages := []string{"/ui/p/acme-web/tasks/" + webTask, "/ui/p/acme-web/learnings", "/ui/projects/acme-web/settings", "/ui/tasks?project=acme-web"}
	for _, path := range webPages {
		resp, got := e.get(nil, path)
		if resp.StatusCode != http.StatusOK || strings.Contains(got, "This project is archived") {
			t.Fatalf("before the archive GET %s: status %d, or it already says archived", path, resp.StatusCode)
		}
	}

	// The all-projects task list shows the task before the archive, so the absence check after it
	// cannot pass for want of the id ever being rendered there.
	if _, got := e.get(nil, "/ui/tasks"); !strings.Contains(got, webTask) {
		t.Fatal("before the archive the all-projects task list does not show the task")
	}

	// Archive needs the confirmation.
	if resp, _ := e.post(nil, "/ui/admin/projects/acme-web/archive", url.Values{}); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("archive without confirm: status %d, want 400", resp.StatusCode)
	}
	resp, _ := e.post(nil, "/ui/admin/projects/acme-web/archive", url.Values{"confirm": {"yes"}})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/ui/admin/projects?done=archive" {
		t.Fatalf("archive: status %d, location %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if got := names(); len(got) != 1 || got[0] != "acme-api" {
		t.Errorf("project_list after the archive = %v, want only acme-api", got)
	}
	for _, path := range listPages {
		if _, got := e.get(nil, path); strings.Contains(got, menuLink) || strings.Contains(got, settingsLink) {
			t.Errorf("GET %s still lists the archived project", path)
		}
	}
	if got := apiProjects(); strings.Contains(got, "acme-web") || !strings.Contains(got, "acme-api") {
		t.Errorf("the API project_list after the archive: %s", got)
	}
	// The project's own pages still open, and say it is archived (the note in the layout). The task
	// filter keeps the project selected and marked.
	for _, path := range webPages {
		resp, got := e.get(nil, path)
		if resp.StatusCode != http.StatusOK || !strings.Contains(got, "This project is archived") {
			t.Errorf("GET %s after the archive: status %d, no archived note", path, resp.StatusCode)
		}
	}
	if _, got := e.get(nil, "/ui/tasks?project=acme-web"); !strings.Contains(got, `value="acme-web" selected`) || !strings.Contains(got, "acme-web (archived)") {
		t.Error("the task filter does not keep the archived project selected and marked")
	}
	// The operator's decision of 2026-12-24: the all-projects list leaves the archived project's task
	// out by default, and the list filtered to the project still shows it (checked above, in webPages).
	if _, got := e.get(nil, "/ui/tasks"); strings.Contains(got, webTask) {
		t.Error("the all-projects task list still shows the task of the archived project")
	}
	if _, got := e.get(nil, "/ui/tasks?project=acme-web"); !strings.Contains(got, webTask) {
		t.Error("the task list filtered to the archived project lost its task")
	}
	if _, got := e.get(nil, "/ui/tasks?project=acme-api"); strings.Contains(got, "(archived)") {
		t.Error("an active project's filter says archived")
	}
	if _, got := e.get(nil, "/ui/projects"); !strings.Contains(got, "acme-api") {
		t.Error("the Projects page lost the active project")
	}
	// The admin page still lists it, with the way back, and the named read still finds it, marked.
	if _, got := e.get(nil, "/ui/admin/projects"); !strings.Contains(got, "/ui/admin/projects/acme-web/unarchive") ||
		!strings.Contains(got, `href="/ui/projects/acme-web/settings"`) {
		t.Error("the admin page does not offer the unarchive, or does not link the project's name")
	}
	one, err := svc.ProjectList(op, core.ProjectListRequest{Project: "acme-web"})
	if err != nil || len(one.Projects) != 1 || !one.Projects[0].Archived {
		t.Errorf("named read of the archived project = %+v, %v", one, err)
	}
	if after := rows(); after != before {
		t.Errorf("row counts changed by an archive: before %v, after %v", before, after)
	}
	if n := eventRows(t, e.st, "project.archive"); n != 1 {
		t.Errorf("%d project.archive events, want 1", n)
	}
	// Archiving twice is refused.
	if resp, _ := e.post(nil, "/ui/admin/projects/acme-web/archive", url.Values{"confirm": {"yes"}}); resp.StatusCode != http.StatusConflict {
		t.Errorf("a second archive: status %d, want 409", resp.StatusCode)
	}

	// Not an admin: refused, nothing changes.
	e.user("ana", "operator")
	ana := signedIn(t, e.c, e.base, "ana", adminPW)
	if resp, _ := e.post(ana, "/ui/admin/projects/acme-api/archive", url.Values{"confirm": {"yes"}}); resp.StatusCode != http.StatusForbidden {
		t.Errorf("an operator's archive: status %d, want 403", resp.StatusCode)
	}
	if got := names(); len(got) != 1 {
		t.Errorf("projects after refused archive = %v", got)
	}

	// Unarchive puts it back.
	if resp, _ := e.post(nil, "/ui/admin/projects/acme-web/unarchive", url.Values{}); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("unarchive: status %d", resp.StatusCode)
	}
	if got := names(); len(got) != 2 {
		t.Errorf("project_list after the unarchive = %v", got)
	}
	for _, path := range webPages {
		if _, got := e.get(nil, path); strings.Contains(got, "This project is archived") {
			t.Errorf("GET %s still says archived after the unarchive", path)
		}
	}
	for _, path := range listPages {
		if _, got := e.get(nil, path); !strings.Contains(got, menuLink) && !strings.Contains(got, settingsLink) {
			t.Errorf("GET %s does not list the project again after the unarchive", path)
		}
	}
	if after := rows(); after != before {
		t.Errorf("row counts changed by the round trip: before %v, after %v", before, after)
	}
	if n := eventRows(t, e.st, "project.unarchive"); n != 1 {
		t.Errorf("%d project.unarchive events, want 1", n)
	}
}
