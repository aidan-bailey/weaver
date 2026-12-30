package service

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"github.com/google/uuid"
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

// AgentTags finds and renders the entities a message tags (*AssistantTagService).
type AgentTags interface {
	Search(ctx context.Context, info *model.AuthInfo, q string, c model.AssistantTagContext) ([]model.AssistantTagResult, error)
	Render(ctx context.Context, info *model.AuthInfo, refs []model.AssistantTagRef, c model.AssistantTagContext) (string, []model.AssistantStoredTag, error)
}

// SetTags sets what reads the entities a message tags. It is a setter because
// only the server sets it; left nil, a send with tags fails
// assistant_tag_unavailable and a tag search finds nothing.
func (s *AgentSessionService) SetTags(t AgentTags) { s.tags = t }

// AgentSend is one message a person sends to the session.
type AgentSend struct {
	Text        string
	Mode        string
	Tags        []model.AssistantTagRef
	Attachments []uuid.UUID // attachments of the item
	Namespace   string      // the URL's slug, for the tags' context
}

// Send sends a message to the active session: its text in its mode, with the
// details of its tags behind the words. A slash command takes no mode, since
// loom refuses one for it, and no tags or attachments. Requires
// owner/admin/member.
func (s *AgentSessionService) Send(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, send AgentSend) (AgentSendResult, error) {
	row, err := s.active(ctx, info, projectKey, itemNumber, agentWriteRoles)
	if err != nil {
		return AgentSendResult{}, err
	}
	if row.Closing() {
		return AgentSendResult{}, errAgentSessionClosing()
	}
	mode := send.Mode
	switch mode {
	case "", agentSendWhenFinished, agentSendNextStep, agentSendNow:
	default:
		return AgentSendResult{}, errAgentSendModeInvalid()
	}

	result := AgentSendResult{Command: isLoomCommand(send.Text)}
	if result.Command && len(send.Tags) > 0 {
		return AgentSendResult{}, errAgentCommandTakesNoExtras()
	}
	text, counts := send.Text, map[string]any{}
	// A message with no words stays as it came, for loom to refuse: the tags'
	// details are not a message of their own.
	if len(send.Tags) > 0 && strings.TrimSpace(send.Text) != "" {
		composed, tags, err := s.composeSend(ctx, info, projectKey, itemNumber, send)
		if err != nil {
			return AgentSendResult{}, err
		}
		text, counts["tags"] = composed, tags
		log.Ctx(ctx).Info().Fields(counts).Msg("sending an agent message with tags")
	}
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
		counts["mode"] = mode
	}
	if len(counts) > 0 {
		e.Metadata = counts // the mode and how many tags, never the text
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

// composeSend is the text loom gets for a message with tags, and how many it
// holds. The details are read with the sender's own access, in the namespace
// and project of the send's URL.
func (s *AgentSessionService) composeSend(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, send AgentSend) (string, int, error) {
	if s.tags == nil {
		return "", 0, errTagUnavailable(tagFallbackLabel(send.Tags[0]))
	}
	block, tags, err := s.tags.Render(ctx, info, send.Tags, model.AssistantTagContext{Namespace: send.Namespace, ProjectKey: projectKey})
	if err != nil {
		// As it is: the tag service's message is what the sender reads.
		return "", 0, err
	}
	text, err := composeAgentMessage(send.Text, fmt.Sprintf("%s-%d", projectKey, itemNumber), nil, block, tags)
	if err != nil {
		return "", 0, err
	}
	return text, len(tags), nil
}

// SearchTags lists what the @ popup of the item's agent chat offers for q,
// ranked for the URL's namespace and project. It needs no session. Requires
// owner/admin/member.
func (s *AgentSessionService) SearchTags(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, namespace, q string) ([]model.AssistantTagResult, error) {
	if !s.Enabled() {
		return nil, errLoomNotConfigured()
	}
	if _, _, err := s.itemFor(ctx, info, projectKey, itemNumber, agentWriteRoles); err != nil {
		return nil, err
	}
	var found []model.AssistantTagResult
	if s.tags != nil {
		var err error
		found, err = s.tags.Search(ctx, info, q, model.AssistantTagContext{Namespace: namespace, ProjectKey: projectKey})
		if err != nil {
			return nil, fmt.Errorf("searching tags: %w", err)
		}
	}
	if found == nil {
		found = []model.AssistantTagResult{}
	}
	return found, nil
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
