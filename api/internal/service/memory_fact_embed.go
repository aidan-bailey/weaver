package service

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
)

// MemoryFactEmbedStore reads and writes fact vectors (*repository.MemoryGraphRepository).
type MemoryFactEmbedStore interface {
	FactsToEmbed(ctx context.Context, embedModel string, limit int) ([]model.MemoryFactText, error)
	SetFactEmbedding(ctx context.Context, id uuid.UUID, fact string, vec []float32, embedModel string) (bool, error)
}

// MemoryBatchEmbedder embeds texts in one call (*EmbeddingService).
type MemoryBatchEmbedder interface {
	EmbedBatch(ctx context.Context, texts []string) ([][]float32, error)
}

// MemoryFactEmbedBatch is how many facts one memory.embed tick embeds.
const MemoryFactEmbedBatch = 64

// MemoryFactEmbedDeps wires a MemoryFactEmbedService.
type MemoryFactEmbedDeps struct {
	Store    MemoryFactEmbedStore
	Embedder MemoryBatchEmbedder
	Model    string // OLLAMA_MODEL
	Batch    int    // 0: MemoryFactEmbedBatch
}

// MemoryFactEmbedService gives memory facts the vectors the fact search's
// meaning list compares against.
type MemoryFactEmbedService struct {
	store    MemoryFactEmbedStore
	embedder MemoryBatchEmbedder
	model    string
	batch    int
}

// NewMemoryFactEmbedService builds the service from its dependencies.
func NewMemoryFactEmbedService(d MemoryFactEmbedDeps) *MemoryFactEmbedService {
	batch := d.Batch
	if batch <= 0 {
		batch = MemoryFactEmbedBatch
	}
	return &MemoryFactEmbedService{store: d.Store, embedder: d.Embedder, model: d.Model, batch: batch}
}

// Embed embeds one batch of facts that have no vector, or one from another
// model. Ollama trouble is logged and returns nil; the next tick retries.
func (s *MemoryFactEmbedService) Embed(ctx context.Context) error {
	logger := log.Ctx(ctx)

	facts, err := s.store.FactsToEmbed(ctx, s.model, s.batch)
	if err != nil {
		return fmt.Errorf("listing facts to embed: %w", err)
	}
	if len(facts) == 0 {
		return nil
	}

	texts := make([]string, len(facts))
	for i, f := range facts {
		texts[i] = f.Fact
	}
	vecs, err := s.embedder.EmbedBatch(ctx, texts)
	if err != nil {
		logger.Warn().Err(err).Str("model", s.model).Int("facts", len(facts)).Msg("embedding memory facts failed; retrying next tick")
		return nil
	}
	if len(vecs) != len(facts) {
		logger.Error().Str("model", s.model).Int("facts", len(facts)).Int("vectors", len(vecs)).
			Msg("embedder returned a different number of vectors than facts; nothing written")
		return nil
	}
	for _, v := range vecs {
		if len(v) != model.MemoryEmbeddingDim {
			logger.Error().Str("model", s.model).Int("length", len(v)).Int("want", model.MemoryEmbeddingDim).
				Msg("embedding model returns vectors of the wrong length for memory facts; nothing written")
			return nil
		}
	}

	for i, f := range facts {
		if _, err := s.store.SetFactEmbedding(ctx, f.ID, f.Fact, vecs[i], s.model); err != nil {
			return fmt.Errorf("storing embedding of fact %s: %w", f.ID, err)
		}
	}
	return nil
}
