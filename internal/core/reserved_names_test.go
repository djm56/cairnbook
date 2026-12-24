package core

import (
	"context"
	"strings"
	"testing"
)

// reviewNames is the reserved name of the AI review in the cases CONTRACT §9 item 96 asks for:
// lower case, upper case and a mix.
var reviewNames = []string{"ai-review", "AI-REVIEW", "Ai-Review"}

// TestAIReviewNameIsReservedForUsernames checks the user refusal: a user add (the server
// command) and an admin's create refuse the name in any case as invalid and do not echo it.
func TestAIReviewNameIsReservedForUsernames(t *testing.T) {
	ctx := context.Background()
	r := newSiRig(t, 0)
	admin := r.addUser("boss", "admin")
	for _, name := range reviewNames {
		_, err := r.l.ServerUserCreate(ctx, ServerUserCreateRequest{Username: name, Role: "operator", Password: siPassword})
		wantKind(t, err, KindInvalid, "user add "+name)
		if err != nil && strings.Contains(strings.ToLower(err.Error()), "ai-review") {
			t.Errorf("user add %s echoes the name: %v", name, err)
		}
		_, err = r.l.UserCreate(adminCtx(admin), UserCreateRequest{Username: name, Role: "operator"})
		wantKind(t, err, KindInvalid, "admin create "+name)
		wantKind(t, CheckNewUsername(name), KindInvalid, "CheckNewUsername "+name)
	}
	// A name that only contains it is fine.
	if err := CheckNewUsername("ai-review2"); err != nil {
		t.Errorf("ai-review2 refused: %v", err)
	}
}

// TestAIReviewNameIsReservedForKeys checks the key refusals: the shared name rule and a key add
// by the server command, in any case, without echoing the name. A key a user makes for
// themselves is named <username>-<label>, and a username has at least 3 characters, so that
// path cannot come out as `ai-review`: no separate rule is needed there.
func TestAIReviewNameIsReservedForKeys(t *testing.T) {
	ctx := context.Background()
	r := newSiRig(t, 0)
	r.addUser("ana", "operator")
	for _, name := range reviewNames {
		wantKind(t, CheckKeyName(name), KindInvalid, "CheckKeyName "+name)
		_, err := r.l.ServerKeyCreate(ctx, ServerKeyCreateRequest{Name: name, Scope: "agent", Owner: "ana"})
		wantKind(t, err, KindInvalid, "key add "+name)
		if err != nil && strings.Contains(strings.ToLower(err.Error()), "ai-review") {
			t.Errorf("key add %s echoes the name: %v", name, err)
		}
	}
	// Neighbouring names are not reserved.
	for _, ok := range []string{"ai-review2", "ci-review", "ai-reviewer"} {
		if err := CheckKeyName(ok); err != nil {
			t.Errorf("%s refused: %v", ok, err)
		}
	}
}
