package service

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time          { return c.t }
func (c *fakeClock) advance(d time.Duration) { c.t = c.t.Add(d) }

func newTestThrottle(max int, window time.Duration) (*LoginThrottle, *fakeClock) {
	clock := &fakeClock{t: time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)}
	th := NewLoginThrottle(max, window)
	th.now = clock.now
	return th, clock
}

func TestLoginThrottle_BlocksAfterMaxAttempts(t *testing.T) {
	th, _ := newTestThrottle(3, time.Minute)
	for i := range 3 {
		if !th.Allow("a@x") {
			t.Fatalf("attempt %d should be allowed", i+1)
		}
	}
	if th.Allow("a@x") {
		t.Fatal("4th attempt should be refused")
	}
	if !th.Allow("b@x") {
		t.Fatal("another account must not share the counter")
	}
}

func TestLoginThrottle_WindowExpiry(t *testing.T) {
	th, clock := newTestThrottle(1, time.Minute)
	th.Allow("a@x")
	if th.Allow("a@x") {
		t.Fatal("second attempt inside the window should be refused")
	}
	clock.advance(59 * time.Second)
	if th.Allow("a@x") {
		t.Fatal("refused attempts must not extend or reset the window early")
	}
	clock.advance(time.Second)
	if !th.Allow("a@x") {
		t.Fatal("attempt after the window should be allowed")
	}
}

func TestLoginThrottle_ResetOnSuccess(t *testing.T) {
	th, _ := newTestThrottle(2, time.Minute)
	th.Allow("a@x")
	th.Allow("a@x")
	th.Reset("a@x")
	if !th.Allow("a@x") {
		t.Fatal("attempt after Reset should be allowed")
	}
}

func TestLoginThrottle_SweepsExpiredEntries(t *testing.T) {
	th, clock := newTestThrottle(5, time.Minute)
	th.Allow("old@x")
	clock.advance(2 * time.Minute)
	th.Allow("new@x")
	th.mu.Lock()
	defer th.mu.Unlock()
	if _, ok := th.entries["old@x"]; ok {
		t.Fatal("expired entry should have been swept")
	}
	if _, ok := th.entries["new@x"]; !ok {
		t.Fatal("live entry should remain")
	}
}

func TestLoginThrottle_ConcurrentAttemptsAreCounted(t *testing.T) {
	th, _ := newTestThrottle(5, time.Minute)
	var allowed atomic.Int32
	var wg sync.WaitGroup
	for range 100 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if th.Allow("a@x") {
				allowed.Add(1)
			}
		}()
	}
	wg.Wait()
	if got := allowed.Load(); got != 5 {
		t.Fatalf("expected exactly 5 concurrent attempts allowed, got %d", got)
	}
}

func TestLoginThrottle_NilAllowsEverything(t *testing.T) {
	var th *LoginThrottle
	for range 100 {
		if !th.Allow("a@x") {
			t.Fatal("nil throttle should allow every attempt")
		}
	}
	th.Reset("a@x")
}

func TestLoginThrottleKey(t *testing.T) {
	if got := loginThrottleKey("  Admin@Example.COM "); got != "admin@example.com" {
		t.Fatalf("loginThrottleKey = %q", got)
	}
}
