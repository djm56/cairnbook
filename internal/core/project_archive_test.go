package core

import (
	"context"
	"strings"
	"testing"
)

// TestProjectArchiveHidesAndKeeps checks the archive calls of CONTRACT §9 item 107 on the real core and
// store: an archived project leaves the lists and stays readable by name; no row is changed or deleted;
// unarchiving restores it; each change writes one account event that names the project; a repeat, an
// unknown project and a bad name are refused; and the admin list still shows an archived project.
func TestProjectArchiveHidesAndKeeps(t *testing.T) {
	r := newSiRig(t, 0)
	admin := r.addUser("boss", "admin")
	r.rdSeed("learning_decisions") // project p1 and task-1
	ctx := adminCtx(admin)
	reader := WithCaller(context.Background(), Caller{Agent: "ops", Role: RoleOperator})
	// A second project, made the way every project is: by an agent's first call.
	other := WithCaller(context.Background(), Caller{Role: RoleAgent, Project: "p2", Agent: "main"})
	p2Task, err := r.l.TaskStart(other, TaskStartRequest{Title: "t", Goal: "g"})
	if err != nil {
		t.Fatal(err)
	}

	names := func() string {
		list, err := r.l.ProjectList(reader, ProjectListRequest{})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, p := range list.Projects {
			out = append(out, p.Name)
		}
		return strings.Join(out, ",")
	}
	count := func(q string) int {
		var n int
		if err := r.st.QueryRowContext(context.Background(), q).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	tables := func() [4]int {
		return [4]int{count(`SELECT COUNT(*) FROM tasks`), count(`SELECT COUNT(*) FROM events`), count(`SELECT COUNT(*) FROM projects`), count(`SELECT COUNT(*) FROM sessions`)}
	}
	if got := names(); got != "p1,p2" {
		t.Fatalf("projects = %q", got)
	}
	before := tables()

	if err := r.l.ProjectArchive(ctx, ProjectArchiveRequest{Project: "p2", RemoteAddr: "192.0.2.9"}); err != nil {
		t.Fatal(err)
	}
	if got := names(); got != "p1" {
		t.Errorf("projects after the archive = %q, want p1", got)
	}
	if one, err := r.l.ProjectList(reader, ProjectListRequest{Project: "p2"}); err != nil || len(one.Projects) != 1 || !one.Projects[0].Archived {
		t.Errorf("named read = %+v, %v", one, err)
	}
	all, err := r.l.ProjectAdminList(ctx)
	if err != nil || len(all) != 2 || all[1].Name != "p2" || all[1].ArchivedAt == nil || all[0].ArchivedAt != nil {
		t.Errorf("admin list = %+v, %v", all, err)
	}
	if after := tables(); after != before {
		t.Errorf("an archive changed the row counts: before %v, after %v", before, after)
	}
	// An agent still writes to it: the answer to the open point, as built (CONTRACT item 107).
	if _, err := r.l.EventLog(other, EventLogRequest{TaskID: p2Task.ID, Kind: EventNote, Text: "still writing"}); err != nil {
		t.Errorf("an agent cannot write to an archived project: %v", err)
	}
	before = tables() // the agent's event is a new row, so the round trip below starts from here

	// The event names the project and the admin, and holds nothing else.
	evs := r.acctEvents("project.archive")
	if len(evs) != 1 || !strings.Contains(evs[0].Detail, `"project":"p2"`) || evs[0].ActorUser.Int64 != admin {
		t.Fatalf("archive events = %+v", evs)
	}

	wantKind(t, r.l.ProjectArchive(ctx, ProjectArchiveRequest{Project: "p2"}), KindRefused, "a second archive")
	wantKind(t, r.l.ProjectUnarchive(ctx, ProjectArchiveRequest{Project: "p1"}), KindRefused, "an unarchive of an active project")
	wantKind(t, r.l.ProjectArchive(ctx, ProjectArchiveRequest{Project: "nope"}), KindNotFound, "an unknown project")
	wantKind(t, r.l.ProjectArchive(ctx, ProjectArchiveRequest{Project: "Not Valid!"}), KindInvalid, "a bad name")
	if n := len(r.acctEvents("")); n != 1 {
		t.Errorf("refused calls wrote events: %d in all", n)
	}

	if err := r.l.ProjectUnarchive(ctx, ProjectArchiveRequest{Project: "p2"}); err != nil {
		t.Fatal(err)
	}
	if got := names(); got != "p1,p2" {
		t.Errorf("projects after the unarchive = %q", got)
	}
	if after := tables(); after != before {
		t.Errorf("the round trip changed the row counts: before %v, after %v", before, after)
	}
	if evs := r.acctEvents("project.unarchive"); len(evs) != 1 {
		t.Errorf("unarchive events = %+v", evs)
	}
}
