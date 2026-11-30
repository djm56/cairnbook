package server

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/djm56/cairnbook/internal/auth"
	"github.com/djm56/cairnbook/internal/store"
)

// KeyInfo is one API key as cairnbook key list prints it. It carries no hash and no
// plaintext: the hash is only for the lookup on a call, and the plaintext exists only
// in the output of AddKey (DESIGN §8).
type KeyInfo struct {
	Name       string
	Scope      auth.Scope
	CreatedAt  time.Time
	LastUsedAt *time.Time // nil when the key has never been used
	RevokedAt  *time.Time // nil while the key is active
}

// keyNamePattern is the shape of a key name: a letter or digit, then up to 63 letters,
// digits, dots, hyphens or underscores. A name is an operator's label, so it stays short
// and printable.
var keyNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// AddKey makes a new API key named name with scope, in the database at db, and returns
// its plaintext. The database is created when it is absent. Only the hash is stored, so
// the plaintext is returned once and cannot be read back. Nothing here logs it.
//
// A name is refused when it is malformed, when it begins with the key prefix (a key
// pasted in the name position), or when a key of that name exists, active or revoked:
// the store keeps a revoked row, so its name stays taken.
func AddKey(ctx context.Context, db, name string, scope auth.Scope) (string, error) {
	if err := checkKeyName(name); err != nil {
		return "", err
	}
	if !auth.ValidScope(scope) {
		return "", fmt.Errorf("the scope %q is none of agent, operator or viewer", scope)
	}
	key, err := auth.NewKey()
	if err != nil {
		return "", err
	}
	st, err := openDatabase(db, true)
	if err != nil {
		return "", err
	}
	defer st.Close()
	err = st.WithTx(ctx, func(q store.Querier) error {
		existing, err := store.ListAPIKeys(ctx, q)
		if err != nil {
			return err
		}
		for _, k := range existing {
			if k.Name == name {
				return fmt.Errorf("a key named %s already exists, active or revoked: a name is not reused", name)
			}
		}
		_, err = store.AddAPIKey(ctx, q, store.APIKeyNew{
			Name: name, Hash: auth.HashKey(key), Scope: string(scope), CreatedAt: time.Now().UTC(),
		})
		return err
	})
	if err != nil {
		return "", fmt.Errorf("add the key: %w", err)
	}
	return key, nil
}

// checkKeyName refuses a name that is not a key name: one of the shape keyNamePattern gives,
// or one that begins with either key prefix, the one issued now or the one from before the
// rename, which is a key pasted into the name position. The
// message gives the rule and never the name, so a key given as a name is not printed back.
// AddKey checks the name here, before any database lookup. RevokeKey does not use this
// check: it uses checkRevokeName, which refuses only a whole key, so that a key stored under
// a name that begins with a prefix can still be revoked.
func checkKeyName(name string) error {
	if !keyNamePattern.MatchString(name) || strings.HasPrefix(name, auth.KeyPrefix) || strings.HasPrefix(name, auth.LegacyKeyPrefix) {
		return errors.New("the key name must be 1 to 64 letters, digits, dots, hyphens or underscores, starting with a letter or digit, and must not begin with cairnbook_ or cairn_")
	}
	return nil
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
	err = st.WithReadTx(ctx, func(q store.Querier) error {
		var err error
		rows, err = store.ListAPIKeys(ctx, q)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("list the keys: %w", err)
	}
	out := make([]KeyInfo, 0, len(rows))
	for _, r := range rows {
		out = append(out, KeyInfo{
			Name:       r.Name,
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
// reached the lookup may be a key with a character added or dropped.
func RevokeKey(ctx context.Context, db, name string) error {
	if err := checkRevokeName(name); err != nil {
		return err
	}
	st, err := openDatabase(db, false)
	if err != nil {
		return err
	}
	defer st.Close()
	err = st.WithTx(ctx, func(q store.Querier) error {
		return store.RevokeAPIKey(ctx, q, name, time.Now().UTC())
	})
	if errors.Is(err, store.ErrNotFound) {
		return errors.New("no active API key has that name: it was never made, or it is already revoked; see cairnbook key list")
	}
	if err != nil {
		return fmt.Errorf("revoke the key: %w", err)
	}
	return nil
}
