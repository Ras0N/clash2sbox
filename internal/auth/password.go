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

// Argon2id parameters (memory is KiB as required by x/crypto/argon2).
// 16 MiB keeps interactive logins usable while limiting peak RAM under concurrency.
const (
	argonTime    = 2
	argonMemory  = 16 * 1024 // 16 MiB
	argonThreads = 1
	argonKeyLen  = 32
	argonSaltLen = 16

	// MemoryBudgetMiB is the soft cap used to size concurrent non-loopback work.
	MemoryBudgetMiB = 512
)

var (
	ErrInvalidHash        = errors.New("invalid argon2id hash")
	ErrMismatchedPassword = errors.New("password mismatch")
	ErrPasswordTooShort   = errors.New("password must be at least 6 characters")
)

// MemoryMiB is the Argon2id memory cost for newly created hashes.
func MemoryMiB() int {
	return int(argonMemory / 1024)
}

// MaxConcurrent returns how many Argon2id operations fit in MemoryBudgetMiB.
// With 16 MiB each and a 512 MiB budget: 512/16 = 32.
func MaxConcurrent() int {
	m := MemoryMiB()
	if m <= 0 {
		return 1
	}
	n := MemoryBudgetMiB / m
	if n < 1 {
		return 1
	}
	return n
}

// HashPassword returns an encoded Argon2id hash string.
func HashPassword(password string) (string, error) {
	if len(password) < 6 {
		return "", ErrPasswordTooShort
	}
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	hash := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	b64Salt := base64.RawStdEncoding.EncodeToString(salt)
	b64Hash := base64.RawStdEncoding.EncodeToString(hash)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonTime, argonThreads, b64Salt, b64Hash), nil
}

// VerifyPassword checks password against an encoded Argon2id hash.
func VerifyPassword(encoded, password string) error {
	_, _, err := verifyAndParams(encoded, password)
	return err
}

// NeedsRehash reports whether the stored hash uses outdated parameters.
func NeedsRehash(encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return true
	}
	var memory, timeCost uint32
	var threads uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &timeCost, &threads); err != nil {
		return true
	}
	return memory != argonMemory || timeCost != argonTime || threads != argonThreads
}

func verifyAndParams(encoded, password string) (memory uint32, timeCost uint32, err error) {
	parts := strings.Split(encoded, "$")
	// "", "argon2id", "v=19", "m=...,t=...,p=...", salt, hash
	if len(parts) != 6 || parts[1] != "argon2id" {
		return 0, 0, ErrInvalidHash
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil {
		return 0, 0, ErrInvalidHash
	}
	if version != argon2.Version {
		return 0, 0, ErrInvalidHash
	}
	var threads uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &timeCost, &threads); err != nil {
		return 0, 0, ErrInvalidHash
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return 0, 0, ErrInvalidHash
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return 0, 0, ErrInvalidHash
	}
	got := argon2.IDKey([]byte(password), salt, timeCost, memory, threads, uint32(len(want)))
	if subtle.ConstantTimeCompare(want, got) != 1 {
		return memory, timeCost, ErrMismatchedPassword
	}
	return memory, timeCost, nil
}
