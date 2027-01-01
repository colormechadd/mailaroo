package netutil

import (
	"context"
	"fmt"
	"net"
	"time"
)

var privateAndReservedIPNets = func() []*net.IPNet {
	var nets []*net.IPNet
	for _, cidr := range []string{
		"0.0.0.0/8",         // "This" network (RFC 1122)
		"10.0.0.0/8",        // RFC 1918 private
		"100.64.0.0/10",     // CGNAT (RFC 6598)
		"127.0.0.0/8",       // Loopback
		"169.254.0.0/16",    // Link-local / cloud metadata
		"172.16.0.0/12",     // RFC 1918 private
		"192.0.0.0/24",      // IETF protocol assignments
		"192.168.0.0/16",    // RFC 1918 private
		"198.18.0.0/15",     // Benchmarking (RFC 2544)
		"240.0.0.0/4",       // Reserved for future use
		"255.255.255.255/32", // Limited broadcast
		"::1/128",           // IPv6 loopback
		"64:ff9b::/96",      // NAT64 well-known prefix (RFC 6052)
		"64:ff9b:1::/48",    // NAT64 local-use prefix (RFC 8215)
		"100::/64",          // IPv6 discard-only (RFC 6666)
		"2001::/32",         // Teredo tunneling
		"2002::/16",         // 6to4 tunneling
		"fc00::/7",          // Unique local IPv6 (ULA)
		"fe80::/10",         // IPv6 link-local
		"fec0::/10",         // Deprecated IPv6 site-local
	} {
		_, ipNet, err := net.ParseCIDR(cidr)
		if err != nil {
			panic("invalid CIDR " + cidr + ": " + err.Error())
		}
		nets = append(nets, ipNet)
	}
	return nets
}()

// IsPrivateOrReservedIP returns true if ip is nil, loopback, private,
// link-local, unspecified, multicast, CGNAT, NAT64, or otherwise non-public.
func IsPrivateOrReservedIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if ip4 := ip.To4(); ip4 != nil {
		ip = ip4
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
		return true
	}
	for _, ipNet := range privateAndReservedIPNets {
		if ipNet.Contains(ip) {
			return true
		}
	}
	return false
}

// SafeDialContext resolves the target hostname via DNS and rejects connections
// if any resolved IP is private, loopback, link-local, or reserved. It then
// attempts dialing each validated IP in order (preserving dual-stack fallback
// when e.g. IPv6 is unreachable on an IPv4-only host) without re-resolving DNS.
func SafeDialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	return safeDialContext(ctx, network, addr, net.DefaultResolver.LookupHost, (&net.Dialer{Timeout: 30 * time.Second}).DialContext)
}

func safeDialContext(
	ctx context.Context,
	network, addr string,
	lookupHost func(context.Context, string) ([]string, error),
	dial func(context.Context, string, string) (net.Conn, error),
) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	addrs, err := lookupHost(ctx, host)
	if err != nil {
		return nil, err
	}
	if len(addrs) == 0 {
		return nil, fmt.Errorf("ssrf: no addresses resolved for %q", host)
	}
	for _, a := range addrs {
		ip := net.ParseIP(a)
		if ip == nil || IsPrivateOrReservedIP(ip) {
			return nil, fmt.Errorf("ssrf: address %s is not allowed", a)
		}
	}

	var lastErr error
	for _, a := range addrs {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		conn, dialErr := dial(ctx, network, net.JoinHostPort(a, port))
		if dialErr == nil {
			return conn, nil
		}
		lastErr = dialErr
	}
	return nil, lastErr
}
