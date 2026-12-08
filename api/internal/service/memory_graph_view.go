package service

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// MemoryGraphEntity is a node of the memory graph.
type MemoryGraphEntity struct {
	ID   uuid.UUID
	Name string
}

// MemoryGraphFact is an edge of the memory graph: a fact as the facts panel
// describes it (Resolved is always false), the edge's own fields, and the live
// files where it is current and unresolved; CurrentIn is never nil, and empty
// means older.
type MemoryGraphFact struct {
	MemoryFact
	Relation                       string
	SourceEntityID, TargetEntityID uuid.UUID
	ValidAt, InvalidAt             *time.Time
	CurrentIn                      []string
}

// MemoryGraph is a repository's entities and facts. Both slices are never nil.
// Extracting is true while any live file's newest version waits for
// extraction, so the graph may still change.
type MemoryGraph struct {
	Entities   []MemoryGraphEntity
	Facts      []MemoryGraphFact
	Extracting bool
}

// buildMemoryGraph turns the fact graph into nodes and edges whose status is
// the facts panel's. An entity takes its name from the newest fact that
// mentions it, ties going to the greater fact ID, so the name does not depend
// on row order.
func buildMemoryGraph(g *model.MemoryFactGraph) *MemoryGraph {
	view := computeFactView(g)
	out := &MemoryGraph{Entities: []MemoryGraphEntity{}, Facts: make([]MemoryGraphFact, 0, len(g.Facts))}
	for i := range g.Files {
		if factsState(g.Files[i].Newest) == MemoryFactsExtracting {
			out.Extracting = true
			break
		}
	}

	type naming struct {
		name string
		at   time.Time
		fact string
	}
	names := map[uuid.UUID]naming{}
	name := func(id uuid.UUID, n string, row *model.MemoryFactRow) {
		cand := naming{name: n, at: row.UpdatedAt, fact: row.ID.String()}
		cur, ok := names[id]
		if !ok || cand.at.After(cur.at) || (cand.at.Equal(cur.at) && cand.fact > cur.fact) {
			names[id] = cand
		}
	}

	for i := range g.Facts {
		row := &g.Facts[i]
		name(row.SourceEntityID, row.SourceEntity, row)
		name(row.TargetEntityID, row.TargetEntity, row)
		out.Facts = append(out.Facts, MemoryGraphFact{
			MemoryFact:     view.describe(row, false),
			Relation:       row.Relation,
			SourceEntityID: row.SourceEntityID,
			TargetEntityID: row.TargetEntityID,
			ValidAt:        row.ValidAt,
			InvalidAt:      row.InvalidAt,
			CurrentIn:      append([]string{}, view.currentPaths(row.ID)...),
		})
	}
	for id, n := range names {
		out.Entities = append(out.Entities, MemoryGraphEntity{ID: id, Name: n.name})
	}
	sort.Slice(out.Entities, func(i, j int) bool {
		a, b := out.Entities[i], out.Entities[j]
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.ID.String() < b.ID.String()
	})
	sort.Slice(out.Facts, func(i, j int) bool { return out.Facts[i].ID.String() < out.Facts[j].ID.String() })
	return out
}

// Graph returns the repository's memory graph, for the Graph view.
func (s *MemoryService) Graph(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID) (*MemoryGraph, error) {
	if err := s.canRead(ctx, info, repoID); err != nil {
		return nil, err
	}
	if s.facts == nil {
		return nil, errMemoryFactsDisabled()
	}
	g, err := s.facts.FactGraph(ctx, repoID)
	if err != nil {
		return nil, fmt.Errorf("reading memory graph: %w", err)
	}
	return buildMemoryGraph(g), nil
}
