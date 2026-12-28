package core

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/djm56/cairnbook/internal/secretbox"
	"github.com/djm56/cairnbook/internal/store"
)

// The provider key of an add-on (PLAN M6.8 item 3, DESIGN §8.1), on the real core and store with the test
// add-ons of addons_test.go: "demo-addon" makes network calls and may hold a key, "plain" makes none. Every
// key and every encryption key here is obviously fake.

// fakeProviderKey is the provider key the tests store. It has a distinctive start and middle that must be found
// nowhere but in the call that sets it, and the last four characters "7654", which are the only part that may be
// kept in clear.
const fakeProviderKey = "fake-PROVIDER-key-middle-7654"

// boxWith returns a Box under an encryption key made of the byte b repeated.
func boxWith(t *testing.T, b byte) *secretbox.Box {
	t.Helper()
	box, err := secretbox.New(bytes.Repeat([]byte{b}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return box
}

// keyRig is the add-on rig with an encryption key loaded.
func keyRig(t *testing.T) *addonRig {
	t.Helper()
	r := newAddonRig(t, false)
	r.l.SetSecretBox(boxWith(t, 1))
	return r
}

// setKey stores fakeProviderKey for demo-addon and fails the test on an error.
func (r *addonRig) setKey() AddonKeyInfo {
	r.t.Helper()
	info, err := r.l.AddonKeySet(r.ctx, AddonKeySetRequest{Key: "demo-addon", Secret: fakeProviderKey, RemoteAddr: "192.0.2.4"})
	if err != nil {
		r.t.Fatal(err)
	}
	return info
}

// secretRows counts the rows of the addon_secrets table.
func (r *addonRig) secretRows() int {
	r.t.Helper()
	var n int
	if err := r.st.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM addon_secrets`).Scan(&n); err != nil {
		r.t.Fatal(err)
	}
	return n
}

// whereIs lists "table.column" for every column of every table of the database that holds text as a substring
// of its bytes, in any storage class. It is how the tests show where a key is, and is not.
func (r *addonRig) whereIs(text string) []string {
	r.t.Helper()
	ctx := context.Background()
	trows, err := r.st.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name`)
	if err != nil {
		r.t.Fatal(err)
	}
	var tables []string
	for trows.Next() {
		var n string
		if err := trows.Scan(&n); err != nil {
			r.t.Fatal(err)
		}
		tables = append(tables, n)
	}
	trows.Close()
	var found []string
	for _, tb := range tables {
		crows, err := r.st.QueryContext(ctx, `SELECT name FROM pragma_table_info(?)`, tb)
		if err != nil {
			r.t.Fatal(err)
		}
		var cols []string
		for crows.Next() {
			var c string
			if err := crows.Scan(&c); err != nil {
				r.t.Fatal(err)
			}
			cols = append(cols, c)
		}
		crows.Close()
		for _, c := range cols {
			var n int
			q := fmt.Sprintf(`SELECT COUNT(*) FROM "%s" WHERE instr(CAST("%s" AS BLOB), CAST(? AS BLOB)) > 0`, tb, c)
			if err := r.st.QueryRowContext(ctx, q, text).Scan(&n); err != nil {
				// A virtual table that cannot be scanned this way holds no add-on key; say so, do not hide it.
				r.t.Logf("whereIs: %s.%s not scanned: %v", tb, c, err)
				continue
			}
			if n > 0 {
				found = append(found, tb+"."+c)
			}
		}
	}
	return found
}

// TestAddonKeyRoundTripIsEncryptedAtRest: a key set for an add-on is reported as set with its last four, opens
// to the same text through the one internal reader, and is in the database only as ciphertext: no column of
// any table holds the key, any 8-character piece of it, or its first characters. The last four are in one
// column, addon_secrets.last4. Setting it again replaces it. One event each time names the add-on and the admin
// and holds nothing of the key.
func TestAddonKeyRoundTripIsEncryptedAtRest(t *testing.T) {
	r := keyRig(t)
	info := r.setKey()
	if info.State != KeySet || info.Last4 != "7654" || info.UpdatedBy != "boss" || info.AddonKey != "demo-addon" {
		t.Fatalf("AddonKeySet returned %+v", info)
	}
	if got := r.addon("demo-addon"); got.KeyState != KeySet || got.KeyLast4 != "7654" {
		t.Errorf("the list says %q %q", got.KeyState, got.KeyLast4)
	}
	if got := r.addon("plain"); got.KeyState != KeyNotSet || got.KeyLast4 != "" {
		t.Errorf("an add-on with no key says %q %q", got.KeyState, got.KeyLast4)
	}
	st, err := r.l.AddonKeyStatus(r.ctx, "demo-addon")
	if err != nil || st.State != KeySet || st.Last4 != "7654" || st.UpdatedAt == nil {
		t.Fatalf("AddonKeyStatus = %+v, %v", st, err)
	}

	// The internal reader gives the text back.
	got, err := r.l.providerKey(context.Background(), r.st, "demo-addon")
	if err != nil || got != fakeProviderKey {
		t.Fatalf("providerKey = %q, %v; want the key that was stored", got, err)
	}

	// At rest: only ciphertext, and the last four in their own column.
	for _, piece := range []string{fakeProviderKey, "fake-PRO", "PROVIDER", "key-middle", "middle-7654"} {
		if where := r.whereIs(piece); len(where) != 0 {
			t.Errorf("%q is in the database: %v", piece, where)
		}
	}
	if where := r.whereIs("7654"); len(where) != 1 || where[0] != "addon_secrets.last4" {
		t.Errorf("the last four are in %v, want addon_secrets.last4 alone (and this shows the search can find text)", where)
	}

	// A replace: a fresh nonce makes new ciphertext; there is still one row and one event more.
	var before []byte
	if err := r.st.QueryRowContext(context.Background(), `SELECT ciphertext FROM addon_secrets WHERE addon_key = 'demo-addon'`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	r.setKey()
	var after []byte
	var n int
	if err := r.st.QueryRowContext(context.Background(), `SELECT ciphertext, (SELECT COUNT(*) FROM addon_secrets) FROM addon_secrets WHERE addon_key = 'demo-addon'`).Scan(&after, &n); err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(before, after) || n != 1 {
		t.Errorf("a replace left the same ciphertext (%v) or %d rows", bytes.Equal(before, after), n)
	}
	evs := r.acctEvents("addon.key_set")
	if len(evs) != 2 {
		t.Fatalf("%d addon.key_set events, want 2", len(evs))
	}
	for _, ev := range evs {
		if ev.ActorKind != "user" || ev.ActorUser.Int64 != r.admin || ev.ViaKey.Valid || ev.Detail != `{"addon":"demo-addon"}` {
			t.Errorf("key_set event = %+v, want the admin and the add-on key only", ev)
		}
	}
}

// TestAddonKeyStatusNeverHoldsTheKey: no value any call returns, printed under any verb, holds the key or more
// than its last four characters; and the request that carries a key prints without it.
func TestAddonKeyStatusNeverHoldsTheKey(t *testing.T) {
	r := keyRig(t)
	info := r.setKey()
	st, _ := r.l.AddonKeyStatus(r.ctx, "demo-addon")
	list, err := r.l.AddonList(r.ctx)
	if err != nil {
		t.Fatal(err)
	}
	for name, v := range map[string]any{"set": info, "status": st, "list": list} {
		for _, verb := range []string{"%v", "%+v", "%#v"} {
			text := fmt.Sprintf(verb, v)
			for _, piece := range []string{fakeProviderKey, "fake-PRO", "PROVIDER", "middle"} {
				if strings.Contains(text, piece) {
					t.Errorf("%s printed with %s holds %q", name, verb, piece)
				}
			}
		}
	}
	req := AddonKeySetRequest{Key: "demo-addon", Secret: fakeProviderKey}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s"} {
		if text := fmt.Sprintf(verb, req); strings.Contains(text, "PROVIDER") || strings.Contains(text, "7654") {
			t.Errorf("the request printed with %s holds the key: %q", verb, text)
		}
	}
}

// TestAddonKeyShortKeyShowsNoLastFour: a key of 8 to 15 characters is stored and reported as set with no last
// four, since four characters would be too much of it; at 16 the last four are shown.
func TestAddonKeyShortKeyShowsNoLastFour(t *testing.T) {
	r := keyRig(t)
	for secret, want := range map[string]string{"fake-k-8": "", "fake-key-15-chr": "", "fake-key-16-char": "char", "fake-key-17-chars": "hars"} {
		info, err := r.l.AddonKeySet(r.ctx, AddonKeySetRequest{Key: "demo-addon", Secret: secret})
		if err != nil || info.State != KeySet || info.Last4 != want {
			t.Errorf("a key of %d characters: %+v, %v; want set with last four %q", len(secret), info, err, want)
		}
		if st, _ := r.l.AddonKeyStatus(r.ctx, "demo-addon"); st.Last4 != want {
			t.Errorf("status of a key of %d characters shows %q, want %q", len(secret), st.Last4, want)
		}
	}
}

// TestAddonKeyIsChecked: a key that is too short, too long, or holds a space, a line break, a tab, a control
// character or a character outside printable ASCII is invalid, writes nothing, and the message repeats none of
// it. An add-on that makes no network calls holds no key. A key of the wrong form and one this build does not
// register are told apart as for the other add-on calls.
func TestAddonKeyIsChecked(t *testing.T) {
	r := keyRig(t)
	var msgs []string
	for name, secret := range map[string]string{
		"too short":      "SECRETX",
		"too long":       "SECRETX" + strings.Repeat("a", 506),
		"a space":        "SECRET-with space",
		"leading space":  " SECRET-lead-sp",
		"trailing space": "SECRET-trail-sp ",
		"a line break":   "SECRET-line\nbreak",
		"a tab":          "SECRET-with\ttab",
		"a nul":          "SECRET-with\x00nul",
		"not ASCII":      "SECRET-with-\u00e9",
		"empty":          "",
	} {
		_, err := r.l.AddonKeySet(r.ctx, AddonKeySetRequest{Key: "demo-addon", Secret: secret})
		wantKind(t, err, KindInvalid, name)
		msgs = append(msgs, err.Error())
	}
	_, err := r.l.AddonKeySet(r.ctx, AddonKeySetRequest{Key: "plain", Secret: "SECRET-for-plain-addon"})
	wantKind(t, err, KindInvalid, "a key for an add-on with no network calls")
	msgs = append(msgs, err.Error())
	_, err = r.l.AddonKeySet(r.ctx, AddonKeySetRequest{Key: "Bad Key", Secret: "SECRET-for-bad-form"})
	wantKind(t, err, KindInvalid, "an add-on key of the wrong form")
	msgs = append(msgs, err.Error())
	_, err = r.l.AddonKeySet(r.ctx, AddonKeySetRequest{Key: "ghost", Secret: "SECRET-for-ghost-addon"})
	wantKind(t, err, KindNotFound, "an add-on this build does not have")
	msgs = append(msgs, err.Error())
	for _, m := range msgs {
		if strings.Contains(m, "SECRET") {
			t.Errorf("an error message repeats the key: %q", m)
		}
	}
	if n := len(r.acctEvents("addon.key_set")); n != 0 {
		t.Errorf("%d events after refused calls", n)
	}
	if st, _ := r.l.AddonKeyStatus(r.ctx, "demo-addon"); st.State != KeyNotSet {
		t.Errorf("a refused call stored a key: %+v", st)
	}
	_, err = r.l.AddonKeyStatus(r.ctx, "Bad Key")
	wantKind(t, err, KindInvalid, "status of a key of the wrong form")
	_, err = r.l.AddonKeyStatus(r.ctx, "ghost")
	wantKind(t, err, KindNotFound, "status of an add-on this build does not have")
}

// TestAddonKeyNeedsAnEncryptionKeyToBeSet: with no encryption key loaded, a set is refused with a message that
// points to the guide and holds none of the key, and writes nothing; the status still answers.
func TestAddonKeyNeedsAnEncryptionKeyToBeSet(t *testing.T) {
	r := newAddonRig(t, false) // no SetSecretBox
	_, err := r.l.AddonKeySet(r.ctx, AddonKeySetRequest{Key: "demo-addon", Secret: fakeProviderKey})
	wantKind(t, err, KindRefused, "a set with no encryption key")
	if !strings.Contains(err.Error(), "Provider key") || strings.Contains(err.Error(), "PROVIDER") {
		t.Errorf("message = %q", err)
	}
	if st, err := r.l.AddonKeyStatus(r.ctx, "demo-addon"); err != nil || st.State != KeyNotSet {
		t.Errorf("status = %+v, %v", st, err)
	}
	if r.secretRows() != 0 || len(r.acctEvents("addon.key_set")) != 0 {
		t.Error("a refused set wrote something")
	}
}

// TestAddonKeyClear: clearing removes the row, writes one event that names the add-on, and leaves the add-on's
// switch and settings alone; clearing a key that is not there is refused and writes nothing; clearing needs no
// encryption key.
func TestAddonKeyClear(t *testing.T) {
	r := keyRig(t)
	wantKind(t, r.l.AddonKeyClear(r.ctx, AddonKeyClearRequest{Key: "demo-addon"}), KindRefused, "clearing a key that is not there")
	r.setKey()
	if err := r.l.AddonSet(r.ctx, AddonSetRequest{Key: "demo-addon", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := r.l.AddonKeyClear(r.ctx, AddonKeyClearRequest{Key: "demo-addon", RemoteAddr: "192.0.2.4"}); err != nil {
		t.Fatal(err)
	}
	if st, _ := r.l.AddonKeyStatus(r.ctx, "demo-addon"); st.State != KeyNotSet || st.Last4 != "" {
		t.Errorf("after the clear: %+v", st)
	}
	if a := r.addon("demo-addon"); !a.Enabled || !a.Active {
		t.Errorf("clearing the key changed the switch: %+v", a)
	}
	if _, err := r.l.providerKey(context.Background(), r.st, "demo-addon"); !errors.Is(err, errKeyUnavailable) {
		t.Errorf("providerKey after the clear: %v", err)
	}
	if ev := r.oneEvent("addon.key_clear"); ev.Detail != `{"addon":"demo-addon"}` || ev.ActorUser.Int64 != r.admin {
		t.Errorf("clear event = %+v", ev)
	}
	if n := r.secretRows(); n != 0 {
		t.Errorf("the clear left %d rows", n)
	}

	// A key that cannot be opened can still be cleared: no encryption key is needed.
	r.setKey()
	r.l.SetSecretBox(nil)
	if err := r.l.AddonKeyClear(r.ctx, AddonKeyClearRequest{Key: "demo-addon"}); err != nil {
		t.Errorf("clearing with no encryption key: %v", err)
	}
	if n := len(r.acctEvents("addon.key_clear")); n != 2 {
		t.Errorf("%d clear events, want 2: the refused one wrote none", n)
	}
}

// TestRestoreWithoutTheEncryptionKeyTurnsTheAddonOff: a key sealed under one encryption key, then the server
// started with another (a wrong key), with none (no key file), or with none loaded, is reported as needs_key
// with its last four, and the add-on that was on is not active: the list and AddonActive both say so, so the
// scheduler starts nothing. Nothing fails. The stored switch is kept, the internal reader gives no key, and
// setting the key again, or putting the old encryption key back, brings the add-on back.
func TestRestoreWithoutTheEncryptionKeyTurnsTheAddonOff(t *testing.T) {
	r := keyRig(t) // encryption key A
	r.setKey()
	if err := r.l.AddonSet(r.ctx, AddonSetRequest{Key: "demo-addon", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	active := func() bool {
		t.Helper()
		got, err := r.l.AddonActive(context.Background(), "demo-addon")
		if err != nil || got != r.addon("demo-addon").Active {
			t.Fatalf("AddonActive = %v, %v; the list says %v", got, err, r.addon("demo-addon").Active)
		}
		return got
	}
	if !active() || r.addon("demo-addon").KeyState != KeySet {
		t.Fatal("the add-on is not active with its key")
	}

	for name, box := range map[string]*secretbox.Box{"a wrong encryption key": boxWith(t, 2), "no encryption key": nil} {
		r.l.SetSecretBox(box)
		a := r.addon("demo-addon")
		if a.KeyState != KeyNeedsKey || a.KeyLast4 != "7654" {
			t.Errorf("%s: list says %q %q, want needs_key and the last four", name, a.KeyState, a.KeyLast4)
		}
		if !a.Enabled || a.Active || active() {
			t.Errorf("%s: %+v; want the switch kept on and the add-on not active", name, a)
		}
		st, err := r.l.AddonKeyStatus(r.ctx, "demo-addon")
		if err != nil || st.State != KeyNeedsKey || st.Last4 != "7654" {
			t.Errorf("%s: status = %+v, %v", name, st, err)
		}
		if got, err := r.l.providerKey(context.Background(), r.st, "demo-addon"); !errors.Is(err, errKeyUnavailable) || got != "" {
			t.Errorf("%s: providerKey = %q, %v; want no key", name, got, err)
		}
	}

	// An add-on with no stored key is not held off by a missing encryption key.
	if err := r.l.AddonSet(r.ctx, AddonSetRequest{Key: "plain", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if !r.addon("plain").Active {
		t.Error("an add-on with no provider key was held off by the missing encryption key")
	}

	// The old encryption key put back: the same stored key opens again.
	r.l.SetSecretBox(boxWith(t, 1))
	if !active() || r.addon("demo-addon").KeyState != KeySet {
		t.Error("the add-on did not come back with its encryption key")
	}
	// Or the key set again under a new encryption key.
	r.l.SetSecretBox(boxWith(t, 2))
	if active() {
		t.Fatal("the add-on is active under a key that does not open its secret")
	}
	r.setKey()
	if a := r.addon("demo-addon"); !active() || a.KeyState != KeySet {
		t.Errorf("after the key was set again: %+v", a)
	}
}

// TestAnAddonKeyDoesNotOpenForAnotherAddon: the add-on's key is part of what the sealed value is authenticated
// for, so a value copied to another add-on's row is needs_key there. It is the check that a stolen row cannot
// be moved to another add-on to be read through it.
func TestAnAddonKeyDoesNotOpenForAnotherAddon(t *testing.T) {
	r := keyRig(t)
	r.setKey()
	row, err := store.GetAddonSecret(context.Background(), r.st, "demo-addon")
	if err != nil {
		t.Fatal(err)
	}
	row.AddonKey = "other-addon"
	r.tx(func(q store.Querier) error { return store.SetAddonSecret(context.Background(), q, row) })
	st, err := r.l.addonKeyState(context.Background(), r.st, "other-addon")
	if err != nil || st.State != KeyNeedsKey {
		t.Errorf("the copied value: %+v, %v; want needs_key", st, err)
	}
	if got, err := r.l.providerKey(context.Background(), r.st, "other-addon"); got != "" || !errors.Is(err, errKeyUnavailable) {
		t.Errorf("providerKey of the copied value = %q, %v", got, err)
	}
}

// TestAddonKeyCallsWhileForcedOff: with CAIRNBOOK_ADDONS=off a set and a clear are refused like every other
// change, and the status is still readable, so an admin can see what is stored during recovery.
func TestAddonKeyCallsWhileForcedOff(t *testing.T) {
	r := keyRig(t)
	r.setKey()
	r.l.SetAddons(r.l.addons, true)
	_, err := r.l.AddonKeySet(r.ctx, AddonKeySetRequest{Key: "demo-addon", Secret: fakeProviderKey})
	wantKind(t, err, KindRefused, "a set while forced off")
	wantKind(t, r.l.AddonKeyClear(r.ctx, AddonKeyClearRequest{Key: "demo-addon"}), KindRefused, "a clear while forced off")
	if st, err := r.l.AddonKeyStatus(r.ctx, "demo-addon"); err != nil || st.State != KeySet {
		t.Errorf("status while forced off = %+v, %v", st, err)
	}
}

// TestAddonKeyCallsRefuseWhoIsNotAnAdminSession: a key of any scope, an operator session, a viewer session and
// an admin demoted since the session was read are refused on all three calls, and no key text is in any
// message. (The table of rule 13 runs the same calls against every caller; this one uses a real add-on and a
// real key, so the refusal is the role check and not a missing add-on.)
func TestAddonKeyCallsRefuseWhoIsNotAnAdminSession(t *testing.T) {
	r := keyRig(t)
	r.setKey()
	operator := r.addUser("opuser", "operator")
	viewer := r.addUser("vwuser", "viewer")
	demoted := r.addUser("demoted", "admin")
	if _, err := r.l.UserRoleSet(r.ctx, UserRoleSetRequest{UserID: demoted, Role: "viewer"}); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		ctx  context.Context
		want Kind
	}{
		"an agent key":        {keyCtx(r.admin, 1, RoleAgent), KindSessionRequired},
		"an operator key":     {keyCtx(r.admin, 1, RoleOperator), KindSessionRequired},
		"a viewer key":        {keyCtx(r.admin, 1, RoleViewer), KindSessionRequired},
		"no caller":           {context.Background(), KindSessionRequired},
		"an operator session": {passwordCtx(operator, RoleOperator), KindAdminOnly},
		"a viewer session":    {passwordCtx(viewer, RoleViewer), KindAdminOnly},
		"a demoted admin":     {adminCtx(demoted), KindAdminOnly},
	} {
		_, err := r.l.AddonKeySet(c.ctx, AddonKeySetRequest{Key: "demo-addon", Secret: "SECRET-other-caller-key"})
		wantKind(t, err, c.want, name+" setting")
		if strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%s: the message repeats the key: %q", name, err)
		}
		wantKind(t, r.l.AddonKeyClear(c.ctx, AddonKeyClearRequest{Key: "demo-addon"}), c.want, name+" clearing")
		_, err = r.l.AddonKeyStatus(c.ctx, "demo-addon")
		wantKind(t, err, c.want, name+" reading the status")
	}
	st, _ := r.l.AddonKeyStatus(r.ctx, "demo-addon")
	if st.State != KeySet || st.Last4 != "7654" {
		t.Errorf("a refused call changed the key: %+v", st)
	}
	if n := len(r.acctEvents("addon.key_set")) + len(r.acctEvents("addon.key_clear")); n != 1 {
		t.Errorf("%d key events, want the one of the first set", n)
	}
}

// TestNoErrorOfTheKeyCallsHoldsTheKey: every error the three calls return, for every way they can fail, is
// checked for the key text, whole or in part. (The refusals are also checked where they are made; this is the
// sweep.)
func TestNoErrorOfTheKeyCallsHoldsTheKey(t *testing.T) {
	r := newAddonRig(t, false)
	var errs []error
	add := func(err error) { errs = append(errs, err) }
	set := func(key, secret string) {
		_, err := r.l.AddonKeySet(r.ctx, AddonKeySetRequest{Key: key, Secret: secret})
		add(err)
	}
	set("demo-addon", fakeProviderKey) // no encryption key
	r.l.SetSecretBox(boxWith(t, 1))
	set("plain", fakeProviderKey)
	set("ghost", fakeProviderKey)
	set("Bad Key", fakeProviderKey)
	set("demo-addon", fakeProviderKey+" ")
	set("demo-addon", fakeProviderKey) // ok
	add(r.l.AddonKeyClear(r.ctx, AddonKeyClearRequest{Key: "ghost"}))
	add(r.l.AddonKeyClear(r.ctx, AddonKeyClearRequest{Key: "plain"}))
	r.l.SetAddons(r.l.addons, true)
	set("demo-addon", fakeProviderKey)
	r.l.SetAddons(r.l.addons, false)
	_, err := r.l.AddonKeySet(context.Background(), AddonKeySetRequest{Key: "demo-addon", Secret: fakeProviderKey})
	add(err)

	refused := 0
	for _, err := range errs {
		if err == nil {
			continue
		}
		refused++
		for _, piece := range []string{"fake-PRO", "PROVIDER", "middle", "7654"} {
			if strings.Contains(err.Error(), piece) {
				t.Errorf("error %q holds %q", err, piece)
			}
		}
	}
	if refused < 8 {
		t.Errorf("only %d of the calls failed: the sweep did not reach the paths it was written for", refused)
	}
}
