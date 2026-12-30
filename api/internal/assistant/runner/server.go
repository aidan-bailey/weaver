package runner

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/assistant"
)

const maxTurnBody = 1 << 20

type runnerServer struct {
	m         *Manager
	token     string
	heartbeat time.Duration
	status    func(context.Context) assistant.Status
}

// NewServer serves the runner's HTTP API to the Weaver API, every route
// behind the bearer token.
func NewServer(m *Manager, token string, heartbeat time.Duration, status func(context.Context) assistant.Status) http.Handler {
	s := &runnerServer{m: m, token: token, heartbeat: heartbeat, status: status}
	r := chi.NewRouter()
	r.Use(s.auth)
	r.Get("/v1/status", s.getStatus)
	r.Get("/v1/conversations", s.live)
	r.Route("/v1/conversations/{conv}", func(r chi.Router) {
		r.Post("/turns", s.turn)
		r.Get("/events", s.events)
		r.Get("/lines/{line}", s.line)
		r.Post("/approvals/{approval}", s.answer)
		r.Post("/interrupt", s.interrupt)
		r.Delete("/", s.stop)
	})
	return r
}

func (s *runnerServer) auth(next http.Handler) http.Handler {
	want := []byte("Bearer " + s.token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := []byte(r.Header.Get("Authorization"))
		if s.token == "" || subtle.ConstantTimeCompare(got, want) != 1 {
			writeJSONError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeJSONError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}

func convParam(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "conv"))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "bad_conversation")
		return uuid.Nil, false
	}
	return id, true
}

func (s *runnerServer) getStatus(w http.ResponseWriter, r *http.Request) {
	st := s.status(r.Context())
	st.Model, st.Effort = s.m.cfg.Model, s.m.cfg.Effort
	st.APIKeySet = s.m.cfg.APIKey != ""
	st.Context7KeySet = s.m.cfg.Context7Key != ""
	st.ToolSets = assistant.ToolSetNames()
	st.Steer = true
	writeJSON(w, http.StatusOK, st)
}

func (s *runnerServer) live(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.m.Live())
}

func (s *runnerServer) turn(w http.ResponseWriter, r *http.Request) {
	conv, ok := convParam(w, r)
	if !ok {
		return
	}
	var req assistant.TurnRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, maxTurnBody)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "bad_body")
		return
	}
	// Both become claude's argv: check them here, whatever the caller checked.
	if req.Model != "" && !assistant.ValidModel(req.Model) {
		writeJSONError(w, http.StatusBadRequest, "bad_model")
		return
	}
	if req.Effort != "" && !assistant.ValidEffort(req.Effort) {
		writeJSONError(w, http.StatusBadRequest, "bad_effort")
		return
	}
	if req.Auth != "" && !assistant.ValidAuth(req.Auth) {
		writeJSONError(w, http.StatusBadRequest, "bad_auth")
		return
	}
	// Claude Code reports a line by its uuid. A line whose id it ignored would
	// leave the chat busy, so only the plain form of a UUID goes through.
	if id, err := uuid.Parse(req.LineID); req.LineID != "" && (err != nil || id.String() != req.LineID) {
		writeJSONError(w, http.StatusBadRequest, "bad_body")
		return
	}
	acc, err := s.m.Send(r.Context(), conv, req)
	switch {
	case errors.Is(err, ErrTurnInFlight):
		writeJSONError(w, http.StatusConflict, "turn_in_flight")
	case errors.Is(err, ErrNoConversation):
		writeJSONError(w, http.StatusNotFound, "no_conversation")
	case errors.Is(err, ErrKeyRequired):
		writeJSONError(w, http.StatusConflict, "key_required")
	case errors.Is(err, ErrAPIKeyMissing):
		writeJSONError(w, http.StatusConflict, "api_key_missing")
	case errors.Is(err, assistant.ErrUnknownToolSet):
		// The API names only sets it knows, so this is an API and a runner on
		// different releases; the line says which side to update.
		log.Ctx(r.Context()).Warn().Str("tool_set", req.ToolSet).Msg("refusing a turn for a tool set this runner does not know")
		writeJSONError(w, http.StatusBadRequest, "unknown_toolset")
	case err != nil:
		log.Ctx(r.Context()).Error().Err(err).Msg("starting an assistant turn")
		writeJSONError(w, http.StatusInternalServerError, "internal")
	default:
		writeJSON(w, http.StatusAccepted, acc)
	}
}

// line answers what became of one line of a chat.
func (s *runnerServer) line(w http.ResponseWriter, r *http.Request) {
	conv, ok := convParam(w, r)
	if !ok {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "line"))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "bad_line")
		return
	}
	ans, err := s.m.Line(r.Context(), conv, id.String())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal")
		return
	}
	writeJSON(w, http.StatusOK, ans)
}

func writeEvent(w io.Writer, ev assistant.Event) error {
	b, err := json.Marshal(ev)
	if err != nil {
		return fmt.Errorf("encoding event: %w", err)
	}
	_, err = fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", ev.Seq, ev.Type, b)
	return err
}

func (s *runnerServer) events(w http.ResponseWriter, r *http.Request) {
	conv, ok := convParam(w, r)
	if !ok {
		return
	}
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	backlog, live, cancel, err := s.m.Subscribe(r.Context(), conv, after)
	if errors.Is(err, ErrNoConversation) {
		writeJSONError(w, http.StatusNotFound, "no_conversation")
		return
	}
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal")
		return
	}
	defer cancel()
	rc := http.NewResponseController(w)
	// The stream outlives the server's WriteTimeout; heartbeats keep proxies open.
	_ = rc.SetWriteDeadline(time.Time{})
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	for _, ev := range backlog {
		if writeEvent(w, ev) != nil {
			return
		}
	}
	_ = rc.Flush()
	tick := time.NewTicker(s.heartbeat)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case ev, open := <-live:
			if !open || writeEvent(w, ev) != nil {
				return
			}
		case <-tick.C:
			if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
				return
			}
		}
		if rc.Flush() != nil {
			return
		}
	}
}

func (s *runnerServer) answer(w http.ResponseWriter, r *http.Request) {
	conv, ok := convParam(w, r)
	if !ok {
		return
	}
	var a assistant.ApprovalAnswer
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&a); err != nil {
		writeJSONError(w, http.StatusBadRequest, "bad_body")
		return
	}
	if err := s.m.Answer(r.Context(), conv, chi.URLParam(r, "approval"), a); err != nil {
		writeJSONError(w, http.StatusConflict, "approval_gone")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *runnerServer) interrupt(w http.ResponseWriter, r *http.Request) {
	conv, ok := convParam(w, r)
	if !ok {
		return
	}
	var req assistant.InterruptRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "bad_body")
		return
	}
	res, err := s.m.Interrupt(r.Context(), conv, req.CancelQueued)
	if err != nil { // the caller has gone
		log.Ctx(r.Context()).Warn().Err(err).Msg("stopping an assistant turn")
		writeJSONError(w, http.StatusInternalServerError, "internal")
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *runnerServer) stop(w http.ResponseWriter, r *http.Request) {
	conv, ok := convParam(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	if err := s.m.Stop(ctx, conv); err != nil {
		log.Ctx(r.Context()).Warn().Err(err).Msg("stopping an assistant conversation")
	}
	w.WriteHeader(http.StatusNoContent)
}
