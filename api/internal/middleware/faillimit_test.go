package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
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

// blocked reports whether r's address has no token free now, holding none
// and not waiting for one.
func blocked(l *FailureLimiter, r *http.Request) bool {
	ctx, cancel := context.WithCancel(r.Context())
	cancel()
	end, ok := l.Reserve(r.WithContext(ctx))
	if ok {
		end(false)
	}
	return !ok
}

// inFlight returns the checks of r's address in flight and the requests
// waiting on them.
func inFlight(l *FailureLimiter, r *http.Request) (held, waiting int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if h := l.held[clientIP(r, l.trustedProxies)]; h != nil {
		return h.n, h.waiters
	}
	return 0, 0
}

// waitUntil polls cond, failing the test after five seconds.
func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

type reserved struct {
	end func(bool)
	ok  bool
}

// reserveAsync starts a Reserve of r and returns where its result arrives.
func reserveAsync(l *FailureLimiter, r *http.Request) <-chan reserved {
	out := make(chan reserved, 1)
	go func() {
		end, ok := l.Reserve(r)
		out <- reserved{end, ok}
	}()
	return out
}

func result(t *testing.T, c <-chan reserved) reserved {
	t.Helper()
	select {
	case got := <-c:
		return got
	case <-time.After(5 * time.Second):
		t.Fatal("Reserve did not return")
		return reserved{}
	}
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
	if !blocked(l, r) {
		t.Fatal("a third check got a token at once while two checks hold the burst")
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
	if held, _ := inFlight(l, r); held != 0 || len(l.held) != 0 {
		t.Errorf("held = %v after every hold ended, want none", l.held)
	}
}

// Checks that start together share the burst: however the goroutines are
// scheduled, no more of them get a token than the address has, and the rest
// wait for a check to end until their context does.
func TestFailureLimiter_ConcurrentReservesShareTheBurst(t *testing.T) {
	const burst, n = 3, 50
	l := NewFailureLimiter(0.001, burst, nil)
	ctx, cancel := context.WithCancel(context.Background())
	r := peerRequest("203.0.113.1:1000").WithContext(ctx)
	start := make(chan struct{})
	var got atomic.Int32
	var wg sync.WaitGroup
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if _, ok := l.Reserve(r); ok {
				got.Add(1)
			}
		}()
	}
	close(start)
	waitUntil(t, "the rest to wait", func() bool { _, w := inFlight(l, r); return w == n-burst })
	cancel()
	wg.Wait()
	if got.Load() != burst {
		t.Errorf("%d checks got a token, want the burst of %d", got.Load(), burst)
	}
	if held, waiting := inFlight(l, r); held != burst || waiting != 0 {
		t.Errorf("held, waiting = %d, %d; want %d, 0", held, waiting, burst)
	}
}

func TestFailureLimiter_WaiterWhoseContextEndsHoldsNothing(t *testing.T) {
	l := NewFailureLimiter(0.001, 1, nil)
	r := peerRequest("203.0.113.1:1000")
	end, _ := l.Reserve(r)
	ctx, cancel := context.WithCancel(context.Background())
	c := reserveAsync(l, r.WithContext(ctx))
	waitUntil(t, "the second check to wait", func() bool { _, w := inFlight(l, r); return w == 1 })
	cancel()
	if got := result(t, c); got.ok {
		t.Error("a waiter whose context ended got a token")
	}
	if held, waiting := inFlight(l, r); held != 1 || waiting != 0 {
		t.Errorf("held, waiting = %d, %d; want 1, 0", held, waiting)
	}
	end(false)
	if held, _ := inFlight(l, r); held != 0 {
		t.Errorf("held = %d after the only hold ended", held)
	}
}

func TestFailureLimiter_WaiterGetsATokenGivenBack(t *testing.T) {
	l := NewFailureLimiter(0.001, 1, nil)
	r := peerRequest("203.0.113.1:1000")
	end, _ := l.Reserve(r)
	c := reserveAsync(l, r)
	waitUntil(t, "the second check to wait", func() bool { _, w := inFlight(l, r); return w == 1 })
	end(false)
	got := result(t, c)
	if !got.ok {
		t.Fatal("the waiter was refused a token that was given back")
	}
	if held, waiting := inFlight(l, r); held != 1 || waiting != 0 {
		t.Errorf("held, waiting = %d, %d; want 1, 0", held, waiting)
	}
	got.end(false)
}

func TestFailureLimiter_WaiterIsRefusedATokenSpent(t *testing.T) {
	l := NewFailureLimiter(0.001, 1, nil)
	r := peerRequest("203.0.113.1:1000")
	end, _ := l.Reserve(r)
	c := reserveAsync(l, r)
	waitUntil(t, "the second check to wait", func() bool { _, w := inFlight(l, r); return w == 1 })
	end(true)
	if got := result(t, c); got.ok {
		t.Error("the waiter got a token after the only one was spent")
	}
	if held, waiting := inFlight(l, r); held != 0 || waiting != 0 {
		t.Errorf("held, waiting = %d, %d; want 0, 0", held, waiting)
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
