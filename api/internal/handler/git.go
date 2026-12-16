package handler

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/middleware"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
	"github.com/aidan-bailey/weaver/internal/vcs/gitmirror"
)

// gitService is the part of *service.GitService the handler uses.
type gitService interface {
	Authenticate(ctx context.Context, authorization string) (*model.AuthInfo, error)
	Open(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, name string, push bool) error
	Serve(ctx context.Context, req gitmirror.ServeRequest) error
}

// GitHandlerOptions are the limits of the git routes. A zero value takes the
// default: 30 minutes, 32 MiB for an upload-pack body and
// gitmirror.DefaultPushMaxBytes for a push.
type GitHandlerOptions struct {
	Timeout        time.Duration // the deadline of one request, read and write
	UploadMaxBytes int64         // the largest upload-pack body, decompressed
	PushMaxBytes   int64         // the largest receive-pack body, decompressed
}

// GitHandler speaks git's smart HTTP protocol for Weaver's hosted copies:
// /git/{repoId}/{name}.git/info/refs, /git-upload-pack and /git-receive-pack.
// The service decides who may and runs git; the handler owns the protocol's
// framing and the plain-text answers a git client reads.
type GitHandler struct {
	svc     gitService
	limiter *middleware.FailureLimiter
	opts    GitHandlerOptions
}

// NewGitHandler creates a GitHandler. limiter counts the requests whose
// credential was refused.
func NewGitHandler(svc gitService, limiter *middleware.FailureLimiter, o GitHandlerOptions) *GitHandler {
	if o.Timeout <= 0 {
		o.Timeout = 30 * time.Minute
	}
	if o.UploadMaxBytes <= 0 {
		o.UploadMaxBytes = 32 << 20
	}
	if o.PushMaxBytes <= 0 {
		o.PushMaxBytes = gitmirror.DefaultPushMaxBytes
	}
	return &GitHandler{svc: svc, limiter: limiter, opts: o}
}

// Routes mounts the three routes on r, which is mounted at
// /git/{repoId}/{name}.
func (h *GitHandler) Routes(r chi.Router) {
	r.Get("/info/refs", h.InfoRefs)
	r.With(middleware.MaxBodySize(h.opts.UploadMaxBytes)).Post("/git-upload-pack", h.UploadPack)
	r.With(middleware.MaxBodySize(h.opts.PushMaxBytes)).Post("/git-receive-pack", h.ReceivePack)
}

const gitChallenge = `Basic realm="Weaver"`

// InfoRefs answers GET info/refs?service=git-upload-pack|git-receive-pack with
// the service's ref advertisement.
func (h *GitHandler) InfoRefs(w http.ResponseWriter, r *http.Request) {
	values, present := r.URL.Query()["service"]
	if !present {
		writeGitText(w, http.StatusForbidden, "the dumb HTTP protocol is not supported")
		return
	}
	var svcName string
	switch values[0] {
	case "git-upload-pack":
		svcName = gitmirror.ServiceUploadPack
	case "git-receive-pack":
		svcName = gitmirror.ServiceReceivePack
	default:
		writeGitText(w, http.StatusNotFound, "not found")
		return
	}
	h.serve(w, r, svcName, true, h.opts.UploadMaxBytes)
}

// UploadPack answers POST git-upload-pack (clone and fetch).
func (h *GitHandler) UploadPack(w http.ResponseWriter, r *http.Request) {
	h.serve(w, r, gitmirror.ServiceUploadPack, false, h.opts.UploadMaxBytes)
}

// ReceivePack answers POST git-receive-pack (push).
func (h *GitHandler) ReceivePack(w http.ResponseWriter, r *http.Request) {
	h.serve(w, r, gitmirror.ServiceReceivePack, false, h.opts.PushMaxBytes)
}

// serve is the one path of all three routes: parse, rate-limit, authenticate,
// authorize, lift the deadlines, run git.
func (h *GitHandler) serve(w http.ResponseWriter, r *http.Request, svcName string, advertise bool, maxBody int64) {
	repoID, err := uuid.Parse(chi.URLParam(r, "repoId"))
	if err != nil {
		writeGitText(w, http.StatusNotFound, "not found")
		return
	}
	name, ok := repoNameFromParam(r)
	if !ok {
		writeGitText(w, http.StatusNotFound, "not found")
		return
	}

	// A POST is what git sends and a browser form cannot: a ref delete needs
	// no pack, so a cross-site form post could otherwise reach receive-pack
	// on credentials the browser cached. It is refused before anything else.
	if !advertise && !isGitRequestType(r.Header.Get("Content-Type"), svcName) {
		writeGitText(w, http.StatusUnsupportedMediaType, "unsupported media type")
		return
	}

	info, limited, err := h.authenticate(r)
	if limited {
		w.Header().Set("Retry-After", "60")
		writeGitText(w, http.StatusTooManyRequests, "too many failed attempts, try again later")
		return
	}
	if err != nil {
		writeGitError(r.Context(), w, err, false)
		return
	}
	// The server log records who made the request; a refused credential
	// recorded nobody.
	middleware.NoteAuth(r.Context(), info)
	push := svcName == gitmirror.ServiceReceivePack
	if err := h.svc.Open(r.Context(), info, repoID, name, push); err != nil {
		writeGitError(r.Context(), w, err, false)
		return
	}

	if !advertise && r.ContentLength > maxBody {
		writeGitText(w, http.StatusRequestEntityTooLarge, "request body too large")
		return
	}

	// A clone or push outlives the server's 120 s deadlines.
	rc := http.NewResponseController(w)
	deadline := time.Now().Add(h.opts.Timeout)
	setConnDeadlines(r.Context(), rc, deadline)
	// Whenever the handler is done, however it ends, the connection is left
	// with a deadline: net/http drains an unread body after the handler
	// returns, and a client that stalls must not hold the connection for it.
	settle := func() {
		d := time.Now().Add(settleDeadline)
		if deadline.Before(d) {
			d = deadline
		}
		setConnDeadlines(r.Context(), rc, d)
	}
	defer settle()
	if !advertise {
		// git answers (ACK ... common) while it is still reading the request;
		// without full duplex, net/http drains the unread body at the first
		// write and git loses what it took. This is safe because stopStreams
		// below leaves no read in flight when the handler returns.
		if err := rc.EnableFullDuplex(); err != nil && !errors.Is(err, http.ErrNotSupported) {
			log.Ctx(r.Context()).Warn().Err(err).Msg("git: enabling full duplex failed")
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), h.opts.Timeout)
	defer cancel()

	req := gitmirror.ServeRequest{RepoID: repoID, Service: svcName, AdvertiseRefs: advertise}
	if svcName == gitmirror.ServiceUploadPack {
		req.Protocol = gitmirror.CleanProtocol(r.Header.Get("Git-Protocol"))
	}

	kind := "result"
	var prefix []byte
	if advertise {
		kind = "advertisement"
		if !(svcName == gitmirror.ServiceUploadPack && gitmirror.IsProtocolV2(req.Protocol)) {
			prefix = pktLine("# service=git-"+svcName+"\n", true)
		}
	}
	out := &gitResponse{w: w, rc: rc, prefix: prefix}
	var body *cappedBody
	if !advertise {
		body, err = newCappedBody(r, maxBody, &out.mu)
		if err != nil {
			writeGitText(w, http.StatusBadRequest, "invalid request body")
			return
		}
		if body == nil {
			writeGitText(w, http.StatusUnsupportedMediaType, "unsupported content encoding")
			return
		}
		req.In = body
	}
	w.Header().Set("Content-Type", "application/x-git-"+svcName+"-"+kind)
	w.Header().Set("Cache-Control", "no-cache")
	req.Out = out

	serveErr := h.svc.Serve(ctx, req)

	// git's pipes are fed and drained by goroutines that can outlive Serve
	// (a child holding a pipe past the kill); neither may touch the
	// connection once this handler has returned.
	guards := []*guard{&out.guard}
	if body != nil {
		guards = append(guards, &body.guard)
	}
	stopStreams(func() {
		setConnDeadlines(r.Context(), rc, time.Now())
	}, settle, guards...)

	if serveErr != nil {
		if !out.started && body != nil && body.exceeded.Load() {
			writeGitText(w, http.StatusRequestEntityTooLarge, "request body too large")
			return
		}
		writeGitError(r.Context(), w, serveErr, out.started)
	}
}

// authenticate returns the caller r's credentials name. A presented
// credential is checked on a token the limiter holds for the check, so that
// requests arriving together cannot each get a guess past the burst: limited
// is true when the address's tokens are spent (one that finds them all held
// by other checks waits for one to end), and only a refused credential spends
// the token; any other end of the check gives it back. A request with
// no credentials is not counted at all: git's first request carries none.
func (h *GitHandler) authenticate(r *http.Request) (info *model.AuthInfo, limited bool, err error) {
	authorization := r.Header.Get("Authorization")
	if authorization == "" {
		info, err = h.svc.Authenticate(r.Context(), authorization)
		return info, false, err
	}
	end, ok := h.limiter.Reserve(r)
	if !ok {
		return nil, true, nil
	}
	refused := false
	defer func() { end(refused) }()
	info, err = h.svc.Authenticate(r.Context(), authorization)
	var ge *service.GitError
	refused = errors.As(err, &ge) && ge.BadKey
	return info, false, err
}

// settleDeadline is how long, at most, the connection may take to finish a
// request after the handler is done with it.
const settleDeadline = 10 * time.Second

// setConnDeadlines sets the connection's read and write deadlines. A
// response writer that cannot (a test recorder) is left alone; any other
// failure is logged and the request carries on. A client that hung up leaves
// a closed connection and a done context, which every call after it fails on:
// that is logged at debug, the rest as a warning.
func setConnDeadlines(ctx context.Context, rc *http.ResponseController, t time.Time) {
	for name, set := range map[string]func(time.Time) error{"read": rc.SetReadDeadline, "write": rc.SetWriteDeadline} {
		err := set(t)
		if err == nil || errors.Is(err, http.ErrNotSupported) {
			continue
		}
		ev := log.Ctx(ctx).Warn()
		if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
			ev = log.Ctx(ctx).Debug()
		}
		ev.Err(err).Str("deadline", name).Msg("git: setting a connection deadline failed")
	}
}

// isGitRequestType reports whether contentType is the media type a git client
// sends with a POST to service: application/x-git-<service>-request, with no
// parameters (git sends none). The comparison ignores case.
func isGitRequestType(contentType, service string) bool {
	mt, params, err := mime.ParseMediaType(contentType)
	return err == nil && len(params) == 0 && mt == "application/x-git-"+service+"-request"
}

// repoNameFromParam returns the {name} segment without its .git suffix. chi
// hands back the escaped segment when the request carries a RawPath, so it is
// unescaped then.
func repoNameFromParam(r *http.Request) (string, bool) {
	seg := chi.URLParam(r, "name")
	if r.URL.RawPath != "" {
		unescaped, err := url.PathUnescape(seg)
		if err != nil {
			return "", false
		}
		seg = unescaped
	}
	name, ok := strings.CutSuffix(seg, ".git")
	if !ok || name == "" {
		return "", false
	}
	return name, true
}

// pktLine frames s as a pkt-line, followed by a flush-pkt when flush is set.
func pktLine(s string, flush bool) []byte {
	b := fmt.Appendf(nil, "%04x%s", len(s)+4, s)
	if flush {
		b = append(b, "0000"...)
	}
	return b
}

// writeGitText answers in plain text, the one format a git client shows.
func writeGitText(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, msg+"\n")
}

// writeGitError answers err as the git client should read it. A
// *service.GitError carries its own status and message; anything else is
// logged (it can hold git's stderr, which a client never sees) and answered
// 500. After the response has started there is nothing left to send, so the
// error is only logged.
func writeGitError(ctx context.Context, w http.ResponseWriter, err error, started bool) {
	var ge *service.GitError
	isGit := errors.As(err, &ge)
	if started || !isGit {
		ev := log.Ctx(ctx).Error()
		if errors.Is(err, context.Canceled) {
			ev = log.Ctx(ctx).Debug() // the client went away: nothing failed
		}
		ev.Err(err).Bool("response_started", started).Msg("git request failed")
	}
	if started {
		return
	}
	if !isGit {
		writeGitText(w, http.StatusInternalServerError, "internal error")
		return
	}
	if ge.Challenge {
		w.Header().Set("WWW-Authenticate", gitChallenge)
	}
	if ge.Status == http.StatusServiceUnavailable {
		w.Header().Set("Retry-After", "5")
	}
	writeGitText(w, ge.Status, ge.Message)
}

// guard serialises the calls of one stream between git and the connection
// and lets the handler end them. Its mutex is held for the length of a call.
type guard struct {
	mu     sync.Mutex
	closed atomic.Bool
}

// stopStreams ends the streams, which git's goroutines may still be using
// when Serve returns (a child holding a pipe past the kill): from here on
// their calls fail, and a call blocked on a client that stopped reading or
// sending is cut short with unblock (the deadlines in the past) and waited
// for before restore puts the deadlines back. Nothing touches the connection
// after the handler returns, and what the streams recorded is safe to read.
func stopStreams(unblock, restore func(), streams ...*guard) {
	for _, g := range streams {
		g.closed.Store(true)
	}
	idle := true
	for _, g := range streams {
		if g.mu.TryLock() {
			g.mu.Unlock()
		} else {
			idle = false
		}
	}
	if idle {
		return
	}
	unblock()
	for _, g := range streams {
		g.mu.Lock()
		g.mu.Unlock()
	}
	restore()
}

var errGitStreamClosed = errors.New("git stream closed")

// gitResponse is git's stdout as the response body. It writes the pending
// prefix just before git's first byte, so a request git fails before it
// answers can still get an error status, and it flushes after each write so a
// clone streams.
type gitResponse struct {
	guard
	w       http.ResponseWriter
	rc      *http.ResponseController
	prefix  []byte
	started bool
}

func (g *gitResponse) Write(p []byte) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed.Load() {
		return 0, errGitStreamClosed
	}
	g.started = true
	if g.prefix != nil {
		prefix := g.prefix
		g.prefix = nil
		if _, err := g.w.Write(prefix); err != nil {
			return 0, err
		}
	}
	n, err := g.w.Write(p)
	if err != nil {
		return n, err
	}
	if err := g.rc.Flush(); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return n, err
	}
	return n, nil
}

// errBodyTooLarge is what a read fails with past the cap.
var errBodyTooLarge = errors.New("request body too large")

// cappedBody is a request body, gunzipped when the client said so, that fails
// past a cap on the bytes git would read and remembers it did.
type cappedBody struct {
	guard
	r        io.Reader
	exceeded atomic.Bool
}

func (c *cappedBody) Read(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed.Load() {
		return 0, errGitStreamClosed
	}
	return c.r.Read(p)
}

// newCappedBody returns r's body for git, with at most limit bytes of it,
// decompressed. It returns (nil, nil) for a content encoding other than gzip
// and identity, and an error for a body that is not the gzip it claims.
//
// Bytes are counted here, below middleware.MaxBodySize's own count, so that
// reads never take it past its limit: when they do, http.MaxBytesReader
// edits the response from the reading goroutine, which races with git's
// output being written. The one read that can tell an oversize body from one
// that ends at the limit takes writeMu, so it cannot overlap a write.
func newCappedBody(r *http.Request, limit int64, writeMu *sync.Mutex) (*cappedBody, error) {
	c := &cappedBody{}
	raw := &capLayer{r: r.Body, left: limit, exceeded: &c.exceeded, probeMu: writeMu}
	switch strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Encoding"))) {
	case "", "identity":
		c.r = raw
	case "gzip", "x-gzip":
		zr, err := gzip.NewReader(raw)
		if err != nil {
			return nil, err
		}
		c.r = &capLayer{r: zr, left: limit, exceeded: &c.exceeded}
	default:
		return nil, nil
	}
	return c, nil
}

// capLayer passes through at most left bytes of r and then fails.
type capLayer struct {
	r        io.Reader
	left     int64
	exceeded *atomic.Bool
	probeMu  *sync.Mutex // held while probing r past the cap, when set
}

func (l *capLayer) Read(p []byte) (int, error) {
	if l.left <= 0 {
		// At the cap: one more byte means the body is over it, none means
		// it ended exactly there.
		if l.probeMu != nil {
			l.probeMu.Lock()
			defer l.probeMu.Unlock()
		}
		var one [1]byte
		n, err := l.r.Read(one[:])
		if n > 0 {
			l.exceeded.Store(true)
			return 0, errBodyTooLarge
		}
		l.note(err)
		return 0, err
	}
	if int64(len(p)) > l.left {
		p = p[:l.left]
	}
	n, err := l.r.Read(p)
	l.left -= int64(n)
	l.note(err)
	return n, err
}

// note records a read error that says the body was over a cap lower down.
func (l *capLayer) note(err error) {
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) || errors.Is(err, errBodyTooLarge) {
		l.exceeded.Store(true)
	}
}
