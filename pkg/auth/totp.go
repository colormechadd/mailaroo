package auth

import (
	"crypto/rand"
	"fmt"
	"strings"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"
	"golang.org/x/crypto/bcrypt"
)

const backupCodeCount = 10

func GenerateTOTPKey(username, issuer string) (*otp.Key, error) {
	return totp.Generate(totp.GenerateOpts{
		Issuer:      issuer,
		AccountName: username,
	})
}

func ValidateTOTPCode(code, secret string) bool {
	_, ok := ValidateTOTPCodeStep(code, secret)
	return ok
}

// ValidateTOTPCodeStep validates a 6-digit TOTP code across a +/-1 30-second
// skew window and returns the matched 30-second time step so callers can
// enforce replay protection.
func ValidateTOTPCodeStep(code, secret string) (int64, bool) {
	return ValidateTOTPCodeStepAt(code, secret, time.Now())
}

// ValidateTOTPCodeStepAt validates a TOTP code relative to now.
func ValidateTOTPCodeStepAt(code, secret string, now time.Time) (int64, bool) {
	code = strings.TrimSpace(code)
	const period = 30
	baseStep := now.Unix() / period
	for _, offset := range []int64{-1, 0, 1} {
		step := baseStep + offset
		t := time.Unix(step*period, 0)
		ok, err := totp.ValidateCustom(code, secret, t, totp.ValidateOpts{
			Period:    period,
			Skew:      0,
			Digits:    otp.DigitsSix,
			Algorithm: otp.AlgorithmSHA1,
		})
		if err == nil && ok {
			return step, true
		}
	}
	return 0, false
}

// GenerateBackupCodes returns plain (shown once) and hashed (stored) backup codes.
func GenerateBackupCodes() (plain []string, hashed []string, err error) {
	plain = make([]string, backupCodeCount)
	hashed = make([]string, backupCodeCount)
	for i := 0; i < backupCodeCount; i++ {
		b := make([]byte, 4)
		if _, err = rand.Read(b); err != nil {
			return nil, nil, err
		}
		plain[i] = fmt.Sprintf("%04X-%04X", uint16(b[0])<<8|uint16(b[1]), uint16(b[2])<<8|uint16(b[3]))
		hash, hashErr := bcrypt.GenerateFromPassword([]byte(normalizeBackupCode(plain[i])), 10)
		if hashErr != nil {
			return nil, nil, hashErr
		}
		hashed[i] = string(hash)
	}
	return plain, hashed, nil
}

// VerifyBackupCode checks input against hashed codes and returns the matching index, or -1 if none.
func VerifyBackupCode(input string, hashes []string) int {
	normalized := []byte(normalizeBackupCode(input))
	for i, hash := range hashes {
		if bcrypt.CompareHashAndPassword([]byte(hash), normalized) == nil {
			return i
		}
	}
	return -1
}

// VerifyBackupCodeHash checks input against hashed codes and returns the matching hash, or "".
func VerifyBackupCodeHash(input string, hashes []string) string {
	idx := VerifyBackupCode(input, hashes)
	if idx < 0 {
		return ""
	}
	return hashes[idx]
}

func normalizeBackupCode(code string) string {
	return strings.ToUpper(strings.ReplaceAll(code, "-", ""))
}
