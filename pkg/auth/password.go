package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"runtime"
	"strings"
	"sync"

	"golang.org/x/crypto/argon2"
)

// MaxPasswordBytes caps password length to bound Argon2id CPU work on hostile inputs.
const MaxPasswordBytes = 1024

type Argon2Params struct {
	Memory      uint32
	Iterations  uint32
	Parallelism uint8
	SaltLength  uint32
	KeyLength   uint32
}

var DefaultParams = &Argon2Params{
	Memory:      128 * 1024, // 128 MiB
	Iterations:  3,
	Parallelism: 2,
	SaltLength:  16,
	KeyLength:   32,
}

// argon2Sem bounds concurrent Argon2id derivations to prevent memory exhaustion
// (at 128 MiB per derivation, capping concurrency at <=4 bounds peak RAM to <=512 MiB).
var argon2Sem = make(chan struct{}, func() int {
	n := runtime.NumCPU()
	if n < 2 {
		return 2
	}
	if n > 4 {
		return 4
	}
	return n
}())

var (
	dummyHashOnce sync.Once
	dummyHash     string
)

// DummyComparePassword runs a full Argon2id derivation against a precomputed
// dummy hash so unknown/inactive username paths take comparable time to real users.
func DummyComparePassword() {
	dummyHashOnce.Do(func() {
		h, err := HashPassword("mailaroo-dummy-timing-equalizer")
		if err == nil {
			dummyHash = h
		}
	})
	if dummyHash != "" {
		_, _ = ComparePassword("wrong-password", dummyHash)
	}
}

// HashPassword generates an Argon2id hash in PHC format
func HashPassword(password string) (string, error) {
	if len(password) > MaxPasswordBytes {
		return "", fmt.Errorf("password exceeds maximum length")
	}
	params := DefaultParams

	salt := make([]byte, params.SaltLength)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}

	argon2Sem <- struct{}{}
	hash := argon2.IDKey([]byte(password), salt, params.Iterations, params.Memory, params.Parallelism, params.KeyLength)
	<-argon2Sem

	b64Salt := base64.RawStdEncoding.EncodeToString(salt)
	b64Hash := base64.RawStdEncoding.EncodeToString(hash)

	encodedHash := fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, params.Memory, params.Iterations, params.Parallelism, b64Salt, b64Hash)

	return encodedHash, nil
}

// ComparePassword compares a password with an Argon2id hash
func ComparePassword(password, encodedHash string) (bool, error) {
	if len(password) > MaxPasswordBytes {
		return false, nil
	}
	parts := strings.Split(encodedHash, "$")
	if len(parts) != 6 {
		return false, fmt.Errorf("invalid hash format")
	}

	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil {
		return false, err
	}
	if version != argon2.Version {
		return false, fmt.Errorf("incompatible argon2 version")
	}

	params := &Argon2Params{}
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &params.Memory, &params.Iterations, &params.Parallelism); err != nil {
		return false, err
	}

	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false, err
	}

	decodedHash, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return false, err
	}
	params.KeyLength = uint32(len(decodedHash))

	argon2Sem <- struct{}{}
	comparisonHash := argon2.IDKey([]byte(password), salt, params.Iterations, params.Memory, params.Parallelism, params.KeyLength)
	<-argon2Sem

	return subtle.ConstantTimeCompare(decodedHash, comparisonHash) == 1, nil
}
