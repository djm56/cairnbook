package core

import (
	"sync"

	"github.com/djm56/cairnbook/internal/auth"
)

// accounts is the state of password sign-in that lives in memory and is shared by every
// request of one server (DESIGN §5.6): the gates and hash slots, the per-address throttle,
// the failure-row budgets and the dummy hash. Local makes one on the first sign-in, or at
// PrepareSignIn. It holds no state a second process could share: a host runs one server
// (DEPLOY.md).
type accounts struct {
	l      *Local
	params auth.HashParams
	adm    *admission
	thr    *throttle
	budget failBudget

	dummyMu sync.Mutex
	dummy   string

	// trace is a test seam. When it is set, each step of a sign-in that matters to the lock
	// order calls it with a short name: "gate", "slot", "hash:verify", "hash:dummy",
	// "hash:rehash", "slot-done", "tx-begin", "tx-end" and "gate-release". "slot-done" and
	// "gate-release" are called just before the slot or the gate is given back. The call may
	// block, so a test can hold a request at a known point. It is nil in production.
	trace func(event string)

	// afterVerify is a test seam: the hook DESIGN §5.6.4 names. It is called after the first
	// decision and before the session transaction opens, and a test commits a reset, a
	// password change, a disable, or a lock or hold there. It is nil in the server.
	afterVerify func()
}

// accountsConfig is what a test sets before the first sign-in to run it fast or narrow. The
// zero value is production: the parameters of DESIGN §5.6.2 and min(4, CPUs) hash slots.
type accountsConfig struct {
	params auth.HashParams
	slots  int
}

// tr calls the trace seam, when there is one.
func (a *accounts) tr(event string) {
	if a.trace != nil {
		a.trace(event)
	}
}

// accounts returns the sign-in state of l, making it on the first call. The parameters are
// DESIGN's unless a test set others. A failure here is the system's entropy failing.
func (l *Local) accounts() (*accounts, error) {
	l.acctMu.Lock()
	defer l.acctMu.Unlock()
	if l.acct != nil {
		return l.acct, nil
	}
	params := auth.CurrentHashParams
	if l.acctCfg.params != (auth.HashParams{}) {
		params = l.acctCfg.params
	}
	slots := hashSlotCount()
	if l.acctCfg.slots > 0 {
		slots = l.acctCfg.slots
	}
	adm, err := newAdmission(slots)
	if err != nil {
		return nil, err
	}
	l.acct = &accounts{l: l, params: params, adm: adm, thr: newThrottle()}
	return l.acct, nil
}

// PrepareSignIn makes the dummy hash now, so the first sign-in after the server starts costs
// no more than any other (DESIGN §5.6.2: made once, at server start). A sign-in makes it
// itself if this was not called or failed, so calling it is an optimisation of timing and
// never a requirement. It costs one hash.
func (l *Local) PrepareSignIn() error {
	a, err := l.accounts()
	if err != nil {
		return err
	}
	_, err = a.dummyHash()
	return err
}

// dummyHash returns the dummy hash, making it on the first call. It runs one hash and holds
// no gate or slot: it is made at start, before any request, or by the first sign-in, which
// holds both, so a request never waits on it for another lock.
func (a *accounts) dummyHash() (string, error) {
	a.dummyMu.Lock()
	defer a.dummyMu.Unlock()
	if a.dummy != "" {
		return a.dummy, nil
	}
	h, err := auth.NewDummyHash(a.params)
	if err != nil {
		return "", err
	}
	a.dummy = h
	return h, nil
}
