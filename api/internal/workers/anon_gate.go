package workers

import (
	"sync"
	"time"
)

// AnonGate holds back requests sent to GitHub without a credential. They share
// GitHub's per-IP quota, so one gate is given to every task that sends them
// (issue sync and CI sync): either task's reading of a low quota, or a rate
// limit answer, closes it for both.
type AnonGate struct {
	mu    sync.Mutex
	until time.Time // anonymous requests wait until then; guarded by mu
}

// NewAnonGate returns an open gate.
func NewAnonGate() *AnonGate { return &AnonGate{} }

// Closed reports whether anonymous requests must wait at now.
func (g *AnonGate) Closed(now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return now.Before(g.until)
}

// Block closes the gate until at least until; it never shortens a block.
func (g *AnonGate) Block(until time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if until.After(g.until) {
		g.until = until
	}
}
