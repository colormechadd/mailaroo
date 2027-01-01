package netutil

import (
	"context"
	"errors"
	"net"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIsPrivateOrReservedIP(t *testing.T) {
	tests := []struct {
		ip      string
		blocked bool
	}{
		{"127.0.0.1", true},
		{"10.0.0.1", true},
		{"172.16.0.1", true},
		{"192.168.1.1", true},
		{"169.254.169.254", true},
		{"100.64.0.1", true},
		{"0.0.0.0", true},
		{"192.0.0.1", true},
		{"198.18.0.1", true},
		{"240.0.0.1", true},
		{"255.255.255.255", true},
		{"::1", true},
		{"fc00::1", true},
		{"fe80::1", true},
		{"fec0::1", true},
		{"64:ff9b::192.0.2.1", true},
		{"64:ff9b:1::1", true},
		{"100::1", true},
		{"2001::1", true},
		{"2002::1", true},
		{"::ffff:127.0.0.1", true},
		{"::ffff:169.254.169.254", true},
		{"93.184.216.34", false},
		{"2606:2800:220:1:248:1893:25c8:1946", false},
	}

	for _, tc := range tests {
		ip := net.ParseIP(tc.ip)
		require.NotNil(t, ip, "parse %s", tc.ip)
		assert.Equal(t, tc.blocked, IsPrivateOrReservedIP(ip), "ip=%s", tc.ip)
	}
	assert.True(t, IsPrivateOrReservedIP(nil))
}

func TestSafeDialContextDualStackFallbackAndMixedRejection(t *testing.T) {
	t.Run("falls back to second validated IP when first IP fails", func(t *testing.T) {
		c1, c2 := net.Pipe()
		defer c1.Close()
		defer c2.Close()

		var dialed []string
		conn, err := safeDialContext(
			context.Background(),
			"tcp",
			"dualstack.example:25",
			func(_ context.Context, _ string) ([]string, error) {
				return []string{"2606:2800:220:1:248:1893:25c8:1946", "93.184.216.34"}, nil
			},
			func(_ context.Context, _, addr string) (net.Conn, error) {
				dialed = append(dialed, addr)
				if addr == "[2606:2800:220:1:248:1893:25c8:1946]:25" {
					return nil, errors.New("network is unreachable")
				}
				return c1, nil
			},
		)
		require.NoError(t, err)
		require.NotNil(t, conn)
		assert.Equal(t, []string{
			"[2606:2800:220:1:248:1893:25c8:1946]:25",
			"93.184.216.34:25",
		}, dialed)
	})

	t.Run("rejects when any resolved IP is private without dialing", func(t *testing.T) {
		dialCalled := false
		_, err := safeDialContext(
			context.Background(),
			"tcp",
			"mixed.example:25",
			func(_ context.Context, _ string) ([]string, error) {
				return []string{"93.184.216.34", "127.0.0.1"}, nil
			},
			func(_ context.Context, _, _ string) (net.Conn, error) {
				dialCalled = true
				return nil, nil
			},
		)
		require.Error(t, err)
		assert.False(t, dialCalled)
	})
}
