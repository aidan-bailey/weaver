package service

import (
	"sync"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/assistant"
)

const (
	// assistantRingSize is how many recent events per conversation the hub replays.
	assistantRingSize = 500
	// assistantSubBuffer is a subscriber's channel buffer; a subscriber that
	// falls this far behind is dropped.
	assistantSubBuffer = 64
)

// assistantHub fans each conversation's assistant events out to browser streams.
type assistantHub struct {
	mu     sync.Mutex
	convs  map[uuid.UUID]*hubConv
	nextID int
}

type hubConv struct {
	ring []assistant.Event
	subs map[int]chan assistant.Event
}

func newAssistantHub() *assistantHub {
	return &assistantHub{convs: map[uuid.UUID]*hubConv{}}
}

func (h *assistantHub) conv(c uuid.UUID) *hubConv {
	hc := h.convs[c]
	if hc == nil {
		hc = &hubConv{subs: map[int]chan assistant.Event{}}
		h.convs[c] = hc
	}
	return hc
}

// publish records ev and sends it to every subscriber, dropping (and closing)
// any whose buffer is full.
func (h *assistantHub) publish(c uuid.UUID, ev assistant.Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	hc := h.conv(c)
	hc.ring = append(hc.ring, ev)
	if len(hc.ring) > assistantRingSize {
		hc.ring = append([]assistant.Event(nil), hc.ring[len(hc.ring)-assistantRingSize:]...)
	}
	for id, ch := range hc.subs {
		select {
		case ch <- ev:
		default:
			close(ch)
			delete(hc.subs, id)
		}
	}
}

// subscribe returns the recorded events after `after` and a channel of the
// ones that follow. cancel is safe to call more than once.
func (h *assistantHub) subscribe(c uuid.UUID, after int64) ([]assistant.Event, <-chan assistant.Event, func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	hc := h.conv(c)
	var backlog []assistant.Event
	for _, ev := range hc.ring {
		if ev.Seq > after {
			backlog = append(backlog, ev)
		}
	}
	h.nextID++
	id := h.nextID
	ch := make(chan assistant.Event, assistantSubBuffer)
	hc.subs[id] = ch
	cancel := func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if cur := h.convs[c]; cur != nil {
			if c, ok := cur.subs[id]; ok {
				close(c)
				delete(cur.subs, id)
			}
		}
	}
	return backlog, ch, cancel
}

// reset closes the conversation's subscribers and forgets its events, for a new
// chat or a new runner epoch (whose sequence numbers start again).
func (h *assistantHub) reset(c uuid.UUID) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if hc := h.convs[c]; hc != nil {
		for id, ch := range hc.subs {
			close(ch)
			delete(hc.subs, id)
		}
		hc.ring = nil
	}
}

// forget closes c's subscribers and drops its entry, for a deleted
// conversation that will never publish again.
func (h *assistantHub) forget(c uuid.UUID) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if hc := h.convs[c]; hc != nil {
		for id, ch := range hc.subs {
			close(ch)
			delete(hc.subs, id)
		}
		delete(h.convs, c)
	}
}
