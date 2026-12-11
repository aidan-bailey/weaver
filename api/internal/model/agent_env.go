package model

import (
	"time"

	"github.com/google/uuid"
)

// Agent environment variable scopes: which owner a variable belongs to.
const (
	AgentEnvScopeNamespace  = "namespace"
	AgentEnvScopeProject    = "project"
	AgentEnvScopeRepository = "repository"
)

// Agent environment limits. Name and value lengths count bytes.
const (
	MaxAgentEnvNameBytes  = 128
	MaxAgentEnvValueBytes = 8192
	MaxAgentEnvPerOwner   = 100 // variables one namespace, project or repository holds
	MaxAgentEnvNames      = 300 // default names of a repository, and names picked for one start
)

// AgentEnvVar is an environment variable an agent session can be given. ValueEnc
// is the encrypted value for a secret and the plain value otherwise. It has no
// JSON tags: handlers map it to a response struct, so no value is ever
// serialized by accident.
type AgentEnvVar struct {
	ID           uuid.UUID
	Scope        string
	NamespaceID  *uuid.UUID // owner, scope namespace
	ProjectID    *uuid.UUID // owner, scope project
	RepositoryID *uuid.UUID // owner, scope repository
	Name         string
	Secret       bool
	ValueEnc     string
	CreatedBy    *uuid.UUID
	UpdatedBy    *uuid.UUID
	CreatedAt    time.Time
	UpdatedAt    time.Time

	ProjectKey string // filled by Candidates only, for a project-scope variable
}

// AgentEnvSession is the loom session that holds an agent API key, with where
// its work item sits and the names of the variables it was given.
type AgentEnvSession struct {
	RowID        uuid.UUID // loom_sessions.id
	ProjectID    uuid.UUID // the work item's project
	NamespaceID  *uuid.UUID
	RepositoryID *uuid.UUID
	EnvNames     []string
}

// ValidAgentEnvName reports whether name is a legal variable name: ASCII
// letters, digits and underscores, not starting with a digit, at most
// MaxAgentEnvNameBytes long. Names are case-sensitive.
func ValidAgentEnvName(name string) bool {
	if name == "" || len(name) > MaxAgentEnvNameBytes {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case c == '_', c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z':
		case c >= '0' && c <= '9' && i > 0:
		default:
			return false
		}
	}
	return true
}
