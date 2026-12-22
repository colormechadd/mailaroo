package pipeline

import (
	"context"
	"log/slog"
	"net"
	"testing"

	"github.com/colormechadd/mailaroo/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateRBL(t *testing.T) {
	ctx := context.Background()
	cfg := &config.Config{}
	cfg.Spam.RBLServers = []string{"zen.spamhaus.org"}
	p := &Pipeline{logger: slog.With("service", "pipeline"), cfg: cfg}

	t.Run("skipped if no ip", func(t *testing.T) {
		ictx := &IngestionContext{RemoteIP: nil}
		status, _, err := ValidateRBL(ctx, p, ictx)
		require.NoError(t, err)
		assert.Equal(t, StatusSkipped, status)
	})

	nonPublicIPs := []struct {
		name string
		ip   string
	}{
		{"IPv4 loopback", "127.0.0.1"},
		{"IPv6 loopback", "::1"},
		{"RFC1918 10/8", "10.0.0.5"},
		{"RFC1918 172.16/12", "172.16.10.1"},
		{"RFC1918 192.168/16", "192.168.1.42"},
		{"IPv6 ULA", "fc00::1"},
		{"IPv4 link-local", "169.254.1.1"},
		{"IPv6 link-local", "fe80::1"},
	}

	for _, tc := range nonPublicIPs {
		t.Run("skipped for "+tc.name, func(t *testing.T) {
			ictx := &IngestionContext{RemoteIP: net.ParseIP(tc.ip)}
			status, _, err := ValidateRBL(ctx, p, ictx)
			require.NoError(t, err)
			assert.Equal(t, StatusSkipped, status)
		})
	}
}

func TestIsRBLListed(t *testing.T) {
	assert.True(t, isRBLListed([]net.IP{net.ParseIP("127.0.0.2")}))
	assert.True(t, isRBLListed([]net.IP{net.ParseIP("127.0.0.11")}))
	assert.False(t, isRBLListed([]net.IP{net.ParseIP("127.0.0.1")}))
	assert.False(t, isRBLListed([]net.IP{net.ParseIP("127.0.0.12")}))
	assert.False(t, isRBLListed([]net.IP{net.ParseIP("127.255.255.254")}))
	assert.False(t, isRBLListed([]net.IP{net.ParseIP("::1")}))
	assert.False(t, isRBLListed(nil))
}

func TestHasRBLErrorCode(t *testing.T) {
	assert.True(t, hasRBLErrorCode([]net.IP{net.ParseIP("127.255.255.252")}))
	assert.True(t, hasRBLErrorCode([]net.IP{net.ParseIP("127.255.255.254")}))
	assert.True(t, hasRBLErrorCode([]net.IP{net.ParseIP("127.255.255.255")}))
	assert.False(t, hasRBLErrorCode([]net.IP{net.ParseIP("127.0.0.2")}))
	assert.False(t, hasRBLErrorCode([]net.IP{net.ParseIP("127.0.0.1")}))
	assert.False(t, hasRBLErrorCode([]net.IP{net.ParseIP("::1")}))
	assert.False(t, hasRBLErrorCode(nil))
}
