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
	// ErrTurnInFlight is a turn, not a steer, sent while the process is busy.
	ErrTurnInFlight = errors.New("a turn is already in flight")
	// ErrKeyRequired is a turn that would start a process without a Weaver key.
	ErrKeyRequired = errors.New("a weaver key is required to start the conversation")
	// ErrNoConversation is a subscription to a conversation with no process and
	// no buffered events, or a steer to one with no process.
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
	// StartWait (10 s when not set), InterruptWait (5 s) and SettleWait (2 s)
	// bound Interrupt's waits: for a line to start, for claude's answer, and then
	// for the stopped turn's result.
	StartWait, InterruptWait, SettleWait time.Duration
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
	// The fields below are guarded by Manager.mu. writing is set while a
	// goroutine writes to stdin without it.
	lines   lineList
	writing bool
	// newLine is the id of the line whose first write is under way.
	newLine string
	// ended and freed count the turns that ended and the times the process
	// became free.
	ended, freed int
	// asked is the control requests whose answer an Interrupt waits for, by
	// request id: nil until the answer comes.
	asked map[string]*ControlAnswer
	// ending is set once the process is killed: it takes no more lines. stopped
	// says Interrupt killed it, so its exit is a stopped turn, not a crash.
	ending, stopped bool
}

// busy is whether a line the process was given has not ended. Caller holds
// Manager.mu.
func (p *process) busy() bool { return p.lines.busy() }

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
	past       lineList // the lines of the processes before proc
	seq        int64
	events     []assistant.Event
	turnStarts []int64 // seq of the first event of each buffered turn
	subs       map[int]chan assistant.Event
	nextSub    int
	approveAll bool
	pending    map[string]*pendingApproval
	idle       *time.Timer
	// changed is closed and replaced when something a goroutine may wait for
	// (Manager.until) has changed: a line, a turn's end, a write's end, a control
	// answer, a kill, an exit.
	changed chan struct{}
}

// line is the line id, if the chat was given it, by whichever process. Caller
// holds Manager.mu.
func (c *conversation) line(id string) (givenLine, bool) {
	if c.proc != nil {
		if l, ok := c.proc.lines.get(id); ok {
			return l, true
		}
	}
	return c.past.get(id)
}

// writing is whether the first write of the line id is under way. Caller holds
// Manager.mu.
func (c *conversation) writing(id string) bool {
	return c.proc != nil && c.proc.newLine == id
}

// signal wakes everyone who waits in Manager.until. Caller holds Manager.mu.
func (c *conversation) signal() {
	close(c.changed)
	c.changed = make(chan struct{})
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
	cfg.StartWait = cmp.Or(cfg.StartWait, 10*time.Second)
	cfg.InterruptWait = cmp.Or(cfg.InterruptWait, 5*time.Second)
	cfg.SettleWait = cmp.Or(cfg.SettleWait, 2*time.Second)
	return &Manager{cfg: cfg, epoch: uuid.NewString(), convs: map[uuid.UUID]*conversation{}}
}

// Epoch identifies this manager's lifetime; sequence numbers restart with it.
func (m *Manager) Epoch() string { return m.epoch }

func (m *Manager) conv(conv uuid.UUID) *conversation {
	c := m.convs[conv]
	if c == nil {
		c = &conversation{conv: conv, subs: map[int]chan assistant.Event{}, pending: map[string]*pendingApproval{}, changed: make(chan struct{})}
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

// Send delivers one user line and says after which sequence number its events
// come. A plain turn starts the conversation's process when none runs, or when
// the running one is on the other credential, Context7 value or tool set, and
// is ErrTurnInFlight while the process is busy. A steer goes to the running
// process as it is, mid-turn too, and is ErrNoConversation with none, or with
// one that has been killed. A line the chat was already given, by whichever
// process, is accepted and never written again, once its first write has ended
// well: a request can be slow enough to come after the line's process has read it
// and ended. The answer is then Line's, so its events may already be behind
// LastSeq. A tool set the runner does not know is assistant.ErrUnknownToolSet.
func (m *Manager) Send(ctx context.Context, conv uuid.UUID, req assistant.TurnRequest) (assistant.TurnAccepted, error) {
	var none assistant.TurnAccepted
	set, ok := assistant.ToolSetByName(normToolSet(req.ToolSet))
	if !ok {
		return none, assistant.ErrUnknownToolSet
	}
	if req.LineID == "" {
		req.LineID = uuid.NewString()
	}
	if !req.Steer {
		if err := m.retireStale(ctx, conv, req, set); err != nil {
			return none, err
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.conv(conv)
	// Waiting for a write or an exit lets go of m.mu, so each round looks again.
	for {
		if _, given := c.line(req.LineID); given && !c.writing(req.LineID) {
			return assistant.TurnAccepted(m.answer(c, req.LineID)), nil
		}
		if c.proc == nil {
			break
		}
		p := c.proc
		known := p.lines.known(req.LineID) // so its first write is under way
		switch {
		case !known && p.busy() && !req.Steer:
			return none, ErrTurnInFlight
		case !known && p.ending && req.Steer:
			return none, ErrNoConversation
		case p.writing || p.ending:
			// The write may be this line's own first one, which may fail.
			if _, err := m.until(ctx, c, 0, func() bool { return c.proc != p || (!p.writing && !p.ending) }); err != nil {
				return none, err
			}
			continue
		}
		break
	}
	if c.proc == nil {
		if req.Steer {
			return none, ErrNoConversation
		}
		if req.WeaverAPIKey == "" {
			return none, ErrKeyRequired
		}
		p, err := m.start(ctx, c, req, set)
		if err != nil {
			return none, err
		}
		c.proc = p
	}
	p := c.proc
	if c.idle != nil {
		c.idle.Stop()
		c.idle = nil
	}
	after := c.seq
	if !p.busy() {
		m.startTurn(c)
	}
	p.lines.add(req.LineID, after)
	p.newLine = req.LineID
	err := m.write(c, p, UserLine(req.LineID, req.Text))
	p.newLine = ""
	if err != nil {
		p.lines.remove(req.LineID)
		return none, fmt.Errorf("writing the turn to claude: %w", err)
	}
	return assistant.TurnAccepted{Epoch: m.epoch, After: after}, nil
}

// Line says what became of a line of the chat, whichever process it was given
// to. It waits for a write of the line that is under way. A chat or a line this
// manager was never given has no State, nor has a line that was still queued when
// its process ended.
func (m *Manager) Line(ctx context.Context, conv uuid.UUID, id string) (assistant.LineAnswer, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.convs[conv]
	if c == nil {
		return assistant.LineAnswer{Epoch: m.epoch}, nil
	}
	if _, err := m.until(ctx, c, 0, func() bool { return !c.writing(id) }); err != nil {
		return assistant.LineAnswer{}, err
	}
	return m.answer(c, id), nil
}

// answer is what c knows of the line id now. Caller holds m.mu.
func (m *Manager) answer(c *conversation, id string) assistant.LineAnswer {
	l, _ := c.line(id)
	return assistant.LineAnswer{Epoch: m.epoch, LastSeq: c.seq, State: l.State, After: l.after}
}

// write gives p one stdin line, and kills p when that fails: part of the line
// may have gone out. Caller holds m.mu and has seen no other write under way;
// write lets go of m.mu for the write itself, as a full pipe blocks it until
// claude reads on, which may in turn wait for read to take claude's output.
func (m *Manager) write(c *conversation, p *process, line []byte) error {
	p.writing = true
	m.mu.Unlock()
	_, err := p.stdin.Write(line)
	m.mu.Lock()
	p.writing = false
	if err != nil {
		p.ending = true
		_ = p.cmd.Process.Kill()
	}
	c.signal()
	return err
}

// retireStale stops conv's idle process when the turn asks for the other
// credential, the other Context7 value or the other tool set, so the turn
// starts a new process on what it names, resuming the session: a process never
// serves a turn on a credential, with a Context7 server or with a tool set it
// wasn't asked for, whatever became of the API's stop on a settings change.
// Without a Weaver key to start one with it is ErrKeyRequired, which the API
// answers by minting a key and sending again; a switch to key mode with no key
// leaves the process running and refuses the turn. A line the chat was already
// given is no new turn, so it stops nothing.
func (m *Manager) retireStale(ctx context.Context, conv uuid.UUID, req assistant.TurnRequest, set assistant.ToolSet) error {
	want := normAuth(req.Auth)
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.convs[conv]
	if c == nil {
		return nil
	}
	_, given := c.line(req.LineID)
	if c.proc == nil || c.proc.busy() || given || (c.proc.auth == want && c.proc.context7 == req.Context7 && c.proc.toolSet.Name == set.Name) {
		return nil
	}
	if c.proc.auth != want && want == assistant.AuthAPIKey && m.cfg.APIKey == "" {
		return ErrAPIKeyMissing
	}
	if req.WeaverAPIKey == "" {
		return ErrKeyRequired
	}
	// Killed before m.mu is let go of, so no steer is accepted in between.
	p := c.proc
	m.halt(c, p)
	m.mu.Unlock()
	defer m.mu.Lock()
	return awaitExit(ctx, p)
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
	p := &process{cmd: cmd, stdin: stdin, cfgPath: cfgPath, done: make(chan struct{}), auth: normAuth(req.Auth), context7: req.Context7, toolSet: set, asked: map[string]*ControlAnswer{}}
	go m.read(c, p, stdout)
	return p, nil
}

// read consumes one process's stdout until it exits.
func (m *Manager) read(c *conversation, p *process, stdout io.Reader) {
	parser := &Parser{}
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		out := parser.Line(sc.Bytes())
		if len(out.Events) == 0 && out.Line == nil && out.Control == nil {
			continue
		}
		m.mu.Lock()
		m.handle(c, p, out)
		m.mu.Unlock()
	}
	if err := p.cmd.Wait(); err != nil {
		log.Debug().Err(err).Str("conversation", c.conv.String()).Msg("claude exited")
	}
	_ = os.Remove(p.cfgPath)

	m.mu.Lock()
	// A write cut off by the exit fails its send, which takes its line back: what
	// is left was accepted, and is lost.
	_, _ = m.until(context.Background(), c, 0, func() bool { return !p.writing })
	if p.busy() {
		switch {
		case !p.stopped:
			m.emit(c, assistant.Event{Type: assistant.EventError, Code: assistant.ErrCodeClaudeCrashed})
		case !parser.stoppedText:
			m.emit(c, assistant.Event{Type: assistant.EventTextDone, Stopped: true})
		}
		m.emit(c, assistant.Event{Type: assistant.EventTurnDone, Stopped: p.stopped})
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
	c.past.adopt(p.lines)
	m.emit(c, assistant.Event{Type: assistant.EventProcessExited})
	c.signal()
	m.mu.Unlock()
	close(p.done)
}

// handle applies one stdout line's meaning to the process's lines and tells the
// subscribers and whoever waits. Caller holds m.mu.
func (m *Manager) handle(c *conversation, p *process, out Output) {
	wasBusy := p.busy()
	apply := func(id, state string) {
		if state := p.lines.apply(id, state); state != "" {
			m.emit(c, assistant.Event{Type: assistant.EventLine, LineID: id, State: state})
		}
	}
	if l := out.Line; l != nil {
		apply(l.ID, l.State)
	}
	if a := out.Control; a != nil {
		// Each dropped line has a lifecycle line of its own too. Whichever comes
		// second changes nothing.
		for _, id := range a.Cancelled {
			apply(id, "cancelled")
		}
	}
	// A turn's last lifecycle line comes after its result, which already ended
	// the line; this is a line dropped with no result to follow.
	if out.TurnEnd == nil && wasBusy && !p.busy() {
		m.emit(c, assistant.Event{Type: assistant.EventIdle})
		m.armIdle(c, p)
	}
	if end := out.TurnEnd; end != nil {
		p.ended++
		for _, id := range p.lines.endTurn(end.Lines) {
			m.emit(c, assistant.Event{Type: assistant.EventLine, LineID: id, State: assistant.LineStarted})
		}
		if end.Stopped {
			m.cancelPending(c, "the turn was stopped")
		}
	}
	for _, ev := range out.Events {
		if ev.Type == assistant.EventTurnDone {
			ev.Busy = p.busy()
		}
		m.emit(c, ev)
	}
	if out.TurnEnd != nil && !p.busy() {
		m.armIdle(c, p)
	}
	if wasBusy && !p.busy() {
		p.freed++
	}
	if a := out.Control; a != nil {
		if _, ok := p.asked[a.RequestID]; ok {
			p.asked[a.RequestID] = a
		}
	}
	if out.Line != nil || out.TurnEnd != nil || out.Control != nil {
		c.signal()
	}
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
		defer m.mu.Unlock()
		if c.proc == p && !p.busy() && len(c.pending) == 0 {
			m.halt(c, p)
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

// turnOverMessage denies a call no running turn waits for.
const turnOverMessage = "no turn is running, so this call was not run"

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
	// A stopped turn's request can come after the stop. Claude Code no longer
	// waits for the answer, and nothing would close the card before its timeout.
	if c.proc.ending || !c.proc.busy() {
		m.mu.Unlock()
		return false, turnOverMessage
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
	m.halt(c, p)
	m.mu.Unlock()
	return awaitExit(ctx, p)
}

// halt kills c's process p, which takes no more lines, and closes c's waiting
// approvals; read reports the exit. Caller holds m.mu, and has made on the same
// hold any check that p may be killed.
func (m *Manager) halt(c *conversation, p *process) {
	p.ending = true
	_ = p.stdin.Close()
	_ = p.cmd.Process.Kill()
	// After the kill: closing a card answers claude with a deny, which it must
	// not carry on from.
	m.cancelPending(c, "the conversation was stopped")
	c.signal()
}

// awaitExit waits until read has reported p's exit. The caller must not hold
// Manager.mu.
func awaitExit(ctx context.Context, p *process) error {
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
	out := assistant.LiveList{Epoch: m.epoch, Steer: true, Conversations: []assistant.LiveConversation{}}
	for _, c := range m.convs {
		if c.proc != nil {
			out.Conversations = append(out.Conversations, assistant.LiveConversation{
				ConversationID: c.conv, LastSeq: c.seq, TurnInFlight: c.proc.busy(),
				Lines: c.proc.lines.live(),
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
