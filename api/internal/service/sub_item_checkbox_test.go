package service

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

func TestParseAndRewriteCheckboxLine_UncheckedBasic(t *testing.T) {
	desc := "Overview\n- [ ] Write migration\n  - [ ] Nested detail\nFooter"
	title, rewritten, err := ParseAndRewriteCheckboxLine(desc, 2, "- [ ] Write migration", "PROJ-42")
	if err != nil {
		t.Fatalf("ParseAndRewriteCheckboxLine returned unexpected error: %v", err)
	}
	if title != "Write migration" {
		t.Fatalf("expected title %q, got %q", "Write migration", title)
	}
	want := "Overview\n- [ ] PROJ-42\n  - [ ] Nested detail\nFooter"
	if rewritten != want {
		t.Fatalf("expected rewritten:\n%q\ngot:\n%q", want, rewritten)
	}
}

func TestParseAndRewriteCheckboxLine_IndentedAndAltBullets(t *testing.T) {
	desc := "Intro\n  * [ ]   Trimmed title  \n+ [ ] Second task"
	title, rewritten, err := ParseAndRewriteCheckboxLine(desc, 2, "  * [ ]   Trimmed title  ", "PROJ-9")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if title != "Trimmed title" {
		t.Fatalf("expected title %q, got %q", "Trimmed title", title)
	}
	want := "Intro\n  * [ ]   PROJ-9\n+ [ ] Second task"
	if rewritten != want {
		t.Fatalf("expected %q, got %q", want, rewritten)
	}
}

func TestParseAndRewriteCheckboxLine_CRLF(t *testing.T) {
	desc := "Header line\r\n- [ ] Ship feature\r\n  - [ ] Sub note\r\nTrailing context\r\n"

	// Client may send expectedLine with or without trailing \r.
	for _, expected := range []string{"- [ ] Ship feature", "- [ ] Ship feature\r"} {
		title, rewritten, err := ParseAndRewriteCheckboxLine(desc, 2, expected, "PROJ-42")
		if err != nil {
			t.Fatalf("ParseAndRewriteCheckboxLine(%q) unexpected error: %v", expected, err)
		}
		if title != "Ship feature" {
			t.Fatalf("expected title %q, got %q", "Ship feature", title)
		}
		want := "Header line\n- [ ] PROJ-42\n  - [ ] Sub note\nTrailing context\n"
		if rewritten != want {
			t.Fatalf("expected rewritten %q, got %q", want, rewritten)
		}
	}
}

func TestParseAndRewriteCheckboxLine_RejectsCheckedBox(t *testing.T) {
	cases := []struct {
		name string
		line string
	}{
		{name: "lowercase x", line: "- [x] Already done"},
		{name: "uppercase X", line: "- [X] Done"},
		{name: "indented asterisk", line: "  * [x] Completed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := ParseAndRewriteCheckboxLine(tc.line, 1, tc.line, "PROJ-42")
			assertKeyedError(t, err, model.ErrValidation, "checkbox_already_checked", nil)
		})
	}
}

func TestParseAndRewriteCheckboxLine_RejectsAlreadyPromotedID(t *testing.T) {
	cases := []struct {
		name string
		line string
	}{
		{name: "standard display ID", line: "- [ ] PROJ-42"},
		{name: "underscore project key", line: "- [ ] MY_APP2-101"},
		{name: "empty title", line: "- [ ]   "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := ParseAndRewriteCheckboxLine(tc.line, 1, tc.line, "PROJ-99")
			assertKeyedError(t, err, model.ErrValidation, "checkbox_already_sub_item", nil)
		})
	}
}

func TestParseAndRewriteCheckboxLine_RejectsInvalidLine(t *testing.T) {
	cases := []string{
		"Just a paragraph",
		"- Plain bullet item",
		"1. Numbered list",
	}
	for _, line := range cases {
		_, _, err := ParseAndRewriteCheckboxLine(line, 1, line, "PROJ-42")
		assertKeyedError(t, err, model.ErrValidation, "checkbox_invalid_line", nil)
	}
}

func TestParseAndRewriteCheckboxLine_RejectsStaleExpectedLine(t *testing.T) {
	desc := "Line 1\n- [ ] Original task\nLine 3"

	t.Run("mismatched expectedLine", func(t *testing.T) {
		_, _, err := ParseAndRewriteCheckboxLine(desc, 2, "- [ ] Different task", "PROJ-42")
		assertKeyedError(t, err, model.ErrConflict, "description_changed", nil)
	})

	t.Run("lineNumber zero", func(t *testing.T) {
		_, _, err := ParseAndRewriteCheckboxLine(desc, 0, "- [ ] Original task", "PROJ-42")
		assertKeyedError(t, err, model.ErrConflict, "description_changed", nil)
	})

	t.Run("lineNumber past end", func(t *testing.T) {
		_, _, err := ParseAndRewriteCheckboxLine(desc, 4, "Line 3", "PROJ-42")
		assertKeyedError(t, err, model.ErrConflict, "description_changed", nil)
	})
}

func TestWorkItemService_CreateSubItemFromCheckbox_AtomicAndReanchorsComments(t *testing.T) {
	ctx := context.Background()
	s := newTestWorkItemSetup()
	owner := userAuthInfo()
	nsID := uuid.New()
	proj := setupNamedProjectInNamespace(t, s, "PROJ", &nsID, owner, model.ProjectRoleOwner)

	desc := "Context header\r\n- [ ] Write migration\r\n  - [ ] Nested detail\r\nImportant rollout note"
	parent, err := s.svc.Create(ctx, owner, proj.Key, CreateWorkItemInput{
		Type:        model.WorkItemTypeEpic,
		Title:       "Parent Epic",
		Description: &desc,
		Priority:    model.PriorityHigh,
	})
	if err != nil {
		t.Fatalf("creating parent: %v", err)
	}

	comment, err := s.svc.CreateInlineComment(ctx, owner, proj.Key, parent.ItemNumber,
		"Review rollout note", model.VisibilityInternal,
		InlineAnchorInput{
			StartLine: 4,
			StartCol:  1,
			EndLine:   4,
			EndCol:    10,
			Snippet:   "Important rollout note",
		}, nil)
	if err != nil {
		t.Fatalf("creating inline comment: %v", err)
	}
	initialRevID := comment.Anchor.RevisionID

	// Stale expectedLine must fail with description_changed and create zero sub-items.
	_, err = s.svc.CreateSubItemFromCheckbox(ctx, owner, proj.Key, parent.ItemNumber, CreateSubItemFromCheckboxInput{
		LineNumber:   2,
		ExpectedLine: "- [ ] Stale text",
	})
	assertKeyedError(t, err, model.ErrConflict, "description_changed", nil)

	subsAfterStale, err := s.itemRepo.ListSubItems(ctx, parent.ID)
	if err != nil {
		t.Fatalf("listing sub-items after stale attempt: %v", err)
	}
	if len(subsAfterStale) != 0 {
		t.Fatalf("expected 0 sub-items after stale conflict, got %d", len(subsAfterStale))
	}

	// Valid promotion creates sub-item, updates description, records revision + field change, and re-anchors comment.
	res, err := s.svc.CreateSubItemFromCheckbox(ctx, owner, proj.Key, parent.ItemNumber, CreateSubItemFromCheckboxInput{
		LineNumber:   2,
		ExpectedLine: "- [ ] Write migration",
	})
	if err != nil {
		t.Fatalf("CreateSubItemFromCheckbox: %v", err)
	}
	if res.SubItem == nil {
		t.Fatal("expected non-nil SubItem in result")
	}
	if res.SubItem.Title != "Write migration" {
		t.Fatalf("expected sub-item title %q, got %q", "Write migration", res.SubItem.Title)
	}
	if res.SubItem.DisplayID == "" {
		t.Fatal("expected non-empty sub-item DisplayID")
	}

	wantDesc := "Context header\n- [ ] " + res.SubItem.DisplayID + "\n  - [ ] Nested detail\nImportant rollout note"
	if res.Description != wantDesc {
		t.Fatalf("expected result description %q, got %q", wantDesc, res.Description)
	}

	updatedParent, err := s.itemRepo.GetByID(ctx, parent.ID)
	if err != nil {
		t.Fatalf("reloading parent: %v", err)
	}
	if updatedParent.Description == nil || *updatedParent.Description != wantDesc {
		t.Fatalf("expected persisted parent description %q, got %v", wantDesc, updatedParent.Description)
	}

	revs, err := s.revisionRepo.ListByWorkItem(ctx, parent.ID)
	if err != nil {
		t.Fatalf("listing revisions: %v", err)
	}
	if len(revs) < 2 {
		t.Fatalf("expected at least 2 revisions (initial + promoted), got %d", len(revs))
	}
	// ListByWorkItem returns the newest revision first.
	latestRev := revs[0]
	if latestRev.ID == initialRevID {
		t.Fatal("expected new revision after checkbox promotion")
	}

	updatedComment, err := s.commentRepo.GetByID(ctx, comment.ID)
	if err != nil {
		t.Fatalf("reloading inline comment: %v", err)
	}
	if updatedComment.Anchor == nil || updatedComment.Anchor.Status != model.AnchorStatusActive {
		t.Fatalf("expected inline comment to stay active, got %+v", updatedComment.Anchor)
	}
	if updatedComment.Anchor.RevisionID != latestRev.ID {
		t.Fatalf("expected inline comment re-anchored to revision %s, got %s", latestRev.ID, updatedComment.Anchor.RevisionID)
	}
	if updatedComment.Anchor.StartLine != 4 || updatedComment.Anchor.EndLine != 4 {
		t.Fatalf("expected inline comment on line 4, got %d-%d", updatedComment.Anchor.StartLine, updatedComment.Anchor.EndLine)
	}

	events, err := s.eventRepo.ListByWorkItem(ctx, parent.ID)
	if err != nil {
		t.Fatalf("listing parent events: %v", err)
	}
	descEvt := findEvent(events, "description_updated")
	if descEvt == nil {
		t.Fatal("expected description_updated event on parent")
	}
	if descEvt.NewValue == nil || *descEvt.NewValue != wantDesc {
		t.Fatalf("expected description_updated new_value %q, got %v", wantDesc, descEvt.NewValue)
	}
}

func TestWorkItemService_CreateSubItemFromCheckbox_TargetProjectAndPermissions(t *testing.T) {
	ctx := context.Background()
	s := newTestWorkItemSetup()
	owner := userAuthInfo()
	nsID := uuid.New()
	parentProj := setupNamedProjectInNamespace(t, s, "PAR", &nsID, owner, model.ProjectRoleOwner)
	targetProj := setupNamedProjectInNamespace(t, s, "TGT", &nsID, owner, model.ProjectRoleMember)
	otherViewer := setupNamedProjectInNamespace(t, s, "RO", &nsID, owner, model.ProjectRoleViewer)

	desc := "- [ ] Cross project task"
	parent, err := s.svc.Create(ctx, owner, parentProj.Key, CreateWorkItemInput{
		Type:        model.WorkItemTypeEpic,
		Title:       "Parent",
		Description: &desc,
	})
	if err != nil {
		t.Fatalf("creating parent: %v", err)
	}

	// Target project where user is only viewer must fail with ErrForbidden and create zero sub-items.
	_, err = s.svc.CreateSubItemFromCheckbox(ctx, owner, parentProj.Key, parent.ItemNumber, CreateSubItemFromCheckboxInput{
		LineNumber:   1,
		ExpectedLine: "- [ ] Cross project task",
		ProjectKey:   otherViewer.Key,
	})
	if !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for viewer target project, got %v", err)
	}
	subs, _ := s.itemRepo.ListSubItems(ctx, parent.ID)
	if len(subs) != 0 {
		t.Fatalf("expected 0 sub-items after forbidden target project, got %d", len(subs))
	}

	// Valid cross-project promotion with explicit type.
	res, err := s.svc.CreateSubItemFromCheckbox(ctx, owner, parentProj.Key, parent.ItemNumber, CreateSubItemFromCheckboxInput{
		LineNumber:   1,
		ExpectedLine: "- [ ] Cross project task",
		Type:         model.WorkItemTypeBug,
		ProjectKey:   targetProj.Key,
	})
	if err != nil {
		t.Fatalf("CreateSubItemFromCheckbox cross-project: %v", err)
	}
	if res.SubItem.ProjectKey != targetProj.Key || res.SubItem.Type != model.WorkItemTypeBug {
		t.Fatalf("expected TGT bug, got %s %s", res.SubItem.ProjectKey, res.SubItem.Type)
	}
	if res.Description != "- [ ] "+res.SubItem.DisplayID {
		t.Fatalf("expected rewritten description %q, got %q", "- [ ] "+res.SubItem.DisplayID, res.Description)
	}
}

func TestWorkItemService_CreateSubItemFromCheckbox_ConcurrentDescriptionConflict(t *testing.T) {
	ctx := context.Background()
	s := newTestWorkItemSetup()
	owner := userAuthInfo()
	nsID := uuid.New()
	proj := setupNamedProjectInNamespace(t, s, "RACE", &nsID, owner, model.ProjectRoleOwner)

	desc := "- [ ] Race checkbox"
	parent, err := s.svc.Create(ctx, owner, proj.Key, CreateWorkItemInput{
		Type:        model.WorkItemTypeEpic,
		Title:       "Parent",
		Description: &desc,
	})
	if err != nil {
		t.Fatalf("creating parent: %v", err)
	}

	counterBefore := s.itemRepo.counters[proj.ID]
	// Simulate another request mutating parent.Description after the initial read
	// and right before the transactional FOR UPDATE check runs.
	s.itemRepo.beforeCheckboxTxFn = func() {
		mutated := "- [ ] RACE-99"
		s.itemRepo.items[parent.ID].Description = &mutated
	}
	defer func() { s.itemRepo.beforeCheckboxTxFn = nil }()

	_, err = s.svc.CreateSubItemFromCheckbox(ctx, owner, proj.Key, parent.ItemNumber, CreateSubItemFromCheckboxInput{
		LineNumber:   1,
		ExpectedLine: "- [ ] Race checkbox",
	})
	assertKeyedError(t, err, model.ErrConflict, "description_changed", nil)

	subs, err := s.itemRepo.ListSubItems(ctx, parent.ID)
	if err != nil {
		t.Fatalf("listing sub-items: %v", err)
	}
	if len(subs) != 0 {
		t.Fatalf("expected 0 sub-items after concurrent conflict, got %d", len(subs))
	}
	if s.itemRepo.counters[proj.ID] != counterBefore {
		t.Fatalf("expected item counter to remain %d on conflict, got %d", counterBefore, s.itemRepo.counters[proj.ID])
	}
}
