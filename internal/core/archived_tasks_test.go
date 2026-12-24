package core

import (
	"context"
	"testing"
)

// TestArchivedProjectTasksLeaveCrossProjectLists checks the operator's decision of 2026-12-24
// (CONTRACT §9 item 107): the tasks of an archived project are left out of the task lists that span
// projects by default (task_browse with no project, and the dashboard's running list and its running
// and blocked counts, which share one count function); they list when the project is named and when include_archived is set; search
// still finds them; and the archived project still takes an agent's write.
func TestArchivedProjectTasksLeaveCrossProjectLists(t *testing.T) {
	r := newSiRig(t, 0)
	admin := r.addUser("boss", "admin")
	reader := WithCaller(context.Background(), Caller{Agent: "ops", Role: RoleOperator})
	viewer := WithCaller(context.Background(), Caller{Role: RoleViewer})
	keep := WithCaller(context.Background(), Caller{Role: RoleAgent, Project: "p1", Agent: "main"})
	gone := WithCaller(context.Background(), Caller{Role: RoleAgent, Project: "p2", Agent: "main"})

	keepTask, err := r.l.TaskStart(keep, TaskStartRequest{Title: "kept pelican", Goal: "g"})
	if err != nil {
		t.Fatal(err)
	}
	goneTask, err := r.l.TaskStart(gone, TaskStartRequest{Title: "archived pelican", Goal: "g"})
	if err != nil {
		t.Fatal(err)
	}

	browse := func(req TaskBrowseRequest) []string {
		t.Helper()
		page, err := r.l.TaskBrowse(reader, req)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, s := range page.Tasks {
			ids = append(ids, s.ID)
		}
		return ids
	}
	has := func(ids []string, id string) bool {
		for _, x := range ids {
			if x == id {
				return true
			}
		}
		return false
	}

	// Before the archive every list holds both tasks.
	if ids := browse(TaskBrowseRequest{}); !has(ids, keepTask.ID) || !has(ids, goneTask.ID) {
		t.Fatalf("before the archive, task_browse = %v", ids)
	}
	dash, err := r.l.Dashboard(viewer)
	if err != nil {
		t.Fatal(err)
	}
	before := dash.Running.Count

	if err := r.l.ProjectArchive(adminCtx(admin), ProjectArchiveRequest{Project: "p2"}); err != nil {
		t.Fatal(err)
	}

	// Across projects, by default: the archived project's task is absent, the other's present.
	if ids := browse(TaskBrowseRequest{}); has(ids, goneTask.ID) || !has(ids, keepTask.ID) {
		t.Errorf("task_browse across projects = %v, want %s and not %s", ids, keepTask.ID, goneTask.ID)
	}
	page, err := r.l.TaskBrowse(reader, TaskBrowseRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 1 {
		t.Errorf("task_browse total = %d, want 1: the count leaves the archived project out too", page.Total)
	}
	// A status filter and a search word do not bring it back.
	if ids := browse(TaskBrowseRequest{Query: "pelican"}); has(ids, goneTask.ID) || !has(ids, keepTask.ID) {
		t.Errorf("task_browse with a query = %v", ids)
	}
	// Named, it lists; with the opt-in, it lists across projects.
	if ids := browse(TaskBrowseRequest{Project: "p2"}); !has(ids, goneTask.ID) {
		t.Errorf("task_browse of the archived project = %v, want %s", ids, goneTask.ID)
	}
	if ids := browse(TaskBrowseRequest{Project: "p2", IncludeArchived: false}); !has(ids, goneTask.ID) {
		t.Errorf("task_browse of the archived project, opt-in off = %v", ids)
	}
	if ids := browse(TaskBrowseRequest{IncludeArchived: true}); !has(ids, goneTask.ID) || !has(ids, keepTask.ID) {
		t.Errorf("task_browse with include_archived = %v", ids)
	}

	// The dashboard's running list and count leave it out.
	dash, err = r.l.Dashboard(viewer)
	if err != nil {
		t.Fatal(err)
	}
	if dash.Running.Count != before-1 {
		t.Errorf("dashboard running count = %d, want %d", dash.Running.Count, before-1)
	}
	for _, s := range dash.Running.Tasks {
		if s.ID == goneTask.ID {
			t.Errorf("dashboard running list holds the archived project's task %s", s.ID)
		}
	}

	// Search still finds it.
	res, err := r.l.Search(reader, SearchRequest{Query: "pelican", AllProjects: true})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, h := range res.Hits {
		if h.Kind == HitTask && h.ID == goneTask.ID {
			found = true
		}
	}
	if !found {
		t.Errorf("search did not find the archived project's task: %+v", res.Hits)
	}

	// An archived project still takes a write: archive is a view filter, not a lock.
	if _, err := r.l.EventLog(gone, EventLogRequest{TaskID: goneTask.ID, Kind: EventNote, Text: "still writing"}); err != nil {
		t.Errorf("an agent cannot write to an archived project: %v", err)
	}

	// Unarchived, the task is back in the default list.
	if err := r.l.ProjectUnarchive(adminCtx(admin), ProjectArchiveRequest{Project: "p2"}); err != nil {
		t.Fatal(err)
	}
	if ids := browse(TaskBrowseRequest{}); !has(ids, goneTask.ID) {
		t.Errorf("after the unarchive, task_browse = %v", ids)
	}
}
