package model

import (
	"strings"
	"time"

	"github.com/google/uuid"
)

// Global roles
const (
	RoleAdmin = "admin"
	RoleUser  = "user"
)

// User kinds. The kind is the only thing that tells an agent from a person.
const (
	UserKindPerson = "person"
	UserKindAgent  = "agent"
)

// Reserved email domains: Weaver makes up addresses on them, and nobody
// receives mail there.
const (
	// AgentEmailDomain holds the address of every agent user.
	AgentEmailDomain = "agents.weaver.local"
	// OAuthEmailDomain holds the address of an OAuth sign-up whose provider
	// gave no verified email.
	OAuthEmailDomain = "oauth.weaver.local"
)

// ReservedEmail reports whether addr is on a reserved domain.
func ReservedEmail(addr string) bool {
	at := strings.LastIndex(addr, "@")
	if at < 0 {
		return false
	}
	domain := addr[at+1:]
	return strings.EqualFold(domain, AgentEmailDomain) || strings.EqualFold(domain, OAuthEmailDomain)
}

// AgentUserEmail returns the address of the agent user for a session agent. It
// is built from the agent's id, which never changes and is never reused.
func AgentUserEmail(agentID uuid.UUID) string {
	return "agent-" + agentID.String() + "@" + AgentEmailDomain
}

// User represents an internal user of the system.
type User struct {
	ID                  uuid.UUID  `json:"id"`
	Email               string     `json:"email"`
	DisplayName         string     `json:"display_name"`
	PasswordHash        string     `json:"-"`
	GlobalRole          string     `json:"global_role"`
	AvatarURL           *string    `json:"avatar_url,omitempty"`
	IsActive            bool       `json:"is_active"`
	ForcePasswordChange bool       `json:"force_password_change"`
	MaxProjects         *int       `json:"max_projects,omitempty"`
	MaxNamespaces       *int       `json:"max_namespaces,omitempty"`
	LastLoginAt         *time.Time `json:"last_login_at,omitempty"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
	// Kind is UserKindPerson or UserKindAgent.
	Kind string `json:"kind"`
	// AgentID is the session agent an agent user stands for; nil for a person.
	AgentID *uuid.UUID `json:"agent_id,omitempty"`
	// AgentIcon is the icon of the agent user's agent, read-only; empty for a
	// person.
	AgentIcon string `json:"-"`
	// AgentDeleted says that the agent user's agent was deleted, read-only;
	// false for a person.
	AgentDeleted bool `json:"-"`
}

// IsAgent reports whether the user is an agent.
func (u *User) IsAgent() bool {
	return u.Kind == UserKindAgent
}

// UserWithNamespaces wraps a User with the slugs of namespaces they belong to,
// so callers can decide whether the user is already a member of a particular
// namespace without making a second round-trip.
type UserWithNamespaces struct {
	User
	NamespaceSlugs []string `json:"namespace_slugs"`
}

// APIKey represents an API key for programmatic access (user or system).
type APIKey struct {
	ID          uuid.UUID  `json:"id"`
	UserID      *uuid.UUID `json:"user_id,omitempty"`
	Type        string     `json:"type"`
	Name        string     `json:"name"`
	KeyHash     string     `json:"-"`
	KeyPrefix   string     `json:"key_prefix"`
	Permissions []string   `json:"permissions"`
	ProjectID   *uuid.UUID `json:"project_id,omitempty"`
	CreatedBy   *uuid.UUID `json:"created_by,omitempty"`
	LastUsedAt  *time.Time `json:"last_used_at,omitempty"`
	ExpiresAt   *time.Time `json:"expires_at,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
}
