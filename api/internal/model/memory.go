package model

import (
	"time"

	"github.com/google/uuid"
)

// Who made a memory file version.
const (
	MemoryAuthorClaude   = "claude"   // written by Claude, through the Loom Agent user
	MemoryAuthorHuman    = "human"    // written by any other user
	MemoryAuthorCuration = "curation" // written by Weaver's own curation (server-side only)
)

// Where a searched file stands: the hit's version is its current one, an older
// one, or the file is deleted.
const (
	MemoryStatusCurrent    = "current"
	MemoryStatusSuperseded = "superseded"
	MemoryStatusDeleted    = "deleted"
)

// MemoryVersion is one version of a repository memory file. Content and
// ContentHash are nil on a tombstone (Deleted); history lists leave Content
// nil too.
type MemoryVersion struct {
	ID              uuid.UUID
	FileID          uuid.UUID
	Path            string
	Version         int
	Deleted         bool
	Content         *string
	ContentHash     *string
	Author          string
	UserID          *uuid.UUID
	UserDisplayName *string
	LoomWorkspace   *string
	LoomSession     *string
	Agent           *string
	CreatedAt       time.Time
}

// MemoryWriteMeta is what Loom says about where a write came from.
type MemoryWriteMeta struct {
	LoomWorkspace *string
	LoomSession   *string
	Agent         *string
}

// MemoryWrite is a validated write of a memory file's content.
type MemoryWrite struct {
	RepoID       uuid.UUID
	Path         string
	Content      string
	ContentHash  string
	Author       string
	UserID       *uuid.UUID
	Meta         MemoryWriteMeta
	MaxLiveFiles int // refuse a write that would make the repository's live files exceed this
}

// MemoryDelete is a validated delete of a memory file.
type MemoryDelete struct {
	RepoID uuid.UUID
	Path   string
	Author string
	UserID *uuid.UUID
	Meta   MemoryWriteMeta
}

// MemorySearch is a search the service has already authorized. RepoID set:
// that one repository. Otherwise All, or the catalogs of NamespaceIDs and the
// repositories linked to ProjectIDs. Limit is the number of rows to return.
type MemorySearch struct {
	Query        string
	RepoID       *uuid.UUID
	All          bool
	NamespaceIDs []uuid.UUID
	ProjectIDs   []uuid.UUID
	Limit        int
}

// MemorySearchHit is the version that represents one file. Version.Content is nil.
type MemorySearchHit struct {
	Version        MemoryVersion
	RepoID         uuid.UUID
	RepoName       string
	NamespaceSlug  string
	CurrentVersion int
	Status         string
	DeletedAt      *time.Time
	Snippet        string
	Rank           float64
}
