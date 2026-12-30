package service

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/assistant"
	"github.com/aidan-bailey/weaver/internal/model"
)

// --- a runner that behaves ---

// errNoAnswer is a request whose answer was lost.
var errNoAnswer = errors.New("no answer")

// simRunner is one chat's runner and Claude Code, as far as lines go. It follows
// the real Manager: it remembers a chat's lines across its processes and knows
// none after a restart, numbers its events and keeps those of the last two turns.
// What Claude Code does with a line id it has seen is in session, which outlives
// both, but for what it dropped: only the process that dropped a line knows of it.
type simRunner struct {
	*asvRunner // Status and Answer
	mu         sync.Mutex
	rng        *rand.Rand
	epoch      int
	seq        int64
	events     []assistant.Event
	turnStarts []int64
	changed    chan struct{} // closed when an event comes or the runner restarts
	proc       *simProc
	past       []simLine
	session    map[string]string // by line: simCut, simFinished or simDropped
	reads      []simRead
	fate       string                  // of the next line that is sent
	late       []assistant.TurnRequest // on their way
	kills      bool                    // the next interrupt has to kill the process
	mute       int                     // questions that get no answer
	heard      func() bool             // whether the service has handled every event
	follows    func() string           // the epoch the service follows the chat on
	noAnswer   map[string]bool         // messages of which a send got no answer
	cameLate   map[string]bool         // messages of which a request was late
	unread     map[string]bool         // messages sent as a turn whose process ended first, or perhaps not sent when the API died
	procs      int                     // processes started
	missed     int                     // the last of them that had ended when an API that started took the chat up
	unfollowed map[int]bool            // the ones the service stopped, with nobody left to read their last events, or that ran when the API died before it had recorded their epoch
	onCall     func()                  // runs before every request
	trace      []string
}

type simProc struct {
	n     int // the how manieth
	lines []simLine
	first string // the message it was started for
}

type simLine struct {
	assistant.LiveLine
	text  string
	after int64
	steer bool
}

// simRead is one turn's reading of a line.
type simRead struct {
	line, text string
	epoch      int
	proc       int    // which process read it
	first      string // the message that one was started for
	cut        bool   // the turn was cut off by a crash, a kill or a restart
}

const (
	// What Claude Code's session knows of a line. It reads a line it doesn't know,
	// and one whose turn was cut again, and ignores any other. A process that resumes
	// the session knows nothing of a line that an earlier one dropped.
	simCut      = "cut"
	simFinished = "finished"
	simDropped  = "dropped"

	// The fate of a send.
	fateLost   = "written, its answer lost"
	fateNever  = "lost"
	fateLate   = "late, its answer lost"
	fateWorked = "answered after its turn went on"
)

func (r *simRunner) note(format string, args ...any) {
	r.trace = append(r.trace, "    runner: "+fmt.Sprintf(format, args...))
}

func (r *simRunner) epochName() string { return fmt.Sprintf("e%d", r.epoch) }

// The methods below are called holding r.mu, down to the AssistantRunner ones.

func (r *simRunner) emit(ev assistant.Event) {
	r.seq++
	ev.Seq = r.seq
	r.events = append(r.events, ev)
	r.signal()
}

func (r *simRunner) signal() {
	close(r.changed)
	r.changed = make(chan struct{})
}

func (p *simProc) busy() bool {
	return p != nil && slices.ContainsFunc(p.lines, func(l simLine) bool { return !lineIsOver(l.State) })
}

// find is the first of the process's lines in state, nil when none is.
func (p *simProc) find(state string) *simLine {
	for i := range p.lines {
		if p.lines[i].State == state {
			return &p.lines[i]
		}
	}
	return nil
}

// known is the line id, whichever process was given it.
func (r *simRunner) known(id string) *simLine {
	if r.proc != nil {
		for i := range r.proc.lines {
			if r.proc.lines[i].ID == id {
				return &r.proc.lines[i]
			}
		}
	}
	for i := range r.past {
		if r.past[i].ID == id {
			return &r.past[i]
		}
	}
	return nil
}

func (r *simRunner) answer(id string) assistant.LineAnswer {
	a := assistant.LineAnswer{Epoch: r.epochName(), LastSeq: r.seq}
	if l := r.known(id); l != nil {
		a.State, a.After = l.State, l.after
	}
	return a
}

// write is Manager.Send.
func (r *simRunner) write(req assistant.TurnRequest) (assistant.TurnAccepted, error) {
	known := r.known(req.LineID)
	switch {
	case known != nil:
		return assistant.TurnAccepted(r.answer(req.LineID)), nil
	case r.proc == nil && req.Steer:
		return assistant.TurnAccepted{}, assistant.ErrNoConversation
	case r.proc == nil && req.WeaverAPIKey == "":
		return assistant.TurnAccepted{}, assistant.ErrKeyRequired
	case r.proc.busy() && !req.Steer:
		return assistant.TurnAccepted{}, assistant.ErrTurnInFlight
	}
	if r.proc == nil {
		r.procs++
		r.proc = &simProc{n: r.procs, first: simText(req.Text)}
	}
	if !r.proc.busy() {
		r.turnStarts = append(r.turnStarts, r.seq+1)
		if n := len(r.turnStarts); n > 2 {
			r.turnStarts = r.turnStarts[n-2:]
			r.events = slices.DeleteFunc(r.events, func(ev assistant.Event) bool { return ev.Seq < r.turnStarts[0] })
		}
	}
	r.proc.lines = append(r.proc.lines, simLine{assistant.LiveLine{ID: req.LineID, State: assistant.LineQueued}, simText(req.Text), r.seq, req.Steer})
	r.note("%s written as %.8s", simText(req.Text), req.LineID)
	return assistant.TurnAccepted{Epoch: r.epochName(), After: r.seq}, nil
}

// simText is a message's own words, the last line of what is written.
func simText(line string) string { return line[strings.LastIndexByte(line, '\n')+1:] }

// ignore has the running process report the lines its session knows, which it
// does as soon as it gets them, and is whether there was one.
func (r *simRunner) ignore() bool {
	found := false
	for i := range r.proc.lines {
		l := &r.proc.lines[i]
		if s := r.session[l.ID]; l.State != assistant.LineQueued || s != simFinished && s != simDropped {
			continue
		}
		found = true
		r.note("%s ignored", l.text)
		l.State = assistant.LineEnded
		r.emit(assistant.Event{Type: assistant.EventLine, LineID: l.ID, State: assistant.LineStarted})
		if !r.proc.busy() {
			r.emit(assistant.Event{Type: assistant.EventIdle})
		}
	}
	return found
}

// read has the running process take its next queued line in.
func (r *simRunner) read() {
	if r.ignore() {
		return
	}
	l := r.proc.find(assistant.LineQueued)
	if l == nil {
		return
	}
	r.note("%s read", l.text)
	r.session[l.ID] = simCut // until its turn ends
	r.reads = append(r.reads, simRead{line: l.ID, text: l.text, epoch: r.epoch, proc: r.proc.n, first: r.proc.first})
	l.State = assistant.LineStarted
	r.emit(assistant.Event{Type: assistant.EventLine, LineID: l.ID, State: assistant.LineStarted})
}

// endTurn ends the turn that runs.
func (r *simRunner) endTurn(stopped bool) {
	for l := r.proc.find(assistant.LineStarted); l != nil; l = r.proc.find(assistant.LineStarted) {
		l.State, r.session[l.ID] = assistant.LineEnded, simFinished
	}
	r.note("the turn ends, stopped %v", stopped)
	r.emit(assistant.Event{Type: assistant.EventTextDone, Text: "a reply", Stopped: stopped})
	r.emit(assistant.Event{Type: assistant.EventTurnDone, Stopped: stopped, Busy: r.proc.busy()})
}

// work is one step of Claude Code.
func (r *simRunner) work() {
	switch {
	case !r.proc.busy(), r.ignore():
	case r.proc.find(assistant.LineStarted) == nil, r.rng.IntN(4) == 0:
		r.read()
	default:
		r.endTurn(false)
	}
}

// cut marks the turns that run as cut off, and those that had not begun as unread,
// and has the session forget what its process dropped.
func (r *simRunner) cut() {
	maps.DeleteFunc(r.session, func(_, s string) bool { return s == simDropped })
	for _, l := range r.proc.lines {
		if l.State == assistant.LineQueued && !l.steer {
			r.unread[l.text] = true
		}
		if l.State != assistant.LineStarted {
			continue
		}
		for i := range r.reads {
			if r.reads[i].line == l.ID {
				r.reads[i].cut = true
			}
		}
	}
}

// exit ends the process, as Manager.read does.
func (r *simRunner) exit(stopped bool) {
	if r.proc == nil {
		return
	}
	r.note("the process ends, busy %v", r.proc.busy())
	r.cut()
	if r.proc.busy() {
		if stopped {
			r.emit(assistant.Event{Type: assistant.EventTextDone, Stopped: true})
		} else {
			r.emit(assistant.Event{Type: assistant.EventError, Code: assistant.ErrCodeClaudeCrashed})
		}
		r.emit(assistant.Event{Type: assistant.EventTurnDone, Stopped: stopped})
	}
	for _, l := range r.proc.lines {
		if l.State == assistant.LineStarted {
			l.State = assistant.LineEnded
		}
		if l.State != assistant.LineQueued {
			r.past = append(r.past, l)
		}
	}
	r.proc = nil
	r.emit(assistant.Event{Type: assistant.EventProcessExited})
}

// restart is the runner starting over.
func (r *simRunner) restart() {
	r.note("restarts")
	if r.proc != nil {
		r.cut()
	}
	r.epoch, r.seq, r.proc = r.epoch+1, 0, nil
	r.past, r.events, r.turnStarts, r.late = nil, nil, nil, nil
	r.signal()
}

// arrive has the requests reach the runner that were on their way.
func (r *simRunner) arrive() {
	for _, req := range r.late {
		r.note("%s arrives", simText(req.Text))
		r.cameLate[simText(req.Text)] = true
		_, _ = r.write(req)
	}
	r.late = nil
}

// unheard is whether the next question gets no answer.
func (r *simRunner) unheard() bool {
	if r.mute == 0 {
		return false
	}
	r.mute--
	return true
}

func (r *simRunner) SendTurn(_ context.Context, _ uuid.UUID, req assistant.TurnRequest) (assistant.TurnAccepted, error) {
	r.onCall()
	r.mu.Lock()
	defer r.mu.Unlock()
	fate := r.fate
	r.fate = ""
	if fate != "" {
		r.note("%s sent: %s", simText(req.Text), fate)
	}
	r.noAnswer[simText(req.Text)] = r.noAnswer[simText(req.Text)] || fate == fateNever || fate == fateLate || fate == fateLost
	switch fate {
	case fateNever:
		return assistant.TurnAccepted{}, errNoAnswer
	case fateLate:
		r.late = append(r.late, req)
		return assistant.TurnAccepted{}, errNoAnswer
	}
	acc, err := r.write(req)
	if err == nil && fate != "" && r.proc != nil {
		for range r.rng.IntN(4) {
			r.work()
		}
	}
	if fate == fateLost {
		return assistant.TurnAccepted{}, errNoAnswer
	}
	return acc, err
}

func (r *simRunner) Line(_ context.Context, _, line uuid.UUID) (assistant.LineAnswer, error) {
	r.onCall()
	a, arrived, err := r.ask(line)
	for end := time.Now().Add(time.Millisecond); arrived && !r.heard() && time.Now().Before(end); {
		runtime.Gosched() // so that the events are handled before the answer
	}
	return a, err
}

// ask is Line's answer, and whether a request arrived that was too late for it.
func (r *simRunner) ask(line uuid.UUID) (a assistant.LineAnswer, arrived bool, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.unheard() {
		return a, false, errNoAnswer
	}
	a = r.answer(line.String())
	r.note("asked about %.8s: %q", line, a.State)
	if arrived = len(r.late) > 0 && r.rng.IntN(2) == 0; arrived {
		r.arrive()
		for range r.rng.IntN(8) {
			r.work()
		}
	}
	return a, arrived, nil
}

func (r *simRunner) Live(context.Context) (assistant.LiveList, error) {
	r.onCall()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.unheard() {
		return assistant.LiveList{}, errNoAnswer
	}
	l := assistant.LiveList{Epoch: r.epochName(), Steer: true}
	if r.proc != nil {
		lc := assistant.LiveConversation{ConversationID: r.conv(), TurnInFlight: r.proc.busy(), LastSeq: r.seq}
		for _, x := range r.proc.lines {
			lc.Lines = append(lc.Lines, x.LiveLine)
		}
		l.Conversations = append(l.Conversations, lc)
	}
	return l, nil
}

// conv is the one chat.
func (r *simRunner) conv() uuid.UUID { return simConv }

var simConv = uuid.MustParse("0190a0a0-0000-7000-8000-00000000005e")

func (r *simRunner) Interrupt(_ context.Context, _ uuid.UUID, cancelQueued bool) (assistant.InterruptResult, error) {
	r.onCall()
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.proc.busy() {
		return assistant.InterruptResult{}, nil
	}
	r.ignore()
	if r.proc.find(assistant.LineStarted) == nil { // it waits for the turn to start
		r.read()
		if !r.proc.busy() || r.proc.find(assistant.LineStarted) == nil {
			return assistant.InterruptResult{}, nil
		}
	}
	if r.kills {
		r.kills = false
		r.note("an interrupt kills")
		r.exit(true)
		return assistant.InterruptResult{Interrupted: true, Killed: true}, nil
	}
	res := assistant.InterruptResult{Interrupted: true}
	for l := r.proc.find(assistant.LineQueued); l != nil && cancelQueued; l = r.proc.find(assistant.LineQueued) {
		l.State, r.session[l.ID] = assistant.LineCancelled, simDropped
		res.Cancelled = append(res.Cancelled, l.ID)
		r.note("%s dropped", l.text)
		r.emit(assistant.Event{Type: assistant.EventLine, LineID: l.ID, State: assistant.LineCancelled})
	}
	r.endTurn(true)
	return res, nil
}

func (r *simRunner) Stop(context.Context, uuid.UUID) error {
	r.onCall()
	r.mu.Lock()
	defer r.mu.Unlock()
	for n := range r.procs {
		r.unfollowed[n+1] = true // also one that has just ended by itself
	}
	if r.proc == nil {
		return assistant.ErrNoConversation
	}
	r.exit(true)
	return nil
}

func (r *simRunner) Events(ctx context.Context, _ uuid.UUID, after int64, fn func(assistant.Event) error) error {
	r.mu.Lock()
	epoch := r.epoch
	if r.follows() != r.epochName() {
		// Opened just as the runner restarts. A real one takes far longer to come back
		// than an API to open a stream, which fails until then.
		r.mu.Unlock()
		return assistant.ErrRunnerUnreachable
	}
	if r.proc == nil && len(r.events) == 0 {
		r.mu.Unlock()
		return assistant.ErrNoConversation
	}
	for {
		if r.epoch != epoch {
			r.mu.Unlock()
			return assistant.ErrRunnerUnreachable
		}
		i := slices.IndexFunc(r.events, func(ev assistant.Event) bool { return ev.Seq > after })
		if i >= 0 {
			ev := r.events[i]
			r.mu.Unlock()
			after = ev.Seq
			if err := fn(ev); err != nil {
				return err
			}
			r.mu.Lock()
			continue
		}
		changed := r.changed
		r.mu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-changed:
		}
		r.mu.Lock()
	}
}

// --- an API that dies ---

// simLife is one API process, on a repository and a runner of its own. It can die
// before any of its queries and requests: left is then what it leaves behind at that
// moment, copied in one step, and whatever it still does changes nothing of that.
type simLife struct {
	repo  *waitingFailRepo
	r     *simRunner
	mu    sync.Mutex
	dieIn int // it dies at this call from now, never when not above 0
	left  *simLeft
}

type simLeft struct {
	repo *waitingFailRepo
	r    *simRunner
}

func (l *simLife) called() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.dieIn <= 0 || l.left != nil {
		return
	}
	if l.dieIn--; l.dieIn == 0 {
		l.left = l.leave()
	}
}

// die has the API die at its in-th call from now, 0 for at once and -1 for never.
func (l *simLife) die(in int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.dieIn = in; in == 0 && l.left == nil {
		l.left = l.leave()
	}
}

func (l *simLife) dead() *simLeft {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.left
}

func (l *simLife) leave() *simLeft {
	r := l.r
	r.mu.Lock()
	defer r.mu.Unlock()
	l.repo.mu.Lock()
	defer l.repo.mu.Unlock()
	o := l.repo.asvRepo
	repo := newAsvRepo()
	repo.items, repo.deleted, repo.agents = o.items, o.deleted, o.agents
	repo.msgs, repo.waiting = slices.Clone(o.msgs), slices.Clone(o.waiting)
	for id, c := range o.convs {
		cp := *c
		repo.convs[id] = &cp
	}
	n := &simRunner{asvRunner: r.asvRunner, rng: rand.New(rand.NewPCG(uint64(r.seq), uint64(len(r.trace)))), epoch: r.epoch, seq: r.seq,
		events: slices.Clone(r.events), turnStarts: slices.Clone(r.turnStarts), changed: make(chan struct{}), past: slices.Clone(r.past),
		session: maps.Clone(r.session), reads: slices.Clone(r.reads), late: slices.Clone(r.late),
		noAnswer: maps.Clone(r.noAnswer), cameLate: maps.Clone(r.cameLate), unread: maps.Clone(r.unread),
		procs: r.procs, missed: r.missed, unfollowed: maps.Clone(r.unfollowed), trace: slices.Clone(r.trace)}
	if r.proc != nil {
		n.proc = &simProc{n: r.proc.n, first: r.proc.first, lines: slices.Clone(r.proc.lines)}
		if c := repo.convs[simConv]; c == nil || c.RunnerEpoch == nil || *c.RunnerEpoch != n.epochName() {
			n.unfollowed[n.proc.n] = true
		}
	}
	n.note("the API dies")
	return &simLeft{repo: &waitingFailRepo{asvRepo: repo, fail: map[string]int{}, failed: l.repo.failed}, r: n}
}

// --- a run ---

// simRun is one random run: a chat, its runner and the person who uses it.
type simRun struct {
	life    *simLife
	resumed bool // the API has taken up what the one before it left
	// maybe are the messages whose send the API died in: they may be there.
	maybe []string
	// together are the messages of a chat that the API died in New chat of: all of
	// them are there, or none is.
	together [][]string
	gone     []string // the messages of chats that New chat ended
	t        *testing.T
	e        *asvEnv
	r        *simRunner
	repo     *waitingFailRepo
	timers   *apTimers
	rng      *rand.Rand
	fired    int             // timers run so far
	texts    int             // messages sent so far
	kept     []string        // the messages that were accepted
	waited   []string        // the ones of them that were on the waiting list
	retried  map[string]bool // the ones Retry was pressed for
}

func newSimRun(t *testing.T, seed uint64) *simRun {
	e := newAsvEnv(t)
	e.admin.UserID = simConv
	x := &simRun{t: t, e: e, rng: rand.New(rand.NewPCG(seed, 1)), retried: map[string]bool{}, resumed: true}
	x.begin(&simLeft{repo: e.failingRepo(), r: &simRunner{asvRunner: e.runner, rng: rand.New(rand.NewPCG(seed, 2)), epoch: 1,
		changed: make(chan struct{}), session: map[string]string{},
		noAnswer: map[string]bool{}, cameLate: map[string]bool{}, unread: map[string]bool{}, unfollowed: map[int]bool{}}})
	return x
}

// begin starts an API on what l holds.
func (x *simRun) begin(l *simLeft) {
	x.e.svc.close()
	life := &simLife{repo: l.repo, r: l.r}
	timers := &apTimers{}
	svc := x.e.newService(x.t, l.repo, l.r, zerolog.Nop())
	svc.afterFunc, svc.exitWait, svc.retryBase = timers.after, 2*time.Millisecond, 20*time.Microsecond
	l.repo.onCall, l.r.onCall = life.called, life.called
	l.r.heard = func() bool { return caughtUp(l.r, svc) }
	l.r.follows = func() string {
		svc.mu.Lock()
		defer svc.mu.Unlock()
		if st := svc.states[simConv]; st != nil {
			return st.epoch
		}
		return ""
	}
	x.life, x.repo, x.r, x.timers, x.fired = life, l.repo, l.r, timers, 0
	x.e.repo, x.e.svc = l.repo.asvRepo, svc
}

// revive starts the API again if it has died.
func (x *simRun) revive() {
	left := x.life.dead()
	if left == nil {
		return
	}
	x.begin(left)
	x.resumed = false
	if x.rng.IntN(2) == 0 {
		x.e.svc.HoldForRuns()
		x.note("the runs are to be settled")
	}
	for _, m := range x.listed(awtHeld, awtHanded, awtFailed) {
		if x.e.repo.isSent(m) {
			x.r.unread[rowText(m)] = true // stored as a turn; whether it was sent too, only the runner knows
		}
	}
}

// resume has a started API take the chat up, which it tries again until it can.
func (x *simRun) resume() {
	x.e.svc.RunsSettled()
	err := x.e.svc.ResumeConsumers(context.Background())
	x.note("resume: %v", err)
	if err != nil {
		return
	}
	x.resumed = true
	x.runner(func(r *simRunner) {
		if r.missed = r.procs; r.proc != nil {
			r.missed--
		}
	})
}

func (x *simRun) note(format string, args ...any) {
	x.r.mu.Lock()
	defer x.r.mu.Unlock()
	x.r.trace = append(x.r.trace, fmt.Sprintf(format, args...))
}

func (x *simRun) runner(f func(r *simRunner)) {
	x.r.mu.Lock()
	defer x.r.mu.Unlock()
	f(x.r)
}

// listed are the waiting messages the person sees in one of states.
func (x *simRun) listed(states ...string) []model.AssistantWaitingMessage {
	x.e.repo.mu.Lock()
	rows := x.e.repo.waitingOf(simConv)
	x.e.repo.mu.Unlock()
	rows = x.e.svc.withoutUnlisted(rows)
	return slices.DeleteFunc(rows, func(m model.AssistantWaitingMessage) bool { return !slices.Contains(states, m.State) })
}

func rowText(m model.AssistantWaitingMessage) string { return userContent(m.Content).Text }

func (x *simRun) send(mode string) {
	x.texts++
	text := fmt.Sprintf("m%d", x.texts)
	res, err := x.e.svc.SendMessage(context.Background(), x.e.admin, simConv, AssistantSendInput{Text: text, Mode: mode})
	x.note("send %s %q: %v", text, mode, err)
	if left := x.life.dead(); left != nil {
		x.maybe = append(x.maybe, text)
		left.r.noAnswer[text] = true
		return
	}
	if err == nil {
		x.kept = append(x.kept, text)
		if res.Waiting != nil {
			x.waited = append(x.waited, text)
		}
	}
}

func (x *simRun) retry(m model.AssistantWaitingMessage) {
	x.retried[rowText(m)] = true
	_, err := x.e.svc.RetryWaiting(context.Background(), x.e.admin, simConv, m.ID)
	x.note("retry %s: %v", rowText(m), err)
}

func (x *simRun) newChat() {
	err := x.e.svc.NewChat(context.Background(), x.e.admin, simConv)
	x.note("new chat: %v", err)
	switch {
	case x.life.dead() != nil:
		if len(x.kept) > 0 {
			x.together, x.kept = append(x.together, x.kept), nil
		}
	case err == nil:
		x.gone = append(append(x.gone, x.kept...), x.maybe...)
		x.gone = append(x.gone, slices.Concat(x.together...)...)
		x.kept, x.maybe, x.together, x.waited = nil, nil, nil, nil
	}
}

// stopAll is a setting that changes.
func (x *simRun) stopAll() {
	err := x.e.svc.StopAll(context.Background())
	x.note("a setting changes: %v", err)
}

// makeRoom is a send in another chat that needs this one's place, which it asks for
// only of a process that the runner says is free.
func (x *simRun) makeRoom() {
	busy := false
	x.runner(func(r *simRunner) { busy = r.proc.busy() })
	if !busy {
		stopped := x.e.svc.stopIdle(context.Background(), simConv)
		x.note("stopped for the cap: %v", stopped)
	}
}

// fireTimers runs the timers that have not run yet.
func (x *simRun) fireTimers() {
	for n := x.timers.count(); x.fired < n; {
		x.fired++
		x.note("timer")
		x.timers.fire(x.t, x.fired)
	}
}

// caughtUp is whether the service has handled all that the runner told.
func caughtUp(r *simRunner, svc *AssistantService) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	svc.mu.Lock()
	defer svc.mu.Unlock()
	st := svc.states[simConv]
	return st == nil || st.consumer == nil || st.epoch == r.epochName() && st.lastSeq == r.seq && r.proc != nil
}

// rest waits until nothing moves by itself, as far as can be seen: a delivery that
// a goroutine is about to start can't be, since waiting for the service's count
// of them would race with it.
func (x *simRun) rest() {
	end := time.Now().Add(5 * time.Second)
	for quiet, waited := 0, 0; quiet < 20; {
		if caughtUp(x.r, x.e.svc) {
			quiet++
		} else if quiet, waited = 0, waited+1; waited > 100 {
			time.Sleep(20 * time.Microsecond)
			if time.Now().After(end) {
				x.e.svc.mu.Lock()
				st := x.e.svc.states[simConv]
				at := fmt.Sprintf("consumer %v (the %dth), epoch %q, event %d", st.consumer != nil, st.gen, st.epoch, st.lastSeq)
				x.e.svc.mu.Unlock()
				x.r.mu.Lock()
				at += fmt.Sprintf("; the runner is at %s, event %d", x.r.epochName(), x.r.seq)
				x.r.mu.Unlock()
				x.fail("the events are not read to the end: %s", at)
			}
		}
		lock := x.e.svc.convLock(simConv) // whoever waits for it goes first
		lock.Lock()
		runtime.Gosched()
		lock.Unlock()
		runtime.Gosched()
	}
}

func (x *simRun) fail(format string, args ...any) {
	x.t.Helper()
	x.r.mu.Lock()
	trace := strings.Join(x.r.trace, "\n")
	x.r.mu.Unlock()
	x.t.Fatalf("%s\nrows %q\ntranscript %q\n%s", fmt.Sprintf(format, args...), x.e.rows(simConv), x.e.texts(x.t), trace)
}

// step is one thing that happens.
func (x *simRun) step() {
	pick := func(rows []model.AssistantWaitingMessage) *model.AssistantWaitingMessage {
		if len(rows) == 0 {
			return nil
		}
		return &rows[x.rng.IntN(len(rows))]
	}
	x.revive()
	if !x.resumed && x.rng.IntN(2) == 0 {
		x.resume()
	}
	switch n := x.rng.IntN(114); {
	case n >= 111:
		x.makeRoom()
	case n >= 108:
		x.stopAll()
	case n >= 102:
		x.life.die(x.rng.IntN(16))
	case n >= 100:
		x.newChat()
	case n < 8:
		x.send("")
	case n < 24:
		x.send([]string{awtStep, awtStep, awtNow, awtAfter}[x.rng.IntN(4)])
	case n < 40:
		if m := pick(x.listed(awtFailed)); m != nil {
			x.retry(*m)
		}
	case n < 45:
		if m := pick(x.listed(awtHeld, awtHanded)); m != nil {
			err := x.e.svc.SendWaitingNow(context.Background(), x.e.admin, simConv, m.ID)
			x.note("now %s: %v", rowText(*m), err)
		}
	case n < 48:
		_, err := x.e.svc.Interrupt(context.Background(), x.e.admin, simConv)
		x.note("stop: %v", err)
	case n < 62:
		x.runner(func(r *simRunner) {
			r.fate = []string{fateLost, fateLost, fateNever, fateLate, fateWorked}[x.rng.IntN(5)]
		})
	case n < 65:
		x.runner(func(r *simRunner) { r.kills = true })
	case n < 67:
		x.runner(func(r *simRunner) { r.mute = 1 + x.rng.IntN(2) })
	case n < 70:
		x.runner((*simRunner).arrive)
	case n < 74:
		x.runner(func(r *simRunner) { r.exit(false) })
	case n < 76:
		x.runner((*simRunner).restart)
	case n < 80:
		method := []string{"list", "set", "take", "delete", "fail", "add", "requeue", "elsewhere", "sent", "unsent"}[x.rng.IntN(10)]
		late := x.rng.IntN(2) == 0 // for those whose answer alone can be lost
		x.note("the next %q query fails, its answer alone %v", method, late)
		x.repo.mu.Lock()
		x.repo.fail[method], x.repo.late = 1, late
		x.repo.mu.Unlock()
	case n < 88:
		x.fireTimers()
	default:
		x.runner(func(r *simRunner) { r.work() })
	}
	if x.rng.IntN(2) == 0 {
		x.rest()
	}
}

// settle lets everything come to its end, with the runner and the database well.
func (x *simRun) settle() {
	x.life.die(-1)
	x.revive()
	x.repo.mu.Lock()
	clear(x.repo.fail)
	x.repo.mu.Unlock()
	x.runner(func(r *simRunner) {
		r.fate, r.kills, r.mute = "", false, 0
		r.arrive()
	})
	x.note("settle")
	for !x.resumed {
		x.resume()
	}
	for round, end := 0, time.Now().Add(5*time.Second); time.Now().Before(end); round++ {
		if round > 20 {
			time.Sleep(100 * time.Microsecond) // for a goroutine that is still to get its lock
		}
		x.rest()
		busy := false
		x.runner(func(r *simRunner) {
			busy = r.proc.busy()
			r.work()
		})
		x.fireTimers()
		if !busy && x.fired == x.timers.count() && len(x.listed(awtHeld, awtHanded)) == 0 {
			x.rest()
			if x.fired == x.timers.count() {
				return
			}
		}
	}
	x.fail("it does not settle")
}

// check looks for what must never be, once settled, and what wrong finds besides.
// What is found must stay, since something may still have been moving.
func (x *simRun) check(besides func(reads map[string][]simRead, transcript []string) string) {
	wrong := x.wrong(besides)
	for end := time.Now().Add(500 * time.Millisecond); wrong != "" && time.Now().Before(end); wrong = x.wrong(besides) {
		time.Sleep(5 * time.Millisecond)
	}
	if wrong != "" {
		x.fail("%s", wrong)
	}
}

// wrong is the first thing that must never be, "" for none.
func (x *simRun) wrong(besides func(reads map[string][]simRead, transcript []string) string) string {
	x.e.svc.mu.Lock()
	st := x.e.svc.states[simConv]
	busy := st != nil && st.turnInFlight
	x.e.svc.mu.Unlock()
	if busy {
		return "the chat is busy with nothing running"
	}
	reads := map[string][]simRead{}
	x.runner(func(r *simRunner) {
		for _, rd := range r.reads {
			reads[rd.text] = append(reads[rd.text], rd)
		}
	})
	for text, rds := range reads {
		for _, rd := range rds[:len(rds)-1] {
			if !rd.cut || !x.retried[text] {
				return fmt.Sprintf("%s was read %d times: %+v", text, len(rds), rds)
			}
		}
	}
	transcript := strings.Split(x.e.texts(x.t), ", ")
	count := func(text string) int {
		n := 0
		for _, got := range transcript {
			if got == text {
				n++
			}
		}
		for _, m := range x.listed(awtHeld, awtHanded, awtFailed) {
			if rowText(m) == text {
				n++
			}
		}
		return n
	}
	for _, text := range x.kept {
		if n := count(text); n != 1 {
			return fmt.Sprintf("%s is there %d times", text, n)
		}
	}
	for _, text := range x.maybe {
		if n := count(text); n > 1 {
			return fmt.Sprintf("%s is there %d times", text, n)
		}
	}
	for _, texts := range x.together {
		all := count(texts[0])
		for _, text := range texts {
			if n := count(text); n != all || n > 1 {
				return fmt.Sprintf("of the chat %q, %s is there %d times and %s %d times", texts, texts[0], all, text, n)
			}
		}
	}
	for _, text := range x.gone {
		if n := count(text); n > 0 {
			return fmt.Sprintf("%s of an earlier chat is there %d times", text, n)
		}
	}
	return besides(reads, transcript)
}

// readAndFailed is a message that was read and still shows failed, with nobody
// having pressed Retry since. A Retry settles these, which may be followed by nobody:
//   - one that was read before the runner restarted;
//   - one whose request came late, when the service may have asked for the last time;
//   - one read by a process that such a request started, or a plain send that got no
//     answer;
//   - one read by a process that ended before a restarted API took the chat up, or
//     whose epoch the API that died had not recorded, which the next can't follow;
//   - one read by any process there had been when a changed setting or the cap
//     stopped the chat (simRunner.Stop marks them all): by the stopped one or one that
//     had just ended, whose last events nobody reads, but also by one that ended long
//     before and was followed to its end, where a failed row would be a fault that
//     this test does not see.
func (x *simRun) readAndFailed(reads map[string][]simRead, _ []string) string {
	x.repo.mu.Lock()
	failures := x.repo.failed
	x.repo.mu.Unlock()
	if failures > 0 {
		return "" // storing what became of a message can have failed
	}
	rows := x.listed(awtFailed)
	x.r.mu.Lock()
	defer x.r.mu.Unlock()
	for _, m := range rows {
		text := rowText(m)
		if len(reads[text]) == 0 || x.r.cameLate[text] {
			continue
		}
		last := reads[text][len(reads[text])-1]
		stray := x.r.cameLate[last.first] || x.r.noAnswer[last.first] && !slices.Contains(x.waited, last.first)
		if last.epoch == x.r.epoch && !stray && last.proc > x.r.missed && !x.r.unfollowed[last.proc] {
			return text + " was read and shows failed"
		}
	}
	return ""
}

// shownUnread is a message in the transcript that waited and was never read. One
// that was sent as a turn of its own to a process that ended first is there like any
// plain send, above the error that says so.
func (x *simRun) shownUnread(reads map[string][]simRead, transcript []string) string {
	x.r.mu.Lock()
	defer x.r.mu.Unlock()
	for _, text := range x.waited {
		if len(reads[text]) == 0 && !x.r.unread[text] && slices.Contains(transcript, text) {
			return text + " is in the transcript and was never read"
		}
	}
	return ""
}

// simSeeds is how many seeds a normal run takes.
const simSeeds = 1000

// Whatever happens to a chat's sends, its process, its runner and the API, and in
// whatever order: no message is read twice, but one whose turn was cut off and that a person
// sent again; none is lost or in two places; the chat is never busy with nothing
// running; and pressing Retry on what failed brings each message into the
// transcript once.
//
// A seed fixes the steps, not how the service's goroutines interleave, so a failure
// may take several runs of its seed to show again:
//
//	WEAVER_SIM_SEED=17 go test ./internal/service -run NoMessageIsReadTwice -count=50
//
// WEAVER_SIM_SEEDS sets how many seeds are taken, from that one or from 1.
func TestAssistant_NoMessageIsReadTwice(t *testing.T) {
	first, count := uint64(1), uint64(simSeeds)
	if v, err := strconv.ParseUint(os.Getenv("WEAVER_SIM_SEED"), 10, 64); err == nil {
		first, count = v, 1
	}
	if v, err := strconv.ParseUint(os.Getenv("WEAVER_SIM_SEEDS"), 10, 64); err == nil {
		count = v
	}
	for seed := first; seed < first+count; seed++ {
		ok := t.Run(fmt.Sprintf("seed %d", seed), func(t *testing.T) {
			x := newSimRun(t, seed)
			for range 40 {
				x.step()
			}
			x.settle()
			x.check(x.readAndFailed)
			for range 10 { // the same line can be found read first, and only then be gone
				failed := x.listed(awtFailed)
				if len(failed) == 0 {
					break
				}
				for _, m := range failed {
					x.retry(m)
					x.settle()
				}
			}
			if len(x.listed(awtFailed)) != 0 {
				x.fail("a Retry with the runner well does not send it")
			}
			x.check(x.shownUnread)
		})
		if !ok {
			t.Fatalf("seed %d", seed)
		}
	}
}
