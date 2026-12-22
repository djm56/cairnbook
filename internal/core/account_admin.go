package core

import (
	"context"
	"errors"
	"time"

	"github.com/djm56/cairnbook/internal/store"
)

// The admin calls of DESIGN §5.6.8 that read or move keys, and the read of the account audit
// trail (DESIGN §5.6.9): KeyListAll, KeyRevokeAny, KeyReassign and AccountEventList. UserList is
// with the other user calls in account_users.go. Each needs a password session whose user is an
// admin (rule 13): a key of any scope is session_required and another role is admin_only, both
// before any other check. Like the other account calls they join core.Service with the UI that
// uses them.

// AccountEventsPerPage is the size of a page of the account audit trail (DESIGN §5.6.9).
const AccountEventsPerPage = 20

// KeyInfo is one key as the admin key list shows it: the key and who owns it. It holds no hash
// and no key. OwnerID is 0 and OwnerUsername empty for a key with no owner (one made before the
// first user, not yet claimed). LastUsedAt and RevokedAt are nil for a key never used and a key
// not revoked.
type KeyInfo struct {
	ID            int64
	Name          string
	Scope         string
	OwnerID       int64
	OwnerUsername string
	OwnerDisabled bool
	CreatedAt     time.Time
	LastUsedAt    *time.Time
	RevokedAt     *time.Time
}

// KeyListAll returns every key, revoked ones included, in id order, each with its owner's id and
// username (admin call, rule 13). Keys and users are read in one read transaction so the owner
// shown is the owner of the same moment. It writes nothing. Errors: session_required,
// admin_only.
func (l *Local) KeyListAll(ctx context.Context) ([]KeyInfo, error) {
	c, err := adminFor(ctx)
	if err != nil {
		return nil, err
	}
	var keys []store.APIKeyInfo
	var users []store.UserInfo
	err = l.st.WithReadTx(ctx, func(q store.Querier) error {
		if _, err := requireActor(ctx, q, c, true); err != nil {
			return err
		}
		if keys, err = store.ListAPIKeys(ctx, q); err != nil {
			return err
		}
		users, err = store.ListUsers(ctx, q)
		return err
	})
	if err != nil {
		return nil, err
	}
	names := make(map[int64]string, len(users))
	for _, u := range users {
		names[u.ID] = u.Username
	}
	out := make([]KeyInfo, 0, len(keys))
	for _, k := range keys {
		out = append(out, KeyInfo{
			ID: k.ID, Name: k.Name, Scope: k.Scope, OwnerID: k.OwnerID, OwnerUsername: names[k.OwnerID],
			OwnerDisabled: k.OwnerDisabled, CreatedAt: k.CreatedAt, LastUsedAt: k.LastUsedAt, RevokedAt: k.RevokedAt,
		})
	}
	return out, nil
}

// KeyRevokeAnyRequest is an admin's revoke of the key KeyID, whoever owns it.
type KeyRevokeAnyRequest struct {
	KeyID      int64
	RemoteAddr string
}

// KeyRevokeAny revokes any active key by id (admin call, rule 13). A key that does not exist or
// is already revoked is not_found with one message: the first revocation stands. In one
// transaction: the admin is read again, the key is revoked, and a key.revoke_other event is
// written with the admin as the actor, the key as the target key, its owner (if any) as the
// target user, and the key's scope and name as detail (DESIGN §5.6.9). The key stops working at
// its next call. Errors: session_required, admin_only, not_found.
func (l *Local) KeyRevokeAny(ctx context.Context, req KeyRevokeAnyRequest) error {
	c, err := adminFor(ctx)
	if err != nil {
		return err
	}
	return l.st.WithTx(ctx, func(q store.Querier) error {
		now := l.now()
		if _, err := requireActor(ctx, q, c, true); err != nil {
			return err
		}
		k, err := store.GetAPIKeyByID(ctx, q, req.KeyID)
		if errors.Is(err, store.ErrNotFound) || (err == nil && k.RevokedAt != nil) {
			return NotFound("there is no active key with that id")
		}
		if err != nil {
			return err
		}
		if err := store.RevokeAPIKeyByID(ctx, q, k.ID, now); err != nil {
			return err
		}
		return actorOf(c, req.RemoteAddr).emit(ctx, q, now, "key.revoke_other", k.OwnerID, k.ID, map[string]any{
			"scope": k.Scope, "name": k.Name,
		})
	})
}

// KeyReassignRequest is an admin's move of the key KeyID to the user NewOwnerID.
type KeyReassignRequest struct {
	KeyID      int64
	NewOwnerID int64
	RemoteAddr string
}

// KeyReassign moves an active key to another owner (admin call, rule 13). In one transaction: the
// admin is read again; the key is read (not_found for none; refused when it is revoked, since a
// revoked key does nothing to move); the new owner is read (not_found for none, refused when
// disabled or when already the owner); the creation matrix of DESIGN §5.6.3 is applied to the new
// owner's role as it is now (refused when it does not allow the key's scope, so a viewer cannot
// be handed an operator key, and no key is changed to fit); the new owner's cap of 25 active keys
// is checked (refused); the owner is set; the key's open UI sessions are deleted (the key value is
// unchanged, so the previous holder can still use it until it is revoked); and a key.reassign event is written with the admin as
// the actor, the new owner as the target user, the key as the target key, and the key's name and
// scope and the old and new owner ids as detail. The name and the key itself do not change. Errors:
// session_required, admin_only, not_found, refused.
func (l *Local) KeyReassign(ctx context.Context, req KeyReassignRequest) error {
	c, err := adminFor(ctx)
	if err != nil {
		return err
	}
	return l.st.WithTx(ctx, func(q store.Querier) error {
		now := l.now()
		if _, err := requireActor(ctx, q, c, true); err != nil {
			return err
		}
		k, err := store.GetAPIKeyByID(ctx, q, req.KeyID)
		if errors.Is(err, store.ErrNotFound) {
			return NotFound("there is no such key")
		}
		if err != nil {
			return err
		}
		if k.RevokedAt != nil {
			return Refused("a revoked key cannot be moved to another owner")
		}
		owner, err := store.GetUserByID(ctx, q, req.NewOwnerID)
		if errors.Is(err, store.ErrNotFound) {
			return NotFound("there is no such user")
		}
		if err != nil {
			return err
		}
		switch {
		case owner.DisabledAt != nil:
			return Refused("that user is disabled: a key cannot be given to them")
		case owner.ID == k.OwnerID:
			return Refused("that user already owns the key")
		case !scopeAllowed(owner.Role, k.Scope):
			return Refused("the new owner's role may not have a key of that scope")
		}
		n, err := store.CountActiveOwnerKeys(ctx, q, owner.ID)
		if err != nil {
			return err
		}
		if n >= maxActiveOwnKeys {
			return Refused("the new owner already holds 25 active keys")
		}
		if err := store.SetAPIKeyOwner(ctx, q, k.ID, owner.ID); err != nil {
			return err
		}
		// The key's open UI sessions end with the move: the previous holder still has the key value,
		// and their browser must not stay signed in as a key that is now someone else's. The key
		// itself keeps working; revoking it is how the previous holder is cut off.
		if _, err := store.DeleteKeySessions(ctx, q, k.ID); err != nil {
			return err
		}
		return actorOf(c, req.RemoteAddr).emit(ctx, q, now, "key.reassign", owner.ID, k.ID, map[string]any{
			"scope": k.Scope, "name": k.Name, "old_owner": k.OwnerID, "new_owner": owner.ID,
		})
	})
}

// AccountEventListRequest asks for one page of the audit trail. Page counts from 1; 0 means the
// first page. A negative page is invalid.
type AccountEventListRequest struct {
	Page int
}

// AccountEventInfo is one row of the account audit trail (DESIGN §5.6.9). A zero id means the
// column is empty (no acting user, no key, no target); an empty username is a user the row does
// not name. The usernames are the users' names now. Detail is the row's small JSON, which never
// holds a password, a key, a hash or a username typed at sign-in.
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

// AccountEventPage is one page of the trail, newest first. Page is the page that was read (1 or
// more), PerPage is AccountEventsPerPage, and Total is how many rows the trail holds, so a
// caller can work out the last page. A page past the end has no Events.
type AccountEventPage struct {
	Events  []AccountEventInfo
	Page    int
	PerPage int
	Total   int
}

// AccountEventList reads the account audit trail, newest first, 20 to a page, paged by number
// (admin call, rule 13; DESIGN §5.6.9, CONTRACT §9 item 89). The page and the total come from
// one read transaction. It writes nothing. Errors: session_required, admin_only, invalid for a
// negative page.
func (l *Local) AccountEventList(ctx context.Context, req AccountEventListRequest) (*AccountEventPage, error) {
	c, err := adminFor(ctx)
	if err != nil {
		return nil, err
	}
	if req.Page < 0 {
		return nil, Invalid("the page must be 1 or more")
	}
	page := max(req.Page, 1)
	out := &AccountEventPage{Page: page, PerPage: AccountEventsPerPage}
	var rows []store.AccountEventInfo
	err = l.st.WithReadTx(ctx, func(q store.Querier) error {
		if _, err := requireActor(ctx, q, c, true); err != nil {
			return err
		}
		if out.Total, err = store.CountAccountEvents(ctx, q); err != nil {
			return err
		}
		// A page whose first row lies past the last is empty; the guard also keeps the offset
		// from overflowing for a hostile page number.
		if (page - 1) > out.Total/AccountEventsPerPage {
			return nil
		}
		rows, err = store.ListAccountEvents(ctx, q, AccountEventsPerPage, (page-1)*AccountEventsPerPage)
		return err
	})
	if err != nil {
		return nil, err
	}
	out.Events = make([]AccountEventInfo, 0, len(rows))
	for _, e := range rows {
		out.Events = append(out.Events, AccountEventInfo(e))
	}
	return out, nil
}
