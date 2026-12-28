package core

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/djm56/cairnbook/internal/addons"
	"github.com/djm56/cairnbook/internal/secretbox"
	"github.com/djm56/cairnbook/internal/store"
)

// The provider key of an add-on (PLAN M6.8 item 3, DESIGN §8.1, §10.3). An add-on that makes network calls
// may hold one API key. It is stored sealed with AES-256-GCM under an encryption key that is held outside the
// database (internal/secretbox), so a backup holds no key in clear text.
//
// The key is write-only. AddonKeySet takes it, AddonKeyClear removes it, and AddonKeyStatus reports one of
// three states and the last four characters, never the key. No call returns it. The one reader of the clear
// key is providerKey, which is not exported: the code that will call the provider (item 6) is given it by a
// narrow door added with that item.
//
// A key that cannot be opened (the encryption key is not loaded, or is not the one it was sealed under, which
// is what a restore onto another host looks like) puts the add-on in the state needs_key: it is not active, so
// its job does not start and it makes no call, and it is reported as needing the key again. Nothing crashes
// and the stored switch is not changed, so setting the key again brings the add-on back as it was.
//
// All three calls are admin calls in the sense of CONTRACT item 81 (item 93): a key of any scope is
// session_required, and a password session that is not an admin's is admin_only, before every other check.

// The audit actions of the key calls (DESIGN §5.6.9). Neither holds the key or any part of it.
const (
	addonKeySetAction   = "addon.key_set"
	addonKeyClearAction = "addon.key_clear"
)

// The states of a stored provider key as AddonKeyStatus reports them.
const (
	// KeyNotSet: no key is stored.
	KeyNotSet = "not_set"
	// KeySet: a key is stored and the encryption key in use opens it.
	KeySet = "set"
	// KeyNeedsKey: a key is stored and cannot be opened with the encryption key in use, or none is loaded. The
	// add-on is held off until the key is set again (or the encryption key is put back).
	KeyNeedsKey = "needs_key"
)

// The bounds of a provider key, in bytes. A key is printable ASCII with no space: every provider's is, and a
// pasted key that carries a line break or a space is a paste mistake the admin should hear about.
const (
	minProviderKeyLen = 8
	maxProviderKeyLen = 512
	// lastFourFrom is the shortest key whose last four characters are kept and shown: of a shorter key four
	// characters would be too large a part. A shorter key is shown as set, with none.
	lastFourFrom = 16
)

// msgNoEncryptionKey is the refusal of a set while no encryption key is loaded.
const msgNoEncryptionKey = "No encryption key is configured on the server, so a provider key cannot be stored: see the DEPLOY guide, Provider key."

// SetSecretBox gives the Service the encryption key the provider keys are sealed with, or nil for a server
// with none. The server calls it once, before it serves a call; it is not safe to call while calls run.
func (l *Local) SetSecretBox(b *secretbox.Box) {
	l.box = b
}

// AddonKeyInfo is what the calls say about a stored provider key: its state, and the last four characters
// when the key is long enough for them to be shown (KeySet and KeyNeedsKey both carry them, since they are
// stored beside the ciphertext). UpdatedBy and UpdatedAt are "" and nil for KeyNotSet. It has no field that
// could hold the key.
type AddonKeyInfo struct {
	AddonKey  string
	State     string
	Last4     string
	UpdatedBy string
	UpdatedAt *time.Time
}

// AddonKeySetRequest stores the provider key Secret for the add-on Key. RemoteAddr is the client address the
// audit event records.
type AddonKeySetRequest struct {
	Key        string
	Secret     string
	RemoteAddr string
}

// Format keeps the secret out of any text made from a request: a request given to a log or an error by
// mistake prints its add-on key and no more, under every fmt verb.
func (r AddonKeySetRequest) Format(f fmt.State, _ rune) {
	_, _ = io.WriteString(f, "AddonKeySetRequest{Key:"+r.Key+" Secret:<hidden>}")
}

// AddonKeyClearRequest removes the stored provider key of the add-on Key. RemoteAddr is the client address the
// audit event records.
type AddonKeyClearRequest struct {
	Key        string
	RemoteAddr string
}

// errKeyUnavailable is returned by providerKey when there is no key to give: none is stored, or the one stored
// cannot be opened. Its text holds no key.
var errKeyUnavailable = errors.New("core: the add-on has no provider key it can use")

// AddonKeySet stores the provider key of an add-on (admin call, rule 13). The key is checked, sealed and
// written in one transaction with one account event, addon.key_set, that names the add-on and holds nothing of
// the key. A key already stored is replaced. It returns the new status. Errors: session_required, admin_only,
// invalid for an add-on key of the wrong form, for an add-on that makes no network calls and for a provider
// key that is too short, too long or holds a space or a control character (the message repeats none of it),
// not_found for an add-on this build does not register, refused while CAIRNBOOK_ADDONS=off holds every add-on
// off and when no encryption key is loaded.
func (l *Local) AddonKeySet(ctx context.Context, req AddonKeySetRequest) (AddonKeyInfo, error) {
	c, err := adminFor(ctx)
	if err != nil {
		return AddonKeyInfo{}, err
	}
	var out AddonKeyInfo
	err = l.st.WithTx(ctx, func(q store.Querier) error {
		now := l.now()
		u, err := requireActor(ctx, q, c, true)
		if err != nil {
			return err
		}
		a, err := l.addonFor(req.Key)
		if err != nil {
			return err
		}
		if !a.Network {
			return Invalid("add-on %s makes no network calls, so it holds no provider key", a.Key)
		}
		if err := checkProviderKey(req.Secret); err != nil {
			return err
		}
		if l.box == nil {
			return Refused("%s", msgNoEncryptionKey)
		}
		sealed, err := l.box.Seal([]byte(req.Secret), addonKeyPurpose(a.Key))
		if err != nil {
			return fmt.Errorf("core: seal the provider key of add-on %s: %w", a.Key, err)
		}
		row := store.AddonSecretRow{AddonKey: a.Key, Ciphertext: sealed, Last4: lastFour(req.Secret), UpdatedBy: u.ID, UpdatedAt: now}
		if err := store.SetAddonSecret(ctx, q, row); err != nil {
			return err
		}
		if err := actorOf(c, req.RemoteAddr).emit(ctx, q, now, addonKeySetAction, 0, 0, map[string]any{"addon": a.Key}); err != nil {
			return err
		}
		out = AddonKeyInfo{AddonKey: a.Key, State: KeySet, Last4: row.Last4, UpdatedBy: u.Username, UpdatedAt: &now}
		return nil
	})
	if err != nil {
		return AddonKeyInfo{}, err
	}
	return out, nil
}

// AddonKeyClear removes the stored provider key of an add-on (admin call, rule 13). It needs no encryption
// key, so a key that can no longer be opened can still be cleared. One account event, addon.key_clear, names
// the add-on. Errors: session_required, admin_only, invalid for an add-on key of the wrong form, not_found for
// an add-on this build does not register, refused while CAIRNBOOK_ADDONS=off holds every add-on off and when no
// key is stored.
func (l *Local) AddonKeyClear(ctx context.Context, req AddonKeyClearRequest) error {
	c, err := adminFor(ctx)
	if err != nil {
		return err
	}
	return l.st.WithTx(ctx, func(q store.Querier) error {
		now := l.now()
		if _, err := requireActor(ctx, q, c, true); err != nil {
			return err
		}
		a, err := l.addonFor(req.Key)
		if err != nil {
			return err
		}
		had, err := store.DeleteAddonSecret(ctx, q, a.Key)
		if err != nil {
			return err
		}
		if !had {
			return Refused("add-on %s has no provider key stored", a.Key)
		}
		return actorOf(c, req.RemoteAddr).emit(ctx, q, now, addonKeyClearAction, 0, 0, map[string]any{"addon": a.Key})
	})
}

// AddonKeyStatus reports whether an add-on has a provider key and shows its last four characters (admin call,
// rule 13). It is a read: it writes nothing and works while CAIRNBOOK_ADDONS=off. It never returns the key.
// Errors: session_required, admin_only, invalid for an add-on key of the wrong form, not_found for an add-on
// this build does not register.
func (l *Local) AddonKeyStatus(ctx context.Context, key string) (AddonKeyInfo, error) {
	c, err := adminFor(ctx)
	if err != nil {
		return AddonKeyInfo{}, err
	}
	var out AddonKeyInfo
	err = l.st.WithReadTx(ctx, func(q store.Querier) error {
		if _, err := requireActor(ctx, q, c, true); err != nil {
			return err
		}
		if !addons.ValidKey(key) {
			return Invalid("an add-on key is lower-case letters and digits in hyphen-separated groups, at most %d characters", addons.MaxKeyLen)
		}
		if _, ok := l.addons.Get(key); !ok {
			return NotFound("add-on %s is not built into this server", key)
		}
		out, err = l.addonKeyState(ctx, q, key)
		return err
	})
	if err != nil {
		return AddonKeyInfo{}, err
	}
	return out, nil
}

// addonKeyState reads the state of the provider key of the add-on key. A stored key that cannot be opened is
// KeyNeedsKey. The key is opened to find that out and dropped at once: this function returns none of it.
func (l *Local) addonKeyState(ctx context.Context, q store.Querier, key string) (AddonKeyInfo, error) {
	row, err := store.GetAddonSecret(ctx, q, key)
	if errors.Is(err, store.ErrNotFound) {
		return AddonKeyInfo{AddonKey: key, State: KeyNotSet}, nil
	}
	if err != nil {
		return AddonKeyInfo{}, err
	}
	st := AddonKeyInfo{AddonKey: key, State: KeySet, Last4: row.Last4, UpdatedBy: row.UpdatedByName}
	at := row.UpdatedAt
	st.UpdatedAt = &at
	if _, err := l.openAddonSecret(row); err != nil {
		st.State = KeyNeedsKey
	}
	return st, nil
}

// openAddonSecret opens the sealed key of row with the encryption key in use. Its error is the secretbox error
// (no key loaded, or it cannot be opened) and holds nothing of either key.
func (l *Local) openAddonSecret(row store.AddonSecretRow) (string, error) {
	plain, err := l.box.Open(row.Ciphertext, addonKeyPurpose(row.AddonKey))
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// providerKey returns the clear provider key of the add-on key, for the code that calls the provider. It is
// the only function that hands the key to a caller, it is not exported, and no call, page or log reads it.
// It returns errKeyUnavailable when none is stored or the one stored cannot be opened (needs_key); the caller
// then makes no call. q is a store or a transaction.
func (l *Local) providerKey(ctx context.Context, q store.Querier, key string) (string, error) {
	row, err := store.GetAddonSecret(ctx, q, key)
	if errors.Is(err, store.ErrNotFound) {
		return "", errKeyUnavailable
	}
	if err != nil {
		return "", err
	}
	plain, err := l.openAddonSecret(row)
	if err != nil {
		return "", errKeyUnavailable
	}
	return plain, nil
}

// addonKeyUsable reports whether the add-on key may run as far as its provider key goes: it has none stored,
// or the one stored opens. Only a stored key that cannot be opened (needs_key) is false. A database error is
// returned and the caller treats the add-on as not active.
func (l *Local) addonKeyUsable(ctx context.Context, q store.Querier, key string) (bool, error) {
	st, err := l.addonKeyState(ctx, q, key)
	if err != nil {
		return false, err
	}
	return st.State != KeyNeedsKey, nil
}

// AddonKeysNeedingKey returns the keys of the add-ons of this build whose stored provider key cannot be opened
// (state needs_key), in key order. It is not a call a caller makes and takes no session: the server reads it
// once at start and logs each key, so a restore without the encryption key leaves a trace even when no
// encryption key is configured at all. It writes nothing and returns no key, only add-on keys.
func (l *Local) AddonKeysNeedingKey(ctx context.Context) ([]string, error) {
	var out []string
	for _, a := range l.addons.All() {
		st, err := l.addonKeyState(ctx, l.st, a.Key)
		if err != nil {
			return nil, err
		}
		if st.State == KeyNeedsKey {
			out = append(out, a.Key)
		}
	}
	return out, nil
}

// addonKeyPurpose is what a sealed key is authenticated for: the add-on it belongs to, so a value copied from
// one add-on's row to another's does not open.
func addonKeyPurpose(key string) []byte {
	return []byte("cairnbook/addon-secret/v1/" + key)
}

// checkProviderKey checks the text of a provider key before it is sealed. A key surrounded by white space is
// not trimmed: it is refused, so what is stored is exactly what was typed. The messages are fixed text.
func checkProviderKey(s string) error {
	if len(s) < minProviderKeyLen || len(s) > maxProviderKeyLen {
		return Invalid("a provider key is %d to %d characters", minProviderKeyLen, maxProviderKeyLen)
	}
	for i := 0; i < len(s); i++ {
		if s[i] <= 0x20 || s[i] >= 0x7f {
			return Invalid("a provider key holds printable characters only, with no space or line break")
		}
	}
	return nil
}

// lastFour returns the last four characters of a checked provider key, or "" for a key shorter than
// lastFourFrom.
func lastFour(s string) string {
	if len(s) < lastFourFrom {
		return ""
	}
	return s[len(s)-4:]
}
