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
// time cannot get more checks between them than the address has tokens. A
// held token is not a spent one, though: the check may give it back (a good
// key), so a request that finds every token held waits for a check to end
// and decides again, and only one that finds them spent is refused. Good keys
// that arrive together are all served, burst at a time.
type FailureLimiter struct {
	buckets        *ipBuckets
	trustedProxies []netip.Prefix

	mu   sync.Mutex
	held map[string]*holds // checks in flight, per address
}

// holds are an address's checks in flight.
type holds struct {
	n       int
	waiters int           // requests waiting for one of them to end
	ended   chan struct{} // closed, and replaced, each time one ends
}

// NewFailureLimiter returns a limiter that refills at rps tokens per second up
// to burst, keyed by clientIP given trustedProxies.
func NewFailureLimiter(rps rate.Limit, burst int, trustedProxies []netip.Prefix) *FailureLimiter {
	return &FailureLimiter{buckets: newIPBuckets(rps, burst), trustedProxies: trustedProxies, held: make(map[string]*holds)}
}

// Reserve holds one of r's address's tokens for a check of the credential r
// presented. When every token the address has is held by other checks it
// waits for one to end, until r's context is done. It returns ok false,
// holding nothing, when the tokens are spent or the context ended first.
// Otherwise the caller ends the hold with end, once: end(true) spends the
// token (the credential was refused), end(false) gives it back. A second call
// of end does nothing.
func (l *FailureLimiter) Reserve(r *http.Request) (end func(failed bool), ok bool) {
	ip := clientIP(r, l.trustedProxies)
	for {
		bucket := l.buckets.get(ip)
		l.mu.Lock()
		h := l.held[ip]
		inFlight := 0
		if h != nil {
			inFlight = h.n
		}
		if bucket.Tokens()-float64(inFlight) >= 1 {
			if h == nil {
				h = &holds{ended: make(chan struct{})}
				l.held[ip] = h
			}
			h.n++
			l.mu.Unlock()
			var once sync.Once
			return func(failed bool) {
				once.Do(func() { l.release(ip, failed) })
			}, true
		}
		if inFlight == 0 {
			l.mu.Unlock()
			return nil, false // spent, and no check can give one back
		}
		h.waiters++
		ended := h.ended
		l.mu.Unlock()

		select {
		case <-ended:
			l.mu.Lock()
			h.waiters--
			l.mu.Unlock()
		case <-r.Context().Done():
			l.mu.Lock()
			h.waiters--
			l.mu.Unlock()
			return nil, false
		}
	}
}

// release ends one hold of ip's, spending its token when failed, and wakes
// every request waiting on ip's checks to decide again. The bucket is looked
// up again: the one Reserve saw may have been dropped as stale.
func (l *FailureLimiter) release(ip string, failed bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if failed {
		// The hold kept this token free, so Allow spends it.
		l.buckets.get(ip).Allow()
	}
	h := l.held[ip]
	h.n--
	close(h.ended)
	if h.n == 0 {
		delete(l.held, ip)
	} else {
		h.ended = make(chan struct{})
	}
}
