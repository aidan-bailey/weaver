package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/loom"
	"github.com/aidan-bailey/weaver/internal/model"
)

const (
	// defaultTransitionOutputTimeout is how long a run may wait for the
	// agent's reply, with the session sitting idle, before it is marked timed_out.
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
	Log            ActivityRecorder // optional: gets one server log entry per comment posted or given up
	Timeout        time.Duration    // 0 means defaultTransitionOutputTimeout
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

	run := &model.TransitionActionRun{
		ID:               uuid.Must(uuid.NewV7()),
		ActionID:         nilIfZero(in.Action.ID),
		ActionType:       in.Action.ActionType,
		ActionPosition:   in.Action.Position,
		WorkItemID:       in.WorkItemID,
		LoomSessionRowID: dp.RowID,
		WorkflowID:       nilIfZero(in.WorkflowID),
		Outcome:          dp.Outcome,
		FromStatus:       in.FromStatus,
		ToStatus:         in.ToStatus,
		TriggeredBy:      nilIfZero(in.TriggeredBy),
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

// nilIfZero returns a pointer to id, or nil for the nil UUID, which no row of
// a referenced table has: a foreign key column stores NULL instead.
func nilIfZero(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}

// Reasons a run settles without a posted reply.
const (
	reasonSessionEnded    = "the agent session ended before it replied"
	reasonCloseDropped    = "the close dropped the final prompt"
	reasonLoomLostSession = "loom no longer has the agent session"
	reasonTranscriptGap   = "the reply could not be found in the transcript"
	reasonPaused          = "the agent session was paused before it replied"
	reasonMergedTurn      = "answered together with an earlier run"
	reasonLoomWithoutText = "this loom sends no reply text; upgrade loom"
	reasonErrorPrefix     = "the agent stopped with an error: "
	reasonEmptyReply      = "the agent's reply was empty"
	reasonNoSendTime      = "the send time was not recorded"
	reasonIdlePrefix      = "no reply after the session sat idle for "
)

// Advance is the worker's pass over the pending runs: it delivers the replies
// already found, then reads loom for each pending run, oldest first, until
// transitionOutputBudget is spent. It does nothing when loom is off.
func (s *TransitionOutputService) Advance(ctx context.Context) error {
	if s.d.Loom == nil {
		return nil
	}
	deadline := s.d.Now().Add(transitionOutputBudget)
	s.deliverAll(ctx, deadline)

	if ctx.Err() != nil {
		return nil
	}
	runs, err := s.d.Runs.ListPending(ctx, transitionOutputBatch)
	if err != nil {
		return fmt.Errorf("listing pending transition action runs: %w", err)
	}
	for i := range runs {
		if ctx.Err() != nil {
			log.Ctx(ctx).Info().Int("left", len(runs)-i).Msg("transition outputs: cancelled; the rest wait for the next pass")
			break
		}
		if !s.d.Now().Before(deadline) {
			log.Ctx(ctx).Info().Int("left", len(runs)-i).Msg("transition outputs: out of time; the rest wait for the next pass")
			break
		}
		s.collect(ctx, &runs[i])
	}
	return nil
}

// deliverAll posts the comments of settled runs that have none yet, until the
// deadline or ctx is done. A run it cannot finish stays for the next pass.
func (s *TransitionOutputService) deliverAll(ctx context.Context, deadline time.Time) {
	runs, err := s.d.Runs.ListUndelivered(ctx, transitionOutputBatch)
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Msg("transition outputs: listing the undelivered comments")
		return
	}
	for i := range runs {
		if ctx.Err() != nil {
			return
		}
		if !s.d.Now().Before(deadline) {
			log.Ctx(ctx).Info().Int("left", len(runs)-i).Msg("transition outputs: out of time; the comments left wait for the next pass")
			return
		}
		s.deliver(ctx, &runs[i])
	}
}

// deliver writes a settled run's comment, under the comment ID fixed when the
// run settled, so a pass that dies between the insert and MarkDelivered finds
// the comment on its retry and posts nothing twice. A run whose comment can
// never be written is given up on; any other failure leaves it for the next
// pass.
func (s *TransitionOutputService) deliver(ctx context.Context, run *model.TransitionActionRun) {
	logger := log.Ctx(ctx).With().Str("run", run.ID.String()).Logger()
	if run.CommentID == nil {
		// ListUndelivered only returns runs that hold a comment ID.
		logger.Warn().Msg("transition outputs: an undelivered run has no comment id")
		return
	}
	if run.CommentBody == nil {
		logger.Warn().Msg("transition outputs: an undelivered run has no comment body")
		s.giveUp(ctx, run, "comment body missing", "comment_body_missing")
		return
	}

	_, err := s.d.Comments.GetByID(ctx, *run.CommentID)
	switch {
	case err == nil:
		s.markDelivered(ctx, run)
		return
	case !errors.Is(err, model.ErrNotFound):
		logger.Warn().Err(err).Msg("transition outputs: checking for the comment")
		return
	}

	item, err := s.d.Items.GetByID(ctx, run.WorkItemID)
	if errors.Is(err, model.ErrNotFound) {
		s.giveUp(ctx, run, "work item gone", "work_item_gone")
		return
	}
	if err != nil {
		logger.Warn().Err(err).Msg("transition outputs: loading the work item")
		return
	}
	project, err := s.d.Projects.GetByID(ctx, item.ProjectID)
	if errors.Is(err, model.ErrNotFound) {
		// ProjectService.Delete soft-deletes only the project row, so the item
		// is still found while the project is not.
		s.giveUp(ctx, run, "project gone", "project_gone")
		return
	}
	if err != nil {
		logger.Warn().Err(err).Msg("transition outputs: loading the project")
		return
	}
	bot, err := resolveAgentUser(ctx, s.d.Users, s.d.Members, s.d.AgentUserEmail, project.ID)
	if err != nil {
		if key, _ := model.ErrorKey(err); key == "agent_user_missing" || key == "agent_user_not_member" {
			s.giveUp(ctx, run, err.Error(), key)
			return
		}
		logger.Warn().Err(err).Msg("transition outputs: resolving the agent user")
		return
	}

	visibility := model.VisibilityInternal
	if run.State == model.TransitionRunPosted {
		visibility = model.VisibilityPublic
	}
	info := &model.AuthInfo{UserID: bot.ID, Email: bot.Email, GlobalRole: bot.GlobalRole, Kind: bot.Kind}
	_, err = s.d.Poster.CreateComment(ctx, info, project.Key, item.ItemNumber, CreateCommentInput{
		ID:         *run.CommentID,
		Body:       *run.CommentBody,
		Visibility: visibility,
	})
	if errors.Is(err, model.ErrConflict) {
		// The ID is taken: an earlier pass inserted this comment and a person
		// deleted it before MarkDelivered landed, so GetByID no longer finds it.
		logger.Info().Msg("transition outputs: the comment already exists; counting it delivered")
		s.markDelivered(ctx, run)
		return
	}
	if errors.Is(err, model.ErrNotFound) || errors.Is(err, model.ErrForbidden) {
		key, _ := model.ErrorKey(err) // "" for an error with no key: its text stays out of the log
		s.giveUp(ctx, run, err.Error(), key)
		return
	}
	if err != nil {
		// The insert may have landed before the error; the next pass finds it.
		logger.Warn().Err(err).Msg("transition outputs: posting the comment")
		return
	}
	e := actionEntry("transition_output.posted", model.ServerLogTriggerSchedule)
	e.WorkItemID, e.SessionID = uuidRef(run.WorkItemID), uuidRef(run.LoomSessionRowID)
	e.Metadata = map[string]any{"run_id": run.ID.String()}
	recordActivity(ctx, s.d.Log, e)
	s.markDelivered(ctx, run)
}

func (s *TransitionOutputService) markDelivered(ctx context.Context, run *model.TransitionActionRun) {
	if err := s.d.Runs.MarkDelivered(ctx, run.ID, s.d.Now().UTC()); err != nil {
		log.Ctx(ctx).Error().Err(err).Str("run", run.ID.String()).Msg("transition outputs: marking a comment delivered")
	}
}

// giveUp stores reason, which may carry an error's text, as why the run's
// comment cannot be delivered. key is a name from a fixed set (or empty) for
// the server log, which never gets the reason.
func (s *TransitionOutputService) giveUp(ctx context.Context, run *model.TransitionActionRun, reason, key string) {
	if err := s.d.Runs.ClearUndeliverable(ctx, run.ID, reason, s.d.Now().UTC()); err != nil {
		log.Ctx(ctx).Error().Err(err).Str("run", run.ID.String()).Msg("transition outputs: giving up on a comment")
		return
	}
	e := actionEntry("transition_output.failed", model.ServerLogTriggerSchedule)
	e.WorkItemID, e.SessionID = uuidRef(run.WorkItemID), uuidRef(run.LoomSessionRowID)
	e.Outcome, e.ErrorKey = model.ServerLogOutcomeError, key
	recordActivity(ctx, s.d.Log, e)
	log.Ctx(ctx).Warn().Str("run", run.ID.String()).Str("reason", reason).Msg("transition outputs: the comment cannot be delivered")
}

// collect settles one pending run when loom has its reply, or the run can no
// longer get one. Otherwise it leaves the run for the next pass, and times it
// out once loom has shown the session idle for longer than the Timeout.
func (s *TransitionOutputService) collect(ctx context.Context, run *model.TransitionActionRun) {
	row, err := s.d.Sessions.GetForItem(ctx, run.LoomSessionRowID, run.WorkItemID)
	if errors.Is(err, model.ErrNotFound) {
		s.decide(ctx, run, model.TransitionRunFailed, reasonSessionEnded, nil, nil)
		return
	}
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Str("run", run.ID.String()).Msg("transition outputs: loading the agent session row")
		s.wait(ctx, run)
		return
	}
	if row.EndedAt != nil {
		s.decide(ctx, run, model.TransitionRunFailed, reasonSessionEnded, nil, nil)
		return
	}

	sentAt, prevSince := run.SentAt, run.SinceBefore
	switch run.Outcome {
	case DispatchCloseRequested:
		if row.ClosePromptSentAt == nil {
			if row.Closing() && row.CloseStep != nil && *row.CloseStep == model.LoomCloseStepWrappingUp {
				s.wait(ctx, run)
			} else {
				s.decide(ctx, run, model.TransitionRunFailed, reasonCloseDropped, nil, nil)
			}
			return
		}
		sentAt, prevSince = row.ClosePromptSentAt, row.ClosePromptSince
	case DispatchStarted:
		prevSince = nil
	}
	if sentAt == nil {
		s.decide(ctx, run, model.TransitionRunFailed, reasonNoSendTime, nil, nil)
		return
	}

	if row.LoomSessionID == nil {
		s.wait(ctx, run)
		return
	}
	loomID := *row.LoomSessionID
	_, st, err := s.d.Loom.Session(ctx, loomID)
	if errors.Is(err, loom.ErrNotFound) {
		s.decide(ctx, run, model.TransitionRunFailed, reasonLoomLostSession, nil, nil)
		return
	}
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Str("run", run.ID.String()).Msg("transition outputs: reading the loom session")
		s.wait(ctx, run)
		return
	}

	turns, found, err := s.readUntilSend(ctx, loomID, *sentAt)
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Str("run", run.ID.String()).Msg("transition outputs: reading the loom turns")
		s.wait(ctx, run)
		return
	}
	if !found {
		s.decide(ctx, run, model.TransitionRunFailed, reasonTranscriptGap, nil, nil)
		return
	}

	idx := replyTurnIndex(turns, *sentAt)
	if idx < 0 {
		s.waitOrPaused(ctx, run, st)
		return
	}
	turn := turns[idx]
	if idx == len(turns)-1 {
		at, _ := turnAt(turn) // replyTurnIndex already parsed it
		if !turnEnded(st, at, prevSince) {
			s.waitOrPaused(ctx, run, st)
			return
		}
	}

	turnID := turn.ID
	taken, err := s.d.Runs.ReplyTurnTaken(ctx, run.LoomSessionRowID, turnID, run.ID)
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Str("run", run.ID.String()).Msg("transition outputs: checking whether the reply turn is taken")
		s.wait(ctx, run)
		return
	}
	if taken {
		s.decide(ctx, run, model.TransitionRunEmpty, reasonMergedTurn, &turnID, nil)
		return
	}

	out := replyOutput(turn)
	switch {
	case out.MissingText:
		log.Ctx(ctx).Warn().Str("run", run.ID.String()).Msg("transition outputs: loom's turns carry no reply text")
		s.decide(ctx, run, model.TransitionRunFailed, reasonLoomWithoutText, &turnID, nil)
	case out.ErrorNote != "":
		s.decide(ctx, run, model.TransitionRunFailed, reasonErrorPrefix+out.ErrorNote, &turnID, nil)
	case out.Text == "":
		s.decide(ctx, run, model.TransitionRunEmpty, reasonEmptyReply, &turnID, nil)
	default:
		s.decide(ctx, run, model.TransitionRunPosted, "", &turnID, &out)
	}
}

// waitOrPaused fails a run whose session is at rest without having replied.
// Otherwise it times the run out once the session has sat idle for longer than
// the Timeout, counted from the later of the run's creation and loom's since.
// A session that is running, loading or prompting never times out: the agent
// is working, starting, or waiting on an answer.
func (s *TransitionOutputService) waitOrPaused(ctx context.Context, run *model.TransitionActionRun, st loom.SessionState) {
	if atRest(st.Status) {
		s.decide(ctx, run, model.TransitionRunFailed, reasonPaused, nil, nil)
		return
	}
	switch st.Status {
	case loomStatusRunning, loomStatusLoading, loomStatusPrompting:
		return
	}
	idleFrom := run.CreatedAt
	if since, err := time.Parse(time.RFC3339, st.Since); err == nil && since.After(idleFrom) {
		idleFrom = since
	}
	if s.d.Now().After(idleFrom.Add(s.d.Timeout)) {
		s.decide(ctx, run, model.TransitionRunTimedOut, reasonIdlePrefix+durationWords(s.d.Timeout), nil, nil)
	}
}

// wait leaves a run pending. Without loom's status there is no idle time to
// count, so a wait never times out: the run waits for the next pass.
func (s *TransitionOutputService) wait(_ context.Context, _ *model.TransitionActionRun) {}

// readUntilSend reads loom's turns, newest page first and then the pages
// before it, until a page reaches back past sentAt or loom has no earlier
// turns. It returns the turns oldest first. The bool is false when
// transitionOutputMaxPages pages did not reach that far.
func (s *TransitionOutputService) readUntilSend(ctx context.Context, loomID int64, sentAt time.Time) ([]loomTurn, bool, error) {
	var turns []loomTurn
	query := url.Values{}
	// Every older page asks for the first page's conversation. Loom does not
	// pin the page to it: when that conversation is no longer current, loom
	// answers with the newest page of the current one and sets reset, which
	// is an error here, as those turns are not older than the ones in hand.
	conversation := ""
	for n := 1; ; n++ {
		raw, err := s.d.Loom.Turns(ctx, loomID, query)
		if err != nil {
			return nil, false, fmt.Errorf("reading loom turns: %w", err)
		}
		page, err := parseTurnsPage(raw)
		if err != nil {
			return nil, false, err
		}
		if n == 1 {
			conversation = page.Conversation
		} else if page.Reset {
			return nil, false, errors.New("loom's conversation changed while its turns were being read")
		}
		turns = mergeOlderPage(page.Turns, turns)
		if reachesBefore(turns, sentAt) || page.Earlier == nil {
			return turns, true, nil
		}
		if n == transitionOutputMaxPages {
			return turns, false, nil
		}
		query = url.Values{"before": {strconv.FormatInt(*page.Earlier, 10)}}
		if conversation != "" {
			query.Set("conversation", conversation)
		}
	}
}

// decide settles a run. A reply is posted under a comment of its own, and a
// failure or timeout leaves a note; an empty reply leaves no comment.
func (s *TransitionOutputService) decide(ctx context.Context, run *model.TransitionActionRun, state, reason string, turnID *int64, out *replyText) {
	d := model.TransitionRunDecision{State: state, ReplyTurnID: turnID}
	if state != model.TransitionRunPosted {
		d.Error = &reason
	}
	if state != model.TransitionRunEmpty {
		from, to := s.statusNames(ctx, run)
		var body string
		if state == model.TransitionRunPosted {
			body = outputCommentBody(from, to, out.Text, out.Truncated)
		} else {
			body = failureNoteBody(from, to, run.ActionPosition, run.ActionType, reason)
		}
		id := uuid.Must(uuid.NewV7())
		d.CommentID, d.CommentBody = &id, &body
	}

	ok, err := s.d.Runs.Decide(ctx, run.ID, d, s.d.Now().UTC())
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Str("run", run.ID.String()).Str("state", state).Msg("transition outputs: settling a run")
		return
	}
	if !ok {
		log.Ctx(ctx).Debug().Str("run", run.ID.String()).Str("state", state).Msg("transition outputs: the run was already settled")
		return
	}
	log.Ctx(ctx).Info().Str("run", run.ID.String()).Str("state", state).Str("reason", reason).Msg("transition outputs: settled a run")
}

// statusNames returns the display names of the run's from and to statuses,
// falling back to the names stored on the run.
func (s *TransitionOutputService) statusNames(ctx context.Context, run *model.TransitionActionRun) (from, to string) {
	from, to = run.FromStatus, run.ToStatus
	if run.WorkflowID == nil || s.d.Statuses == nil {
		return from, to
	}
	statuses, err := s.d.Statuses.ListStatuses(ctx, *run.WorkflowID)
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Str("run", run.ID.String()).Msg("transition outputs: listing the workflow's statuses; using their names")
		return from, to
	}
	for _, st := range statuses {
		switch st.Name {
		case run.FromStatus:
			from = st.DisplayName
		case run.ToStatus:
			to = st.DisplayName
		}
	}
	return from, to
}
