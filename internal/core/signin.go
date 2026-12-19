package core

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/djm56/cairnbook/internal/auth"
	"github.com/djm56/cairnbook/internal/store"
)

// UserSignInRequest is a password sign-in (DESIGN §5.6.4, CONTRACT §9 item 82).
//
// Username and Password are what was typed. RemoteAddr is the client's address, taken by the
// adapter from the connection or, behind a proxy, from the last X-Forwarded-For entry
// (DESIGN §5.6.6); core keys the per-address throttle by it and never trusts a header. It is
// kept in the audit row cut to 64 bytes. PreviousToken is the session token the browser
// presented, or empty: its session is deleted when the new one is made.
type UserSignInRequest struct {
	Username      string
	Password      string
	RemoteAddr    string
	PreviousToken string
}

// SignedInUser is the user a good sign-in made a session for. MustChange is set for a
// one-time password's sign-in, whose session reaches only the forced password change.
type SignedInUser struct {
	ID         int64
	Username   string
	Role       string
	MustChange bool
}

// UserSignInResult is a good sign-in: the user, the token to set in the browser's cookie
// (the store keeps only its hash), and the session's absolute end.
type UserSignInResult struct {
	User      SignedInUser
	Token     string
	ExpiresAt time.Time
}

// PasswordSignIn is the sign-in call the UI holds: the password sign-in, the key sign-in, and the
// reservation the key sign-in makes in the same per-address throttle. Local implements it. It is not yet
// part of Service: the call is one of the signed-in forms of CONTRACT §9 item 82, which joins
// Service with the UI that uses it (M6.6 phase C), so the adapters that implement Service
// are not changed by this step.
//
// The key route's reservation is on this interface, not a second one, because the UI holds one
// accounts value for both sign-in forms and the throttle is one table that both share
// (DESIGN §5.6.6: "of either form"): one field, one nil check, and no way to hold the password
// call without the throttle that guards it.
type PasswordSignIn interface {
	// ReserveKeySignIn counts one key sign-in attempt from addr against the per-address
	// throttle, before any work on the key (DESIGN §5.6.6: the 20 failures in 15 minutes count
	// either form). It returns a *ThrottledError, with the Retry-After, when the address has
	// used its attempts; nothing is counted then. Otherwise the attempt is counted as a failure
	// and release gives the slot back: the caller calls release only once the key sign-in has
	// made its session, as a good password sign-in releases its slot, and leaves it uncalled for
	// every refusal and every error, so a failed attempt stays counted. release may be called
	// more than once. Any other error is a failure to make the sign-in state.
	ReserveKeySignIn(addr string) (release func(), err error)

	// KeySignIn signs a key in, after ReserveKeySignIn. It returns the new key session, or an
	// *Error of KindRefused for every key it refuses (KeyAgentMessage for an agent key,
	// KeyRefusedMessage for the rest), or a failure of the store. A good sign-in writes one
	// signin.key_success event, attributed to the key's owner with the key's id. See
	// Local.KeySignIn.
	KeySignIn(ctx context.Context, req KeySignInRequest) (*KeySignInResult, error)

	// UserSignIn signs a user in with a password. It returns the user and a new session, or:
	//
	//   - an *Error of KindUnauthenticated, with SignInRefusedMessage, for every refusal alike
	//     (unknown, malformed, disabled, locked, held, wrong password, expired or used one-time
	//     password), after the same work and, within noise, in the same time;
	//   - a *ThrottledError when the address has used its attempts (429, before any hashing);
	//   - ErrSignInBusy when too many wait for the account's gate or for a hash slot (503);
	//   - any other error, a failure of the store.
	UserSignIn(ctx context.Context, req UserSignInRequest) (*UserSignInResult, error)
}

var _ PasswordSignIn = (*Local)(nil)

// UserSignIn is the password sign-in of DESIGN §5.6.4. The order of its steps is the design's:
//
//  1. The per-address throttle reserves a slot, before any hashing.
//  2. The typed name's shape is checked. A bad shape is not looked up and not hashed.
//  3. The name's gate, whether or not an account has it, then (inside attempt) a hash slot.
//     The row is read holding the gate. One argon2id verification runs, against the user's hash
//     or the dummy hash, and a stale hash is followed by a dummy verification. A good
//     verification of a stale hash is re-hashed in the same slot. The slot is given back
//     before any transaction opens.
//  4. A refusal is written as a failure in a transaction of its own. A good verification goes
//     on to the session transaction, which decides.
//  5. The throttle slot is given back only after the commit of a good sign-in, and the gate
//     after that.
//
// Writes: a session, and account_events rows (signin.success, signin.failure,
// lockout.start, lockout.hold, signin.failures_suppressed), the user's lock and hold columns,
// and the user's hash when it is re-hashed.
func (l *Local) UserSignIn(ctx context.Context, req UserSignInRequest) (*UserSignInResult, error) {
	a, err := l.accounts()
	if err != nil {
		return nil, err
	}
	slot, err := a.thr.reserve(req.RemoteAddr, l.now())
	if err != nil {
		return nil, err
	}
	shapeOK := validUsername(req.Username) && req.Password != "" && len(req.Password) <= auth.MaxPasswordBytes
	releaseGate, err := a.adm.acquireGate(ctx, a.adm.gateIndex(req.Username))
	if err != nil {
		return nil, err // the throttle slot stays reserved, as a failure
	}
	a.tr("gate")
	defer func() {
		a.tr("gate-release")
		releaseGate()
	}()
	out, err := a.attempt(ctx, req, shapeOK)
	if err == nil {
		// The result is committed, so the slot goes back now, and the gate after it.
		a.thr.release(slot)
	}
	return out, err
}

// ReserveKeySignIn reserves a slot in the per-address throttle for a key sign-in from addr, so
// the UI's key route and UserSignIn share one window of 20 attempts in 15 minutes (DESIGN
// §5.6.6). The reservation is made before the key is looked up, as UserSignIn's is made before
// any hashing. It writes nothing but the in-memory table. See PasswordSignIn for the contract
// of the returned release.
func (l *Local) ReserveKeySignIn(addr string) (release func(), err error) {
	a, err := l.accounts()
	if err != nil {
		return nil, err
	}
	slot, err := a.thr.reserve(addr, l.now())
	if err != nil {
		return nil, err
	}
	return func() { a.thr.release(slot) }, nil
}

// verification is what the row read at step 3 allows: whether the typed password is checked
// against the user's own hash (real) or against the dummy, which outcome a refusal without a
// check is given, and the password as it is verified.
type verification struct {
	real     bool
	outcome  string
	password string
}

// planVerification decides, from the row as read (found is false for an unknown or malformed
// name), what the one verification of this attempt runs against. A user is verified against
// their own hash only when enabled, not locked, not held and, for a one-time password, not
// expired or used. Every other case is refused without checking the password and is verified
// against the dummy. A live one-time password is checked in its canonical form (DESIGN
// §5.6.7); a normal password is never changed.
func planVerification(u store.UserInfo, found bool, now time.Time, typed string, shapeOK bool) verification {
	v := verification{outcome: store.OutcomeWrong}
	if shapeOK {
		v.password = typed // a bad shape is never hashed, so it stays empty
	}
	if !found {
		return v
	}
	switch {
	case held(u):
		v.outcome = store.OutcomeHeld
	case locked(u, now):
		v.outcome = store.OutcomeLocked
	case u.DisabledAt != nil:
		// A disabled account's refusal reads as a wrong password and still moves failed_count.
	case u.TempExpiresAt != nil && (u.TempConsumedAt != nil || !u.TempExpiresAt.After(now)):
		v.outcome = store.OutcomeExpired
	default:
		v.real = true
		if u.TempExpiresAt != nil {
			v.password = canonicalOneTime(typed)
		}
	}
	return v
}

// hashed is the result of the hash phase of an attempt: whether the verification passed and,
// for a good verification of a stale hash, the new hash computed in the same slot.
type hashed struct {
	ok     bool
	rehash *store.UserRehash
	// fresh is, for a password change, the hash of the new password computed in the same slot
	// after a good verification. It is nil for a sign-in and for a failed verification.
	fresh *store.UserRehash
}

// attempt runs steps 3 to 5 of UserSignIn while the caller holds the name's gate.
func (a *accounts) attempt(ctx context.Context, req UserSignInRequest, shapeOK bool) (*UserSignInResult, error) {
	l := a.l
	now := l.now()
	var u store.UserInfo
	found := false
	if shapeOK {
		var err error
		u, err = store.GetUserByName(ctx, l.st, req.Username)
		switch {
		case err == nil:
			found = true
		case errors.Is(err, store.ErrNotFound):
		default:
			return nil, err
		}
	}
	plan := planVerification(u, found, now, req.Password, shapeOK)
	h, err := a.hashPhase(ctx, plan, u)
	if err != nil {
		return nil, err
	}
	var target int64
	if found {
		target = u.ID
	}
	// The verification has run, so what follows records its outcome. A client that has gone
	// away (the request's context cancelled) must not erase a failure or lose a session the
	// work was already done for, so the writes run on a context that keeps the request's
	// values and not its cancellation, bounded by a timeout of its own.
	wctx, cancel := writeContext(ctx)
	defer cancel()
	if !plan.real || !h.ok {
		// Refused without a check, or a failed real verification: the only refusal that adds
		// to the count in a row.
		return nil, a.refuse(wctx, req.RemoteAddr, failure{userID: target, outcome: plan.outcome, real: plan.real})
	}
	if a.afterVerify != nil {
		a.afterVerify()
	}
	return a.sessionPhase(wctx, req, u, h)
}

// writeContext returns the context of the writes that follow a sign-in's verification: ctx's
// values, none of its cancellation, and a timeout of signInWriteTimeout. A hash costs a
// second or more, so a client that disconnects during it would otherwise cancel the request's
// context and make the failure's transaction fail, leaving no counters moved and no
// signin.failure row (DESIGN §5.6.4, step 6). The caller calls the returned cancel.
func writeContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), signInWriteTimeout)
}

// hashPhase takes a hash slot and runs every hash of the attempt inside it, then gives the
// slot back, so no transaction opens while a slot is held (DESIGN §5.6.2). It runs exactly one
// verification at the current cost or more: against the user's hash when plan is real, else
// against the dummy; a failed verification of a stale hash is followed by a dummy
// verification at the current parameters; a good one of a stale hash is followed by the
// re-hash. A stored hash that cannot be parsed fails its verification and takes the dummy
// follow-up, like a stale one.
func (a *accounts) hashPhase(ctx context.Context, plan verification, u store.UserInfo) (hashed, error) {
	return a.hashPhaseFor(ctx, plan, u, "")
}

// hashPhaseFor is hashPhase with the password of a password change: when newPassword is not
// empty and the verification passes, the new password is hashed in the same slot (the trace
// event "hash:new") and returned as hashed.fresh, and the re-hash of the old password, which
// the change replaces, is skipped. It is how a password change computes both of its hashes
// before its transaction opens (DESIGN §5.6.2, §5.6.8).
func (a *accounts) hashPhaseFor(ctx context.Context, plan verification, u store.UserInfo, newPassword string) (hashed, error) {
	releaseSlot, err := a.adm.acquireSlot(ctx)
	if err != nil {
		return hashed{}, err
	}
	a.tr("slot")
	defer func() {
		a.tr("slot-done") // the last hash is done; the slot goes back before any transaction opens
		releaseSlot()
	}()
	dummy, err := a.dummyHash()
	if err != nil {
		return hashed{}, err
	}
	verifyDummy := func() {
		a.tr("hash:dummy")
		// The result is ignored: nobody knows the dummy's password.
		_, _, _ = auth.VerifyPassword(plan.password, dummy)
	}
	if !plan.real {
		verifyDummy()
		return hashed{}, nil
	}
	a.tr("hash:verify")
	ok, stored, err := auth.VerifyPassword(plan.password, u.PasswordHash)
	if err != nil && !errors.Is(err, auth.ErrBadHash) {
		return hashed{}, err
	}
	stale := err != nil || auth.Stale(stored, a.params)
	if !ok {
		if stale {
			verifyDummy()
		}
		return hashed{}, nil
	}
	out := hashed{ok: true}
	if newPassword != "" {
		fresh, err := a.hashNewLocked(newPassword)
		if err != nil {
			return hashed{}, err
		}
		out.fresh = fresh
		return out, nil
	}
	if stale {
		// A re-hash that fails does not fail the sign-in: the old hash stays, and the next
		// good sign-in tries again.
		a.tr("hash:rehash")
		if nh, err := auth.HashPassword(plan.password, a.params); err == nil {
			out.rehash = &store.UserRehash{PasswordHash: nh, HashMemoryKiB: a.params.MemoryKiB,
				HashIterations: a.params.Iterations, HashParallelism: a.params.Parallelism}
		}
	}
	return out, nil
}

// sessionPhase is step 7: the session transaction decides. It reads the user row again and
// makes the session only if that row still has the hash that was verified, is enabled, not
// locked, not held and, for a one-time password, the conditional update changes one row
// (store.CreateUserSession). The new session token replaces the browser's. A refusal rolls
// the transaction back, makes no session, consumes nothing, and is written as a failure in a
// new transaction, adding nothing to the count in a row.
func (a *accounts) sessionPhase(ctx context.Context, req UserSignInRequest, u store.UserInfo, h hashed) (*UserSignInResult, error) {
	l := a.l
	token, err := auth.NewToken()
	if err != nil {
		return nil, err
	}
	now := l.now()
	att := store.UserSessionAttempt{
		UserID: u.ID, VerifiedHash: u.PasswordHash, Now: now, Rehash: h.rehash,
		Session: store.UISessionNew{
			TokenHash: auth.HashToken(token), CreatedAt: now,
			ExpiresAt: now.Add(auth.SessionAbsolute), LastSeenAt: now,
		},
	}
	if req.PreviousToken != "" {
		att.PreviousTokenHash = auth.HashToken(req.PreviousToken)
	}
	var signed store.UserInfo
	err = a.budget.run(ctx, l.st, func(q store.Querier, bt *budgetTx) error {
		a.tr("tx-begin")
		if err := store.CreateUserSession(ctx, q, att); err != nil {
			return err
		}
		if err := store.InsertAccountEvent(ctx, q, store.AccountEventNew{
			OccurredAt: now, ActorKind: "user", ActorUserID: u.ID, Action: "signin.success",
			TargetUserID: u.ID, RemoteAddr: req.RemoteAddr,
		}); err != nil {
			return err
		}
		if err := bt.flush(ctx, q, now); err != nil {
			return err
		}
		var err error
		signed, err = store.GetUserByID(ctx, q, u.ID)
		return err
	})
	a.tr("tx-end")
	var refusal *store.SessionRefusal
	if errors.As(err, &refusal) {
		var target int64
		if refusal.Found {
			target = refusal.User.ID
		}
		// real is false: the verification passed, so this is not a failed guess.
		return nil, a.refuse(ctx, req.RemoteAddr, failure{userID: target, outcome: refusal.Outcome})
	}
	if err != nil {
		return nil, err
	}
	return &UserSignInResult{
		User:  SignedInUser{ID: signed.ID, Username: signed.Username, Role: signed.Role, MustChange: signed.MustChange},
		Token: token, ExpiresAt: att.Session.ExpiresAt,
	}, nil
}

// failure is a refused sign-in to record. userID is the account it was against, 0 for an
// unknown or malformed name. real is set only for a failed verification against the
// account's own hash: the one refusal that adds to run_failed_count.
type failure struct {
	userID  int64
	outcome string
	real    bool
}

// refuse writes f as a failure in its own transaction and returns the one error of a refused
// sign-in. A failure of the write itself is returned instead, as the store's error.
func (a *accounts) refuse(ctx context.Context, addr string, f failure) error {
	if err := a.writeFailure(ctx, addr, f); err != nil {
		return err
	}
	return SignInRefused()
}

// maxLockRetries bounds the re-read and recompute loop of writeFailure. Inside a write
// transaction nothing can change the row between the read and the conditional write, so the
// loop runs once; the bound turns an impossible spin into an error.
const maxLockRetries = 3

// writeFailure is step 6 of DESIGN §5.6.4: the failure's writes, in one write transaction of
// their own, opened with the gate held and no slot held. Inside it:
//
//   - the user row is read again (store.GetUserByID on this transaction's q), and the new
//     lock and hold state is worked out from that row, never from the earlier read of step 3;
//   - when the row is neither locked nor held, store.SetUserLockStateIf writes it, passing the
//     hash and the five columns just read, and a false answer re-reads and recomputes. The
//     unconditional store.SetUserLockState is never used for a failure. A locked or held
//     account's refusal moves neither counter;
//   - a lockout.start event when this failure locks the account, and a lockout.hold event when
//     it is the 100th in a row. Neither is capped;
//   - the signin.failure row, within the two per-minute budgets (failBudget).
//
// An unknown name's row names no user and no name. No event holds a username typed, a
// password or a hash.
func (a *accounts) writeFailure(ctx context.Context, addr string, f failure) error {
	err := a.budget.run(ctx, a.l.st, func(q store.Querier, bt *budgetTx) error {
		a.tr("tx-begin")
		now := a.l.now()
		var target int64
		if f.userID != 0 {
			var err error
			target, err = a.moveCounters(ctx, q, now, f.userID, f.real, actor{kind: "anonymous", addr: addr})
			if err != nil {
				return err
			}
		}
		kind, detail := kindUnknown, map[string]any(nil)
		if target != 0 {
			kind, detail = kindAccount, map[string]any{"outcome": f.outcome}
		}
		write, err := bt.admit(ctx, q, now, kind, target)
		if err != nil {
			return err
		}
		if !write {
			return nil
		}
		return insertDetail(ctx, q, now, "signin.failure", target, addr, detail)
	})
	a.tr("tx-end")
	return err
}

// moveCounters is the counter step of a failure, shared by a sign-in failure and a wrong
// current password on a password change. Inside the write transaction of q it reads the user
// row again, works the new lock and hold state out from that row, writes it with
// store.SetUserLockStateIf (never from an earlier read), and writes the lockout.start and
// lockout.hold events the move brings, as who. A locked or held account's refusal moves
// neither counter. It returns the id of the user the failure is against, 0 when the row is gone.
func (a *accounts) moveCounters(ctx context.Context, q store.Querier, now time.Time, userID int64, real bool, who actor) (int64, error) {
	var target int64
	var move failureMove
	moved := false
	for try := 0; ; try++ {
		u, err := store.GetUserByID(ctx, q, userID)
		if errors.Is(err, store.ErrNotFound) {
			break
		}
		if err != nil {
			return 0, err
		}
		target = u.ID
		if held(u) || locked(u, now) {
			break
		}
		m := nextLockState(u, real, now)
		ok, err := store.SetUserLockStateIf(ctx, q, u.ID, u.PasswordHash, store.LockStateOf(u), m.next)
		if err != nil {
			return 0, err
		}
		if ok {
			move, moved = m, true
			break
		}
		if try >= maxLockRetries {
			return 0, errors.New("core: the lock state of an account kept changing during a failure")
		}
	}
	if moved && move.lockDelay > 0 {
		if err := who.emit(ctx, q, now, "lockout.start", target, 0, map[string]any{
			"delay_seconds": int(move.lockDelay / time.Second), "failed_count": move.next.FailedCount,
		}); err != nil {
			return 0, err
		}
	}
	if moved && move.heldNow {
		if err := who.emit(ctx, q, now, "lockout.hold", target, 0, map[string]any{
			"count": move.next.RunFailedCount,
		}); err != nil {
			return 0, err
		}
	}
	return target, nil
}

// insertDetail appends one anonymous account event with a small JSON detail (nil for none).
func insertDetail(ctx context.Context, q store.Querier, at time.Time, action string, target int64, addr string, detail map[string]any) error {
	text := ""
	if detail != nil {
		b, err := json.Marshal(detail)
		if err != nil {
			return err
		}
		text = string(b)
	}
	return store.InsertAccountEvent(ctx, q, store.AccountEventNew{
		OccurredAt: at, ActorKind: "anonymous", Action: action, TargetUserID: target, RemoteAddr: addr, Detail: text,
	})
}

// validUsername reports whether name fits DESIGN §5.6.1: 3 to 32 ASCII letters, digits, dots,
// hyphens and underscores, starting with a letter or a digit. A name that does not is not
// looked up.
func validUsername(name string) bool {
	if len(name) < 3 || len(name) > 32 {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		alnum := ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') || ('0' <= c && c <= '9')
		if !alnum && (i == 0 || (c != '.' && c != '-' && c != '_')) {
			return false
		}
	}
	return true
}

// canonicalOneTime brings a typed one-time password to its canonical form (DESIGN §5.6.7):
// ASCII upper case, with spaces and hyphens removed, so the grouping, the case and a space
// picked up in copying do not matter. It is used only while the user's one-time password is
// live; a normal password is never changed. Other characters are kept, so a value with a
// stray character still fails.
func canonicalOneTime(typed string) string {
	out := make([]byte, 0, len(typed))
	for i := 0; i < len(typed); i++ {
		c := typed[i]
		switch {
		case c == ' ' || c == '-':
		case 'a' <= c && c <= 'z':
			out = append(out, c-('a'-'A'))
		default:
			out = append(out, c)
		}
	}
	return string(out)
}
