package handler

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

type splitWorkItemRequest struct {
	Items []struct {
		SourceRepositoryID string `json:"source_repository_id"`
		Title              string `json:"title"`
	} `json:"items"`
}

// Split handles POST /api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}/split:
// one new item per linked repository, each blocking this one.
func (h *WorkItemHandler) Split(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}

	projectKey := chi.URLParam(r, "projectKey")
	itemNumber, err := strconv.Atoi(chi.URLParam(r, "itemNumber"))
	if err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid item number")
		return
	}

	var req splitWorkItemRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return
	}
	entries := make([]service.SplitEntry, len(req.Items))
	for i, it := range req.Items {
		id, err := uuid.Parse(it.SourceRepositoryID)
		if err != nil {
			writeError(w, http.StatusBadRequest, CodeValidationError, "invalid source_repository_id")
			return
		}
		entries[i] = service.SplitEntry{SourceRepositoryID: id, Title: it.Title}
	}

	items, err := h.items.Split(r.Context(), info, projectKey, itemNumber, entries)
	if err != nil {
		handleWorkItemError(w, r, err, "failed to split work item")
		return
	}

	ns := chi.URLParam(r, "namespace")
	out := make([]workItemResponse, len(items))
	for i := range items {
		out[i] = toWorkItemResponse(&items[i], projectKey, h.baseURL, ns)
	}
	writeData(w, http.StatusCreated, map[string]any{"items": out})
}
