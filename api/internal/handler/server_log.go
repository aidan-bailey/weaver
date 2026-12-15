package handler

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
)

// PathLogs is the route segment of the server activity log, under /admin and
// under /namespaces/{slug}. The Logging middleware's skip list
// (skipActivity) names the resulting route patterns, so the log's own reads
// are not recorded.
const PathLogs = "logs"

// serverLogQueryMax is the longest search text (q) a request may carry, in runes.
const serverLogQueryMax = 200

// ServerLogServicer is what ServerLogHandler needs from the service.
type ServerLogServicer interface {
	ListSystem(ctx context.Context, info *model.AuthInfo, f model.ServerLogFilter, namespace string) (*model.ServerLogPage, error)
	GetSystem(ctx context.Context, info *model.AuthInfo, id uuid.UUID) (*model.ServerLogEntry, error)
	Stats(ctx context.Context, info *model.AuthInfo) (model.ServerLogStats, error)
	ListNamespace(ctx context.Context, info *model.AuthInfo, slug string, f model.ServerLogFilter) (*model.ServerLogPage, error)
	GetNamespace(ctx context.Context, info *model.AuthInfo, slug string, id uuid.UUID) (*model.ServerLogEntry, error)
}

// ServerLogHandler serves the server activity log: the whole log to system
// administrators, a namespace's entries to its owners and administrators.
type ServerLogHandler struct{ svc ServerLogServicer }

// NewServerLogHandler creates a ServerLogHandler.
func NewServerLogHandler(svc ServerLogServicer) *ServerLogHandler {
	return &ServerLogHandler{svc: svc}
}

// ListSystem handles GET /api/v1/admin/logs
func (h *ServerLogHandler) ListSystem(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	f, ok := parseServerLogFilter(w, r.URL.Query())
	if !ok {
		return
	}
	page, err := h.svc.ListSystem(r.Context(), info, f, strings.TrimSpace(r.URL.Query().Get("namespace")))
	if err != nil {
		handleServerLogError(w, r, err, "failed to list the server log")
		return
	}
	writeServerLogPage(w, page)
}

// GetSystem handles GET /api/v1/admin/logs/{logId}
func (h *ServerLogHandler) GetSystem(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	id, ok := parseServerLogID(w, r)
	if !ok {
		return
	}
	entry, err := h.svc.GetSystem(r.Context(), info, id)
	if err != nil {
		handleServerLogError(w, r, err, "failed to get a server log entry")
		return
	}
	writeData(w, http.StatusOK, entry)
}

// Stats handles GET /api/v1/admin/logs/stats
func (h *ServerLogHandler) Stats(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	stats, err := h.svc.Stats(r.Context(), info)
	if err != nil {
		handleServerLogError(w, r, err, "failed to read the server log's stats")
		return
	}
	writeData(w, http.StatusOK, stats)
}

// ListNamespace handles GET /api/v1/namespaces/{slug}/logs. The namespace is
// the URL's slug alone; a namespace parameter in the query string is ignored.
func (h *ServerLogHandler) ListNamespace(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	f, ok := parseServerLogFilter(w, r.URL.Query())
	if !ok {
		return
	}
	page, err := h.svc.ListNamespace(r.Context(), info, chi.URLParam(r, "slug"), f)
	if err != nil {
		handleServerLogError(w, r, err, "failed to list a namespace's server log")
		return
	}
	writeServerLogPage(w, page)
}

// GetNamespace handles GET /api/v1/namespaces/{slug}/logs/{logId}
func (h *ServerLogHandler) GetNamespace(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	id, ok := parseServerLogID(w, r)
	if !ok {
		return
	}
	entry, err := h.svc.GetNamespace(r.Context(), info, chi.URLParam(r, "slug"), id)
	if err != nil {
		handleServerLogError(w, r, err, "failed to get a namespace's server log entry")
		return
	}
	writeData(w, http.StatusOK, entry)
}

// writeServerLogPage writes a listing: no entry carries its metadata, and the
// cursor is the last entry's ID while more follow.
func writeServerLogPage(w http.ResponseWriter, page *model.ServerLogPage) {
	entries := make([]model.ServerLogEntry, len(page.Entries))
	for i, e := range page.Entries {
		e.Metadata = nil
		entries[i] = e
	}
	cursor := ""
	if page.HasMore && len(entries) > 0 {
		cursor = entries[len(entries)-1].ID.String()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"data": entries,
		"meta": map[string]any{"cursor": cursor, "has_more": page.HasMore},
	})
}

func parseServerLogID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "logId"))
	if err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid log entry ID")
		return uuid.Nil, false
	}
	return id, true
}

var (
	serverLogKinds      = []string{model.ServerLogKindAPI, model.ServerLogKindAction, model.ServerLogKindTask}
	serverLogActorTypes = []string{
		model.ServerLogActorUser, model.ServerLogActorAPIKey, model.ServerLogActorSystemKey,
		model.ServerLogActorAgentSession, model.ServerLogActorAssistant, model.ServerLogActorSystem,
		model.ServerLogActorAnonymous,
	}
	serverLogOutcomes      = []string{model.ServerLogOutcomeOK, model.ServerLogOutcomeError}
	serverLogStatusClasses = map[string]int{"2xx": 2, "3xx": 3, "4xx": 4, "5xx": 5}
)

// parseServerLogFilter reads the listing's query parameters. It writes the
// 400 and returns false when one is invalid. The namespace parameter is not
// read here: only the system endpoint honours it.
func parseServerLogFilter(w http.ResponseWriter, q url.Values) (model.ServerLogFilter, bool) {
	var f model.ServerLogFilter
	fail := func(msg string) (model.ServerLogFilter, bool) {
		writeError(w, http.StatusBadRequest, CodeValidationError, msg)
		return f, false
	}
	for _, p := range []struct {
		name string
		dst  **time.Time
	}{{"from", &f.From}, {"to", &f.To}} {
		if v := q.Get(p.name); v != "" {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				return fail("invalid " + p.name + " parameter, expected an RFC 3339 time")
			}
			t = t.UTC()
			*p.dst = &t
		}
	}
	if f.From != nil && f.To != nil && f.From.After(*f.To) {
		return fail("from must not be after to")
	}

	var ok bool
	if f.Kinds, ok = parseServerLogList(q.Get("kind"), serverLogKinds); !ok {
		return fail("invalid kind parameter")
	}
	if f.ActorTypes, ok = parseServerLogList(q.Get("actor_type"), serverLogActorTypes); !ok {
		return fail("invalid actor_type parameter")
	}
	if v := q.Get("status_class"); v != "" {
		for _, c := range strings.Split(v, ",") {
			class, known := serverLogStatusClasses[strings.TrimSpace(c)]
			if !known {
				return fail("invalid status_class parameter")
			}
			f.StatusClasses = append(f.StatusClasses, class)
		}
	}
	for _, p := range []struct {
		name string
		dst  **uuid.UUID
	}{{"user", &f.UserID}, {"key_id", &f.KeyID}, {"session_id", &f.SessionID}} {
		if v := q.Get(p.name); v != "" {
			id, err := uuid.Parse(v)
			if err != nil {
				return fail("invalid " + p.name + " parameter")
			}
			*p.dst = &id
		}
	}
	f.Method = strings.ToUpper(strings.TrimSpace(q.Get("method")))
	f.Q = strings.TrimSpace(q.Get("q"))
	if utf8.RuneCountInString(f.Q) > serverLogQueryMax {
		return fail("q is too long")
	}
	f.RequestID = strings.TrimSpace(q.Get("request_id"))
	// An entry stores its request ID as a canonical lower-case UUID, while the
	// X-Request-ID header keeps the client's spelling: match either.
	if id, err := uuid.Parse(f.RequestID); err == nil {
		f.RequestID = id.String()
	}
	f.Item = strings.TrimSpace(q.Get("item"))
	if v := q.Get("outcome"); v != "" {
		if !slices.Contains(serverLogOutcomes, v) {
			return fail("invalid outcome parameter")
		}
		f.Outcome = v
	}

	var msg string
	f.Cursor, f.Limit, msg = parseCursorLimit(q, model.MaxServerLogPageLimit)
	if msg != "" {
		return fail(msg)
	}
	if f.Limit == 0 {
		f.Limit = model.DefaultServerLogPageLimit
	}
	return f, true
}

// parseServerLogList splits a comma-separated parameter and checks each value
// against allowed. An empty parameter is no values.
func parseServerLogList(v string, allowed []string) ([]string, bool) {
	if v == "" {
		return nil, true
	}
	values := strings.Split(v, ",")
	for i, s := range values {
		values[i] = strings.TrimSpace(s)
		if !slices.Contains(allowed, values[i]) {
			return nil, false
		}
	}
	return values, true
}

func handleServerLogError(w http.ResponseWriter, r *http.Request, err error, logMsg string) {
	switch {
	case errors.Is(err, model.ErrNotFound):
		writeError(w, http.StatusNotFound, CodeNotFound, "not found")
	case errors.Is(err, model.ErrForbidden):
		writeError(w, http.StatusForbidden, CodeForbidden, "insufficient permissions")
	case errors.Is(err, model.ErrValidation):
		writeErrorFromService(w, http.StatusBadRequest, CodeValidationError, err)
	default:
		log.Ctx(r.Context()).Error().Err(err).Msg(logMsg)
		writeError(w, http.StatusInternalServerError, CodeInternalError, "internal server error")
	}
}
