package server

import (
	"context"
	"errors"

	"github.com/djm56/cairnbook/internal/core"
)

// The server commands of DESIGN §5.6.11 that act on users: user add, list, unlock and
// reset-password. Each opens the database named by --db, runs one core Server... call on it and
// closes it, so the command package names no store (the reach guard). The core call holds every
// rule and writes the audit event with the actor `server`. None of them logs a password, and an
// error here never repeats an argument: a core refusal carries only its fixed message.

// commandError returns err as a plain error whose text is the core message alone, so a command
// prints `the password is not accepted: at least 12 characters` and not `invalid: ...`. An error
// that is not a core refusal, such as a database failure, is returned as it is.
func commandError(err error) error {
	var e *core.Error
	if errors.As(err, &e) {
		return errors.New(e.Message)
	}
	return err
}

// withLocal opens the database at db (creating it when create is true and it is absent), builds
// the core Service over it, runs fn, and closes the store. The database must be the one the
// server keeps its data in.
func withLocal(db string, create bool, fn func(l *core.Local) error) error {
	st, err := openDatabase(db, create)
	if err != nil {
		return err
	}
	defer st.Close()
	return fn(core.NewLocal(st))
}

// AddUser is `cairnbook user add`: it makes a user in the database at db, creating the database
// when it is absent (as AddKey does, so the first admin can be made before the server has run).
// req is passed to core.Local.ServerUserCreate, which checks the name, the role and the password
// (an empty one included), claims every ownerless key for a new admin, and writes the events. With
// req.Generate the result holds the one-time password, in its display form, returned this once.
// The returned error is plain text and never holds the password.
//
// The username rule, the role rule and, for a supplied password, the password policy run before
// the database is opened, so a refused name, role or password creates no file (a mistyped path
// stays untouched). Core applies the same rules again inside the call, and the checks that need
// the database (the name already taken) stay there, in the transaction.
func AddUser(ctx context.Context, db string, req core.ServerUserCreateRequest) (*core.UserCreated, error) {
	if err := core.CheckNewUsername(req.Username); err != nil {
		return nil, commandError(err)
	}
	if err := core.CheckNewUserRole(req.Role); err != nil {
		return nil, commandError(err)
	}
	// A request that sets both Generate and Password is refused by core with its own message, so
	// the password is judged here only when it is the one in use.
	if !req.Generate {
		if err := core.CheckPassword(req.Password, req.Username); err != nil {
			return nil, commandError(err)
		}
	}
	var out *core.UserCreated
	err := withLocal(db, true, func(l *core.Local) error {
		var err error
		out, err = l.ServerUserCreate(ctx, req)
		return err
	})
	if err != nil {
		return nil, commandError(err)
	}
	return out, nil
}

// ListUsers is `cairnbook user list`: every user of the database at db, which must exist. The
// rows hold no hash and no one-time password.
func ListUsers(ctx context.Context, db string) ([]core.UserSummary, error) {
	var out []core.UserSummary
	err := withLocal(db, false, func(l *core.Local) error {
		var err error
		out, err = l.ServerUserList(ctx)
		return err
	})
	if err != nil {
		return nil, commandError(err)
	}
	return out, nil
}

// UnlockUser is `cairnbook user unlock`: it clears the timed lock of the named user in the database
// at db, which must exist. The result says whether the account is on hold, which an unlock leaves.
func UnlockUser(ctx context.Context, db, username string) (*core.UserUnlocked, error) {
	var out *core.UserUnlocked
	err := withLocal(db, false, func(l *core.Local) error {
		var err error
		out, err = l.ServerUserUnlock(ctx, username)
		return err
	})
	if err != nil {
		return nil, commandError(err)
	}
	return out, nil
}

// ResetPassword is `cairnbook user reset-password`: it makes a new one-time password for the named
// user in the database at db, which must exist, ends the user's sessions and lifts a hold. The
// result holds the password in its display form, returned this once.
func ResetPassword(ctx context.Context, db, username string) (*core.PasswordResetResult, error) {
	var out *core.PasswordResetResult
	err := withLocal(db, false, func(l *core.Local) error {
		var err error
		out, err = l.ServerPasswordReset(ctx, username)
		return err
	})
	if err != nil {
		return nil, commandError(err)
	}
	return out, nil
}
