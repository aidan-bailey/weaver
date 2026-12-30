package model

import (
	"time"

	"github.com/google/uuid"
)

// Source repository providers. A provider decides whether metadata can be fetched.
const (
	SourceRepoProviderGitHub  = "github"
	SourceRepoProviderGeneric = "generic"
)

// Source repository sync statuses.
const (
	SourceRepoSyncPending     = "pending"
	SourceRepoSyncOK          = "ok"
	SourceRepoSyncError       = "error"
	SourceRepoSyncUnsupported = "unsupported"
)

// Source repository sync error keys. They are stored in sync_error and the web
// app translates them as errors.<key>, so never rename one.
const (
	SourceRepoErrNotFound    = "repo_not_found"
	SourceRepoErrAuthFailed  = "repo_auth_failed"
	SourceRepoErrRateLimited = "repo_rate_limited"
	SourceRepoErrFetchFailed = "repo_fetch_failed"
)

// EventRepositorySync is published (subject weaver.repository.sync) to ask the
// worker to fetch a repository's metadata. The worker's RepoSyncTask returns
// this from Name().
const EventRepositorySync = "repository.sync"

// Work item event types recorded when a repository is linked or unlinked.
const (
	WorkItemEventRepositoryLinked   = "repository_linked"
	WorkItemEventRepositoryUnlinked = "repository_unlinked"
)

// SourceRepo is a source code repository in a namespace's catalog. It has no
// JSON tags on purpose: handlers map it to a DTO, so the encrypted token can
// never be serialized by accident.
type SourceRepo struct {
	ID            uuid.UUID
	NamespaceID   uuid.UUID
	Name          string
	URL           string
	Provider      string
	TokenEnc      *string // AES-256-GCM ciphertext from crypto.Encryptor
	FullName      *string
	Description   *string
	DefaultBranch *string
	Visibility    *string
	Archived      *bool
	Stars         *int
	SyncStatus    string
	SyncError     *string
	LastSyncedAt  *time.Time // time of the last sync attempt, successful or not
	LoomWorkspace *string    // the loom workspace name agent sessions use; nil when unmapped
	// CodeIntelligence is the admin's switch to index the repository's mirror
	// for code intelligence; the service lists only repositories it is on for.
	CodeIntelligence bool
	// CodeGraph is the admin's switch to build a code graph of the repository
	// after each sync of its default branch.
	CodeGraph bool
	// AuthSource is one of SourceRepoAuth*, set by SourceRepoService on the
	// repositories it returns; empty where it was not computed.
	AuthSource string
	// Mirror is the repository's mirror status, set by SourceRepoService on
	// catalog and project responses; nil where it was not computed.
	Mirror *SourceRepoMirror
	// CloneURL is Weaver's git URL for the repository's copy, set by
	// SourceRepoService where hosting is on and the response is annotated; nil
	// otherwise.
	CloneURL  *string
	CreatedBy uuid.UUID
	CreatedAt time.Time
	UpdatedAt time.Time
}

// CodeIntelligenceRepo is a repository the code intelligence service indexes:
// its ID and the name the service shows (the provider's full name, else the
// catalog name).
type CodeIntelligenceRepo struct {
	ID   uuid.UUID
	Name string
}

// HasToken reports whether an access token is stored for the repository.
func (r *SourceRepo) HasToken() bool {
	return r.TokenEnc != nil && *r.TokenEnc != ""
}

// SourceRepoMetadata is the provider metadata a successful sync writes.
type SourceRepoMetadata struct {
	FullName      string
	Description   string
	DefaultBranch string
	Visibility    string
	Archived      bool
	Stars         int
}

// SourceRepoSyncResult is the outcome of one sync attempt.
type SourceRepoSyncResult struct {
	Status   string              // one of SourceRepoSync*
	ErrorKey *string             // set when Status is SourceRepoSyncError
	Metadata *SourceRepoMetadata // set when Status is SourceRepoSyncOK
	SyncedAt time.Time
}

// WorkItemSourceRepo is a repository linked to a work item.
type WorkItemSourceRepo struct {
	SourceRepo
	Assigned bool // the repository is still assigned to the item's project
	LinkedBy uuid.UUID
	LinkedAt time.Time
}

// WorkItemRepoSummary is a lightweight summary of a repository linked to a work item.
type WorkItemRepoSummary struct {
	ID       uuid.UUID `json:"id"`
	Name     string    `json:"name"`
	URL      string    `json:"url"`
	Provider string    `json:"provider"`
}

// RepositorySyncEvent is the payload of EventRepositorySync. It carries only
// the ID: the worker loads and decrypts the token itself, so no secret is
// ever persisted in JetStream.
type RepositorySyncEvent struct {
	RepositoryID uuid.UUID `json:"repository_id"`
}

// ScopedSourceRepo is a repository in a cross-namespace listing: the
// repository, its namespace's display fields and the projects in the caller's
// scope that link it (none for a catalog repository no scoped project uses).
type ScopedSourceRepo struct {
	Repo             SourceRepo
	NamespaceSlug    string
	NamespaceName    string
	NamespaceIcon    string // COALESCE(ns.icon, 'building2')
	NamespaceColor   string // COALESCE(ns.color, 'slate')
	LinkedProjectIDs []uuid.UUID
}

// Page sizes of the cross-namespace repository listing.
const (
	DefaultSourceRepoPageLimit = 50
	MaxSourceRepoPageLimit     = 100
)
