package core

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/djm56/cairnbook/internal/auth"
	"github.com/djm56/cairnbook/internal/store"
)

// KeySignInRequest is a key sign-in, the transition path of the web UI (DESIGN §5.6.4, CONTRACT
// §9 item 82). Key is the key as typed, already trimmed by the adapter. RemoteAddr is the
// client's address as the adapter worked it out; it is kept in the audit row cut to 64 bytes.
// PreviousToken is the session token the browser presented, or empty: its session is deleted
// when the new one is made.
type KeySignInRequest struct {
	Key           string
	RemoteAddr    string
	PreviousToken string
}

// KeySignInResult is a good key sign-in: the token to set in the browser's cookie (the store
// keeps only its hash), the session's absolute end, and the id of the key that signed in.
type KeySignInResult struct {
	Token     string
	ExpiresAt time.Time
	KeyID     int64
}

// KeySignIn signs a key in for the web UI and makes a key session (DESIGN §5.6.4, Key sign-in).
// The per-address throttle is the caller's: it reserves with ReserveKeySignIn first and calls the
// release only when KeySignIn has made a session. It returns the new session, or:
//
//   - an *Error of KindRefused for every key it refuses, a malformed one included: an agent key
//     carries KeyAgentMessage and every other refusal (unknown, revoked, owner disabled, malformed)
//     carries KeyRefusedMessage. CONTRACT §1.2 lets core return KindUnauthenticated for UserSignIn
//     only, so a key's refusal is never that kind;
//   - any other error, a failure of the store.
//
// A refused key writes nothing. The lookup runs first on a read transaction, so a refusal takes
// no write lock. A good key then makes its session in one write transaction that reads the key
// again: the key is still active and its owner still enabled, or nothing is written. In that
// transaction: the session row, the browser's previous session deleted, the key's last_used_at
// (only when it is empty or at least auth.TouchEvery old, decided in the UPDATE by the same
// store call the API path and a key session's requests use, so the rule holds across all three),
// the expired sessions swept (as every sign-in does, DESIGN §5.6.5), and one
// signin.key_success event. The event is attributed as DESIGN §5.6.9 attributes a call made with a key: the key's
// owner is the acting user (none for a key that has no owner, which DESIGN §5.6.3 still accepts
// before the first admin exists) and the key is both the key the call was made with and the
// key the event is about. The event holds no detail: it never holds the key.
func (l *Local) KeySignIn(ctx context.Context, req KeySignInRequest) (*KeySignInResult, error) {
	hash := auth.HashKey(req.Key)
	err := l.st.WithReadTx(ctx, func(q store.Querier) error {
		_, err := usableKey(ctx, q, hash)
		return err
	})
	if err != nil {
		return nil, err
	}
	if l.afterKeyCheck != nil {
		l.afterKeyCheck()
	}
	token, err := auth.NewToken()
	if err != nil {
		return nil, err
	}
	now := l.now()
	expires := now.Add(auth.SessionAbsolute)
	var keyID int64
	err = l.st.WithTx(ctx, func(q store.Querier) error {
		k, err := usableKey(ctx, q, hash)
		if err != nil {
			return err
		}
		keyID = k.ID
		if req.PreviousToken != "" {
			if err := store.DeleteUISession(ctx, q, auth.HashToken(req.PreviousToken)); err != nil {
				return err
			}
		}
		if err := store.CreateUISession(ctx, q, store.UISessionNew{
			TokenHash: auth.HashToken(token), KeyID: k.ID, CreatedAt: now, ExpiresAt: expires, LastSeenAt: now,
		}); err != nil {
			return err
		}
		// last_used_at is written at most once a minute for a key (DESIGN §5.5, §8). The test is
		// in the UPDATE, the same call the API path and a key session's requests make, so the
		// three paths share one decision from the stored stamp: a sign-in followed by a page
		// load, or by an API call, writes it once.
		if _, err := store.TouchAPIKeyIfStale(ctx, q, k.ID, now, now.Add(-auth.TouchEvery)); err != nil {
			return err
		}
		if _, err := store.DeleteExpiredUISessions(ctx, q, now, now.Add(-auth.SessionIdle)); err != nil {
			return err
		}
		return store.InsertAccountEvent(ctx, q, store.AccountEventNew{
			OccurredAt: now, ActorKind: "user", ActorUserID: k.OwnerID, ViaKeyID: k.ID,
			Action: "signin.key_success", TargetKeyID: k.ID, RemoteAddr: req.RemoteAddr,
		})
	})
	if err != nil {
		return nil, err
	}
	return &KeySignInResult{Token: token, ExpiresAt: expires, KeyID: keyID}, nil
}

// usableKey reads the active key with hash on q and returns it when the web UI may sign it in:
// an operator or viewer key whose owner, if it has one, is enabled. An agent key is refused with
// KeyAgentMessage, and an unknown, revoked or disabled-owner key with KeyRefusedMessage, both of
// kind refused. A malformed key never matches a hash, so it is the unknown case. A key with a
// scope that is none of the three is a fault of the store, not a refusal.
func usableKey(ctx context.Context, q store.Querier, hash string) (store.APIKeyInfo, error) {
	k, err := store.FindActiveAPIKey(ctx, q, hash)
	if errors.Is(err, store.ErrNotFound) {
		return store.APIKeyInfo{}, Refused(KeyRefusedMessage)
	}
	if err != nil {
		return store.APIKeyInfo{}, err
	}
	scope := auth.Scope(k.Scope)
	switch {
	case !auth.ValidScope(scope):
		return store.APIKeyInfo{}, fmt.Errorf("core: key %s has scope %q, which is none of the three", k.Name, k.Scope)
	case scope == auth.ScopeAgent:
		return store.APIKeyInfo{}, Refused(KeyAgentMessage)
	case k.OwnerDisabled:
		// A key never outlives its owner's disable, even if a revoke was missed (DESIGN §5.6.3).
		return store.APIKeyInfo{}, Refused(KeyRefusedMessage)
	}
	return k, nil
}
