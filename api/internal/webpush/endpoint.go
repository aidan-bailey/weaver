// Package webpush sends standard Web Push notifications. It is the one package
// that posts to the push services, and the guard against the server posting to
// an address a user chose: a subscription's endpoint is a URL the browser
// handed over, so every send checks it against a list of known push services
// first.
package webpush

import (
	"errors"
	"net"
	"net/url"
	"strings"
)

// DefaultHosts are the push services the browsers and platforms Weaver
// supports use: Apple (Safari and installed web apps), Google (Chrome and
// Android), Mozilla (Firefox) and Microsoft (Edge). An entry with a leading dot
// matches that domain's subdomains but not the domain itself.
var DefaultHosts = []string{"push.apple.com", ".push.apple.com", "fcm.googleapis.com",
	"updates.push.services.mozilla.com", "notify.windows.com", ".notify.windows.com"}

// ErrEndpointNotAllowed is returned for a subscription whose endpoint is not an
// https URL on one of the allowed hosts.
var ErrEndpointNotAllowed = errors.New("push endpoint not allowed")

// EndpointAllowed: an https URL with no user info whose host is in hosts. An
// entry with a leading dot matches subdomains; an entry with a port
// ("127.0.0.1:41234") matches that host and port only; any other entry
// matches only the default port.
func EndpointAllowed(endpoint string, hosts []string) bool {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.User != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "" || strings.HasSuffix(host, ".") {
		return false
	}
	port := u.Port()
	for _, entry := range hosts {
		if hostMatches(host, port, strings.ToLower(entry)) {
			return true
		}
	}
	return false
}

// hostMatches reports whether host and port (both of the endpoint, host
// lower-cased, port possibly empty) fall under one allowed-hosts entry.
func hostMatches(host, port, entry string) bool {
	entryHost, entryPort := entry, ""
	if h, p, err := net.SplitHostPort(entry); err == nil {
		entryHost, entryPort = h, p
	}
	if entryPort == "" {
		// No port in the entry: the endpoint must be on the default one.
		if port != "" && port != "443" {
			return false
		}
	} else if port != entryPort {
		return false
	}
	if strings.HasPrefix(entryHost, ".") {
		// A subdomain entry. The label before the suffix must be there and
		// must not itself start a new, empty label.
		label, ok := strings.CutSuffix(host, entryHost)
		return ok && len(entryHost) > 1 && label != "" && !strings.HasPrefix(label, ".")
	}
	return entryHost != "" && host == entryHost
}
