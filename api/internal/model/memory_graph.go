package model

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

// The state of one memory file version in the memory graph.
const (
	// MemoryGraphStatePending is named apart from the MemoryGraphPending
	// struct, which holds a pending row.
	MemoryGraphStatePending = "pending"
	MemoryGraphIngested     = "ingested"
	MemoryGraphFailed       = "failed"
	MemoryGraphSkipped      = "skipped"
)

// Why a memory file version was skipped rather than ingested.
const (
	MemorySkipSupersededByDelete = "superseded_by_delete"
	MemorySkipTooLarge           = "too_large"
	MemorySkipCuration           = "curation"
)

// The status of a curation proposal.
const (
	MemoryProposalOpen       = "open"
	MemoryProposalAccepted   = "accepted"
	MemoryProposalRejected   = "rejected"
	MemoryProposalSuperseded = "superseded"
)

// ErrMemoryGraphGenerationChanged is returned when a write to the memory graph
// carries a generation older than the repository's: a rebuild started since the
// work began, so its result is stale.
var ErrMemoryGraphGenerationChanged = errors.New("memory graph generation changed")

// MemoryGraphCandidate is a memory file version that has no graph state yet.
type MemoryGraphCandidate struct {
	VersionID, RepoID, FileID uuid.UUID
	Version                   int
	Author                    string
	Deleted, FileDeleted      bool
	LatestTombstone           int // 0 when none
}

// MemoryGraphStateInsert is a new graph state row for a version.
type MemoryGraphStateInsert struct {
	VersionID, RepoID, FileID uuid.UUID
	State, SkipReason         string
}

// MemoryGraphPending is a version waiting to be ingested (or, when Deleted,
// to be removed from the graph).
type MemoryGraphPending struct {
	VersionID, FileID uuid.UUID
	Version           int
	Deleted           bool
	Attempts          int
	NextAttemptAt     *time.Time
}

// MemoryGraphIngestInput is everything the worker sends to Graphiti for one
// version.
type MemoryGraphIngestInput struct {
	VersionID, RepoID, FileID uuid.UUID
	Path, Content, Author     string
	Agent, LoomSession        *string
	CreatedAt                 time.Time
	PreviousEpisodeID         *string
}

// MemoryEpisodeRef is an ingested version's Graphiti episode.
type MemoryEpisodeRef struct {
	EpisodeID         string
	VersionID, FileID uuid.UUID
}

// MemoryFactUpsert is one fact Graphiti returned for an ingested version.
type MemoryFactUpsert struct {
	ID                             uuid.UUID
	Fact, Relation                 string
	SourceEntityID, TargetEntityID uuid.UUID
	SourceEntity, TargetEntity     string
	ValidAt, InvalidAt             *time.Time
	InvalidatedBy                  *uuid.UUID
	Sources                        []uuid.UUID
}

// MemoryGraphIngestApply records one ingested version and its facts.
type MemoryGraphIngestApply struct {
	RepoID        uuid.UUID
	Generation    int64
	VersionID     uuid.UUID
	EpisodeID     string
	Facts         []MemoryFactUpsert
	CurationDueAt *time.Time
}

// MemoryGraphRemovalApply records a tombstone's removal of versions from the
// graph.
type MemoryGraphRemovalApply struct {
	RepoID            uuid.UUID
	Generation        int64
	TombstoneID       uuid.UUID
	RemovedVersionIDs []uuid.UUID
}

// MemoryGraphRepoStatus is a repository's ingest progress.
type MemoryGraphRepoStatus struct {
	CaughtUp                           bool
	Total, Done, Failed, OpenProposals int
}

// MemoryFactVersion is a memory file version a fact cites.
type MemoryFactVersion struct {
	ID, FileID uuid.UUID
	Path       string
	Version    int
	Live       bool // the file is live and Version is past its latest tombstone
}

// MemoryFactFileState is the graph state of a file's newest version.
type MemoryFactFileState struct {
	VersionID  uuid.UUID
	Version    int
	State      string
	SkipReason string
	LastError  *string
}

// MemoryFactFile is a live file in the fact graph.
type MemoryFactFile struct {
	FileID           uuid.UUID
	Path             string
	CurrentVersionID uuid.UUID
	LatestIngested   *MemoryFactVersion
	Newest           *MemoryFactFileState
}

// MemoryFactRow is a fact in the fact graph.
type MemoryFactRow struct {
	ID                             uuid.UUID
	Fact                           string
	Relation                       string // the edge's name in Graphiti, e.g. USES
	SourceEntityID, TargetEntityID uuid.UUID
	SourceEntity, TargetEntity     string     // the entities' names as this fact's extraction saw them
	ValidAt, InvalidAt             *time.Time // when the fact became true and stopped being true, UTC; nil when unknown
	UpdatedAt                      time.Time  // when the fact row last changed, UTC
	InvalidatedBy                  *uuid.UUID
	Sources                        []uuid.UUID
}

// MemoryResolvedPair is a fact and file pair a curation already settled.
type MemoryResolvedPair struct {
	FactID, FileID  uuid.UUID
	CurationVersion int
}

// MemoryFactGraph is a repository's files, facts and versions as one read.
type MemoryFactGraph struct {
	Files    []MemoryFactFile
	Facts    []MemoryFactRow
	Versions map[uuid.UUID]MemoryFactVersion
	Resolved []MemoryResolvedPair
}

// MemoryProposalFile is one file a curation proposal rewrites.
type MemoryProposalFile struct {
	Path            string
	FileID          uuid.UUID
	BaseVersionID   uuid.UUID
	BaseVersion     int
	ProposedContent string
	ResultVersionID *uuid.UUID
}

// MemoryProposal is a curation proposal: rewrites of memory files that
// resolve contradictions the graph found.
type MemoryProposal struct {
	ID, RepoID uuid.UUID
	Status     string
	Reason     string
	IssueKeys  []string
	FactIDs    []uuid.UUID
	CreatedAt  time.Time
	Files      []MemoryProposalFile
}

// MemoryCurationFile is one file an accepted proposal writes.
type MemoryCurationFile struct {
	Path          string
	BaseVersionID uuid.UUID
	Content       string
	ContentHash   string
}

// MemoryCurationWrite accepts a proposal: the new versions it writes.
type MemoryCurationWrite struct {
	RepoID, ProposalID, UserID uuid.UUID
	Files                      []MemoryCurationFile
}

// MemoryEmbeddingDim is the width of the fact embedding column.
const MemoryEmbeddingDim = 768

// MemoryFactSearch is an authorized fact search. MemorySearch carries the
// query, the scope and Limit (rows to return). Vector is the query's
// embedding from Model, nil to rank by keyword alone. Pool caps each
// candidate list; MinSimilarity is the meaning list's cosine floor.
type MemoryFactSearch struct {
	MemorySearch
	Vector        []float32
	Model         string
	Pool          int
	MinSimilarity float64
}

// MemoryFactSearchHit is one ranked fact and its repository.
type MemoryFactSearchHit struct {
	FactID, RepoID          uuid.UUID
	RepoName, NamespaceSlug string
	Score                   float64
}

// MemoryFactText is a fact waiting for an embedding.
type MemoryFactText struct {
	ID   uuid.UUID
	Fact string
}
