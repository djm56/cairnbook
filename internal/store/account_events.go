package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// maxRemoteAddrBytes is the longest client address an account event keeps (DESIGN
// §5.6.9: "cut to 64 bytes"). A real address is far shorter; the cut bounds a
// hostile value.
const maxRemoteAddrBytes = 64

// AccountEventNew is one row of the account audit trail to append (DESIGN §5.6.9).
//
// ActorKind is user, server (a server command) or anonymous (a failed sign-in), which
// the schema checks. ActorUserID, ViaKeyID, TargetUserID and TargetKeyID are ids, with
// 0 for none (stored as NULL); an event for a call made with a key records the key's
// owner as the actor and the key as ViaKeyID. Action is one of the names of the
// DESIGN §5.6.9 table, such as signin.failure; the store does not list them. RemoteAddr
// is the client address, cut to 64 bytes. Detail is small JSON that never holds a
// password, a key, a hash or a username typed at sign-in; empty means {}. OccurredAt
// is the server's time.
type AccountEventNew struct {
	OccurredAt   time.Time
	ActorKind    string
	ActorUserID  int64
	ViaKeyID     int64
	Action       string
	TargetUserID int64
	TargetKeyID  int64
	RemoteAddr   string
	Detail       string
}

// InsertAccountEvent appends one row to account_events. The table is append-only: the
// database refuses UPDATE and DELETE on it, so this is the only write there is. A
// Detail that is not valid JSON is refused before the insert, and an ActorKind outside
// the three, or an id that names no row, is a schema error, wrapped.
//
// Write function: call it through WithTx, in the transaction of its cause (a failure's
// row in the failure's own transaction), so the event commits or rolls back with what
// it records (CONTRACT §9 item 89).
func InsertAccountEvent(ctx context.Context, q Querier, e AccountEventNew) error {
	detail := e.Detail
	if detail == "" {
		detail = "{}"
	}
	if !json.Valid([]byte(detail)) {
		return fmt.Errorf("store: insert account event %s: detail is not valid JSON", e.Action)
	}
	addr := e.RemoteAddr
	if len(addr) > maxRemoteAddrBytes {
		addr = addr[:maxRemoteAddrBytes]
	}
	_, err := q.ExecContext(ctx, `INSERT INTO account_events
		(occurred_at, actor_kind, actor_user_id, via_key_id, action, target_user_id, target_key_id, remote_addr, detail)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		formatTime(e.OccurredAt), e.ActorKind, idOrNil(e.ActorUserID), idOrNil(e.ViaKeyID), e.Action,
		idOrNil(e.TargetUserID), idOrNil(e.TargetKeyID), textOrNil(addr), detail)
	if err != nil {
		return fmt.Errorf("store: insert account event %s: %w", e.Action, err)
	}
	return nil
}
