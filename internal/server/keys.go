package server

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/djm56/cairnbook/internal/auth"
	"github.com/djm56/cairnbook/internal/core"
	"github.com/djm56/cairnbook/internal/store"
)

// KeyInfo is one API key as cairnbook key list prints it. It carries no hash and no
// plaintext: the hash is only for the lookup on a call, and the plaintext exists only
// in the output of AddKey (DESIGN §8).
type KeyInfo struct {
	Name       string
	Owner      string // the owner's username; empty for a key with no owner
	Scope      auth.Scope
	CreatedAt  time.Time
	LastUsedAt *time.Time // nil when the key has never been used
	RevokedAt  *time.Time // nil while the key is active
}

// keyNamePattern is the shape of a key name: a letter or digit, then up to 63 letters,
// digits, dots, hyphens or underscores. A name is an operator's label, so it stays short
// and printable.
var keyNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// AddKey makes a new API key named name with scope and no owner, in the database at db, and
// returns its plaintext. It is AddKeyFor with no owner, so once any user exists it is refused.
func AddKey(ctx context.Context, db, name string, scope auth.Scope) (string, error) {
	return AddKeyFor(ctx, db, name, scope, "")
}

// AddKeyFor makes a new API key named name with scope, owned by the user named owner ("" for no
// owner), in the database at db, and returns its plaintext. The database is created when it is
// absent. Only the hash is stored, so the plaintext is returned once and cannot be read back.
// Nothing here logs it.
//
// The rules are core's (Local.ServerKeyCreate), so there is one key-name rule and one place that
// holds it: a name is refused when it is malformed (core.CheckKeyName, which this function runs
// before any database is opened, so a refused name creates nothing), when it begins with a key
// prefix (a key pasted in the name position), or when a key or a user already has it. The last
// comparison is folded and counts revoked keys, since the store keeps a revoked row and its name
// stays taken. With an owner, the key's scope must be one the owner's role allows (DESIGN §5.6.3);
// with none, the key is refused once any user exists. The key.create event is written as the actor
// `server`. The error is plain text and never repeats the name.
func AddKeyFor(ctx context.Context, db, name string, scope auth.Scope, owner string) (string, error) {
	if err := core.CheckKeyName(name); err != nil {
		return "", commandError(err)
	}
	if !auth.ValidScope(scope) {
		return "", fmt.Errorf("the scope %q is none of agent, operator or viewer", scope)
	}
	var created *core.KeyCreated
	err := withLocal(db, true, func(l *core.Local) error {
		var err error
		created, err = l.ServerKeyCreate(ctx, core.ServerKeyCreateRequest{Name: name, Scope: string(scope), Owner: owner})
		return err
	})
	if err != nil {
		return "", commandError(err)
	}
	return created.Key, nil
}

// checkRevokeName refuses a name that revoke cannot take: one that fails keyNamePattern, or one
// shaped like a whole API key under either prefix (auth.IsKeyShaped), which is a key pasted into
// the name position. It does not refuse a name that merely begins with a prefix, since a key
// issued by an unreleased renamed build may carry such a name. The message gives the rule, or
// for a whole key says it looks like one, and never echoes the name.
func checkRevokeName(name string) error {
	if auth.IsKeyShaped(name) {
		return errors.New("that looks like an API key, not a key name; give the key's name (see cairnbook key list)")
	}
	if !keyNamePattern.MatchString(name) {
		return errors.New("the key name must be 1 to 64 letters, digits, dots, hyphens or underscores, starting with a letter or digit")
	}
	return nil
}

// ListKeys returns every key of the database at db, revoked ones included, in the order
// they were made. The database must exist.
func ListKeys(ctx context.Context, db string) ([]KeyInfo, error) {
	st, err := openDatabase(db, false)
	if err != nil {
		return nil, err
	}
	defer st.Close()
	var rows []store.APIKeyInfo
	var users []store.UserInfo
	err = st.WithReadTx(ctx, func(q store.Querier) error {
		var err error
		if rows, err = store.ListAPIKeys(ctx, q); err != nil {
			return err
		}
		users, err = store.ListUsers(ctx, q)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("list the keys: %w", err)
	}
	owners := make(map[int64]string, len(users))
	for _, u := range users {
		owners[u.ID] = u.Username
	}
	out := make([]KeyInfo, 0, len(rows))
	for _, r := range rows {
		out = append(out, KeyInfo{
			Name:       r.Name,
			Owner:      owners[r.OwnerID],
			Scope:      auth.Scope(r.Scope),
			CreatedAt:  r.CreatedAt,
			LastUsedAt: r.LastUsedAt,
			RevokedAt:  r.RevokedAt,
		})
	}
	return out, nil
}

// RevokeKey revokes the active key named name in the database at db. The first
// revocation stands; a second one, or a name with no key, is an error that says so. The
// database must exist. A running server reads the key table on every call, so the key
// stops working at once. checkRevokeName runs before the database is opened: a name that
// fails the name rule, or one shaped like a whole key, is refused. A name that only begins
// with a key prefix is looked up like any other name, so a key stored under one can be
// revoked. No error RevokeKey returns repeats the name it was given, since a name that
// reached the lookup may be a key with a character added or dropped. The revoke is core's
// (Local.ServerKeyRevoke), which writes the key.revoke event as the actor `server`. The lookup is
// by the exact name, so a stored name that an older build allowed in two cases stays addressable.
func RevokeKey(ctx context.Context, db, name string) error {
	if err := checkRevokeName(name); err != nil {
		return err
	}
	var revokeErr error
	if err := withLocal(db, false, func(l *core.Local) error {
		revokeErr = l.ServerKeyRevoke(ctx, name)
		return nil
	}); err != nil {
		return err // the database could not be opened
	}
	if revokeErr == nil {
		return nil
	}
	var ce *core.Error
	if errors.As(revokeErr, &ce) {
		return commandError(revokeErr)
	}
	return fmt.Errorf("revoke the key: %w", revokeErr)
}
