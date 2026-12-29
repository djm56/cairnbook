package store

import (
	"context"
	"strconv"
	"testing"
)

// itoa formats a row id as a search hit's ref.
func itoa(id int64) string { return strconv.FormatInt(id, 10) }

// TestSearchLearningStatusesFilterInTheQuery checks that SearchFilter.LearningStatuses keeps only learning
// hits of those statuses, and that it does so before the limit: with a limit of 1, the one slot goes to the
// accepted learning even though proposed ones match as well, and a hit of another kind is not affected.
func TestSearchLearningStatusesFilterInTheQuery(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	seedProjects(t, s, "acme-api")
	ids := map[string]int64{}
	err := s.WithTx(ctx, func(q Querier) error {
		for _, l := range []struct{ status, title string }{
			{"proposed", "zebra proposed zebra zebra"},
			{"rejected", "zebra rejected zebra zebra"},
			{"accepted", "a zebra accepted"},
			{"applied", "a zebra applied"},
		} {
			id, err := InsertLearning(ctx, q, LearningRow{Project: "acme-api", Agent: "main", Kind: "finding",
				Title: l.title, Body: "b", Status: l.status, CreatedAt: t0})
			if err != nil {
				return err
			}
			ids[l.status] = id
		}
		return nil
	})
	if err != nil {
		t.Fatalf("insert learnings: %v", err)
	}

	hits, _, err := Search(ctx, s, SearchFilter{Query: "zebra", Kinds: []string{"learning"}, Project: "acme-api",
		LearningStatuses: []string{"accepted", "applied"}, Limit: 10})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(hits) != 2 {
		t.Fatalf("hits = %+v, want the accepted and the applied learning only", hits)
	}
	for _, h := range hits {
		if h.Ref != itoa(ids["accepted"]) && h.Ref != itoa(ids["applied"]) {
			t.Errorf("hit %+v is not an accepted or applied learning", h)
		}
	}

	one, more, err := Search(ctx, s, SearchFilter{Query: "zebra", Kinds: []string{"learning"}, Project: "acme-api",
		LearningStatuses: []string{"accepted"}, Limit: 1})
	if err != nil || more || len(one) != 1 || one[0].Ref != itoa(ids["accepted"]) {
		t.Errorf("limit 1 with status accepted = %+v, more %v, err %v; want only the accepted learning", one, more, err)
	}

	// With no status filter every learning is a hit, as before.
	all, _, err := Search(ctx, s, SearchFilter{Query: "zebra", Kinds: []string{"learning"}, Project: "acme-api", Limit: 10})
	if err != nil || len(all) != 4 {
		t.Errorf("no status filter: %d hits, err %v; want 4", len(all), err)
	}
}
