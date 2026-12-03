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
