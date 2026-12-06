package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/loom"
	"github.com/aidan-bailey/weaver/internal/model"
)

const (
	// defaultTransitionOutputTimeout is how long a run may wait for the
	// agent's reply before it is marked timed_out.
	defaultTransitionOutputTimeout = 30 * time.Minute
	// transitionOutputBudget bounds one worker pass over the runs.
	transitionOutputBudget = time.Minute
	// transitionOutputMaxPages is how many of loom's turn pages one run reads.
	transitionOutputMaxPages = 5
	// transitionOutputBatch is how many runs one worker pass loads per list.
	transitionOutputBatch = 100
)

// TransitionRunRepository stores the transition action runs
// (*repository.TransitionActionRunRepository).
type TransitionRunRepository interface {
	Create(ctx context.Context, run *model.TransitionActionRun) error
	ListPending(ctx context.Context, limit int) ([]model.TransitionActionRun, error)
	ListUndelivered(ctx context.Context, limit int) ([]model.TransitionActionRun, error)
	HasPendingForSession(ctx context.Context, rowID uuid.UUID) (bool, error)
	Decide(ctx context.Context, id uuid.UUID, d model.TransitionRunDecision, at time.Time) (bool, error)
	MarkDelivered(ctx context.Context, id uuid.UUID, at time.Time) error
	ClearUndeliverable(ctx context.Context, id uuid.UUID, reason string, at time.Time) error
	ReplyTurnTaken(ctx context.Context, rowID uuid.UUID, turnID int64, exceptID uuid.UUID) (bool, error)
}

// OutputSessionRows loads the loom_sessions row a run belongs to
// (*repository.LoomSessionRepository).
type OutputSessionRows interface {
	GetForItem(ctx context.Context, id, workItemID uuid.UUID) (*model.LoomSession, error)
}

// OutputLoom reads a session and its turns from loom (*loom.Client).
type OutputLoom interface {
	Session(ctx context.Context, id int64) (json.RawMessage, loom.SessionState, error)
	Turns(ctx context.Context, id int64, query url.Values) (json.RawMessage, error)
}

// OutputComments loads a comment by ID, to tell whether a fixed comment ID
// was inserted (*repository.CommentRepository).
type OutputComments interface {
	GetByID(ctx context.Context, id uuid.UUID) (*model.Comment, error)
}

// OutputCommentPoster creates the output comment (*CommentService).
type OutputCommentPoster interface {
	CreateComment(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, input CreateCommentInput) (*model.Comment, error)
}

// OutputWorkflowStatuses lists a workflow's statuses, to name the status a
// run's comment was posted from (*repository.WorkflowRepository).
type OutputWorkflowStatuses interface {
	ListStatuses(ctx context.Context, workflowID uuid.UUID) ([]model.WorkflowStatus, error)
}

// TransitionOutputDeps are the collaborators of a TransitionOutputService.
type TransitionOutputDeps struct {
	Runs           TransitionRunRepository
	Sessions       OutputSessionRows
	Loom           OutputLoom // leave nil when loom is off
	Comments       OutputComments
	Poster         OutputCommentPoster
	Items          AgentWrapUpItems
	Projects       AgentWrapUpProjects
	Statuses       OutputWorkflowStatuses
	Users          AgentUsers
	Members        AgentProjectMembers
	AgentUserEmail string
	Timeout        time.Duration // 0 means defaultTransitionOutputTimeout
	Now            func() time.Time
}

// TransitionOutputService records the transition actions whose agent reply is
// to be posted as a work item comment, and posts the replies.
type TransitionOutputService struct {
	d TransitionOutputDeps
}

// NewTransitionOutputService builds the service, defaulting Now to time.Now
// and Timeout to defaultTransitionOutputTimeout.
func NewTransitionOutputService(d TransitionOutputDeps) *TransitionOutputService {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Timeout <= 0 {
		d.Timeout = defaultTransitionOutputTimeout
	}
	return &TransitionOutputService{d: d}
}

// TransitionRunInput is one dispatched transition action, as ADEVT-119's
// executor reports it.
type TransitionRunInput struct {
	Action      model.TransitionAction
	WorkItemID  uuid.UUID
	WorkflowID  uuid.UUID
	Dispatch    *SessionDispatch
	FromStatus  string
	ToStatus    string
	TriggeredBy uuid.UUID
}

// RecordRun stores a pending run for a dispatch that produces a reply the
// action wants posted: the action's post_output_as_comment flag is on and the
// dispatch started a session, prompted one, or asked a close with a final
// prompt. It stores nothing for any other dispatch.
func (s *TransitionOutputService) RecordRun(ctx context.Context, in TransitionRunInput) error {
	if !in.Action.PostOutputAsComment || in.Dispatch == nil {
		return nil
	}
	dp := in.Dispatch
	switch dp.Outcome {
	case DispatchStarted, DispatchPrompted:
	case DispatchCloseRequested:
		if !dp.FinalPrompt {
			return nil
		}
	default:
		return nil
	}

	actionID, workflowID, triggeredBy := in.Action.ID, in.WorkflowID, in.TriggeredBy
	run := &model.TransitionActionRun{
		ID:               uuid.Must(uuid.NewV7()),
		ActionID:         &actionID,
		ActionType:       in.Action.ActionType,
		ActionPosition:   in.Action.Position,
		WorkItemID:       in.WorkItemID,
		LoomSessionRowID: dp.RowID,
		WorkflowID:       &workflowID,
		Outcome:          dp.Outcome,
		FromStatus:       in.FromStatus,
		ToStatus:         in.ToStatus,
		TriggeredBy:      &triggeredBy,
		State:            model.TransitionRunPending,
	}
	if dp.Outcome != DispatchCloseRequested && dp.SentAt != nil {
		sent := dp.SentAt.UTC()
		run.SentAt = &sent
	}
	if dp.SinceBefore != "" {
		since := dp.SinceBefore
		run.SinceBefore = &since
	}
	if dp.StatusBefore != "" {
		status := dp.StatusBefore
		run.StatusBefore = &status
	}
	if err := s.d.Runs.Create(ctx, run); err != nil {
		return fmt.Errorf("record transition action run: %w", err)
	}
	return nil
}
