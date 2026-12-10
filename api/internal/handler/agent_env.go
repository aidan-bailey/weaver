package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// AgentEnvHandler serves the agent environment variables of namespaces,
// projects and repositories. A secret's value is never in a response.
type AgentEnvHandler struct {
	env *service.AgentEnvService
}

// NewAgentEnvHandler creates a new AgentEnvHandler.
func NewAgentEnvHandler(s *service.AgentEnvService) *AgentEnvHandler {
	return &AgentEnvHandler{env: s}
}

// ScopeRoutes returns the routes of one owner scope, to mount at
// .../agent-env. The namespace and repository scopes read the chi params
// {slug} and {repoId} from the enclosing path, the project scope
// {projectKey} (its namespace is the one middleware.Namespace put in the
// context).
func (h *AgentEnvHandler) ScopeRoutes(scope string) func(chi.Router) {
	return func(r chi.Router) {
		r.Get("/", h.list(scope))
		r.Post("/", h.create(scope))
		r.Patch("/{name}", h.update(scope))
		r.Delete("/{name}", h.delete(scope))
	}
}

// DefaultsRoutes returns the routes of a repository's default names, to mount
// at .../repositories/{repoId}/agent-env-defaults.
func (h *AgentEnvHandler) DefaultsRoutes(r chi.Router) {
	r.Get("/", h.getDefaults)
	r.Put("/", h.setDefaults)
}

// agentEnvRequest is a variable on the wire. Create takes a name, a value and
// whether it is secret (default true); Update keeps a field that is omitted.
type agentEnvRequest struct {
	Name   *string `json:"name"`
	Value  *string `json:"value"`
	Secret *bool   `json:"secret"`
}

// agentEnvResponse omits the value of a secret.
type agentEnvResponse struct {
	Name      string    `json:"name"`
	Secret    bool      `json:"secret"`
	Value     *string   `json:"value,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func toAgentEnvResponse(v service.AgentEnvView) agentEnvResponse {
	return agentEnvResponse{Name: v.Name, Secret: v.Secret, Value: v.Value, CreatedAt: v.CreatedAt, UpdatedAt: v.UpdatedAt}
}

// request reads the caller and the owner a route points at, writing the
// response when either is unusable.
func (h *AgentEnvHandler) request(w http.ResponseWriter, r *http.Request, scope string) (*model.AuthInfo, service.AgentEnvScopeRef, bool) {
	ref := service.AgentEnvScopeRef{
		Scope:      scope,
		Namespace:  chi.URLParam(r, "slug"),
		ProjectKey: chi.URLParam(r, "projectKey"),
	}
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return nil, ref, false
	}
	if scope == model.AgentEnvScopeRepository {
		id, ok := parseUUIDParam(w, r, "repoId", "repoId must be a repository id")
		if !ok {
			return nil, ref, false
		}
		ref.RepositoryID = id
	}
	return info, ref, true
}

// agentEnvCandidateResponse is a variable a repository could preselect. Owner
// is namespace or project; ProjectKey is set for a project.
type agentEnvCandidateResponse struct {
	Name       string `json:"name"`
	Secret     bool   `json:"secret"`
	Owner      string `json:"owner"`
	ProjectKey string `json:"project_key,omitempty"`
	Overridden bool   `json:"overridden"`
}

type agentEnvDefaultsResponse struct {
	Names      []string                    `json:"names"`
	Candidates []agentEnvCandidateResponse `json:"candidates"`
}

func toAgentEnvDefaultsResponse(d *service.AgentEnvDefaults) agentEnvDefaultsResponse {
	out := agentEnvDefaultsResponse{Names: d.Names, Candidates: make([]agentEnvCandidateResponse, len(d.Candidates))}
	for i, c := range d.Candidates {
		out.Candidates[i] = agentEnvCandidateResponse{
			Name: c.Name, Secret: c.Secret, Owner: c.Scope, ProjectKey: c.ProjectKey, Overridden: c.Overridden,
		}
	}
	return out
}

func (h *AgentEnvHandler) getDefaults(w http.ResponseWriter, r *http.Request) {
	info, ref, ok := h.request(w, r, model.AgentEnvScopeRepository)
	if !ok {
		return
	}
	d, err := h.env.Defaults(r.Context(), info, ref.Namespace, ref.RepositoryID)
	if err != nil {
		handleAgentEnvError(w, r, err, "failed to read agent env defaults")
		return
	}
	writeData(w, http.StatusOK, toAgentEnvDefaultsResponse(d))
}

func (h *AgentEnvHandler) setDefaults(w http.ResponseWriter, r *http.Request) {
	info, ref, ok := h.request(w, r, model.AgentEnvScopeRepository)
	if !ok {
		return
	}
	var req struct {
		Names []string `json:"names"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Names == nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "names must be an array of variable names")
		return
	}
	d, err := h.env.SetDefaults(r.Context(), info, ref.Namespace, ref.RepositoryID, req.Names)
	if err != nil {
		handleAgentEnvError(w, r, err, "failed to replace agent env defaults")
		return
	}
	writeData(w, http.StatusOK, toAgentEnvDefaultsResponse(d))
}

func decodeAgentEnvRequest(w http.ResponseWriter, r *http.Request) (agentEnvRequest, bool) {
	var req agentEnvRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return req, false
	}
	return req, true
}

func (h *AgentEnvHandler) list(scope string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		info, ref, ok := h.request(w, r, scope)
		if !ok {
			return
		}
		views, err := h.env.List(r.Context(), info, ref)
		if err != nil {
			handleAgentEnvError(w, r, err, "failed to list agent env variables")
			return
		}
		out := make([]agentEnvResponse, len(views))
		for i, v := range views {
			out[i] = toAgentEnvResponse(v)
		}
		writeData(w, http.StatusOK, out)
	}
}

func (h *AgentEnvHandler) create(scope string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		info, ref, ok := h.request(w, r, scope)
		if !ok {
			return
		}
		req, ok := decodeAgentEnvRequest(w, r)
		if !ok {
			return
		}
		secret := true
		if req.Secret != nil {
			secret = *req.Secret
		}
		v, err := h.env.Create(r.Context(), info, ref, service.AgentEnvInput{
			Name: stringOrEmpty(req.Name), Value: stringOrEmpty(req.Value), Secret: secret,
		})
		if err != nil {
			handleAgentEnvError(w, r, err, "failed to create agent env variable")
			return
		}
		writeData(w, http.StatusCreated, toAgentEnvResponse(*v))
	}
}

func (h *AgentEnvHandler) update(scope string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		info, ref, ok := h.request(w, r, scope)
		if !ok {
			return
		}
		req, ok := decodeAgentEnvRequest(w, r)
		if !ok {
			return
		}
		v, err := h.env.Update(r.Context(), info, ref, chi.URLParam(r, "name"),
			service.AgentEnvPatch{Name: req.Name, Value: req.Value, Secret: req.Secret})
		if err != nil {
			handleAgentEnvError(w, r, err, "failed to update agent env variable")
			return
		}
		writeData(w, http.StatusOK, toAgentEnvResponse(*v))
	}
}

func (h *AgentEnvHandler) delete(scope string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		info, ref, ok := h.request(w, r, scope)
		if !ok {
			return
		}
		if err := h.env.Delete(r.Context(), info, ref, chi.URLParam(r, "name")); err != nil {
			handleAgentEnvError(w, r, err, "failed to delete agent env variable")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// agentSessionEnvResponse is what a session's weaver-mcp process reads.
type agentSessionEnvResponse struct {
	Variables []agentSessionEnvValue `json:"variables"`
	Missing   []string               `json:"missing"`
}

type agentSessionEnvValue struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Session answers GET /user/agent-env: the values a running agent session
// picked at launch, for the session's own bot API key. The response is never
// cached.
func (h *AgentEnvHandler) Session(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	env, err := h.env.SessionEnv(r.Context(), info)
	if err != nil {
		handleAgentEnvError(w, r, err, "failed to read the agent session environment")
		return
	}
	resp := agentSessionEnvResponse{Variables: make([]agentSessionEnvValue, 0, len(env.Variables)), Missing: env.Missing}
	if resp.Missing == nil {
		resp.Missing = []string{}
	}
	for _, v := range env.Variables {
		resp.Variables = append(resp.Variables, agentSessionEnvValue{Name: v.Name, Value: v.Value})
	}
	w.Header().Set("Cache-Control", "no-store")
	writeData(w, http.StatusOK, resp)
}

// handleAgentEnvError maps an agent environment service error to a response.
func handleAgentEnvError(w http.ResponseWriter, r *http.Request, err error, logMsg string) {
	switch {
	case errors.Is(err, model.ErrNotFound):
		writeErrorFromService(w, http.StatusNotFound, CodeNotFound, err)
	case errors.Is(err, model.ErrForbidden):
		writeErrorFromService(w, http.StatusForbidden, CodeForbidden, err)
	case errors.Is(err, model.ErrValidation):
		writeErrorFromService(w, http.StatusBadRequest, CodeValidationError, err)
	case errors.Is(err, model.ErrConflict):
		writeErrorFromService(w, http.StatusConflict, CodeConflict, err)
	case errors.Is(err, service.ErrAgentEnvUndecryptable):
		log.Ctx(r.Context()).Error().Err(err).Msg(logMsg)
		writeErrorFromService(w, http.StatusInternalServerError, CodeInternalError, err)
	default:
		log.Ctx(r.Context()).Error().Err(err).Msg(logMsg)
		writeError(w, http.StatusInternalServerError, CodeInternalError, "internal server error")
	}
}
