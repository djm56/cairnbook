package store

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestMigration0018UpgradesACopyOfAV17Database: a v17 fixture database with a project, a learning and an
// AI review recommendation is closed and copied as a file; opening the copy with the current store runs
// 0018. The copy ends at the newest version with an empty review_inputs table and every row it had, and
// the original file is still at 17. The upgrade is one way, so this is what it is checked for.
func TestMigration0018UpgradesACopyOfAV17Database(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	fixture := filepath.Join(dir, "fixture.db")
	db, err := sql.Open("sqlite", fixture+"?"+dsnOptions)
	if err != nil {
		t.Fatal(err)
	}
	s := &Store{db: db}
	list, err := loadMigrations(migrationFiles)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) < 18 || list[17].name != "review_inputs" {
		t.Fatalf("%d migrations: 0018 must be review_inputs; this test describes the step to v18", len(list))
	}
	if err := migrate(db, list[:17]); err != nil {
		t.Fatal(err)
	}
	execT(t, s, `INSERT INTO projects (name, created_at, last_seen_at) VALUES ('p1', ?, ?)`, formatTime(acct0), formatTime(acct0))
	mustTx(t, s, func(q Querier) error {
		id, err := InsertLearning(ctx, q, LearningRow{Project: "p1", Agent: "main", Kind: "finding", Title: "t", Body: "b", Status: "proposed", CreatedAt: acct0})
		if err != nil {
			return err
		}
		// Plain SQL: InsertRecommendation writes the model column of migration 0020, which a v17 file lacks.
		_, err = q.ExecContext(ctx, `INSERT INTO learning_recommendations (learning_id, agent, verdict, reason, cites, created_at)
			VALUES (?, 'ai-review', 'accept', 'r', '{}', ?)`, id, formatTime(acct0))
		return err
	})
	if tableExists(t, db, "review_inputs") {
		t.Fatal("a review_inputs table exists before 0018")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	copyPath := filepath.Join(dir, "copy.db")
	raw, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(copyPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	up, err := Open(copyPath)
	if err != nil {
		t.Fatal(err)
	}
	defer up.Close()
	if v, err := currentVersion(ctx, up.db); err != nil || v != len(list) {
		t.Fatalf("version of the copy = %d, %v; want %d", v, err, len(list))
	}
	if !tableExists(t, up.db, "review_inputs") {
		t.Fatal("the review_inputs table is missing after 0018")
	}
	var n int
	if err := up.db.QueryRow(`SELECT COUNT(*) FROM review_inputs`).Scan(&n); err != nil || n != 0 {
		t.Errorf("review_inputs after the upgrade holds %d rows, %v; want none", n, err)
	}
	for _, table := range []string{"learnings", "learning_recommendations"} {
		if err := up.db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil || n != 1 {
			t.Errorf("%s after the upgrade holds %d rows, %v; want the 1 it had", table, n, err)
		}
	}

	old, err := sql.Open("sqlite", fixture+"?"+dsnOptions)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	if v, err := currentVersion(ctx, old); err != nil || v != 17 {
		t.Errorf("the fixture file is at version %d, %v; the upgrade ran on the copy, so it must stay at 17", v, err)
	}
}

// TestReviewInputsTable checks migration 0018's table through the store functions: a hash is stored and
// read back by learning id, a second one replaces the first, a learning with none is absent from the
// map, and the database refuses a hash of the wrong length and a row for a learning or a recommendation
// that does not exist.
func TestReviewInputsTable(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	seedProjects(t, s, "acme-api")
	var l1, l2, rec int64
	if err := s.WithTx(ctx, func(q Querier) error {
		var err error
		row := LearningRow{Project: "acme-api", Agent: "main", Kind: "finding", Title: "t", Body: "b", Status: "proposed", CreatedAt: t0}
		if l1, err = InsertLearning(ctx, q, row); err != nil {
			return err
		}
		if l2, err = InsertLearning(ctx, q, row); err != nil {
			return err
		}
		rec, err = InsertRecommendation(ctx, q, RecommendationRow{LearningID: l1, Agent: "ai-review", Verdict: "accept", Reason: "r", Cites: "{}", CreatedAt: t0})
		return err
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	h1, h2 := strings.Repeat("a", 64), strings.Repeat("b", 64)
	set := func(id int64, hash string, recID int64) error {
		return s.WithTx(ctx, func(q Querier) error { return SetReviewInput(ctx, q, id, hash, recID, t0.Add(time.Hour)) })
	}
	if err := set(l1, h1, rec); err != nil {
		t.Fatalf("SetReviewInput: %v", err)
	}
	if err := set(l1, h2, rec); err != nil {
		t.Fatalf("SetReviewInput again: %v", err)
	}
	got, err := ReviewInputHashes(ctx, s, []int64{l1, l2})
	if err != nil || len(got) != 1 || got[l1] != h2 {
		t.Errorf("ReviewInputHashes = %v, %v; want only learning %d with the second hash", got, err, l1)
	}
	if got, err := ReviewInputHashes(ctx, s, nil); err != nil || len(got) != 0 {
		t.Errorf("ReviewInputHashes(nil) = %v, %v; want an empty map", got, err)
	}
	for name, run := range map[string]func() error{
		"a short hash":                 func() error { return set(l2, "abc", rec) },
		"a learning that is not":       func() error { return set(9999, h1, rec) },
		"a recommendation that is not": func() error { return set(l2, h1, 9999) },
	} {
		if err := run(); err == nil {
			t.Errorf("SetReviewInput with %s was accepted", name)
		}
	}
}
