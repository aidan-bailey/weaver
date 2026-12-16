package middleware

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
)

func peerRequest(peer string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/git/x", nil)
	r.RemoteAddr = peer
	return r
}

// fail records one refused credential from r's address, when it has a token
// to spend.
func fail(l *FailureLimiter, r *http.Request) {
	if end, ok := l.Reserve(r); ok {
		end(true)
	}
}

// blocked reports whether r's address has no token left, holding none.
func blocked(l *FailureLimiter, r *http.Request) bool {
	end, ok := l.Reserve(r)
	if ok {
		end(false)
	}
	return !ok
}

func TestFailureLimiter_BlocksAfterBurst(t *testing.T) {
	l := NewFailureLimiter(0.001, 2, nil)
	r := peerRequest("203.0.113.1:1000")
	fail(l, r)
	if blocked(l, r) {
		t.Fatal("blocked after one failure of a burst of two")
	}
	fail(l, r)
	if !blocked(l, r) {
		t.Fatal("not blocked after the burst was spent")
	}
	if blocked(l, peerRequest("203.0.113.2:1000")) {
		t.Error("another address is blocked too")
	}
}

func TestFailureLimiter_NeverBlocksWithoutFail(t *testing.T) {
	l := NewFailureLimiter(0.001, 1, nil)
	r := peerRequest("203.0.113.1:1000")
	for i := range 1000 {
		if blocked(l, r) {
			t.Fatalf("blocked after %d checks that gave their token back", i)
		}
	}
}

func TestFailureLimiter_HeldTokensCount(t *testing.T) {
	l := NewFailureLimiter(0.001, 2, nil)
	r := peerRequest("203.0.113.1:1000")
	end1, ok1 := l.Reserve(r)
	end2, ok2 := l.Reserve(r)
	if !ok1 || !ok2 {
		t.Fatalf("Reserve = %v, %v; want two holds of a burst of two", ok1, ok2)
	}
	if _, ok := l.Reserve(r); ok {
		t.Fatal("a third check got a token while two checks hold the burst")
	}
	end1(false)
	end3, ok := l.Reserve(r)
	if !ok {
		t.Fatal("a token given back is not free again")
	}
	end2(true)
	end3(true)
	if !blocked(l, r) {
		t.Error("not blocked after both holds were spent")
	}
}

func TestFailureLimiter_EndTwiceDoesNothing(t *testing.T) {
	l := NewFailureLimiter(0.001, 2, nil)
	r := peerRequest("203.0.113.1:1000")
	end, _ := l.Reserve(r)
	end(true)
	end(true)
	if blocked(l, r) {
		t.Error("a second end spent another token")
	}
	end, _ = l.Reserve(r)
	end(false)
	end(false)
	if len(l.held) != 0 {
		t.Errorf("held = %v after every hold ended, want none", l.held)
	}
}

// Checks that start together share the burst: however the goroutines are
// scheduled, no more of them get a token than the address has.
func TestFailureLimiter_ConcurrentReservesShareTheBurst(t *testing.T) {
	const burst, n = 3, 50
	l := NewFailureLimiter(0.001, burst, nil)
	start := make(chan struct{})
	var got atomic.Int32
	var wg sync.WaitGroup
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if _, ok := l.Reserve(peerRequest("203.0.113.1:1000")); ok {
				got.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()
	if got.Load() != burst {
		t.Errorf("%d checks got a token, want the burst of %d", got.Load(), burst)
	}
}

func TestFailureLimiter_KeysByClientIP(t *testing.T) {
	t.Run("a spoofed X-Forwarded-For does not change the key", func(t *testing.T) {
		l := NewFailureLimiter(0.001, 1, dockerNet)
		for _, fake := range []string{"1.1.1.1", "2.2.2.2"} {
			fail(l, spoofedLogin("172.18.0.5:40000", fake+", 198.51.100.7", "198.51.100.7"))
		}
		if !blocked(l, spoofedLogin("172.18.0.5:40000", "3.3.3.3, 198.51.100.7", "198.51.100.7")) {
			t.Error("rotating X-Forwarded-For escaped the bucket")
		}
	})
	t.Run("X-Real-IP counts from a trusted peer only", func(t *testing.T) {
		l := NewFailureLimiter(0.001, 1, dockerNet)
		fail(l, spoofedLogin("203.0.113.9:5555", "", "1.1.1.1"))
		if !blocked(l, spoofedLogin("203.0.113.9:5555", "", "2.2.2.2")) {
			t.Error("an untrusted peer chose its bucket with X-Real-IP")
		}
		fail(l, spoofedLogin("172.18.0.5:40000", "", "198.51.100.1"))
		if !blocked(l, spoofedLogin("172.18.0.6:40001", "", "198.51.100.1")) {
			t.Error("a trusted peer's X-Real-IP did not name the client")
		}
		if blocked(l, spoofedLogin("172.18.0.5:40000", "", "198.51.100.2")) {
			t.Error("a second client behind the proxy shares the first's bucket")
		}
	})
}
