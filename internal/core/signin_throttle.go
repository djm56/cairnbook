package core

import (
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"sync"
	"time"
)

// The per-address sign-in throttle (DESIGN §5.6.6, per client address).
const (
	// throttleLimit is how many failed sign-ins one address may have in throttleWindow.
	throttleLimit = 20
	// throttleWindow is the sliding window the failures are counted in.
	throttleWindow = 15 * time.Minute
	// throttleMaxEntries is the most addresses the table holds. When every entry holds a live
	// failure, an address not in the table is refused and nothing is evicted.
	throttleMaxEntries = 10000
	// throttleP48Limit is how many live /64 entries a /48 may hold before a new /64 of it is
	// counted against one entry for the whole /48.
	throttleP48Limit = 8
	// unparsedAddress is the key of every address that is not an IP address, so a client
	// address the server cannot read shares one budget rather than none.
	unparsedAddress = "unparsed"
)

// ThrottledError is what UserSignIn returns for a sign-in the per-address throttle refuses,
// before any hashing: the adapter answers 429 with Retry-After. It is not a core.Error kind,
// since it is no part of the call's meaning but of the wire form (CONTRACT §9 item 82).
type ThrottledError struct {
	// RetryAfter is when the window next has room, at least one second.
	RetryAfter time.Duration
}

// Error returns a fixed message. It names no address.
func (e *ThrottledError) Error() string {
	return fmt.Sprintf("too many sign-in attempts: try again in %d seconds", int(e.RetryAfter.Seconds()))
}

// ErrSignInBusy is what UserSignIn returns when too many sign-ins already wait for the
// account's gate or for a hash slot: the adapter answers 503 with Retry-After 5 (DESIGN
// §5.6.2). The request keeps its per-address slot as a failure.
var ErrSignInBusy = errors.New("core: sign-in is busy: try again shortly")

// SignInBusyRetryAfter is the Retry-After, in seconds, of a busy answer.
const SignInBusyRetryAfter = 5

// throttle is the in-memory table of failed sign-ins for each client address. Its mutex is a
// leaf in the lock order (DESIGN §5.6.2): held for one lookup or update, never while another
// lock is waited for.
type throttle struct {
	mu      sync.Mutex
	entries map[string]*throttleEntry
	// byP48 maps the key of a /48 to the keys of its /64 entries, so a new /64 can count the
	// live ones it would join.
	byP48  map[string]map[string]struct{}
	nextID uint64
	// nextExpiry is a lower bound on when the first entry of the table can have no live
	// failure left: the earliest, over the entries, of an entry's newest failure plus the
	// window. Before it nothing can be purged, so a refusal from a full table is answered
	// from this one value without a scan. It is exact after a purge, and may be early (never
	// late) after a release or a new failure on an old entry, which costs one purge, not a
	// wrong answer. It is zero when the table is empty.
	nextExpiry time.Time
	// purges counts the full scans purge has made. It is for tests, to show that a refusal
	// from a full table does not scan.
	purges int
}

// throttleEntry is the failures of one address (or one /48, once it has too many /64s). A
// slot is a reserved attempt: it counts as a failure from the moment it is reserved and is
// taken back only when the sign-in succeeds.
type throttleEntry struct {
	slots []throttleSlot
	p48   string // the /48 this /64 entry belongs to; empty for an IPv4 or /48 entry
}

// throttleSlot is one reserved attempt.
type throttleSlot struct {
	at time.Time
	id uint64
}

// reservation names a reserved slot, so a good sign-in can release it.
type reservation struct {
	key string
	id  uint64
}

// newThrottle returns an empty table.
func newThrottle() *throttle {
	return &throttle{entries: map[string]*throttleEntry{}, byP48: map[string]map[string]struct{}{}}
}

// addressKey returns the key an address is counted under, and the /48 key of a /64 entry
// (empty for any other). An IPv4 address is kept whole and an IPv4-mapped IPv6 address
// counts as its IPv4 form. An IPv6 address counts by its /64 prefix (DESIGN §5.6.6). Text
// that is not an address, a zone included, counts under unparsedAddress.
func addressKey(addr string) (key, p48 string) {
	a, err := netip.ParseAddr(strings.TrimSpace(addr))
	if err != nil {
		return unparsedAddress, ""
	}
	a = a.WithZone("").Unmap()
	if a.Is4() {
		return "v4:" + a.String(), ""
	}
	p64, err := a.Prefix(64)
	if err != nil {
		return unparsedAddress, ""
	}
	p48v, err := a.Prefix(48)
	if err != nil {
		return unparsedAddress, ""
	}
	return "v6/64:" + p64.Masked().Addr().String(), p48v.Masked().Addr().String()
}

// live returns the slots of e that are inside the window at now.
func (e *throttleEntry) live(now time.Time) []throttleSlot {
	cut := now.Add(-throttleWindow)
	out := e.slots[:0:0]
	for _, s := range e.slots {
		if s.at.After(cut) {
			out = append(out, s)
		}
	}
	return out
}

// hasLive reports whether e holds a failure inside the window at now. It allocates nothing,
// so the table-wide scans of purge and liveP64s do not make garbage for each entry.
func (e *throttleEntry) hasLive(now time.Time) bool {
	cut := now.Add(-throttleWindow)
	for _, s := range e.slots {
		if s.at.After(cut) {
			return true
		}
	}
	return false
}

// newestLive returns the time of e's newest failure, and whether it is inside the window at
// now. It allocates nothing.
func (e *throttleEntry) newestLive(now time.Time) (time.Time, bool) {
	cut := now.Add(-throttleWindow)
	var newest time.Time
	for _, s := range e.slots {
		if s.at.After(newest) {
			newest = s.at
		}
	}
	return newest, newest.After(cut)
}

// reserve counts one attempt from addr at now, before any hashing (DESIGN §5.6.4, step 2).
// Over the limit, counting attempts still in flight, it returns a *ThrottledError and counts
// nothing. A refused attempt is not added to the window, so a client that keeps asking cannot
// keep itself throttled for ever. When the table is full of live entries an address not in it
// is refused and nothing is evicted (the table fails closed).
func (t *throttle) reserve(addr string, now time.Time) (reservation, error) {
	key, p48 := addressKey(addr)
	t.mu.Lock()
	defer t.mu.Unlock()
	if p48 != "" {
		if _, have := t.entries[key]; !have && t.liveP64s(p48, now) >= throttleP48Limit {
			// A new /64 of a /48 that already has eight live /64s: count it against one entry
			// for the /48, so one routed allocation cannot fill the table.
			key, p48 = "v6/48:"+p48, ""
		}
	}
	e, have := t.entries[key]
	if !have {
		// A full table is scanned only when an entry can have expired since the last scan
		// (nextExpiry), so a flood of new addresses against a full table costs one comparison
		// each, not a pass over 10 000 entries under t.mu, and an address already in the table
		// is not held up behind it.
		if len(t.entries) >= throttleMaxEntries && !now.Before(t.nextExpiry) {
			t.purge(now)
		}
		if len(t.entries) >= throttleMaxEntries {
			// Every entry is live; the first has room again at nextExpiry (exact after a
			// purge, and never late).
			return reservation{}, &ThrottledError{RetryAfter: retryAfter(t.nextExpiry.Sub(now))}
		}
		e = &throttleEntry{p48: p48}
		t.entries[key] = e
		if end := now.Add(throttleWindow); t.nextExpiry.IsZero() || end.Before(t.nextExpiry) {
			t.nextExpiry = end
		}
		if p48 != "" {
			if t.byP48[p48] == nil {
				t.byP48[p48] = map[string]struct{}{}
			}
			t.byP48[p48][key] = struct{}{}
		}
	}
	e.slots = e.live(now)
	if len(e.slots) >= throttleLimit {
		return reservation{}, &ThrottledError{RetryAfter: retryAfter(e.slots[0].at.Add(throttleWindow).Sub(now))}
	}
	t.nextID++
	e.slots = append(e.slots, throttleSlot{at: now, id: t.nextID})
	return reservation{key: key, id: t.nextID}, nil
}

// release takes a reserved slot back: the sign-in it was for succeeded and was committed
// (DESIGN §5.6.4, step 7). A slot already gone from the table is not an error. When the entry
// stays, nextExpiry is lowered if the entry's window now ends before it, so nextExpiry stays a
// lower bound.
func (t *throttle) release(r reservation) {
	t.mu.Lock()
	defer t.mu.Unlock()
	e, ok := t.entries[r.key]
	if !ok {
		return
	}
	for i, s := range e.slots {
		if s.id == r.id {
			e.slots = append(e.slots[:i:i], e.slots[i+1:]...)
			break
		}
	}
	if len(e.slots) == 0 {
		// Gone, so nextExpiry stays a lower bound (it may now be early, which costs one purge).
		t.remove(r.key, e)
		return
	}
	// The entry stays, and with its newest slot gone its window may now end before nextExpiry.
	// Lower nextExpiry to it, or a full table would refuse a new address for an entry that has
	// already expired. This reads this entry's slots only, so purge stays the one full scan. The
	// time given to newestLive is unused: only the newest slot is wanted, live or not.
	if newest, _ := e.newestLive(time.Time{}); newest.Add(throttleWindow).Before(t.nextExpiry) {
		t.nextExpiry = newest.Add(throttleWindow)
	}
}

// liveP64s counts the /64 entries of the /48 p48 that hold a live failure at now.
func (t *throttle) liveP64s(p48 string, now time.Time) int {
	n := 0
	for k := range t.byP48[p48] {
		if e := t.entries[k]; e != nil && e.hasLive(now) {
			n++
		}
	}
	return n
}

// purge removes every entry with no failure in the window, and makes nextExpiry exact for
// the entries that stay. The caller holds t.mu. It is the only full scan of the table.
func (t *throttle) purge(now time.Time) {
	t.purges++
	var next time.Time
	for k, e := range t.entries {
		newest, live := e.newestLive(now)
		if !live {
			t.remove(k, e)
			continue
		}
		if end := newest.Add(throttleWindow); next.IsZero() || end.Before(next) {
			next = end
		}
	}
	t.nextExpiry = next
}

// remove deletes the entry under key, and its place in the /48 index.
func (t *throttle) remove(key string, e *throttleEntry) {
	delete(t.entries, key)
	if e.p48 != "" {
		delete(t.byP48[e.p48], key)
		if len(t.byP48[e.p48]) == 0 {
			delete(t.byP48, e.p48)
		}
	}
}

// retryAfter rounds d up to a whole second, with a floor of one.
func retryAfter(d time.Duration) time.Duration {
	if d < time.Second {
		return time.Second
	}
	return (d + time.Second - 1).Truncate(time.Second)
}

// size returns how many entries the table holds. It is for tests.
func (t *throttle) size() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.entries)
}
