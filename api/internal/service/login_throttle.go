package service

import (
	"strings"
	"sync"
	"time"
)

// LoginThrottle limits password login attempts per account, independently of
// the per-IP limiter, so a guesser spread across many addresses still gets
// only maxAttempts tries per window at one account. Keys are normalised
// emails, unknown ones included, so a refusal reveals nothing about whether
// the account exists. State is in memory and per process.
//
// A nil *LoginThrottle allows every attempt.
type LoginThrottle struct {
	maxAttempts int
	window      time.Duration
	now         func() time.Time

	mu        sync.Mutex
	entries   map[string]*loginAttempts
	lastSweep time.Time
}

type loginAttempts struct {
	count int
	start time.Time // first attempt of the current window
}

// NewLoginThrottle returns a throttle that refuses an account once it has
// maxAttempts attempts without a success inside window, until that window
// (counted from its first attempt) ends.
func NewLoginThrottle(maxAttempts int, window time.Duration) *LoginThrottle {
	return &LoginThrottle{
		maxAttempts: maxAttempts,
		window:      window,
		now:         time.Now,
		entries:     make(map[string]*loginAttempts),
	}
}

// loginThrottleKey normalises an email so case and padding variants of one
// address share a counter.
func loginThrottleKey(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

// Allow records an attempt at key and reports whether it may proceed. The
// check and the count happen under one lock, so concurrent attempts cannot
// all pass before any is counted while bcrypt runs.
func (t *LoginThrottle) Allow(key string) bool {
	if t == nil {
		return true
	}
	t.mu.Lock()
	defer t.mu.Unlock()

	now := t.now()
	t.sweepLocked(now)

	e, ok := t.entries[key]
	if !ok || now.Sub(e.start) >= t.window {
		t.entries[key] = &loginAttempts{count: 1, start: now}
		return true
	}
	if e.count >= t.maxAttempts {
		return false
	}
	e.count++
	return true
}

// Reset clears key's attempts after a successful login.
func (t *LoginThrottle) Reset(key string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.entries, key)
}

// sweepLocked drops expired entries at most once per window, bounding the map
// by the keys attempted in the last two windows.
func (t *LoginThrottle) sweepLocked(now time.Time) {
	if now.Sub(t.lastSweep) < t.window {
		return
	}
	t.lastSweep = now
	for k, e := range t.entries {
		if now.Sub(e.start) >= t.window {
			delete(t.entries, k)
		}
	}
}
