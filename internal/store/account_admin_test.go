package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestSetAPIKeyOwner checks that a key changes owner whatever its state, that nothing else about
// it moves, and that a missing id is ErrNotFound.
func TestSetAPIKeyOwner(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()
	ana := addUser(t, st, userAt("ana", "operator"))
	bob := addUser(t, st, userAt("bob", "operator"))
	var id int64
	mustTx(t, st, func(q Querier) error {
		var err error
		id, err = AddAPIKey(ctx, q, APIKeyNew{Name: "ana-ci", Hash: "h1", Scope: "operator", OwnerID: ana, CreatedAt: acct0})
		if err != nil {
			return err
		}
		return RevokeAPIKeyByID(ctx, q, id, acct0)
	})
	mustTx(t, st, func(q Querier) error { return SetAPIKeyOwner(ctx, q, id, bob) })
	k, err := GetAPIKeyByID(ctx, st, id)
	if err != nil || k.OwnerID != bob || k.Name != "ana-ci" || k.Scope != "operator" || k.RevokedAt == nil {
		t.Fatalf("key after the move = %+v, %v; want bob as owner and the rest unchanged", k, err)
	}
	if err := inTx(st, func(q Querier) error { return SetAPIKeyOwner(ctx, q, id+99, bob) }); !errors.Is(err, ErrNotFound) {
		t.Fatalf("SetAPIKeyOwner of a missing id = %v, want ErrNotFound", err)
	}
	if err := inTx(st, func(q Querier) error { return SetAPIKeyOwner(ctx, q, id, 9999) }); err == nil {
		t.Fatal("SetAPIKeyOwner to a user that does not exist succeeded, want the foreign key to refuse")
	}
}

// TestListAccountEventsPagesNewestFirst writes five events and reads them back by page: newest
// first, the names of the actor and the target joined, NULL columns as zero values, and a
// limit or offset that makes no sense returning nothing.
func TestListAccountEventsPagesNewestFirst(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()
	ana := addUser(t, st, userAt("ana", "admin"))
	bob := addUser(t, st, userAt("bob", "viewer"))
	mustTx(t, st, func(q Querier) error {
		for i := 0; i < 5; i++ {
			e := AccountEventNew{
				OccurredAt: acct0.Add(time.Duration(i) * time.Minute), ActorKind: "user", ActorUserID: ana,
				Action: "user.disable", TargetUserID: bob, RemoteAddr: "192.0.2.1", Detail: `{"n":1}`,
			}
			if i == 0 {
				e = AccountEventNew{OccurredAt: acct0, ActorKind: "server", Action: "user.unlock"}
			}
			if err := InsertAccountEvent(ctx, q, e); err != nil {
				return err
			}
		}
		return nil
	})
	if n, err := CountAccountEvents(ctx, st); err != nil || n != 5 {
		t.Fatalf("CountAccountEvents = %d, %v, want 5", n, err)
	}
	first, err := ListAccountEvents(ctx, st, 2, 0)
	if err != nil || len(first) != 2 {
		t.Fatalf("first page = %+v, %v", first, err)
	}
	if first[0].ID <= first[1].ID || !first[0].OccurredAt.Equal(acct0.Add(4*time.Minute)) {
		t.Errorf("first page is not newest first: %+v", first)
	}
	if e := first[0]; e.ActorUserID != ana || e.ActorUsername != "ana" || e.TargetUserID != bob || e.TargetUsername != "bob" ||
		e.RemoteAddr != "192.0.2.1" || e.Detail != `{"n":1}` || e.ViaKeyID != 0 || e.TargetKeyID != 0 {
		t.Errorf("event = %+v", e)
	}
	last, err := ListAccountEvents(ctx, st, 2, 4)
	if err != nil || len(last) != 1 {
		t.Fatalf("last page = %+v, %v, want the one oldest row", last, err)
	}
	if e := last[0]; e.ActorKind != "server" || e.ActorUserID != 0 || e.ActorUsername != "" || e.RemoteAddr != "" || e.Detail != "{}" {
		t.Errorf("oldest event = %+v, want a server row with no actor", e)
	}
	if past, err := ListAccountEvents(ctx, st, 2, 10); err != nil || len(past) != 0 {
		t.Errorf("a page past the end = %+v, %v, want none", past, err)
	}
	if none, err := ListAccountEvents(ctx, st, 0, 0); err != nil || none != nil {
		t.Errorf("limit 0 = %+v, %v, want none", none, err)
	}
	if none, err := ListAccountEvents(ctx, st, 2, -1); err != nil || none != nil {
		t.Errorf("offset -1 = %+v, %v, want none", none, err)
	}
}
