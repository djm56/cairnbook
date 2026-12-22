package server

import (
	"context"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/api"
	"github.com/djm56/cairnbook/internal/auth"
	"github.com/djm56/cairnbook/internal/core"
	"github.com/djm56/cairnbook/internal/store"
)

// TestKeyLastUsedAtIsWrittenOncePerMinuteAcrossPaths: DESIGN §5.5 and §8 write a key's last_used_at
// at most once a minute per key, whichever path uses the key. Over the real store, the real core
// and the real adapters: a key sign-in stamps the key; the first request of the session it made
// (Sessions.Check), and an API call with the same key through a resolver that has never seen the
// key (as another process, or the same one after a restart, would be), leave the stamp as it was.
// Once the stamp is two minutes old, the next use writes it again. Each stage compares the stored
// stamp to the nanosecond, so a second write inside the minute cannot pass. Before the decision
// moved into the UPDATE, the session's Check wrote again at once, because the resolver's own map
// knew nothing of the sign-in's stamp.
func TestKeyLastUsedAtIsWrittenOncePerMinuteAcrossPaths(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	key := addKey(t, st, "ops", auth.ScopeOperator)
	var id int64
	if err := st.WithReadTx(ctx, func(q store.Querier) error {
		k, err := store.FindActiveAPIKey(ctx, q, auth.HashKey(key))
		id = k.ID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	stamp := func() time.Time {
		t.Helper()
		var at *time.Time
		if err := st.WithReadTx(ctx, func(q store.Querier) error {
			k, err := store.GetAPIKeyByID(ctx, q, id)
			at = k.LastUsedAt
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if at == nil {
			t.Fatal("the key has no last_used_at")
		}
		return *at
	}
	// newSessions and newResolver make a resolver that has never seen the key.
	newResolver := func() *auth.Resolver { return auth.NewResolver(api.NewStoreLookup(st), nil) }
	newSessions := func() *auth.Sessions {
		return auth.NewSessions(NewSessionStore(st), newResolver(), nil, nil)
	}

	res, err := core.NewLocal(st).KeySignIn(ctx, core.KeySignInRequest{Key: key, RemoteAddr: "203.0.113.5"})
	if err != nil {
		t.Fatal(err)
	}
	signedAt := stamp()

	if _, err := newSessions().Check(ctx, res.Token); err != nil {
		t.Fatalf("Check: %v", err)
	}
	if got := stamp(); !got.Equal(signedAt) {
		t.Errorf("a session request right after the sign-in moved last_used_at from %v to %v", signedAt, got)
	}
	if _, err := newResolver().Resolve(ctx, "Bearer "+key); err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if got := stamp(); !got.Equal(signedAt) {
		t.Errorf("an API call right after the sign-in moved last_used_at from %v to %v", signedAt, got)
	}

	old := time.Now().UTC().Add(-2 * time.Minute)
	if err := st.WithTx(ctx, func(q store.Querier) error { return store.TouchAPIKey(ctx, q, id, old) }); err != nil {
		t.Fatal(err)
	}
	if _, err := newResolver().Resolve(ctx, "Bearer "+key); err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if got := stamp(); !got.After(old.Add(time.Minute)) {
		t.Errorf("last_used_at = %v two minutes after the stamp; want it written again", got)
	}
}
