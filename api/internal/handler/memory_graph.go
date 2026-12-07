package handler

import (
	"net/http"

	"github.com/aidan-bailey/weaver/internal/service"
)

// memoryFactsStatusJSON is the list's fact extraction progress.
type memoryFactsStatusJSON struct {
	Available     bool `json:"available"`
	CaughtUp      bool `json:"caught_up"`
	VersionsTotal int  `json:"versions_total"`
	VersionsDone  int  `json:"versions_done"`
	Failed        int  `json:"failed"`
}

type memoryFactSourceJSON struct {
	Path      string `json:"path"`
	Version   int    `json:"version"`
	VersionID string `json:"version_id"`
}

type memoryFactRefJSON struct {
	ID   string `json:"id"`
	Fact string `json:"fact"`
}

type memoryFactJSON struct {
	ID            string                 `json:"id"`
	Fact          string                 `json:"fact"`
	Valid         bool                   `json:"valid"`
	Resolved      bool                   `json:"resolved"`
	Sources       []memoryFactSourceJSON `json:"sources"`
	InvalidatedBy *memoryFactSourceJSON  `json:"invalidated_by"`
	ReplacedBy    []memoryFactRefJSON    `json:"replaced_by"`
}

// memoryFactsResponse is one file's facts. FromVersion and FromVersionID are
// null while no version of the file has been extracted.
type memoryFactsResponse struct {
	State         string           `json:"state"`
	Error         *string          `json:"error"`
	FromVersionID *string          `json:"from_version_id"`
	FromVersion   *int             `json:"from_version"`
	Facts         []memoryFactJSON `json:"facts"`
}

func toMemoryFactSourceJSON(s service.MemoryFactSource) memoryFactSourceJSON {
	return memoryFactSourceJSON{Path: s.Path, Version: s.Version, VersionID: s.VersionID.String()}
}

func toMemoryFactsResponse(f *service.MemoryFileFacts) memoryFactsResponse {
	resp := memoryFactsResponse{State: f.State, Error: f.Error, Facts: make([]memoryFactJSON, 0, len(f.Facts))}
	if f.FromVersionID != nil {
		id, v := f.FromVersionID.String(), f.FromVersion
		resp.FromVersionID, resp.FromVersion = &id, &v
	}
	for _, mf := range f.Facts {
		j := memoryFactJSON{
			ID: mf.ID.String(), Fact: mf.Fact, Valid: mf.Valid, Resolved: mf.Resolved,
			Sources:    make([]memoryFactSourceJSON, 0, len(mf.Sources)),
			ReplacedBy: make([]memoryFactRefJSON, 0, len(mf.ReplacedBy)),
		}
		for _, s := range mf.Sources {
			j.Sources = append(j.Sources, toMemoryFactSourceJSON(s))
		}
		if mf.InvalidatedBy != nil {
			inv := toMemoryFactSourceJSON(*mf.InvalidatedBy)
			j.InvalidatedBy = &inv
		}
		for _, r := range mf.ReplacedBy {
			j.ReplacedBy = append(j.ReplacedBy, memoryFactRefJSON{ID: r.ID.String(), Fact: r.Fact})
		}
		resp.Facts = append(resp.Facts, j)
	}
	return resp
}

// Facts handles GET /api/v1/repositories/{repoId}/memories/facts?path=.
func (h *MemoryHandler) Facts(w http.ResponseWriter, r *http.Request) {
	info, id, ok := h.begin(w, r)
	if !ok {
		return
	}
	facts, err := h.svc.Facts(r.Context(), info, id, r.URL.Query().Get("path"))
	if err != nil {
		handleMemoryError(w, r, err, "reading repository memory facts")
		return
	}
	writeData(w, http.StatusOK, toMemoryFactsResponse(facts))
}

// RetryFacts handles POST /api/v1/repositories/{repoId}/memories/facts/retry:
// it queues the failed extractions again and says how many.
func (h *MemoryHandler) RetryFacts(w http.ResponseWriter, r *http.Request) {
	info, id, ok := h.begin(w, r)
	if !ok {
		return
	}
	n, err := h.svc.RetryFailedFacts(r.Context(), info, id)
	if err != nil {
		handleMemoryError(w, r, err, "retrying failed repository memory facts")
		return
	}
	writeData(w, http.StatusOK, map[string]int{"retried": n})
}

// RebuildFacts handles POST /api/v1/admin/repositories/{repoId}/memories/rebuild:
// 202 once the rebuild is requested; the worker carries it out.
func (h *MemoryHandler) RebuildFacts(w http.ResponseWriter, r *http.Request) {
	info, id, ok := h.begin(w, r)
	if !ok {
		return
	}
	if err := h.svc.RequestFactsRebuild(r.Context(), info, id); err != nil {
		handleMemoryError(w, r, err, "requesting a repository memory facts rebuild")
		return
	}
	writeData(w, http.StatusAccepted, map[string]bool{"requested": true})
}
