package model

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// Label scopes: where a label lives and so which items it can reach.
const (
	LabelScopeGlobal     = "global"
	LabelScopeNamespace  = "namespace"
	LabelScopeProject    = "project"
	LabelScopeRepository = "repository"
)

// Label size limits. Name and description lengths count runes.
const (
	MaxLabelNameLen        = 100
	MaxLabelDescriptionLen = 500
)

// Work item event types written when a label is applied to or removed from an item.
const (
	WorkItemEventLabeled   = "labeled"
	WorkItemEventUnlabeled = "unlabeled"
)

// LabelPresetColors are the colours a new label is offered. The migration that
// creates the labels table backfills from the same list.
var LabelPresetColors = []string{"#64748b", "#dc2626", "#ea580c", "#d97706", "#16a34a", "#0d9488", "#2563eb", "#4f46e5", "#9333ea", "#db2777"}

// Label is a label record. It has no JSON tags: handlers map it to a DTO.
type Label struct {
	ID           uuid.UUID
	Scope        string
	NamespaceID  *uuid.UUID // owner, scope namespace
	ProjectID    *uuid.UUID // owner, scope project
	RepositoryID *uuid.UUID // owner, scope repository
	Name         string
	Color        string
	Description  string
	CreatedBy    *uuid.UUID
	CreatedAt    time.Time
	UpdatedAt    time.Time

	// Filled by queries, never written.
	NamespaceSlug    string     // scope namespace
	ProjectKey       string     // scope project
	RepositoryName   string     // scope repository
	OwnerNamespaceID *uuid.UUID // namespace of the owner: its own, its project's or its repository's
	ItemCount        int        // live items carrying it
}

// ParseLabelID reports whether a label entry is an id: only the canonical
// 36-character form (8-4-4-4-12 hex digits, either case) counts, so a label
// named with 32 hex digits, or with braces or urn:uuid: around an id, stays a
// name. The web app's isUuidShaped (web/src/utils/labelFilter.ts) agrees.
func ParseLabelID(entry string) (uuid.UUID, bool) {
	if len(entry) != 36 {
		return uuid.Nil, false
	}
	id, err := uuid.Parse(entry)
	return id, err == nil
}

// QualifiedName is the name an item shows: repository labels carry their
// repository's name as a prefix, every other scope shows the bare name.
func (l Label) QualifiedName() string {
	return qualifiedLabelName(l.Scope, l.RepositoryName, l.Name)
}

// ItemLabel is the form of the label an item carries.
func (l Label) ItemLabel() ItemLabel {
	il := ItemLabel{
		ID:          l.ID,
		Name:        l.Name,
		Color:       l.Color,
		Description: l.Description,
		Scope:       l.Scope,
	}
	if l.Scope == LabelScopeRepository {
		il.RepositoryID = l.RepositoryID
		il.RepositoryName = l.RepositoryName
	}
	return il
}

// ItemLabel is a label as an item carries it.
type ItemLabel struct {
	ID             uuid.UUID  `json:"id"`
	Name           string     `json:"name"`
	Color          string     `json:"color"`
	Description    string     `json:"description"`
	Scope          string     `json:"scope"`
	RepositoryID   *uuid.UUID `json:"repository_id,omitempty"`
	RepositoryName string     `json:"repository_name,omitempty"`
}

// QualifiedName is the name an item shows; see Label.QualifiedName.
func (l ItemLabel) QualifiedName() string {
	return qualifiedLabelName(l.Scope, l.RepositoryName, l.Name)
}

func qualifiedLabelName(scope, repositoryName, name string) string {
	if scope == LabelScopeRepository && repositoryName != "" {
		return repositoryName + "/" + name
	}
	return name
}

// LabelPeer is a same-named label with what the duplicate rule needs: for a
// project label the repositories assigned to its project, for a repository
// label the live projects it is assigned to.
type LabelPeer struct {
	Label
	LinkedIDs []uuid.UUID
}

// ItemRef names a work item and the project it belongs to.
type ItemRef struct{ ID, ProjectID uuid.UUID }

// LabelTx is what a duplicate-rule check may do inside the rule lock. It lives
// here because the repository passes it to a callback the service supplies.
type LabelTx interface {
	Get(ctx context.Context, id uuid.UUID) (*Label, error) // ErrNotFound when the label is gone
	// ProjectNamespace is the project's namespace as the lock sees it (nil for
	// none); ErrNotFound when the project is gone or soft-deleted.
	ProjectNamespace(ctx context.Context, projectID uuid.UUID) (*uuid.UUID, error)
	Peers(ctx context.Context, name string, excludeID *uuid.UUID) ([]LabelPeer, error)
	Insert(ctx context.Context, l *Label) error // sets ID (uuid v4), CreatedAt, UpdatedAt
	Update(ctx context.Context, l *Label) error // name, color, description, updated_at
}

// StrippedLabel is a label removed from an item as a side effect of a change
// in reach, kept so the caller can write the item's unlabeled event.
type StrippedLabel struct {
	WorkItemID, ProjectID uuid.UUID
	Label                 ItemLabel
}
