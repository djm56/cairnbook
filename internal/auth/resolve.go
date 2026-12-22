package auth

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// ErrUnauthenticated is what Resolve returns for a header that is missing,
// malformed, names no key, names a revoked key, or names a key whose owner is disabled. It carries no detail: the
// caller learns that the key did not pass, and nothing about which fault it was.
var ErrUnauthenticated = errors.New("unauthenticated")

// ErrUnknownKey is what a Lookup returns when no active key has the hash. The
// resolver turns it into ErrUnauthenticated.
var ErrUnknownKey = errors.New("no active key has this hash")

// Key is an active key as the resolver needs it: its id for the touch, its name
// for the operator, its scope, which sets the role, and its owner. OwnerID is the
// owning user's id, or 0 for a key with no owner; OwnerDisabled is true when that
// owner is disabled (DESIGN §5.6.3).
type Key struct {
	ID            int64
	Name          string
	Scope         Scope
	OwnerID       int64
	OwnerDisabled bool
}

// Lookup is what the resolver needs from the key table. The store adapter in
// internal/api implements it; this package names no store type.
type Lookup interface {
	// FindActive returns the unrevoked key whose hash is hash, with its owner's
	// disabled state (DESIGN §5.6.10), or an error that wraps ErrUnknownKey when
	// there is none. A key of a disabled owner is returned, not hidden: the resolver
	// refuses it.
	FindActive(ctx context.Context, hash string) (Key, error)
	// Touch sets last_used_at of the key with id to at, unless the stored stamp is less than
	// TouchEvery before at. The test belongs in the write itself: another path (a key sign-in,
	// another process) may have stamped the key since the resolver last did, and the stored
	// value is the one decision for all of them.
	Touch(ctx context.Context, id int64, at time.Time) error
}

// TouchEvery is the least time between two last_used_at writes for one key (DESIGN §5.5, §8).
// A read must not become a write on every call, so the stamp is kept to the minute. The API
// path and a key session's requests (Resolver.touch, through Lookup.Touch) and the web UI's
// key sign-in (core.Local.KeySignIn) all write through one conditional UPDATE
// (store.TouchAPIKeyIfStale) with this window, so the stored stamp decides for every path;
// the session's last_seen_at uses the constant too.
const TouchEvery = time.Minute

// Resolver checks the Authorization header of a request and returns the key it
// names. It is safe for concurrent use.
type Resolver struct {
	lookup         Lookup
	onTouchFailure func(error)
	now            func() time.Time

	mu      sync.Mutex
	touched map[int64]time.Time // when each key's last_used_at was last written
}

// NewResolver returns a resolver over lookup. onTouchFailure receives the error of
// a last_used_at write that failed; the call that used the key still succeeds, so
// a failed stamp never refuses a read. It may be nil, which discards the error.
func NewResolver(lookup Lookup, onTouchFailure func(error)) *Resolver {
	return &Resolver{
		lookup:         lookup,
		onTouchFailure: onTouchFailure,
		now:            time.Now,
		touched:        map[int64]time.Time{},
	}
}

// Resolve returns the active key named by an Authorization header value. A header
// that is missing, malformed or names no active key returns an error that wraps
// ErrUnauthenticated. Any other error is a failure of the lookup itself, and the
// caller treats it as internal. Neither error carries the key or the header.
func (r *Resolver) Resolve(ctx context.Context, header string) (Key, error) {
	raw, ok := bearerKey(header)
	if !ok {
		return Key{}, ErrUnauthenticated
	}
	k, err := r.Find(ctx, raw)
	if err != nil {
		return Key{}, err
	}
	r.touch(ctx, k.ID)
	return k, nil
}

// Find returns the active key whose plaintext is raw, without moving last_used_at.
// It is the check of Resolve with the header already taken off, for a caller that
// must decide on the key before it counts as used (the web UI's sign-in refuses an
// agent key, and an agent key is not used by being refused). A malformed raw, an
// unknown key and a revoked one are ErrUnauthenticated. Any other error is a failure
// of the lookup.
func (r *Resolver) Find(ctx context.Context, raw string) (Key, error) {
	if !wellFormed(raw) {
		return Key{}, ErrUnauthenticated
	}
	k, err := r.lookup.FindActive(ctx, HashKey(raw))
	if errors.Is(err, ErrUnknownKey) {
		return Key{}, ErrUnauthenticated
	}
	if err != nil {
		return Key{}, fmt.Errorf("auth: find key: %w", err)
	}
	if !ValidScope(k.Scope) {
		return Key{}, fmt.Errorf("auth: key %s has scope %q, which is none of the three", k.Name, k.Scope)
	}
	if k.OwnerDisabled {
		// A key never outlives its owner's disable, even if a revoke was missed (DESIGN
		// §5.6.3). It is refused as an unknown key is, so the answer says nothing more.
		return Key{}, ErrUnauthenticated
	}
	return k, nil
}

// TouchKey sets last_used_at of the key with id, under the same once-a-minute rule
// as Resolve. A failed write goes to the failure hook and refuses nothing.
func (r *Resolver) TouchKey(ctx context.Context, id int64) {
	r.touch(ctx, id)
}

// touch writes last_used_at for the key with id, unless it was written less than
// TouchEvery ago. The in-memory map only saves a database round trip for a key this
// resolver touched a moment ago; it is not the decision. Lookup.Touch re-tests the stored
// stamp in its UPDATE, so a stamp written by a key sign-in (which fills no map entry) or
// by another process is not written over. The time is stamped under the lock before the
// write, so two concurrent calls for one key make one call. The write uses a context that a
// client disconnect does not cancel, so a stamp is not lost to it.
func (r *Resolver) touch(ctx context.Context, id int64) {
	now := r.now()
	r.mu.Lock()
	if last, seen := r.touched[id]; seen && now.Sub(last) < TouchEvery {
		r.mu.Unlock()
		return
	}
	r.touched[id] = now
	r.mu.Unlock()
	if err := r.lookup.Touch(context.WithoutCancel(ctx), id, now); err != nil && r.onTouchFailure != nil {
		r.onTouchFailure(err)
	}
}
