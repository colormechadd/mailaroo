package config

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEnsureCSRFAuthKey_ExplicitKey(t *testing.T) {
	explicit := base64.StdEncoding.EncodeToString(make([]byte, 32))
	keyFile := filepath.Join(t.TempDir(), "nested", "csrf.key")

	cfg := &Config{}
	cfg.Web.CSRFAuthKey = explicit
	cfg.Web.CSRFAuthKeyFile = keyFile

	key, generated, path, err := cfg.EnsureCSRFAuthKey()
	require.NoError(t, err)
	assert.Len(t, key, 32)
	assert.False(t, generated)
	assert.Empty(t, path)

	_, statErr := os.Stat(keyFile)
	assert.ErrorIs(t, statErr, os.ErrNotExist, "explicit key should not create key file")
}

func TestEnsureCSRFAuthKey_InvalidExplicitKeyErrors(t *testing.T) {
	cfg := &Config{}
	cfg.Web.CSRFAuthKey = "not-valid-base64!!!"
	cfg.Web.CSRFAuthKeyFile = filepath.Join(t.TempDir(), "csrf.key")

	_, _, _, err := cfg.EnsureCSRFAuthKey()
	require.Error(t, err)
}

func TestEnsureCSRFAuthKey_GenerateAndReload(t *testing.T) {
	keyFile := filepath.Join(t.TempDir(), "data", "csrf.key")

	cfg1 := &Config{}
	cfg1.Web.CSRFAuthKeyFile = keyFile

	key1, generated1, path1, err := cfg1.EnsureCSRFAuthKey()
	require.NoError(t, err)
	assert.Len(t, key1, 32)
	assert.True(t, generated1)
	assert.Equal(t, keyFile, path1)
	assert.NotEmpty(t, cfg1.Web.CSRFAuthKey)

	info, err := os.Stat(keyFile)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	// Second call on a fresh Config should reload the identical persisted key.
	cfg2 := &Config{}
	cfg2.Web.CSRFAuthKeyFile = keyFile

	key2, generated2, path2, err := cfg2.EnsureCSRFAuthKey()
	require.NoError(t, err)
	assert.Equal(t, key1, key2)
	assert.False(t, generated2)
	assert.Equal(t, keyFile, path2)
	assert.Equal(t, cfg1.Web.CSRFAuthKey, cfg2.Web.CSRFAuthKey)

	// CSRFAuthKeyBytes() should also now succeed on cfg2.
	keyBytes, err := cfg2.CSRFAuthKeyBytes()
	require.NoError(t, err)
	assert.Equal(t, key1, keyBytes)
}

func TestEnsureCSRFAuthKey_CorruptFileErrors(t *testing.T) {
	keyFile := filepath.Join(t.TempDir(), "csrf.key")
	require.NoError(t, os.WriteFile(keyFile, []byte("too-short\n"), 0o600))

	cfg := &Config{}
	cfg.Web.CSRFAuthKeyFile = keyFile

	_, _, _, err := cfg.EnsureCSRFAuthKey()
	require.Error(t, err)
}
