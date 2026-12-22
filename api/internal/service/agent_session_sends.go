package service

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"unicode"

	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/loom"
	"github.com/aidan-bailey/weaver/internal/model"
)

// The modes of a send: when loom hands the message to the agent. "" leaves it
// to loom, which holds the message until the turn ends. Loom refuses "now", so
// Weaver composes it (deliverNow).
const (
	agentSendWhenFinished = "when_finished"
	agentSendNextStep     = "next_step"
	agentSendNow          = "now"
)

// AgentRefusal is why the interrupt half of a "now" send did not happen.
type AgentRefusal struct {
	Key     string `json:"key"`     // an error key the web translates under errors.<key>
	Message string `json:"message"` // loom's words, "" when it gave none
}

// AgentSendResult is what became of a send loom accepted.
type AgentSendResult struct {
	ID          string        `json:"id"`                    // loom's id for the message, "" from a loom that answers none
	Command     bool          `json:"command"`               // a slash command, sent with no mode
	Interrupted *bool         `json:"interrupted,omitempty"` // set only for a "now" send
	Refused     *AgentRefusal `json:"refused,omitempty"`
}

// Send sends text to the active session in mode. A slash command takes no
// mode, since loom refuses one for it. Requires owner/admin/member.
func (s *AgentSessionService) Send(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, text, mode string) (AgentSendResult, error) {
	row, err := s.active(ctx, info, projectKey, itemNumber, agentWriteRoles)
	if err != nil {
		return AgentSendResult{}, err
	}
	if row.Closing() {
		return AgentSendResult{}, errAgentSessionClosing()
	}
	switch mode {
	case "", agentSendWhenFinished, agentSendNextStep, agentSendNow:
	default:
		return AgentSendResult{}, errAgentSendModeInvalid()
	}

	result := AgentSendResult{Command: isLoomCommand(text)}
	sendMode := mode
	switch {
	case result.Command:
		sendMode = ""
	case mode == agentSendNow:
		sendMode = agentSendWhenFinished
	}
	result.ID, err = s.loom.SendMessage(ctx, *row.LoomSessionID, text, sendMode)
	if err != nil {
		err = s.relayError(ctx, row, err)
	}
	e := actorFromInfo(sessionEntry("session.prompt", model.ServerLogTriggerRequest, row, nil), info)
	if mode != "" {
		e.Metadata = map[string]any{"mode": mode} // the mode, never the text
	}
	s.record(ctx, withOutcome(e, err))
	if err != nil {
		return AgentSendResult{}, err
	}

	if mode == agentSendNow && !result.Command {
		interrupted, err := s.interruptIfHeld(ctx, row, result.ID)
		result.Interrupted = &interrupted
		if err != nil {
			result.Refused = agentRefusal(ctx, err)
		}
	}
	return result, nil
}

// Interrupt stops the active session's running turn and reports whether one
// was running. Requires owner/admin/member.
func (s *AgentSessionService) Interrupt(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int) (bool, error) {
	row, err := s.active(ctx, info, projectKey, itemNumber, agentWriteRoles)
	if err != nil {
		return false, err
	}
	if row.Closing() {
		return false, errAgentSessionClosing()
	}
	interrupted, err := s.interruptTurn(ctx, row)
	e := actorFromInfo(sessionEntry("session.interrupt", model.ServerLogTriggerRequest, row, nil), info)
	s.record(ctx, withOutcome(e, err))
	return interrupted, err
}

// CancelMessage drops the message msg that loom still holds for the active
// session. Requires owner/admin/member. Like interruptTurn it never ends the
// row: loom's 404 may be a loom that lacks the route.
func (s *AgentSessionService) CancelMessage(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, msg string) error {
	row, err := s.active(ctx, info, projectKey, itemNumber, agentWriteRoles)
	if err != nil {
		return err
	}
	if row.Closing() {
		return errAgentSessionClosing()
	}
	if err = s.loom.CancelMessage(ctx, *row.LoomSessionID, msg); err != nil {
		var rej *loom.RejectedError
		switch {
		case errors.Is(err, loom.ErrNotFound):
			err = errAgentSendModesUnavailable()
		case errors.As(err, &rej) && rej.Status == 409:
			err = errAgentMessageNotHeld(rej.Message)
		default:
			err = loomError(err)
		}
	}
	e := actorFromInfo(sessionEntry("session.message_cancel", model.ServerLogTriggerRequest, row, nil), info)
	e.Metadata = map[string]any{"message": msg} // the message's id, never its text
	s.record(ctx, withOutcome(e, err))
	return err
}

// MessageNow sends the waiting message msg of the active session now, and
// reports whether a turn was running. A message that is not waiting is
// agent_message_not_waiting and cuts nothing: it may already be with the
// agent. Requires owner/admin/member.
func (s *AgentSessionService) MessageNow(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, msg string) (bool, error) {
	row, err := s.active(ctx, info, projectKey, itemNumber, agentWriteRoles)
	if err != nil {
		return false, err
	}
	if row.Closing() {
		return false, errAgentSessionClosing()
	}
	interrupted, err := s.interruptIfWaiting(ctx, row, msg)
	e := actorFromInfo(sessionEntry("session.message_now", model.ServerLogTriggerRequest, row, nil), info)
	e.Metadata = map[string]any{"message": msg}
	s.record(ctx, withOutcome(e, err))
	return interrupted, err
}

// interruptIfWaiting sends msg now if it still waits for the agent: loom holds
// it, or it is a next_step message, which loom never holds and submits when the
// turn ends or is cut.
func (s *AgentSessionService) interruptIfWaiting(ctx context.Context, row *model.LoomSession, msg string) (bool, error) {
	raw, _, err := s.loom.Session(ctx, *row.LoomSessionID)
	if err != nil {
		return false, interruptError(err)
	}
	list, _ := loom.SessionUndelivered(raw)
	for _, m := range list {
		if m.ID == msg && m.Failed == "" && (m.Held || m.Mode == agentSendNextStep) {
			return s.deliverNow(ctx, row)
		}
	}
	return false, errAgentMessageNotWaiting()
}

// interruptIfHeld sends the message msg now, but only while loom still holds
// it: one loom did not hold is already going to the agent, and an interrupt
// would cut the turn that reads it.
func (s *AgentSessionService) interruptIfHeld(ctx context.Context, row *model.LoomSession, msg string) (bool, error) {
	raw, _, err := s.loom.Session(ctx, *row.LoomSessionID)
	if err != nil {
		return false, loomError(err)
	}
	list, _ := loom.SessionUndelivered(raw)
	for _, m := range list {
		if m.ID == msg && m.Held {
			return s.deliverNow(ctx, row)
		}
	}
	return false, nil
}

// deliverNow is the one place that knows "now" is an interrupt: the message
// loom holds goes in when the cut turn ends.
func (s *AgentSessionService) deliverNow(ctx context.Context, row *model.LoomSession) (bool, error) {
	return s.interruptTurn(ctx, row)
}

// interruptTurn stops row's running turn and reports whether one was running.
// It never ends the row, and does not use relayError: a 404 here may be a loom
// that lacks the route while the session is live.
func (s *AgentSessionService) interruptTurn(ctx context.Context, row *model.LoomSession) (bool, error) {
	interrupted, err := s.loom.Interrupt(ctx, *row.LoomSessionID)
	if err != nil {
		return false, interruptError(err)
	}
	return interrupted, nil
}

// interruptError maps a failure of an interrupt, or of the session read before
// one, to a keyed service error.
func interruptError(err error) error {
	var rej *loom.RejectedError
	switch {
	case errors.Is(err, loom.ErrNotFound):
		return errAgentSendModesUnavailable()
	case errors.As(err, &rej) && rej.Status == 409:
		return errAgentInterruptRefused(rej.Message)
	default:
		return loomError(err)
	}
}

// agentRefusal tells the sender of an accepted message why it was not sent
// now. A failure with no key, such as an answer that can't be read, is logged
// and reported as loom_unreachable.
func agentRefusal(ctx context.Context, err error) *AgentRefusal {
	key, params := model.ErrorKey(err)
	switch key {
	case "":
		log.Ctx(ctx).Warn().Err(err).Msg("sending an agent message now")
		return &AgentRefusal{Key: "loom_unreachable"}
	case "agent_interrupt_refused":
		return &AgentRefusal{Key: key, Message: params["message"]}
	default:
		return &AgentRefusal{Key: key}
	}
}

// loomCommandName is the first word of a slash command, after the slash.
var loomCommandName = regexp.MustCompile(`^[A-Za-z0-9_:-]{1,128}$`)

// isLoomCommand reports whether loom takes text for a slash command, by the
// rule of parseCommand in loom's core/mod_command.go.
func isLoomCommand(text string) bool {
	rest, ok := strings.CutPrefix(strings.TrimSpace(text), "/")
	if !ok {
		return false
	}
	// The name ends at the first space; one straight after the slash leaves none.
	if end := strings.IndexFunc(rest, unicode.IsSpace); end >= 0 {
		rest = rest[:end]
	}
	return loomCommandName.MatchString(rest)
}
