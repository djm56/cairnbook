package core

import (
	"context"
	"errors"
	"time"

	"github.com/djm56/cairnbook/internal/auth"
	"github.com/djm56/cairnbook/internal/store"
)

// The key actions of DESIGN §5.6.3: a user's own keys, and the server commands `key add
// --owner` and `key revoke`. A key is shown once: the plaintext is in the answer that makes
// it, and only its hash is stored.

// OwnKeys is the own-key calls the UI holds: only what the account page needs, so the UI imports
// no more of core than this. Local implements it. The caller is read from the context (WithCaller
// with a password-session caller and its UserID), never from the request.
type OwnKeys interface {
	// OwnKeyList lists the signed-in user's own keys. See Local.OwnKeyList.
	OwnKeyList(ctx context.Context) ([]OwnKeyInfo, error)
	// OwnKeyCreate makes a key for the signed-in user. See Local.OwnKeyCreate.
	OwnKeyCreate(ctx context.Context, req OwnKeyCreateRequest) (*KeyCreated, error)
	// OwnKeyRevoke revokes one of the signed-in user's own keys. See Local.OwnKeyRevoke.
	OwnKeyRevoke(ctx context.Context, req OwnKeyRevokeRequest) error
}

var _ OwnKeys = (*Local)(nil)

// AllowedKeyScopes returns the scopes a user of role may make a key of, in the order agent,
// operator, viewer: the row of the creation matrix of DESIGN §5.6.3. A role the matrix does not
// know gets none. The account page offers these and no others; OwnKeyCreate applies the same
// matrix, so a scope posted outside the list is refused there.
func AllowedKeyScopes(role string) []string {
	return keptScopes(role)
}

// OwnKeyInfo is one of a user's own keys as the account page lists it. It holds no key and no
// hash: the plaintext is shown once, by the call that made it. LastUsedAt and RevokedAt are nil
// for a key never used and a key not revoked.
type OwnKeyInfo struct {
	ID         int64
	Name       string
	Scope      string
	CreatedAt  time.Time
	LastUsedAt *time.Time
	RevokedAt  *time.Time
}

// OwnKeyList returns every key the signed-in user owns, revoked ones included, in id order (own-
// account action; an API key of any scope is session_required). The user is read first, so a
// user who is gone or disabled is session_required and one in the forced-change state is
// refused. It writes nothing.
func (l *Local) OwnKeyList(ctx context.Context) ([]OwnKeyInfo, error) {
	c, err := sessionFor(ctx)
	if err != nil {
		return nil, err
	}
	u, err := requireActor(ctx, l.st, c, false)
	if err != nil {
		return nil, err
	}
	rows, err := store.ListOwnerKeys(ctx, l.st, u.ID)
	if err != nil {
		return nil, err
	}
	out := make([]OwnKeyInfo, 0, len(rows))
	for _, k := range rows {
		out = append(out, OwnKeyInfo{
			ID: k.ID, Name: k.Name, Scope: k.Scope, CreatedAt: k.CreatedAt, LastUsedAt: k.LastUsedAt, RevokedAt: k.RevokedAt,
		})
	}
	return out, nil
}

// OwnKeyCreateRequest is a user's own new key. Label is 1 to 31 letters, digits, dots, hyphens
// or underscores; the stored name is `<username>-<label>`. Scope is agent, operator or viewer
// and must be one the user's role allows (the creation matrix).
type OwnKeyCreateRequest struct {
	Label      string
	Scope      string
	RemoteAddr string
}

// KeyCreated is the key a create made. Key is the plaintext, returned once and never stored or
// logged. OwnerID is 0 for a key with no owner (only a server command before the first user).
type KeyCreated struct {
	ID      int64
	Name    string
	Scope   string
	OwnerID int64
	Key     string
}

// OwnKeyCreate makes a key owned by the signed-in user, for themselves only (own-account
// action; an API key of any scope is session_required). In one write transaction: the user is
// read again (their role and that they are enabled, so the matrix is applied to the role as it
// is now), the scope is checked against the matrix (refused), the user's active keys are
// counted against the cap of 25 (refused), the name is checked against users and keys (refused),
// the key is inserted, and a key.create event is written as the user. Errors: session_required,
// invalid for a bad label or scope, refused.
func (l *Local) OwnKeyCreate(ctx context.Context, req OwnKeyCreateRequest) (*KeyCreated, error) {
	c, err := sessionFor(ctx)
	if err != nil {
		return nil, err
	}
	if err := checkKeyLabel(req.Label); err != nil {
		return nil, err
	}
	if !auth.ValidScope(auth.Scope(req.Scope)) {
		return nil, Invalid("the scope must be agent, operator or viewer")
	}
	key, err := auth.NewKey()
	if err != nil {
		return nil, err
	}
	out := &KeyCreated{Scope: req.Scope, Key: key}
	err = l.st.WithTx(ctx, func(q store.Querier) error {
		now := l.now()
		u, err := requireActor(ctx, q, c, false)
		if err != nil {
			return err
		}
		if !scopeAllowed(u.Role, req.Scope) {
			return Refused("your role may not make a key of that scope")
		}
		n, err := store.CountActiveOwnerKeys(ctx, q, u.ID)
		if err != nil {
			return err
		}
		if n >= maxActiveOwnKeys {
			return Refused("you already hold 25 active keys: revoke one first")
		}
		out.Name = u.Username + "-" + req.Label
		if err := nameFree(ctx, q, out.Name); err != nil {
			return err
		}
		out.OwnerID = u.ID
		out.ID, err = store.AddAPIKey(ctx, q, store.APIKeyNew{
			Name: out.Name, Hash: auth.HashKey(key), Scope: req.Scope, OwnerID: u.ID, CreatedAt: now,
		})
		if err != nil {
			return err
		}
		return actorOf(c, req.RemoteAddr).emit(ctx, q, now, "key.create", u.ID, out.ID, map[string]any{
			"scope": req.Scope, "name": out.Name,
		})
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// OwnKeyRevokeRequest is a user's revoke of one of their own keys, by id.
type OwnKeyRevokeRequest struct {
	KeyID      int64
	RemoteAddr string
}

// OwnKeyRevoke revokes a key the signed-in user owns (own-account action; an API key of any
// scope is session_required). A key that does not exist, belongs to someone else or is already
// revoked is not_found with one message, so it does not say which. It writes a key.revoke event
// as the user. The key stops working at its next call.
func (l *Local) OwnKeyRevoke(ctx context.Context, req OwnKeyRevokeRequest) error {
	c, err := sessionFor(ctx)
	if err != nil {
		return err
	}
	return l.st.WithTx(ctx, func(q store.Querier) error {
		now := l.now()
		u, err := requireActor(ctx, q, c, false)
		if err != nil {
			return err
		}
		k, err := store.GetAPIKeyByID(ctx, q, req.KeyID)
		if errors.Is(err, store.ErrNotFound) || (err == nil && (k.OwnerID != u.ID || k.RevokedAt != nil)) {
			return NotFound("you have no active key with that id")
		}
		if err != nil {
			return err
		}
		if err := store.RevokeAPIKeyByID(ctx, q, k.ID, now); err != nil {
			return err
		}
		return actorOf(c, req.RemoteAddr).emit(ctx, q, now, "key.revoke", u.ID, k.ID, map[string]any{
			"scope": k.Scope, "name": k.Name,
		})
	})
}

// ServerKeyCreateRequest is `cairnbook key add` (DESIGN §5.6.11). Name is the key's name (1 to
// 64 characters, not beginning with a key prefix), Scope is agent, operator or viewer, and
// Owner is the username of the owner, which is required once any user exists.
type ServerKeyCreateRequest struct {
	Name  string
	Scope string
	Owner string
}

// ServerKeyCreate makes a key for the server command. In one write transaction: the owner, if
// named, is read (not_found for none, refused when disabled) and the scope is checked against
// the matrix for the owner's role (refused); with no owner it is refused as soon as any user
// exists, and only before the first user is a key with no owner made; the name is checked
// against users and keys (refused); the key is inserted and a key.create event is written as the
// actor `server`. Errors: invalid for a bad name or scope, not_found, refused.
func (l *Local) ServerKeyCreate(ctx context.Context, req ServerKeyCreateRequest) (*KeyCreated, error) {
	if err := CheckKeyName(req.Name); err != nil {
		return nil, err
	}
	if !auth.ValidScope(auth.Scope(req.Scope)) {
		return nil, Invalid("the scope must be agent, operator or viewer")
	}
	key, err := auth.NewKey()
	if err != nil {
		return nil, err
	}
	out := &KeyCreated{Name: req.Name, Scope: req.Scope, Key: key}
	err = l.st.WithTx(ctx, func(q store.Querier) error {
		now := l.now()
		var owner store.UserInfo
		if req.Owner != "" {
			var err error
			owner, err = store.GetUserByName(ctx, q, req.Owner)
			if errors.Is(err, store.ErrNotFound) {
				return NotFound("there is no user with that name")
			}
			if err != nil {
				return err
			}
			if owner.DisabledAt != nil {
				return Refused("that user is disabled: a key cannot be made for them")
			}
			if !scopeAllowed(owner.Role, req.Scope) {
				return Refused("the owner's role may not have a key of that scope")
			}
		} else {
			anyUser, err := store.AnyUserExists(ctx, q)
			if err != nil {
				return err
			}
			if anyUser {
				return Refused("a key needs an owner once a user exists: name the owner")
			}
		}
		if err := nameFree(ctx, q, req.Name); err != nil {
			return err
		}
		out.OwnerID = owner.ID
		var err error
		out.ID, err = store.AddAPIKey(ctx, q, store.APIKeyNew{
			Name: req.Name, Hash: auth.HashKey(key), Scope: req.Scope, OwnerID: owner.ID, CreatedAt: now,
		})
		if err != nil {
			return err
		}
		return serverActor().emit(ctx, q, now, "key.create", owner.ID, out.ID, map[string]any{
			"scope": req.Scope, "name": req.Name,
		})
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ServerKeyRevoke revokes the active key named name, for `cairnbook key revoke`, and writes a
// key.revoke event as the actor `server`. The first revocation stands; a name with no key, or a
// key already revoked, is not_found. The error never repeats the name: a caller may pass a
// whole key as the name.
func (l *Local) ServerKeyRevoke(ctx context.Context, name string) error {
	return l.st.WithTx(ctx, func(q store.Querier) error {
		now := l.now()
		k, err := store.GetAPIKeyByName(ctx, q, name)
		if errors.Is(err, store.ErrNotFound) || (err == nil && k.RevokedAt != nil) {
			return NotFound("no active API key has that name: it was never made, or it is already revoked; see cairnbook key list")
		}
		if err != nil {
			return err
		}
		if err := store.RevokeAPIKeyByID(ctx, q, k.ID, now); err != nil {
			return err
		}
		return serverActor().emit(ctx, q, now, "key.revoke", k.OwnerID, k.ID, map[string]any{
			"scope": k.Scope, "name": k.Name,
		})
	})
}
