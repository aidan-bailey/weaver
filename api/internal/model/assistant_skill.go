package model

import (
	"time"

	"github.com/google/uuid"
)

// Where an assistant skill applies.
const (
	AssistantSkillScopeGlobal    = "global"
	AssistantSkillScopeNamespace = "namespace"
	AssistantSkillScopeProject   = "project"
	AssistantSkillScopeUser      = "user"
)

// AssistantSkill is a named markdown instruction a user invokes with /name or
// /me:name in the assistant panel. ScopeID is nil exactly for the global
// scope. Version is the current version's number; UpdatedBy and UpdatedByName
// are the current version's editor (nil for the built-in skill's seed).
type AssistantSkill struct {
	ID            uuid.UUID
	Scope         string
	ScopeID       *uuid.UUID
	Name          string
	Description   string
	Body          string
	Version       int
	CreatedBy     *uuid.UUID
	CreatedAt     time.Time
	UpdatedAt     time.Time
	DeletedAt     *time.Time
	UpdatedBy     *uuid.UUID
	UpdatedByName *string
}

// AssistantSkillVersion is one entry of a skill's append-only history. Body is
// empty in lists.
type AssistantSkillVersion struct {
	ID           uuid.UUID
	SkillID      uuid.UUID
	Version      int
	Name         string
	Description  string
	Body         string
	RestoredFrom *int
	EditedBy     *uuid.UUID
	EditedByName *string
	EditedAt     time.Time
}

// AssistantSkillWrite is an edit or a restore of a skill: a nil Name,
// Description or Body keeps the current value. RestoredFrom is the version a
// restore copies, nil for a plain edit.
type AssistantSkillWrite struct {
	SkillID      uuid.UUID
	Name         *string
	Description  *string
	Body         *string
	RestoredFrom *int
	EditedBy     uuid.UUID
}

// Apply returns cur with the write's non-nil fields set, and whether any of
// the three texts differs from cur. It does not touch Version or timestamps.
func (w AssistantSkillWrite) Apply(cur AssistantSkill) (next AssistantSkill, changed bool) {
	next = cur
	if w.Name != nil && *w.Name != cur.Name {
		next.Name, changed = *w.Name, true
	}
	if w.Description != nil && *w.Description != cur.Description {
		next.Description, changed = *w.Description, true
	}
	if w.Body != nil && *w.Body != cur.Body {
		next.Body, changed = *w.Body, true
	}
	return next, changed
}

// AssistantSkillRef names the skill version a user message invoked; the
// message stores it.
type AssistantSkillRef struct {
	ID      uuid.UUID `json:"id"`
	Scope   string    `json:"scope"`
	Name    string    `json:"name"`
	Version int       `json:"version"`
}

// AssistantSkillsInEffect is what a user can invoke in a context: the shared
// skills (project, namespace and global, after precedence) and the user's own.
type AssistantSkillsInEffect struct {
	Shared   []AssistantSkill
	Personal []AssistantSkill
}
