package handler

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

type addSubItemRequest struct {
	Title          string  `json:"title"`
	Type           string  `json:"type"`
	ProjectKey     string  `json:"project_key"`
	Priority       string  `json:"priority"`
	Description    *string `json:"description"`
	AssigneeID     *string `json:"assignee_id"`
	ChildDisplayID string  `json:"child_display_id"`
	ReplaceParent  bool    `json:"replace_parent"`
}

type createSubItemFromCheckboxRequest struct {
	LineNumber   int    `json:"line_number"`
	ExpectedLine string `json:"expected_line"`
	Type         string `json:"type"`
	ProjectKey   string `json:"project_key"`
}

type reorderSubItemsRequest struct {
	OrderedIDs []string `json:"ordered_ids"`
}

func requireAuthAndItemNumber(w http.ResponseWriter, r *http.Request) (*model.AuthInfo, string, int, bool) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return nil, "", 0, false
	}
	itemNumber, ok := parseItemNumber(w, r)
	if !ok {
		return nil, "", 0, false
	}
	return info, chi.URLParam(r, "projectKey"), itemNumber, true
}

// ListSubItems handles GET /api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}/sub-items.
func (h *WorkItemHandler) ListSubItems(w http.ResponseWriter, r *http.Request) {
	info, projectKey, itemNumber, ok := requireAuthAndItemNumber(w, r)
	if !ok {
		return
	}

	res, err := h.items.ListSubItems(r.Context(), info, projectKey, itemNumber)
	if err != nil {
		handleWorkItemError(w, r, err, "failed to list sub-items")
		return
	}

	items := res.Items
	if items == nil {
		items = []model.SubItemDetail{}
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"data": items,
		"meta": map[string]interface{}{
			"total":     res.Total,
			"completed": res.Completed,
		},
	})
}

// AddSubItem handles POST /api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}/sub-items
// in either create mode (when title is provided) or link mode (when child_display_id is provided).
func (h *WorkItemHandler) AddSubItem(w http.ResponseWriter, r *http.Request) {
	info, projectKey, itemNumber, ok := requireAuthAndItemNumber(w, r)
	if !ok {
		return
	}

	var req addSubItemRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return
	}

	hasTitle := strings.TrimSpace(req.Title) != ""
	childDisplayID := strings.TrimSpace(req.ChildDisplayID)
	hasChild := childDisplayID != ""
	if hasTitle == hasChild {
		writeError(w, http.StatusBadRequest, CodeValidationError, "provide either title or child_display_id")
		return
	}

	if hasTitle {
		var assigneeID *uuid.UUID
		if req.AssigneeID != nil {
			id, ok := parseOptionalUUID(w, req.AssigneeID, "invalid assignee_id format")
			if !ok {
				return
			}
			assigneeID = &id
		}

		subItem, err := h.items.CreateSubItem(r.Context(), info, projectKey, itemNumber, service.CreateSubItemInput{
			Title:       req.Title,
			Type:        req.Type,
			ProjectKey:  req.ProjectKey,
			Priority:    req.Priority,
			Description: req.Description,
			AssigneeID:  assigneeID,
		})
		if err != nil {
			handleWorkItemError(w, r, err, "failed to create sub-item")
			return
		}
		writeData(w, http.StatusCreated, subItem)
		return
	}

	subItem, err := h.items.LinkSubItem(r.Context(), info, projectKey, itemNumber, service.LinkSubItemInput{
		ChildDisplayID: childDisplayID,
		ReplaceParent:  req.ReplaceParent,
	})
	if err != nil {
		handleWorkItemError(w, r, err, "failed to link sub-item")
		return
	}
	writeData(w, http.StatusOK, subItem)
}

// CreateSubItemFromCheckbox handles POST /api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}/sub-items/from-checkbox.
func (h *WorkItemHandler) CreateSubItemFromCheckbox(w http.ResponseWriter, r *http.Request) {
	info, projectKey, itemNumber, ok := requireAuthAndItemNumber(w, r)
	if !ok {
		return
	}

	var req createSubItemFromCheckboxRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return
	}

	if req.LineNumber <= 0 {
		writeError(w, http.StatusBadRequest, CodeValidationError, "line_number must be positive")
		return
	}
	if req.ExpectedLine == "" {
		writeError(w, http.StatusBadRequest, CodeValidationError, "expected_line is required")
		return
	}

	res, err := h.items.CreateSubItemFromCheckbox(r.Context(), info, projectKey, itemNumber, service.CreateSubItemFromCheckboxInput{
		LineNumber:   req.LineNumber,
		ExpectedLine: req.ExpectedLine,
		Type:         req.Type,
		ProjectKey:   req.ProjectKey,
	})
	if err != nil {
		handleWorkItemError(w, r, err, "failed to create sub-item from checkbox")
		return
	}

	writeData(w, http.StatusCreated, map[string]interface{}{
		"sub_item":    res.SubItem,
		"description": res.Description,
	})
}

// ReorderSubItems handles PATCH /api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}/sub-items/reorder.
func (h *WorkItemHandler) ReorderSubItems(w http.ResponseWriter, r *http.Request) {
	info, projectKey, itemNumber, ok := requireAuthAndItemNumber(w, r)
	if !ok {
		return
	}

	var req reorderSubItemsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return
	}

	orderedIDs := make([]uuid.UUID, 0, len(req.OrderedIDs))
	for _, raw := range req.OrderedIDs {
		id, err := uuid.Parse(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, CodeValidationError, "invalid ordered_ids format")
			return
		}
		orderedIDs = append(orderedIDs, id)
	}

	if err := h.items.ReorderSubItems(r.Context(), info, projectKey, itemNumber, orderedIDs); err != nil {
		handleWorkItemError(w, r, err, "failed to reorder sub-items")
		return
	}

	writeData(w, http.StatusOK, map[string]bool{"ok": true})
}

// UnlinkSubItem handles DELETE /api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}/sub-items/{childId}.
func (h *WorkItemHandler) UnlinkSubItem(w http.ResponseWriter, r *http.Request) {
	info, projectKey, itemNumber, ok := requireAuthAndItemNumber(w, r)
	if !ok {
		return
	}

	childID, ok := parseUUIDParam(w, r, "childId", "invalid child ID")
	if !ok {
		return
	}

	if err := h.items.UnlinkSubItem(r.Context(), info, projectKey, itemNumber, childID); err != nil {
		handleWorkItemError(w, r, err, "failed to unlink sub-item")
		return
	}

	w.WriteHeader(http.StatusNoContent)
}
