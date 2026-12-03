package config

import (
	"fmt"
	"net/netip"
	"strings"
)

// DefaultTrustedProxies are the peer networks whose X-Real-IP header the
// auth rate limiter believes when TRUSTED_PROXIES is unset: loopback (a
// reverse proxy on the same host) and the private ranges a Docker network
// uses (the compose stack's nginx). A public peer is never trusted, so a
// client reaching an API bound to 0.0.0.0 directly cannot pick its own
// rate-limit bucket.
var DefaultTrustedProxies = []string{
	"127.0.0.0/8",
	"::1/128",
	"10.0.0.0/8",
	"172.16.0.0/12",
	"192.168.0.0/16",
	"fc00::/7",
}

// parseTrustedProxies parses TRUSTED_PROXIES: a comma-separated list of CIDR
// prefixes or bare IPs. An empty value means DefaultTrustedProxies; "none"
// trusts no proxy, so every request is keyed by its TCP peer.
func parseTrustedProxies(v string) ([]netip.Prefix, error) {
	v = strings.TrimSpace(v)
	if strings.EqualFold(v, "none") {
		return []netip.Prefix{}, nil
	}
	entries := DefaultTrustedProxies
	if v != "" {
		entries = strings.Split(v, ",")
	}

	prefixes := make([]netip.Prefix, 0, len(entries))
	for _, e := range entries {
		e = strings.TrimSpace(e)
		if e == "" {
			continue
		}
		if strings.Contains(e, "/") {
			p, err := netip.ParsePrefix(e)
			if err != nil {
				return nil, fmt.Errorf("TRUSTED_PROXIES: invalid CIDR %q: %w", e, err)
			}
			prefixes = append(prefixes, p.Masked())
			continue
		}
		a, err := netip.ParseAddr(e)
		if err != nil {
			return nil, fmt.Errorf("TRUSTED_PROXIES: invalid IP %q: %w", e, err)
		}
		a = a.Unmap()
		prefixes = append(prefixes, netip.PrefixFrom(a, a.BitLen()))
	}
	return prefixes, nil
}
