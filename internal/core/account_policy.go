package core

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/djm56/cairnbook/internal/auth"
	"github.com/djm56/cairnbook/internal/store"
)

// The rules every creation path shares (DESIGN §5.6.1, §5.6.2, §5.6.3): the first admin's
// command, an admin's create and a key's name all pass through them, so no path has a rule of
// its own.

const (
	// minPasswordChars is the least a password may hold, counted as Unicode code points
	// (operator answer 12).
	minPasswordChars = 12
	// maxKeyLabelChars is the longest label a user gives an own key (DESIGN §5.6.3).
	maxKeyLabelChars = 31
	// maxActiveOwnKeys is the most unrevoked keys one user may hold (DESIGN §5.6.3).
	maxActiveOwnKeys = 25
)

// The roles of a user, as users.role holds them.
const (
	userRoleAdmin    = "admin"
	userRoleOperator = "operator"
	userRoleViewer   = "viewer"
)

// validUserRole reports whether role is one of the three roles of a user. A user has no
// agent role: agents are keys (DESIGN §5.6.1).
func validUserRole(role string) bool {
	switch role {
	case userRoleAdmin, userRoleOperator, userRoleViewer:
		return true
	}
	return false
}

// scopeAllowed reports whether a user of role may own a key of scope: the creation matrix of
// DESIGN §5.6.3. An admin and an operator may own an agent, an operator and a viewer key; a
// viewer owns viewer keys only. It is the check of every key made with an owner and of every
// key a role change keeps.
func scopeAllowed(role, scope string) bool {
	switch role {
	case userRoleAdmin, userRoleOperator:
		return scope == string(auth.ScopeAgent) || scope == string(auth.ScopeOperator) || scope == string(auth.ScopeViewer)
	case userRoleViewer:
		return scope == string(auth.ScopeViewer)
	}
	return false
}

// keptScopes returns the scopes a user of role may keep, for the keys a role change revokes
// (the ones outside this list). It is the row of the matrix scopeAllowed reads.
func keptScopes(role string) []string {
	var out []string
	for _, s := range []auth.Scope{auth.ScopeAgent, auth.ScopeOperator, auth.ScopeViewer} {
		if scopeAllowed(role, string(s)) {
			out = append(out, string(s))
		}
	}
	return out
}

// checkNewUsername refuses a username a new user may not have: one that does not fit
// DESIGN §5.6.1 (invalid) or one of the reserved names `usage-collector` and `ai-review`
// (invalid, in any case, since names fold; CONTRACT §9 items 79, 80 and 96). Whether the name is already a username or a key name is read inside the write
// transaction (nameFree), so the check and the insert cannot be raced. The messages do not echo
// the name. A username may not begin with a key prefix (the same test as the key-name rule,
// hasKeyPrefix, on the folded name): a user's own keys are named <username>-<label>, and a key
// name that begins with a prefix is refused everywhere else.
func checkNewUsername(name string) error {
	if !validUsername(name) {
		return Invalid("the username must be 3 to 32 letters, digits, dots, hyphens or underscores, starting with a letter or digit")
	}
	if hasKeyPrefix(store.FoldUsername(name)) {
		return Invalid("the username must not begin with cairnbook_ or cairn_")
	}
	if store.FoldUsername(name) == CollectorAgent {
		return Invalid("that username is reserved for the usage collector: choose another")
	}
	if isReviewName(name) {
		return Invalid("that username is reserved for the AI review: choose another")
	}
	return nil
}

// CheckNewUsername is checkNewUsername for a caller outside the package: the server package's
// AddUser runs it, with CheckPassword, before it opens a database, so a refused name creates no
// file. It is the one username rule; createUser applies it again inside the call.
func CheckNewUsername(name string) error {
	return checkNewUsername(name)
}

// CheckNewUserRole refuses a role that is none of admin, operator and viewer (invalid, with a
// fixed message). It is the one role rule: the server package's AddUser runs it, with
// CheckNewUsername and CheckPassword, before it opens a database, so a refused role creates no
// file, and createUser applies it again inside the call.
func CheckNewUserRole(role string) error {
	if !validUserRole(role) {
		return Invalid("the role must be admin, operator or viewer")
	}
	return nil
}

// nameFree refuses, inside the write transaction that is about to insert it, a name that is
// already a username or a key name, revoked keys included: a username may not equal a key name
// and a key name may not equal a username, and a name is never reused (DESIGN §5.6.1). The
// comparison is folded, so `Ana` and `ana` collide.
func nameFree(ctx context.Context, q store.Querier, name string) error {
	used, err := store.NameInUse(ctx, q, name)
	if err != nil {
		return err
	}
	if used != store.NameFree {
		return Refused("that name is already a username or a key name: choose another")
	}
	return nil
}

// CheckPassword refuses a password that breaks the policy of DESIGN §5.6.2: at most 128 bytes
// of UTF-8 (checked first, before anything is hashed), at least 12 characters counted as
// Unicode code points, and not the username (case-folded). There are no composition rules and
// no breached-password check. The password is judged exactly as typed: no trimming, no
// normalisation. A break is invalid with a fixed reason, and nothing is hashed. username may
// be empty when the password is checked before the name is known.
func CheckPassword(password, username string) error {
	if len(password) > auth.MaxPasswordBytes {
		return Invalid("the password is not accepted: at most 128 bytes")
	}
	if utf8.RuneCountInString(password) < minPasswordChars {
		return Invalid("the password is not accepted: at least 12 characters")
	}
	if username != "" && store.FoldUsername(password) == store.FoldUsername(username) {
		return Invalid("the password is not accepted: not the username")
	}
	return nil
}

// checkKeyLabel refuses a label that is not 1 to 31 letters, digits, dots, hyphens or
// underscores (DESIGN §5.6.3, the label of an own key).
func checkKeyLabel(label string) error {
	if label == "" || len(label) > maxKeyLabelChars {
		return Invalid("the key label must be 1 to 31 letters, digits, dots, hyphens or underscores")
	}
	for i := 0; i < len(label); i++ {
		c := label[i]
		ok := ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') || ('0' <= c && c <= '9') || c == '.' || c == '-' || c == '_'
		if !ok {
			return Invalid("the key label must be 1 to 31 letters, digits, dots, hyphens or underscores")
		}
	}
	return nil
}

// hasKeyPrefix reports whether name begins with either key prefix (auth.KeyPrefix or
// auth.LegacyKeyPrefix). It is the one list of prefixes a name may not begin with, shared by the
// key-name rule and the username rule.
func hasKeyPrefix(name string) bool {
	return strings.HasPrefix(name, auth.KeyPrefix) || strings.HasPrefix(name, auth.LegacyKeyPrefix)
}

// CheckKeyName refuses a name the server command `key add` may not give: a letter or digit,
// then up to 63 letters, digits, dots, hyphens or underscores, not beginning with either key
// prefix (a key pasted into the name position). It is the one key-name rule: ServerKeyCreate
// applies it, and the server package's AddKey calls it before opening a database so a refused
// name creates nothing. The prefix test is the same hasKeyPrefix list the username rule uses, on
// the folded name, so `Cairn_x` is refused as `cairn_x` is. The reserved name `ai-review` is
// refused in any case (CONTRACT §9 item 96). The messages never echo the name.
// Whether the name is taken, by a key or a user and compared folded, is nameFree's check inside
// the write transaction.
func CheckKeyName(name string) error {
	ok := len(name) >= 1 && len(name) <= 64
	for i := 0; ok && i < len(name); i++ {
		c := name[i]
		alnum := ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') || ('0' <= c && c <= '9')
		ok = alnum || (i > 0 && (c == '.' || c == '-' || c == '_'))
	}
	if !ok || hasKeyPrefix(store.FoldUsername(name)) {
		return Invalid("the key name must be 1 to 64 letters, digits, dots, hyphens or underscores, starting with a letter or digit, and must not begin with cairnbook_ or cairn_")
	}
	if isReviewName(name) {
		return Invalid("that key name is reserved for the AI review: choose another")
	}
	return nil
}
