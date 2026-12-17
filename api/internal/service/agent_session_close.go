package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/loom"
	"github.com/aidan-bailey/weaver/internal/model"
)

// Loom session statuses the close machine reads: a session in either is at
// rest and its chats can be copied.
const (
	loomStatusPaused      = "Paused"
	loomStatusRecoverable = "Recoverable"
)

// Close error keys stored in close_error.
const (
	closeErrChatsUnreadable   = "loom_chats_unreadable"
	closeErrArchiveBusy       = "loom_archive_busy"
	closeErrArchiveUnreadable = "loom_archive_unreadable"
	closeErrStorageFailed     = "archive_storage_failed"
	closeErrLoomRejected      = "loom_rejected"
	closeErrWrapUpFailed      = "close_wrap_up_failed"
)

// agentOutputHoldGrace is how long past the wrap-up's budget a close still
// holds its pause for a finished reply nobody has collected.
const agentOutputHoldGrace = 2 * time.Minute

// archiveKey is the object key of a file in a closed session's archive.
func archiveKey(rowID uuid.UUID, rest string) string {
	return "loom-archives/" + rowID.String() + "/" + rest
}

func conversationKey(rowID uuid.UUID, conv string) string {
	return archiveKey(rowID, "conversations/"+url.PathEscape(conv)+".json")
}

// documentKey is the object key of a session's copied document.
func documentKey(rowID uuid.UUID, kind, path string) string {
	return archiveKey(rowID, "documents/"+kind+"/"+url.PathEscape(path)+".json")
}

func agentChatKey(rowID uuid.UUID, conv, agent string) string {
	return archiveKey(rowID, "agents/"+url.PathEscape(conv)+"/"+url.PathEscape(agent)+".json")
}

// --- Close and Copy now ---

// AgentCloseOptions are what a close request may ask for beyond the close.
type AgentCloseOptions struct {
	// SkipWrapUp closes without waiting for the agent's wrap-up: the close
	// starts with the wrap-up already skipped.
	SkipWrapUp bool
}

// Close starts closing the work item's active session: Weaver asks the agent
// to record its rulings and deferred minors, pauses it in loom, copies its
// chats into storage and kills it, step by step in the worker's loom.close
// task. With opts.SkipWrapUp the wrap-up is skipped from the start. A session
// already closing is returned as it is, except that opts.SkipWrapUp skips the
// wrap-up of one still at that step; one whose last close failed is an
// ordinary active session, so Close on it is the retry. Requires project
// owner/admin/member.
func (s *AgentSessionService) Close(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, opts AgentCloseOptions) (*AgentSessionView, error) {
	row, err := s.active(ctx, info, projectKey, itemNumber, agentWriteRoles)
	if err != nil {
		return nil, err
	}
	if row.Closing() {
		if opts.SkipWrapUp && row.CloseStep != nil && *row.CloseStep == model.LoomCloseStepWrappingUp && !row.CloseSkipWrapUp {
			if err := s.sessions.SetCloseSkipWrapUp(ctx, row.ID, s.now().UTC()); err != nil {
				return nil, fmt.Errorf("skipping the agent's wrap-up: %w", err)
			}
			row.CloseSkipWrapUp = true
		}
		return s.completeView(ctx, &AgentSessionView{Session: row}), nil
	}
	at := s.now().UTC()
	if err := s.sessions.RequestClose(ctx, row.ID, info.UserID, at, nil, opts.SkipWrapUp); err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, errAgentSessionGone()
		}
		return nil, fmt.Errorf("requesting the agent session close: %w", err)
	}
	step := model.LoomCloseStepWrappingUp
	by := info.UserID
	row.CloseRequestedAt, row.CloseRequestedBy, row.CloseStep = &at, &by, &step
	row.CloseError, row.CloseSkipJobs, row.CloseSkipWrapUp = nil, false, opts.SkipWrapUp
	row.ClosePrompt = nil
	s.record(ctx, actorFromInfo(sessionEntry("session.close_requested", model.ServerLogTriggerRequest, row, nil), info))
	return s.completeView(ctx, &AgentSessionView{Session: row}), nil
}

// CopyNow stops a closing session waiting for its loom jobs: the close goes
// on to copy the chats at the next loom.close run. A close past that step is
// returned as it is. Requires project owner/admin/member.
func (s *AgentSessionService) CopyNow(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int) (*AgentSessionView, error) {
	row, err := s.active(ctx, info, projectKey, itemNumber, agentWriteRoles)
	if err != nil {
		return nil, err
	}
	if !row.Closing() {
		return nil, errAgentSessionNotClosing()
	}
	if row.CloseStep != nil && *row.CloseStep == model.LoomCloseStepWaitingJobs && !row.CloseSkipJobs {
		if err := s.sessions.SetCloseSkipJobs(ctx, row.ID, s.now().UTC()); err != nil {
			return nil, fmt.Errorf("skipping the wait for loom jobs: %w", err)
		}
		row.CloseSkipJobs = true
	}
	return s.completeView(ctx, &AgentSessionView{Session: row}), nil
}

// SkipWrapUp stops a closing session waiting for the agent's wrap-up: the
// close goes on to the next step at the next loom.close run. A close past the
// wrap-up step is returned as it is. Requires project owner/admin/member.
func (s *AgentSessionService) SkipWrapUp(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int) (*AgentSessionView, error) {
	row, err := s.active(ctx, info, projectKey, itemNumber, agentWriteRoles)
	if err != nil {
		return nil, err
	}
	if !row.Closing() {
		return nil, errAgentSessionNotClosing()
	}
	if row.CloseStep != nil && *row.CloseStep == model.LoomCloseStepWrappingUp && !row.CloseSkipWrapUp {
		if err := s.sessions.SetCloseSkipWrapUp(ctx, row.ID, s.now().UTC()); err != nil {
			return nil, fmt.Errorf("skipping the agent's wrap-up: %w", err)
		}
		row.CloseSkipWrapUp = true
	}
	return s.completeView(ctx, &AgentSessionView{Session: row}), nil
}

// --- the step machine ---

// closeRun is one advanceClose call's working state.
type closeRun struct {
	row      *model.LoomSession
	raw      json.RawMessage
	st       loom.SessionState
	deadline time.Time // no new chat is started at or after it
}

// AdvanceCloses advances every closing session through its steps (the
// worker's loom.close task), in order, until agentCloseBudget has elapsed;
// what is left waits for the next run. It reads each session from loom
// itself: a session loom no longer has ends through closeGone, and when loom
// is unreachable or refuses the token the remaining closes record the error
// and the run stops.
func (s *AgentSessionService) AdvanceCloses(ctx context.Context) error {
	if !s.Enabled() {
		return nil
	}
	rows, err := s.sessions.ListActive(ctx)
	if err != nil {
		return fmt.Errorf("listing active agent sessions: %w", err)
	}
	var closing []*model.LoomSession
	for i := range rows {
		if rows[i].Closing() && rows[i].LoomSessionID != nil {
			closing = append(closing, &rows[i])
		}
	}
	if len(closing) == 0 {
		return nil
	}
	if s.chats == nil || s.storage == nil {
		log.Ctx(ctx).Error().Msg("agent sessions are closing but archive storage is not configured")
		return nil
	}
	deadline := s.now().Add(agentCloseBudget)
	for i, row := range closing {
		if !s.now().Before(deadline) {
			return nil
		}
		raw, st, err := s.loom.Session(ctx, *row.LoomSessionID)
		switch {
		case err == nil:
			// Stored before advanceClose, which may end the row, after which
			// its figures no longer change.
			s.storeUsage(ctx, row, st.Usage)
			s.storeBranch(ctx, row, st.Branch)
			s.storeWhereabouts(ctx, row, st.Whereabouts)
		case errors.Is(err, loom.ErrNotFound):
			if gerr := s.closeGone(ctx, row); gerr != nil {
				log.Ctx(ctx).Error().Err(gerr).Str("loom_session_row", row.ID.String()).Msg("ending a gone closing agent session")
			}
			continue
		default:
			key := syncErrorKey(err)
			log.Ctx(ctx).Warn().Err(err).Msg("closing agent sessions stopped: loom could not be read")
			for _, rest := range closing[i:] {
				s.closeStay(ctx, rest, key)
			}
			return nil
		}
		s.advanceClose(ctx, row, raw, st, deadline)
	}
	return nil
}

// advanceClose runs the row's close steps until one must wait, storing each
// step reached. Errors are recorded on the row, never returned: the next run
// retries.
func (s *AgentSessionService) advanceClose(ctx context.Context, row *model.LoomSession, raw json.RawMessage, st loom.SessionState, deadline time.Time) {
	r := &closeRun{row: row, raw: raw, st: st, deadline: deadline}
	for row.Closing() {
		// A closing row with no step stored starts at pausing.
		step := model.LoomCloseStepPausing
		if row.CloseStep != nil {
			step = *row.CloseStep
		}
		var advanced bool
		switch step {
		case model.LoomCloseStepWrappingUp:
			advanced = s.closeWrappingUp(ctx, r)
		case model.LoomCloseStepPausing:
			advanced = s.closePausing(ctx, r)
		case model.LoomCloseStepWaitingJobs:
			advanced = s.closeWaitingJobs(ctx, r)
		case model.LoomCloseStepCopying:
			advanced = s.closeCopying(ctx, r)
		case model.LoomCloseStepArchiving:
			advanced = s.closeArchiving(ctx, r)
		case model.LoomCloseStepKilling:
			advanced = s.closeKilling(ctx, r)
		default:
			log.Ctx(ctx).Error().Str("loom_session_row", row.ID.String()).Str("close_step", step).Msg("closing agent session in an unknown step")
		}
		if !advanced {
			return
		}
	}
}

func (s *AgentSessionService) closePausing(ctx context.Context, r *closeRun) bool {
	if s.holdForOutput(ctx, r) {
		return s.closeWait(ctx, r.row)
	}
	if atRest(r.st.Status) {
		return s.moveTo(ctx, r.row, model.LoomCloseStepWaitingJobs)
	}
	err := s.loom.Pause(ctx, *r.row.LoomSessionID)
	var rej *loom.RejectedError
	switch {
	case err == nil:
	case errors.Is(err, loom.ErrNotFinished), errors.As(err, &rej):
		// Not pausable yet: loom's status, read next run, decides.
		return s.closeWait(ctx, r.row)
	default:
		return s.closeLoomFailure(ctx, r.row, err)
	}
	raw, st, err := s.loom.Session(ctx, *r.row.LoomSessionID)
	if err != nil {
		return s.closeLoomFailure(ctx, r.row, err)
	}
	s.applyState(ctx, r.row, st)
	r.raw, r.st = raw, st
	if !atRest(st.Status) {
		return s.closeWait(ctx, r.row)
	}
	return s.moveTo(ctx, r.row, model.LoomCloseStepWaitingJobs)
}

// holdForOutput reports whether the pause should wait: the session is Ready
// with an agent output run still pending, and the close is within the
// wrap-up budget plus agentOutputHoldGrace of being requested. A failed lookup
// does not hold: a close must not stall on the database.
func (s *AgentSessionService) holdForOutput(ctx context.Context, r *closeRun) bool {
	if s.outputHold == nil || r.st.Status != loomStatusReady || r.row.CloseRequestedAt == nil {
		return false
	}
	if !s.now().Before(r.row.CloseRequestedAt.Add(wrapUpBudget(r.row) + agentOutputHoldGrace)) {
		return false
	}
	pending, err := s.outputHold.HasPendingForSession(ctx, r.row.ID)
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Str("loom_session_row", r.row.ID.String()).Msg("closing an agent session: looking up its pending agent output failed")
		return false
	}
	return pending
}

func atRest(status string) bool {
	return status == loomStatusPaused || status == loomStatusRecoverable
}

func (s *AgentSessionService) closeWaitingJobs(ctx context.Context, r *closeRun) bool {
	if !atRest(r.st.Status) {
		// Resumed in loom since it was paused: pause it again first.
		s.moveTo(ctx, r.row, model.LoomCloseStepPausing)
		return false
	}
	if r.st.LiveJobs > 0 && !r.row.CloseSkipJobs {
		return s.closeWait(ctx, r.row)
	}
	key := archiveKey(r.row.ID, "session.json")
	if _, err := s.storage.Put(ctx, key, bytes.NewReader(r.raw), int64(len(r.raw)), "application/json"); err != nil {
		return s.closeStoreFailure(ctx, r.row, fmt.Errorf("storing the session object: %w", err))
	}
	return s.moveTo(ctx, r.row, model.LoomCloseStepCopying)
}

// chatFile is the JSON stored for one conversation or agent.
type chatFile struct {
	Conversation string            `json:"conversation"`
	Agent        *string           `json:"agent"`
	RemoteURL    *string           `json:"remote_url"`
	Turns        []json.RawMessage `json:"turns"`
}

func (s *AgentSessionService) closeCopying(ctx context.Context, r *closeRun) bool {
	if !atRest(r.st.Status) {
		s.moveTo(ctx, r.row, model.LoomCloseStepPausing)
		return false
	}
	id := *r.row.LoomSessionID
	chats, err := s.loom.Chats(ctx, id)
	if err != nil {
		var rej *loom.RejectedError
		if errors.As(err, &rej) && rej.Status == 409 {
			s.closeFail(ctx, r.row, closeErrChatsUnreadable)
			return false
		}
		return s.closeLoomFailure(ctx, r.row, err)
	}
	stored, err := s.chats.ListBySession(ctx, r.row.ID)
	if err != nil {
		return s.closeStoreFailure(ctx, r.row, fmt.Errorf("listing the copied chats: %w", err))
	}
	have := make(map[string]int64, len(stored))
	for _, c := range stored {
		have[c.Kind+"|"+c.LoomChatID] = c.LoomBytes
	}
	var remote struct {
		RemoteURL string `json:"remote_url"`
	}
	_ = json.Unmarshal(r.raw, &remote) // a Session object without it just has no link
	remoteURL := nilIfBlank(remote.RemoteURL)

	copied := func(kind, chatID string, size int64) bool {
		b, ok := have[kind+"|"+chatID]
		return ok && b == size
	}
	for _, c := range chats.Conversations {
		if copied(model.LoomChatConversation, c.ID, c.Bytes) {
			continue
		}
		if !s.now().Before(r.deadline) {
			return false
		}
		chat := &model.LoomSessionChat{
			LoomSessionRowID: r.row.ID, Kind: model.LoomChatConversation, LoomChatID: c.ID, ConversationID: c.ID,
			Entrypoint: nilIfBlank(c.Entrypoint), IsCurrent: c.Current, LoomBytes: c.Bytes,
			StartedAt: parseLoomTime(c.Started), UpdatedAtLoom: parseLoomTime(c.Updated),
			StorageKey: conversationKey(r.row.ID, c.ID),
		}
		if !s.copyChat(ctx, r, chat, remoteURL, "") {
			return false
		}
	}
	for _, a := range chats.Agents {
		if a.Missing || copied(model.LoomChatAgent, a.ID, a.Bytes) {
			continue
		}
		if !s.now().Before(r.deadline) {
			return false
		}
		chat := &model.LoomSessionChat{
			LoomSessionRowID: r.row.ID, Kind: model.LoomChatAgent, LoomChatID: a.ID, ConversationID: a.Conversation,
			AgentType: nilIfBlank(a.Type), Description: nilIfBlank(a.Description), LoomBytes: a.Bytes,
			StartedAt:  parseLoomTime(a.Started),
			StorageKey: agentChatKey(r.row.ID, a.Conversation, a.ID),
		}
		if !s.copyChat(ctx, r, chat, remoteURL, a.ID) {
			return false
		}
	}
	// A last copy of the session's documents. Best effort, so its result is
	// discarded: a refused or unreachable document must never hold the close,
	// and the worker's last copy stands. It asks for a document the worker
	// remembers as refused too (force): loom's 409 covers states that pass.
	s.copyDocuments(ctx, r.row, r.raw, r.deadline, true)
	return s.moveTo(ctx, r.row, model.LoomCloseStepArchiving)
}

// copyChat pages one transcript from loom, stores its file and upserts its
// row. agent is "" for a conversation. It records any failure on the row and
// reports whether the chat is stored.
func (s *AgentSessionService) copyChat(ctx context.Context, r *closeRun, chat *model.LoomSessionChat, remoteURL *string, agent string) bool {
	turns := []json.RawMessage{}
	before := ""
	for {
		page, err := s.loom.ChatTurns(ctx, *r.row.LoomSessionID, chat.ConversationID, agent, before)
		if err != nil {
			return s.closeLoomFailure(ctx, r.row, err)
		}
		turns = append(append([]json.RawMessage{}, page.Turns...), turns...)
		if page.Earlier == nil {
			break
		}
		next := strconv.FormatInt(*page.Earlier, 10)
		if next == before {
			return s.closeLoomFailure(ctx, r.row, fmt.Errorf("%w: loom returned the same earlier page twice", loom.ErrUnreachable))
		}
		before = next
	}
	file := chatFile{Conversation: chat.ConversationID, Agent: nilIfBlank(agent), RemoteURL: remoteURL, Turns: turns}
	data, err := json.Marshal(file)
	if err != nil {
		return s.closeStoreFailure(ctx, r.row, fmt.Errorf("encoding a chat file: %w", err))
	}
	if _, err := s.storage.Put(ctx, chat.StorageKey, bytes.NewReader(data), int64(len(data)), "application/json"); err != nil {
		return s.closeStoreFailure(ctx, r.row, fmt.Errorf("storing a chat file: %w", err))
	}
	chat.TurnCount = len(turns)
	if err := s.chats.Upsert(ctx, chat); err != nil {
		return s.closeStoreFailure(ctx, r.row, fmt.Errorf("recording a copied chat: %w", err))
	}
	return true
}

// parseLoomTime parses a loom timestamp; nil when it is blank or malformed.
func parseLoomTime(v string) *time.Time {
	t, err := time.Parse(time.RFC3339Nano, v)
	if err != nil {
		return nil
	}
	t = t.UTC()
	return &t
}

func (s *AgentSessionService) closeArchiving(ctx context.Context, r *closeRun) bool {
	row := r.row
	body, size, err := s.loom.ChatsArchive(ctx, *row.LoomSessionID)
	var rej *loom.RejectedError
	switch {
	case err == nil:
		defer body.Close()
	case errors.Is(err, loom.ErrArchiveBusy):
		return s.closeStay(ctx, row, closeErrArchiveBusy)
	case errors.As(err, &rej) && rej.Status == 409:
		// loom answers 409 for any export failure, so it means "no chats to
		// zip" only when this close copied none; otherwise it is a failure
		// to retry, and the session is kept.
		stored, lerr := s.chats.ListBySession(ctx, row.ID)
		if lerr != nil {
			return s.closeStoreFailure(ctx, row, fmt.Errorf("listing the copied chats: %w", lerr))
		}
		if len(stored) > 0 {
			log.Ctx(ctx).Warn().Err(err).Str("loom_session_row", row.ID.String()).Msg("closing an agent session: loom could not export the chat archive")
			return s.closeStay(ctx, row, closeErrArchiveUnreadable)
		}
		return s.setArchived(ctx, row, nil, nil)
	default:
		return s.closeLoomFailure(ctx, row, err)
	}

	var src io.Reader = body
	if size < 0 {
		tmp, err := os.CreateTemp("", "loom-archive-*")
		if err != nil {
			return s.closeStoreFailure(ctx, row, fmt.Errorf("spooling the chat archive: %w", err))
		}
		defer func() {
			tmp.Close()
			os.Remove(tmp.Name())
		}()
		n, err := io.Copy(tmp, body)
		if err != nil {
			return s.closeLoomFailure(ctx, row, fmt.Errorf("%w: reading the chat archive: %v", loom.ErrUnreachable, err))
		}
		if _, err := tmp.Seek(0, io.SeekStart); err != nil {
			return s.closeStoreFailure(ctx, row, fmt.Errorf("rewinding the spooled chat archive: %w", err))
		}
		src, size = tmp, n
	}
	key := archiveKey(row.ID, "chats.zip")
	if _, err := s.storage.Put(ctx, key, src, size, "application/zip"); err != nil {
		return s.closeStoreFailure(ctx, row, fmt.Errorf("storing the chat archive: %w", err))
	}
	return s.setArchived(ctx, row, &key, &size)
}

func (s *AgentSessionService) setArchived(ctx context.Context, row *model.LoomSession, key *string, size *int64) bool {
	at := s.now().UTC()
	if err := s.sessions.SetArchived(ctx, row.ID, key, size, at); err != nil {
		return s.closeStoreFailure(ctx, row, fmt.Errorf("recording the archive: %w", err))
	}
	step := model.LoomCloseStepKilling
	row.ArchiveZipKey, row.ArchiveZipBytes, row.ArchivedAt = key, size, &at
	row.CloseStep, row.CloseError = &step, nil
	// Recording the archive moves the close to killing, as moveTo would.
	s.recordRow(ctx, "session.close."+step, model.ServerLogTriggerSchedule, row, closedBy(row), nil)
	return true
}

func (s *AgentSessionService) closeKilling(ctx context.Context, r *closeRun) bool {
	if r.row.ArchivedAt == nil {
		// Unreachable by the step order; never kill a session whose chats
		// may not be stored.
		log.Ctx(ctx).Error().Str("loom_session_row", r.row.ID.String()).Msg("closing an agent session reached killing without an archive; going back to archiving")
		s.moveTo(ctx, r.row, model.LoomCloseStepArchiving)
		return false
	}
	// One more read, so the branch facts stored are the last loom had: the kill removes
	// the worktree. A failed read never holds the close back, and neither does a read
	// answering not found: the kill below settles a session loom no longer has. The read
	// repeats on each ErrNotFinished retry, one GET per retry; marking it done once
	// would need state kept across the worker's passes.
	if _, st, rerr := s.loom.Session(ctx, *r.row.LoomSessionID); rerr != nil {
		log.Ctx(ctx).Warn().Err(rerr).Str("loom_session_row", r.row.ID.String()).Msg("closing an agent session: reading loom before the kill failed; killing with what is stored")
	} else {
		s.storeUsage(ctx, r.row, st.Usage)
		s.storeBranch(ctx, r.row, st.Branch)
		s.storeWhereabouts(ctx, r.row, st.Whereabouts)
	}
	err := s.loom.Kill(ctx, *r.row.LoomSessionID)
	switch {
	case err == nil, errors.Is(err, loom.ErrNotFound):
		if eerr := s.endClose(ctx, r.row, model.LoomCloseStepClosed, nil); eerr != nil {
			return s.closeStoreFailure(ctx, r.row, eerr)
		}
		return true
	case errors.Is(err, loom.ErrNotFinished):
		return s.closeWait(ctx, r.row)
	default:
		return s.closeLoomFailure(ctx, r.row, err)
	}
}

// closeGone ends a closing session loom no longer has: closed when its chats
// were already stored, failed (keeping the chats copied so far) when not. The
// store decides which from its own archived_at; the row is mirrored from its
// own view, which may be a step behind.
func (s *AgentSessionService) closeGone(ctx context.Context, row *model.LoomSession) error {
	if row.EndedAt != nil {
		return nil
	}
	s.revokeKeys(ctx, row)
	at := s.now().UTC()
	if err := s.sessions.EndGone(ctx, row.ID, at); err != nil {
		return fmt.Errorf("ending gone agent session: %w", err)
	}
	step, closeErr := model.LoomCloseStepClosed, (*string)(nil)
	if row.ArchivedAt == nil {
		key := "agent_session_gone"
		step, closeErr = model.LoomCloseStepFailed, &key
	}
	row.EndedAt, row.APIKeyID, row.PendingKeyIDs, row.CloseStep, row.CloseError = &at, nil, nil, &step, closeErr
	s.recordGone(ctx, row, closedBy(row), step)
	return nil
}

// endClose ends the row as the close's last act: it revokes the key and
// stores the final step and error.
func (s *AgentSessionService) endClose(ctx context.Context, row *model.LoomSession, step string, closeErr *string) error {
	if row.EndedAt != nil {
		return nil
	}
	s.revokeKeys(ctx, row)
	at := s.now().UTC()
	if err := s.sessions.EndClose(ctx, row.ID, step, closeErr, at); err != nil {
		return fmt.Errorf("ending closed agent session: %w", err)
	}
	row.EndedAt, row.APIKeyID, row.PendingKeyIDs, row.CloseStep, row.CloseError = &at, nil, nil, &step, closeErr
	s.recordCloseEnd(ctx, row, step, closeErr)
	return nil
}

// recordCloseEnd records the last step of a close: session.close.closed, or
// session.close.failed with the error key stored.
func (s *AgentSessionService) recordCloseEnd(ctx context.Context, row *model.LoomSession, step string, closeErr *string) {
	e := sessionEntry("session.close."+step, model.ServerLogTriggerSchedule, row, closedBy(row))
	if closeErr != nil {
		e = withErrorKey(e, *closeErr)
	}
	s.record(ctx, e)
}

// --- step bookkeeping ---

// moveTo stores the next step, clearing the last error, and mirrors it on row.
func (s *AgentSessionService) moveTo(ctx context.Context, row *model.LoomSession, step string) bool {
	if err := s.sessions.SetCloseStep(ctx, row.ID, step, s.now().UTC()); err != nil {
		log.Ctx(ctx).Error().Err(err).Str("loom_session_row", row.ID.String()).Str("close_step", step).Msg("storing the close step")
		return false
	}
	// Storing the step the row is already in only forgets its error (closeWait):
	// that is no step moved to.
	moved := row.CloseStep == nil || *row.CloseStep != step
	row.CloseStep, row.CloseError = &step, nil
	if moved {
		s.recordRow(ctx, "session.close."+step, model.ServerLogTriggerSchedule, row, closedBy(row), nil)
	}
	return true
}

// closeWait leaves the row in its step with nothing to report, forgetting an
// error an earlier run recorded.
func (s *AgentSessionService) closeWait(ctx context.Context, row *model.LoomSession) bool {
	if row.CloseError != nil && row.CloseStep != nil {
		s.moveTo(ctx, row, *row.CloseStep)
	}
	return false
}

// closeStay records a transient error and leaves the row in its step.
func (s *AgentSessionService) closeStay(ctx context.Context, row *model.LoomSession, key string) bool {
	// A close stuck on one error is retried every run: it is one entry, until
	// the error changes or a wait clears it.
	fresh := row.CloseError == nil || *row.CloseError != key
	if err := s.sessions.SetCloseError(ctx, row.ID, key, s.now().UTC()); err != nil {
		log.Ctx(ctx).Error().Err(err).Str("loom_session_row", row.ID.String()).Msg("recording a close error")
		return false
	}
	row.CloseError = &key
	if fresh {
		s.record(ctx, withErrorKey(sessionEntry("session.close.stalled", model.ServerLogTriggerSchedule, row, closedBy(row)), key))
	}
	return false
}

// closeFail ends the close for good: the row is an ordinary active session
// again, with the error shown.
func (s *AgentSessionService) closeFail(ctx context.Context, row *model.LoomSession, key string) {
	if err := s.sessions.FailClose(ctx, row.ID, key, s.now().UTC()); err != nil {
		log.Ctx(ctx).Error().Err(err).Str("loom_session_row", row.ID.String()).Msg("failing a close")
		return
	}
	step := model.LoomCloseStepFailed
	row.CloseRequestedAt, row.CloseStep, row.CloseError = nil, &step, &key
	s.recordCloseEnd(ctx, row, step, &key)
	if s.closeFailures != nil {
		s.closeFailures.CloseFailed(ctx, row)
	}
}

// closeLoomFailure handles a failed call to loom: a 404 ends the session
// through closeGone, anything else is transient.
func (s *AgentSessionService) closeLoomFailure(ctx context.Context, row *model.LoomSession, err error) bool {
	if errors.Is(err, loom.ErrNotFound) {
		if gerr := s.closeGone(ctx, row); gerr != nil {
			log.Ctx(ctx).Error().Err(gerr).Str("loom_session_row", row.ID.String()).Msg("ending a gone closing agent session")
		}
		return false
	}
	log.Ctx(ctx).Warn().Err(err).Str("loom_session_row", row.ID.String()).Msg("closing an agent session: loom call failed")
	var rej *loom.RejectedError
	if errors.As(err, &rej) {
		return s.closeStay(ctx, row, closeErrLoomRejected)
	}
	return s.closeStay(ctx, row, syncErrorKey(err))
}

// closeStoreFailure handles a failed write to storage or the database.
func (s *AgentSessionService) closeStoreFailure(ctx context.Context, row *model.LoomSession, err error) bool {
	log.Ctx(ctx).Warn().Err(err).Str("loom_session_row", row.ID.String()).Msg("closing an agent session: storing failed")
	return s.closeStay(ctx, row, closeErrStorageFailed)
}
