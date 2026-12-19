package core

import (
	"encoding/json"
	"errors"
	"strconv"
	"testing"
	"time"
)

// reserveN makes n reservations from addr at now and returns the first error.
func reserveN(t *testing.T, th *throttle, addr string, now time.Time, n int) error {
	t.Helper()
	for i := 0; i < n; i++ {
		if _, err := th.reserve(addr, now); err != nil {
			return err
		}
	}
	return nil
}

// wantThrottled fails the test unless err is a *ThrottledError with a sane Retry-After.
func wantThrottled(t *testing.T, err error, what string) {
	t.Helper()
	var te *ThrottledError
	if !errors.As(err, &te) {
		t.Fatalf("%s: err = %v, want a ThrottledError", what, err)
	}
	if te.RetryAfter < time.Second || te.RetryAfter > throttleWindow {
		t.Errorf("%s: Retry-After %v, want 1s to 15 minutes", what, te.RetryAfter)
	}
}

// TestThrottleTwentyInFifteenMinutes: the 21st attempt from one address inside the window is
// refused with a Retry-After, a refused attempt is not added to the window, and the window
// has room again 15 minutes after the first.
func TestThrottleTwentyInFifteenMinutes(t *testing.T) {
	th := newThrottle()
	if err := reserveN(t, th, "203.0.113.9", siT0, 20); err != nil {
		t.Fatal(err)
	}
	_, err := th.reserve("203.0.113.9", siT0.Add(time.Minute))
	wantThrottled(t, err, "21st attempt")
	for i := 0; i < 50; i++ {
		_, _ = th.reserve("203.0.113.9", siT0.Add(2*time.Minute))
	}
	if _, err := th.reserve("203.0.113.9", siT0.Add(15*time.Minute+time.Second)); err != nil {
		t.Errorf("after the window: %v (refused attempts must not extend it)", err)
	}
	if _, err := th.reserve("203.0.113.10", siT0); err != nil {
		t.Errorf("another address: %v", err)
	}
}

// TestThrottleAnswersBeforeAnyHashing: through UserSignIn, the 21st attempt is a
// ThrottledError, runs no hash, takes no gate, and writes nothing.
func TestThrottleAnswersBeforeAnyHashing(t *testing.T) {
	r := newSiRig(t, 0)
	for i := 0; i < 20; i++ {
		_, err := r.signIn("ghost"+itoa(i), "wrong password!!", "203.0.113.50")
		wantRefused(t, err, "attempt "+itoa(i+1))
	}
	r.tr.take()
	before := len(r.events(""))
	_, err := r.signIn("ghost99", "wrong password!!", "203.0.113.50")
	wantThrottled(t, err, "21st attempt")
	if got := r.tr.take(); len(got) != 0 {
		t.Errorf("a throttled attempt ran %v, want nothing", got)
	}
	if after := len(r.events("")); after != before {
		t.Errorf("a throttled attempt wrote %d events", after-before)
	}
	r.clk.advance(16 * time.Minute)
	if _, err := r.signIn("ghost99", "wrong password!!", "203.0.113.50"); KindOf(err) != KindUnauthenticated {
		t.Errorf("after the window: %v", err)
	}
}

// TestThrottleReleasesASlotOnlyOnAGoodSignIn: a good sign-in's slot is given back, so 19
// failures and a good sign-in leave room for exactly one more failure; failures stay counted.
func TestThrottleReleasesASlotOnlyOnAGoodSignIn(t *testing.T) {
	r := newSiRig(t, 0)
	r.addUser("ana", "operator")
	const addr = "203.0.113.60"
	for i := 0; i < 19; i++ {
		_, _ = r.signIn("ghost"+itoa(i), "wrong password!!", addr)
	}
	if _, err := r.signIn("ana", siPassword, addr); err != nil {
		t.Fatalf("the 20th attempt, a good one: %v", err)
	}
	if _, err := r.signIn("ghost50", "wrong password!!", addr); KindOf(err) != KindUnauthenticated {
		t.Fatalf("the failure after the release: %v", err)
	}
	_, err := r.signIn("ana", siPassword, addr)
	wantThrottled(t, err, "attempt over the limit, the right password included")
}

// TestThrottleCountsIPv6ByPrefix: two addresses of one /64 share a count, a /64 and an
// IPv4-mapped form count as their prefix and their IPv4 address, and text that is no address
// shares one budget.
func TestThrottleCountsIPv6ByPrefix(t *testing.T) {
	th := newThrottle()
	for i := 0; i < 10; i++ {
		if _, err := th.reserve("2001:db8:1:2::1", siT0); err != nil {
			t.Fatal(err)
		}
		if _, err := th.reserve("2001:db8:1:2:ffff:ffff:ffff:ffff", siT0); err != nil {
			t.Fatal(err)
		}
	}
	_, err := th.reserve("2001:db8:1:2::77", siT0)
	wantThrottled(t, err, "21st attempt in one /64")
	if _, err := th.reserve("2001:db8:1:3::1", siT0); err != nil {
		t.Errorf("another /64: %v", err)
	}
	if err := reserveN(t, th, "::ffff:192.0.2.5", siT0, 20); err != nil {
		t.Fatal(err)
	}
	_, err = th.reserve("192.0.2.5", siT0)
	wantThrottled(t, err, "an IPv4-mapped address and its IPv4 form share a count")
	if err := reserveN(t, th, "not an address", siT0, 20); err != nil {
		t.Fatal(err)
	}
	_, err = th.reserve("also not one", siT0)
	wantThrottled(t, err, "unparsed addresses share one budget")
}

// TestThrottleWidensToThe48: with 8 live /64 entries in one /48, a 9th /64 gets no entry of
// its own and counts against one entry for the /48, with the same limit of 20. The /48 holds
// at most 9 entries, and the existing /64 entries keep their own counts.
func TestThrottleWidensToThe48(t *testing.T) {
	th := newThrottle()
	p64 := func(n int) string { return "2001:db8:abcd:" + strconv.FormatInt(int64(n), 16) + "::1" }
	for n := 1; n <= 8; n++ {
		if _, err := th.reserve(p64(n), siT0); err != nil {
			t.Fatal(err)
		}
	}
	if got := th.size(); got != 8 {
		t.Fatalf("8 /64s made %d entries", got)
	}
	// The 9th and 10th /64s share the one entry for the /48: 10 from each is 20 in all.
	if err := reserveN(t, th, p64(9), siT0, 10); err != nil {
		t.Fatal(err)
	}
	if err := reserveN(t, th, p64(10), siT0, 10); err != nil {
		t.Fatal(err)
	}
	if got := th.size(); got != 9 {
		t.Errorf("entries = %d, want 9 (eight /64s and one for the /48)", got)
	}
	_, err := th.reserve(p64(11), siT0)
	wantThrottled(t, err, "the 21st attempt from the 9th, 10th and 11th /64s together")
	// An existing /64 entry is unaffected, and has its own limit.
	if err := reserveN(t, th, p64(1), siT0, 19); err != nil {
		t.Errorf("an existing /64 of the /48: %v", err)
	}
	// Another /48 is unaffected.
	if _, err := th.reserve("2001:db8:ffff:1::1", siT0); err != nil {
		t.Errorf("another /48: %v", err)
	}
}

// TestThrottleTableHoldsTenThousandAndFailsClosed: with every one of 10 000 entries live, an
// address not in the table is refused and nothing is evicted; an address already in it is
// unaffected; when entries have no live failure they are removed first.
func TestThrottleTableHoldsTenThousandAndFailsClosed(t *testing.T) {
	th := newThrottle()
	addr := func(i int) string { return "10.0." + strconv.Itoa(i/256) + "." + strconv.Itoa(i%256) }
	for i := 0; i < throttleMaxEntries; i++ {
		if _, err := th.reserve(addr(i), siT0); err != nil {
			t.Fatalf("entry %d: %v", i, err)
		}
	}
	_, err := th.reserve("192.0.2.1", siT0.Add(time.Minute))
	wantThrottled(t, err, "a new address with the table full")
	if got := th.size(); got != throttleMaxEntries {
		t.Errorf("the table holds %d entries, want %d (nothing evicted)", got, throttleMaxEntries)
	}
	if _, err := th.reserve(addr(0), siT0.Add(time.Minute)); err != nil {
		t.Errorf("an address already in the table: %v", err)
	}
	// Once the window has passed, the dead entries go first and the new address gets one.
	if _, err := th.reserve("192.0.2.1", siT0.Add(16*time.Minute)); err != nil {
		t.Errorf("after the window: %v", err)
	}
	if got := th.size(); got > 2 {
		t.Errorf("the table holds %d entries after the window, want the dead ones gone", got)
	}
}

// TestThrottleThroughUserSignInWithFullTable: a full table refuses a new address's sign-in
// with 429 before any password is checked, the owner's right password included.
func TestThrottleThroughUserSignInWithFullTable(t *testing.T) {
	r := newSiRig(t, 0)
	r.addUser("ana", "operator")
	for i := 0; i < throttleMaxEntries; i++ {
		if _, err := r.a.thr.reserve("10.1."+strconv.Itoa(i/256)+"."+strconv.Itoa(i%256), siT0); err != nil {
			t.Fatal(err)
		}
	}
	r.tr.take()
	_, err := r.signIn("ana", siPassword, "192.0.2.1")
	wantThrottled(t, err, "the owner's sign-in with the table full")
	if got := r.tr.take(); len(got) != 0 {
		t.Errorf("a refused address ran %v", got)
	}
}

// TestReserveKeySignInRefusesAFullWindowBeforeAnyWork: with 20 key attempts held, the 21st is
// a ThrottledError, and it counts nothing and runs no hash or gate.
func TestReserveKeySignInRefusesAFullWindowBeforeAnyWork(t *testing.T) {
	r := newSiRig(t, 0)
	const addr = "203.0.113.70"
	for i := 0; i < 20; i++ {
		if _, err := r.l.ReserveKeySignIn(addr); err != nil {
			t.Fatalf("attempt %d: %v", i+1, err)
		}
	}
	r.tr.take()
	_, err := r.l.ReserveKeySignIn(addr)
	wantThrottled(t, err, "21st key attempt")
	if got := r.tr.take(); len(got) != 0 {
		t.Errorf("a throttled key attempt ran %v, want nothing", got)
	}
	// A refused attempt is not added to the window: it has room 15 minutes after the first.
	r.clk.advance(throttleWindow + time.Second)
	if _, err := r.l.ReserveKeySignIn(addr); err != nil {
		t.Errorf("after the window: %v", err)
	}
}

// TestReserveKeySignInReleaseFreesTheSlot: a release gives the slot back, so a window of 20 held
// attempts has room for one more after one release, and not before. A second call to the same
// release frees nothing more.
func TestReserveKeySignInReleaseFreesTheSlot(t *testing.T) {
	r := newSiRig(t, 0)
	const addr = "203.0.113.71"
	var first func()
	for i := 0; i < 20; i++ {
		rel, err := r.l.ReserveKeySignIn(addr)
		if err != nil {
			t.Fatalf("attempt %d: %v", i+1, err)
		}
		if i == 0 {
			first = rel
		}
	}
	_, err := r.l.ReserveKeySignIn(addr)
	wantThrottled(t, err, "before any release")
	first()
	first()
	if _, err := r.l.ReserveKeySignIn(addr); err != nil {
		t.Fatalf("after one release: %v", err)
	}
	_, err = r.l.ReserveKeySignIn(addr)
	wantThrottled(t, err, "a second release of one slot must free nothing")
}

// TestKeyAndPasswordSignInsShareTheWindow: 10 held key attempts and 10 failed password attempts
// from one address fill the one window, whichever form comes next.
func TestKeyAndPasswordSignInsShareTheWindow(t *testing.T) {
	r := newSiRig(t, 0)
	r.addUser("ana", "operator")
	const addr = "203.0.113.72"
	for i := 0; i < 10; i++ {
		if _, err := r.l.ReserveKeySignIn(addr); err != nil {
			t.Fatalf("key attempt %d: %v", i+1, err)
		}
	}
	for i := 0; i < 10; i++ {
		_, err := r.signIn("ghost"+itoa(i), "wrong password!!", addr)
		wantRefused(t, err, "password attempt "+itoa(i+1))
	}
	_, err := r.l.ReserveKeySignIn(addr)
	wantThrottled(t, err, "a key attempt with the window full")
	_, err = r.signIn("ana", siPassword, addr)
	wantThrottled(t, err, "a password attempt with the window full")
}

// summary is the decoded detail of a signin.failures_suppressed row.
type summary struct {
	Minute     string `json:"minute"`
	Kind       string `json:"kind"`
	Suppressed int    `json:"suppressed"`
	Targets    []struct {
		UserID int64 `json:"user_id"`
		Count  int   `json:"count"`
	} `json:"targets"`
	Rest int `json:"rest"`
}

// summaries returns the decoded suppressed-failure rows.
func summaries(t *testing.T, r *siRig) []summary {
	t.Helper()
	var out []summary
	for _, e := range r.events("signin.failures_suppressed") {
		var s summary
		if err := json.Unmarshal([]byte(e.Detail), &s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

// TestFailureRowBudgets: 30 failure rows a minute for existing accounts and 10 for unknown
// names, from every address together; a flood of one kind leaves the other's budget whole; the
// excess is counted and not written; and the first sign-in write after the minute ends writes
// one signin.failures_suppressed row for each kind that overflowed.
func TestFailureRowBudgets(t *testing.T) {
	r := newSiRig(t, 0)
	id := r.addUser("ana", "operator")
	for i := 0; i < 50; i++ {
		_, err := r.signInFresh("ghost"+itoa(i), "wrong password!!")
		wantRefused(t, err, "unknown")
	}
	for i := 0; i < 33; i++ {
		_, err := r.signInFresh("ana", "wrong password!!")
		wantRefused(t, err, "existing account")
	}
	var unknown, account int
	for _, e := range r.events("signin.failure") {
		if e.Target.Valid {
			account++
		} else {
			unknown++
		}
	}
	if unknown != 10 || account != 30 {
		t.Fatalf("rows written: unknown %d, account %d; want 10 and 30 (a flood of unknown names leaves the account budget whole)", unknown, account)
	}
	if len(summaries(t, r)) != 0 {
		t.Fatal("a summary was written before the minute ended")
	}

	r.clk.advance(time.Minute)
	if _, err := r.signInFresh("ghost-next", "wrong password!!"); KindOf(err) != KindUnauthenticated {
		t.Fatal(err)
	}
	got := summaries(t, r)
	if len(got) != 2 {
		t.Fatalf("summaries = %+v, want one for each kind that overflowed", got)
	}
	byKind := map[string]summary{}
	for _, s := range got {
		byKind[s.Kind] = s
	}
	if s := byKind["unknown"]; s.Suppressed != 40 || s.Minute != "2026-12-18T09:00:00Z" {
		t.Errorf("unknown summary = %+v, want 40 suppressed for 09:00", s)
	}
	s := byKind["account"]
	if s.Suppressed != 3 || len(s.Targets) != 1 || s.Targets[0].UserID != id || s.Targets[0].Count != 3 || s.Rest != 0 {
		t.Errorf("account summary = %+v, want 3 suppressed, all for the target", s)
	}
	// The new minute starts with a full budget, and writes no summary again.
	if _, err := r.signInFresh("ghost-last", "wrong password!!"); KindOf(err) != KindUnauthenticated {
		t.Fatal(err)
	}
	if len(summaries(t, r)) != 2 {
		t.Error("a summary was written twice")
	}
	// The failures were counted by the account's counters even where their rows were not.
	if u := r.user(id); u.FailedCount != 5 || u.RunFailedCount != 5 {
		t.Errorf("counters %d/%d: failures past the lock are refused without moving them", u.FailedCount, u.RunFailedCount)
	}
}

// TestFailureSummaryNamesTheLargest20Targets: the account summary names at most 20 targets,
// largest first, and the rest as one count.
func TestFailureSummaryNamesTheLargest20Targets(t *testing.T) {
	r := newSiRig(t, 0)
	r.addUser("main", "operator")
	for i := 0; i < 30; i++ {
		_, _ = r.signInFresh("main", "wrong password!!")
	}
	ids := map[string]int64{}
	for i := 0; i < 22; i++ {
		name := "user" + itoa(i)
		ids[name] = r.addUser(name, "operator")
	}
	// user0 is failed 3 times and user1 twice; the other twenty once each.
	for i, times := range map[int]int{0: 3, 1: 2} {
		for j := 0; j < times; j++ {
			_, _ = r.signInFresh("user"+itoa(i), "wrong password!!")
		}
	}
	for i := 2; i < 22; i++ {
		_, _ = r.signInFresh("user"+itoa(i), "wrong password!!")
	}
	r.clk.advance(time.Minute)
	_, _ = r.signInFresh("ghost-next", "wrong password!!")
	var acct *summary
	for _, s := range summaries(t, r) {
		if s.Kind == "account" {
			s := s
			acct = &s
		}
	}
	if acct == nil {
		t.Fatal("no account summary")
	}
	if acct.Suppressed != 25 || len(acct.Targets) != 20 || acct.Rest != 2 {
		t.Fatalf("summary: %d suppressed, %d targets, rest %d; want 25, 20, 2", acct.Suppressed, len(acct.Targets), acct.Rest)
	}
	if acct.Targets[0].UserID != ids["user0"] || acct.Targets[0].Count != 3 || acct.Targets[1].UserID != ids["user1"] || acct.Targets[1].Count != 2 {
		t.Errorf("largest targets first: %+v", acct.Targets[:2])
	}
}
