package core

import (
	"context"
	"regexp"
	"strings"
	"unicode"
)

// Role is what a caller may do. Adapters set it: the MCP adapter always uses
// RoleAgent; the server derives it from the API key's scope, never from
// anything the client says.
type Role string

const (
	RoleAgent    Role = "agent"
	RoleOperator Role = "operator"
	// RoleViewer may read and not write. Core treats it as an agent for reads, except
	// that a viewer's read of a project with no row is not_found and writes no row
	// (CONTRACT §9 item 44). Only the wire form refuses its writes (DESIGN.md §5.4,
	// CONTRACT §1.2).
	RoleViewer Role = "viewer"
	// RoleAdmin is the role of a user who may do everything an operator may and the admin
	// actions of DESIGN §5.6.8. It comes from a signed-in password session alone, never from
	// a key (CONTRACT §9 items 80 and 81).
	RoleAdmin Role = "admin"
)

// AuthMethod is how a caller signed in (CONTRACT §1.1, §9 item 81). The admin and own-account
// calls of DESIGN §5.6.8 accept AuthPasswordSession only, so the zero value, a caller whose
// way in is not known, is refused like a key: a missing value never opens an admin action.
type AuthMethod string

const (
	// AuthPasswordSession is a user who signed in with a username and password.
	AuthPasswordSession AuthMethod = "password_session"
	// AuthKey is a call made with an API key, directly or through a key session.
	AuthKey AuthMethod = "key"
)

// Caller identifies who makes a call (DESIGN.md §2.1). It travels in the
// context so that request types carry only the call's own fields.
//
// The last three fields are the account fields (DESIGN §5.6.8, §5.6.9). Auth is how the
// caller signed in. UserID is the signed-in user of a password session, and the owner of the
// key for a key caller (0 for a key with no owner). KeyID is the key of a key caller. The
// adapter sets them from the session or the key, never from anything the client sends.
type Caller struct {
	Project string // required for every Agent call
	Agent   string // required for every Agent write: "main", "reviewer", ...
	Session string // optional, when the client supplies one
	Client  string // optional: "claude-code", "opencode", ...
	Role    Role
	Auth    AuthMethod
	UserID  int64
	KeyID   int64
}

type callerKey struct{}

// WithCaller returns ctx carrying c.
func WithCaller(ctx context.Context, c Caller) context.Context {
	return context.WithValue(ctx, callerKey{}, c)
}

// CallerFrom returns the caller in ctx, if any.
func CallerFrom(ctx context.Context) (Caller, bool) {
	c, ok := ctx.Value(callerKey{}).(Caller)
	return c, ok
}

var projectName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// ValidProjectName reports whether name is a valid project name: lowercase
// letters, digits and single hyphens, at most 64 characters.
func ValidProjectName(name string) bool {
	return len(name) <= 64 && projectName.MatchString(name)
}

// CheckCaller refuses an agent, client or session name that the wire form cannot carry
// unchanged. The name must hold no control character and no space at either end. An HTTP
// header value cannot carry a control character, and loses its edge spaces on the way, so
// a name that passed here would reach the server as a different name. A blank name is no
// name: the agent is refused by the write checks (CONTRACT §1.1), and the session and
// client are optional. CheckCaller writes nothing. The client runs it before a call is
// sent, so the same refusal comes back over HTTP.
func CheckCaller(c Caller) error {
	if err := checkName("agent name", c.Agent); err != nil {
		return err
	}
	if err := checkName("client name", c.Client); err != nil {
		return err
	}
	return checkName("session", c.Session)
}

// checkName is CheckCaller for one name. The message names the field and the fix.
func checkName(field, name string) error {
	if blank(name) || (strings.IndexFunc(name, unicode.IsControl) < 0 && strings.TrimSpace(name) == name) {
		return nil
	}
	return Invalid("the %s %q has a control character or a space at its edge: give a name of printable text with no space at either end", field, name)
}
