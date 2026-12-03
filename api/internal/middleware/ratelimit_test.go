package middleware

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"golang.org/x/time/rate"
)

func TestRateLimit_AllowsWithinBurst(t *testing.T) {
	handler := RateLimit(1, 3, nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// First 3 requests (burst) should succeed
	for i := range 3 {
		req := httptest.NewRequest(http.MethodPost, "/auth/login", nil)
		req.RemoteAddr = "192.168.1.1:12345"
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("request %d: expected 200, got %d", i+1, w.Code)
		}
	}
}

func TestRateLimit_RejectsOverBurst(t *testing.T) {
	// Very low rate (practically zero refill), burst of 2
	handler := RateLimit(rate.Limit(0.001), 2, nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// Exhaust the burst
	for range 2 {
		req := httptest.NewRequest(http.MethodPost, "/auth/login", nil)
		req.RemoteAddr = "10.0.0.1:9999"
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("burst request: expected 200, got %d", w.Code)
		}
	}

	// Next request should be rate-limited
	req := httptest.NewRequest(http.MethodPost, "/auth/login", nil)
	req.RemoteAddr = "10.0.0.1:9999"
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429, got %d", w.Code)
	}

	// Verify JSON error body
	var resp map[string]map[string]string
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if resp["error"]["code"] != "RATE_LIMIT_EXCEEDED" {
		t.Fatalf("expected RATE_LIMIT_EXCEEDED, got %s", resp["error"]["code"])
	}

	// Verify Retry-After header is present
	if w.Header().Get("Retry-After") == "" {
		t.Fatal("expected Retry-After header")
	}
}

func TestRateLimit_PerIPIsolation(t *testing.T) {
	handler := RateLimit(rate.Limit(0.001), 1, nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// IP A exhausts its burst
	req := httptest.NewRequest(http.MethodPost, "/auth/login", nil)
	req.RemoteAddr = "1.1.1.1:1111"
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("IP A first request: expected 200, got %d", w.Code)
	}

	// IP A should be blocked
	req2 := httptest.NewRequest(http.MethodPost, "/auth/login", nil)
	req2.RemoteAddr = "1.1.1.1:2222"
	w2 := httptest.NewRecorder()
	handler.ServeHTTP(w2, req2)
	if w2.Code != http.StatusTooManyRequests {
		t.Fatalf("IP A second request: expected 429, got %d", w2.Code)
	}

	// IP B should still work (separate limiter)
	req3 := httptest.NewRequest(http.MethodPost, "/auth/login", nil)
	req3.RemoteAddr = "2.2.2.2:3333"
	w3 := httptest.NewRecorder()
	handler.ServeHTTP(w3, req3)
	if w3.Code != http.StatusOK {
		t.Fatalf("IP B first request: expected 200, got %d", w3.Code)
	}
}

// dockerNet stands in for the network nginx reaches the API from.
var dockerNet = []netip.Prefix{netip.MustParsePrefix("172.16.0.0/12")}

// spoofedLogin builds a login request from peer carrying headers a client
// can set itself.
func spoofedLogin(peer, xff, xri string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/auth/login", nil)
	req.RemoteAddr = peer
	if xff != "" {
		req.Header.Set("X-Forwarded-For", xff)
	}
	if xri != "" {
		req.Header.Set("X-Real-IP", xri)
	}
	return req
}

// TestRateLimit_IgnoresSpoofedXForwardedFor is the ADEVT-49 regression: a
// client that rotates the leftmost X-Forwarded-For entry (which nginx's
// $proxy_add_x_forwarded_for passes through) must still share one bucket.
func TestRateLimit_IgnoresSpoofedXForwardedFor(t *testing.T) {
	handler := RateLimit(rate.Limit(0.001), 1, dockerNet)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// Behind nginx: the peer is the proxy, X-Real-IP is the real client and
	// X-Forwarded-For starts with whatever the client sent.
	codes := make([]int, 0, 3)
	for _, fake := range []string{"1.1.1.1", "2.2.2.2", "3.3.3.3"} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, spoofedLogin("172.18.0.5:40000", fake+", 198.51.100.7", "198.51.100.7"))
		codes = append(codes, w.Code)
	}
	if codes[0] != http.StatusOK || codes[1] != http.StatusTooManyRequests || codes[2] != http.StatusTooManyRequests {
		t.Fatalf("expected [200 429 429] for one client rotating X-Forwarded-For, got %v", codes)
	}
}

// TestRateLimit_IgnoresXRealIPFromUntrustedPeer covers an API port reached
// directly (MANUAL_INSTALL binds 0.0.0.0:8080): the client's own X-Real-IP
// must not pick its bucket.
func TestRateLimit_IgnoresXRealIPFromUntrustedPeer(t *testing.T) {
	handler := RateLimit(rate.Limit(0.001), 1, dockerNet)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	codes := make([]int, 0, 3)
	for _, fake := range []string{"1.1.1.1", "2.2.2.2", "3.3.3.3"} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, spoofedLogin("203.0.113.9:5555", fake, fake))
		codes = append(codes, w.Code)
	}
	if codes[0] != http.StatusOK || codes[1] != http.StatusTooManyRequests || codes[2] != http.StatusTooManyRequests {
		t.Fatalf("expected [200 429 429] for one direct client rotating X-Real-IP, got %v", codes)
	}
}

// TestRateLimit_TrustedProxySeparatesClients checks that clients behind the
// proxy still get their own buckets, keyed by the X-Real-IP nginx sets.
func TestRateLimit_TrustedProxySeparatesClients(t *testing.T) {
	handler := RateLimit(rate.Limit(0.001), 1, dockerNet)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	for _, client := range []string{"198.51.100.1", "198.51.100.2"} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, spoofedLogin("172.18.0.5:40000", "", client))
		if w.Code != http.StatusOK {
			t.Fatalf("client %s behind the proxy: expected 200, got %d", client, w.Code)
		}
	}
}

func TestClientIP(t *testing.T) {
	trusted := []netip.Prefix{
		netip.MustParsePrefix("127.0.0.0/8"),
		netip.MustParsePrefix("::1/128"),
		netip.MustParsePrefix("172.16.0.0/12"),
	}
	tests := []struct {
		name, peer, xff, xri, want string
	}{
		{"untrusted peer ignores both headers", "203.0.113.9:1234", "1.1.1.1", "2.2.2.2", "203.0.113.9"},
		{"trusted peer uses X-Real-IP", "172.18.0.5:1234", "", "198.51.100.7", "198.51.100.7"},
		{"trusted peer never reads X-Forwarded-For", "172.18.0.5:1234", "1.1.1.1", "", "172.18.0.5"},
		{"trusted peer with junk X-Real-IP falls back to peer", "172.18.0.5:1234", "", "not-an-ip", "172.18.0.5"},
		{"X-Real-IP list is not an IP", "127.0.0.1:1234", "", "1.1.1.1, 2.2.2.2", "127.0.0.1"},
		{"X-Real-IP whitespace trimmed", "127.0.0.1:1234", "", " 198.51.100.7 ", "198.51.100.7"},
		{"IPv6 loopback peer is trusted", "[::1]:1234", "", "2001:db8::1", "2001:db8::1"},
		{"IPv4-mapped peer matches IPv4 prefix", "[::ffff:172.18.0.5]:1234", "", "198.51.100.7", "198.51.100.7"},
		{"IPv4-mapped X-Real-IP is unmapped", "127.0.0.1:1234", "", "::ffff:198.51.100.7", "198.51.100.7"},
		{"zoned link-local peer is untrusted", "[fe80::1%eth0]:1234", "", "1.1.1.1", "fe80::1%eth0"},
		{"RemoteAddr without port", "203.0.113.9", "", "1.1.1.1", "203.0.113.9"},
		{"unparseable RemoteAddr returned as is", "@", "", "1.1.1.1", "@"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := spoofedLogin(tt.peer, tt.xff, tt.xri)
			if got := clientIP(req, trusted); got != tt.want {
				t.Fatalf("clientIP = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestClientIP_NoTrustedProxiesUsesPeer(t *testing.T) {
	req := spoofedLogin("127.0.0.1:1234", "1.1.1.1", "2.2.2.2")
	if got := clientIP(req, nil); got != "127.0.0.1" {
		t.Fatalf("clientIP = %q, want 127.0.0.1", got)
	}
}
