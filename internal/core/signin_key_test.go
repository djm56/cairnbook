package core

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/store"
)

// keySessions returns how many UI sessions belong to a key (any key when keyID is 0).
func (r *siRig) keySessions(keyID int64) int {
	r.t.Helper()
	q := `SELECT COUNT(*) FROM ui_sessions WHERE key_id IS NOT NULL`
	var args []any
	if keyID != 0 {
		q += ` AND key_id = ?`
		args = append(args, keyID)
	}
	var n int
	if err := r.st.QueryRowContext(context.Background(), q, args...).Scan(&n); err != nil {
		r.t.Fatal(err)
	}
	return n
}

// keySignIn runs KeySignIn for key (the plaintext of a rig key is its name) from addr.
func (r *siRig) keySignIn(key, addr, previous string) (*KeySignInResult, error) {
	return r.l.KeySignIn(context.Background(), KeySignInRequest{Key: key, RemoteAddr: addr, PreviousToken: previous})
}

// wantKeyRefused fails the test unless err is a refused key sign-in with message, which is kind
// refused and never kind unauthenticated (DESIGN §5.6.4, CONTRACT §1.2).
func wantKeyRefused(t *testing.T, err error, message, what string) {
	t.Helper()
	if KindOf(err) != KindRefused {
		t.Fatalf("%s: err = %v, want kind refused", what, err)
	}
	if e := err.(*Error); e.Message != message {
		t.Fatalf("%s: message = %q, want %q", what, e.Message, message)
	}
}

// TestKeySignInWritesOneKeySuccessEvent: a good key sign-in makes a key session, deletes the
// session the browser held, moves the key's last_used_at, and writes exactly one
// signin.key_success event: the key's owner as the acting user, the key as the key the call was
// made with and the key the event is about, the address, and no detail (DESIGN §5.6.4, §5.6.9).
func TestKeySignInWritesOneKeySuccessEvent(t *testing.T) {
	for _, scope := range []string{"operator", "viewer"} {
		t.Run(scope, func(t *testing.T) {
			r := newSiRig(t, 0)
			owner := r.addUser("ana", "operator")
			keyID := r.addKey(owner, "ana-"+scope, scope)
			r.session(owner, "the-old-token")

			res, err := r.keySignIn("ana-"+scope, "203.0.113.5", "the-old-token")
			if err != nil {
				t.Fatal(err)
			}
			if res.KeyID != keyID || res.Token == "" || !res.ExpiresAt.Equal(r.clk.now().Add(12*time.Hour)) {
				t.Fatalf("result = %+v", res)
			}
			if r.hasSession("the-old-token") || !r.hasSession(res.Token) || r.keySessions(keyID) != 1 {
				t.Errorf("old session %v, new session %v, key sessions %d; want gone, made, 1",
					r.hasSession("the-old-token"), r.hasSession(res.Token), r.keySessions(keyID))
			}
			if r.key(keyID).LastUsedAt == nil {
				t.Error("the key's last_used_at was not moved")
			}

			e := r.oneEvent("signin.key_success")
			if e.ActorKind != "user" || e.ActorUser.Int64 != owner || !e.ActorUser.Valid ||
				e.ViaKey.Int64 != keyID || e.TargetKey.Int64 != keyID || e.TargetUser.Valid || e.Detail != "{}" {
				t.Errorf("event = %+v", e)
			}
			if got := r.events("signin.key_success")[0].Addr.String; got != "203.0.113.5" {
				t.Errorf("address = %q", got)
			}
			if n := len(r.acctEvents("")); n != 1 {
				t.Errorf("%d account events, want 1", n)
			}
		})
	}
}

// TestKeySignInOfAnOwnerlessKey: a key with no owner, which DESIGN §5.6.3 accepts until the first
// admin exists, signs in. DESIGN §5.6.9 attributes the event to the key's owner and the key; with
// no owner the acting user is empty and the key is still named.
func TestKeySignInOfAnOwnerlessKey(t *testing.T) {
	r := newSiRig(t, 0)
	keyID := r.addKey(0, "old-op-key", "operator")
	if _, err := r.keySignIn("old-op-key", "203.0.113.6", ""); err != nil {
		t.Fatal(err)
	}
	e := r.oneEvent("signin.key_success")
	if e.ActorKind != "user" || e.ActorUser.Valid || e.ViaKey.Int64 != keyID || e.TargetKey.Int64 != keyID {
		t.Errorf("event = %+v", e)
	}
}

// TestKeySignInRefusesEveryOtherKeyAsRefused: an agent key is refused by name; an unknown key, a
// malformed one, a revoked one and one whose owner is disabled get the one other message. All are
// kind refused, none makes a session or an event, and a presented session is left as it was.
func TestKeySignInRefusesEveryOtherKeyAsRefused(t *testing.T) {
	r := newSiRig(t, 0)
	owner := r.addUser("ana", "operator")
	gone := r.addUser("gone", "operator")
	r.addKey(owner, "ana-agent", "agent")
	r.addKey(owner, "ana-revoked", "operator")
	r.addKey(gone, "gone-op", "operator")
	r.session(owner, "kept-token")
	r.tx(func(q store.Querier) error {
		if err := store.RevokeAPIKey(context.Background(), q, "ana-revoked", r.clk.now()); err != nil {
			return err
		}
		return store.DisableUser(context.Background(), q, gone, r.clk.now())
	})

	for name, tc := range map[string]struct{ key, message string }{
		"an agent key":              {"ana-agent", KeyAgentMessage},
		"an unknown key":            {"cairnbook_" + strings.Repeat("F", 43), KeyRefusedMessage},
		"a malformed key":           {"nope", KeyRefusedMessage},
		"an empty key":              {"", KeyRefusedMessage},
		"a revoked key":             {"ana-revoked", KeyRefusedMessage},
		"a key of a disabled owner": {"gone-op", KeyRefusedMessage},
	} {
		res, err := r.keySignIn(tc.key, "203.0.113.7", "kept-token")
		wantKeyRefused(t, err, tc.message, name)
		if res != nil {
			t.Errorf("%s: a refusal returned a session", name)
		}
	}
	if n := len(r.acctEvents("")); n != 0 {
		t.Errorf("refused keys wrote %d account events, want none", n)
	}
	if r.keySessions(0) != 0 || !r.hasSession("kept-token") {
		t.Errorf("key sessions %d, kept session %v; want none and kept", r.keySessions(0), r.hasSession("kept-token"))
	}
}

// TestKeySignInLeavesTheThrottleToTheCaller: KeySignIn neither reserves nor gives back a slot.
// With the window full of reservations nobody released, a refused key and a good one both leave
// it full: the caller reserves first with ReserveKeySignIn, and calls the release it got only
// after a session is made, so a refusal stays counted (DESIGN §5.6.6).
func TestKeySignInLeavesTheThrottleToTheCaller(t *testing.T) {
	r := newSiRig(t, 0)
	r.addKey(0, "an-op-key", "operator")
	const addr = "203.0.113.8"
	for i := 0; i < 20; i++ {
		if _, err := r.l.ReserveKeySignIn(addr); err != nil {
			t.Fatalf("attempt %d: %v", i+1, err)
		}
	}
	_, err := r.keySignIn("nope", addr, "")
	wantKeyRefused(t, err, KeyRefusedMessage, "a refused key")
	wantThrottledAfter(t, r, addr, "after a refused key")
	if _, err := r.keySignIn("an-op-key", addr, ""); err != nil {
		t.Fatal(err)
	}
	wantThrottledAfter(t, r, addr, "after a good key, whose release is the caller's")
}

// wantThrottledAfter fails the test unless the address's window is full.
func wantThrottledAfter(t *testing.T, r *siRig, addr, what string) {
	t.Helper()
	_, err := r.l.ReserveKeySignIn(addr)
	wantThrottled(t, err, what)
}
