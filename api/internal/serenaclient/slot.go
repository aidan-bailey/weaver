package serenaclient

import (
	"context"
	"fmt"
	"sync"
)

// repoSlot lets one call at a time ask a repository's Serena. Serena runs a
// repository's tool calls on a single thread, and a client that gives up does
// not stop its call, so a second call would queue behind the first and wait
// out a deadline for nothing.
//
// A call whose caller has given up holds the slot until Serena answers (or the
// hold bound cancels it). While it does, a call on the repository answers
// ErrWarming at once.
type repoSlot struct {
	mu      sync.Mutex
	busy    bool          // a call holds the slot: live, or held
	held    bool          // the holder's caller has given up; Serena is still on it
	gen     uint64        // names the holder, so a late hold or release cannot touch the next
	changed chan struct{} // closed and replaced on every change
}

func newRepoSlot() *repoSlot {
	return &repoSlot{changed: make(chan struct{})}
}

// broadcast wakes every waiter. The caller holds s.mu.
func (s *repoSlot) broadcast() {
	close(s.changed)
	s.changed = make(chan struct{})
}

// acquire waits for the slot until ctx ends. It returns ErrWarming when the
// slot's holder has been given up on, and ErrBusy when ctx ends first. The
// number it returns names the holder, for hold and release.
func (s *repoSlot) acquire(ctx context.Context) (uint64, error) {
	for {
		s.mu.Lock()
		switch {
		case s.held:
			s.mu.Unlock()
			return 0, ErrWarming
		case !s.busy:
			s.busy = true
			s.gen++
			gen := s.gen
			s.mu.Unlock()
			return gen, nil
		}
		changed := s.changed
		s.mu.Unlock()

		select {
		case <-changed:
		case <-ctx.Done():
			// A holder given up on at this very moment is the better answer.
			s.mu.Lock()
			held := s.held
			s.mu.Unlock()
			if held {
				return 0, ErrWarming
			}
			return 0, fmt.Errorf("%w: waiting for an earlier query: %w", ErrBusy, ctx.Err())
		}
	}
}

// hold marks the holder gen as given up on, and wakes the waiters. It reports
// false when gen has released the slot already: its answer is then waiting.
func (s *repoSlot) hold(gen uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.busy || s.gen != gen {
		return false
	}
	s.held = true
	s.broadcast()
	return true
}

// release frees the slot the holder gen has, and wakes the waiters.
func (s *repoSlot) release(gen uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.busy || s.gen != gen {
		return
	}
	s.busy, s.held = false, false
	s.broadcast()
}
