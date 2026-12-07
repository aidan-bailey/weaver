package handler

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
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

type memoryGraphEntityJSON struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// memoryGraphFactJSON is an edge of the memory graph. ValidAt, InvalidAt and
// InvalidatedBy are null when unknown or absent; CurrentIn is empty for an
// older fact.
type memoryGraphFactJSON struct {
	ID             string                 `json:"id"`
	Fact           string                 `json:"fact"`
	Relation       string                 `json:"relation"`
	SourceEntityID string                 `json:"source_entity_id"`
	TargetEntityID string                 `json:"target_entity_id"`
	Valid          bool                   `json:"valid"`
	CurrentIn      []string               `json:"current_in"`
	ValidAt        *string                `json:"valid_at"`
	InvalidAt      *string                `json:"invalid_at"`
	Sources        []memoryFactSourceJSON `json:"sources"`
	InvalidatedBy  *memoryFactSourceJSON  `json:"invalidated_by"`
	ReplacedBy     []memoryFactRefJSON    `json:"replaced_by"`
}

// memoryGraphResponse is the repository's memory graph. Extracting is true
// while a live file's newest version waits for extraction.
type memoryGraphResponse struct {
	Entities   []memoryGraphEntityJSON `json:"entities"`
	Facts      []memoryGraphFactJSON   `json:"facts"`
	Extracting bool                    `json:"extracting"`
}

func optionalMemoryTime(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := memoryTime(*t)
	return &s
}

func toMemoryGraphResponse(g *service.MemoryGraph) memoryGraphResponse {
	resp := memoryGraphResponse{
		Entities:   make([]memoryGraphEntityJSON, 0, len(g.Entities)),
		Facts:      make([]memoryGraphFactJSON, 0, len(g.Facts)),
		Extracting: g.Extracting,
	}
	for _, e := range g.Entities {
		resp.Entities = append(resp.Entities, memoryGraphEntityJSON{ID: e.ID.String(), Name: e.Name})
	}
	for _, f := range g.Facts {
		j := memoryGraphFactJSON{
			ID: f.ID.String(), Fact: f.Fact, Relation: f.Relation,
			SourceEntityID: f.SourceEntityID.String(), TargetEntityID: f.TargetEntityID.String(),
			Valid:     f.Valid,
			CurrentIn: make([]string, 0, len(f.CurrentIn)),
			ValidAt:   optionalMemoryTime(f.ValidAt), InvalidAt: optionalMemoryTime(f.InvalidAt),
			Sources:    make([]memoryFactSourceJSON, 0, len(f.Sources)),
			ReplacedBy: make([]memoryFactRefJSON, 0, len(f.ReplacedBy)),
		}
		j.CurrentIn = append(j.CurrentIn, f.CurrentIn...)
		for _, s := range f.Sources {
			j.Sources = append(j.Sources, toMemoryFactSourceJSON(s))
		}
		if f.InvalidatedBy != nil {
			inv := toMemoryFactSourceJSON(*f.InvalidatedBy)
			j.InvalidatedBy = &inv
		}
		for _, r := range f.ReplacedBy {
			j.ReplacedBy = append(j.ReplacedBy, memoryFactRefJSON{ID: r.ID.String(), Fact: r.Fact})
		}
		resp.Facts = append(resp.Facts, j)
	}
	return resp
}

// Graph handles GET /api/v1/repositories/{repoId}/memories/graph: every fact in
// the repository's copy as an edge between named entities.
func (h *MemoryHandler) Graph(w http.ResponseWriter, r *http.Request) {
	info, id, ok := h.begin(w, r)
	if !ok {
		return
	}
	g, err := h.svc.Graph(r.Context(), info, id)
	if err != nil {
		handleMemoryError(w, r, err, "reading repository memory graph")
		return
	}
	writeData(w, http.StatusOK, toMemoryGraphResponse(g))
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

type memoryProposalFileJSON struct {
	Path            string `json:"path"`
	BaseVersionID   string `json:"base_version_id"`
	BaseVersion     int    `json:"base_version"`
	ProposedContent string `json:"proposed_content"`
}

type memoryProposalFactJSON struct {
	ID         string   `json:"id"`
	Fact       string   `json:"fact"`
	Kind       string   `json:"kind"`
	ReplacedBy []string `json:"replaced_by"`
}

type memoryProposalJSON struct {
	ID        string                   `json:"id"`
	Reason    string                   `json:"reason"`
	CreatedAt string                   `json:"created_at"`
	Stale     bool                     `json:"stale"`
	Files     []memoryProposalFileJSON `json:"files"`
	Facts     []memoryProposalFactJSON `json:"facts"`
}

// memoryAcceptedVersionJSON is a version an accepted proposal wrote.
type memoryAcceptedVersionJSON struct {
	Path      string `json:"path"`
	Version   int    `json:"version"`
	VersionID string `json:"version_id"`
}

func writeMemoryProposalNotFound(w http.ResponseWriter) {
	writeErrorKeyed(w, http.StatusNotFound, CodeNotFound, "memory_proposal_not_found", "memory proposal not found", nil)
}

// beginProposal is begin plus the proposal ID. It has already answered, and
// returns false, when either is missing: a malformed proposal ID is a 404, the
// same as an unknown one.
func (h *MemoryHandler) beginProposal(w http.ResponseWriter, r *http.Request) (*model.AuthInfo, uuid.UUID, uuid.UUID, bool) {
	info, repoID, ok := h.begin(w, r)
	if !ok {
		return nil, uuid.Nil, uuid.Nil, false
	}
	id, err := uuid.Parse(chi.URLParam(r, "proposalId"))
	if err != nil {
		writeMemoryProposalNotFound(w)
		return nil, uuid.Nil, uuid.Nil, false
	}
	return info, repoID, id, true
}

// Proposals handles GET /api/v1/repositories/{repoId}/memories/proposals: the
// open curation proposals, newest first.
func (h *MemoryHandler) Proposals(w http.ResponseWriter, r *http.Request) {
	info, id, ok := h.begin(w, r)
	if !ok {
		return
	}
	views, err := h.svc.Proposals(r.Context(), info, id)
	if err != nil {
		handleMemoryError(w, r, err, "listing repository memory proposals")
		return
	}
	out := make([]memoryProposalJSON, 0, len(views))
	for _, v := range views {
		p := memoryProposalJSON{
			ID: v.ID.String(), Reason: v.Reason, CreatedAt: memoryTime(v.CreatedAt), Stale: v.Stale,
			Files: make([]memoryProposalFileJSON, 0, len(v.Files)), Facts: make([]memoryProposalFactJSON, 0, len(v.Facts)),
		}
		for _, f := range v.Files {
			p.Files = append(p.Files, memoryProposalFileJSON{
				Path: f.Path, BaseVersionID: f.BaseVersionID.String(), BaseVersion: f.BaseVersion, ProposedContent: f.ProposedContent,
			})
		}
		for _, f := range v.Facts {
			replaced := f.ReplacedBy
			if replaced == nil {
				replaced = []string{}
			}
			p.Facts = append(p.Facts, memoryProposalFactJSON{ID: f.ID.String(), Fact: f.Fact, Kind: f.Kind, ReplacedBy: replaced})
		}
		out = append(out, p)
	}
	writeData(w, http.StatusOK, map[string]any{"proposals": out})
}

// AcceptProposal handles POST .../memories/proposals/{proposalId}/accept: it
// writes the proposal's files and answers with the versions it wrote.
func (h *MemoryHandler) AcceptProposal(w http.ResponseWriter, r *http.Request) {
	info, repoID, id, ok := h.beginProposal(w, r)
	if !ok {
		return
	}
	versions, err := h.svc.AcceptProposal(r.Context(), info, repoID, id)
	if err != nil {
		handleMemoryError(w, r, err, "accepting a repository memory proposal")
		return
	}
	out := make([]memoryAcceptedVersionJSON, 0, len(versions))
	for _, v := range versions {
		out = append(out, memoryAcceptedVersionJSON{Path: v.Path, Version: v.Version, VersionID: v.ID.String()})
	}
	writeData(w, http.StatusOK, map[string]any{"versions": out})
}

// RejectProposal handles POST .../memories/proposals/{proposalId}/reject.
func (h *MemoryHandler) RejectProposal(w http.ResponseWriter, r *http.Request) {
	info, repoID, id, ok := h.beginProposal(w, r)
	if !ok {
		return
	}
	if err := h.svc.RejectProposal(r.Context(), info, repoID, id); err != nil {
		handleMemoryError(w, r, err, "rejecting a repository memory proposal")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// RegenerateProposal handles POST .../memories/proposals/{proposalId}/regenerate:
// 202 once the proposal is superseded and curation scheduled; the worker drafts the new one.
func (h *MemoryHandler) RegenerateProposal(w http.ResponseWriter, r *http.Request) {
	info, repoID, id, ok := h.beginProposal(w, r)
	if !ok {
		return
	}
	if err := h.svc.RegenerateProposal(r.Context(), info, repoID, id); err != nil {
		handleMemoryError(w, r, err, "regenerating a repository memory proposal")
		return
	}
	writeData(w, http.StatusAccepted, map[string]bool{"requested": true})
}
