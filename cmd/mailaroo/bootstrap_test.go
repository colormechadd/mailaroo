package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBootstrapRejectsDomainsWithoutDKIMEncryptionKey(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "bootstrap.yaml")
	yamlContent := "domains:\n  - domain: example.com\n    selector: mailaroo\n"
	require.NoError(t, os.WriteFile(cfgPath, []byte(yamlContent), 0o600))

	err := bootstrapFromConfig(context.Background(), nil, cfgPath, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "MAILAROO_DKIM_ENCRYPTION_KEY")
}
