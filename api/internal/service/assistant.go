package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/assistant"
	"github.com/aidan-bailey/weaver/internal/model"
)

const (
	assistantKeyName     = "AI assistant (automatic)"
	assistantKeyLifetime = 24 * time.Hour
	assistantMaxText     = 16 << 10 // bytes
	// assistantSweepGrace keeps the sweep off a conversation whose key was just
	// minted, before the runner lists its process.
	assistantSweepGrace = 2 * time.Minute
	assistantMaxRetry   = 30 * time.Second
	assistantPageLimit  = 200
)

// AssistantRunner is the assistant runner's API (*assistant.Client).
type AssistantRunner interface {
	Status(ctx context.Context) (assistant.Status, error)
	Live(ctx context.Context) (assistant.LiveList, error)
	SendTurn(ctx context.Context, user uuid.UUID, req assistant.TurnRequest) (assistant.TurnAccepted, error)
	Answer(ctx context.Context, user uuid.UUID, approvalID string, a assistant.ApprovalAnswer) error
	Stop(ctx context.Context, user uuid.UUID) error
	Events(ctx context.Context, user uuid.UUID, after int64, fn func(assistant.Event) error) error
}

// AssistantRepo persists conversations and transcripts (*repository.AssistantRepository).
type AssistantRepo interface {
	GetConversation(ctx context.Context, userID uuid.UUID) (*model.AssistantConversation, error)
	EnsureConversation(ctx context.Context, userID uuid.UUID) (*model.AssistantConversation, error)
	SetAPIKey(ctx context.Context, userID uuid.UUID, keyID *uuid.UUID) error
	// ClearAPIKey clears api_key_id only while it still holds keyID.
	ClearAPIKey(ctx context.Context, userID, keyID uuid.UUID) error
	SetSession(ctx context.Context, userID uuid.UUID, sessionID string) error
	SetProgress(ctx context.Context, userID uuid.UUID, epoch string, lastSeq int64) error
	ListWithKeys(ctx context.Context) ([]model.AssistantConversation, error)
	ResetConversation(ctx context.Context, userID uuid.UUID) error
	AppendMessage(ctx context.Context, m *model.AssistantMessage) error
	SetApprovalOutcome(ctx context.Context, userID uuid.UUID, approvalID, outcome string) error
	ListMessages(ctx context.Context, userID uuid.UUID, before *uuid.UUID, limit int) ([]model.AssistantMessage, error)
}

// AssistantSettings reads system settings.
type AssistantSettings interface {
	Get(ctx context.Context, key string) (*model.SystemSetting, error)
}

// AssistantSavedSearches loads a saved search by ID, with no visibility check.
type AssistantSavedSearches interface {
	GetByID(ctx context.Context, id uuid.UUID) (*model.SavedSearch, error)
}

// AssistantProjects resolves a project by key.
type AssistantProjects interface {
	GetByKey(ctx context.Context, key string) (*model.Project, error)
}

// AssistantUsers loads a user, for the system prompt.
type AssistantUsers interface {
	GetByID(ctx context.Context, id uuid.UUID) (*model.User, error)
}

// AssistantDeps groups AssistantService's dependencies. Leave Runner unset
// when the assistant is not configured: a nil *assistant.Client stored in the
// interface would not compare equal to nil.
type AssistantDeps struct {
	Repo          AssistantRepo
	Runner        AssistantRunner
	Settings      AssistantSettings
	KeyMinter     AgentKeyMinter
	KeyRevoker    AgentKeyRevoker
	SavedSearches AssistantSavedSearches
	Projects      AssistantProjects
	Users         AssistantUsers
	BaseURL       string
	Now           func() time.Time
}

// AssistantService runs the AI assistant panel: it sends turns to the runner,
// consumes each live conversation's events in the background, persists the
// transcript, and fans events out to browser streams.
type AssistantService struct {
	repo          AssistantRepo
	runner        AssistantRunner
	settings      AssistantSettings
	keys          AgentKeyMinter
	revoker       AgentKeyRevoker
	savedSearches AssistantSavedSearches
	projects      AssistantProjects
	users         AssistantUsers
	baseURL       string
	now           func() time.Time
	retryBase     time.Duration

	hub *assistantHub

	bg     context.Context
	stopBg context.CancelFunc

	mu     sync.Mutex
	states map[uuid.UUID]*assistantState
	locks  map[uuid.UUID]*sync.Mutex
	// views makes an event's stored message and its in-memory state appear
	// together to Conversation, so a reader's LastSeq never runs ahead of
	// (or behind) the messages it was given.
	views map[uuid.UUID]*sync.RWMutex
}

// assistantState is the in-memory view of one user's live conversation.
type assistantState struct {
	turnInFlight bool
	turnGen      int // bumped by each Send, so cleanup can tell a newer turn apart
	partial      strings.Builder
	pending      []assistant.Event
	toolSummary  map[string]string
	lastSeq      int64
	epoch        string
	consumer     context.CancelFunc
	gen          int  // the running consumer's generation
	restart      bool // a Send wants the ending consumer to keep reading
}

// NewAssistantService creates an AssistantService.
func NewAssistantService(d AssistantDeps) *AssistantService {
	now := d.Now
	if now == nil {
		now = time.Now
	}
	bg, stop := context.WithCancel(context.Background())
	return &AssistantService{
		repo: d.Repo, runner: d.Runner, settings: d.Settings, keys: d.KeyMinter, revoker: d.KeyRevoker,
		savedSearches: d.SavedSearches, projects: d.Projects, users: d.Users,
		baseURL: strings.TrimRight(d.BaseURL, "/"), now: now, retryBase: time.Second,
		hub: newAssistantHub(), bg: bg, stopBg: stop, states: map[uuid.UUID]*assistantState{},
		locks: map[uuid.UUID]*sync.Mutex{}, views: map[uuid.UUID]*sync.RWMutex{},
	}
}

// close stops every background consumer (tests and shutdown).
func (s *AssistantService) close() { s.stopBg() }

// Close stops every background consumer; the runner's processes keep running
// and the next API start resumes them.
func (s *AssistantService) Close() { s.close() }

// Configured reports whether ASSISTANT_URL is set.
func (s *AssistantService) Configured() bool { return s.runner != nil }

// Available reports whether the assistant is configured and switched on.
func (s *AssistantService) Available(ctx context.Context) bool {
	return s.Configured() && s.enabled(ctx)
}

func (s *AssistantService) enabled(ctx context.Context) bool {
	if s.settings == nil {
		return false
	}
	st, err := s.settings.Get(ctx, model.SettingAssistantEnabled)
	if err != nil {
		return false
	}
	var on bool
	return json.Unmarshal(st.Value, &on) == nil && on
}

var (
	errAssistantUnavailable = model.NewKeyedError(model.ErrConflict, "assistant_unavailable",
		"the AI assistant is not available", nil)
	errAssistantTurnInFlight = model.NewKeyedError(model.ErrConflict, "assistant_turn_in_flight",
		"the assistant is still answering the previous message", nil)
	errAssistantApprovalGone = model.NewKeyedError(model.ErrConflict, "assistant_approval_gone",
		"that approval is no longer waiting for an answer", nil)
	errAssistantUnreachable = model.NewKeyedError(model.ErrUnavailable, "assistant_runner_unreachable",
		"the assistant runner is unreachable", nil)
)

// gate checks the caller is a system admin and the assistant is available.
func (s *AssistantService) gate(ctx context.Context, info *model.AuthInfo) error {
	if err := requireAdmin(info); err != nil {
		return err
	}
	if !s.Available(ctx) {
		return errAssistantUnavailable
	}
	return nil
}

// runnerError maps a runner client error to the service's keyed errors.
func runnerError(op string, err error) error {
	switch {
	case errors.Is(err, assistant.ErrTurnInFlight):
		return errAssistantTurnInFlight
	case errors.Is(err, assistant.ErrApprovalGone), errors.Is(err, assistant.ErrNoConversation):
		return errAssistantApprovalGone
	case errors.Is(err, assistant.ErrRunnerUnreachable), errors.Is(err, assistant.ErrRunnerUnauthorized):
		log.Warn().Err(err).Str("op", op).Msg("assistant runner unreachable")
		return errAssistantUnreachable
	}
	return fmt.Errorf("%s: %w", op, err)
}

// AssistantStatusView is what the Integrations card and the panel show.
type AssistantStatusView struct {
	Configured bool   `json:"configured"`
	Enabled    bool   `json:"enabled"`
	Reachable  bool   `json:"reachable"`
	SignedIn   bool   `json:"signed_in"`
	Version    string `json:"version,omitempty"`
	Error      string `json:"error,omitempty"`
	// Model and Effort are what the runner starts Claude Code with
	// (ASSISTANT_MODEL, ASSISTANT_EFFORT on the assistant container).
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
	// WebURL is Weaver's configured BASE_URL, which the assistant's links use;
	// the panel opens links on it in the app, on whatever origin it runs.
	WebURL string `json:"web_url,omitempty"`
}

// Status reports the assistant's state. Unlike the other methods it answers
// while the assistant is switched off, so an admin can see what is missing.
func (s *AssistantService) Status(ctx context.Context, info *model.AuthInfo) (AssistantStatusView, error) {
	if err := requireAdmin(info); err != nil {
		return AssistantStatusView{}, err
	}
	v := AssistantStatusView{Configured: s.Configured(), Enabled: s.enabled(ctx), WebURL: s.baseURL}
	if !v.Configured {
		return v, nil
	}
	st, err := s.runner.Status(ctx)
	if err != nil {
		v.Error = err.Error()
		return v, nil
	}
	v.Reachable, v.SignedIn, v.Version, v.Error = true, st.SignedIn, st.Version, st.Error
	v.Model, v.Effort = st.Model, st.Effort
	return v, nil
}

// AssistantConversationView is the stored transcript plus the live turn's state.
type AssistantConversationView struct {
	Messages         []model.AssistantMessage `json:"messages"`
	NextCursor       *uuid.UUID               `json:"next_cursor,omitempty"`
	TurnInFlight     bool                     `json:"turn_in_flight"`
	PartialText      string                   `json:"partial_text"`
	PendingApprovals []assistant.Event        `json:"pending_approvals"`
	LastSeq          int64                    `json:"last_seq"`
}

// Conversation returns up to limit messages before the cursor (oldest first)
// and the in-flight turn's state; open the stream after LastSeq.
func (s *AssistantService) Conversation(ctx context.Context, info *model.AuthInfo, before *uuid.UUID, limit int) (*AssistantConversationView, error) {
	if err := s.gate(ctx, info); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > assistantPageLimit {
		limit = 50
	}
	view := s.viewLock(info.UserID)
	view.RLock()
	defer view.RUnlock()
	msgs, err := s.repo.ListMessages(ctx, info.UserID, before, limit)
	if err != nil {
		return nil, fmt.Errorf("listing assistant messages: %w", err)
	}
	v := &AssistantConversationView{Messages: msgs, PendingApprovals: []assistant.Event{}}
	if len(msgs) == limit {
		id := msgs[0].ID
		v.NextCursor = &id
	}
	s.mu.Lock()
	st := s.states[info.UserID]
	if st != nil {
		v.TurnInFlight = st.turnInFlight
		v.PartialText = st.partial.String()
		v.PendingApprovals = append(v.PendingApprovals, st.pending...)
		v.LastSeq = st.lastSeq
	}
	s.mu.Unlock()
	if st == nil {
		c, err := s.repo.GetConversation(ctx, info.UserID)
		switch {
		case err == nil:
			v.LastSeq = c.LastSeq
		case !errors.Is(err, model.ErrNotFound):
			return nil, fmt.Errorf("loading assistant conversation: %w", err)
		}
	}
	return v, nil
}

// userLock serialises Send, NewChat and process cleanup for one user.
func (s *AssistantService) userLock(u uuid.UUID) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.locks[u]
	if l == nil {
		l = &sync.Mutex{}
		s.locks[u] = l
	}
	return l
}

func (s *AssistantService) viewLock(u uuid.UUID) *sync.RWMutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.views[u]
	if l == nil {
		l = &sync.RWMutex{}
		s.views[u] = l
	}
	return l
}

func (s *AssistantService) state(u uuid.UUID) *assistantState {
	st := s.states[u]
	if st == nil {
		st = &assistantState{toolSummary: map[string]string{}}
		s.states[u] = st
	}
	return st
}

// Send sends one user turn. It mints the chat's Weaver key when no live
// process holds one, and stores the user's text without the preamble.
func (s *AssistantService) Send(ctx context.Context, info *model.AuthInfo, text string, pc *model.AssistantPageContext) (*model.AssistantMessage, error) {
	if err := s.gate(ctx, info); err != nil {
		return nil, err
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, model.NewKeyedError(model.ErrValidation, "assistant_text_empty", "the message is empty", nil)
	}
	if len(text) > assistantMaxText {
		return nil, model.NewKeyedError(model.ErrValidation, "assistant_text_too_long",
			"the message is longer than 16 KiB", map[string]string{"max": "16384"})
	}
	user := info.UserID
	lock := s.userLock(user)
	lock.Lock()
	defer lock.Unlock()

	s.mu.Lock()
	st := s.state(user)
	if st.turnInFlight {
		s.mu.Unlock()
		return nil, errAssistantTurnInFlight
	}
	st.turnInFlight = true // claimed before SendTurn, so a fast turn_done cannot be lost
	st.turnGen++
	s.mu.Unlock()
	sent := false
	defer func() {
		if !sent {
			s.mu.Lock()
			st.turnInFlight = false
			s.mu.Unlock()
		}
	}()

	conv, err := s.repo.EnsureConversation(ctx, user)
	if err != nil {
		return nil, fmt.Errorf("ensuring assistant conversation: %w", err)
	}
	needKey := conv.APIKeyID == nil
	if !needKey {
		live, err := s.runner.Live(ctx)
		if err != nil {
			return nil, runnerError("listing live conversations", err)
		}
		if !isLive(live, user) {
			s.revoke(ctx, user, conv.APIKeyID)
			needKey = true
		}
	}

	req := assistant.TurnRequest{Namespace: "", ResumeSessionID: deref(conv.ClaudeSessionID)}
	if pc != nil && validatePageContext(pc) != nil {
		req.Namespace = pc.Namespace
	}
	req.Text = text
	if pre := s.preambleFor(ctx, info, pc); pre != "" {
		req.Text = pre + "\n\n" + text
	}
	if req.SystemPrompt, err = s.systemPrompt(ctx, info); err != nil {
		return nil, err
	}

	var minted *uuid.UUID
	mint := func() error {
		key, secret, err := s.mintKey(ctx, user)
		if err != nil {
			return err
		}
		minted, req.WeaverAPIKey = &key, secret
		return nil
	}
	if needKey {
		if err := mint(); err != nil {
			return nil, err
		}
	}
	acc, err := s.runner.SendTurn(ctx, user, req)
	if errors.Is(err, assistant.ErrKeyRequired) && minted == nil {
		s.revoke(ctx, user, conv.APIKeyID)
		if err := mint(); err != nil {
			return nil, err
		}
		acc, err = s.runner.SendTurn(ctx, user, req)
	}
	if err != nil {
		if minted != nil {
			s.revoke(ctx, user, minted)
		}
		return nil, runnerError("sending assistant turn", err)
	}
	sent = true

	// A new epoch (or a new chat, which clears the stored one) starts reading
	// where this turn starts, so a runner's buffered events from before it
	// never reach the transcript.
	s.mu.Lock()
	st.partial.Reset()
	st.pending = nil
	newEpoch := conv.RunnerEpoch == nil || *conv.RunnerEpoch != acc.Epoch
	if newEpoch || (st.consumer == nil && st.lastSeq < acc.After) {
		st.lastSeq = acc.After
	}
	st.epoch = acc.Epoch
	s.mu.Unlock()
	if newEpoch {
		s.hub.reset(user) // sequence numbers restart with the epoch
		if err := s.repo.SetProgress(ctx, user, acc.Epoch, acc.After); err != nil {
			log.Ctx(ctx).Error().Err(err).Msg("recording assistant progress")
		}
	}
	s.startConsumer(user, newEpoch, minted != nil)

	m := &model.AssistantMessage{UserID: user, Role: model.AssistantRoleUser, Content: mustJSON(map[string]any{"text": text})}
	if err := s.repo.AppendMessage(ctx, m); err != nil {
		return nil, fmt.Errorf("storing assistant message: %w", err)
	}
	return m, nil
}

func (s *AssistantService) systemPrompt(ctx context.Context, info *model.AuthInfo) (string, error) {
	d := assistantPromptData{UserEmail: info.Email, BaseURL: s.baseURL}
	if s.users != nil {
		if u, err := s.users.GetByID(ctx, info.UserID); err == nil {
			d.UserName, d.UserEmail = u.DisplayName, u.Email
		}
	}
	if d.UserName == "" {
		d.UserName = d.UserEmail
	}
	return renderAssistantPrompt(d)
}

// mintKey creates the chat's key and records it at once, so the sweep can
// always find it.
func (s *AssistantService) mintKey(ctx context.Context, user uuid.UUID) (uuid.UUID, string, error) {
	exp := s.now().UTC().Add(assistantKeyLifetime)
	key, secret, err := s.keys.CreateAPIKey(ctx, user, assistantKeyName, []string{"read", "write"}, &exp)
	if err != nil {
		return uuid.Nil, "", fmt.Errorf("minting assistant key: %w", err)
	}
	if err := s.repo.SetAPIKey(ctx, user, &key.ID); err != nil {
		_ = s.revoker.DeleteByID(ctx, key.ID)
		return uuid.Nil, "", fmt.Errorf("recording assistant key: %w", err)
	}
	return key.ID, secret, nil
}

// revoke deletes keyID (if any) and clears the conversation's api_key_id if
// it still names keyID: a caller acting on an older read (the worker's sweep
// runs in another process) must not forget a newer key a Send recorded.
func (s *AssistantService) revoke(ctx context.Context, user uuid.UUID, keyID *uuid.UUID) {
	if keyID == nil {
		return
	}
	if err := s.revoker.DeleteByID(ctx, *keyID); err != nil && !errors.Is(err, model.ErrNotFound) {
		log.Ctx(ctx).Error().Err(err).Str("key_id", keyID.String()).Msg("revoking assistant key")
	}
	if err := s.repo.ClearAPIKey(ctx, user, *keyID); err != nil {
		log.Ctx(ctx).Error().Err(err).Msg("clearing assistant key")
	}
}

// revokeStored revokes whatever key the conversation row holds.
func (s *AssistantService) revokeStored(ctx context.Context, user uuid.UUID) {
	c, err := s.repo.GetConversation(ctx, user)
	if err != nil {
		return
	}
	s.revoke(ctx, user, c.APIKeyID)
}

// Answer forwards an approval answer to the runner.
func (s *AssistantService) Answer(ctx context.Context, info *model.AuthInfo, approvalID string, a assistant.ApprovalAnswer) error {
	if err := s.gate(ctx, info); err != nil {
		return err
	}
	if err := s.runner.Answer(ctx, info.UserID, approvalID, a); err != nil {
		return runnerError("answering assistant approval", err)
	}
	return nil
}

// NewChat stops the process, revokes its key and clears the transcript.
func (s *AssistantService) NewChat(ctx context.Context, info *model.AuthInfo) error {
	if err := s.gate(ctx, info); err != nil {
		return err
	}
	user := info.UserID
	lock := s.userLock(user)
	lock.Lock()
	defer lock.Unlock()
	s.dropState(user)
	if err := s.runner.Stop(ctx, user); err != nil && !errors.Is(err, assistant.ErrNoConversation) {
		return runnerError("stopping assistant", err)
	}
	s.revokeStored(ctx, user)
	if err := s.repo.ResetConversation(ctx, user); err != nil {
		return fmt.Errorf("resetting assistant conversation: %w", err)
	}
	s.hub.reset(user)
	return nil
}

// dropState stops the user's consumer and forgets their live state.
func (s *AssistantService) dropState(user uuid.UUID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st := s.states[user]; st != nil && st.consumer != nil {
		st.consumer()
	}
	delete(s.states, user)
}

// Subscribe streams the caller's events after `after`: the hub's backlog, then live.
func (s *AssistantService) Subscribe(info *model.AuthInfo, after int64) ([]assistant.Event, <-chan assistant.Event, func(), error) {
	if err := s.gate(s.bg, info); err != nil {
		return nil, nil, nil, err
	}
	backlog, live, cancel := s.hub.subscribe(info.UserID, after)
	return backlog, live, cancel, nil
}

// ResumeConsumers restarts a consumer for each process the runner still has
// from this conversation's epoch, and revokes every other stored key. Call it
// at API startup.
func (s *AssistantService) ResumeConsumers(ctx context.Context) error {
	if !s.Configured() {
		return nil
	}
	live, err := s.runner.Live(ctx)
	if err != nil {
		return fmt.Errorf("listing live assistant conversations: %w", err)
	}
	resumed := map[uuid.UUID]bool{}
	for _, lc := range live.Conversations {
		c, err := s.repo.GetConversation(ctx, lc.UserID)
		if err != nil || c.RunnerEpoch == nil || *c.RunnerEpoch != live.Epoch {
			continue
		}
		resumed[lc.UserID] = true
		s.mu.Lock()
		st := s.state(lc.UserID)
		st.turnInFlight, st.lastSeq, st.epoch = lc.TurnInFlight, c.LastSeq, live.Epoch
		s.mu.Unlock()
		s.startConsumer(lc.UserID, false, false)
	}
	rows, err := s.repo.ListWithKeys(ctx)
	if err != nil {
		return fmt.Errorf("listing assistant keys: %w", err)
	}
	for _, c := range rows {
		if resumed[c.UserID] {
			continue
		}
		if isLive(live, c.UserID) {
			_ = s.runner.Stop(ctx, c.UserID) // a process this API cannot follow
		}
		s.revoke(ctx, c.UserID, c.APIKeyID)
	}
	return nil
}

// StopAll stops every process that holds a key and revokes the keys, for the
// setting being switched off.
func (s *AssistantService) StopAll(ctx context.Context) error {
	rows, err := s.repo.ListWithKeys(ctx)
	if err != nil {
		return fmt.Errorf("listing assistant keys: %w", err)
	}
	var errs []error
	for _, c := range rows {
		if s.runner != nil {
			if err := s.runner.Stop(ctx, c.UserID); err != nil &&
				!errors.Is(err, assistant.ErrRunnerUnreachable) && !errors.Is(err, assistant.ErrNoConversation) {
				errs = append(errs, fmt.Errorf("stopping assistant for %s: %w", c.UserID, err))
			}
		}
		s.dropState(c.UserID)
		s.revoke(ctx, c.UserID, c.APIKeyID)
	}
	return errors.Join(errs...)
}

// Sweep revokes keys whose process is gone (the worker runs it every 60 s).
// It skips a conversation touched in the last 2 minutes, whose process may not
// be listed yet, and revokes nothing when the runner cannot be asked.
func (s *AssistantService) Sweep(ctx context.Context) error {
	if !s.Available(ctx) {
		return s.StopAll(ctx)
	}
	live, err := s.runner.Live(ctx)
	if err != nil {
		return fmt.Errorf("listing live assistant conversations: %w", err)
	}
	rows, err := s.repo.ListWithKeys(ctx)
	if err != nil {
		return fmt.Errorf("listing assistant keys: %w", err)
	}
	cutoff := s.now().Add(-assistantSweepGrace)
	for _, c := range rows {
		if isLive(live, c.UserID) || c.UpdatedAt.After(cutoff) {
			continue
		}
		s.revoke(ctx, c.UserID, c.APIKeyID)
	}
	return nil
}

func isLive(l assistant.LiveList, user uuid.UUID) bool {
	for _, c := range l.Conversations {
		if c.UserID == user {
			return true
		}
	}
	return false
}

// startConsumer starts the user's background consumer from the state's epoch
// and lastSeq. With one running it keeps it, asking it to read past a
// process exit when newProcess (this Send started a process whose events
// follow the old one's), or, with replace (a new epoch, whose old stream is
// dead), cancels it and starts afresh. A turn on the same live process sets
// no restart, so that process's exit still revokes its key.
func (s *AssistantService) startConsumer(user uuid.UUID, replace, newProcess bool) {
	s.mu.Lock()
	st := s.state(user)
	if st.consumer != nil && !replace {
		if newProcess {
			st.restart = true
		}
		s.mu.Unlock()
		return
	}
	if st.consumer != nil {
		st.consumer()
	}
	ctx, cancel := context.WithCancel(s.bg)
	st.gen++
	gen := st.gen
	st.consumer, st.restart = cancel, false
	epoch, from := st.epoch, st.lastSeq
	s.mu.Unlock()
	go func() {
		defer cancel()
		s.consume(ctx, user, gen, epoch, from)
	}()
}

var errProcessExited = errors.New("assistant process exited")

// consume follows the user's runner events until the process exits, the
// runner loses it, or ctx ends.
func (s *AssistantService) consume(ctx context.Context, user uuid.UUID, gen int, epoch string, from int64) {
	last := from
	backoff := s.retryBase
	for {
		err := s.runner.Events(ctx, user, last, func(ev assistant.Event) error {
			if ev.Seq <= last || ctx.Err() != nil {
				return nil // replayed after a reconnect, or this consumer is done
			}
			last = ev.Seq
			backoff = s.retryBase
			s.handle(ctx, user, gen, epoch, ev)
			if ev.Type == assistant.EventProcessExited {
				return errProcessExited
			}
			return nil
		})
		if ctx.Err() != nil {
			return
		}
		crashed := false
		if !errors.Is(err, errProcessExited) {
			live, lerr := s.runner.Live(ctx)
			if lerr != nil || (live.Epoch == epoch && isLive(live, user)) {
				// Still live, or the runner cannot say yet: reconnect after a pause.
				select {
				case <-ctx.Done():
					return
				case <-time.After(backoff):
				}
				backoff = min(backoff*2, assistantMaxRetry)
				continue
			}
			crashed = true
		}

		s.mu.Lock()
		st := s.states[user]
		if st == nil || st.gen != gen {
			s.mu.Unlock()
			return // dropped by a new chat or replaced
		}
		if st.restart { // a Send arrived as the process ended: its events follow
			st.restart = false
			s.mu.Unlock()
			continue
		}
		st.consumer = nil
		inFlight, turnGen := st.turnInFlight, st.turnGen
		s.mu.Unlock()
		s.processGone(ctx, user, crashed, last, inFlight, turnGen)
		return
	}
}

// handle applies one runner event: transcript first, then in-memory state,
// then the hub, all under the user's view lock.
func (s *AssistantService) handle(ctx context.Context, user uuid.UUID, gen int, epoch string, ev assistant.Event) {
	view := s.viewLock(user)
	view.Lock()
	defer view.Unlock()

	s.mu.Lock()
	st := s.states[user]
	if st == nil || st.gen != gen {
		s.mu.Unlock()
		return
	}
	var msg *model.AssistantMessage
	persist := true
	switch ev.Type {
	case assistant.EventTextDone:
		msg = &model.AssistantMessage{Role: model.AssistantRoleAssistant, Content: mustJSON(map[string]any{"text": ev.Text})}
	case assistant.EventToolStarted:
		st.toolSummary[ev.ToolUseID] = ev.Summary
		persist = false
	case assistant.EventToolFinished:
		summary := st.toolSummary[ev.ToolUseID]
		delete(st.toolSummary, ev.ToolUseID)
		msg = &model.AssistantMessage{Role: model.AssistantRoleTool,
			Content: mustJSON(map[string]any{"tool": ev.Tool, "summary": summary, "is_error": ev.IsError})}
	case assistant.EventApprovalRequested:
		msg = &model.AssistantMessage{Role: model.AssistantRoleApproval, Content: mustJSON(map[string]any{
			"approval_id": ev.ApprovalID, "tool": ev.Tool, "summary": ev.Summary, "outcome": ""})}
	case assistant.EventError:
		msg = &model.AssistantMessage{Role: model.AssistantRoleError, Content: mustJSON(map[string]any{"code": ev.Code})}
	case assistant.EventSession, assistant.EventApprovalResolved, assistant.EventTurnDone, assistant.EventProcessExited:
	default:
		persist = false
	}
	s.mu.Unlock()

	switch {
	case msg != nil:
		msg.UserID = user
		if err := s.repo.AppendMessage(ctx, msg); err != nil {
			log.Ctx(ctx).Error().Err(err).Str("event", string(ev.Type)).Msg("storing assistant message")
		}
	case ev.Type == assistant.EventSession && ev.SessionID != "":
		if err := s.repo.SetSession(ctx, user, ev.SessionID); err != nil {
			log.Ctx(ctx).Error().Err(err).Msg("storing assistant session")
		}
	case ev.Type == assistant.EventApprovalResolved:
		if err := s.repo.SetApprovalOutcome(ctx, user, ev.ApprovalID, ev.Outcome); err != nil {
			log.Ctx(ctx).Error().Err(err).Msg("storing approval outcome")
		}
	}

	s.mu.Lock()
	st.lastSeq = ev.Seq
	switch ev.Type {
	case assistant.EventTextDelta:
		st.partial.WriteString(ev.Text)
	case assistant.EventTextDone:
		st.partial.Reset()
	case assistant.EventApprovalRequested:
		st.pending = append(st.pending, ev)
	case assistant.EventApprovalResolved:
		st.pending = removeApproval(st.pending, ev.ApprovalID)
	case assistant.EventTurnDone:
		st.turnInFlight = false
		st.partial.Reset()
		st.pending = nil
	}
	s.mu.Unlock()
	s.hub.publish(user, ev)

	if persist {
		if err := s.repo.SetProgress(ctx, user, epoch, ev.Seq); err != nil {
			log.Ctx(ctx).Error().Err(err).Msg("recording assistant progress")
		}
	}
}

// processGone cleans up after a process ends. When the runner lost it
// (crashed) with this process's turn still in flight, it closes the turn with
// a claude_crashed error. It revokes the stored key unless the user is live
// again, which only a later Send can cause and whose key it then is.
func (s *AssistantService) processGone(ctx context.Context, user uuid.UUID, crashed bool, last int64, inFlight bool, turnGen int) {
	lock := s.userLock(user)
	lock.Lock()
	defer lock.Unlock()
	view := s.viewLock(user)
	view.Lock()

	s.mu.Lock()
	st := s.states[user]
	crash := crashed && inFlight && st != nil && st.turnGen == turnGen && st.turnInFlight
	if crash {
		st.turnInFlight = false
		st.partial.Reset()
		st.pending = nil
	}
	s.mu.Unlock()
	if crash {
		code := assistant.ErrCodeClaudeCrashed
		m := &model.AssistantMessage{UserID: user, Role: model.AssistantRoleError, Content: mustJSON(map[string]any{"code": code})}
		if err := s.repo.AppendMessage(ctx, m); err != nil {
			log.Ctx(ctx).Error().Err(err).Msg("storing assistant crash")
		}
		at := s.now().UTC()
		s.hub.publish(user, assistant.Event{Seq: last + 1, Type: assistant.EventError, At: at, Code: code})
		s.hub.publish(user, assistant.Event{Seq: last + 2, Type: assistant.EventTurnDone, At: at})
	}
	view.Unlock()
	if live, err := s.runner.Live(ctx); err == nil && isLive(live, user) {
		return
	}
	s.revokeStored(ctx, user)
}

func removeApproval(evs []assistant.Event, id string) []assistant.Event {
	out := evs[:0]
	for _, e := range evs {
		if e.ApprovalID != id {
			out = append(out, e)
		}
	}
	return out
}

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("encoding %T: %v", v, err)) // maps of strings and bools always encode
	}
	return b
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
