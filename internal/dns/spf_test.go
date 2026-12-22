package dns

import (
	"context"
	"net"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSPFIPMatches(t *testing.T) {
	tests := []struct {
		name      string
		cidr      string
		serverIPs []string
		want      bool
	}{
		{
			name:      "exact IPv4 match",
			cidr:      "203.0.113.10",
			serverIPs: []string{"203.0.113.10"},
			want:      true,
		},
		{
			name:      "exact IPv4 mismatch",
			cidr:      "203.0.113.10",
			serverIPs: []string{"203.0.113.11"},
			want:      false,
		},
		{
			name:      "IPv4 CIDR match",
			cidr:      "203.0.113.0/24",
			serverIPs: []string{"198.51.100.1", "203.0.113.42"},
			want:      true,
		},
		{
			name:      "IPv4 CIDR mismatch",
			cidr:      "203.0.113.0/24",
			serverIPs: []string{"198.51.100.42"},
			want:      false,
		},
		{
			name:      "exact IPv6 match",
			cidr:      "2001:db8::1",
			serverIPs: []string{"2001:0db8::1"},
			want:      true,
		},
		{
			name:      "IPv6 CIDR match",
			cidr:      "2001:db8::/32",
			serverIPs: []string{"2001:db8:abcd::42"},
			want:      true,
		},
		{
			name:      "empty cidr",
			cidr:      "",
			serverIPs: []string{"203.0.113.10"},
			want:      false,
		},
		{
			name:      "invalid cidr",
			cidr:      "not-a-cidr/99",
			serverIPs: []string{"203.0.113.10"},
			want:      false,
		},
		{
			name:      "invalid single IP",
			cidr:      "not-an-ip",
			serverIPs: []string{"203.0.113.10"},
			want:      false,
		},
		{
			name:      "skips invalid server IP",
			cidr:      "203.0.113.0/24",
			serverIPs: []string{"garbage", "203.0.113.7"},
			want:      true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, spfIPMatches(tc.cidr, tc.serverIPs))
		})
	}
}

func TestSPFAuthorizes(t *testing.T) {
	ctx := context.Background()
	resolver := net.DefaultResolver

	tests := []struct {
		name      string
		record    string
		serverIPs []string
		depth     int
		want      bool
	}{
		{
			name:      "authorizes via ip4 single address",
			record:    "v=spf1 ip4:203.0.113.10 ~all",
			serverIPs: []string{"203.0.113.10"},
			want:      true,
		},
		{
			name:      "authorizes via ip4 CIDR",
			record:    "v=spf1 ip4:203.0.113.0/24 -all",
			serverIPs: []string{"203.0.113.99"},
			want:      true,
		},
		{
			name:      "authorizes via ip6 single address with qualifier",
			record:    "v=spf1 +ip6:2001:db8::1 ~all",
			serverIPs: []string{"2001:db8::1"},
			want:      true,
		},
		{
			name:      "authorizes via ip6 CIDR",
			record:    "v=spf1 ip6:2001:db8::/32 ~all",
			serverIPs: []string{"2001:db8:1::2"},
			want:      true,
		},
		{
			name:      "does not authorize unmatched IP",
			record:    "v=spf1 ip4:198.51.100.0/24 ip6:2001:db8:1::/48 ~all",
			serverIPs: []string{"203.0.113.10", "2001:db8:2::1"},
			want:      false,
		},
		{
			name:      "stops recursion past max depth",
			record:    "v=spf1 ip4:203.0.113.10 ~all",
			serverIPs: []string{"203.0.113.10"},
			depth:     4,
			want:      false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := SPFAuthorizes(ctx, resolver, "example.com", tc.record, tc.serverIPs, tc.depth)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestTruncateDKIM(t *testing.T) {
	short := "v=DKIM1; k=rsa; p=ABC123"
	assert.Equal(t, short, truncateDKIM(short))

	exact80 := strings.Repeat("a", 80)
	assert.Equal(t, exact80, truncateDKIM(exact80))

	long := strings.Repeat("b", 81)
	assert.Equal(t, strings.Repeat("b", 80)+"...", truncateDKIM(long))
}
