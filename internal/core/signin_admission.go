package core

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"runtime"
	"sync"

	"github.com/djm56/cairnbook/internal/store"
)

// The admission limits of a sign-in (DESIGN §5.6.2, §5.6.6).
const (
	// numGates is the size of the fixed array of per-name gates.
	numGates = 1024
	// maxWaiters is the most requests that may wait, for a gate or for a hash slot taken
	// together. The next is ErrSignInBusy.
	maxWaiters = 32
	// maxGateWaiters is the most requests that may wait for one gate, one more being served.
	maxGateWaiters = 4
	// maxHashSlots is the cap on hashes at once, before the number of CPUs lowers it.
	maxHashSlots = 4
)

// hashSlotCount returns how many hashes may run at once: min(4, the number of CPUs), at
// least one (DESIGN §5.6.2).
func hashSlotCount() int {
	return max(1, min(maxHashSlots, runtime.NumCPU()))
}

// waiter is one request queued for a gate or a slot. Its channel is closed when the gate or
// the slot is handed to it.
type waiter struct{ ch chan struct{} }

// gate is one of the per-name gates: whether it is held, and who waits for it, in order.
type gate struct {
	held bool
	q    []*waiter
}

// admission holds the in-memory locks of a sign-in, in the one global order of DESIGN
// §5.6.2: the account's gate, then a hash slot, then the database write transaction. It
// owns the first two. The mutex is held for one decision and never while a request waits, so
// it is a leaf and cannot take part in a cycle.
type admission struct {
	mu      sync.Mutex
	waiting int // requests waiting for a gate or a slot, together
	gates   [numGates]gate
	// slotsFree is how many hash slots are free; slotQ queues the requests waiting for one.
	slotsFree int
	slotQ     []*waiter
	// key keys the HMAC that selects a gate, made at start so an attacker cannot choose
	// names that share the owner's gate.
	key [32]byte
}

// newAdmission returns an admission with slots hash slots and a random gate key.
func newAdmission(slots int) (*admission, error) {
	a := &admission{slotsFree: slots}
	if _, err := rand.Read(a.key[:]); err != nil {
		return nil, err
	}
	return a, nil
}

// gateIndex returns the gate the typed name selects: an HMAC-SHA-256 of the name folded to
// ASCII lower case, keyed with the start-up value, modulo 1024. It is the same whether or
// not an account has the name, and whether or not the name is well formed: a malformed name
// is folded and hashed as typed.
func (a *admission) gateIndex(name string) int {
	mac := hmac.New(sha256.New, a.key[:])
	mac.Write([]byte(store.FoldUsername(name)))
	return int(binary.BigEndian.Uint64(mac.Sum(nil)[:8]) % numGates)
}

// acquireGate takes gate i, waiting behind earlier requests for it. It returns the function
// that gives the gate back, which the caller must call exactly once, after the outcome is
// committed. When four already wait for the gate, or 32 wait in all, it returns
// ErrSignInBusy at once. A cancelled context ends the wait and returns the context's error.
func (a *admission) acquireGate(ctx context.Context, i int) (func(), error) {
	a.mu.Lock()
	g := &a.gates[i]
	if !g.held {
		g.held = true
		a.mu.Unlock()
		return func() { a.releaseGate(i) }, nil
	}
	if len(g.q) >= maxGateWaiters || a.waiting >= maxWaiters {
		a.mu.Unlock()
		return nil, ErrSignInBusy
	}
	w := &waiter{ch: make(chan struct{})}
	g.q = append(g.q, w)
	a.waiting++
	a.mu.Unlock()

	select {
	case <-w.ch:
		return func() { a.releaseGate(i) }, nil
	case <-ctx.Done():
		a.mu.Lock()
		for j, q := range g.q {
			if q == w {
				g.q = append(g.q[:j:j], g.q[j+1:]...)
				a.waiting--
				a.mu.Unlock()
				return nil, ctx.Err()
			}
		}
		a.mu.Unlock()
		// The gate was handed over as the context ended: it is ours, so give it on.
		a.releaseGate(i)
		return nil, ctx.Err()
	}
}

// releaseGate hands gate i to the next request waiting for it, or marks it free.
func (a *admission) releaseGate(i int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	g := &a.gates[i]
	if len(g.q) == 0 {
		g.held = false
		return
	}
	w := g.q[0]
	g.q = g.q[1:]
	a.waiting--
	close(w.ch)
}

// acquireSlot takes a hash slot, waiting behind earlier requests. It returns the function
// that gives the slot back. The caller holds the account's gate already and holds no
// transaction. The waiting limit and the context are as for acquireGate.
func (a *admission) acquireSlot(ctx context.Context) (func(), error) {
	a.mu.Lock()
	if a.slotsFree > 0 {
		a.slotsFree--
		a.mu.Unlock()
		return a.releaseSlot, nil
	}
	if a.waiting >= maxWaiters {
		a.mu.Unlock()
		return nil, ErrSignInBusy
	}
	w := &waiter{ch: make(chan struct{})}
	a.slotQ = append(a.slotQ, w)
	a.waiting++
	a.mu.Unlock()

	select {
	case <-w.ch:
		return a.releaseSlot, nil
	case <-ctx.Done():
		a.mu.Lock()
		for j, q := range a.slotQ {
			if q == w {
				a.slotQ = append(a.slotQ[:j:j], a.slotQ[j+1:]...)
				a.waiting--
				a.mu.Unlock()
				return nil, ctx.Err()
			}
		}
		a.mu.Unlock()
		a.releaseSlot()
		return nil, ctx.Err()
	}
}

// releaseSlot hands the slot to the next request waiting, or marks it free.
func (a *admission) releaseSlot() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.slotQ) == 0 {
		a.slotsFree++
		return
	}
	w := a.slotQ[0]
	a.slotQ = a.slotQ[1:]
	a.waiting--
	close(w.ch)
}

// waitingNow returns how many requests wait for a gate or a slot. It is for tests.
func (a *admission) waitingNow() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.waiting
}
