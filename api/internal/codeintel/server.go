package codeintel

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"net/http/httputil"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

// commitHeader carries the commit an instance serves on every proxied
// response, so the caller can tell which version of the code answered.
const commitHeader = "X-Weaver-Commit"

// retryAfterSeconds is what a client is told to wait when an instance is not
// ready.
const retryAfterSeconds = 10

// Handler is the supervisor's HTTP API: /health (no auth), /status, and
// /repos/<id>/mcp, a reverse proxy to that repository's instance. Everything
// but /health needs the bearer token.
func (s *Supervisor) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", s.handleHealth)
	mux.Handle("/", s.authenticated(http.HandlerFunc(s.route)))
	return mux
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func (s *Supervisor) handleHealth(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	passed := s.passed
	s.mu.Unlock()
	if !passed {
		writeError(w, http.StatusServiceUnavailable, "starting")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// authenticated requires "Authorization: Bearer <token>". The comparison is
// constant-time, over digests so the token's length does not leak either. A
// supervisor without a token accepts nothing.
func (s *Supervisor) authenticated(next http.Handler) http.Handler {
	want := sha256.Sum256([]byte(s.cfg.Token))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		sum := sha256.Sum256([]byte(got))
		if !found || s.cfg.Token == "" || subtle.ConstantTimeCompare(sum[:], want[:]) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Supervisor) route(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/status":
		s.handleStatus(w, r)
	case strings.HasPrefix(r.URL.Path, "/repos/"):
		s.handleProxy(w, r)
	default:
		writeError(w, http.StatusNotFound, "not found")
	}
}

func (s *Supervisor) handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"repositories": s.Status()})
}

// handleProxy forwards /repos/<id>/mcp, exactly, to the repository's ready
// instance.
func (s *Supervisor) handleProxy(w http.ResponseWriter, r *http.Request) {
	idText, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/repos/"), "/")
	id, err := uuid.Parse(idText)
	if err != nil || id.String() != idText || rest != "mcp" {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	up := s.lookup(id)
	if !up.found {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if up.state != stateReady || up.port == 0 {
		w.Header().Set("Retry-After", strconv.Itoa(retryAfterSeconds))
		writeError(w, http.StatusServiceUnavailable, up.state)
		return
	}

	host := "127.0.0.1:" + strconv.Itoa(up.port)
	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme = "http"
			pr.Out.URL.Host = host
			pr.Out.URL.Path = "/mcp"
			pr.Out.URL.RawPath = ""
			pr.Out.Host = host
			// The supervisor's token is for the supervisor, not for Serena.
			pr.Out.Header.Del("Authorization")
		},
		ModifyResponse: func(resp *http.Response) error {
			resp.Header.Set(commitHeader, up.commit)
			return nil
		},
		// Server-sent events must reach the client as they are written.
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			log := s.repoLogger(id)
			log.Warn().Err(err).Msg("proxying to serena")
			s.proxyFailure(w, id, up.port)
		},
	}
	proxy.ServeHTTP(w, r)
}

// proxyFailure answers a call the instance on port did not answer, from the
// repository's record now rather than at the lookup. A stop changes the state
// or drops the instance before it stops the process, so a repository stopped
// in between answers as the lookup would have: 404, or 503 to retry; only an
// instance still served on that port is a 502.
func (s *Supervisor) proxyFailure(w http.ResponseWriter, id uuid.UUID, port int) {
	up := s.lookup(id)
	switch {
	case !up.found:
		writeError(w, http.StatusNotFound, "not found")
	case up.state != stateReady:
		w.Header().Set("Retry-After", strconv.Itoa(retryAfterSeconds))
		writeError(w, http.StatusServiceUnavailable, up.state)
	case up.port != port:
		// The instance now served started after this call's lookup. A 503
		// never names ready: the API reads only a not-ready state as one to
		// wait out.
		w.Header().Set("Retry-After", strconv.Itoa(retryAfterSeconds))
		writeError(w, http.StatusServiceUnavailable, stateStarting)
	default:
		writeError(w, http.StatusBadGateway, "the code intelligence instance did not answer")
	}
}
