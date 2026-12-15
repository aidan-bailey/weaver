package loom

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"
	"time"
)

// frame writes one SSE frame and flushes it.
func frame(w http.ResponseWriter, event, data string) {
	_, _ = w.Write([]byte("event: " + event + "\ndata: " + data + "\n\n"))
	w.(http.Flusher).Flush()
}

// streamServer serves handler at the stream's route and returns a Client for it.
func streamServer(t *testing.T, handler func(w http.ResponseWriter, r *http.Request)) *Client {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/integration/stream", handler)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return New(srv.URL, "secret")
}

func collect(events *[]StreamEvent) func(StreamEvent) {
	return func(e StreamEvent) { *events = append(*events, e) }
}

func TestStream_DecodesEvents(t *testing.T) {
	var auth, accept string
	c := streamServer(t, func(w http.ResponseWriter, r *http.Request) {
		auth, accept = r.Header.Get("Authorization"), r.Header.Get("Accept")
		w.Header().Set("Content-Type", "text/event-stream")
		frame(w, "snapshot", `{"build":"x","sessions":[{"session":{"id":7,"status":"Running","group":"working","wait":{"reason":""}},"turns":{"conversation":"c","end":10}}]}`)
		frame(w, "session", `{"session":{"id":7,"status":"Ready","group":"your_turn"},"turns":null}`)
		frame(w, "turns", `{"session":7,"conversation":"c","end":20}`)
		frame(w, "gone", `{"session":7}`)
		frame(w, "ping", `{}`)
		frame(w, "bye", `{}`)
	})
	var got []StreamEvent
	if err := c.Stream(context.Background(), collect(&got)); err != nil {
		t.Fatalf("Stream: %v", err)
	}
	want := []StreamEvent{
		{Kind: "snapshot", Sessions: []StreamSession{{ID: 7, State: SessionState{Status: "Running", Group: "working"}}}},
		{Kind: "session", Sessions: []StreamSession{{ID: 7, State: SessionState{Status: "Ready", Group: "your_turn"}}}},
		{Kind: "turns", Session: 7},
		{Kind: "gone", Session: 7},
		{Kind: "ping"},
		{Kind: "bye"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("events\n got %+v\nwant %+v", got, want)
	}
	if auth != "Bearer secret" || accept != "text/event-stream" {
		t.Fatalf("headers: Authorization %q, Accept %q", auth, accept)
	}
}

func TestStream_StatusMapping(t *testing.T) {
	cases := []struct {
		status int
		is     error
		isNot  error
	}{
		{http.StatusNotFound, ErrStreamUnsupported, ErrNotFound},
		{http.StatusUnauthorized, ErrUnauthorized, nil},
		{http.StatusServiceUnavailable, ErrUnreachable, nil},
	}
	for _, tc := range cases {
		c := streamServer(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(tc.status)
			_, _ = w.Write([]byte(`{"error":"no"}`))
		})
		err := c.Stream(context.Background(), func(StreamEvent) { t.Error("no event expected") })
		if !errors.Is(err, tc.is) {
			t.Errorf("status %d: got %v, want %v", tc.status, err, tc.is)
		}
		if tc.isNot != nil && errors.Is(err, tc.isNot) {
			t.Errorf("status %d: %v must not be %v", tc.status, err, tc.isNot)
		}
	}
}

func TestStream_EOFIsNil(t *testing.T) {
	c := streamServer(t, func(w http.ResponseWriter, _ *http.Request) {
		frame(w, "snapshot", `{"sessions":[]}`)
	})
	var got []StreamEvent
	if err := c.Stream(context.Background(), collect(&got)); err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if len(got) != 1 || got[0].Kind != StreamSnapshot {
		t.Fatalf("events %+v", got)
	}
}

func TestStream_ContextCancelReturnsCtxErr(t *testing.T) {
	c := streamServer(t, func(w http.ResponseWriter, r *http.Request) {
		frame(w, "snapshot", `{"sessions":[]}`)
		<-r.Context().Done()
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err := c.Stream(ctx, func(StreamEvent) { cancel() })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}
}

// TestStream_OutlivesDefaultTimeout is slow (DefaultTimeout + 1 s): it proves
// the stream is not cut by the 15 s timeout the other calls carry. -short
// skips it.
func TestStream_OutlivesDefaultTimeout(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: runs the stream past DefaultTimeout")
	}
	c := streamServer(t, func(w http.ResponseWriter, _ *http.Request) {
		end := time.Now().Add(DefaultTimeout + time.Second)
		for time.Now().Before(end) {
			frame(w, "ping", `{}`)
			time.Sleep(200 * time.Millisecond)
		}
		frame(w, "bye", `{}`)
	})
	var mu sync.Mutex
	var last string
	err := c.Stream(context.Background(), func(e StreamEvent) {
		mu.Lock()
		last = e.Kind
		mu.Unlock()
	})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if last != StreamBye {
		t.Fatalf("last event %q, want bye", last)
	}
}

func TestStream_SilenceIsUnreachable(t *testing.T) {
	c := streamServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	c.streamIdle = 300 * time.Millisecond
	done := make(chan error, 1)
	go func() { done <- c.Stream(context.Background(), func(StreamEvent) {}) }()
	select {
	case err := <-done:
		if !errors.Is(err, ErrUnreachable) {
			t.Fatalf("got %v, want ErrUnreachable", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Stream did not give up on a silent stream")
	}
}

func TestStream_UndecodableDataIsSkipped(t *testing.T) {
	c := streamServer(t, func(w http.ResponseWriter, _ *http.Request) {
		frame(w, "session", `not json`)
		frame(w, "mystery", `{}`)
		frame(w, "bye", `{}`)
	})
	var got []StreamEvent
	if err := c.Stream(context.Background(), collect(&got)); err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if len(got) != 1 || got[0].Kind != StreamBye {
		t.Fatalf("events %+v, want only bye", got)
	}
}
