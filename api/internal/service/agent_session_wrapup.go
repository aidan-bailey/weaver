package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/loom"
	"github.com/aidan-bailey/weaver/internal/model"
)

const (
	// agentWrapUpTimeout bounds the wrapping_up step of a close without a final
	// prompt, counted from the close request: the wait for the agent to be idle
	// and the wait for its wrap-up turn. wrapUpBudget doubles it when the close
	// carries a final prompt. It leaves room for an agent filing several items.
	agentWrapUpTimeout = 10 * time.Minute

	// agentWrapUpMinWindow is the least time the agent needs for its wrap-up
	// turn: a message that could not be answered before agentWrapUpTimeout is
	// not sent.
	agentWrapUpMinWindow = 2 * time.Minute

	// The milestone the wrap-up asks the agent to file deferred minors in.
	minorsMilestoneName        = "Minors"
	minorsMilestoneDescription = "Small follow-ups deferred from agent sessions."
)

// Loom session statuses the wrap-up reads, besides the at-rest pair.
const (
	loomStatusReady     = "Ready"
	loomStatusRunning   = "Running"
	loomStatusLoading   = "Loading"
	loomStatusPrompting = "Prompting"
)

// wrapUpBudget is how long the wrapping_up step lasts, counted from the close
// request. A close with a final prompt has two turns to wait for, so it gets
// twice the time.
func wrapUpBudget(row *model.LoomSession) time.Duration {
	if row.ClosePrompt != nil {
		return 2 * agentWrapUpTimeout
	}
	return agentWrapUpTimeout
}

// wrapUpSentThisClose reports whether the wrap-up message was sent at or after
// this close was requested, rather than by an earlier close.
func wrapUpSentThisClose(row *model.LoomSession) bool {
	return row.CloseWrapUpSentAt != nil && !row.CloseWrapUpSentAt.Before(*row.CloseRequestedAt)
}

// closeWrappingUp first sends the close's final prompt, when it has one, as its
// own turn and waits for that turn to end; it then asks the agent, once, to
// record its rulings and deferred minors, and waits for that turn to end. It
// hands the close to pausing when the wrap-up is skipped, timed out, already
// sent by an earlier close, or finished; when there is no agent to ask; when
// the agent waits on a person or is paused before a message is sent (or while
// the final prompt's turn runs); and when too little time is left to send a
// message. A final prompt doubles the step's budget. It never tests for
// completion in the run that sent a message: a fresh read could only be stale.
func (s *AgentSessionService) closeWrappingUp(ctx context.Context, r *closeRun) bool {
	row := r.row
	now := s.now().UTC()
	sent := row.CloseWrapUpSentAt
	budget := wrapUpBudget(row)
	// The timeout and earlier-close tests compare the worker's clock with a
	// close_requested_at the API server wrote; the two share a host.
	switch {
	case row.CloseSkipWrapUp:
		return s.wrapUpDone(ctx, row, "skipped")
	case !now.Before(row.CloseRequestedAt.Add(budget)):
		return s.wrapUpDone(ctx, row, "timed out")
	}

	if row.ClosePrompt != nil && !wrapUpSentThisClose(row) {
		switch promptSent := row.ClosePromptSentAt; {
		case promptSent == nil:
			switch r.st.Status {
			case loomStatusReady:
				if !now.Before(row.CloseRequestedAt.Add(agentWrapUpTimeout - agentWrapUpMinWindow)) {
					return s.wrapUpDone(ctx, row, "too late for the final prompt")
				}
				return s.sendFinalPrompt(ctx, r, now)
			case loomStatusRunning, loomStatusLoading:
				return s.closeWait(ctx, row)
			case loomStatusPrompting:
				return s.wrapUpDone(ctx, row, "waiting on a person")
			default:
				return s.wrapUpDone(ctx, row, "no agent for the final prompt")
			}
		case turnEnded(r.st, *promptSent, row.ClosePromptSince):
			// The final prompt's turn is over: go on to the wrap-up in this run.
		case atRest(r.st.Status):
			return s.wrapUpDone(ctx, row, "paused in loom")
		default:
			return s.closeWait(ctx, row)
		}
	}

	switch {
	case sent != nil && sent.Before(*row.CloseRequestedAt):
		// A retry of a failed close: the message is never sent twice.
		return s.wrapUpDone(ctx, row, "sent by an earlier close")
	case sent != nil && turnEnded(r.st, *sent, row.CloseWrapUpSince):
		return s.wrapUpDone(ctx, row, "finished")
	case sent != nil && atRest(r.st.Status):
		return s.wrapUpDone(ctx, row, "paused in loom")
	case sent != nil:
		return s.closeWait(ctx, row)
	}

	switch r.st.Status {
	case loomStatusReady:
		if !now.Before(row.CloseRequestedAt.Add(budget - agentWrapUpMinWindow)) {
			return s.wrapUpDone(ctx, row, "too late to wrap up")
		}
		return s.sendWrapUp(ctx, r)
	case loomStatusRunning, loomStatusLoading:
		// Busy: a message sent now would queue behind that turn.
		return s.closeWait(ctx, row)
	case loomStatusPrompting:
		// Waiting on a person, who may take longer than the wrap-up has: do
		// not hold the close for a message that could not be answered.
		return s.wrapUpDone(ctx, row, "waiting on a person")
	default:
		return s.wrapUpDone(ctx, row, "no agent to wrap up")
	}
}

// wrapUpDone ends the wrapping_up step, moving the close to pausing.
func (s *AgentSessionService) wrapUpDone(ctx context.Context, row *model.LoomSession, reason string) bool {
	log.Ctx(ctx).Info().Str("loom_session_row", row.ID.String()).Str("reason", reason).Msg("closing an agent session: wrap-up over")
	return s.moveTo(ctx, row, model.LoomCloseStepPausing)
}

// turnEnded reports whether a turn sent at `after` has ended: loom is Ready
// again, and its `since` (when it last changed status) is a new one, after the
// second the message was sent in. A blank or unparseable `since` is "not
// finished": after a loom restart it stays blank until the next transition,
// which the turn itself supplies. prevSince is the `since` read just before
// the send; matching it means no transition happened, whatever the two clocks
// say. The wrap-up turn and a transition action's prompt turn share it.
func turnEnded(st loom.SessionState, after time.Time, prevSince *string) bool {
	if st.Status != loomStatusReady || st.Since == "" {
		return false
	}
	if prevSince != nil && st.Since == *prevSince {
		return false
	}
	since, err := time.Parse(time.RFC3339, st.Since)
	if err != nil {
		return false
	}
	return since.After(after.Truncate(time.Second))
}

// sendWrapUp sends the wrap-up message and records the send. It always reports
// false: the step stays until a later run sees the turn end.
func (s *AgentSessionService) sendWrapUp(ctx context.Context, r *closeRun) bool {
	row := r.row
	if s.milestones == nil || s.wrapUpItems == nil || s.wrapUpProjects == nil {
		log.Ctx(ctx).Error().Str("loom_session_row", row.ID.String()).Msg("closing an agent session: the wrap-up is not configured; skipping it")
		return s.moveTo(ctx, row, model.LoomCloseStepPausing)
	}
	item, err := s.wrapUpItems.GetByID(ctx, row.WorkItemID)
	if err != nil {
		return s.wrapUpLookupFailure(ctx, row, fmt.Errorf("loading the work item to wrap up: %w", err))
	}
	project, err := s.wrapUpProjects.GetByID(ctx, item.ProjectID)
	if err != nil {
		return s.wrapUpLookupFailure(ctx, row, fmt.Errorf("loading the project to wrap up: %w", err))
	}
	minors, err := s.milestones.EnsureNamed(ctx, item.ProjectID, minorsMilestoneName, minorsMilestoneDescription)
	if err != nil {
		return s.closeWrapUpFailure(ctx, row, fmt.Errorf("ensuring the %s milestone: %w", minorsMilestoneName, err))
	}
	msg, err := renderAgentWrapUp(agentWrapUpData{
		DisplayID:     fmt.Sprintf("%s-%d", project.Key, item.ItemNumber),
		ProjectKey:    project.Key,
		MilestoneName: minors.Name,
		MilestoneID:   minors.ID.String(),
	})
	if err != nil {
		return s.closeWrapUpFailure(ctx, row, fmt.Errorf("rendering the wrap-up message: %w", err))
	}
	body, err := json.Marshal(map[string]string{"text": msg})
	if err != nil {
		return s.closeWrapUpFailure(ctx, row, fmt.Errorf("encoding the wrap-up message: %w", err))
	}

	sentAt := s.now().UTC()
	var rej *loom.RejectedError
	switch err := s.loom.Send(ctx, *row.LoomSessionID, body); {
	case err == nil:
	case errors.As(err, &rej):
		// Loom refuses a session it cannot take a message for (not started,
		// paused, loading): the next run's status decides what to do.
		log.Ctx(ctx).Info().Err(err).Str("loom_session_row", row.ID.String()).Msg("closing an agent session: loom refused the wrap-up message")
		return s.closeWait(ctx, row)
	default:
		return s.closeLoomFailure(ctx, row, err)
	}

	if err := s.sessions.SetWrapUpSent(ctx, row.ID, sentAt, r.st.Since, s.now().UTC()); err != nil {
		// The message went out but is not recorded: the next run sends it
		// again, an accepted, rare duplicate, preferred to recording a send
		// that did not happen.
		log.Ctx(ctx).Error().Err(err).Str("loom_session_row", row.ID.String()).Msg("recording the wrap-up send")
		return false
	}
	row.CloseWrapUpSentAt = &sentAt
	row.CloseWrapUpSince = nilIfBlank(r.st.Since)
	return s.closeWait(ctx, row)
}

// sendFinalPrompt sends the close's final prompt as its own turn and records
// the send. It always reports false: the step stays until a later run sees the
// turn end.
func (s *AgentSessionService) sendFinalPrompt(ctx context.Context, r *closeRun, now time.Time) bool {
	row := r.row
	body, err := json.Marshal(map[string]string{"text": *row.ClosePrompt})
	if err != nil {
		return s.closeWrapUpFailure(ctx, row, fmt.Errorf("encoding the final prompt: %w", err))
	}

	sentAt := now
	var rej *loom.RejectedError
	switch err := s.loom.Send(ctx, *row.LoomSessionID, body); {
	case err == nil:
	case errors.As(err, &rej):
		// As for the wrap-up: the next run's status decides what to do.
		log.Ctx(ctx).Info().Err(err).Str("loom_session_row", row.ID.String()).Msg("closing an agent session: loom refused the final prompt")
		return s.closeWait(ctx, row)
	default:
		return s.closeLoomFailure(ctx, row, err)
	}

	if err := s.sessions.SetClosePromptSent(ctx, row.ID, sentAt, r.st.Since, s.now().UTC()); err != nil {
		// Sent but not recorded: the next run sends it again, an accepted, rare
		// duplicate, as for the wrap-up.
		log.Ctx(ctx).Error().Err(err).Str("loom_session_row", row.ID.String()).Msg("recording the final prompt send")
		return false
	}
	row.ClosePromptSentAt = &sentAt
	row.ClosePromptSince = nilIfBlank(r.st.Since)
	return s.closeWait(ctx, row)
}

// wrapUpLookupFailure handles a failed lookup of the work item or its project:
// one that is gone moves the close on, since retrying can never find it;
// anything else is a failure to retry.
func (s *AgentSessionService) wrapUpLookupFailure(ctx context.Context, row *model.LoomSession, err error) bool {
	if errors.Is(err, model.ErrNotFound) {
		return s.wrapUpDone(ctx, row, "work item gone")
	}
	return s.closeWrapUpFailure(ctx, row, err)
}

// closeWrapUpFailure records a failure to prepare the wrap-up message and
// stays in the step; the next run retries, and the timeout still applies.
func (s *AgentSessionService) closeWrapUpFailure(ctx context.Context, row *model.LoomSession, err error) bool {
	log.Ctx(ctx).Warn().Err(err).Str("loom_session_row", row.ID.String()).Msg("closing an agent session: preparing the wrap-up failed")
	return s.closeStay(ctx, row, closeErrWrapUpFailed)
}
