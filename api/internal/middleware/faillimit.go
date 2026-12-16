package middleware

import (
	"net/http"
	"net/netip"
	"sync"

	"golang.org/x/time/rate"
)

// FailureLimiter is RateLimit's per-address bucket for a caller that spends a
// token only when it reports a failure. A git client's first request carries
// no credentials by design, so the git routes count a request only once a
// credential it presented has been refused.
//
// A check holds its token from before it starts until it ends, so the check
// and the count are one step: requests from one address checked at the same
// time cannot get more checks between them than the address has tokens.
type FailureLimiter struct {
	buckets        *ipBuckets
	trustedProxies []netip.Prefix

	mu   sync.Mutex
	held map[string]int // tokens held by checks in flight, per address
}

// NewFailureLimiter returns a limiter that refills at rps tokens per second up
// to burst, keyed by clientIP given trustedProxies.
func NewFailureLimiter(rps rate.Limit, burst int, trustedProxies []netip.Prefix) *FailureLimiter {
	return &FailureLimiter{buckets: newIPBuckets(rps, burst), trustedProxies: trustedProxies, held: make(map[string]int)}
}

// Reserve holds one of r's address's tokens for a check of the credential r
// presented. It returns ok false, holding nothing, when every token the
// address has is spent or held by another check. Otherwise the caller ends the
// hold with end, once: end(true) spends the token (the credential was
// refused), end(false) gives it back. A second call of end does nothing.
func (l *FailureLimiter) Reserve(r *http.Request) (end func(failed bool), ok bool) {
	ip := clientIP(r, l.trustedProxies)
	bucket := l.buckets.get(ip)
	l.mu.Lock()
	defer l.mu.Unlock()
	if bucket.Tokens()-float64(l.held[ip]) < 1 {
		return nil, false
	}
	l.held[ip]++
	var once sync.Once
	return func(failed bool) {
		once.Do(func() { l.release(ip, failed) })
	}, true
}

// release ends one hold of ip's, spending its token when failed. The bucket
// is looked up again: the one Reserve saw may have been dropped as stale.
func (l *FailureLimiter) release(ip string, failed bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.held[ip]--; l.held[ip] <= 0 {
		delete(l.held, ip)
	}
	if failed {
		// The hold kept this token free, so Allow spends it.
		l.buckets.get(ip).Allow()
	}
}
