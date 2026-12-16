package middleware

import (
	"net/http"
	"net/netip"

	"golang.org/x/time/rate"
)

// FailureLimiter is RateLimit's per-address bucket for a caller that spends a
// token only when it reports a failure. A git client's first request carries
// no credentials by design, so the git routes count a request only once a
// credential it presented has been refused; Blocked says when an address has
// spent its burst.
type FailureLimiter struct {
	buckets        *ipBuckets
	trustedProxies []netip.Prefix
}

// NewFailureLimiter returns a limiter that refills at rps tokens per second up
// to burst, keyed by clientIP given trustedProxies.
func NewFailureLimiter(rps rate.Limit, burst int, trustedProxies []netip.Prefix) *FailureLimiter {
	return &FailureLimiter{buckets: newIPBuckets(rps, burst), trustedProxies: trustedProxies}
}

// Blocked reports whether r's address has no token left. It spends nothing.
func (l *FailureLimiter) Blocked(r *http.Request) bool {
	return l.buckets.get(clientIP(r, l.trustedProxies)).Tokens() < 1
}

// Fail spends one of r's address's tokens.
func (l *FailureLimiter) Fail(r *http.Request) {
	l.buckets.get(clientIP(r, l.trustedProxies)).Allow()
}
