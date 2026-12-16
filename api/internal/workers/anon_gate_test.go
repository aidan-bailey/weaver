package workers

import (
	"testing"
	"time"
)

func TestAnonGate(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	g := NewAnonGate()
	if g.Closed(now) {
		t.Fatal("a new gate is closed")
	}

	g.Block(now.Add(10 * time.Minute))
	if !g.Closed(now) || !g.Closed(now.Add(10*time.Minute-time.Nanosecond)) {
		t.Error("the gate is open before the time it was blocked until")
	}
	if g.Closed(now.Add(10 * time.Minute)) {
		t.Error("the gate is still closed at the time it was blocked until")
	}

	g.Block(now.Add(time.Minute)) // earlier: never shortens the block
	if !g.Closed(now.Add(5 * time.Minute)) {
		t.Error("a Block with an earlier time shortened the gate's block")
	}

	g.Block(now.Add(time.Hour)) // later: extends it
	if !g.Closed(now.Add(30 * time.Minute)) {
		t.Error("a Block with a later time did not extend the gate's block")
	}
}
