package runner

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/assistant"
)

var (
	// ErrTurnInFlight is a turn sent before the previous one finished.
	ErrTurnInFlight = errors.New("a turn is already in flight")
	// ErrKeyRequired is a turn that would start a process without a Weaver key.
	ErrKeyRequired = errors.New("a weaver key is required to start the conversation")
	// ErrNoConversation is a conversation with no process and no buffered events.
	ErrNoConversation = errors.New("no such conversation")
	// ErrApprovalGone is an answer to an approval that is not pending.
	ErrApprovalGone = errors.New("the approval is no longer pending")
)

const subscriberBuffer = 64

// Config configures a Manager.
type Config struct {
	ClaudePath, WeaverMCPPath, WeaverURL, SelfPath string
	// Model and Effort go to a claude process as --model and --effort unless
	// the turn that starts it names its own.
	Model, Effort string
	// APIKey is the Anthropic API key (ASSISTANT_ANTHROPIC_API_KEY), empty when
	// none. A process started in key mode gets it as ANTHROPIC_API_KEY.
	APIKey string
	// Context7Key is the optional Context7 key (ASSISTANT_CONTEXT7_API_KEY). A
	// process started with Context7 on gets it in its mcp.json, never its env.
	Context7Key string
	// WorkRoot holds one directory per conversation, the claude process's cwd; it is
	// stable so a process resumed later finds its session.
	WorkRoot        string
	ApprovalSocket  string
	IdleTimeout     time.Duration
	ApprovalTimeout time.Duration
	// BufferTurns is how many turns of events Subscribe can replay.
	BufferTurns int
	Now         func() time.Time
}

type approvalResult struct {
	allow   bool
	message string
}

type pendingApproval struct {
	result chan approvalResult // buffered 1
}

type process struct {
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	cfgPath string
	done    chan struct{}
	// auth is the credential the process started on (normAuth of the turn's).
	auth string
	// context7 is whether the process started with Context7's server.
	context7 bool
	// toolSet is the Weaver tool set the process started with (normToolSet of
	// the turn's); its approvals follow it.
	toolSet assistant.ToolSet
}

// normToolSet is a turn's tool set name, the assistant set when it names none.
func normToolSet(name string) string {
	if name == "" {
		return assistant.ToolSetAssistant
	}
	return name
}

// normAuth is a turn's credential, the subscription when it names none.
func normAuth(auth string) string {
	if auth == "" {
		return assistant.AuthSubscription
	}
	return auth
}

type conversation struct {
	conv       uuid.UUID
	proc       *process
	seq        int64
	events     []assistant.Event
	turnStarts []int64 // seq of the first event of each buffered turn
	subs       map[int]chan assistant.Event
	nextSub    int
	inFlight   bool
	approveAll bool
	pending    map[string]*pendingApproval
	idle       *time.Timer
}

// Manager owns one claude process per conversation.
type Manager struct {
	cfg   Config
	epoch string
	mu    sync.Mutex
	convs map[uuid.UUID]*conversation
}

// NewManager returns a Manager with a fresh epoch.
func NewManager(cfg Config) *Manager {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.BufferTurns <= 0 {
		cfg.BufferTurns = 2
	}
	return &Manager{cfg: cfg, epoch: uuid.NewString(), convs: map[uuid.UUID]*conversation{}}
}

// Epoch identifies this manager's lifetime; sequence numbers restart with it.
func (m *Manager) Epoch() string { return m.epoch }

func (m *Manager) conv(conv uuid.UUID) *conversation {
	c := m.convs[conv]
	if c == nil {
		c = &conversation{conv: conv, subs: map[int]chan assistant.Event{}, pending: map[string]*pendingApproval{}}
		m.convs[conv] = c
	}
	return c
}

// emit stamps ev and delivers it to the buffer and subscribers. Caller holds m.mu.
func (m *Manager) emit(c *conversation, ev assistant.Event) {
	c.seq++
	ev.Seq = c.seq
	ev.At = m.cfg.Now().UTC()
	c.events = append(c.events, ev)
	for id, ch := range c.subs {
		select {
		case ch <- ev:
		default: // a subscriber that cannot keep up is dropped
			close(ch)
			delete(c.subs, id)
		}
	}
}

// startTurn records a turn boundary and trims the buffer. Caller holds m.mu.
func (m *Manager) startTurn(c *conversation) {
	c.turnStarts = append(c.turnStarts, c.seq+1)
	if len(c.turnStarts) > m.cfg.BufferTurns {
		c.turnStarts = c.turnStarts[len(c.turnStarts)-m.cfg.BufferTurns:]
		keepFrom := c.turnStarts[0]
		i := 0
		for i < len(c.events) && c.events[i].Seq < keepFrom {
			i++
		}
		c.events = append([]assistant.Event(nil), c.events[i:]...)
	}
}

// Send delivers one user turn, starting the conversation's process when none
// runs, or when the running one is on the other credential, Context7 value or
// tool set. A tool set the runner does not know is assistant.ErrUnknownToolSet.
func (m *Manager) Send(ctx context.Context, conv uuid.UUID, req assistant.TurnRequest) (int64, error) {
	set, ok := assistant.ToolSetByName(normToolSet(req.ToolSet))
	if !ok {
		return 0, assistant.ErrUnknownToolSet
	}
	if err := m.retireStale(ctx, conv, req, set); err != nil {
		return 0, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.conv(conv)
	if c.inFlight {
		return 0, ErrTurnInFlight
	}
	if c.proc == nil {
		if req.WeaverAPIKey == "" {
			return 0, ErrKeyRequired
		}
		p, err := m.start(ctx, c, req, set)
		if err != nil {
			return 0, err
		}
		c.proc = p
	}
	if c.idle != nil {
		c.idle.Stop()
		c.idle = nil
	}
	c.inFlight = true
	after := c.seq
	m.startTurn(c)
	if _, err := c.proc.stdin.Write(UserLine("", req.Text)); err != nil {
		c.inFlight = false
		_ = c.proc.cmd.Process.Kill()
		return 0, fmt.Errorf("writing the turn to claude: %w", err)
	}
	return after, nil
}

// retireStale stops conv's idle process when the turn asks for the other
// credential, the other Context7 value or the other tool set, so the turn
// starts a new process on what it names, resuming the session: a process never
// serves a turn on a credential, with a Context7 server or with a tool set it
// wasn't asked for, whatever became of the API's stop on a settings change.
// Without a Weaver key to start one with it is ErrKeyRequired, which the API
// answers by minting a key and sending again; a switch to key mode with no key
// leaves the process running and refuses the turn.
func (m *Manager) retireStale(ctx context.Context, conv uuid.UUID, req assistant.TurnRequest, set assistant.ToolSet) error {
	want := normAuth(req.Auth)
	m.mu.Lock()
	c := m.convs[conv]
	if c == nil || c.proc == nil || c.inFlight || (c.proc.auth == want && c.proc.context7 == req.Context7 && c.proc.toolSet.Name == set.Name) {
		m.mu.Unlock()
		return nil
	}
	authChanged := c.proc.auth != want
	m.mu.Unlock()
	if authChanged && want == assistant.AuthAPIKey && m.cfg.APIKey == "" {
		return ErrAPIKeyMissing
	}
	if req.WeaverAPIKey == "" {
		return ErrKeyRequired
	}
	return m.Stop(ctx, conv)
}

// start launches claude for c. Caller holds m.mu.
func (m *Manager) start(_ context.Context, c *conversation, req assistant.TurnRequest, set assistant.ToolSet) (*process, error) {
	env, err := ProcessEnv(os.Environ(), req.Auth, m.cfg.APIKey)
	if err != nil {
		return nil, fmt.Errorf("building claude's environment: %w", err)
	}
	dir := filepath.Join(m.cfg.WorkRoot, c.conv.String())
	private := filepath.Join(dir, ".assistant")
	weaverDir := filepath.Join(private, "weaver")
	if err := os.MkdirAll(weaverDir, 0o700); err != nil {
		return nil, fmt.Errorf("creating the conversation directory: %w", err)
	}
	cfgPath := filepath.Join(private, "mcp.json")
	cfg, err := MCPConfigJSON(MCPConfigSpec{
		WeaverMCPPath: m.cfg.WeaverMCPPath, WeaverURL: m.cfg.WeaverURL, WeaverAPIKey: req.WeaverAPIKey,
		WeaverConfigDir: weaverDir, SelfPath: m.cfg.SelfPath,
		ApprovalSocket: m.cfg.ApprovalSocket, ConversationID: c.conv,
		Context7: req.Context7, Context7Key: m.cfg.Context7Key, ToolSet: set.Name,
	})
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(cfgPath, cfg, 0o600); err != nil {
		return nil, fmt.Errorf("writing the mcp config: %w", err)
	}
	if err := os.Chmod(cfgPath, 0o600); err != nil {
		return nil, fmt.Errorf("restricting the mcp config: %w", err)
	}
	// The process outlives the request that started it, so it is not bound to ctx.
	cmd := exec.Command(m.cfg.ClaudePath, ClaudeArgs(ProcessSpec{
		MCPConfigPath: cfgPath, SystemPrompt: req.SystemPrompt, ResumeSessionID: req.ResumeSessionID,
		Model: cmp.Or(req.Model, m.cfg.Model), Effort: cmp.Or(req.Effort, m.cfg.Effort),
		Context7: req.Context7, ToolSet: set,
	})...)
	cmd.Dir = dir
	cmd.Env = env
	stdin, err := cmd.StdinPipe()
	if err != nil {
		_ = os.Remove(cfgPath)
		return nil, fmt.Errorf("claude stdin: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = os.Remove(cfgPath)
		return nil, fmt.Errorf("claude stdout: %w", err)
	}
	if err := cmd.Start(); err != nil {
		_ = os.Remove(cfgPath)
		return nil, fmt.Errorf("starting claude: %w", err)
	}
	p := &process{cmd: cmd, stdin: stdin, cfgPath: cfgPath, done: make(chan struct{}), auth: normAuth(req.Auth), context7: req.Context7, toolSet: set}
	go m.read(c, p, stdout)
	return p, nil
}

// read consumes one process's stdout until it exits.
func (m *Manager) read(c *conversation, p *process, stdout io.Reader) {
	parser := &Parser{}
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		evs := parser.Line(sc.Bytes()).Events
		if len(evs) == 0 {
			continue
		}
		m.mu.Lock()
		for _, ev := range evs {
			m.emit(c, ev)
			if ev.Type == assistant.EventTurnDone {
				c.inFlight = false
				m.armIdle(c, p)
			}
		}
		m.mu.Unlock()
	}
	if err := p.cmd.Wait(); err != nil {
		log.Debug().Err(err).Str("conversation", c.conv.String()).Msg("claude exited")
	}
	_ = os.Remove(p.cfgPath)

	m.mu.Lock()
	if c.inFlight {
		m.emit(c, assistant.Event{Type: assistant.EventError, Code: assistant.ErrCodeClaudeCrashed})
		m.emit(c, assistant.Event{Type: assistant.EventTurnDone})
		c.inFlight = false
	}
	m.cancelPending(c, "the conversation was stopped")
	c.approveAll = false
	if c.idle != nil {
		c.idle.Stop()
		c.idle = nil
	}
	if c.proc == p {
		c.proc = nil
	}
	m.emit(c, assistant.Event{Type: assistant.EventProcessExited})
	m.mu.Unlock()
	close(p.done)
}

// armIdle schedules an idle stop. Caller holds m.mu.
func (m *Manager) armIdle(c *conversation, p *process) {
	if m.cfg.IdleTimeout <= 0 {
		return
	}
	if c.idle != nil {
		c.idle.Stop()
	}
	c.idle = time.AfterFunc(m.cfg.IdleTimeout, func() {
		m.mu.Lock()
		stillIdle := c.proc == p && !c.inFlight && len(c.pending) == 0
		m.mu.Unlock()
		if stillIdle {
			_ = m.Stop(context.Background(), c.conv)
		}
	})
}

// cancelPending denies every pending approval. Caller holds m.mu.
func (m *Manager) cancelPending(c *conversation, message string) {
	for id, p := range c.pending {
		p.result <- approvalResult{allow: false, message: message}
		delete(c.pending, id)
		m.emit(c, assistant.Event{Type: assistant.EventApprovalResolved, ApprovalID: id, Outcome: assistant.OutcomeCancelled})
	}
}

// Subscribe returns buffered events after `after`, then live ones.
func (m *Manager) Subscribe(_ context.Context, conv uuid.UUID, after int64) ([]assistant.Event, <-chan assistant.Event, func(), error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.convs[conv]
	if c == nil || (c.proc == nil && len(c.events) == 0) {
		return nil, nil, nil, ErrNoConversation
	}
	var backlog []assistant.Event
	for _, e := range c.events {
		if e.Seq > after {
			backlog = append(backlog, e)
		}
	}
	ch := make(chan assistant.Event, subscriberBuffer)
	id := c.nextSub
	c.nextSub++
	c.subs[id] = ch
	var once sync.Once
	cancel := func() {
		once.Do(func() {
			m.mu.Lock()
			defer m.mu.Unlock()
			if sub, ok := c.subs[id]; ok {
				close(sub)
				delete(c.subs, id)
			}
		})
	}
	return backlog, ch, cancel, nil
}

// Answer resolves a pending approval.
func (m *Manager) Answer(_ context.Context, conv uuid.UUID, approvalID string, a assistant.ApprovalAnswer) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.convs[conv]
	if c == nil {
		return ErrApprovalGone
	}
	p, ok := c.pending[approvalID]
	if !ok {
		return ErrApprovalGone
	}
	delete(c.pending, approvalID)
	outcome := assistant.OutcomeDenied
	if a.Allow {
		outcome = assistant.OutcomeAllowed
		if a.ForChat {
			c.approveAll = true
		}
	}
	message := "the user denied this action"
	if a.Message != "" {
		message = a.Message
	}
	p.result <- approvalResult{allow: a.Allow, message: message}
	m.emit(c, assistant.Event{Type: assistant.EventApprovalResolved, ApprovalID: approvalID, Outcome: outcome})
	return nil
}

// approvalInputMaxBytes caps the tool input sent with an approval request. A
// 20,000-rune prompt of four-byte runes is 80,000 bytes and fits.
const approvalInputMaxBytes = 128 << 10

// approvalTooLargeMessage is what the model reads when a call is denied
// because its approval card could not list what it changes.
const approvalTooLargeMessage = "this call is too large to show the user for approval, so it was not run: split it into smaller calls"

// approvalInput returns input for an approval event, or nil when it is empty,
// over approvalInputMaxBytes or not valid JSON: the card then shows the summary alone.
func approvalInput(input json.RawMessage) json.RawMessage {
	if len(input) == 0 || len(input) > approvalInputMaxBytes || !json.Valid(input) {
		return nil
	}
	return input
}

// RequestApproval asks the user about one tool call and blocks until they
// answer, the approval times out, the process stops, or ctx ends.
func (m *Manager) RequestApproval(ctx context.Context, conv uuid.UUID, tool string, input json.RawMessage) (bool, string) {
	m.mu.Lock()
	c := m.convs[conv]
	if c == nil || c.proc == nil {
		m.mu.Unlock()
		return false, "no active conversation"
	}
	short := shortTool(tool)
	// "Approve for this chat" never covers a tool that destroys content, nor a
	// save_workflow call that drops transition actions.
	if c.approveAll && !c.proc.toolSet.AlwaysAsksFor(short, input) {
		m.mu.Unlock()
		return true, ""
	}
	// A card with no input shows the summary alone, which names one target at
	// most: a call that changes several things is never approved from it, nor
	// one that asks for what its input holds (a save_workflow call that drops
	// actions), as the summary cuts the drops the card must name.
	if len(input) > approvalInputMaxBytes && TargetCount(short, input) > 1 {
		m.mu.Unlock()
		return false, approvalTooLargeMessage
	}
	ts := c.proc.toolSet
	if approvalInput(input) == nil && !slices.Contains(ts.AlwaysAsk(), short) && ts.AlwaysAsksFor(short, input) {
		m.mu.Unlock()
		return false, approvalTooLargeMessage
	}
	id := uuid.NewString()
	p := &pendingApproval{result: make(chan approvalResult, 1)}
	c.pending[id] = p
	m.emit(c, assistant.Event{Type: assistant.EventApprovalRequested, ApprovalID: id, Tool: short, Summary: Summarize(short, input), Input: approvalInput(input)})
	m.mu.Unlock()

	timeout := time.NewTimer(m.cfg.ApprovalTimeout)
	defer timeout.Stop()
	select {
	case r := <-p.result:
		return r.allow, r.message
	case <-timeout.C:
		return m.expire(c, id, p, assistant.OutcomeTimedOut, "no answer from the user")
	case <-ctx.Done():
		return m.expire(c, id, p, assistant.OutcomeCancelled, "the approval was cancelled")
	}
}

// expire ends a pending approval unless an answer won the race.
func (m *Manager) expire(c *conversation, id string, p *pendingApproval, outcome, message string) (bool, string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, still := c.pending[id]; !still {
		r := <-p.result
		return r.allow, r.message
	}
	delete(c.pending, id)
	m.emit(c, assistant.Event{Type: assistant.EventApprovalResolved, ApprovalID: id, Outcome: outcome})
	return false, message
}

// Stop ends the conversation's process, if any, and waits for it to exit.
func (m *Manager) Stop(ctx context.Context, conv uuid.UUID) error {
	m.mu.Lock()
	c := m.convs[conv]
	if c == nil || c.proc == nil {
		m.mu.Unlock()
		return nil
	}
	p := c.proc
	m.cancelPending(c, "the conversation was stopped")
	_ = p.stdin.Close()
	_ = p.cmd.Process.Kill()
	m.mu.Unlock()
	select {
	case <-p.done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("waiting for claude to stop: %w", ctx.Err())
	}
}

// Live lists the conversations with a running process.
func (m *Manager) Live() assistant.LiveList {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := assistant.LiveList{Epoch: m.epoch, Conversations: []assistant.LiveConversation{}}
	for _, c := range m.convs {
		if c.proc != nil {
			out.Conversations = append(out.Conversations, assistant.LiveConversation{
				ConversationID: c.conv, LastSeq: c.seq, TurnInFlight: c.inFlight,
			})
		}
	}
	return out
}

// Shutdown stops every process.
func (m *Manager) Shutdown(ctx context.Context) {
	m.mu.Lock()
	convs := make([]uuid.UUID, 0, len(m.convs))
	for id, c := range m.convs {
		if c.proc != nil {
			convs = append(convs, id)
		}
	}
	m.mu.Unlock()
	for _, id := range convs {
		if err := m.Stop(ctx, id); err != nil {
			log.Warn().Err(err).Str("conversation", id.String()).Msg("stopping claude at shutdown")
		}
	}
}
