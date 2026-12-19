package auth

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// fast are parameters small enough that a hash takes a millisecond. The production values are
// checked once, in TestCurrentParametersAreTheDesigns.
var fast = HashParams{MemoryKiB: 64, Iterations: 1, Parallelism: 1}

// TestCurrentParametersAreTheDesigns checks DESIGN §5.6.2: argon2id, 19456 KiB, 2 passes,
// 1 lane, a 16-byte salt and a 32-byte tag in a PHC string, and that the hash verifies. It
// reports the time one hash takes at these settings.
func TestCurrentParametersAreTheDesigns(t *testing.T) {
	if CurrentHashParams != (HashParams{MemoryKiB: 19456, Iterations: 2, Parallelism: 1}) {
		t.Fatalf("CurrentHashParams = %+v", CurrentHashParams)
	}
	start := time.Now()
	h, err := HashPassword("a password of the design's kind", CurrentHashParams)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("one argon2id hash at the production parameters: %v", time.Since(start))
	if !strings.HasPrefix(h, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Errorf("hash = %q", h)
	}
	parsed, err := ParseHash(h)
	if err != nil || len(parsed.Salt) != 16 || len(parsed.Tag) != 32 {
		t.Errorf("parsed %+v, %v; want a 16-byte salt and a 32-byte tag", parsed, err)
	}
	if ok, p, err := VerifyPassword("a password of the design's kind", h); !ok || err != nil || p != CurrentHashParams {
		t.Errorf("verify = %v, %+v, %v", ok, p, err)
	}
}

// TestHashAndVerify covers the right and a wrong password, the exactness of the password
// (no trimming, no case folding), and that two hashes of one password differ by their salt.
func TestHashAndVerify(t *testing.T) {
	h1, err := HashPassword("Correct Horse 12", fast)
	if err != nil {
		t.Fatal(err)
	}
	h2, _ := HashPassword("Correct Horse 12", fast)
	if h1 == h2 {
		t.Error("two hashes of one password are equal: the salt is not random")
	}
	for _, c := range []struct {
		pw   string
		want bool
	}{
		{"Correct Horse 12", true}, {"correct horse 12", false}, {" Correct Horse 12", false},
		{"Correct Horse 12 ", false}, {"", false}, {"Correct Horse 1", false},
	} {
		ok, p, err := VerifyPassword(c.pw, h1)
		if err != nil || ok != c.want || p != fast {
			t.Errorf("VerifyPassword(%q) = %v, %+v, %v; want %v", c.pw, ok, p, err, c.want)
		}
	}
}

// TestParseHashRefusesWhatIsNotOurs: a string that is not an argon2id PHC hash of this
// package's form, or whose parameters are out of bounds, is ErrBadHash and echoes nothing.
func TestParseHashRefusesWhatIsNotOurs(t *testing.T) {
	good, err := HashPassword("pw", fast)
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(good, "$") // "", argon2id, v=19, params, salt, tag
	build := func(p ...string) string { return "$" + strings.Join(p, "$") }
	for name, bad := range map[string]string{
		"empty":            "",
		"plain text":       "hunter2",
		"argon2i":          build("argon2i", parts[2], parts[3], parts[4], parts[5]),
		"old version":      build("argon2id", "v=16", parts[3], parts[4], parts[5]),
		"no version":       build("argon2id", parts[3], parts[4], parts[5]),
		"params reordered": build("argon2id", "v=19", "t=1,m=64,p=1", parts[4], parts[5]),
		"a fourth param":   build("argon2id", "v=19", "m=64,t=1,p=1,x=1", parts[4], parts[5]),
		"memory too big":   build("argon2id", "v=19", "m=99999999,t=1,p=1", parts[4], parts[5]),
		"memory too small": build("argon2id", "v=19", "m=4,t=1,p=1", parts[4], parts[5]),
		"zero passes":      build("argon2id", "v=19", "m=64,t=0,p=1", parts[4], parts[5]),
		"lane over memory": build("argon2id", "v=19", "m=64,t=1,p=9", parts[4], parts[5]),
		"a signed number":  build("argon2id", "v=19", "m=+64,t=1,p=1", parts[4], parts[5]),
		"padded salt":      build("argon2id", "v=19", parts[3], parts[4]+"==", parts[5]),
		"short salt":       build("argon2id", "v=19", parts[3], "AAAA", parts[5]),
		"short tag":        build("argon2id", "v=19", parts[3], parts[4], "AAAA"),
		"extra part":       good + "$x",
	} {
		if _, err := ParseHash(bad); !errors.Is(err, ErrBadHash) {
			t.Errorf("%s: ParseHash err = %v, want ErrBadHash", name, err)
		}
		if ok, _, err := VerifyPassword("pw", bad); ok || !errors.Is(err, ErrBadHash) {
			t.Errorf("%s: VerifyPassword = %v, %v; want false, ErrBadHash", name, ok, err)
		}
	}
	if _, err := HashPassword("pw", HashParams{MemoryKiB: 1, Iterations: 1, Parallelism: 1}); err == nil {
		t.Error("HashPassword accepted out-of-bounds parameters")
	}
}

// TestStale: a hash is stale when its parameters differ from the current ones.
func TestStale(t *testing.T) {
	if Stale(CurrentHashParams, CurrentHashParams) {
		t.Error("the current parameters are stale")
	}
	for _, lower := range []HashParams{{19455, 2, 1}, {19456, 1, 1}, {8192, 3, 1}} {
		if !Stale(lower, CurrentHashParams) {
			t.Errorf("%+v is not stale", lower)
		}
	}
}

// TestDummyHashNeverVerifies: the dummy hash is a real hash under the given parameters of a
// password nobody knows, so no typed value, an empty one included, passes against it.
func TestDummyHashNeverVerifies(t *testing.T) {
	d, err := NewDummyHash(fast)
	if err != nil {
		t.Fatal(err)
	}
	p, err := ParseHash(d)
	if err != nil || p.Params != fast {
		t.Fatalf("the dummy hash is not a hash under the given parameters: %+v, %v", p, err)
	}
	for _, pw := range []string{"", "password", "hunter2", d} {
		if ok, _, _ := VerifyPassword(pw, d); ok {
			t.Errorf("%q verified against the dummy hash", pw)
		}
	}
	other, _ := NewDummyHash(fast)
	if other == d {
		t.Error("two dummy hashes are equal")
	}
}
