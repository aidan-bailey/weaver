package service

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
)

// MemoryQueryEmbedder embeds a search query (*EmbeddingService).
type MemoryQueryEmbedder interface {
	Embed(ctx context.Context, text string) ([]float32, error)
}

// How a fact search ranked, or why it did not run.
const (
	MemoryFactModeOff        = "off"         // Graphiti is not configured, or the facts layer failed this request
	MemoryFactModeCatchingUp = "catching_up" // the repository's facts are not extracted yet
	MemoryFactModeHybrid     = "hybrid"      // keyword and meaning
	MemoryFactModeKeyword    = "keyword"     // keyword alone: no query embedding
)

const (
	// MemoryFactKindMemory is the kind a memory fact hit carries in a unified search.
	MemoryFactKindMemory = "memory"
	// MemoryFactMinSimilarity is the cosine floor of the meaning list.
	MemoryFactMinSimilarity = 0.5

	// memoryQueryEmbedTimeout bounds the query embedding, so a slow Ollama
	// degrades the search to keyword instead of stalling it.
	memoryQueryEmbedTimeout = 2 * time.Second
)

// MemoryFactHit is a fact search result.
type MemoryFactHit struct {
	MemoryFactStatus
	RepoID                  uuid.UUID
	RepoName, NamespaceSlug string
}

// MemoryFactResults is the facts section of a memory search. Mode says how
// the hits were ranked; Truncated says more facts matched than Hits holds.
type MemoryFactResults struct {
	Mode      string
	Hits      []MemoryFactHit // never nil
	Truncated bool
}

// factsIdle is the facts section of a search that ran no fact query: Mode
// says how a search would rank.
func factsIdle(mode string) MemoryFactResults {
	return MemoryFactResults{Mode: mode, Hits: []MemoryFactHit{}}
}

// factsNotSearched is the facts section when the caller's scope is empty:
// nothing was searched, so the mode only says how a search would rank.
func (s *MemoryService) factsNotSearched() MemoryFactResults {
	if s.facts == nil {
		return factsIdle(MemoryFactModeOff)
	}
	return factsIdle(MemoryFactModeHybrid)
}

// queryVector embeds the query for the meaning half of the ranking. It
// returns nil when there is no embedder, or when embedding fails or answers
// a vector the fact index cannot compare, so the search falls back to keyword.
func (s *MemoryService) queryVector(ctx context.Context, query string) []float32 {
	if s.embedder == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, memoryQueryEmbedTimeout)
	defer cancel()
	vec, err := s.embedder.Embed(ctx, query)
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Msg("embedding memory search query; ranking facts by keyword")
		return nil
	}
	if len(vec) != model.MemoryEmbeddingDim {
		log.Ctx(ctx).Warn().Int("length", len(vec)).Int("want", model.MemoryEmbeddingDim).
			Msg("memory search query embedding has the wrong dimension; ranking facts by keyword")
		return nil
	}
	return vec
}

// searchFacts runs the facts half of Search for the authorized file search q:
// the ranked facts, each described as the audit page would show it. limit is
// the page size.
func (s *MemoryService) searchFacts(ctx context.Context, q model.MemorySearch, limit int) (MemoryFactResults, error) {
	if s.facts == nil {
		return factsIdle(MemoryFactModeOff), nil
	}
	if q.RepoID != nil {
		st, err := s.facts.RepoStatus(ctx, *q.RepoID)
		if err != nil {
			return MemoryFactResults{}, fmt.Errorf("reading memory fact status: %w", err)
		}
		if !st.CaughtUp && st.Total > 0 {
			return factsIdle(MemoryFactModeCatchingUp), nil
		}
	}
	vec := s.queryVector(ctx, q.Query)
	mode := MemoryFactModeHybrid
	if vec == nil {
		mode = MemoryFactModeKeyword
	}
	// One more than the page, to tell whether more facts matched.
	q.Limit = limit + 1
	hits, err := s.facts.SearchFacts(ctx, model.MemoryFactSearch{
		MemorySearch:  q,
		Vector:        vec,
		Model:         s.embeddingModel,
		Pool:          MemorySearchMaxLimit + 1,
		MinSimilarity: MemoryFactMinSimilarity,
	})
	if err != nil {
		return MemoryFactResults{}, fmt.Errorf("searching memory facts: %w", err)
	}
	res := MemoryFactResults{Mode: mode, Hits: []MemoryFactHit{}, Truncated: len(hits) > limit}
	views := map[uuid.UUID]*memoryFactView{}
	for _, h := range hits {
		if len(res.Hits) == limit {
			break
		}
		view, ok := views[h.RepoID]
		if !ok {
			g, err := s.facts.FactGraph(ctx, h.RepoID)
			if err != nil {
				return MemoryFactResults{}, fmt.Errorf("searching memory facts: %w", err)
			}
			view = computeFactView(g)
			views[h.RepoID] = view
		}
		// A fact the graph no longer holds (deleted since the search) is skipped.
		st, ok := view.status(h.FactID)
		if !ok {
			continue
		}
		res.Hits = append(res.Hits, MemoryFactHit{
			MemoryFactStatus: st, RepoID: h.RepoID, RepoName: h.RepoName, NamespaceSlug: h.NamespaceSlug,
		})
	}
	return res, nil
}
