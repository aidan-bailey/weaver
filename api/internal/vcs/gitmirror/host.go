package gitmirror

import (
	"context"
	"fmt"
	"net"
	"net/url"
)

// checkHost refuses a URL whose host is, or resolves to, a loopback,
// link-local or unspecified address (link-local covers cloud metadata
// endpoints such as 169.254.169.254), and any scheme but http and https. For
// a host name it returns the "host:port:ip" pin for http.curloptResolve, so
// git connects to the address that was checked and DNS cannot change it in
// between; for an IP literal the pin is empty.
func checkHost(ctx context.Context, rawURL string, resolve Resolver) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", fmt.Errorf("%w: unparsable URL", ErrHostBlocked)
	}
	port := u.Port()
	switch u.Scheme {
	case "https":
		if port == "" {
			port = "443"
		}
	case "http":
		if port == "" {
			port = "80"
		}
	default:
		return "", fmt.Errorf("%w: scheme %q", ErrHostBlocked, u.Scheme)
	}
	host := u.Hostname()
	if host == "" {
		return "", fmt.Errorf("%w: no host", ErrHostBlocked)
	}
	if ip := net.ParseIP(host); ip != nil {
		if blockedIP(ip) {
			return "", fmt.Errorf("%w: %s", ErrHostBlocked, host)
		}
		return "", nil
	}
	ips, err := resolve(ctx, host)
	if err != nil {
		return "", fmt.Errorf("resolving %s: %w", host, err)
	}
	if len(ips) == 0 {
		return "", fmt.Errorf("resolving %s: no addresses", host)
	}
	for _, ip := range ips {
		if blockedIP(ip) {
			return "", fmt.Errorf("%w: %s resolves to %s", ErrHostBlocked, host, ip)
		}
	}
	addr := ips[0].String()
	if ips[0].To4() == nil {
		addr = "[" + addr + "]"
	}
	return host + ":" + port + ":" + addr, nil
}

func blockedIP(ip net.IP) bool {
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	return ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsUnspecified()
}

func defaultResolver(ctx context.Context, host string) ([]net.IP, error) {
	return net.DefaultResolver.LookupIP(ctx, "ip", host)
}
