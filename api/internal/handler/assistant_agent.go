package handler

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/aidan-bailey/weaver/internal/assistant"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// assistantAgentMaxBody bounds a create or patch body: instructions of 65,536
// bytes escaped as \uXXXX are 393,216 bytes of JSON.
const assistantAgentMaxBody = 512 << 10

// AssistantAgentHandler serves the admin API of the assistant's agents.
type AssistantAgentHandler struct {
	agents *service.AssistantAgentService
}

// NewAssistantAgentHandler creates an AssistantAgentHandler.
func NewAssistantAgentHandler(s *service.AssistantAgentService) *AssistantAgentHandler {
	return &AssistantAgentHandler{agents: s}
}

// Routes mounts the handler under /api/v1/admin/assistant-agents; the caller
// adds middleware.RequireAdmin.
func (h *AssistantAgentHandler) Routes(r chi.Router) {
	r.Get("/", h.List)
	r.Post("/", h.Create)
	r.Get("/options", h.Options) // before /{key}, so "options" never reads as a key
	r.Get("/{key}", h.Get)
	r.Patch("/{key}", h.Update)
	r.Delete("/{key}", h.Delete)
	r.Post("/{key}/reset-instructions", h.ResetInstructions)
}

// assistantAgentSummary is an agent as the list shows it: never its
// instructions.
type assistantAgentSummary struct {
	Key                 string    `json:"key"`
	Name                string    `json:"name"`
	Description         string    `json:"description"`
	Icon                string    `json:"icon"`
	Builtin             bool      `json:"builtin"`
	ToolSet             string    `json:"tool_set"`
	UnattendedRule      string    `json:"unattended_rule"`
	Place               string    `json:"place"`
	Account             *string   `json:"account"`
	PermissionMode      *string   `json:"permission_mode"`
	Model               *string   `json:"model"`
	Effort              *string   `json:"effort"`
	InstructionsDefault bool      `json:"instructions_default"`
	CreatedAt           time.Time `json:"created_at"`
	UpdatedAt           time.Time `json:"updated_at"`
}

// assistantAgentResponse is one agent with its instructions: the text that
// runs, and for a built-in code's default.
type assistantAgentResponse struct {
	assistantAgentSummary
	Instructions        string  `json:"instructions"`
	DefaultInstructions *string `json:"default_instructions,omitempty"`
}

// toAssistantAgentSummary takes the tool set, unattended rule, place and
// permission mode from what resolved, not the stored row: a built-in's come
// from code. The tool set is the name, not Set.Name: a session agent's Set is
// the zero ToolSet.
func toAssistantAgentSummary(a *service.ResolvedAgent) assistantAgentSummary {
	return assistantAgentSummary{
		Key: a.Key, Name: a.Name, Description: a.Description, Icon: a.Icon, Builtin: a.Builtin,
		ToolSet: a.ToolSet, UnattendedRule: a.Rule, Place: a.Place, Account: a.Account, PermissionMode: a.PermissionMode,
		Model: a.Model, Effort: a.Effort,
		InstructionsDefault: a.InstructionsDefault, CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt,
	}
}

func toAssistantAgentResponse(a *service.ResolvedAgent) assistantAgentResponse {
	out := assistantAgentResponse{assistantAgentSummary: toAssistantAgentSummary(a), Instructions: a.Text}
	if a.Builtin {
		if b, ok := assistant.BuiltinAgentByKey(a.Key); ok {
			out.DefaultInstructions = &b.Instructions
		}
	}
	return out
}

// assistantAgentRequest is a create or a patch body. A create needs every
// field but the optional ones; a patch keeps what it omits, and ignores a key.
type assistantAgentRequest struct {
	Key            string  `json:"key"`
	Name           *string `json:"name"`
	Description    *string `json:"description"`
	Icon           *string `json:"icon"`
	Instructions   *string `json:"instructions"`
	ToolSet        *string `json:"tool_set"`
	UnattendedRule *string `json:"unattended_rule"`
	Model          *string `json:"model"`
	Effort         *string `json:"effort"`
	Place          *string `json:"place"`
	Account        *string `json:"account"`
	PermissionMode *string `json:"permission_mode"`
}

func decodeAssistantAgentRequest(w http.ResponseWriter, r *http.Request) (assistantAgentRequest, bool) {
	var req assistantAgentRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, assistantAgentMaxBody)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return req, false
	}
	return req, true
}

// List handles GET /api/v1/admin/assistant-agents.
func (h *AssistantAgentHandler) List(w http.ResponseWriter, r *http.Request) {
	agents, err := h.agents.List(r.Context(), model.AuthInfoFromContext(r.Context()))
	if err != nil {
		handleAssistantError(w, r, err, "assistant agents list")
		return
	}
	out := make([]assistantAgentSummary, len(agents))
	for i := range agents {
		out[i] = toAssistantAgentSummary(&agents[i])
	}
	writeData(w, http.StatusOK, out)
}

// Create handles POST /api/v1/admin/assistant-agents.
func (h *AssistantAgentHandler) Create(w http.ResponseWriter, r *http.Request) {
	req, ok := decodeAssistantAgentRequest(w, r)
	if !ok {
		return
	}
	a, err := h.agents.Create(r.Context(), model.AuthInfoFromContext(r.Context()), service.AssistantAgentInput{
		Key: req.Key, Name: stringOrEmpty(req.Name), Description: stringOrEmpty(req.Description),
		Icon: stringOrEmpty(req.Icon), Instructions: stringOrEmpty(req.Instructions),
		ToolSet: stringOrEmpty(req.ToolSet), UnattendedRule: req.UnattendedRule,
		Model: stringOrEmpty(req.Model), Effort: stringOrEmpty(req.Effort),
		Place: stringOrEmpty(req.Place), Account: stringOrEmpty(req.Account), PermissionMode: stringOrEmpty(req.PermissionMode),
	})
	if err != nil {
		handleAssistantError(w, r, err, "assistant agent create")
		return
	}
	writeData(w, http.StatusCreated, toAssistantAgentResponse(a))
}

// Options handles GET /api/v1/admin/assistant-agents/options.
func (h *AssistantAgentHandler) Options(w http.ResponseWriter, r *http.Request) {
	o, err := h.agents.Options(r.Context(), model.AuthInfoFromContext(r.Context()))
	if err != nil {
		handleAssistantError(w, r, err, "assistant agent options")
		return
	}
	writeData(w, http.StatusOK, o)
}

// Get handles GET /api/v1/admin/assistant-agents/{key}.
func (h *AssistantAgentHandler) Get(w http.ResponseWriter, r *http.Request) {
	a, err := h.agents.Get(r.Context(), model.AuthInfoFromContext(r.Context()), chi.URLParam(r, "key"))
	if err != nil {
		handleAssistantError(w, r, err, "assistant agent get")
		return
	}
	writeData(w, http.StatusOK, toAssistantAgentResponse(a))
}

// Update handles PATCH /api/v1/admin/assistant-agents/{key}.
func (h *AssistantAgentHandler) Update(w http.ResponseWriter, r *http.Request) {
	req, ok := decodeAssistantAgentRequest(w, r)
	if !ok {
		return
	}
	a, err := h.agents.Update(r.Context(), model.AuthInfoFromContext(r.Context()), chi.URLParam(r, "key"), service.AssistantAgentPatch{
		Name: req.Name, Description: req.Description, Icon: req.Icon, Instructions: req.Instructions,
		ToolSet: req.ToolSet, UnattendedRule: req.UnattendedRule, Model: req.Model, Effort: req.Effort,
		Place: req.Place, Account: req.Account, PermissionMode: req.PermissionMode,
	})
	if err != nil {
		handleAssistantError(w, r, err, "assistant agent update")
		return
	}
	writeData(w, http.StatusOK, toAssistantAgentResponse(a))
}

// Delete handles DELETE /api/v1/admin/assistant-agents/{key}.
func (h *AssistantAgentHandler) Delete(w http.ResponseWriter, r *http.Request) {
	if err := h.agents.Delete(r.Context(), model.AuthInfoFromContext(r.Context()), chi.URLParam(r, "key")); err != nil {
		handleAssistantError(w, r, err, "assistant agent delete")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ResetInstructions handles POST /api/v1/admin/assistant-agents/{key}/reset-instructions.
func (h *AssistantAgentHandler) ResetInstructions(w http.ResponseWriter, r *http.Request) {
	a, err := h.agents.ResetInstructions(r.Context(), model.AuthInfoFromContext(r.Context()), chi.URLParam(r, "key"))
	if err != nil {
		handleAssistantError(w, r, err, "assistant agent reset instructions")
		return
	}
	writeData(w, http.StatusOK, toAssistantAgentResponse(a))
}
