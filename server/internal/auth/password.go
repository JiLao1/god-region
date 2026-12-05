// Package auth implements credential handling, session issuance and the
// authorization rules of the shared space.
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

// Password policy. The contract asks for at least 10 characters; length is
// the property that actually resists guessing at this scale, so no character
// class rules are imposed (they push users toward predictable substitutions).
const MinPasswordLength = 10

// MaxPasswordLength bounds the work a hostile client can demand. Argon2 hashes
// the whole input, so an unbounded password is a cheap denial-of-service.
const MaxPasswordLength = 256

var (
	ErrPasswordTooShort = errors.New("密码至少需要 10 位")
	ErrPasswordTooLong  = fmt.Errorf("密码不得超过 %d 位", MaxPasswordLength)
)

// argonParams records the cost of a stored hash. Parameters live with each
// hash so raising them later does not invalidate existing passwords: old
// hashes keep verifying under their own parameters and are upgraded on the
// next successful login.
type argonParams struct {
	MemoryKiB   uint32
	Iterations  uint32
	Parallelism uint8
	SaltLength  uint32
	KeyLength   uint32
}

// DefaultArgonParams is tuned for a small host. The deployment target has
// roughly 320 MiB available and runs other services, so memory is kept
// deliberately low and concurrent hashing is capped separately.
var DefaultArgonParams = argonParams{
	MemoryKiB:   19 * 1024, // 19 MiB
	Iterations:  2,
	Parallelism: 1,
	SaltLength:  16,
	KeyLength:   32,
}

// HashPassword validates the policy and returns an encoded hash suitable for
// storage. The encoding is the standard PHC string format.
func HashPassword(password string) (string, error) {
	if err := ValidatePassword(password); err != nil {
		return "", err
	}
	return hashWith(password, DefaultArgonParams)
}

// ValidatePassword enforces the length policy.
//
// Length is counted in runes so a Chinese passphrase is not unfairly
// penalised relative to its byte length.
func ValidatePassword(password string) error {
	n := len([]rune(password))
	if n < MinPasswordLength {
		return ErrPasswordTooShort
	}
	if n > MaxPasswordLength {
		return ErrPasswordTooLong
	}
	return nil
}

func hashWith(password string, p argonParams) (string, error) {
	salt := make([]byte, p.SaltLength)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate salt: %w", err)
	}
	key := argon2.IDKey([]byte(password), salt, p.Iterations, p.MemoryKiB, p.Parallelism, p.KeyLength)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, p.MemoryKiB, p.Iterations, p.Parallelism,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key),
	), nil
}

// VerifyPassword reports whether the password matches the encoded hash.
// A malformed hash is an error rather than a silent mismatch so corrupted
// data surfaces instead of locking every account out mysteriously.
func VerifyPassword(encoded, password string) (bool, error) {
	p, salt, want, err := decodeHash(encoded)
	if err != nil {
		return false, err
	}
	got := argon2.IDKey([]byte(password), salt, p.Iterations, p.MemoryKiB, p.Parallelism, p.KeyLength)
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// NeedsRehash reports whether a stored hash uses weaker parameters than the
// current defaults, so callers can upgrade it after a successful login.
func NeedsRehash(encoded string) bool {
	p, _, _, err := decodeHash(encoded)
	if err != nil {
		return true
	}
	return p.MemoryKiB < DefaultArgonParams.MemoryKiB ||
		p.Iterations < DefaultArgonParams.Iterations
}

func decodeHash(encoded string) (argonParams, []byte, []byte, error) {
	var p argonParams
	parts := strings.Split(encoded, "$")
	// Leading empty element from the initial separator, then 5 fields.
	if len(parts) != 6 || parts[0] != "" {
		return p, nil, nil, errors.New("密码哈希格式无效")
	}
	if parts[1] != "argon2id" {
		return p, nil, nil, fmt.Errorf("不支持的哈希算法: %s", parts[1])
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil {
		return p, nil, nil, errors.New("密码哈希版本无效")
	}
	if version != argon2.Version {
		return p, nil, nil, fmt.Errorf("不支持的 argon2 版本: %d", version)
	}
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d",
		&p.MemoryKiB, &p.Iterations, &p.Parallelism); err != nil {
		return p, nil, nil, errors.New("密码哈希参数无效")
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return p, nil, nil, errors.New("密码哈希盐值无效")
	}
	key, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return p, nil, nil, errors.New("密码哈希摘要无效")
	}
	p.SaltLength = uint32(len(salt))
	p.KeyLength = uint32(len(key))
	return p, salt, key, nil
}
