package handler

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// findingOtherResponse is the item on the other side of a finding.
type findingOtherResponse struct {
	DisplayID      string `json:"display_id"`
	ProjectKey     string `json:"project_key"`
	ItemNumber     int    `json:"item_number"`
	Title          string `json:"title"`
	Status         string `json:"status"`
	StatusCategory string `json:"status_category"`
}

// findingResponse is an item check finding as the item asked about shows it:
// statement is that item's side, other_statement the other item's.
type findingResponse struct {
	ID             string               `json:"id"`
	Kind           string               `json:"kind"`
	Confidence     string               `json:"confidence"`
	Explanation    string               `json:"explanation"`
	Statement      string               `json:"statement"`
	OtherStatement string               `json:"other_statement"`
	Other          findingOtherResponse `json:"other"`
	DismissedAt    *time.Time           `json:"dismissed_at"`
	DismissedBy    *string              `json:"dismissed_by"`
	CreatedAt      time.Time            `json:"created_at"`
	UpdatedAt      time.Time            `json:"updated_at"`
}

func toFindingResponse(f *model.ItemFinding) findingResponse {
	resp := findingResponse{
		ID:             f.ID.String(),
		Kind:           f.Kind,
		Confidence:     f.Confidence,
		Explanation:    f.Explanation,
		Statement:      f.Statement,
		OtherStatement: f.OtherStatement,
		Other: findingOtherResponse{
			DisplayID:      f.Other.DisplayID,
			ProjectKey:     f.Other.ProjectKey,
			ItemNumber:     f.Other.ItemNumber,
			Title:          f.Other.Title,
			Status:         f.Other.Status,
			StatusCategory: f.Other.StatusCategory,
		},
		CreatedAt: f.CreatedAt.UTC(),
		UpdatedAt: f.UpdatedAt.UTC(),
	}
	if f.DismissedAt != nil {
		t := f.DismissedAt.UTC()
		resp.DismissedAt = &t
	}
	if f.DismissedBy != nil {
		s := f.DismissedBy.String()
		resp.DismissedBy = &s
	}
	return resp
}

// ListFindings handles GET /api/v1/projects/{projectKey}/items/{itemNumber}/findings
func (h *WorkItemHandler) ListFindings(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	itemNumber, err := strconv.Atoi(chi.URLParam(r, "itemNumber"))
	if err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid item number")
		return
	}
	includeDismissed := r.URL.Query().Get("include_dismissed") == "true"

	findings, err := h.items.ListFindings(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber, includeDismissed)
	if err != nil {
		handleWorkItemError(w, r, err, "failed to list findings")
		return
	}
	resp := make([]findingResponse, len(findings))
	for i := range findings {
		resp[i] = toFindingResponse(&findings[i])
	}
	writeData(w, http.StatusOK, resp)
}

// DismissFinding handles POST /api/v1/projects/{projectKey}/items/{itemNumber}/findings/{findingId}/dismiss
func (h *WorkItemHandler) DismissFinding(w http.ResponseWriter, r *http.Request) {
	h.changeFinding(w, r, h.items.DismissFinding, "failed to dismiss finding")
}

// RestoreFinding handles POST /api/v1/projects/{projectKey}/items/{itemNumber}/findings/{findingId}/restore
func (h *WorkItemHandler) RestoreFinding(w http.ResponseWriter, r *http.Request) {
	h.changeFinding(w, r, h.items.RestoreFinding, "failed to restore finding")
}

// changeFinding is the dismiss and restore handlers' shared body: it answers
// 204 whether or not the call changed anything.
func (h *WorkItemHandler) changeFinding(w http.ResponseWriter, r *http.Request,
	change func(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, findingID uuid.UUID) error, failure string) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	itemNumber, err := strconv.Atoi(chi.URLParam(r, "itemNumber"))
	if err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid item number")
		return
	}
	findingID, ok := parseUUIDParam(w, r, "findingId", "invalid finding ID")
	if !ok {
		return
	}
	if err := change(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber, findingID); err != nil {
		handleWorkItemError(w, r, err, failure)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
