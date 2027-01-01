package auth

import (
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPasswordHashingAndMaxLength(t *testing.T) {
	hash, err := HashPassword("correct-horse-battery-staple")
	require.NoError(t, err)

	ok, err := ComparePassword("correct-horse-battery-staple", hash)
	require.NoError(t, err)
	assert.True(t, ok)

	ok, err = ComparePassword("wrong-password", hash)
	require.NoError(t, err)
	assert.False(t, ok)

	oversized := strings.Repeat("a", MaxPasswordBytes+1)
	_, err = HashPassword(oversized)
	assert.Error(t, err)

	ok, err = ComparePassword(oversized, hash)
	require.NoError(t, err)
	assert.False(t, ok)

	// DummyComparePassword must not panic
	DummyComparePassword()
}

func TestValidateTOTPCodeStepAtAndBackupHash(t *testing.T) {
	key, err := GenerateTOTPKey("alice", "Mailaroo")
	require.NoError(t, err)
	secret := key.Secret()

	now := time.Unix(1_700_000_010, 0)
	baseStep := now.Unix() / 30

	codeCur, err := totp.GenerateCode(secret, now)
	require.NoError(t, err)
	step, ok := ValidateTOTPCodeStepAt(codeCur, secret, now)
	assert.True(t, ok)
	assert.Equal(t, baseStep, step)

	codePrev, err := totp.GenerateCode(secret, now.Add(-30*time.Second))
	require.NoError(t, err)
	step, ok = ValidateTOTPCodeStepAt(codePrev, secret, now)
	assert.True(t, ok)
	assert.Equal(t, baseStep-1, step)

	codeOld, err := totp.GenerateCode(secret, now.Add(-90*time.Second))
	require.NoError(t, err)
	_, ok = ValidateTOTPCodeStepAt(codeOld, secret, now)
	assert.False(t, ok)

	plain, hashed, err := GenerateBackupCodes()
	require.NoError(t, err)
	require.Len(t, plain, backupCodeCount)
	require.Len(t, hashed, backupCodeCount)

	assert.Equal(t, hashed[2], VerifyBackupCodeHash(plain[2], hashed))
	assert.Empty(t, VerifyBackupCodeHash("0000-0000", hashed))
}
