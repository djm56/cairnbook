package ui

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/core"
	"github.com/djm56/cairnbook/internal/store"
)

// moveSelect returns the owner menu of key id on the keys page body, or "" when the page draws none.
func moveSelect(body string, id int64) string {
	return regexp.MustCompile(fmt.Sprintf(`(?s)<select id="owner-%d".*?</select>`, id)).FindString(body)
}

// TestMoveMenuListsOnlyOwnersTheServerAccepts: the Move menu of each live key lists the enabled users
// whose role may own a key of its scope and who hold fewer than 25 unrevoked keys, and not the key's own
// owner. A key that nobody can take has no form: the cell says so instead of drawing an empty menu. The
// fake core answers for the page; TestMoveMenuAgreesWithKeyReassign puts the same rules to the real one.
func TestMoveMenuListsOnlyOwnersTheServerAccepts(t *testing.T) {
	hr, fa := adminHarness(t)
	admin := adminSession(hr)
	made := time.Date(2026, 10, 1, 8, 30, 0, 0, time.UTC)
	revoked := made.Add(time.Hour)
	fa.users = []core.UserSummary{
		{ID: 1, Username: "boss", Role: "admin"},
		{ID: 2, Username: "ana", Role: "operator"},
		{ID: 3, Username: "vic", Role: "viewer"},
		{ID: 4, Username: "off", Role: "operator", Disabled: true},
		{ID: 5, Username: "full", Role: "operator"},
		{ID: 6, Username: "near", Role: "operator"},
		{ID: 7, Username: "solo", Role: "viewer"},
	}
	fa.keys = []core.KeyInfo{
		{ID: 21, Name: "ana-agent", Scope: "agent", OwnerID: 2, OwnerUsername: "ana", CreatedAt: made},
		{ID: 22, Name: "ana-viewer", Scope: "viewer", OwnerID: 2, OwnerUsername: "ana", CreatedAt: made},
		{ID: 23, Name: "ana-gone", Scope: "agent", OwnerID: 2, OwnerUsername: "ana", CreatedAt: made, RevokedAt: &revoked},
		{ID: 24, Name: "legacy-op", Scope: "operator", CreatedAt: made},
	}
	// full holds 25 unrevoked keys (the cap), near holds 24, and a revoked key does not count.
	id := int64(100)
	for i := 0; i < 25; i++ {
		id++
		fa.keys = append(fa.keys, core.KeyInfo{ID: id, Name: fmt.Sprintf("full-%d", i), Scope: "viewer", OwnerID: 5, OwnerUsername: "full", CreatedAt: made})
	}
	for i := 0; i < 24; i++ {
		id++
		fa.keys = append(fa.keys, core.KeyInfo{ID: id, Name: fmt.Sprintf("near-%d", i), Scope: "viewer", OwnerID: 6, OwnerUsername: "near", CreatedAt: made})
	}
	id++
	fa.keys = append(fa.keys, core.KeyInfo{ID: id, Name: "near-old", Scope: "viewer", OwnerID: 6, OwnerUsername: "near", CreatedAt: made, RevokedAt: &revoked})

	body := hr.do("GET", pathAdminKeys, "", admin, nil).body.String()
	offered := func(sel string) []string {
		var ids []string
		for _, m := range regexp.MustCompile(`<option value="(\d+)">`).FindAllStringSubmatch(sel, -1) {
			ids = append(ids, m[1])
		}
		return ids
	}
	cases := []struct {
		key  int64
		want []string // user ids, in list order
		why  string
	}{
		// An agent key: not the owner (2), not the viewers (3, 7: a viewer owns viewer keys only), not
		// the disabled user (4), not the user at the cap (5). near (6) has room for one more.
		{21, []string{"1", "6"}, "an agent key"},
		// A viewer key: any role, so the viewers too; still not the owner, the disabled user or the full one.
		{22, []string{"1", "3", "6", "7"}, "a viewer key"},
		// An operator key with no owner: nobody is excluded as its owner.
		{24, []string{"1", "2", "6"}, "an ownerless operator key"},
	}
	for _, tc := range cases {
		sel := moveSelect(body, tc.key)
		if sel == "" {
			t.Errorf("%s (key %d): no owner menu", tc.why, tc.key)
			continue
		}
		if got := offered(sel); strings.Join(got, ",") != strings.Join(tc.want, ",") {
			t.Errorf("%s (key %d): the menu offers users %v, want %v", tc.why, tc.key, got, tc.want)
		}
	}
	if moveSelect(body, 23) != "" || strings.Contains(body, `/ui/admin/keys/23/reassign`) {
		t.Error("a revoked key has a Move form")
	}

	// A key that nobody can take: one user, who owns it. The Revoke form stays; the Move form is replaced
	// by a note, and no select is drawn.
	fa.users = fa.users[:1]
	fa.keys = []core.KeyInfo{{ID: 31, Name: "boss-key", Scope: "agent", OwnerID: 1, OwnerUsername: "boss", CreatedAt: made}}
	body = hr.do("GET", pathAdminKeys, "", admin, nil).body.String()
	for _, want := range []string{`action="/ui/admin/keys/31/revoke"`, "No other user can take this key"} {
		if !strings.Contains(body, want) {
			t.Errorf("the page of a key nobody can take lacks %q", want)
		}
	}
	if strings.Contains(body, `<select id="owner-31"`) || strings.Contains(body, `/ui/admin/keys/31/reassign`) {
		t.Error("a key nobody can take still has a Move form")
	}
}

// TestKeysPageSaysAKeyKeepsItsNameAndShowsItsOwner: a key keeps its name when it moves, so the Owner
// column is where the current owner reads, and the page says so (operator decision of 2026-12-23: the
// name stays and the UI shows the owner).
func TestKeysPageSaysAKeyKeepsItsNameAndShowsItsOwner(t *testing.T) {
	hr, fa := adminHarness(t)
	admin := adminSession(hr)
	// The fake's key 11 is named for ana and is now boss's.
	fa.keys[0].OwnerID, fa.keys[0].OwnerUsername = 1, "boss"
	body := hr.do("GET", pathAdminKeys, "", admin, nil).body.String()
	row := regexp.MustCompile(`(?s)<tr><td class="id lead">ana-laptop</td>.*?</tr>`).FindString(body)
	if !strings.Contains(row, `data-label="Owner">boss</td>`) {
		t.Errorf("the row of a moved key does not show its current owner: %s", row)
	}
	if !strings.Contains(body, "A key keeps its name when it moves") || !strings.Contains(body, "The Owner column shows who owns it today") {
		t.Error("the keys page does not say that a key keeps its name when it moves")
	}
}

// TestAccountPageSaysAKeyKeepsItsNameWhenMoved: the account page of a password session says that the keys
// listed are the ones its user owns now, and that a key keeps its name when an admin moves it. A key
// session's account page is only the note that a key cannot use the page, with neither.
func TestAccountPageSaysAKeyKeepsItsNameWhenMoved(t *testing.T) {
	hr, _ := keysHarness(t)
	cookie, _ := hr.userSession("ana", "operator", false)
	body := hr.do("GET", "/ui/account", "", cookie, nil).body.String()
	for _, want := range []string{"keys you own now", "a key keeps its name when it moves"} {
		if !strings.Contains(body, want) {
			t.Errorf("the account page lacks %q", want)
		}
	}
	keyBody := hr.do("GET", "/ui/account", "", hr.keySession(hr.opID), nil).body.String()
	if strings.Contains(keyBody, "keeps its name") || !strings.Contains(keyBody, "a key cannot change an account") {
		t.Errorf("a key session's account page is not the key note alone: %s", keyBody)
	}
}

// TestMoveMenuAgreesWithKeyReassign puts moveTargets to the real core over a real store. For every live key
// and every user, KeyReassign accepts the move exactly when moveTargets offers the user; after an accepted
// move the key goes back to its owner, so each pair is tried from the same state. The case it exists for
// is the cap: moveTargets repeats the number core keeps in an unexported constant, and this fails if the
// two ever differ. It also holds the matrix (core.AllowedKeyScopes against scopeAllowed), the disabled
// user and the user who already owns the key.
func TestMoveMenuAgreesWithKeyReassign(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "cairnbook.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	l := core.NewLocal(st)
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

	addUser := func(name, role string) int64 {
		var id int64
		err := st.WithTx(ctx, func(q store.Querier) error {
			var err error
			id, err = store.CreateUser(ctx, q, store.UserNew{
				Username: name, PasswordHash: "not-a-real-hash", HashMemoryKiB: 8, HashIterations: 1, HashParallelism: 1,
				Role: role, CreatedAt: now,
			})
			return err
		})
		if err != nil {
			t.Fatalf("user %s: %v", name, err)
		}
		return id
	}
	n := 0
	addKey := func(owner int64, scope string) int64 {
		n++
		var id int64
		err := st.WithTx(ctx, func(q store.Querier) error {
			var err error
			id, err = store.AddAPIKey(ctx, q, store.APIKeyNew{
				Name: fmt.Sprintf("key-%d", n), Hash: fmt.Sprintf("hash-%d", n), Scope: scope, OwnerID: owner, CreatedAt: now,
			})
			return err
		})
		if err != nil {
			t.Fatalf("key %d: %v", n, err)
		}
		return id
	}

	boss := addUser("boss", "admin")
	ana := addUser("ana", "operator")
	vic := addUser("vic", "viewer")
	off := addUser("off", "operator")
	full := addUser("full", "operator")
	near := addUser("near", "viewer")
	addUser("other-admin", "admin")
	// full holds exactly the cap, near one fewer; both count unrevoked keys only. The cap is written out
	// here, not read from maxActiveKeysPerOwner: the test is there to catch that number drifting from core's.
	const coreCap = 25 // core.maxActiveOwnKeys, DESIGN §5.6.3
	for i := 0; i < coreCap; i++ {
		addKey(full, "viewer")
	}
	for i := 0; i < coreCap-1; i++ {
		addKey(near, "viewer")
	}
	gone := addKey(near, "viewer")
	if err := st.WithTx(ctx, func(q store.Querier) error { return store.RevokeAPIKeyByID(ctx, q, gone, now) }); err != nil {
		t.Fatal(err)
	}
	for _, scope := range []string{"agent", "operator", "viewer"} {
		addKey(ana, scope)
		addKey(0, scope) // a key with no owner
	}
	addKey(vic, "viewer") // a viewer owns viewer keys only
	if err := st.WithTx(ctx, func(q store.Querier) error { return store.DisableUser(ctx, q, off, now) }); err != nil {
		t.Fatal(err)
	}

	admin := core.WithCaller(ctx, core.Caller{Agent: "boss", Role: core.RoleAdmin, Auth: core.AuthPasswordSession, UserID: boss})
	keys, err := l.KeyListAll(admin)
	if err != nil {
		t.Fatal(err)
	}
	users, err := l.UserList(admin)
	if err != nil {
		t.Fatal(err)
	}
	active := activeKeysByOwner(keys)
	if active[full] != coreCap || active[near] != coreCap-1 {
		t.Fatalf("the setup holds %d and %d active keys, want %d and %d", active[full], active[near], coreCap, coreCap-1)
	}

	tried, accepted := 0, 0
	for _, k := range keys {
		if k.RevokedAt != nil {
			continue
		}
		offered := map[int64]bool{}
		for _, o := range moveTargets(k, users, active) {
			offered[o.ID] = true
		}
		for _, u := range users {
			err := l.KeyReassign(admin, core.KeyReassignRequest{KeyID: k.ID, NewOwnerID: u.ID, RemoteAddr: "192.0.2.1"})
			tried++
			if err == nil {
				accepted++
				// Put the key back, so the next user is tried against the same counts.
				// (store.SetAPIKeyOwner takes a user, so a key that had none is set back with SQL.)
				var back error
				if k.OwnerID == 0 {
					_, back = st.ExecContext(ctx, `UPDATE api_keys SET owner_id = NULL WHERE id = ?`, k.ID)
				} else {
					back = st.WithTx(ctx, func(q store.Querier) error { return store.SetAPIKeyOwner(ctx, q, k.ID, k.OwnerID) })
				}
				if back != nil {
					t.Fatal(back)
				}
			}
			if ok := err == nil; ok != offered[u.ID] {
				t.Errorf("key %s (%s, owner %d), user %s (%s): core accepts = %v (%v), the menu offers = %v",
					k.Name, k.Scope, k.OwnerID, u.Username, u.Role, ok, err, offered[u.ID])
			}
		}
	}
	if accepted == 0 || accepted == tried {
		t.Errorf("%d of %d moves were accepted: the test is not telling the two apart", accepted, tried)
	}
}
