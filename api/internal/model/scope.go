package model

import (
	"slices"

	"github.com/google/uuid"
)

// ScopedProject is one project the caller may see in a cross-namespace view,
// with the namespace display fields and the caller's role in it.
type ScopedProject struct {
	ProjectID      uuid.UUID
	ProjectKey     string
	ProjectName    string
	NamespaceID    uuid.UUID
	NamespaceSlug  string
	NamespaceName  string
	NamespaceIcon  string // COALESCE(ns.icon, 'building2')
	NamespaceColor string // COALESCE(ns.color, 'slate')
	Role           string // caller's project role; "" for an admin who is not a member
}

// ProjectScope is everything a user may see across namespaces. It is built
// only by ProjectService.ResolveScope, which is the authorization boundary for
// the global list endpoints.
type ProjectScope struct {
	Projects    []ScopedProject
	AllProjects bool // admin without hide_non_member_projects
}

// IDs returns the project IDs in scope, in Projects order.
func (s *ProjectScope) IDs() []uuid.UUID {
	ids := make([]uuid.UUID, len(s.Projects))
	for i := range s.Projects {
		ids[i] = s.Projects[i].ProjectID
	}
	return ids
}

// ByID indexes the projects in scope by project ID.
func (s *ProjectScope) ByID() map[uuid.UUID]ScopedProject {
	m := make(map[uuid.UUID]ScopedProject, len(s.Projects))
	for _, p := range s.Projects {
		m[p.ProjectID] = p
	}
	return m
}

// NamespaceIDs returns the distinct namespace IDs of the projects in scope,
// in first-seen order.
func (s *ProjectScope) NamespaceIDs() []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(s.Projects))
	for _, p := range s.Projects {
		if !slices.Contains(ids, p.NamespaceID) {
			ids = append(ids, p.NamespaceID)
		}
	}
	return ids
}

// ScopeQuery narrows a resolved scope. Empty fields mean no narrowing.
type ScopeQuery struct {
	Namespaces []string // slugs; "default" = the default namespace
	Projects   []string // "<ns>/<KEY>" or bare "<KEY>"
}
