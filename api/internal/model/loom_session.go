package model

import (
	"time"

	"github.com/google/uuid"
)

// LoomSessionStarting is a session row's status until Weaver first reads the
// session from loom.
const LoomSessionStarting = "starting"

// LoomSession is a loom agent session Weaver started for a work item. Status,
// SessionGroup, Verdict and WaitReason are loom's values as last seen.
// Handlers map it to a response DTO.
type LoomSession struct {
	ID                 uuid.UUID
	WorkItemID         uuid.UUID
	SourceRepositoryID *uuid.UUID
	LoomWorkspace      string
	LoomSessionID      *int64 // nil until loom created the session
	Title              string
	StartedBy          *uuid.UUID
	APIKeyID           *uuid.UUID // the minted agent key; nil once revoked
	Status             string
	SessionGroup       *string
	Verdict            *string
	WaitReason         *string
	SyncedAt           *time.Time
	SyncError          *string // an error key: loom_unreachable or loom_unauthorized
	EndedAt            *time.Time
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

// LoomSessionState is the part of loom's session record Weaver stores.
// Empty strings mean loom sent no value.
type LoomSessionState struct {
	Status     string
	Group      string
	Verdict    string
	WaitReason string
}

// ActiveLoomSession is an active session with the fields the Agents page shows
// from its work item and repository. RepoName and RepoFullName are nil when the
// repository was deleted.
type ActiveLoomSession struct {
	LoomSession
	ItemNumber   int
	ItemTitle    string
	RepoName     *string
	RepoFullName *string
}

// NeedsYouLoomSession is a session waiting on its item's assignee (needs-you or done),
// with what the Feed shows from its item, project, namespace and repository, and
// the assignee's project role.
type NeedsYouLoomSession struct {
	ActiveLoomSession
	ProjectKey    string
	ProjectName   string
	NamespaceSlug string
	NamespaceName string // namespaces.display_name
	Role          string // the user's project role
}
