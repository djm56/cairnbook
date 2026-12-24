package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestSetProjectArchived checks migration 0014's column through the store: an archived project leaves
// ListProjects and stays in ListAllProjects and GetProject with its time; unarchiving puts it back; an
// unknown project is ErrNotFound; and EnsureProject (an agent's call) leaves the archive alone.
func TestSetProjectArchived(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	for _, name := range []string{"alpha", "beta"} {
		if err := EnsureProject(ctx, s, ProjectRow{Name: name, CreatedAt: now, LastSeenAt: now, Settings: "{}"}); err != nil {
			t.Fatal(err)
		}
	}
	names := func(all bool) []string {
		list := ListProjects
		if all {
			list = ListAllProjects
		}
		rows, _, err := list(ctx, s, nil, 10)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range rows {
			out = append(out, r.Name)
		}
		return out
	}

	if err := s.WithTx(ctx, func(q Querier) error { return SetProjectArchived(ctx, q, "beta", &now) }); err != nil {
		t.Fatal(err)
	}
	if got := names(false); len(got) != 1 || got[0] != "alpha" {
		t.Errorf("ListProjects = %v, want [alpha]", got)
	}
	if got := names(true); len(got) != 2 {
		t.Errorf("ListAllProjects = %v, want both", got)
	}
	p, err := GetProject(ctx, s, "beta")
	if err != nil || p.ArchivedAt == nil || !p.ArchivedAt.Equal(now) {
		t.Fatalf("GetProject = %+v, %v", p, err)
	}
	// An agent's call finds the row and moves last_seen_at: the archive stays.
	later := now.Add(time.Hour)
	if err := EnsureProject(ctx, s, ProjectRow{Name: "beta", CreatedAt: later, LastSeenAt: later, Settings: "{}"}); err != nil {
		t.Fatal(err)
	}
	if p, _ := GetProject(ctx, s, "beta"); p.ArchivedAt == nil || !p.LastSeenAt.Equal(later) {
		t.Errorf("after an agent's call: %+v", p)
	}
	// An update of the display name and settings leaves it too.
	if err := UpdateProject(ctx, s, ProjectRow{Name: "beta", DisplayName: "B", Settings: "{}"}); err != nil {
		t.Fatal(err)
	}
	if p, _ := GetProject(ctx, s, "beta"); p.ArchivedAt == nil {
		t.Error("UpdateProject cleared the archive")
	}

	if err := s.WithTx(ctx, func(q Querier) error { return SetProjectArchived(ctx, q, "beta", nil) }); err != nil {
		t.Fatal(err)
	}
	if got := names(false); len(got) != 2 {
		t.Errorf("ListProjects after unarchive = %v", got)
	}
	err = s.WithTx(ctx, func(q Querier) error { return SetProjectArchived(ctx, q, "nope", &now) })
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("an unknown project: %v, want ErrNotFound", err)
	}
}
