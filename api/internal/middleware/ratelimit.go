package middleware

import (
	"encoding/json"
	"math"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

type ipLimiter struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

// ipBuckets keeps one token bucket per client address and drops the ones
// not seen for ten minutes. RateLimit and FailureLimiter share it.
type ipBuckets struct {
	mu       sync.Mutex
	limiters map[string]*ipLimiter
	rps      rate.Limit
	burst    int
}

func newIPBuckets(rps rate.Limit, burst int) *ipBuckets {
	b := &ipBuckets{limiters: make(map[string]*ipLimiter), rps: rps, burst: burst}

	// Clean up stale entries every 5 minutes.
	go func() {
		for {
			time.Sleep(5 * time.Minute)
			b.mu.Lock()
			for ip, l := range b.limiters {
				if time.Since(l.lastSeen) > 10*time.Minute {
					delete(b.limiters, ip)
				}
			}
			b.mu.Unlock()
		}
	}()
	return b
}

func (b *ipBuckets) get(ip string) *rate.Limiter {
	b.mu.Lock()
	defer b.mu.Unlock()
	if l, ok := b.limiters[ip]; ok {
		l.lastSeen = time.Now()
		return l.limiter
	}
	l := rate.NewLimiter(b.rps, b.burst)
	b.limiters[ip] = &ipLimiter{limiter: l, lastSeen: time.Now()}
	return l
}

// RateLimit returns middleware that enforces per-IP rate limiting using a token
// bucket algorithm. rps is the sustained rate in requests per second; burst is
// the maximum number of requests allowed in a single burst. trustedProxies
// lists the peer networks whose X-Real-IP header names the client (see
// clientIP); nil trusts no proxy and keys every request by its TCP peer.
func RateLimit(rps rate.Limit, burst int, trustedProxies []netip.Prefix) func(http.Handler) http.Handler {
	buckets := newIPBuckets(rps, burst)
	getLimiter := buckets.get

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip := clientIP(r, trustedProxies)
			limiter := getLimiter(ip)

			if !limiter.Allow() {
				retryAfter := int(math.Ceil(1 / float64(rps)))
				w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusTooManyRequests)
				json.NewEncoder(w).Encode(map[string]interface{}{
					"error": map[string]interface{}{
						"code":    "RATE_LIMIT_EXCEEDED",
						"message": "too many requests, try again later",
					},
				})
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

// clientIP returns the address to rate-limit r by.
//
// It never reads X-Forwarded-For: nginx's $proxy_add_x_forwarded_for appends
// to the value the client sent, so every entry but the last is the client's
// own choice, and a limiter keyed by it gives each forged value a fresh
// bucket (ADEVT-49). It reads X-Real-IP, which nginx overwrites with
// $remote_addr, only when the TCP peer is in trustedProxies: a client that
// reaches the API port directly can send that header too. Anything else, or
// an X-Real-IP that is not a single IP, falls back to the peer's address.
func clientIP(r *http.Request, trustedProxies []netip.Prefix) string {
	peer, ok := parsePeer(r.RemoteAddr)
	if !ok {
		return r.RemoteAddr
	}
	if isTrustedProxy(peer, trustedProxies) {
		if xri, err := netip.ParseAddr(strings.TrimSpace(r.Header.Get("X-Real-IP"))); err == nil {
			return xri.Unmap().String()
		}
	}
	return peer.String()
}

// parsePeer parses RemoteAddr, which is host:port from net/http but may be a
// bare address from tests or other servers. IPv4-mapped IPv6 addresses are
// unmapped so they match IPv4 prefixes.
func parsePeer(remoteAddr string) (netip.Addr, bool) {
	if ap, err := netip.ParseAddrPort(remoteAddr); err == nil {
		return ap.Addr().Unmap(), true
	}
	if a, err := netip.ParseAddr(remoteAddr); err == nil {
		return a.Unmap(), true
	}
	return netip.Addr{}, false
}

// isTrustedProxy reports whether peer is in one of the trusted prefixes.
// netip.Prefix.Contains is false for any zoned address, so a link-local peer
// with a zone is never trusted.
func isTrustedProxy(peer netip.Addr, trustedProxies []netip.Prefix) bool {
	for _, p := range trustedProxies {
		if p.Contains(peer) {
			return true
		}
	}
	return false
}
