package core

import (
	"context"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/store"
)

// TestServerUserListShowsAccountState checks the read behind `cairnbook user list`: every user in
// the order made, the disabled one included, the timed lock reported only while it is in force, a
// hold and a forced change shown, and the summary holding no hash (the type has no field for one).
func TestServerUserListShowsAccountState(t *testing.T) {
	ctx := context.Background()
	r := newSiRig(t, 0)
	ana := r.addUser("ana", "admin")
	ben := r.addUser("ben", "operator")
	cat := r.addUser("cat", "viewer")
	dan := r.addUser("dan", "viewer")
	exp := r.clk.now().Add(time.Hour)
	r.addUserWith("eve", "operator", siPassword, siParams, &exp)

	until := r.clk.now().Add(10 * time.Minute)
	r.setLock(ben, store.UserLockState{FailedCount: 5, LockedUntil: &until})
	held := r.clk.now()
	r.setLock(cat, store.UserLockState{HeldAt: &held})
	r.tx(func(q store.Querier) error { return store.DisableUser(ctx, q, dan, r.clk.now()) })

	got, err := r.l.ServerUserList(ctx)
	if err != nil {
		t.Fatalf("ServerUserList: %v", err)
	}
	if len(got) != 5 {
		t.Fatalf("%d users, want 5: %+v", len(got), got)
	}
	names := []string{"ana", "ben", "cat", "dan", "eve"}
	for i, n := range names {
		if got[i].Username != n {
			t.Errorf("row %d is %q, want %q (made order)", i, got[i].Username, n)
		}
	}
	if got[0].ID != ana || got[0].Role != "admin" || got[0].Disabled || got[0].LockedUntil != nil || got[0].Held || got[0].MustChange {
		t.Errorf("ana = %+v, want a plain enabled admin", got[0])
	}
	if got[1].LockedUntil == nil || !got[1].LockedUntil.Equal(until) {
		t.Errorf("ben lock = %v, want %v", got[1].LockedUntil, until)
	}
	if !got[2].Held {
		t.Errorf("cat = %+v, want held", got[2])
	}
	if !got[3].Disabled {
		t.Errorf("dan = %+v, want disabled", got[3])
	}
	if !got[4].MustChange {
		t.Errorf("eve = %+v, want a forced change", got[4])
	}

	// A lock that has ended is not reported.
	r.after(11 * time.Minute)
	got, err = r.l.ServerUserList(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got[1].LockedUntil != nil {
		t.Errorf("ben lock = %v after its end, want none", got[1].LockedUntil)
	}
	if len(r.acctEvents("")) != 0 {
		t.Errorf("the list wrote an account event: %+v", r.acctEvents(""))
	}
}
