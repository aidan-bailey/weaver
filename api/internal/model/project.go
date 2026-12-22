package model

import (
	"time"

	"github.com/google/uuid"
)

// Project member roles
const (
	ProjectRoleOwner    = "owner"
	ProjectRoleAdmin    = "admin"
	ProjectRoleMember   = "member"
	ProjectRoleViewer   = "viewer"
	ProjectRoleCustomer = "customer"
)

// AvailableProjectRoles returns all project roles that can be assigned to members.
func AvailableProjectRoles() []string {
	return []string{
		ProjectRoleOwner,
		ProjectRoleAdmin,
		ProjectRoleMember,
		ProjectRoleViewer,
		ProjectRoleCustomer,
	}
}

// Project represents a top-level organizational unit.
type Project struct {
	ID                uuid.UUID  `json:"id"`
	Name              string     `json:"name"`
	Key               string     `json:"key"`
	Description       *string    `json:"description,omitempty"`
	NamespaceID       *uuid.UUID `json:"namespace_id,omitempty"`
	DefaultWorkflowID *uuid.UUID `json:"default_workflow_id,omitempty"`
	// HomeSourceRepositoryID is the project's home repository: the one an
	// agent session runs in for an item with no repository or several. It is
	// read-only here; ProjectSourceRepoRepository.SetHome writes it.
	HomeSourceRepositoryID *uuid.UUID           `json:"home_source_repository_id,omitempty"`
	BusinessHours          *BusinessHoursConfig `json:"business_hours,omitempty"`
	// AgentWalls are the acts that need a person in this project. Its zero
	// value has every wall down, so AgentWallsLoaded says whether they were
	// read: until it is set nothing may take a false wall for an open one.
	AgentWalls       AgentWalls `json:"agent_walls"`
	AgentWallsLoaded bool       `json:"-"`
	ItemCounter      int        `json:"item_counter"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
	DeletedAt        *time.Time `json:"-"`
}

// AgentWalls are a project's four switches. While one is on, an agent user
// can't do that act in the project: a person has to.
type AgentWalls struct {
	Merge  bool `json:"merge"`  // landing a session's branch
	Push   bool `json:"push"`   // pushing a session's branch
	Done   bool `json:"done"`   // finishing or cancelling an item
	Delete bool `json:"delete"` // deleting an item, a comment or an attachment
}

// AgentWallsPatch is a change to some of the switches; a nil field leaves its
// switch as it is.
type AgentWallsPatch struct {
	Merge  *bool `json:"merge"`
	Push   *bool `json:"push"`
	Done   *bool `json:"done"`
	Delete *bool `json:"delete"`
}

// Apply returns walls with p's changes made. A nil patch changes nothing.
func (p *AgentWallsPatch) Apply(walls AgentWalls) AgentWalls {
	if p == nil {
		return walls
	}
	for _, c := range []struct {
		to   *bool
		wall *bool
	}{
		{p.Merge, &walls.Merge}, {p.Push, &walls.Push}, {p.Done, &walls.Done}, {p.Delete, &walls.Delete},
	} {
		if c.to != nil {
			*c.wall = *c.to
		}
	}
	return walls
}

// ProjectNamespaceInfo maps a project key to its namespace slug, display name, icon, and color.
type ProjectNamespaceInfo struct {
	ProjectKey     string `json:"project_key"`
	NamespaceSlug  string `json:"namespace_slug"`
	NamespaceName  string `json:"namespace_name"`
	NamespaceIcon  string `json:"namespace_icon"`
	NamespaceColor string `json:"namespace_color"`
}

// ProjectSummary holds aggregate counts for a project list view.
type ProjectSummary struct {
	MemberCount     int `json:"member_count"`
	OpenCount       int `json:"open_count"`
	InProgressCount int `json:"in_progress_count"`
}

// ProjectWithSummary combines a project with its summary counts.
type ProjectWithSummary struct {
	Project
	ProjectSummary
	MemberRole string `json:"member_role,omitempty"`
}

// ProjectMember associates a user with a project and their role within it.
type ProjectMember struct {
	ID        uuid.UUID `json:"id"`
	ProjectID uuid.UUID `json:"project_id"`
	UserID    uuid.UUID `json:"user_id"`
	Role      string    `json:"role"`
	CreatedAt time.Time `json:"created_at"`
}

// ProjectMemberWithUser includes user details alongside the membership.
type ProjectMemberWithUser struct {
	ProjectMember
	Email       string  `json:"email"`
	DisplayName string  `json:"display_name"`
	AvatarURL   *string `json:"avatar_url,omitempty"`
	Kind        string  `json:"kind"`
	AgentIcon   string  `json:"agent_icon,omitempty"`
}

// ProjectTypeWorkflow maps a work item type to a specific workflow within a project.
type ProjectTypeWorkflow struct {
	ID           uuid.UUID `json:"id"`
	ProjectID    uuid.UUID `json:"project_id"`
	WorkItemType string    `json:"work_item_type"`
	WorkflowID   uuid.UUID `json:"workflow_id"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// ProjectMemberWithProject includes project details alongside the membership.
type ProjectMemberWithProject struct {
	ProjectMember
	ProjectName   string `json:"project_name"`
	ProjectKey    string `json:"project_key"`
	OwnerCount    int    `json:"owner_count"`
	NamespaceSlug string `json:"namespace_slug,omitempty"`
}

// Invite represents a shareable or personal email invite to join a project
// or a namespace. Exactly one of ProjectID / NamespaceID is set per invite.
type Invite struct {
	ID            uuid.UUID  `json:"id"`
	ProjectID     *uuid.UUID `json:"project_id,omitempty"`
	NamespaceID   *uuid.UUID `json:"namespace_id,omitempty"`
	Code          string     `json:"code"`
	Role          string     `json:"role"`
	CreatedBy     uuid.UUID  `json:"created_by"`
	CreatedByName string     `json:"created_by_name"`
	InviteeEmail  *string    `json:"invitee_email,omitempty"`
	ExpiresAt     *time.Time `json:"expires_at,omitempty"`
	MaxUses       int        `json:"max_uses"`
	UseCount      int        `json:"use_count"`
	CreatedAt     time.Time  `json:"created_at"`
}

// ProjectInviteInfo is a public-facing view of an invite for the join page.
type ProjectInviteInfo struct {
	ProjectName string `json:"project_name"`
	ProjectKey  string `json:"project_key"`
	Role        string `json:"role"`
	Expired     bool   `json:"expired"`
	Full        bool   `json:"full"`
}
