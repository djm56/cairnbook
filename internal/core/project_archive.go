package core

import (
	"context"
	"errors"
	"time"

	"github.com/djm56/cairnbook/internal/store"
)

// Project archive (CONTRACT §9 item 107). An admin archives a project to hide it: it leaves the
// project lists and the navigation (Local.ProjectList without a name, which the web UI, the operator
// API and the CLI all use), and every row of it is kept. Archiving changes one column and deletes
// nothing, and unarchiving puts the project back. The calls are admin calls in the sense of item 81.
//
// What an archived project still does was decided by the operator on 2026-12-24: archive is a view
// filter, not a lock. An agent that names it still reads and writes it (EnsureProject finds the row and
// moves last_seen_at on), a claim of its tasks works as before, and a direct address (the project's pages
// by name) still opens, with the project marked archived. A task list filtered to the project still shows
// its tasks. Its tasks leave the task lists that span projects by default (TaskBrowse, and the dashboard's
// running list and counts), and come back with TaskBrowseRequest.IncludeArchived. Search still finds them.
// The lists of projects, which are what the project switcher and the Projects page draw, leave it out too.

// AdminProject is one project as the admin's project page shows it, archived ones included.
type AdminProject struct {
	Name        string     `json:"name"`
	DisplayName string     `json:"display_name,omitempty"`
	LastSeenAt  time.Time  `json:"last_seen_at"`
	ArchivedAt  *time.Time `json:"archived_at,omitempty"`
}

// ProjectArchiveRequest names the project to archive or unarchive. RemoteAddr is the client address
// the audit event records.
type ProjectArchiveRequest struct {
	Project    string
	RemoteAddr string
}

// ProjectAdminList lists every project, archived ones included, in name order (admin call, rule 13).
// It reads the whole list in one snapshot, so the page can show each project's state.
// Errors: session_required, admin_only.
func (l *Local) ProjectAdminList(ctx context.Context) ([]AdminProject, error) {
	c, err := adminFor(ctx)
	if err != nil {
		return nil, err
	}
	out := []AdminProject{}
	err = l.st.WithReadTx(ctx, func(q store.Querier) error {
		if _, err := requireActor(ctx, q, c, true); err != nil {
			return err
		}
		var after *string
		for {
			rows, more, err := store.ListAllProjects(ctx, q, after, MaxLimit)
			if err != nil {
				return err
			}
			for _, r := range rows {
				out = append(out, AdminProject{Name: r.Name, DisplayName: r.DisplayName, LastSeenAt: r.LastSeenAt, ArchivedAt: r.ArchivedAt})
			}
			if !more || len(rows) == 0 {
				return nil
			}
			after = &rows[len(rows)-1].Name
		}
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ProjectArchive hides a project from the project lists and the navigation (admin call, rule 13),
// keeping every row. One account event, project.archive, names the project. Errors: session_required,
// admin_only, invalid for a bad name, not_found for no such project, refused when it is archived
// already.
func (l *Local) ProjectArchive(ctx context.Context, req ProjectArchiveRequest) error {
	return l.setProjectArchived(ctx, req, true)
}

// ProjectUnarchive puts an archived project back in the lists (admin call, rule 13). One account event,
// project.unarchive, names the project. Errors: session_required, admin_only, invalid for a bad name,
// not_found for no such project, refused when it is not archived.
func (l *Local) ProjectUnarchive(ctx context.Context, req ProjectArchiveRequest) error {
	return l.setProjectArchived(ctx, req, false)
}

// setProjectArchived is the body of ProjectArchive and ProjectUnarchive: the admin is read again in the
// transaction, the project is read, the one column is written and the event is appended, together.
func (l *Local) setProjectArchived(ctx context.Context, req ProjectArchiveRequest, archive bool) error {
	c, err := adminFor(ctx)
	if err != nil {
		return err
	}
	if !ValidProjectName(req.Project) {
		return Invalid("project name %q is not valid: lowercase letters and digits in hyphen-separated groups, at most 64 characters", req.Project)
	}
	return l.st.WithTx(ctx, func(q store.Querier) error {
		now := l.now()
		if _, err := requireActor(ctx, q, c, true); err != nil {
			return err
		}
		p, err := store.GetProject(ctx, q, req.Project)
		if errors.Is(err, store.ErrNotFound) {
			return NotFound("project %s not found", req.Project)
		}
		if err != nil {
			return err
		}
		action := "project.archive"
		var at *time.Time
		switch {
		case archive && p.ArchivedAt != nil:
			return Refused("project %s is archived already", req.Project)
		case !archive && p.ArchivedAt == nil:
			return Refused("project %s is not archived", req.Project)
		case archive:
			at = &now
		default:
			action = "project.unarchive"
		}
		if err := store.SetProjectArchived(ctx, q, req.Project, at); err != nil {
			return err
		}
		return actorOf(c, req.RemoteAddr).emit(ctx, q, now, action, 0, 0, map[string]any{"project": req.Project})
	})
}
