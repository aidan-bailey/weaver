package runner

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/assistant"
)

// exitWait bounds Interrupt's wait for the exit of a process it killed.
const exitWait = 5 * time.Second

// until waits for done, for limit at most (0 is no limit), and returns whether
// it holds. When ctx ends first it returns ctx's error. Caller holds m.mu, which
// until lets go of while it waits, and done is called with it held: after each
// signal, so done must hold on to what it waits for (a count, not a state that
// can pass).
func (m *Manager) until(ctx context.Context, c *conversation, limit time.Duration, done func() bool) (bool, error) {
	var late <-chan time.Time
	if limit > 0 {
		timer := time.NewTimer(limit)
		defer timer.Stop()
		late = timer.C
	}
	for !done() {
		if err := ctx.Err(); err != nil {
			return false, fmt.Errorf("waiting for claude: %w", err)
		}
		changed := c.changed
		m.mu.Unlock()
		expired := false
		select {
		case <-changed:
		case <-late:
			expired = true
		case <-ctx.Done():
		}
		m.mu.Lock()
		if expired {
			return done(), nil
		}
	}
	return true, nil
}

// Interrupt stops conv's running turn and keeps the process; what waits runs
// next, unless cancelQueued drops it. With no process or a free one it does
// nothing, nor when the turn ends by itself before the interrupt is written: the
// next turn is not the one to stop. It returns once the turn has ended. A claude
// that doesn't answer is killed instead, and the next plain turn resumes the
// session.
func (m *Manager) Interrupt(ctx context.Context, conv uuid.UUID, cancelQueued bool) (assistant.InterruptResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.convs[conv]
	if c == nil || c.proc == nil || !c.proc.busy() {
		return assistant.InterruptResult{}, nil
	}
	p := c.proc
	gone := func() bool { return c.proc != p || p.ending }
	// The turn to stop is the first to end from here on.
	ended, freed := p.ended, p.freed
	over := func() bool { return p.ended != ended || p.freed != freed }

	// An interrupt before the opening line has started drops that line too.
	ready, err := m.until(ctx, c, m.cfg.StartWait, func() bool {
		return gone() || over() || (!p.writing && p.lines.started())
	})
	switch {
	case err != nil:
		return assistant.InterruptResult{}, err
	case gone():
		return m.killed(ctx, c, p)
	case over():
		return assistant.InterruptResult{}, nil
	case !ready:
		return m.kill(ctx, c, p)
	}

	id := uuid.NewString()
	p.asked[id] = nil
	defer delete(p.asked, id)
	// The write may block for as long as claude doesn't read, so InterruptWait
	// runs beside it. writing is set here, before anyone else can get m.mu.
	p.writing = true
	go func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		_ = m.write(c, p, InterruptLine(id, cancelQueued))
	}()
	if _, err := m.until(ctx, c, m.cfg.InterruptWait, func() bool { return gone() || p.asked[id] != nil }); err != nil {
		return assistant.InterruptResult{}, err
	}
	answer := p.asked[id]
	switch {
	case answer != nil && answer.OK:
	case gone():
		return m.killed(ctx, c, p)
	case over(): // by itself: what runs now, if anything, is not what was to be stopped
		return assistant.InterruptResult{}, nil
	default:
		return m.kill(ctx, c, p)
	}

	// The stopped turn's result follows its answer, but none does when the turn
	// had ended just before claude read the interrupt.
	if _, err := m.until(ctx, c, m.cfg.SettleWait, func() bool { return gone() || over() }); err != nil {
		return assistant.InterruptResult{}, err
	}
	return assistant.InterruptResult{Interrupted: true, Cancelled: answer.Cancelled}, nil
}

// kill ends the running process p to stop its turn. Caller holds m.mu.
func (m *Manager) kill(ctx context.Context, c *conversation, p *process) (assistant.InterruptResult, error) {
	log.Ctx(ctx).Warn().Str("conversation", c.conv.String()).Msg("claude did not take an interrupt, killing it")
	p.stopped = true
	m.halt(c, p)
	return m.killed(ctx, c, p)
}

// killed waits for the exit of p, which is ending or gone, and answers an
// interrupt by whether an interrupt killed it. Caller holds m.mu.
func (m *Manager) killed(ctx context.Context, c *conversation, p *process) (assistant.InterruptResult, error) {
	if _, err := m.until(ctx, c, exitWait, func() bool { return c.proc != p }); err != nil {
		return assistant.InterruptResult{}, err
	}
	return assistant.InterruptResult{Interrupted: p.stopped, Killed: p.stopped}, nil
}
