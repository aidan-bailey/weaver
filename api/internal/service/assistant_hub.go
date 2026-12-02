package service

import (
	"sync"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/assistant"
)

const (
	// assistantRingSize is how many recent events per user the hub replays.
	assistantRingSize = 500
	// assistantSubBuffer is a subscriber's channel buffer; a subscriber that
	// falls this far behind is dropped.
	assistantSubBuffer = 64
)

// assistantHub fans each user's assistant events out to browser streams.
type assistantHub struct {
	mu     sync.Mutex
	users  map[uuid.UUID]*hubUser
	nextID int
}

type hubUser struct {
	ring []assistant.Event
	subs map[int]chan assistant.Event
}

func newAssistantHub() *assistantHub {
	return &assistantHub{users: map[uuid.UUID]*hubUser{}}
}

func (h *assistantHub) user(u uuid.UUID) *hubUser {
	hu := h.users[u]
	if hu == nil {
		hu = &hubUser{subs: map[int]chan assistant.Event{}}
		h.users[u] = hu
	}
	return hu
}

// publish records ev and sends it to every subscriber, dropping (and closing)
// any whose buffer is full.
func (h *assistantHub) publish(u uuid.UUID, ev assistant.Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	hu := h.user(u)
	hu.ring = append(hu.ring, ev)
	if len(hu.ring) > assistantRingSize {
		hu.ring = append([]assistant.Event(nil), hu.ring[len(hu.ring)-assistantRingSize:]...)
	}
	for id, ch := range hu.subs {
		select {
		case ch <- ev:
		default:
			close(ch)
			delete(hu.subs, id)
		}
	}
}

// subscribe returns the recorded events after `after` and a channel of the
// ones that follow. cancel is safe to call more than once.
func (h *assistantHub) subscribe(u uuid.UUID, after int64) ([]assistant.Event, <-chan assistant.Event, func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	hu := h.user(u)
	var backlog []assistant.Event
	for _, ev := range hu.ring {
		if ev.Seq > after {
			backlog = append(backlog, ev)
		}
	}
	h.nextID++
	id := h.nextID
	ch := make(chan assistant.Event, assistantSubBuffer)
	hu.subs[id] = ch
	cancel := func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if cur := h.users[u]; cur != nil {
			if c, ok := cur.subs[id]; ok {
				close(c)
				delete(cur.subs, id)
			}
		}
	}
	return backlog, ch, cancel
}

// reset closes the user's subscribers and forgets their events, for a new
// chat or a new runner epoch (whose sequence numbers start again).
func (h *assistantHub) reset(u uuid.UUID) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if hu := h.users[u]; hu != nil {
		for id, ch := range hu.subs {
			close(ch)
			delete(hu.subs, id)
		}
		hu.ring = nil
	}
}
