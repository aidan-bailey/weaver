package serenaclient

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"sync"
)

// errResponseTooLarge ends a body read that passed maxResponseBytes.
var errResponseTooLarge = errors.New("response passes the read cap")

// failure is the first response a call got that was neither 200 nor 202.
type failure struct {
	status int
	body   []byte // up to maxErrorBody bytes
}

// recorder is the http.RoundTripper under one call's MCP client. mcp-go turns
// any 404 into a "session terminated" error and keeps no response headers, so
// the call reads what the supervisor said from what the recorder saw, never
// from mcp-go's errors.
//
// It also sends the bearer token on every request: mcp-go's own headers miss
// the DELETE that ends a session, which the supervisor would then refuse.
type recorder struct {
	base  http.RoundTripper
	token string

	mu       sync.Mutex
	commit   string   // X-Weaver-Commit of the latest 200 or 202 response
	failure  *failure // the first response that was neither
	tooLarge bool     // a body read passed maxResponseBytes
}

func newRecorder(base http.RoundTripper, token string) *recorder {
	if base == nil {
		base = http.DefaultTransport
	}
	return &recorder{base: base, token: token}
}

func (r *recorder) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set("Authorization", "Bearer "+r.token)
	resp, err := r.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	switch resp.StatusCode {
	case http.StatusOK, http.StatusAccepted:
		r.mu.Lock()
		r.commit = resp.Header.Get(commitHeader)
		r.mu.Unlock()
		resp.Body = &cappedBody{ReadCloser: resp.Body, rec: r}
	default:
		// Keep the start of the body for the call, and hand mcp-go all of it.
		head, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
		r.mu.Lock()
		if r.failure == nil {
			r.failure = &failure{status: resp.StatusCode, body: head}
		}
		r.mu.Unlock()
		resp.Body = &replayBody{Reader: io.MultiReader(bytes.NewReader(head), resp.Body), closer: resp.Body}
	}
	return resp, nil
}

// snapshot returns what the recorder has seen so far.
func (r *recorder) snapshot() (commit string, f *failure, tooLarge bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.commit, r.failure, r.tooLarge
}

type replayBody struct {
	io.Reader
	closer io.Closer
}

func (b *replayBody) Close() error { return b.closer.Close() }

// cappedBody fails the read that would pass maxResponseBytes in all.
type cappedBody struct {
	io.ReadCloser
	rec  *recorder
	read int
}

func (b *cappedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.read += n
	if b.read > maxResponseBytes {
		b.rec.mu.Lock()
		b.rec.tooLarge = true
		b.rec.mu.Unlock()
		return n - (b.read - maxResponseBytes), errResponseTooLarge
	}
	return n, err
}
