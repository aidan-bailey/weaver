package model

import (
	"time"

	"github.com/google/uuid"
)

// States of an assistant run.
const (
	AssistantRunQueued    = "queued"
	AssistantRunRunning   = "running"
	AssistantRunDone      = "done"
	AssistantRunFailed    = "failed"
	AssistantRunCancelled = "cancelled"
)

// Outcomes the move reports for one run_agent action.
const (
	AssistantRunOutcomeQueued        = "queued"
	AssistantRunOutcomeAlreadyQueued = "already_queued"
)

// AssistantRunRefusal is one tool call an unattended run asked for and was
// refused, kept on the run so the user can see what the skill could not do.
type AssistantRunRefusal struct {
	Tool   string            `json:"tool"`
	Reason string            `json:"reason"`
	Params map[string]string `json:"params,omitempty"`
}

// AssistantRun is one run of an assistant agent that a move queued
// (assistant_runs). SkillName is nil for a run of a prompt alone; AgentID and
// AgentName are the agent's id and name when the run was queued, and
// UnattendedRule is the rule the run was judged by, "" until it starts.
// ActionID is nil once its action is deleted; ActionNumber is the action's
// 1-based place in the transition. Reason and ReasonParams say why a run ended
// failed or cancelled, as a translation key and its values.
type AssistantRun struct {
	ID             uuid.UUID
	ActionID       *uuid.UUID
	ActionNumber   int
	WorkItemID     uuid.UUID
	UserID         uuid.UUID
	ConversationID *uuid.UUID
	FromStatus     string
	ToStatus       string
	FromName       string
	ToName         string
	AgentID        uuid.UUID
	AgentName      string
	SkillName      *string
	Message        string
	State          string
	Reason         *string
	ReasonParams   map[string]string
	Refused        []AssistantRunRefusal
	UnattendedRule string
	CreatedAt      time.Time
	UpdatedAt      time.Time
	StartedAt      *time.Time
	FinishedAt     *time.Time
}
