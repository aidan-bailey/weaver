package service

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
)

const (
	// SuperpowersWorkflowName is the name of the built-in workflow whose
	// agent session takes an item from design to pull request.
	SuperpowersWorkflowName = "Superpowers Workflow"
	// SuperpowersWorkflowSkill is the skill its start actions name.
	SuperpowersWorkflowSkill = "superpowers-workflow"
)

// superpowersStartPrompt is the prompt of each start action.
const superpowersStartPrompt = "Moved from {{from_status}} to {{to_status}}."

// superpowersCancelPrompt is the prompt of each end action on a move to cancelled.
const superpowersCancelPrompt = "The item was cancelled. Commit any uncommitted work with a [{{display_id}}] message and push your branch. Post no comment."

// superpowersWorkflow returns the Superpowers Workflow and its transition
// actions, with fresh IDs: the statuses, the transitions, three start actions
// (new, backlog and open to design), four end actions (design, plan,
// execution and review to cancelled) and one on review to done.
func superpowersWorkflow() (*model.Workflow, []model.TransitionAction) {
	desc := "One agent session takes an item from design to pull request."
	merged := "done"
	wf := &model.Workflow{
		ID:              uuid.New(),
		Name:            SuperpowersWorkflowName,
		Description:     &desc,
		IsDefault:       true,
		AgentMovesItems: true,
		MergedStatus:    &merged,
		Statuses: []model.WorkflowStatus{
			{Name: "new", DisplayName: "New", Category: model.CategoryTodo, Position: 0},
			{Name: "backlog", DisplayName: "Backlog", Category: model.CategoryTodo, Position: 1},
			{Name: "open", DisplayName: "Open", Category: model.CategoryTodo, Position: 2},
			{Name: "design", DisplayName: "Design", Category: model.CategoryInProgress, Position: 3},
			{Name: "plan", DisplayName: "Plan", Category: model.CategoryInProgress, Position: 4},
			{Name: "execution", DisplayName: "Execution", Category: model.CategoryInProgress, Position: 5},
			{Name: "review", DisplayName: "Review", Category: model.CategoryInProgress, Position: 6},
			{Name: "done", DisplayName: "Done", Category: model.CategoryDone, Position: 7},
			{Name: "cancelled", DisplayName: "Cancelled", Category: model.CategoryCancelled, Position: 8},
		},
	}

	// ids finds a transition's ID by its from and to statuses.
	ids := map[[2]string]uuid.UUID{}
	add := func(name string, froms []string, to string) {
		for _, from := range froms {
			id := uuid.New()
			ids[[2]string{from, to}] = id
			wf.Transitions = append(wf.Transitions, model.WorkflowTransition{
				ID: id, WorkflowID: wf.ID, FromStatus: from, ToStatus: to, Name: strPtr(name),
			})
		}
	}
	add("Defer", []string{"new"}, "backlog")
	add("Accept", []string{"new"}, "open")
	add("Prioritize", []string{"backlog"}, "open")
	add("Deprioritize", []string{"open"}, "backlog")
	add("Start Design", []string{"new", "backlog", "open"}, "design")
	add("Approve Design", []string{"design"}, "plan")
	add("Start Execution", []string{"plan"}, "execution")
	add("Submit for Review", []string{"execution"}, "review")
	add("Back to Design", []string{"plan", "execution", "review"}, "design")
	add("Back to Plan", []string{"execution", "review"}, "plan")
	add("Back to Execution", []string{"review"}, "execution")
	add("Merge", []string{"review"}, "done")
	add("Cancel", []string{"new", "backlog", "open", "design", "plan", "execution", "review"}, "cancelled")
	add("Reopen", []string{"done", "cancelled"}, "backlog")

	var actions []model.TransitionAction
	for _, from := range []string{"new", "backlog", "open"} {
		actions = append(actions, model.TransitionAction{
			ID:             uuid.New(),
			TransitionID:   ids[[2]string{from, "design"}],
			ActionType:     model.TransitionActionStartSession,
			Prompt:         strPtr(superpowersStartPrompt),
			ContextFields:  []string{},
			SessionPolicy:  model.SessionPolicyNew,
			SkillName:      strPtr(SuperpowersWorkflowSkill),
			ContinueBranch: true,
			Enabled:        true,
		})
	}
	for _, from := range []string{"design", "plan", "execution", "review"} {
		actions = append(actions, model.TransitionAction{
			ID:            uuid.New(),
			TransitionID:  ids[[2]string{from, "cancelled"}],
			ActionType:    model.TransitionActionEndSession,
			Prompt:        strPtr(superpowersCancelPrompt),
			ContextFields: []string{},
			SessionPolicy: model.SessionPolicyEnd,
			Enabled:       true,
		})
	}
	actions = append(actions, model.TransitionAction{
		ID:            uuid.New(),
		TransitionID:  ids[[2]string{"review", "done"}],
		ActionType:    model.TransitionActionEndSession,
		ContextFields: []string{},
		SessionPolicy: model.SessionPolicyEnd,
		Enabled:       true,
	})
	return wf, actions
}

// seedSuperpowersWorkflow creates the Superpowers Workflow with its actions,
// once and together: a system-wide workflow of that name (any case) that
// exists already, built in or not, ends the seed, so a restart never re-adds
// an action or a transition an admin removed. A name taken by a workflow
// that is not built in is logged, since the built-in is then missing.
func (s *WorkflowService) seedSuperpowersWorkflow(ctx context.Context) error {
	existing, err := s.workflows.List(ctx)
	if err != nil {
		return fmt.Errorf("listing workflows: %w", err)
	}
	for _, wf := range existing {
		if !strings.EqualFold(wf.Name, SuperpowersWorkflowName) {
			continue
		}
		if wf.IsDefault {
			log.Ctx(ctx).Debug().Msg("superpowers workflow already exists, skipping seed")
		} else {
			log.Ctx(ctx).Warn().Str("workflow_id", wf.ID.String()).Str("name", wf.Name).
				Msg("a workflow named like the built-in Superpowers Workflow exists, so the built-in is not seeded")
		}
		return nil
	}

	wf, actions := superpowersWorkflow()
	if err := s.workflows.CreateWithActions(ctx, wf, actions); err != nil {
		return err
	}
	log.Ctx(ctx).Info().Str("workflow_id", wf.ID.String()).Msg("seeded superpowers workflow")
	return nil
}
