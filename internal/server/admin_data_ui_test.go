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
	if resp, _ := e.get(nil, "/ui/search?q="+dataSecret); resp.StatusCode != http.StatusOK {
		t.Fatalf("search before: status %d", resp.StatusCode)
	}

	resp, body = e.post(nil, "/ui/admin/redact/apply", url.Values{"text": {dataSecret}, "target": {"tasks|" + apiTask + "|goal"}})
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Redact done") || !strings.Contains(body, "1 field changed") {
		t.Fatalf("apply: status %d: %s", resp.StatusCode, body)
	}

	// The pages that list tasks: acme-web's task still holds the text (it was not chosen), so the
	// checks are on acme-api's task, whose page, listing and search hit must be clean. The search page
	// echoes the query typed, so it is not scanned for the text, only for the redacted task's link.
	taskLink := "/ui/p/acme-api/tasks/" + apiTask
	for _, path := range []string{taskLink, "/ui/tasks"} {
		resp, got := e.get(nil, path)
		if resp.StatusCode != http.StatusOK {
			t.Errorf("GET %s: status %d", path, resp.StatusCode)
		}
		if strings.Contains(got, "deploy with the key "+dataSecret) && strings.Contains(path, apiTask) {
			t.Errorf("GET %s still shows the text", path)
		}
	}
	if _, got := e.get(nil, "/ui/search?q=correct"); strings.Contains(got, taskLink) {
		t.Error("the search still finds the redacted task by a word of the text")
	}
	if _, got := e.get(nil, "/ui/p/acme-api/tasks/"+apiTask); !strings.Contains(got, "[redacted]") {
		t.Error("the task page does not show the marker")
	}

	// Through core as an agent and as an operator (the reads the API and the CLI make).
	svc := core.NewLocal(e.st)
	agent := core.WithCaller(context.Background(), core.Caller{Project: "acme-api", Agent: "main", Role: core.RoleAgent})
	d, err := svc.TaskGet(agent, core.TaskGetRequest{ID: apiTask})
	if err != nil || strings.Contains(d.Task.Goal, dataSecret) || !strings.Contains(d.Task.Goal, "[redacted]") {
		t.Errorf("task_get: goal %q, err %v", d.Task.Goal, err)
	}
	op := core.WithCaller(context.Background(), core.Caller{Agent: "ops", Role: core.RoleOperator})
	found, err := svc.TaskBrowse(op, core.TaskBrowseRequest{Query: "hunter2"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tk := range found.Tasks {
		if tk.ID == apiTask {
			t.Error("task_browse still finds the redacted task by the text")
		}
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
	seedDataProjects(t, e)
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
	for _, path := range []string{"/ui/projects", "/ui/", "/ui/tasks"} {
		// The menu lists a project as a link to its learnings; the Projects page links its settings.
		if _, got := e.get(nil, path); strings.Contains(got, "/ui/p/acme-web/learnings") || strings.Contains(got, "/ui/projects/acme-web/settings") {
			t.Errorf("GET %s still lists the archived project", path)
		}
	}
	if _, got := e.get(nil, "/ui/projects"); !strings.Contains(got, "acme-api") {
		t.Error("the Projects page lost the active project")
	}
	// The admin page still lists it, with the way back, and the named read still finds it, marked.
	if _, got := e.get(nil, "/ui/admin/projects"); !strings.Contains(got, "/ui/admin/projects/acme-web/unarchive") {
		t.Error("the admin page does not offer the unarchive")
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
	if after := rows(); after != before {
		t.Errorf("row counts changed by the round trip: before %v, after %v", before, after)
	}
	if n := eventRows(t, e.st, "project.unarchive"); n != 1 {
		t.Errorf("%d project.unarchive events, want 1", n)
	}
}
