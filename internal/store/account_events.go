package store

import (
	"context"
	"database/sql"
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

// AccountEventInfo is one row of account_events as a reader of the trail sees it. A zero id is
// NULL (no actor user, no key, no target); an empty username is a user the row does not name.
// ActorUsername and TargetUsername are the users' names as stored now, joined for the reader.
type AccountEventInfo struct {
	ID             int64
	OccurredAt     time.Time
	ActorKind      string
	ActorUserID    int64
	ActorUsername  string
	ViaKeyID       int64
	Action         string
	TargetUserID   int64
	TargetUsername string
	TargetKeyID    int64
	RemoteAddr     string
	Detail         string
}

// ListAccountEvents returns up to limit rows of the trail, newest first (highest id first),
// after skipping offset rows: the page of DESIGN §5.6.9, paged by number. A limit below 1 or an
// offset below 0 returns nothing.
//
// Read function: call it on s, or on q in the read transaction that also counts the rows.
func ListAccountEvents(ctx context.Context, q Querier, limit, offset int) ([]AccountEventInfo, error) {
	if limit < 1 || offset < 0 {
		return nil, nil
	}
	rows, err := q.QueryContext(ctx, `SELECT e.id, e.occurred_at, e.actor_kind, e.actor_user_id, au.username,
			e.via_key_id, e.action, e.target_user_id, tu.username, e.target_key_id, e.remote_addr, e.detail
		FROM account_events e
		LEFT JOIN users au ON au.id = e.actor_user_id
		LEFT JOIN users tu ON tu.id = e.target_user_id
		ORDER BY e.id DESC LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("store: list account events: %w", err)
	}
	defer rows.Close()
	var out []AccountEventInfo
	for rows.Next() {
		var e AccountEventInfo
		var at string
		var actor, via, target, targetKey sql.NullInt64
		var actorName, targetName, addr sql.NullString
		if err := rows.Scan(&e.ID, &at, &e.ActorKind, &actor, &actorName, &via, &e.Action, &target, &targetName,
			&targetKey, &addr, &e.Detail); err != nil {
			return nil, fmt.Errorf("store: list account events: %w", err)
		}
		if e.OccurredAt, err = parseTime(at); err != nil {
			return nil, fmt.Errorf("store: account event %d occurred_at: %w", e.ID, err)
		}
		e.ActorUserID, e.ActorUsername = actor.Int64, actorName.String
		e.ViaKeyID = via.Int64
		e.TargetUserID, e.TargetUsername = target.Int64, targetName.String
		e.TargetKeyID, e.RemoteAddr = targetKey.Int64, addr.String
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list account events: %w", err)
	}
	return out, nil
}

// CountAccountEvents returns how many rows the trail holds, for the page count of a paged read.
//
// Read function: as ListAccountEvents.
func CountAccountEvents(ctx context.Context, q Querier) (int, error) {
	var n int
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM account_events`).Scan(&n); err != nil {
		return 0, fmt.Errorf("store: count account events: %w", err)
	}
	return n, nil
}
