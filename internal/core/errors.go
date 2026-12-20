package core

import (
	"errors"
	"fmt"
)

// Kind classifies an Error. Adapters map kinds to their own form: an MCP
// tool error, an HTTP status.
type Kind string

const (
	// KindNotFound: the task, step, learning or directive does not exist in the
	// caller's project.
	KindNotFound Kind = "not_found"
	// KindInvalid: the request is malformed: a required field is empty, an
	// enum value is unknown, or the caller has no project or agent.
	KindInvalid Kind = "invalid"
	// KindRefused: the request is well formed but a rule forbids it now: the
	// close policy, a status transition, a second active task.
	KindRefused Kind = "refused"
	// KindOperatorOnly: the call is an operator decision and the caller is
	// not an operator.
	KindOperatorOnly Kind = "operator_only"
	// KindUnauthenticated: a password sign-in was refused. UserSignIn is the one call core
	// answers with it, with one fixed message for every refusal (CONTRACT §1.2, §9 item 82).
	KindUnauthenticated Kind = "unauthenticated"
	// KindSessionRequired: an admin or own-account action was made by a caller that did not
	// sign in with a password, an API key of any scope included (rule 13, CONTRACT §9 item 81).
	KindSessionRequired Kind = "session_required"
	// KindAdminOnly: an admin action was made from a password session whose user is not an
	// admin (CONTRACT §9 item 81).
	KindAdminOnly Kind = "admin_only"
)

// Error is the error every Service call returns for a failure the caller
// can act on. Any other error is an internal failure.
type Error struct {
	Kind    Kind   `json:"kind"`
	Message string `json:"message"`
	// Missing lists what a refused task_close lacks, as the stable keys
	// documented in docs/CONTRACT.md ("summary", "lessons", ...).
	Missing []string `json:"missing,omitempty"`
}

func (e *Error) Error() string {
	return fmt.Sprintf("%s: %s", e.Kind, e.Message)
}

// KindOf returns the kind of err, or "" when err is not an *Error.
func KindOf(err error) Kind {
	var e *Error
	if errors.As(err, &e) {
		return e.Kind
	}
	return ""
}

// MissingOf returns the Missing list of a refused call, or nil.
func MissingOf(err error) []string {
	var e *Error
	if errors.As(err, &e) {
		return e.Missing
	}
	return nil
}

func NotFound(format string, args ...any) *Error {
	return &Error{Kind: KindNotFound, Message: fmt.Sprintf(format, args...)}
}

func Invalid(format string, args ...any) *Error {
	return &Error{Kind: KindInvalid, Message: fmt.Sprintf(format, args...)}
}

func Refused(format string, args ...any) *Error {
	return &Error{Kind: KindRefused, Message: fmt.Sprintf(format, args...)}
}

func OperatorOnly(format string, args ...any) *Error {
	return &Error{Kind: KindOperatorOnly, Message: fmt.Sprintf(format, args...)}
}

// SessionRequired returns the error of an admin or own-account action made without a password
// session.
func SessionRequired(format string, args ...any) *Error {
	return &Error{Kind: KindSessionRequired, Message: fmt.Sprintf(format, args...)}
}

// AdminOnly returns the error of an admin action made by a user who is not an admin.
func AdminOnly(format string, args ...any) *Error {
	return &Error{Kind: KindAdminOnly, Message: fmt.Sprintf(format, args...)}
}

// PasswordRefusedMessage is the one message of a refused password change: a wrong current
// password, a locked or held account, and a hash that changed under the change all read alike
// (DESIGN §5.6.8). It never says which.
const PasswordRefusedMessage = "The password was not accepted."

// PasswordRefused returns the one error of a refused password change, of kind refused.
func PasswordRefused() *Error {
	return &Error{Kind: KindRefused, Message: PasswordRefusedMessage}
}

// SignInRefusedMessage is the one message of every refused password sign-in: an unknown,
// malformed, disabled, locked, held or wrong-password sign-in, and an expired or used one-time
// password. It never says which (DESIGN §5.6.4, step 6).
const SignInRefusedMessage = "The username or password was not accepted."

// SignInRefused returns the one error of a refused password sign-in.
func SignInRefused() *Error {
	return &Error{Kind: KindUnauthenticated, Message: SignInRefusedMessage}
}

// The two messages of a refused key sign-in (DESIGN §5.5, Sign-in). Neither repeats what was
// typed or names the key. An agent key is refused by name, since the web UI signs in operator
// and viewer keys only; every other refusal reads alike.
const (
	KeyAgentMessage   = "This is an agent key. The web UI signs in operator and viewer keys."
	KeyRefusedMessage = "The key was not accepted."
)

// ErrNoProject is returned for every agent call whose caller has no project.
// The message names the fix; there is no default project (DESIGN.md §2.1).
var ErrNoProject = Invalid("no project: run `cairnbook init` in the project, or set CAIRNBOOK_PROJECT")
