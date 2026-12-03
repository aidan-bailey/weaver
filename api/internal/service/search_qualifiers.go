package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// ParsedSearchQuery holds the structured hierarchy qualifiers and remaining
// free-text search terms extracted from a raw search string.
type ParsedSearchQuery struct {
	Remainder       string
	ParentDisplayID string
	HasParent       *bool
	HasSubItems     *bool
	Dependency      string // model.DependencyBlocked or model.DependencyReady, from is:blocked / is:ready
}

// ParseSearchQualifiers extracts hierarchy and dependency search qualifiers
// (`parent:<id>`, `has:parent`, `-has:parent`, `has:sub-items`, `-has:sub-items`,
// `is:blocked`, `is:ready`) from raw,
// normalizing any parent display ID to uppercase and joining remaining tokens
// with single spaces.
func ParseSearchQualifiers(raw string) ParsedSearchQuery {
	var parsed ParsedSearchQuery
	tokens := strings.Fields(raw)
	if len(tokens) == 0 {
		return parsed
	}

	remainder := make([]string, 0, len(tokens))
	for _, tok := range tokens {
		lower := strings.ToLower(tok)
		switch {
		case lower == "has:parent":
			v := true
			parsed.HasParent = &v
		case lower == "-has:parent":
			v := false
			parsed.HasParent = &v
		case lower == "has:sub-items":
			v := true
			parsed.HasSubItems = &v
		case lower == "-has:sub-items":
			v := false
			parsed.HasSubItems = &v
		case lower == "is:blocked":
			parsed.Dependency = model.DependencyBlocked
		case lower == "is:ready":
			parsed.Dependency = model.DependencyReady
		case strings.HasPrefix(lower, "parent:") && len(tok) > len("parent:"):
			parsed.ParentDisplayID = strings.ToUpper(tok[len("parent:"):])
		default:
			remainder = append(remainder, tok)
		}
	}

	parsed.Remainder = strings.Join(remainder, " ")
	return parsed
}

// applyHierarchyFilter copies filter, parses hierarchy qualifiers out of Search
// while giving precedence to explicit structured fields, and resolves any
// ParentDisplayID within the caller's namespace and read permissions.
// Returns (effectiveFilter, false, nil) when ParentDisplayID cannot match any
// readable item in the same namespace so callers can return an empty list.
func (s *WorkItemService) applyHierarchyFilter(
	ctx context.Context,
	info *model.AuthInfo,
	project *model.Project,
	filter *model.WorkItemFilter,
) (model.WorkItemFilter, bool, error) {
	var effective model.WorkItemFilter
	if filter != nil {
		effective = *filter
		if len(filter.AssigneeIDs) > 0 {
			effective.AssigneeIDs = append([]uuid.UUID(nil), filter.AssigneeIDs...)
		}
	}

	parsed := ParseSearchQualifiers(effective.Search)
	effective.Search = parsed.Remainder

	mergeSearchQualifiers(&effective, parsed)

	if !effective.ParentNone && effective.ParentID == nil {
		parentDisplayID := strings.ToUpper(strings.TrimSpace(effective.ParentDisplayID))
		if parentDisplayID == "" {
			parentDisplayID = parsed.ParentDisplayID
		}
		if parentDisplayID != "" {
			parentID, found, err := s.resolveParentDisplayID(ctx, info, project, parentDisplayID)
			if err != nil {
				return effective, false, err
			}
			if !found {
				return effective, false, nil
			}
			effective.ParentID = parentID
		}
	}

	return effective, true, nil
}

// mergeSearchQualifiers applies the has:sub-items, is:blocked/is:ready and
// has:parent qualifiers to effective, unless an explicit structured field
// already sets that filter. has:parent also yields to an explicit parent.
func mergeSearchQualifiers(effective *model.WorkItemFilter, parsed ParsedSearchQuery) {
	if effective.HasSubItems == nil && parsed.HasSubItems != nil {
		effective.HasSubItems = parsed.HasSubItems
	}

	if effective.Dependency == "" {
		effective.Dependency = parsed.Dependency
	}

	hasExplicitParent := effective.ParentNone || effective.ParentID != nil || strings.TrimSpace(effective.ParentDisplayID) != ""
	if effective.HasParent == nil && !hasExplicitParent && parsed.HasParent != nil {
		effective.HasParent = parsed.HasParent
	}
}

// applyQualifiersAcross is applyHierarchyFilter for a list across projects:
// it parses the qualifiers out of Search into the filter. A parent:<display-id>
// qualifier is rejected (400), since a display ID's key is ambiguous across
// projects and namespaces.
func applyQualifiersAcross(filter *model.WorkItemFilter) error {
	parsed := ParseSearchQualifiers(filter.Search)
	if parsed.ParentDisplayID != "" {
		return model.NewKeyedError(model.ErrValidation, "parent_needs_project",
			"parent:<id> is not supported across projects; open a project to filter by parent", nil)
	}
	filter.Search = parsed.Remainder
	mergeSearchQualifiers(filter, parsed)
	return nil
}

func (s *WorkItemService) resolveParentDisplayID(
	ctx context.Context,
	info *model.AuthInfo,
	project *model.Project,
	displayID string,
) (*uuid.UUID, bool, error) {
	parentKey, parentNum, err := parseDisplayID(displayID)
	if err != nil {
		return nil, false, nil
	}

	var parentProj *model.Project
	if project.NamespaceID != nil {
		parentProj, err = s.projects.GetByKeyAndNamespace(ctx, *project.NamespaceID, parentKey)
	} else {
		parentProj, err = s.projects.GetByKey(ctx, parentKey)
	}
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("resolving parent project: %w", err)
	}

	if !projectsInSameNamespace(project, parentProj) {
		return nil, false, nil
	}

	canRead, err := s.hasReadAccess(ctx, info, parentProj.ID)
	if err != nil {
		return nil, false, err
	}
	if !canRead {
		return nil, false, nil
	}

	parentItem, err := s.items.GetByProjectAndNumber(ctx, parentProj.ID, parentNum)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("resolving parent work item: %w", err)
	}

	return &parentItem.ID, true, nil
}
