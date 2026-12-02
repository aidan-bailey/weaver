package service

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
)

var (
	checkedCheckboxRe   = regexp.MustCompile(`^\s*[-*+]\s+\[[xX]\]\s+`)
	uncheckedCheckboxRe = regexp.MustCompile(`^(\s*[-*+]\s+\[ \]\s+)(.+)$`)
	checkboxDisplayIDRe = regexp.MustCompile(`^[A-Z][A-Z0-9_]*-\d+$`)
)

// CreateSubItemFromCheckboxInput holds the input for promoting a markdown task-list
// checkbox line in a work item's description into a tracked sub-item.
type CreateSubItemFromCheckboxInput struct {
	LineNumber   int
	ExpectedLine string
	Type         string
	ProjectKey   string
}

// CheckboxSubItemResult holds the created sub-item and the updated parent description.
type CheckboxSubItemResult struct {
	SubItem     *model.SubItemDetail
	Description string
}

// ParseAndRewriteCheckboxLine validates that lineNumber (1-based) in description matches
// expectedLine and contains an unchecked markdown checkbox whose text is not already a
// display ID, returning the extracted title and the description with that line rewritten
// to reference displayID.
func ParseAndRewriteCheckboxLine(description string, lineNumber int, expectedLine string, displayID string) (title string, rewritten string, err error) {
	normalized := strings.ReplaceAll(description, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	if lineNumber < 1 || lineNumber > len(lines) || lines[lineNumber-1] != strings.TrimRight(expectedLine, "\r") {
		return "", "", model.NewKeyedError(model.ErrConflict, "description_changed",
			"description has changed since it was loaded", nil)
	}

	line := lines[lineNumber-1]
	if checkedCheckboxRe.MatchString(line) {
		return "", "", model.NewKeyedError(model.ErrValidation, "checkbox_already_checked",
			"checked checkboxes cannot be converted to sub-items", nil)
	}

	matches := uncheckedCheckboxRe.FindStringSubmatch(line)
	if matches == nil {
		return "", "", model.NewKeyedError(model.ErrValidation, "checkbox_invalid_line",
			"line is not an unchecked task list item", nil)
	}

	title = strings.TrimSpace(matches[2])
	if title == "" || checkboxDisplayIDRe.MatchString(title) {
		return "", "", model.NewKeyedError(model.ErrValidation, "checkbox_already_sub_item",
			"checkbox is already linked to a sub-item", nil)
	}

	lines[lineNumber-1] = matches[1] + displayID
	return title, strings.Join(lines, "\n"), nil
}

// CreateSubItemFromCheckbox atomically promotes an unchecked markdown checkbox line in a
// parent work item's description into a new sub-item, rewrites the line to reference the
// sub-item's display ID, records a description revision (re-anchoring inline comments),
// and emits a description change event.
func (s *WorkItemService) CreateSubItemFromCheckbox(
	ctx context.Context,
	info *model.AuthInfo,
	projectKey string,
	itemNumber int,
	input CreateSubItemFromCheckboxInput,
) (*CheckboxSubItemResult, error) {
	parentProject, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return nil, fmt.Errorf("resolving parent project: %w", err)
	}

	if err := s.requireRole(ctx, info, parentProject.ID,
		model.ProjectRoleOwner, model.ProjectRoleAdmin, model.ProjectRoleMember); err != nil {
		return nil, err
	}

	if input.ProjectKey != "" && input.ProjectKey != parentProject.Key {
		targetProject, err := s.projects.GetByKey(ctx, input.ProjectKey)
		if err != nil {
			return nil, fmt.Errorf("resolving target project: %w", err)
		}
		if err := s.requireRole(ctx, info, targetProject.ID,
			model.ProjectRoleOwner, model.ProjectRoleAdmin, model.ProjectRoleMember); err != nil {
			return nil, err
		}
	}

	parent, err := s.items.GetByProjectAndNumber(ctx, parentProject.ID, itemNumber)
	if err != nil {
		return nil, fmt.Errorf("resolving parent work item: %w", err)
	}

	oldDesc := ""
	if parent.Description != nil {
		oldDesc = *parent.Description
	}

	title, _, err := ParseAndRewriteCheckboxLine(oldDesc, input.LineNumber, input.ExpectedLine, "")
	if err != nil {
		return nil, err
	}

	targetKey := parentProject.Key
	if input.ProjectKey != "" {
		targetKey = input.ProjectKey
	}

	itemType := input.Type
	if itemType == "" {
		itemType = model.WorkItemTypeTask
	}

	priority := parent.Priority
	if priority == "" {
		priority = model.PriorityMedium
	}

	var newDesc string
	createdItem, err := s.createWorkItem(ctx, info, targetKey, CreateWorkItemInput{
		Type:     itemType,
		Title:    title,
		Priority: priority,
		ParentID: &parent.ID,
	}, func(item *model.WorkItem) error {
		rewritten, txErr := s.items.CreateWithParentDescriptionUpdate(
			ctx,
			item,
			parent.ID,
			parent.Description,
			func(displayID string) (string, error) {
				_, updatedDesc, parseErr := ParseAndRewriteCheckboxLine(oldDesc, input.LineNumber, input.ExpectedLine, displayID)
				return updatedDesc, parseErr
			},
		)
		if txErr != nil {
			return txErr
		}
		newDesc = rewritten
		return nil
	})
	if err != nil {
		return nil, err
	}

	detail, err := s.getSubItemDetail(ctx, parent.ID, createdItem.ID)
	if err != nil {
		return nil, err
	}

	if err := s.recordDescriptionRevision(ctx, parent.ID, info, newDesc); err != nil {
		log.Ctx(ctx).Warn().Err(err).Str("work_item_id", parent.ID.String()).
			Msg("failed to record description revision")
	}

	s.recordFieldChange(ctx, parent.ID, info, "description", oldDesc, newDesc)
	publishEmbedIndex(ctx, s.publisher, s.embedCache, model.EntityTypeWorkItem, parent.ID, &parentProject.ID)

	return &CheckboxSubItemResult{
		SubItem:     detail,
		Description: newDesc,
	}, nil
}
