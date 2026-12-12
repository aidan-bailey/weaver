package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/loom"
	"github.com/aidan-bailey/weaver/internal/model"
)

// What ApplyTransitionAction did, as SessionDispatch.Outcome.
const (
	DispatchStarted        = "started"
	DispatchPrompted       = "prompted"
	DispatchCloseRequested = "close_requested"
	DispatchNoop           = "noop"
	// DispatchQueued: the item's session is closing, so the start waits for
	// it to close (RowID is the closing row).
	DispatchQueued = "queued"
)

// SessionDispatch is what one transition action did to the item's agent
// session, with what output collection needs to find the agent's reply.
type SessionDispatch struct {
	RowID        uuid.UUID  // the loom_sessions row; uuid.Nil for a noop on an item with no active session
	Outcome      string     // one of the Dispatch* constants
	SentAt       *time.Time // started: taken just before Start, so before loom's create (a lower bound); prompted: just before the send; else nil
	SinceBefore  string     // prompted: loom's `since` read just before the send; else ""
	StatusBefore string     // prompted: loom's status read just before the send; else ""
	// FinalPrompt: close_requested only; the close carries a final prompt the
	// worker will send. ADEVT-122 finds the reply in the row's
	// close_prompt_sent_at and close_prompt_since, which the worker writes once
	// it sends the prompt. A row that moved past wrapping_up, or ended, with
	// close_prompt_sent_at still NULL means the worker dropped the prompt.
	FinalPrompt bool
}

// ActionMove is the move a transition action runs for: what a queued start
// stores to start the session later and to record its events as the trigger does.
type ActionMove struct {
	WorkflowID       uuid.UUID
	From, To         string
	FromName, ToName string // display names, as the trigger's events carry them
	ActionNumber     int    // 1-based place in the move's actions
}

func errAgentSessionStarting() error {
	return model.NewKeyedError(model.ErrConflict, "agent_session_starting", "this agent session is still starting", nil)
}

func errAgentSessionPaused() error {
	return model.NewKeyedError(model.ErrConflict, "agent_session_paused", "this agent session is paused", nil)
}

func errTransitionNoSession() error {
	return model.NewKeyedError(model.ErrConflict, "transition_action_no_session", "this work item has no active agent session to prompt", nil)
}

func errTransitionSessionActive() error {
	return model.NewKeyedError(model.ErrConflict, "transition_action_session_active", "this work item already has an active agent session", nil)
}

func errTransitionPolicyMismatch(actionType, policy string) error {
	return model.NewKeyedError(model.ErrValidation, "transition_action_policy_mismatch",
		fmt.Sprintf("a %s action cannot use the %s session policy", actionType, policy),
		map[string]string{"type": actionType, "policy": policy})
}

func errTransitionPromptRequired(actionType string) error {
	return model.NewKeyedError(model.ErrValidation, "transition_action_prompt_required",
		fmt.Sprintf("a %s action needs a prompt", actionType), map[string]string{"type": actionType})
}

func hasErrorKey(err error, key string) bool {
	k, _ := model.ErrorKey(err)
	return err != nil && k == key
}

// ApplyTransitionAction applies one workflow transition action's session
// policy to the item's agent session: it starts the session with prompt as
// its task, prompts the active one, or requests its close with prompt as the
// final prompt. info is the mover, whom the trigger engine has already
// checked is the assignee. prompt is trimmed; only an end_session may leave it
// blank. A start leaves the item's status alone. Each call makes at most one
// start attempt and one fallback step, so two quick moves cannot loop.
//
// A start finding the item's session closing is queued, not refused, when the
// service has a queue: the worker starts it once the close ends, and an
// end_session action cancels a start still queued. move is what the queued
// start stores.
func (s *AgentSessionService) ApplyTransitionAction(ctx context.Context, info *model.AuthInfo,
	projectKey string, itemNumber int, action model.TransitionAction, prompt string, move ActionMove) (*SessionDispatch, error) {
	// A skill action runs in the assistant's chat, through the trigger's run
	// queue; a path that skips that branch must not start a loom session for it.
	if action.ActionType == model.TransitionActionRunAssistantSkill {
		return nil, model.NewKeyedError(model.ErrValidation, "transition_action_invalid_type",
			fmt.Sprintf("a %s action does not run in an agent session", action.ActionType),
			map[string]string{"type": action.ActionType})
	}
	if !s.Enabled() {
		return nil, errLoomNotConfigured()
	}
	if !slices.Contains(allowedSessionPolicies[action.ActionType], action.SessionPolicy) {
		return nil, errTransitionPolicyMismatch(action.ActionType, action.SessionPolicy)
	}
	prompt = strings.TrimSpace(prompt)
	if prompt == "" && action.ActionType != model.TransitionActionEndSession {
		return nil, errTransitionPromptRequired(action.ActionType)
	}
	if len(prompt) > agentMaxTransitionPrompt {
		return nil, errAgentTransitionPromptTooLong()
	}
	// The note goes on after the length check: the cap is on what the
	// workflow author wrote.
	sent := prompt
	if action.PostOutputAsComment && prompt != "" {
		sent = prompt + postOutputNote(fmt.Sprintf("%s-%d", projectKey, itemNumber))
	}
	_, item, err := s.itemFor(ctx, info, projectKey, itemNumber, agentWriteRoles)
	if err != nil {
		return nil, err
	}
	row, err := s.activeRow(ctx, item.ID)
	if err != nil {
		return nil, err
	}

	start := func() (*SessionDispatch, error) {
		return s.startForTransition(ctx, info, projectKey, itemNumber, prompt, action.PostOutputAsComment, action.AllowHomeRepo)
	}
	switch {
	case action.ActionType == model.TransitionActionEndSession:
		if s.queuedStarts != nil {
			if err := s.queuedStarts.CancelQueued(ctx, item.ID); err != nil {
				return nil, fmt.Errorf("cancelling the queued start: %w", err)
			}
		}
		return s.requestTransitionClose(ctx, info, row, sent)

	case action.ActionType == model.TransitionActionStartSession && row != nil && row.Closing() && s.queuedStarts != nil:
		return s.queueStart(ctx, info, item.ID, row.ID, action, prompt, move)

	case action.SessionPolicy == model.SessionPolicyNew:
		switch {
		case row == nil:
			d, err := start()
			if hasErrorKey(err, "agent_session_active") {
				return nil, errTransitionSessionActive()
			}
			return d, err
		case row.Closing():
			return nil, errAgentSessionClosing()
		default:
			return nil, errTransitionSessionActive()
		}

	case action.SessionPolicy == model.SessionPolicyReuse:
		if row == nil {
			return nil, errTransitionNoSession()
		}
		return s.promptRow(ctx, row, sent)

	default: // reuse_or_new
		if row == nil {
			d, err := start()
			if !hasErrorKey(err, "agent_session_active") {
				return d, err
			}
			// Another request started the session first: prompt it, once.
			winner, rerr := s.activeRow(ctx, item.ID)
			if rerr != nil {
				return nil, rerr
			}
			if winner == nil {
				return nil, errAgentSessionStarting()
			}
			return s.promptRow(ctx, winner, sent)
		}
		d, err := s.promptRow(ctx, row, sent)
		if hasErrorKey(err, "agent_session_gone") {
			return start()
		}
		return d, err
	}
}

// queueStart queues the start of a new session behind the closing row,
// replacing the item's queued or failed start. A start already under way
// (starting) is refused with agent_session_starting. The start's task is the
// trimmed prompt, without the post-output note: the worker's start adds the
// note to its template.
func (s *AgentSessionService) queueStart(ctx context.Context, info *model.AuthInfo, itemID, closingID uuid.UUID,
	action model.TransitionAction, prompt string, move ActionMove) (*SessionDispatch, error) {
	q := &model.AgentQueuedStart{
		ID:             uuid.Must(uuid.NewV7()),
		WorkItemID:     itemID,
		AfterSessionID: &closingID,
		Prompt:         prompt,
		PostOutput:     action.PostOutputAsComment,
		AllowHomeRepo:  action.AllowHomeRepo,
		ActionID:       nilIfZero(action.ID),
		ActionType:     action.ActionType,
		ActionPosition: action.Position,
		ActionNumber:   move.ActionNumber,
		WorkflowID:     nilIfZero(move.WorkflowID),
		FromStatus:     move.From,
		ToStatus:       move.To,
		FromName:       move.FromName,
		ToName:         move.ToName,
		RequestedBy:    info.UserID,
	}
	if err := s.queuedStarts.Upsert(ctx, q); err != nil {
		if errors.Is(err, model.ErrConflict) {
			return nil, errAgentSessionStarting()
		}
		return nil, fmt.Errorf("queuing the start: %w", err)
	}
	return &SessionDispatch{RowID: closingID, Outcome: DispatchQueued}, nil
}

// activeRow is the item's active session row, or nil when it has none.
func (s *AgentSessionService) activeRow(ctx context.Context, itemID uuid.UUID) (*model.LoomSession, error) {
	row, err := s.sessions.LatestForItem(ctx, itemID)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, nil
		}
		return nil, fmt.Errorf("loading the item's agent session: %w", err)
	}
	if row.EndedAt != nil {
		return nil, nil
	}
	return row, nil
}

// postOutputNote is what a prompt or final prompt ends with when Weaver posts
// the agent's reply as a comment. A start's prompt gets the same message in
// its template instead.
func postOutputNote(displayID string) string {
	return "\n\n(Reply here in the session. Weaver posts your reply on " + displayID +
		" as a comment, so don't post it yourself with add_comments. Ask any question with the AskUserQuestion tool, not in a plain reply.)"
}

// startForTransition starts the item's session with prompt as its task. With
// postOutput its prompt tells the agent that Weaver posts the reply. With
// allowHome an item linked to no repository or several runs in the project's
// home repository.
func (s *AgentSessionService) startForTransition(ctx context.Context, info *model.AuthInfo,
	projectKey string, itemNumber int, prompt string, postOutput, allowHome bool) (*SessionDispatch, error) {
	sentAt := s.now().UTC()
	row, err := s.Start(ctx, info, projectKey, itemNumber, StartAgentInput{TransitionPrompt: prompt, PostOutput: postOutput, AllowHomeRepo: allowHome, SkipStartProgress: true})
	if err != nil {
		return nil, err
	}
	return &SessionDispatch{RowID: row.ID, Outcome: DispatchStarted, SentAt: &sentAt}, nil
}

// promptRow sends prompt to the active session row once loom reports it able
// to take a message. It makes no start attempt: a session loom no longer has
// is ended and reported as agent_session_gone.
func (s *AgentSessionService) promptRow(ctx context.Context, row *model.LoomSession, prompt string) (*SessionDispatch, error) {
	if row.Closing() {
		return nil, errAgentSessionClosing()
	}
	if row.LoomSessionID == nil {
		return nil, errAgentSessionStarting()
	}
	_, st, err := s.loom.Session(ctx, *row.LoomSessionID)
	if err != nil {
		if errors.Is(err, loom.ErrNotFound) {
			if eerr := s.endGone(ctx, row); eerr != nil {
				return nil, eerr
			}
			return nil, errAgentSessionGone()
		}
		return nil, loomError(err)
	}
	s.applyState(ctx, row, st)
	switch {
	case st.Status == loomStatusLoading:
		return nil, errAgentSessionStarting()
	case atRest(st.Status):
		return nil, errAgentSessionPaused()
	}
	body, err := json.Marshal(map[string]string{"text": prompt})
	if err != nil {
		return nil, fmt.Errorf("encoding the prompt: %w", err)
	}
	sentAt := s.now().UTC()
	if err := s.loom.Send(ctx, *row.LoomSessionID, body); err != nil {
		return nil, s.relayError(ctx, row, err)
	}
	return &SessionDispatch{RowID: row.ID, Outcome: DispatchPrompted, SentAt: &sentAt,
		SinceBefore: st.Since, StatusBefore: st.Status}, nil
}

// requestTransitionClose records a close request on the active row, with
// prompt as its final prompt when it is not blank. Like Close, it makes no
// loom call: the close machine does the rest.
func (s *AgentSessionService) requestTransitionClose(ctx context.Context, info *model.AuthInfo,
	row *model.LoomSession, prompt string) (*SessionDispatch, error) {
	switch {
	case row == nil:
		return &SessionDispatch{Outcome: DispatchNoop}, nil
	case row.Closing():
		return &SessionDispatch{RowID: row.ID, Outcome: DispatchNoop}, nil
	case row.LoomSessionID == nil:
		return nil, errAgentSessionStarting()
	}
	final := nilIfBlank(prompt)
	if err := s.sessions.RequestClose(ctx, row.ID, info.UserID, s.now().UTC(), final); err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return &SessionDispatch{RowID: row.ID, Outcome: DispatchNoop}, nil
		}
		return nil, fmt.Errorf("requesting the close: %w", err)
	}
	return &SessionDispatch{RowID: row.ID, Outcome: DispatchCloseRequested, FinalPrompt: final != nil}, nil
}
