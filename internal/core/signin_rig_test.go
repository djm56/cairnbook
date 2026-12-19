package core

import (
	"context"
	"database/sql"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/auth"
	"github.com/djm56/cairnbook/internal/store"
)

// The rig of the password sign-in tests: a real store, a fake clock, the hash parameters
// cut down so a verification takes a millisecond, and a trace of the steps that matter to
// the lock order. The production parameters are checked once, in internal/auth.

// siT0 is the fixed start of the fake clock.
var siT0 = time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)

// siParams are the "current" parameters of the tests: the smallest argon2id accepts.
var siParams = auth.HashParams{MemoryKiB: 64, Iterations: 1, Parallelism: 1}

// siOldParams are lower than siParams, so a hash made with them is stale.
var siOldParams = auth.HashParams{MemoryKiB: 32, Iterations: 1, Parallelism: 1}

// siPassword is the password of every user the rig makes, unless a test gives another.
const siPassword = "correct horse battery"

// siClock is a fake clock that a test moves.
type siClock struct {
	mu sync.Mutex
	t  time.Time
}

// now returns the fake time.
func (c *siClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

// advance moves the fake time on by d.
func (c *siClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// siTrace records the trace events of a sign-in, and lets a test block on one.
type siTrace struct {
	mu     sync.Mutex
	events []string
	// onEvent, when set, is called with every event after it is recorded and may block.
	onEvent func(string)
}

// record is the accounts.trace function.
func (tr *siTrace) record(ev string) {
	tr.mu.Lock()
	tr.events = append(tr.events, ev)
	f := tr.onEvent
	tr.mu.Unlock()
	if f != nil {
		f(ev)
	}
}

// take returns the events so far and clears them.
func (tr *siTrace) take() []string {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	out := tr.events
	tr.events = nil
	return out
}

// count returns how many events so far have the given name.
func (tr *siTrace) count(ev string) int {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	n := 0
	for _, e := range tr.events {
		if e == ev {
			n++
		}
	}
	return n
}

// hashes returns how many argon2id operations the events so far hold.
func (tr *siTrace) hashes() int {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	n := 0
	for _, e := range tr.events {
		if strings.HasPrefix(e, "hash:") {
			n++
		}
	}
	return n
}

// siRig is one store, one Local over it with the fake clock, and its sign-in state.
type siRig struct {
	t   *testing.T
	st  *store.Store
	l   *Local
	a   *accounts
	clk *siClock
	tr  *siTrace

	mu sync.Mutex // guards n
	n  int        // the last number freshAddr used
}

// newSiRig opens a store in a temporary directory and builds the rig. slots is the number
// of hash slots, or 0 for the default.
func newSiRig(t *testing.T, slots int) *siRig {
	t.Helper()
	return newSiRigParams(t, slots, siParams)
}

// newSiRigParams is newSiRig with the "current" hash parameters params: the timing test
// raises them so a hash dominates the noise of a request.
func newSiRigParams(t *testing.T, slots int, params auth.HashParams) *siRig {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "cairnbook.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	clk := &siClock{t: siT0}
	l := NewLocal(st)
	l.clock = clk.now
	l.acctCfg = accountsConfig{params: params, slots: slots}
	a, err := l.accounts()
	if err != nil {
		t.Fatal(err)
	}
	tr := &siTrace{}
	a.trace = tr.record
	return &siRig{t: t, st: st, l: l, a: a, clk: clk, tr: tr}
}

// siHash makes a hash of pw under p, failing the test on an error.
func siHash(t *testing.T, pw string, p auth.HashParams) string {
	t.Helper()
	h, err := auth.HashPassword(pw, p)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// addUser makes an enabled user with siPassword, hashed under siParams, and returns its id.
func (r *siRig) addUser(name, role string) int64 {
	return r.addUserWith(name, role, siPassword, siParams, nil)
}

// addUserWith makes a user whose password is pw hashed under p. tempExpires, when set, makes
// the password a one-time one expiring then, with the forced change set.
func (r *siRig) addUserWith(name, role, pw string, p auth.HashParams, tempExpires *time.Time) int64 {
	r.t.Helper()
	var id int64
	err := r.st.WithTx(context.Background(), func(q store.Querier) error {
		var err error
		id, err = store.CreateUser(context.Background(), q, store.UserNew{
			Username: name, PasswordHash: siHash(r.t, pw, p),
			HashMemoryKiB: p.MemoryKiB, HashIterations: p.Iterations, HashParallelism: p.Parallelism,
			Role: role, MustChange: tempExpires != nil, TempExpiresAt: tempExpires, CreatedAt: r.clk.now(),
		})
		return err
	})
	if err != nil {
		r.t.Fatalf("create user %s: %v", name, err)
	}
	return id
}

// signIn runs UserSignIn for name and pw from addr.
func (r *siRig) signIn(name, pw, addr string) (*UserSignInResult, error) {
	return r.l.UserSignIn(context.Background(), UserSignInRequest{Username: name, Password: pw, RemoteAddr: addr})
}

// user reads a user by id.
func (r *siRig) user(id int64) store.UserInfo {
	r.t.Helper()
	u, err := store.GetUserByID(context.Background(), r.st, id)
	if err != nil {
		r.t.Fatal(err)
	}
	return u
}

// tx runs fn in one write transaction and fails the test on an error.
func (r *siRig) tx(fn func(q store.Querier) error) {
	r.t.Helper()
	if err := r.st.WithTx(context.Background(), fn); err != nil {
		r.t.Fatal(err)
	}
}

// setLock writes the lock and hold columns of user id, as a server command or a test setup
// may (no earlier read to go stale).
func (r *siRig) setLock(id int64, s store.UserLockState) {
	r.t.Helper()
	r.tx(func(q store.Querier) error { return store.SetUserLockState(context.Background(), q, id, s) })
}

// siEvent is one account_events row, as the tests read it.
type siEvent struct {
	Action string
	Actor  string
	Target sql.NullInt64
	Addr   sql.NullString
	Detail string
}

// events returns every account event in order, or those of the given action.
func (r *siRig) events(action string) []siEvent {
	r.t.Helper()
	q := `SELECT action, actor_kind, target_user_id, remote_addr, detail FROM account_events`
	var args []any
	if action != "" {
		q += ` WHERE action = ?`
		args = append(args, action)
	}
	rows, err := r.st.QueryContext(context.Background(), q+` ORDER BY id`, args...)
	if err != nil {
		r.t.Fatal(err)
	}
	defer rows.Close()
	var out []siEvent
	for rows.Next() {
		var e siEvent
		if err := rows.Scan(&e.Action, &e.Actor, &e.Target, &e.Addr, &e.Detail); err != nil {
			r.t.Fatal(err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		r.t.Fatal(err)
	}
	return out
}

// sessions returns how many UI sessions the user has.
func (r *siRig) sessions(id int64) int {
	r.t.Helper()
	var n int
	if err := r.st.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM ui_sessions WHERE user_id = ?`, id).Scan(&n); err != nil {
		r.t.Fatal(err)
	}
	return n
}

// wantRefused fails the test unless err is the one error of a refused sign-in.
func wantRefused(t *testing.T, err error, what string) {
	t.Helper()
	if KindOf(err) != KindUnauthenticated {
		t.Fatalf("%s: err = %v, want kind unauthenticated", what, err)
	}
	if e := err.(*Error); e.Message != SignInRefusedMessage {
		t.Fatalf("%s: message = %q, want %q", what, e.Message, SignInRefusedMessage)
	}
}

// failMany signs name in with a wrong password n times, each from its own address so the
// per-address throttle is not in play, and moves the clock past any lock after each. It
// leaves the account's counters as n failed real verifications would.
func (r *siRig) failMany(name string, n int) {
	r.t.Helper()
	for i := 0; i < n; i++ {
		_, err := r.signInFresh(name, "not the password!!")
		wantRefused(r.t, err, "failure "+itoa(i+1))
		r.clk.advance(16 * time.Minute)
	}
}

// freshAddr returns an address no earlier call returned, so a test that makes many sign-ins
// is not throttled by address. Addresses are in 10.0.0.0/8 and only the counter varies.
func (r *siRig) freshAddr() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.n++
	return "10." + itoa(r.n/65536%256) + "." + itoa(r.n/256%256) + "." + itoa(r.n%256)
}

// signInFresh runs UserSignIn for name and pw from a fresh address.
func (r *siRig) signInFresh(name, pw string) (*UserSignInResult, error) {
	return r.signIn(name, pw, r.freshAddr())
}

// itoa is strconv.Itoa under a short name for the tests' addresses and labels.
func itoa(n int) string { return strconv.Itoa(n) }
