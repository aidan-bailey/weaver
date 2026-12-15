package loom

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog/log"
)

// The names of loom's integration stream events (GET /integration/stream),
// which StreamEvent.Kind carries.
const (
	// StreamSnapshot lists every session; it is the first event of a stream.
	StreamSnapshot = "snapshot"
	// StreamSessionChanged carries one session whose state changed.
	StreamSessionChanged = "session"
	// StreamTurns says a session's transcript grew.
	StreamTurns = "turns"
	// StreamGone says a session no longer exists.
	StreamGone = "gone"
	// StreamPing is loom's heartbeat, sent every 20 s.
	StreamPing = "ping"
	// StreamBye is loom closing the stream on purpose.
	StreamBye = "bye"
)

const (
	// StreamHeaderTimeout bounds the wait for the stream's response headers.
	StreamHeaderTimeout = 15 * time.Second
	// StreamIdleTimeout is how long the stream may stay silent before Stream
	// gives up on it: more than three of loom's 20 s pings.
	StreamIdleTimeout = 70 * time.Second

	// streamPath is the stream's route. The path is loom's to name; a
	// different one is changed here alone.
	streamPath = "/integration/stream"
)

// ErrStreamUnsupported is loom answering 404 to the stream: it is too old to
// serve it. It is not ErrNotFound, which means a session is missing.
var ErrStreamUnsupported = errors.New("loom serves no integration stream")

// StreamSession is one session as the stream carries it: its loom ID and the
// state Weaver stores.
type StreamSession struct {
	ID    int64
	State SessionState
}

// StreamEvent is one decoded event of the stream. Sessions holds every
// session of a snapshot, or the one session of a session event; Session is
// the ID a turns or gone event names.
type StreamEvent struct {
	Kind     string
	Sessions []StreamSession
	Session  int64
}

// Stream opens loom's integration stream and calls onEvent, on the calling
// goroutine, for each event in order until the stream ends. A bye event or a
// clean end of the stream returns nil. A cancelled ctx returns ctx.Err(). A
// stream silent for the client's idle timeout, or a read that fails, is
// ErrUnreachable; a 404 is ErrStreamUnsupported, a 401 ErrUnauthorized and a
// 503, which loom answers while it is full or stopping, ErrUnreachable. Events
// of an unknown name and data that does not decode are skipped.
func (c *Client) Stream(ctx context.Context, onEvent func(StreamEvent)) error {
	reqCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, c.baseURL+"/api/v1"+streamPath, nil)
	if err != nil {
		return fmt.Errorf("building loom request GET %s: %w", streamPath, err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "text/event-stream")
	resp, err := c.streamHTTP.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%w: GET %s: %v", ErrUnreachable, streamPath, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if resp.StatusCode == http.StatusNotFound {
			return ErrStreamUnsupported
		}
		return statusError(http.MethodGet, streamPath, resp.StatusCode, nil)
	}

	var silent atomic.Bool
	idle := time.AfterFunc(c.streamIdle, func() {
		silent.Store(true)
		cancel()
	})
	defer idle.Stop()

	sc := bufio.NewScanner(&idleReader{r: resp.Body, idle: idle, d: c.streamIdle})
	sc.Buffer(make([]byte, 0, 64<<10), maxBody)
	var event string
	var data []string
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "":
			name := event
			payload := strings.Join(data, "\n")
			event, data = "", nil
			if name == "" {
				continue
			}
			if decoded, ok := decodeStreamEvent(ctx, name, payload); ok {
				onEvent(decoded)
				if decoded.Kind == StreamBye {
					return nil
				}
			}
		case strings.HasPrefix(line, ":"):
			// An SSE comment.
		case strings.HasPrefix(line, "event:"):
			event = strings.TrimPrefix(strings.TrimPrefix(line, "event:"), " ")
		case strings.HasPrefix(line, "data:"):
			data = append(data, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		}
	}
	// The watchdog and the caller both end the read by cancelling reqCtx, so
	// the watchdog's flag tells them apart.
	switch {
	case silent.Load():
		return fmt.Errorf("%w: loom's stream went silent", ErrUnreachable)
	case ctx.Err() != nil:
		return ctx.Err()
	case sc.Err() != nil:
		return fmt.Errorf("%w: reading GET %s: %v", ErrUnreachable, streamPath, sc.Err())
	}
	return nil
}

// idleReader resets the stream's watchdog on every read that returns bytes.
type idleReader struct {
	r    io.Reader
	idle *time.Timer
	d    time.Duration
}

func (i *idleReader) Read(p []byte) (int, error) {
	n, err := i.r.Read(p)
	if n > 0 {
		i.idle.Reset(i.d)
	}
	return n, err
}

// streamSessionFrame is a session object as snapshot and session events wrap it.
type streamSessionFrame struct {
	Session json.RawMessage `json:"session"`
}

// decodeStreamEvent decodes one frame. It reports false for an event of an
// unknown name and for data that does not decode, logging the latter by event
// name alone.
func decodeStreamEvent(ctx context.Context, name, payload string) (StreamEvent, bool) {
	switch name {
	case StreamPing, StreamBye:
		return StreamEvent{Kind: name}, true
	case StreamSnapshot:
		var body struct {
			Sessions []streamSessionFrame `json:"sessions"`
		}
		if err := json.Unmarshal([]byte(payload), &body); err != nil {
			return skipStreamEvent(ctx, name)
		}
		out := StreamEvent{Kind: name, Sessions: make([]StreamSession, 0, len(body.Sessions))}
		for _, f := range body.Sessions {
			id, state, err := decodeSessionState(ctx, f.Session)
			if err != nil || id == 0 {
				return skipStreamEvent(ctx, name)
			}
			out.Sessions = append(out.Sessions, StreamSession{ID: id, State: state})
		}
		return out, true
	case StreamSessionChanged:
		var body streamSessionFrame
		if err := json.Unmarshal([]byte(payload), &body); err != nil {
			return skipStreamEvent(ctx, name)
		}
		id, state, err := decodeSessionState(ctx, body.Session)
		if err != nil || id == 0 {
			return skipStreamEvent(ctx, name)
		}
		return StreamEvent{Kind: name, Sessions: []StreamSession{{ID: id, State: state}}}, true
	case StreamTurns, StreamGone:
		var body struct {
			Session int64 `json:"session"`
		}
		if err := json.Unmarshal([]byte(payload), &body); err != nil {
			return skipStreamEvent(ctx, name)
		}
		return StreamEvent{Kind: name, Session: body.Session}, true
	}
	return StreamEvent{}, false
}

func skipStreamEvent(ctx context.Context, name string) (StreamEvent, bool) {
	log.Ctx(ctx).Warn().Str("event", name).Msg("loom sent a stream event that could not be decoded; skipping it")
	return StreamEvent{}, false
}
