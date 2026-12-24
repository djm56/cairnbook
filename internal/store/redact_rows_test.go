package store

import (
	"context"
	"errors"
	"strconv"
	"testing"
)

// TestApplyRedactCapsRows checks that fields in more than MaxRedactRows rows are refused with nothing
// written, that exactly that many are applied, and that several columns of one row count as one row.
func TestApplyRedactCapsRows(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	execT(t, s, `INSERT INTO projects (name, created_at, last_seen_at) VALUES ('p1', ?, ?)`, redactStamp, redactStamp)
	const secret = "Zq9xW4mT7731kQ"
	var fields []RedactField
	err := s.WithTx(ctx, func(q Querier) error {
		for i := 0; i <= MaxRedactRows; i++ {
			id := "task-" + strconv.Itoa(i)
			execT(t, q, `INSERT INTO tasks (id, project, title, goal, status, priority, opened_at, updated_at)
				VALUES (?, 'p1', ?, ?, 'open', 'normal', ?, ?)`, id, secret, secret, redactStamp, redactStamp)
			fields = append(fields, RedactField{"tasks", id, "title"}, RedactField{"tasks", id, "goal"})
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	err = s.WithTx(ctx, func(q Querier) error {
		_, _, err := ApplyRedact(ctx, q, secret, fields)
		return err
	})
	if !errors.Is(err, ErrRedactTooManyRows) {
		t.Fatalf("err = %v, want ErrRedactTooManyRows", err)
	}
	var left int
	if err := s.QueryRowContext(ctx, `SELECT count(*) FROM tasks WHERE title = ?`, secret).Scan(&left); err != nil || left != MaxRedactRows+1 {
		t.Fatalf("%d tasks still hold the secret, err = %v, want all %d", left, err, MaxRedactRows+1)
	}
	// MaxRedactRows rows, two columns each, is allowed: columns of one row are one row.
	err = s.WithTx(ctx, func(q Querier) error {
		changed, _, err := ApplyRedact(ctx, q, secret, fields[:2*MaxRedactRows])
		if err == nil && len(changed) != 2*MaxRedactRows {
			t.Errorf("changed %d fields, want %d", len(changed), 2*MaxRedactRows)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.QueryRowContext(ctx, `SELECT count(*) FROM tasks WHERE instr(title || goal, ?) > 0`, secret).Scan(&left); err != nil || left != 1 {
		t.Errorf("%d tasks still hold the secret, err = %v, want 1", left, err)
	}
}
