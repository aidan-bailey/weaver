package service

import (
	"fmt"

	"github.com/aidan-bailey/weaver/internal/model"
)

// AgentAct is an act a project can keep for people (model.AgentWalls).
type AgentAct string

const (
	AgentActMerge  AgentAct = "merge"  // landing a session's branch
	AgentActPush   AgentAct = "push"   // pushing a session's branch
	AgentActDone   AgentAct = "done"   // finishing or cancelling an item
	AgentActDelete AgentAct = "delete" // deleting an item, a comment or an attachment
)

var (
	errAgentMergeNeedsPerson = model.NewKeyedError(model.ErrForbidden, "agent_merge_needs_person",
		"Landing a branch needs a person in this project.", nil)
	errAgentPushNeedsPerson = model.NewKeyedError(model.ErrForbidden, "agent_push_needs_person",
		"Pushing a branch needs a person in this project.", nil)
	errAgentDoneNeedsPerson = model.NewKeyedError(model.ErrForbidden, "agent_done_needs_person",
		"Finishing or cancelling an item needs a person in this project.", nil)
	errAgentDeleteNeedsPerson = model.NewKeyedError(model.ErrForbidden, "agent_delete_needs_person",
		"Deleting needs a person in this project.", nil)
)

// requirePerson refuses act to an agent user while project's switch for it is
// on. It fails closed: an agent is also refused when there is no project, when
// the project's switches were never read, and for an act it doesn't know. A
// person passes, and so does Loom Agent, whose user is a person's.
//
// Call it once the project is loaded and the caller's access to it is checked
// (so an outsider still learns nothing of the project), before anything else.
func requirePerson(info *model.AuthInfo, project *model.Project, act AgentAct) error {
	if !info.IsAgent() {
		return nil
	}
	var walls model.AgentWalls
	known := project != nil && project.AgentWallsLoaded
	if known {
		walls = project.AgentWalls
	}
	var on bool
	var refusal error
	switch act {
	case AgentActMerge:
		on, refusal = walls.Merge, errAgentMergeNeedsPerson
	case AgentActPush:
		on, refusal = walls.Push, errAgentPushNeedsPerson
	case AgentActDone:
		on, refusal = walls.Done, errAgentDoneNeedsPerson
	case AgentActDelete:
		on, refusal = walls.Delete, errAgentDeleteNeedsPerson
	default:
		return fmt.Errorf("unknown agent act %q: %w", act, model.ErrForbidden)
	}
	if known && !on {
		return nil
	}
	return refusal
}
