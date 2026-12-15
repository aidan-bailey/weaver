package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func peerRequest(peer string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/git/x", nil)
	r.RemoteAddr = peer
	return r
}

func TestFailureLimiter_BlocksAfterBurst(t *testing.T) {
	l := NewFailureLimiter(0.001, 2, nil)
	r := peerRequest("203.0.113.1:1000")
	l.Fail(r)
	if l.Blocked(r) {
		t.Fatal("blocked after one failure of a burst of two")
	}
	l.Fail(r)
	if !l.Blocked(r) {
		t.Fatal("not blocked after the burst was spent")
	}
	if l.Blocked(peerRequest("203.0.113.2:1000")) {
		t.Error("another address is blocked too")
	}
}

func TestFailureLimiter_NeverBlocksWithoutFail(t *testing.T) {
	l := NewFailureLimiter(0.001, 1, nil)
	r := peerRequest("203.0.113.1:1000")
	for i := range 1000 {
		if l.Blocked(r) {
			t.Fatalf("blocked after %d checks and no failure", i)
		}
	}
}

func TestFailureLimiter_KeysByClientIP(t *testing.T) {
	t.Run("a spoofed X-Forwarded-For does not change the key", func(t *testing.T) {
		l := NewFailureLimiter(0.001, 1, dockerNet)
		for _, fake := range []string{"1.1.1.1", "2.2.2.2"} {
			l.Fail(spoofedLogin("172.18.0.5:40000", fake+", 198.51.100.7", "198.51.100.7"))
		}
		if !l.Blocked(spoofedLogin("172.18.0.5:40000", "3.3.3.3, 198.51.100.7", "198.51.100.7")) {
			t.Error("rotating X-Forwarded-For escaped the bucket")
		}
	})
	t.Run("X-Real-IP counts from a trusted peer only", func(t *testing.T) {
		l := NewFailureLimiter(0.001, 1, dockerNet)
		l.Fail(spoofedLogin("203.0.113.9:5555", "", "1.1.1.1"))
		if !l.Blocked(spoofedLogin("203.0.113.9:5555", "", "2.2.2.2")) {
			t.Error("an untrusted peer chose its bucket with X-Real-IP")
		}
		l.Fail(spoofedLogin("172.18.0.5:40000", "", "198.51.100.1"))
		if !l.Blocked(spoofedLogin("172.18.0.6:40001", "", "198.51.100.1")) {
			t.Error("a trusted peer's X-Real-IP did not name the client")
		}
		if l.Blocked(spoofedLogin("172.18.0.5:40000", "", "198.51.100.2")) {
			t.Error("a second client behind the proxy shares the first's bucket")
		}
	})
}
