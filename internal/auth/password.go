package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"
)

// The password rules that hashing needs (DESIGN §5.6.2). The policy for choosing a password
// (its least length, the username rule) belongs to the calls that set one and is not here.
const (
	// MaxPasswordBytes is the longest password, in bytes of UTF-8. It is checked before
	// anything is hashed, so a long value costs the server no more than a short one.
	MaxPasswordBytes = 128

	// hashSaltBytes and hashTagBytes are the sizes of the argon2id salt and tag.
	hashSaltBytes = 16
	hashTagBytes  = 32
)

// HashParams are the three argon2id cost parameters (RFC 9106): the memory in KiB, the number
// of passes and the number of lanes. A hash carries its own in its PHC string and in the
// users columns beside it, so a hash made under older parameters still verifies and is found
// stale (Stale).
type HashParams struct {
	MemoryKiB   int
	Iterations  int
	Parallelism int
}

// CurrentHashParams are the parameters a new hash is made with (DESIGN §5.6.2): 19456 KiB
// (19 MiB), 2 passes, 1 lane, the lowest of the argon2id settings OWASP lists as equivalent. A
// later release may raise them, and a stale hash is then replaced after a good sign-in.
var CurrentHashParams = HashParams{MemoryKiB: 19456, Iterations: 2, Parallelism: 1}

// The bounds a stored hash's parameters must meet to be verified. The hash comes from the
// database, which only the server writes, so these are a guard against a damaged row making
// the server allocate without limit, and not a defence against a hostile writer.
const (
	minHashMemoryKiB  = 8
	maxHashMemoryKiB  = 1 << 20 // 1 GiB
	maxHashIterations = 64
	maxHashLanes      = 255
)

// ErrBadHash is what ParseHash and VerifyPassword return for a string that is not an
// argon2id PHC hash of this package's form, or whose parameters are out of bounds. It
// carries no part of the string.
var ErrBadHash = errors.New("auth: the stored password hash is not a usable argon2id hash")

// valid reports whether p is within the bounds a hash is made or verified at.
func (p HashParams) valid() bool {
	return p.MemoryKiB >= minHashMemoryKiB && p.MemoryKiB <= maxHashMemoryKiB &&
		p.Iterations >= 1 && p.Iterations <= maxHashIterations &&
		p.Parallelism >= 1 && p.Parallelism <= maxHashLanes &&
		p.MemoryKiB >= 8*p.Parallelism // argon2 needs at least 8 KiB for each lane
}

// Stale reports whether a hash made with stored parameters should be made again under the
// current ones: the two differ (DESIGN §5.6.2, the re-hash rule). A release only raises the
// parameters, so a stale hash is never the costlier one.
func Stale(stored, current HashParams) bool {
	return stored != current
}

// HashPassword returns the argon2id hash of password under p as a PHC string,
// $argon2id$v=19$m=...,t=...,p=...$salt$tag, with a 16-byte random salt and a 32-byte tag
// (unpadded standard base64, as the PHC format has it). The password is hashed exactly as
// given: no trimming and no normalisation. It returns an error when p is out of bounds or
// the system's entropy cannot be read. It touches no file or store, and it is CPU and memory
// bound: the caller takes a hash slot first (DESIGN §5.6.2), so a few hashes run at once.
func HashPassword(password string, p HashParams) (string, error) {
	if !p.valid() {
		return "", fmt.Errorf("auth: hash parameters m=%d,t=%d,p=%d are out of bounds", p.MemoryKiB, p.Iterations, p.Parallelism)
	}
	salt := make([]byte, hashSaltBytes)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return "", fmt.Errorf("auth: read entropy for a password salt: %w", err)
	}
	tag := argon2.IDKey([]byte(password), salt, uint32(p.Iterations), uint32(p.MemoryKiB), uint8(p.Parallelism), hashTagBytes)
	return encodeHash(p, salt, tag), nil
}

// encodeHash writes the PHC string for p, salt and tag.
func encodeHash(p HashParams, salt, tag []byte) string {
	b64 := base64.RawStdEncoding
	return "$argon2id$v=19$m=" + strconv.Itoa(p.MemoryKiB) + ",t=" + strconv.Itoa(p.Iterations) +
		",p=" + strconv.Itoa(p.Parallelism) + "$" + b64.EncodeToString(salt) + "$" + b64.EncodeToString(tag)
}

// ParsedHash is a PHC string taken apart.
type ParsedHash struct {
	Params HashParams
	Salt   []byte
	Tag    []byte
}

// ParseHash reads a PHC string of the form HashPassword makes. It accepts argon2id version
// 19 only, with the parameters in the order m, t, p and inside the bounds, an unpadded
// standard base64 salt of 8 to 64 bytes and a tag of 16 to 64 bytes. Anything else is
// ErrBadHash, with no part of the string in the error.
func ParseHash(phc string) (ParsedHash, error) {
	parts := strings.Split(phc, "$")
	// A PHC string starts with "$", so the first part is empty: "", id, version, params, salt, tag.
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" || parts[2] != "v=19" {
		return ParsedHash{}, ErrBadHash
	}
	var p HashParams
	fields := strings.Split(parts[3], ",")
	if len(fields) != 3 {
		return ParsedHash{}, ErrBadHash
	}
	for i, dst := range []*int{&p.MemoryKiB, &p.Iterations, &p.Parallelism} {
		key := [...]string{"m=", "t=", "p="}[i]
		val, ok := strings.CutPrefix(fields[i], key)
		if !ok {
			return ParsedHash{}, ErrBadHash
		}
		n, err := strconv.Atoi(val)
		if err != nil || strconv.Itoa(n) != val {
			return ParsedHash{}, ErrBadHash
		}
		*dst = n
	}
	if !p.valid() {
		return ParsedHash{}, ErrBadHash
	}
	salt, err := base64.RawStdEncoding.Strict().DecodeString(parts[4])
	if err != nil || len(salt) < 8 || len(salt) > 64 {
		return ParsedHash{}, ErrBadHash
	}
	tag, err := base64.RawStdEncoding.Strict().DecodeString(parts[5])
	if err != nil || len(tag) < 16 || len(tag) > 64 {
		return ParsedHash{}, ErrBadHash
	}
	return ParsedHash{Params: p, Salt: salt, Tag: tag}, nil
}

// VerifyPassword reports whether password is the one phc was made from. It hashes the
// password under the parameters and salt the string carries and compares the tags in
// constant time, so the answer's timing does not tell how many bytes matched. It returns the
// string's parameters too, so a caller can tell a stale hash (Stale). A string that cannot
// be parsed is ErrBadHash and its parameters are zero. The cost is that of the stored
// parameters, as for HashPassword: the caller holds a hash slot.
func VerifyPassword(password, phc string) (bool, HashParams, error) {
	h, err := ParseHash(phc)
	if err != nil {
		return false, HashParams{}, err
	}
	tag := argon2.IDKey([]byte(password), h.Salt, uint32(h.Params.Iterations), uint32(h.Params.MemoryKiB),
		uint8(h.Params.Parallelism), uint32(len(h.Tag)))
	return subtle.ConstantTimeCompare(tag, h.Tag) == 1, h.Params, nil
}

// NewDummyHash returns a hash of a random password under p. Nobody knows the password, so
// a verification against it never passes: it is what an unknown, disabled, locked or held
// account is verified against, so every sign-in costs one verification (DESIGN §5.6.2). The
// server makes it once, at start.
func NewDummyHash(p HashParams) (string, error) {
	pw := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, pw); err != nil {
		return "", fmt.Errorf("auth: read entropy for the dummy hash: %w", err)
	}
	return HashPassword(base64.RawStdEncoding.EncodeToString(pw), p)
}
