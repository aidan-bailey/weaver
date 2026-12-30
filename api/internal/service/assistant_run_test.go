package service

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/assistant"
	"github.com/aidan-bailey/weaver/internal/model"
)

// runStoreMock is an in-memory AssistantRunStore. Its lists come back in the
// real queries' order: queued oldest first, as the test appended them.
type runStoreMock struct {
	mu       sync.Mutex
	queued   []model.AssistantRun
	running  []model.AssistantRun
	enqueued []*model.AssistantRun
	inserted bool // what Enqueue reports
	events   []string
	marked   map[uuid.UUID]uuid.UUID
	rules    map[uuid.UUID]string // MarkRunning's rule, by run
	markLost map[uuid.UUID]bool   // MarkRunning reports false for these
	ended    []runSvcEndCall
	requeued []uuid.UUID
	reqErr   error
	lost     map[uuid.UUID]bool // EndRunning reports false for these: already ended
	refused  []model.AssistantRunRefusal
	refusals map[uuid.UUID][]model.AssistantRunRefusal
	refErr   error
	getErr   error // GetByID's error
	listErr  error // ListRunning's error
	getCalls int   // GetByID calls
}

type runSvcEndCall struct {
	id            uuid.UUID
	state, reason string
	params        map[string]string
	queued        bool
}

func (m *runStoreMock) Enqueue(_ context.Context, r *model.AssistantRun) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.enqueued = append(m.enqueued, r)
	return m.inserted, nil
}

func (m *runStoreMock) GetByID(_ context.Context, id uuid.UUID) (*model.AssistantRun, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.getCalls++
	if m.getErr != nil {
		return nil, m.getErr
	}
	for _, rows := range [][]model.AssistantRun{m.running, m.queued} {
		for _, r := range rows {
			if r.ID == id {
				return &r, nil
			}
		}
	}
	return nil, model.ErrNotFound
}

func (m *runStoreMock) ListQueued(_ context.Context, limit int) ([]model.AssistantRun, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := append([]model.AssistantRun(nil), m.queued...)
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *runStoreMock) ListRunning(context.Context) ([]model.AssistantRun, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]model.AssistantRun(nil), m.running...), m.listErr
}

func (m *runStoreMock) MarkRunning(_ context.Context, id, conv uuid.UUID, rule string, _ time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, "mark:"+id.String())
	if m.markLost[id] {
		return false, nil
	}
	if m.marked == nil {
		m.marked = map[uuid.UUID]uuid.UUID{}
	}
	m.marked[id] = conv
	if m.rules == nil {
		m.rules = map[uuid.UUID]string{}
	}
	m.rules[id] = rule
	return true, nil
}

func (m *runStoreMock) Requeue(_ context.Context, id uuid.UUID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.requeued = append(m.requeued, id)
	return m.reqErr
}

func (m *runStoreMock) EndQueued(_ context.Context, id uuid.UUID, state, reason string, params map[string]string, _ time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ended = append(m.ended, runSvcEndCall{id, state, reason, params, true})
	return true, nil
}

func (m *runStoreMock) EndRunning(_ context.Context, id uuid.UUID, state, reason string, params map[string]string, _ time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, "end:"+id.String())
	m.ended = append(m.ended, runSvcEndCall{id, state, reason, params, false})
	return !m.lost[id], nil
}

func (m *runStoreMock) AddRefusal(_ context.Context, id uuid.UUID, r model.AssistantRunRefusal) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.refErr != nil {
		return m.refErr
	}
	if m.refusals == nil {
		m.refusals = map[uuid.UUID][]model.AssistantRunRefusal{}
	}
	m.refusals[id] = append(m.refusals[id], r)
	return nil
}

// runChatsMock is an AssistantRunChats that records what starts and stops.
type runChatsMock struct {
	mu        sync.Mutex
	off       bool
	started   []AssistantRunTurn
	startErrs map[uuid.UUID]error // by run ID
	ensured   []uuid.UUID         // the agent each EnsureRunChat call was for
	stopped   []uuid.UUID
	events    *[]string // shared with the store mock, to order calls

	busyChat        bool                    // StopIdleChat reports false: the mover is using the chat
	idled           []uuid.UUID             // chats StopIdleChat was asked to stop
	live            map[uuid.UUID]bool      // chats RunInFlight reports in flight
	liveErr         error                   // RunInFlight's error
	reattached      map[uuid.UUID]uuid.UUID // chat -> run ReattachRun was called with
	reattachedRules map[uuid.UUID]string    // chat -> the rule ReattachRun was called with
	held            bool                    // HoldForRuns, until RunsSettled
	openAtReattach  bool                    // a run was marked with the chats open to requests
}

func (c *runChatsMock) Available(context.Context) bool { return !c.off }

func (c *runChatsMock) EnsureRunChat(_ context.Context, _, item, agent uuid.UUID) (uuid.UUID, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ensured = append(c.ensured, agent)
	return item, nil // one chat per item: its ID is the item's, whatever the agent
}

func (c *runChatsMock) StartRun(_ context.Context, _ uuid.UUID, t AssistantRunTurn) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.events != nil {
		*c.events = append(*c.events, "start:"+t.RunID.String())
	}
	c.started = append(c.started, t)
	return c.startErrs[t.RunID]
}

func (c *runChatsMock) StopRun(_ context.Context, conv uuid.UUID) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stopped = append(c.stopped, conv)
	return nil
}

func (c *runChatsMock) StopIdleChat(_ context.Context, conv uuid.UUID) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.idled = append(c.idled, conv)
	return !c.busyChat
}

func (c *runChatsMock) RunInFlight(_ context.Context, conv uuid.UUID) (bool, error) {
	return c.live[conv], c.liveErr
}

func (c *runChatsMock) HoldForRuns() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.held = true
}

func (c *runChatsMock) RunsSettled() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.held = false
}

func (c *runChatsMock) ReattachRun(_ context.Context, conv, run uuid.UUID, rule string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.openAtReattach = c.openAtReattach || !c.held
	if c.reattached == nil {
		c.reattached = map[uuid.UUID]uuid.UUID{}
		c.reattachedRules = map[uuid.UUID]string{}
	}
	c.reattached[conv] = run
	c.reattachedRules[conv] = rule
}

type runItemRefsMock struct{ ref *model.AssistantItemRef }

func (m runItemRefsMock) GetItemRefByWorkItem(_ context.Context, id uuid.UUID) (*model.AssistantItemRef, error) {
	if m.ref == nil {
		return nil, model.ErrNotFound
	}
	r := *m.ref
	r.WorkItemID = id
	return &r, nil
}

// runItemsMock answers GetByID from items; a missing ID is not found.
type runItemsMock struct{ items map[uuid.UUID]*model.WorkItem }

func (m runItemsMock) GetByID(_ context.Context, id uuid.UUID) (*model.WorkItem, error) {
	if it := m.items[id]; it != nil {
		return it, nil
	}
	return nil, model.ErrNotFound
}

type runUsersMock struct {
	role   string
	active bool
	kind   string
}

func (m runUsersMock) GetByID(_ context.Context, id uuid.UUID) (*model.User, error) {
	return &model.User{ID: id, Email: "ada@example.test", GlobalRole: m.role, IsActive: m.active, Kind: m.kind}, nil
}

// runPostedComment is one CreateComment call.
type runPostedComment struct {
	info       *model.AuthInfo
	projectKey string
	number     int
	input      CreateCommentInput
}

type runCommentsMock struct {
	mu     sync.Mutex
	posted []runPostedComment
	err    error
}

func (m *runCommentsMock) CreateComment(_ context.Context, info *model.AuthInfo, key string, number int, in CreateCommentInput) (*model.Comment, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return nil, m.err
	}
	m.posted = append(m.posted, runPostedComment{info, key, number, in})
	return &model.Comment{}, nil
}

func (m *runCommentsMock) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.posted)
}

// runEventsMock is a TriggerEvents that keeps what it was given.
type runEventsMock struct {
	mu     sync.Mutex
	events []*model.WorkItemEvent
	err    error
}

func (m *runEventsMock) Create(_ context.Context, e *model.WorkItemEvent) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return m.err
	}
	m.events = append(m.events, e)
	return nil
}

type runSvcEnv struct {
	svc      *AssistantRunService
	store    *runStoreMock
	chats    *runChatsMock
	agents   *fakeActionAgents
	skills   *asvSkills
	items    runItemsMock
	users    *runUsersMock
	comments *runCommentsMock
	events   *runEventsMock
	now      time.Time
}

type runSvcNote struct {
	run     uuid.UUID
	key     string
	params  map[string]string
	started bool
}

// newRunSvcEnv builds the service over mocks; each opt may change its deps.
func newRunSvcEnv(t *testing.T, concurrency int, opts ...func(*AssistantRunDeps)) *runSvcEnv {
	t.Helper()
	e := &runSvcEnv{
		store:    &runStoreMock{inserted: true},
		chats:    &runChatsMock{},
		agents:   newFakeActionAgents(),
		skills:   &asvSkills{skills: map[string]*model.AssistantSkill{"triage": {Name: "triage"}}},
		items:    runItemsMock{items: map[uuid.UUID]*model.WorkItem{}},
		users:    &runUsersMock{role: model.RoleAdmin, active: true},
		comments: &runCommentsMock{},
		events:   &runEventsMock{},
		now:      time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC),
	}
	e.chats.events = &e.store.events
	deps := AssistantRunDeps{
		Runs: e.store, Chats: e.chats, Agents: e.agents, Skills: e.skills,
		ItemRefs: runItemRefsMock{ref: &model.AssistantItemRef{Namespace: "acme", ProjectKey: "PROJ", Number: 1}},
		Items:    e.items, Users: e.users, Comments: e.comments, Events: e.events,
		Concurrency: concurrency, Timeout: 30 * time.Minute,
		Now: func() time.Time { return e.now },
	}
	for _, opt := range opts {
		opt(&deps)
	}
	e.svc = NewAssistantRunService(deps)
	return e
}

// queue adds a queued run on a new item, still at status "open".
func (e *runSvcEnv) queue(t *testing.T) model.AssistantRun {
	t.Helper()
	id, err := uuid.NewV7()
	if err != nil {
		t.Fatal(err)
	}
	item, action := uuid.New(), uuid.New()
	e.items.items[item] = &model.WorkItem{ID: item, Status: "open"}
	r := model.AssistantRun{ID: id, ActionID: &action, WorkItemID: item, UserID: uuid.New(), ToStatus: "open", SkillName: ptr("triage"),
		AgentID: e.assistantAgent().ID, AgentName: e.assistantAgent().Name,
		Message: "/triage", State: model.AssistantRunQueued}
	e.store.queued = append(e.store.queued, r)
	return r
}

// assistantAgent is the built-in Assistant (standard rule) of the env's agents.
func (e *runSvcEnv) assistantAgent() ResolvedAgent { return e.agents.agents[0] }

// agentNamed is the env's agent with the key.
func (e *runSvcEnv) agentNamed(key string) ResolvedAgent {
	for _, a := range e.agents.agents {
		if a.Key == key {
			return a
		}
	}
	panic("no agent " + key)
}

// setRule changes the rule the env's agent with the key resolves with.
func (e *runSvcEnv) setRule(key, rule string) {
	for i := range e.agents.agents {
		if e.agents.agents[i].Key == key {
			e.agents.agents[i].Rule = rule
		}
	}
}

// queueFor adds a queued run of agent on item for user (a new item and user
// when zero), at status "open".
func (e *runSvcEnv) queueFor(t *testing.T, agent ResolvedAgent, item, user uuid.UUID) model.AssistantRun {
	t.Helper()
	r := e.queue(t)
	e.store.queued = e.store.queued[:len(e.store.queued)-1]
	if item != uuid.Nil {
		delete(e.items.items, r.WorkItemID)
		r.WorkItemID = item
		e.items.items[item] = &model.WorkItem{ID: item, Status: "open"}
	}
	if user != uuid.Nil {
		r.UserID = user
	}
	r.AgentID, r.AgentName = agent.ID, agent.Name
	e.store.queued = append(e.store.queued, r)
	return r
}

// notes lists the failure notes left so far, read from the failure events
// (reason, params, run) and the comments (whether the body says the chat shows
// how far the run got, in either wording), oldest first. An event is paired with the first
// comment of its mover not yet paired, since each run the helpers build has a
// mover of its own; a note whose comment was never posted (the mover or item
// unreadable, or CreateComment failing) has none, and started stays false.
func (e *runSvcEnv) notes() []runSvcNote {
	var out []runSvcNote
	paired := make([]bool, len(e.comments.posted))
	for _, ev := range e.events.events {
		n := runSvcNote{key: ev.Metadata["reason"].(string)}
		n.run, _ = uuid.Parse(ev.Metadata["run_id"].(string))
		n.params, _ = ev.Metadata["reason_params"].(map[string]string)
		for i, c := range e.comments.posted {
			if !paired[i] && ev.ActorID != nil && c.info.UserID == *ev.ActorID {
				paired[i] = true
				n.started = strings.HasSuffix(c.input.Body, "The chat shows how far it got.") ||
					strings.HasSuffix(c.input.Body, "Unless the chat was reset with New chat, it shows how far the run got.")
				break
			}
		}
		out = append(out, n)
	}
	return out
}

func (e *runSvcEnv) endedRuns() []runSvcEndCall { return e.store.ended }

func runAdminInfo() *model.AuthInfo {
	return &model.AuthInfo{UserID: uuid.New(), Email: "ada@example.test", GlobalRole: model.RoleAdmin}
}

// enqueueIn is a move's run_agent action naming the built-in Assistant and the
// triage skill, with extra as the rendered prompt.
func (e *runSvcEnv) enqueueIn(extra string) AssistantRunEnqueue {
	skill, id, key := "triage", e.assistantAgent().ID, e.assistantAgent().Key
	return AssistantRunEnqueue{
		Action:       model.TransitionAction{ID: uuid.New(), ActionType: model.TransitionActionRunAgent, SkillName: &skill, AgentID: &id, Agent: &key},
		ActionNumber: 1,
		Item:         &model.WorkItem{ID: uuid.New(), Status: "open"},
		From:         "backlog", To: "open", FromName: "Backlog", ToName: "Open", Extra: extra,
	}
}

func runWantKey(t *testing.T, err error, key string) {
	t.Helper()
	got, _ := model.ErrorKey(err)
	if got != key {
		t.Fatalf("error key = %q (err %v), want %q", got, err, key)
	}
}

func TestAssistantRunEnqueue_QueuesAMessageWithTheSkill(t *testing.T) {
	for _, tc := range []struct{ extra, want string }{
		{"focus on labels", "/triage focus on labels"},
		{"", "/triage"},
	} {
		e := newRunSvcEnv(t, 2)
		in := e.enqueueIn(tc.extra)
		out, id, err := e.svc.Enqueue(context.Background(), runAdminInfo(), in)
		if err != nil {
			t.Fatal(err)
		}
		if out != model.AssistantRunOutcomeQueued || id == uuid.Nil {
			t.Fatalf("outcome = %q, id = %v", out, id)
		}
		if len(e.store.enqueued) != 1 {
			t.Fatalf("enqueued %d runs", len(e.store.enqueued))
		}
		r := e.store.enqueued[0]
		if r.Message != tc.want || r.SkillName == nil || *r.SkillName != "triage" || r.ID != id || r.WorkItemID != in.Item.ID ||
			r.ToStatus != "open" || r.FromName != "Backlog" || r.ActionID == nil || *r.ActionID != in.Action.ID ||
			r.AgentID != *in.Action.AgentID || r.AgentName != "Assistant" {
			t.Fatalf("stored run = %+v", r)
		}
		if got := e.skills.finds; len(got) != 1 || got[0].Namespace != "acme" || got[0].ProjectKey != "PROJ" ||
			got[0].Personal || got[0].Name != "triage" {
			t.Fatalf("skill lookups = %+v", got)
		}
	}
}

func TestAssistantRunEnqueue_AlreadyQueued(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	e.store.inserted = false
	out, _, err := e.svc.Enqueue(context.Background(), runAdminInfo(), e.enqueueIn(""))
	if err != nil {
		t.Fatal(err)
	}
	if out != model.AssistantRunOutcomeAlreadyQueued {
		t.Fatalf("outcome = %q", out)
	}
}

func TestAssistantRunEnqueue_QueuesBehindARunningRun(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	in := e.enqueueIn("")
	e.store.running = []model.AssistantRun{{ID: uuid.New(), ActionID: &in.Action.ID, WorkItemID: in.Item.ID,
		State: model.AssistantRunRunning}}
	out, _, err := e.svc.Enqueue(context.Background(), runAdminInfo(), in)
	if err != nil {
		t.Fatal(err)
	}
	if out != model.AssistantRunOutcomeQueued || len(e.store.enqueued) != 1 {
		t.Fatalf("outcome = %q, enqueued = %d", out, len(e.store.enqueued))
	}
}

func TestAssistantRunEnqueue_WakesTheDispatcher(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	if _, _, err := e.svc.Enqueue(context.Background(), runAdminInfo(), e.enqueueIn("")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-e.svc.wake:
	default:
		t.Fatal("Enqueue did not wake the dispatcher")
	}
	// A second enqueue with the channel full must not block.
	for i := 0; i < 2; i++ {
		if _, _, err := e.svc.Enqueue(context.Background(), runAdminInfo(), e.enqueueIn("")); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAssistantRunEnqueue_Refusals(t *testing.T) {
	cases := []struct {
		name  string
		setup func(e *runSvcEnv, in *AssistantRunEnqueue, info *model.AuthInfo)
		key   string
		sent  error
	}{
		{"assistant unavailable", func(e *runSvcEnv, _ *AssistantRunEnqueue, _ *model.AuthInfo) { e.chats.off = true },
			"assistant_unavailable", model.ErrConflict},
		{"member mover", func(_ *runSvcEnv, _ *AssistantRunEnqueue, i *model.AuthInfo) { i.GlobalRole = model.RoleUser },
			"transition_action_needs_admin", model.ErrForbidden},
		{"missing skill", func(e *runSvcEnv, _ *AssistantRunEnqueue, _ *model.AuthInfo) { delete(e.skills.skills, "triage") },
			"assistant_skill_unknown", model.ErrValidation},
		{"prompt too large", func(_ *runSvcEnv, in *AssistantRunEnqueue, _ *model.AuthInfo) {
			in.Extra = strings.Repeat("x", assistantMaxText+1-len("/triage "))
		}, "transition_action_prompt_too_large", model.ErrValidation},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newRunSvcEnv(t, 2)
			in, info := e.enqueueIn(""), runAdminInfo()
			tc.setup(e, &in, info)
			_, _, err := e.svc.Enqueue(context.Background(), info, in)
			runWantKey(t, err, tc.key)
			if !errors.Is(err, tc.sent) {
				t.Fatalf("err %v is not %v", err, tc.sent)
			}
			if len(e.store.enqueued) != 0 {
				t.Fatal("a refused enqueue stored a run")
			}
		})
	}
}

func TestAssistantRunEnqueue_AMessageAtTheLimitIsAccepted(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	in := e.enqueueIn(strings.Repeat("x", assistantMaxText-len("/triage ")))
	if _, _, err := e.svc.Enqueue(context.Background(), runAdminInfo(), in); err != nil {
		t.Fatal(err)
	}
}

func TestAssistantRunEnqueue_ErrorsFromTheLookups(t *testing.T) {
	boom := errors.New("boom")
	e := newRunSvcEnv(t, 2)
	e.svc.itemRefs = runItemRefsMock{} // item gone
	if _, _, err := e.svc.Enqueue(context.Background(), runAdminInfo(), e.enqueueIn("")); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("a missing item gave %v", err)
	}
	e = newRunSvcEnv(t, 2)
	e.skills.findErr = boom
	if _, _, err := e.svc.Enqueue(context.Background(), runAdminInfo(), e.enqueueIn("")); !errors.Is(err, boom) {
		t.Fatalf("a failed skill lookup gave %v", err)
	}
	e = newRunSvcEnv(t, 2)
	e.agents.err = boom
	if _, _, err := e.svc.Enqueue(context.Background(), runAdminInfo(), e.enqueueIn("")); !errors.Is(err, boom) {
		t.Fatalf("a failed agent lookup gave %v", err)
	}
}

func TestAssistantRunPass_StartsNoMoreThanTheCap(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	e.users.kind = model.UserKindAgent
	var runs []model.AssistantRun
	for i := 0; i < 5; i++ {
		runs = append(runs, e.queue(t))
	}
	e.svc.Pass(context.Background())
	if len(e.chats.started) != 2 {
		t.Fatalf("started %d runs, want 2", len(e.chats.started))
	}
	for i := 0; i < 2; i++ {
		if e.chats.started[i].RunID != runs[i].ID {
			t.Fatalf("start %d was run %v, want the %dth oldest", i, e.chats.started[i].RunID, i)
		}
	}
	first := e.chats.started[0]
	if first.User == nil || first.User.GlobalRole != model.RoleAdmin || first.User.Email != "ada@example.test" ||
		first.User.UserID != runs[0].UserID || first.Text != "/triage" {
		t.Fatalf("turn = %+v user %+v", first, first.User)
	}
	if first.User.Kind != model.UserKindAgent {
		t.Errorf("turn user kind = %q, want the user row's kind", first.User.Kind)
	}
	if first.Rule != assistant.UnattendedStandard || first.SkillName == nil || *first.SkillName != "triage" {
		t.Fatalf("turn rule %q skill %v, want the standard rule and the triage skill", first.Rule, first.SkillName)
	}
}

func TestAssistantRunPass_RunningRunsCountTowardTheCap(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	start := e.now.Add(-time.Minute)
	e.store.running = []model.AssistantRun{{ID: uuid.New(), WorkItemID: uuid.New(), UserID: uuid.New(), StartedAt: &start}}
	for i := 0; i < 3; i++ {
		e.queue(t)
	}
	e.svc.Pass(context.Background())
	if len(e.chats.started) != 1 {
		t.Fatalf("started %d runs, want 1", len(e.chats.started))
	}
	e = newRunSvcEnv(t, 1)
	e.store.running = []model.AssistantRun{{ID: uuid.New(), WorkItemID: uuid.New(), UserID: uuid.New(), StartedAt: &start}}
	e.queue(t)
	e.svc.Pass(context.Background())
	if len(e.chats.started) != 0 || len(e.store.events) != 0 {
		t.Fatal("a pass at the cap touched a queued run")
	}
}

func TestAssistantRunPass_BusyChatStaysQueuedAndLaterRunsStart(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	a, b, c := e.queue(t), e.queue(t), e.queue(t)
	e.chats.startErrs = map[uuid.UUID]error{a.ID: errAssistantTurnInFlight}
	e.svc.Pass(context.Background())
	if len(e.store.requeued) != 1 || e.store.requeued[0] != a.ID {
		t.Fatalf("requeued = %v, want the first run", e.store.requeued)
	}
	var started []uuid.UUID
	for _, s := range e.chats.started {
		started = append(started, s.RunID)
	}
	if len(started) != 3 || started[0] != a.ID || started[1] != b.ID || started[2] != c.ID {
		t.Fatalf("started = %v, want all three tried in order", started)
	}
	if len(e.endedRuns()) != 0 || len(e.notes()) != 0 {
		t.Fatalf("a busy chat ended a run: %+v, notes %+v", e.endedRuns(), e.notes())
	}
}

// An unreachable runner fails every start the same way, so the pass stops at
// the first: walking on would reopen each mover's chat for nothing.
func TestAssistantRunPass_AnUnreachableRunnerStopsThePass(t *testing.T) {
	e := newRunSvcEnv(t, 3)
	a, b, c := e.queue(t), e.queue(t), e.queue(t)
	e.chats.startErrs = map[uuid.UUID]error{a.ID: errAssistantUnreachable, b.ID: errAssistantUnreachable, c.ID: errAssistantUnreachable}
	e.svc.Pass(context.Background())
	if len(e.chats.started) != 1 || e.chats.started[0].RunID != a.ID {
		t.Fatalf("started = %+v, want only the oldest", e.chats.started)
	}
	if len(e.store.requeued) != 1 || e.store.requeued[0] != a.ID {
		t.Fatalf("requeued = %v, want the oldest", e.store.requeued)
	}
	if len(e.store.marked) != 1 || len(e.endedRuns()) != 0 {
		t.Fatalf("marked %v, ended %+v", e.store.marked, e.endedRuns())
	}
}

func TestAssistantRunPass_MarksRunningBeforeSending(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	r := e.queue(t)
	e.svc.Pass(context.Background())
	want := []string{"mark:" + r.ID.String(), "start:" + r.ID.String()}
	if len(e.store.events) != 2 || e.store.events[0] != want[0] || e.store.events[1] != want[1] {
		t.Fatalf("events = %v, want %v", e.store.events, want)
	}
	if e.store.marked[r.ID] != r.WorkItemID {
		t.Fatalf("marked with chat %v, want the run chat %v", e.store.marked[r.ID], r.WorkItemID)
	}
}

func TestAssistantRunPass_SkipsARunLostToAnotherPass(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	a, b := e.queue(t), e.queue(t)
	e.store.markLost = map[uuid.UUID]bool{a.ID: true}
	e.svc.Pass(context.Background())
	if len(e.chats.started) != 1 || e.chats.started[0].RunID != b.ID {
		t.Fatalf("started = %+v, want only the second run", e.chats.started)
	}
}

func TestAssistantRunPass_SkipsARunBehindItsItemsRunningRun(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	q := e.queue(t)
	start := e.now.Add(-time.Minute)
	e.store.running = []model.AssistantRun{{ID: uuid.New(), WorkItemID: q.WorkItemID, UserID: q.UserID, AgentID: q.AgentID, StartedAt: &start}}
	e.svc.Pass(context.Background())
	if len(e.store.events) != 0 || len(e.chats.started) != 0 || len(e.endedRuns()) != 0 || len(e.store.requeued) != 0 {
		t.Fatalf("the queued run was touched: events %v ended %v", e.store.events, e.endedRuns())
	}
}

func TestAssistantRunPass_TwoQueuedRunsOfOneChatStartOnlyTheFirst(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	a := e.queue(t)
	b := a
	b.ID, _ = uuid.NewV7()
	e.store.queued = append(e.store.queued, b)
	e.svc.Pass(context.Background())
	if len(e.chats.started) != 1 || e.chats.started[0].RunID != a.ID {
		t.Fatalf("started = %+v, want only the first", e.chats.started)
	}
}

func TestAssistantRunPass_RequeueConflictCancels(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	a := e.queue(t)
	e.chats.startErrs = map[uuid.UUID]error{a.ID: errAssistantTurnInFlight}
	e.store.reqErr = model.ErrConflict
	e.svc.Pass(context.Background())
	got := e.endedRuns()
	if len(got) != 1 || got[0].queued || got[0].state != model.AssistantRunCancelled || got[0].reason != "assistant_run_superseded" {
		t.Fatalf("ended = %+v", got)
	}
	if len(e.notes()) != 0 || e.comments.count() != 0 {
		t.Fatalf("a superseded run noted: %+v", e.notes())
	}
}

func TestAssistantRunPass_AFailedStartEndsTheRun(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{errAssistantSkillUnknown("x"), "assistant_skill_unknown"},
		{errors.New("storing the message"), "assistant_run_start_failed"},
	} {
		e := newRunSvcEnv(t, 2)
		a := e.queue(t)
		e.chats.startErrs = map[uuid.UUID]error{a.ID: tc.err}
		e.svc.Pass(context.Background())
		got := e.endedRuns()
		if len(got) != 1 || got[0].queued || got[0].state != model.AssistantRunFailed || got[0].reason != tc.want {
			t.Fatalf("%v: ended = %+v", tc.err, got)
		}
		if len(e.notes()) != 1 || e.notes()[0].key != tc.want || e.notes()[0].started {
			t.Fatalf("%v: notes = %+v", tc.err, e.notes())
		}
		if len(e.store.requeued) != 0 {
			t.Fatal("a non-retryable error requeued the run")
		}
	}
}

func TestAssistantRunPass_AssistantOffFailsQueuedRuns(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	e.chats.off = true
	for i := 0; i < 3; i++ {
		e.queue(t)
	}
	e.svc.Pass(context.Background())
	got := e.endedRuns()
	if len(got) != 3 || len(e.chats.started) != 0 {
		t.Fatalf("ended %d, started %d", len(got), len(e.chats.started))
	}
	for _, g := range got {
		if !g.queued || g.state != model.AssistantRunFailed || g.reason != "assistant_unavailable" {
			t.Fatalf("ended = %+v", g)
		}
	}
	if len(e.notes()) != 3 {
		t.Fatalf("notes = %d, want 3", len(e.notes()))
	}
}

func TestAssistantRunPass_ItemMovedOnIsCancelled(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	r := e.queue(t)
	e.items.items[r.WorkItemID].Status = "design"
	e.svc.Pass(context.Background())
	got := e.endedRuns()
	if len(got) != 1 || !got[0].queued || got[0].state != model.AssistantRunCancelled || got[0].reason != "assistant_run_item_moved" {
		t.Fatalf("ended = %+v", got)
	}
	if e.comments.count() != 0 || len(e.notes()) != 0 || len(e.chats.started) != 0 {
		t.Fatal("a moved item posted a note or started")
	}
}

// Only Enqueue builds a run, always with its action, and the column goes NULL
// when the action is deleted: a run whose action is gone is cancelled when
// picked.
func TestAssistantRunPass_ActionDeletedIsCancelled(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	r := e.queue(t)
	e.store.queued[len(e.store.queued)-1].ActionID = nil
	e.svc.Pass(context.Background())
	got := e.endedRuns()
	if len(got) != 1 || got[0].id != r.ID || !got[0].queued || got[0].state != model.AssistantRunCancelled || got[0].reason != "assistant_run_action_deleted" {
		t.Fatalf("ended = %+v", got)
	}
	if e.comments.count() != 0 || len(e.notes()) != 0 || len(e.chats.started) != 0 {
		t.Fatal("a run whose action is gone posted a note or started")
	}
}

func TestAssistantRunPass_ItemDeletedIsCancelled(t *testing.T) {
	for name, setup := range map[string]func(e *runSvcEnv, r model.AssistantRun){
		"gone":    func(e *runSvcEnv, r model.AssistantRun) { delete(e.items.items, r.WorkItemID) },
		"deleted": func(e *runSvcEnv, r model.AssistantRun) { d := e.now; e.items.items[r.WorkItemID].DeletedAt = &d },
		"ref gone": func(e *runSvcEnv, _ model.AssistantRun) {
			e.svc.itemRefs = runItemRefsMock{}
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newRunSvcEnv(t, 2)
			r := e.queue(t)
			setup(e, r)
			e.svc.Pass(context.Background())
			got := e.endedRuns()
			if len(got) != 1 || !got[0].queued || got[0].state != model.AssistantRunCancelled || got[0].reason != "assistant_run_item_deleted" {
				t.Fatalf("ended = %+v", got)
			}
			if len(e.notes()) != 0 || len(e.chats.started) != 0 {
				t.Fatal("a deleted item noted or started")
			}
		})
	}
}

func TestAssistantRunPass_MoverNoLongerAdminFails(t *testing.T) {
	for name, u := range map[string]runUsersMock{
		"member":   {role: model.RoleUser, active: true},
		"inactive": {role: model.RoleAdmin, active: false},
	} {
		t.Run(name, func(t *testing.T) {
			e := newRunSvcEnv(t, 2)
			*e.users = u
			e.queue(t)
			e.svc.Pass(context.Background())
			got := e.endedRuns()
			if len(got) != 1 || !got[0].queued || got[0].state != model.AssistantRunFailed || got[0].reason != "transition_action_needs_admin" {
				t.Fatalf("ended = %+v", got)
			}
			if len(e.notes()) != 1 || len(e.chats.started) != 0 {
				t.Fatalf("notes %+v, started %d", e.notes(), len(e.chats.started))
			}
		})
	}
}

func TestAssistantRunPass_VanishedSkillFails(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	e.queue(t)
	delete(e.skills.skills, "triage")
	e.svc.Pass(context.Background())
	got := e.endedRuns()
	if len(got) != 1 || !got[0].queued || got[0].state != model.AssistantRunFailed || got[0].reason != "assistant_skill_unknown" ||
		got[0].params["name"] != "/triage" {
		t.Fatalf("ended = %+v", got)
	}
	if len(e.notes()) != 1 || e.notes()[0].params["name"] != "/triage" {
		t.Fatalf("notes = %+v", e.notes())
	}
}

func TestAssistantRunPass_ALookupErrorLeavesTheRunQueued(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	e.queue(t)
	e.skills.findErr = errors.New("db down")
	e.svc.Pass(context.Background())
	if len(e.endedRuns()) != 0 || len(e.store.events) != 0 || len(e.chats.started) != 0 {
		t.Fatal("a transient lookup error touched the run")
	}
}

func TestAssistantRunPass_TimesOutAnOverdueRun(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	conv := uuid.New()
	id := uuid.New()
	start := e.now.Add(-31 * time.Minute)
	e.store.running = []model.AssistantRun{{ID: id, ConversationID: &conv, WorkItemID: uuid.New(), UserID: uuid.New(), StartedAt: &start}}
	e.svc.Pass(context.Background())
	got := e.endedRuns()
	if len(got) != 1 || got[0].queued || got[0].state != model.AssistantRunFailed || got[0].reason != "assistant_run_timed_out" {
		t.Fatalf("ended = %+v", got)
	}
	if len(e.chats.stopped) != 1 || e.chats.stopped[0] != conv {
		t.Fatalf("stopped = %v", e.chats.stopped)
	}
	if len(e.notes()) != 1 || !e.notes()[0].started || e.notes()[0].key != "assistant_run_timed_out" {
		t.Fatalf("notes = %+v", e.notes())
	}
}

func TestAssistantRunPass_ATimedOutRunFreesItsSlot(t *testing.T) {
	e := newRunSvcEnv(t, 1)
	conv := uuid.New()
	start := e.now.Add(-31 * time.Minute)
	e.store.running = []model.AssistantRun{{ID: uuid.New(), ConversationID: &conv, WorkItemID: uuid.New(), UserID: uuid.New(), StartedAt: &start}}
	e.queue(t)
	e.svc.Pass(context.Background())
	if len(e.chats.started) != 1 {
		t.Fatalf("started %d runs, want 1 in the freed slot", len(e.chats.started))
	}
}

func TestAssistantRunPass_ARunWithinItsTimeoutIsLeftAlone(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	conv := uuid.New()
	start := e.now.Add(-29 * time.Minute)
	e.store.running = []model.AssistantRun{{ID: uuid.New(), ConversationID: &conv, WorkItemID: uuid.New(), UserID: uuid.New(), StartedAt: &start}}
	e.svc.Pass(context.Background())
	if len(e.endedRuns()) != 0 || len(e.chats.stopped) != 0 {
		t.Fatal("a run inside its timeout was ended")
	}
}

func TestAssistantRunTimeoutEndsTheRowBeforeStoppingTheProcess(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	conv, id := uuid.New(), uuid.New()
	start := e.now.Add(-time.Hour)
	e.store.running = []model.AssistantRun{{ID: id, ConversationID: &conv, WorkItemID: uuid.New(), UserID: uuid.New(), StartedAt: &start}}
	var order []string
	e.svc.chats = orderChats{runChatsMock: e.chats, order: &order, store: e.store}
	e.svc.Pass(context.Background())
	if len(order) != 2 || order[0] != "ended" || order[1] != "stop" {
		t.Fatalf("order = %v, want the row ended before StopRun", order)
	}
}

// orderChats records whether the run was ended when StopRun was called.
type orderChats struct {
	*runChatsMock
	order *[]string
	store *runStoreMock
}

func (o orderChats) StopRun(ctx context.Context, conv uuid.UUID) error {
	o.store.mu.Lock()
	ended := len(o.store.ended)
	o.store.mu.Unlock()
	if ended == 1 {
		*o.order = append(*o.order, "ended")
	}
	*o.order = append(*o.order, "stop")
	return o.runChatsMock.StopRun(ctx, conv)
}

func TestRunRetryable(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{errAssistantTurnInFlight, true},
		{errAssistantTooManyChats(4), true},
		{errAssistantUnreachable, true},
		{errAssistantUnavailable, false},
		{errAssistantSkillUnknown("x"), false},
		{errors.New("plain"), false},
		{nil, false},
	} {
		if got := runRetryable(tc.err); got != tc.want {
			t.Errorf("runRetryable(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
}

func TestAssistantRunService_RunPassesOnWakeAndStopsWithItsContext(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	e.svc.interval = time.Hour
	e.queue(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { e.svc.Run(ctx); close(done) }()
	e.svc.Wake()
	deadline := time.After(5 * time.Second)
	for {
		e.chats.mu.Lock()
		n := len(e.chats.started)
		e.chats.mu.Unlock()
		if n == 1 {
			break
		}
		select {
		case <-deadline:
			t.Fatal("Run never started the queued run")
		case <-time.After(5 * time.Millisecond):
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop with its context")
	}
}

func TestNewAssistantRunService_Defaults(t *testing.T) {
	s := NewAssistantRunService(AssistantRunDeps{})
	if s.concurrency != 2 || s.timeout != 30*time.Minute || s.interval != 10*time.Second || s.now == nil {
		t.Fatalf("defaults = %d %v %v", s.concurrency, s.timeout, s.interval)
	}
}

// runningRun adds a running run on a new item, with its chat, and returns it.
func (e *runSvcEnv) runningRun() model.AssistantRun {
	id, _ := uuid.NewV7()
	conv, action := uuid.New(), uuid.New()
	started := e.now.Add(-time.Minute)
	r := model.AssistantRun{
		ID: id, ActionID: &action, ActionNumber: 2, WorkItemID: uuid.New(), UserID: uuid.New(), ConversationID: &conv,
		FromStatus: "backlog", ToStatus: "triaged", FromName: "Backlog", ToName: "Triaged",
		AgentID: e.assistantAgent().ID, AgentName: e.assistantAgent().Name, UnattendedRule: assistant.UnattendedStandard,
		SkillName: ptr("triage"), Message: "/triage", State: model.AssistantRunRunning, StartedAt: &started,
	}
	e.store.running = append(e.store.running, r)
	return r
}

func TestAssistantRunEnded_DoneStopsTheChat(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	r := e.runningRun()
	e.svc.RunTurnEnded(context.Background(), r.ID, *r.ConversationID, "")
	got := e.endedRuns()
	if len(got) != 1 || got[0].id != r.ID || got[0].state != model.AssistantRunDone || got[0].reason != "" || got[0].params != nil {
		t.Fatalf("ended = %+v", got)
	}
	if len(e.chats.idled) != 1 || e.chats.idled[0] != *r.ConversationID {
		t.Fatalf("idled = %v", e.chats.idled)
	}
	if e.comments.count() != 0 || len(e.events.events) != 0 {
		t.Fatal("a finished run left a note")
	}
	select {
	case <-e.svc.wake:
	default:
		t.Fatal("the dispatcher was not woken")
	}
}

func TestAssistantRunEnded_FailedLeavesNoteAndEvent(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	e.users.kind = model.UserKindAgent
	r := e.runningRun()
	e.svc.RunTurnEnded(context.Background(), r.ID, *r.ConversationID, "usage_limit")
	got := e.endedRuns()
	if len(got) != 1 || got[0].state != model.AssistantRunFailed || got[0].reason != "assistant_run_turn_failed" || got[0].params["code"] != "usage_limit" {
		t.Fatalf("ended = %+v", got)
	}
	if len(e.comments.posted) != 1 {
		t.Fatalf("comments = %+v", e.comments.posted)
	}
	c := e.comments.posted[0]
	want := "**`/triage` failed.** Moving this item from Backlog to Triaged ran `/triage` in the mover's Assistant chat on this item, and it failed: the assistant's Claude account reached its usage limit. The chat shows how far it got."
	if c.input.Body != want {
		t.Fatalf("body = %q\nwant   %q", c.input.Body, want)
	}
	if c.input.Visibility != model.VisibilityInternal || c.input.ID == uuid.Nil {
		t.Fatalf("input = %+v", c.input)
	}
	if c.projectKey != "PROJ" || c.number != 1 || c.info.UserID != r.UserID || c.info.GlobalRole != model.RoleAdmin {
		t.Fatalf("comment posted as %+v on %s-%d", c.info, c.projectKey, c.number)
	}
	if c.info.Kind != model.UserKindAgent {
		t.Errorf("comment info kind = %q, want the user row's kind", c.info.Kind)
	}
	if len(e.events.events) != 1 {
		t.Fatalf("events = %+v", e.events.events)
	}
	ev := e.events.events[0]
	if ev.EventType != "transition_action_failed" || ev.WorkItemID != r.WorkItemID || ev.Visibility != model.VisibilityInternal ||
		ev.ActorType != model.ActorTypeUser || ev.ActorID == nil || *ev.ActorID != r.UserID {
		t.Fatalf("event = %+v", ev)
	}
	md := ev.Metadata
	params, _ := md["reason_params"].(map[string]string)
	if md["reason"] != "assistant_run_turn_failed" || params["code"] != "usage_limit" || md["run_id"] != r.ID.String() ||
		md["from"] != "backlog" || md["to"] != "triaged" || md["from_name"] != "Backlog" || md["to_name"] != "Triaged" ||
		md["action_id"] != r.ActionID.String() || md["action_type"] != "run_agent" || md["action_number"] != 2 {
		t.Fatalf("metadata = %+v", md)
	}
	if len(e.chats.idled) != 1 {
		t.Fatal("the chat was not stopped")
	}
}

// A run ended before its turn_done (a failed start after the send, the
// timeout) is not noted again, but its chat is still stopped when idle, so its
// process does not hold one of the mover's chats until the runner's idle stop.
func TestAssistantRunEnded_AlreadyEndedStillStopsTheIdleChat(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	r := e.runningRun()
	e.store.lost = map[uuid.UUID]bool{r.ID: true}
	e.svc.RunTurnEnded(context.Background(), r.ID, *r.ConversationID, "claude_crashed")
	if e.comments.count() != 0 || len(e.events.events) != 0 {
		t.Fatalf("a run ended before was noted: comments %d, events %d", e.comments.count(), len(e.events.events))
	}
	if len(e.chats.idled) != 1 || e.chats.idled[0] != *r.ConversationID {
		t.Fatalf("idled = %v, want the run's chat", e.chats.idled)
	}
	select {
	case <-e.svc.wake:
		t.Fatal("the dispatcher was woken")
	default:
	}
}

func TestAssistantRunEnded_UnstartedFailureNoteHasNoChatSentence(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	e.chats.off = true
	e.queue(t)
	e.svc.Pass(context.Background())
	if len(e.comments.posted) != 1 {
		t.Fatalf("comments = %+v", e.comments.posted)
	}
	body := e.comments.posted[0].input.Body
	if !strings.HasSuffix(body, "it failed: the AI assistant is not available.") {
		t.Fatalf("body = %q", body)
	}
}

// The failure note is the system's word, not an agent's: the run service
// builds its AuthInfo from the mover alone, so it never carries a mark.
func TestAssistantRun_FailureNoteCarriesNoMark(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	e.chats.off = true
	e.queue(t)
	e.svc.Pass(context.Background())
	if len(e.comments.posted) != 1 {
		t.Fatalf("comments = %+v", e.comments.posted)
	}
	if via := e.comments.posted[0].info.ViaAgent; via != nil {
		t.Fatalf("failure note's info.ViaAgent = %+v, want nil", via)
	}
}

func TestAssistantRunEnded_BusyChatIsLeftAlone(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	r := e.runningRun()
	e.chats.busyChat = true
	e.svc.RunTurnEnded(context.Background(), r.ID, *r.ConversationID, "")
	if len(e.endedRuns()) != 1 || len(e.chats.stopped) != 0 {
		t.Fatalf("ended %+v, stopped %v", e.endedRuns(), e.chats.stopped)
	}
}

func TestAssistantRunEnded_SentencesByReasonAndCode(t *testing.T) {
	skill := "the skill /triage no longer exists for this item"
	shows := " The chat shows how far it got."
	for _, tc := range []struct {
		key, code, want, suffix string
	}{
		{"assistant_run_turn_failed", "usage_limit", "the assistant's Claude account reached its usage limit", shows},
		{"assistant_run_turn_failed", "not_signed_in", "the assistant's Claude account is signed out", shows},
		{"assistant_run_turn_failed", "claude_crashed", "the assistant's process stopped unexpectedly", shows},
		{"assistant_run_turn_failed", "mcp_unavailable", "the assistant could not reach Weaver's tools", shows},
		{"assistant_run_turn_failed", "chat_stopped", "the chat was stopped while it ran (it was closed or reset, stopped while idle, stopped because the assistant was switched off or its settings changed, or a new turn took the chat over)", " Unless the chat was reset with New chat, it shows how far the run got."},
		{"assistant_run_turn_failed", "weird", "the assistant reported an error (weird)", shows},
		{"transition_action_needs_admin", "", "only a system admin's move can run the assistant, and the mover no longer is one", shows},
		{"assistant_unavailable", "", "the AI assistant is not available", shows},
		{"assistant_skill_unknown", "", skill, shows},
		{"transition_action_agent_unknown", "", "the agent Assistant no longer exists", shows},
		{"assistant_toolset_unknown", "", "the assistant runner does not know the tool set of the agent Assistant", shows},
		{"transition_action_agent_not_unattended", "", "the agent Assistant can no longer run from a move (its unattended rule is off)", shows},
		{"assistant_run_timed_out", "", "it was still running after 30 minutes and was stopped", shows},
		{"assistant_run_interrupted", "", "Weaver restarted while it was running", shows},
		{"assistant_run_start_failed", "", "it could not be started", shows},
		{"something_else", "", "it could not be started", shows},
	} {
		e := newRunSvcEnv(t, 2)
		r := e.runningRun()
		var params map[string]string
		if tc.code != "" {
			params = map[string]string{"code": tc.code}
		}
		e.svc.noteFailure(context.Background(), &r, tc.key, params, true)
		if len(e.comments.posted) != 1 {
			t.Fatalf("%s/%s: comments = %d", tc.key, tc.code, e.comments.count())
		}
		wantSuffix := "it failed: " + tc.want + "." + tc.suffix
		if body := e.comments.posted[0].input.Body; !strings.HasSuffix(body, wantSuffix) {
			t.Errorf("%s/%s: body = %q, want suffix %q", tc.key, tc.code, body, wantSuffix)
		}
	}
}

// A run of a prompt alone names no skill, so its note opens with the agent's
// name, and its sentence for a vanished skill is never reached.
func TestAssistantRunEnded_PromptOnlyNoteOpensWithTheAgent(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	r := e.runningRun()
	r.SkillName = nil
	e.svc.noteFailure(context.Background(), &r, "assistant_run_turn_failed", map[string]string{"code": "usage_limit"}, true)
	if len(e.comments.posted) != 1 {
		t.Fatalf("comments = %d", e.comments.count())
	}
	want := "**The Assistant run failed.** Moving this item from Backlog to Triaged started a run in the mover's Assistant chat on this item, and it failed: the assistant's Claude account reached its usage limit. The chat shows how far it got."
	if got := e.comments.posted[0].input.Body; got != want {
		t.Fatalf("body = %q\nwant   %q", got, want)
	}
}

func TestAssistantRunNote_ErrorsAreLoggedAndTheEventStillRecords(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	r := e.runningRun()
	e.comments.err = errors.New("db down")
	e.svc.noteFailure(context.Background(), &r, "assistant_run_interrupted", nil, true)
	if len(e.events.events) != 1 {
		t.Fatalf("events = %d, want 1 despite the comment failing", len(e.events.events))
	}
	if _, ok := e.events.events[0].Metadata["reason_params"]; ok {
		t.Fatal("an empty reason_params was recorded")
	}

	e = newRunSvcEnv(t, 2)
	r = e.runningRun()
	e.events.err = errors.New("db down")
	e.svc.noteFailure(context.Background(), &r, "assistant_run_interrupted", nil, true)
	if e.comments.count() != 1 {
		t.Fatalf("comments = %d, want 1 despite the event failing", e.comments.count())
	}
}

func TestAssistantRunNote_AnActionlessRunRecordsNoActionID(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	r := e.runningRun()
	r.ActionID = nil
	e.svc.noteFailure(context.Background(), &r, "assistant_run_interrupted", nil, true)
	if _, ok := e.events.events[0].Metadata["action_id"]; ok {
		t.Fatalf("metadata = %+v", e.events.events[0].Metadata)
	}
}

func TestAssistantRunNote_NoItemRefSkipsTheCommentOnly(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	e.svc.itemRefs = runItemRefsMock{}
	r := e.runningRun()
	e.svc.noteFailure(context.Background(), &r, "assistant_run_interrupted", nil, true)
	if e.comments.count() != 0 || len(e.events.events) != 1 {
		t.Fatalf("comments %d, events %d", e.comments.count(), len(e.events.events))
	}
}

type runFailingUsers struct{}

func (runFailingUsers) GetByID(context.Context, uuid.UUID) (*model.User, error) {
	return nil, errors.New("db down")
}

func TestAssistantRunNote_NoMoverSkipsTheCommentButKeepsTheEvent(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	e.svc.users = runFailingUsers{}
	r := e.runningRun()
	e.svc.noteFailure(context.Background(), &r, "assistant_run_interrupted", nil, true)
	if e.comments.count() != 0 || len(e.events.events) != 1 {
		t.Fatalf("comments %d, events %d", e.comments.count(), len(e.events.events))
	}
	if a := e.events.events[0].ActorID; a == nil || *a != r.UserID {
		t.Fatalf("actor = %v", a)
	}
}

func TestAssistantRunEnded_ARunTheStoreCannotLoadIsNotNotedAndItsChatStops(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	r := model.AssistantRun{ID: uuid.New()} // not in the store: GetByID is not found
	conv := uuid.New()
	e.svc.RunTurnEnded(context.Background(), r.ID, conv, "usage_limit")
	if e.comments.count() != 0 || len(e.events.events) != 0 {
		t.Fatal("a run the store cannot load was noted")
	}
	if len(e.chats.idled) != 1 {
		t.Fatal("the chat was left running although the run ended")
	}
}

func TestAssistantRunCallRefused_AddsRefusal(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	id := uuid.New()
	ref := model.AssistantRunRefusal{Tool: "delete_item", Reason: "not_allowed", Params: map[string]string{"a": "b"}}
	e.svc.RunCallRefused(context.Background(), id, ref)
	got := e.store.refusals[id]
	if len(got) != 1 || got[0].Tool != "delete_item" || got[0].Params["a"] != "b" {
		t.Fatalf("refusals = %+v", got)
	}
	e.store.refErr = errors.New("db down")
	e.svc.RunCallRefused(context.Background(), id, ref) // logged only
	if len(e.store.refusals[id]) != 1 {
		t.Fatal("a failed AddRefusal recorded")
	}
}

func TestAssistantRunRecover_ReattachesLiveRuns(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	a, b := e.runningRun(), e.runningRun()
	e.chats.live = map[uuid.UUID]bool{*a.ConversationID: true}
	if err := e.svc.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if e.chats.reattached[*a.ConversationID] != a.ID || len(e.chats.reattached) != 1 {
		t.Fatalf("reattached = %v", e.chats.reattached)
	}
	if e.chats.openAtReattach || e.chats.held {
		t.Fatalf("the chats were open before the runs were marked %v, or are held yet %v", e.chats.openAtReattach, e.chats.held)
	}
	if got := e.chats.reattachedRules[*a.ConversationID]; got != assistant.UnattendedStandard {
		t.Fatalf("reattached with rule %q, want %q", got, assistant.UnattendedStandard)
	}
	got := e.endedRuns()
	if len(got) != 1 || got[0].id != b.ID || got[0].state != model.AssistantRunFailed || got[0].reason != "assistant_run_interrupted" {
		t.Fatalf("ended = %+v", got)
	}
	notes := e.notes()
	if len(notes) != 1 || notes[0].run != b.ID || !notes[0].started {
		t.Fatalf("notes = %+v", notes)
	}
}

func TestAssistantRunRecover_AnUnreadableRunnerInterruptsTheRun(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	r := e.runningRun()
	e.chats.liveErr = errors.New("runner down")
	e.chats.live = map[uuid.UUID]bool{*r.ConversationID: true}
	if err := e.svc.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(e.chats.reattached) != 0 || len(e.endedRuns()) != 1 {
		t.Fatalf("reattached %v, ended %+v", e.chats.reattached, e.endedRuns())
	}
}

func TestAssistantRunRecover_ARunWithoutAChatIsInterrupted(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	e.runningRun()
	e.store.running[0].ConversationID = nil
	if err := e.svc.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := e.endedRuns()
	if len(got) != 1 || got[0].reason != "assistant_run_interrupted" {
		t.Fatalf("ended = %+v", got)
	}
}

type runListFails struct{ *runStoreMock }

func (runListFails) ListRunning(context.Context) ([]model.AssistantRun, error) {
	return nil, errors.New("db down")
}

func TestAssistantRunRecover_ListErrorIsReturned(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	e.svc.runs = runListFails{e.store}
	if err := e.svc.Recover(context.Background()); err == nil {
		t.Fatal("Recover hid the list error")
	}
}

func TestAssistantRunPass_AFailedRequeueEndsTheRun(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	a := e.queue(t)
	e.chats.startErrs = map[uuid.UUID]error{a.ID: errAssistantTurnInFlight}
	e.store.reqErr = errors.New("db down")
	e.svc.Pass(context.Background())
	got := e.endedRuns()
	if len(got) != 1 || got[0].queued || got[0].state != model.AssistantRunFailed || got[0].reason != "assistant_run_start_failed" {
		t.Fatalf("ended = %+v", got)
	}
	if n := e.notes(); len(n) != 1 || n[0].started {
		t.Fatalf("notes = %+v", n)
	}
}

// --- server log entries ---

func withRunLog(act *fakeActivity) func(*AssistantRunDeps) {
	return func(d *AssistantRunDeps) { d.Log = act }
}

func TestAssistantRun_RecordsStartedAndFinished(t *testing.T) {
	act := &fakeActivity{}
	e := newRunSvcEnv(t, 2, withRunLog(act))
	r := e.queue(t)
	e.svc.Pass(context.Background())

	started := act.only(t, "assistant_run.started")
	if started.Kind != model.ServerLogKindAction || started.Outcome != model.ServerLogOutcomeOK ||
		started.WorkItemID == nil || *started.WorkItemID != r.WorkItemID ||
		started.UserID == nil || *started.UserID != r.UserID ||
		started.ConversationID == nil || *started.ConversationID != r.WorkItemID || // the mock's chat ID is the item's
		started.Trigger != model.ServerLogTriggerTransition ||
		started.Metadata["run_id"] != r.ID.String() || started.Metadata["skill"] != "triage" {
		t.Fatalf("started = %+v", started)
	}
	if started.NamespaceID != nil || started.NamespaceSlug != "" {
		t.Fatal("a capture site set a namespace")
	}

	// The run is running now (the mock store keeps its queue apart).
	conv := *started.ConversationID
	r.State, r.ConversationID = model.AssistantRunRunning, &conv
	e.store.running = append(e.store.running, r)
	e.svc.RunTurnEnded(context.Background(), r.ID, conv, "")
	fin := act.only(t, "assistant_run.finished")
	if fin.Outcome != model.ServerLogOutcomeOK || fin.ErrorKey != "" || fin.Metadata["result"] != "done" ||
		fin.Metadata["run_id"] != r.ID.String() || fin.Metadata["skill"] != "triage" ||
		fin.ConversationID == nil || *fin.ConversationID != conv || fin.Trigger != model.ServerLogTriggerTransition ||
		fin.WorkItemID == nil || *fin.WorkItemID != r.WorkItemID || fin.UserID == nil || *fin.UserID != r.UserID {
		t.Fatalf("finished = %+v", fin)
	}
}

func TestAssistantRun_FinishedWithoutRunStillRecorded(t *testing.T) {
	act := &fakeActivity{}
	e := newRunSvcEnv(t, 2, withRunLog(act))
	r := e.runningRun()
	e.store.getErr = errors.New("db down")
	e.svc.RunTurnEnded(context.Background(), r.ID, *r.ConversationID, "")

	fin := act.only(t, "assistant_run.finished")
	if fin.Outcome != model.ServerLogOutcomeOK || fin.Metadata["run_id"] != r.ID.String() || fin.Metadata["result"] != "done" ||
		fin.ConversationID == nil || *fin.ConversationID != *r.ConversationID {
		t.Fatalf("finished = %+v", fin)
	}
	if fin.WorkItemID != nil || fin.UserID != nil {
		t.Fatalf("an entry for a run that did not load names its item or user: %+v", fin)
	}
	if got := e.endedRuns(); len(got) != 1 || got[0].state != model.AssistantRunDone {
		t.Fatalf("ended = %+v", got)
	}
	if len(e.chats.idled) != 1 {
		t.Fatal("the chat was not stopped")
	}
	select {
	case <-e.svc.wake:
	default:
		t.Fatal("the dispatcher was not woken")
	}
}

func TestAssistantRun_NoLogLoadsNothingForIt(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	r := e.runningRun()
	e.svc.RunTurnEnded(context.Background(), r.ID, *r.ConversationID, "")
	e.svc.RunCallRefused(context.Background(), r.ID, model.AssistantRunRefusal{Tool: "t", Reason: "r"})
	if e.store.getCalls != 0 {
		t.Fatalf("GetByID calls = %d, want 0: a nil Log must cost no load", e.store.getCalls)
	}
}

func TestAssistantRun_TurnFailureRecordsError(t *testing.T) {
	act := &fakeActivity{}
	e := newRunSvcEnv(t, 2, withRunLog(act))
	r := e.runningRun()
	e.svc.RunTurnEnded(context.Background(), r.ID, *r.ConversationID, "x")

	fin := act.only(t, "assistant_run.finished")
	if fin.Outcome != model.ServerLogOutcomeError || fin.ErrorKey != "assistant_run_turn_failed" ||
		fin.Metadata["code"] != "x" || fin.Metadata["result"] != "failed" || fin.Metadata["run_id"] != r.ID.String() ||
		fin.ConversationID == nil || *fin.ConversationID != *r.ConversationID || fin.Trigger != model.ServerLogTriggerTransition {
		t.Fatalf("finished = %+v", fin)
	}
}

func TestAssistantRun_AlreadyEndedTurnRecordsNothing(t *testing.T) {
	act := &fakeActivity{}
	e := newRunSvcEnv(t, 2, withRunLog(act))
	r := e.runningRun()
	e.store.lost = map[uuid.UUID]bool{r.ID: true}
	e.svc.RunTurnEnded(context.Background(), r.ID, *r.ConversationID, "")
	if got := act.all(); len(got) != 0 {
		t.Fatalf("entries = %+v, want none: this call did not end the run", got)
	}
}

func TestAssistantRun_TimeoutAndInterruptResults(t *testing.T) {
	act := &fakeActivity{}
	e := newRunSvcEnv(t, 2, withRunLog(act))
	conv := uuid.New()
	late := e.now.Add(-31 * time.Minute)
	e.store.running = []model.AssistantRun{{ID: uuid.New(), ConversationID: &conv, WorkItemID: uuid.New(), UserID: uuid.New(),
		SkillName: ptr("triage"), State: model.AssistantRunRunning, StartedAt: &late}}
	e.svc.Pass(context.Background())

	got := act.named("assistant_run.finished")
	if len(got) != 1 || got[0].Metadata["result"] != "timeout" || got[0].Outcome != model.ServerLogOutcomeError ||
		got[0].ErrorKey != assistantRunTimedOut || got[0].Trigger != model.ServerLogTriggerTransition {
		t.Fatalf("timeout entries = %+v", got)
	}
	// The failed action's entry is triggered as the run's end is.
	if got := act.named("transition." + model.TransitionActionRunAgent); len(got) != 1 ||
		got[0].ErrorKey != assistantRunTimedOut || got[0].Trigger != model.ServerLogTriggerTransition {
		t.Fatalf("timeout action entries = %+v", got)
	}

	act2 := &fakeActivity{}
	e2 := newRunSvcEnv(t, 2, withRunLog(act2))
	r := e2.runningRun()
	e2.chats.live = nil
	if err := e2.svc.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	got = act2.named("assistant_run.finished")
	if len(got) != 1 || got[0].Metadata["result"] != "interrupted" || got[0].Trigger != model.ServerLogTriggerStartup ||
		got[0].ErrorKey != assistantRunInterrupted || got[0].Metadata["run_id"] != r.ID.String() {
		t.Fatalf("interrupt entries = %+v", got)
	}
	if got := act2.named("transition." + model.TransitionActionRunAgent); len(got) != 1 ||
		got[0].ErrorKey != assistantRunInterrupted || got[0].Trigger != model.ServerLogTriggerStartup {
		t.Fatalf("interrupt action entries = %+v", got)
	}
}

func TestAssistantRun_EndedBeforeStartRecordsItsState(t *testing.T) {
	act := &fakeActivity{}
	e := newRunSvcEnv(t, 2, withRunLog(act))
	r := e.queue(t)
	e.items.items[r.WorkItemID].Status = "elsewhere" // the item moved on
	e.svc.Pass(context.Background())
	fin := act.only(t, "assistant_run.finished")
	if fin.Metadata["result"] != "cancelled" || fin.ErrorKey != assistantRunItemMoved || fin.Outcome != model.ServerLogOutcomeError ||
		fin.WorkItemID == nil || *fin.WorkItemID != r.WorkItemID {
		t.Fatalf("finished = %+v", fin)
	}
	if len(act.named("assistant_run.started")) != 0 {
		t.Fatal("a run that never started recorded started")
	}
}

func TestAssistantRun_RequeueRecorded(t *testing.T) {
	act := &fakeActivity{}
	e := newRunSvcEnv(t, 2, withRunLog(act))
	r := e.queue(t)
	e.chats.startErrs = map[uuid.UUID]error{r.ID: errAssistantTurnInFlight}
	e.svc.Pass(context.Background())
	rq := act.only(t, "assistant_run.requeued")
	if rq.Outcome != model.ServerLogOutcomeOK || rq.Metadata["run_id"] != r.ID.String() || rq.WorkItemID == nil || *rq.WorkItemID != r.WorkItemID {
		t.Fatalf("requeued = %+v", rq)
	}
	if len(act.named("assistant_run.started")) != 0 {
		t.Fatal("a requeued run recorded started")
	}
}

func TestAssistantRun_CallRefusedRecorded(t *testing.T) {
	act := &fakeActivity{}
	e := newRunSvcEnv(t, 2, withRunLog(act))
	r := e.runningRun()
	e.svc.RunCallRefused(context.Background(), r.ID, model.AssistantRunRefusal{Tool: "delete_item", Reason: "not_allowed", Params: map[string]string{"a": "b"}})
	e.store.refErr = errors.New("db down")
	e.svc.RunCallRefused(context.Background(), r.ID, model.AssistantRunRefusal{Tool: "other", Reason: "not_allowed"})

	got := act.named("assistant_run.call_refused")
	if len(got) != 2 {
		t.Fatalf("entries = %+v, want one per refusal, stored or not", act.all())
	}
	if got[0].Outcome != model.ServerLogOutcomeError || got[0].ErrorKey != "not_allowed" || got[0].Trigger != model.ServerLogTriggerTransition ||
		got[0].Metadata["tool"] != "delete_item" || got[0].Metadata["run_id"] != r.ID.String() || got[0].Metadata["skill"] != "triage" ||
		got[0].WorkItemID == nil || *got[0].WorkItemID != r.WorkItemID || got[0].UserID == nil || *got[0].UserID != r.UserID {
		t.Fatalf("entry = %+v", got[0])
	}
	for k, v := range got[0].Metadata {
		if k != "tool" && k != "run_id" && k != "skill" && k != "agent_id" {
			t.Fatalf("unexpected metadata %q = %v (params and input stay out)", k, v)
		}
	}
}

func TestAssistantRun_CallRefusedWithoutRunStillRecorded(t *testing.T) {
	act := &fakeActivity{}
	e := newRunSvcEnv(t, 2, withRunLog(act))
	id := uuid.New() // no such run: GetByID reports not found
	e.svc.RunCallRefused(context.Background(), id, model.AssistantRunRefusal{Tool: "delete_item", Reason: "not_allowed"})
	got := act.only(t, "assistant_run.call_refused")
	if got.Metadata["run_id"] != id.String() || got.Metadata["tool"] != "delete_item" || got.Trigger != model.ServerLogTriggerTransition ||
		got.WorkItemID != nil || got.UserID != nil || got.Metadata["skill"] != nil {
		t.Fatalf("entry = %+v", got)
	}
}

func TestAssistantRun_FailureAlsoRecordsTransitionEntry(t *testing.T) {
	act := &fakeActivity{}
	e := newRunSvcEnv(t, 2, withRunLog(act))
	r := e.runningRun()
	e.svc.RunTurnEnded(context.Background(), r.ID, *r.ConversationID, "usage_limit")

	tr := act.only(t, "transition.run_agent")
	if tr.Outcome != model.ServerLogOutcomeError || tr.ErrorKey != assistantRunTurnFailed || tr.Trigger != model.ServerLogTriggerTransition ||
		tr.WorkItemID == nil || *tr.WorkItemID != r.WorkItemID || tr.Metadata["run_id"] != r.ID.String() ||
		tr.Metadata["from"] != "backlog" || tr.Metadata["to"] != "triaged" || tr.Metadata["action_number"] != 2 {
		t.Fatalf("entry = %+v", tr)
	}
	if tr.ActorType != model.ServerLogActorUser || tr.UserID == nil || *tr.UserID != r.UserID {
		t.Fatalf("actor = %+v", tr)
	}
}

func TestAssistantRun_FailureEntriesNeverCarryParams(t *testing.T) {
	act := &fakeActivity{}
	e := newRunSvcEnv(t, 2, withRunLog(act))
	r := e.runningRun()
	e.svc.noteFailure(context.Background(), &r, "assistant_skill_unknown", map[string]string{"name": "/SECRET skill text"}, true)
	tr := act.only(t, "transition.run_agent")
	if tr.ErrorKey != "assistant_skill_unknown" {
		t.Fatalf("entry = %+v", tr)
	}
	assertEntryHasNoText(t, tr, "SECRET skill text")
	if params, _ := e.events.events[0].Metadata["reason_params"].(map[string]string); params["name"] != "/SECRET skill text" {
		t.Fatalf("the item event lost its params: %+v", e.events.events[0].Metadata)
	}

	// A refusal's params stay out as well.
	e.svc.RunCallRefused(context.Background(), r.ID, model.AssistantRunRefusal{Tool: "t", Reason: "r", Params: map[string]string{"x": "SECRET refusal text"}})
	assertEntryHasNoText(t, act.only(t, "assistant_run.call_refused"), "SECRET refusal text")
}

func TestAssistantRunEnqueue_PromptOnly(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	in := e.enqueueIn("  /triage now ")
	in.Action.SkillName = nil
	if _, _, err := e.svc.Enqueue(context.Background(), runAdminInfo(), in); err != nil {
		t.Fatal(err)
	}
	if len(e.store.enqueued) != 1 {
		t.Fatalf("enqueued %d runs", len(e.store.enqueued))
	}
	r := e.store.enqueued[0]
	if r.Message != "/triage now" || r.SkillName != nil || r.AgentID != *in.Action.AgentID || r.AgentName != "Assistant" {
		t.Fatalf("stored run = %+v", r)
	}
	if len(e.skills.finds) != 0 {
		t.Fatalf("a prompt-only run looked up a skill: %+v", e.skills.finds)
	}
}

func TestAssistantRunEnqueue_PromptOnlyAtTheLimit(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	in := e.enqueueIn(strings.Repeat("x", assistantMaxText+1))
	in.Action.SkillName = nil
	_, _, err := e.svc.Enqueue(context.Background(), runAdminInfo(), in)
	runWantKey(t, err, "transition_action_prompt_too_large")
	in.Extra = strings.Repeat("x", assistantMaxText)
	if _, _, err := e.svc.Enqueue(context.Background(), runAdminInfo(), in); err != nil {
		t.Fatal(err)
	}
}

func TestAssistantRunEnqueue_AgentRefusals(t *testing.T) {
	cases := []struct {
		name       string
		setup      func(e *runSvcEnv, in *AssistantRunEnqueue)
		key        string
		wantParams map[string]string
	}{
		{"no agent id", func(_ *runSvcEnv, in *AssistantRunEnqueue) { in.Action.AgentID = nil },
			"transition_action_agent_unknown", map[string]string{"agent": "assistant"}},
		{"agent deleted", func(e *runSvcEnv, _ *AssistantRunEnqueue) {
			d := e.now
			e.agents.agents[0].DeletedAt = &d
		}, "transition_action_agent_unknown", map[string]string{"agent": "assistant"}},
		{"agent off", func(e *runSvcEnv, _ *AssistantRunEnqueue) { e.setRule("assistant", assistant.UnattendedOff) },
			"transition_action_agent_not_unattended", map[string]string{"agent": "assistant"}},
		{"no skill and a blank prompt", func(_ *runSvcEnv, in *AssistantRunEnqueue) {
			in.Action.SkillName, in.Extra = nil, " \n "
		}, "transition_action_prompt_empty", nil},
		{"an empty skill name and a blank prompt", func(_ *runSvcEnv, in *AssistantRunEnqueue) {
			empty := ""
			in.Action.SkillName, in.Extra = &empty, ""
		}, "transition_action_prompt_empty", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newRunSvcEnv(t, 2)
			in := e.enqueueIn("")
			tc.setup(e, &in)
			_, _, err := e.svc.Enqueue(context.Background(), runAdminInfo(), in)
			runWantKey(t, err, tc.key)
			if !errors.Is(err, model.ErrValidation) {
				t.Fatalf("err %v is not a validation error", err)
			}
			if _, params := model.ErrorKey(err); len(params) != len(tc.wantParams) || params["agent"] != tc.wantParams["agent"] {
				t.Fatalf("params = %v, want %v", params, tc.wantParams)
			}
			if len(e.store.enqueued) != 0 {
				t.Fatal("a refused enqueue stored a run")
			}
		})
	}
}

// An agent whose tool set the assistant container lacks exists: the move is
// refused with the tool-set key, not the key that says the agent is gone.
func TestAssistantRunEnqueue_ToolSetUnknownIsRefusedWithItsOwnKey(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	e.agents.err = errAssistantToolSetUnknown
	_, _, err := e.svc.Enqueue(context.Background(), runAdminInfo(), e.enqueueIn(""))
	runWantKey(t, err, "assistant_toolset_unknown")
	if !errors.Is(err, model.ErrConflict) {
		t.Fatalf("err %v is not a conflict", err)
	}
	if len(e.store.enqueued) != 0 {
		t.Fatal("a refused enqueue stored a run")
	}
}

// A run queued before the container lost its agent's tool set ends at its
// start with the tool-set key, and its note does not say the agent is gone.
func TestAssistantRun_ToolSetUnknownFailsAtStartWithItsOwnKey(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	r := e.queue(t)
	e.agents.err = errAssistantToolSetUnknown
	e.svc.Pass(context.Background())
	got := e.endedRuns()
	if len(got) != 1 || got[0].id != r.ID || !got[0].queued || got[0].state != model.AssistantRunFailed || got[0].reason != "assistant_toolset_unknown" {
		t.Fatalf("ended = %+v", got)
	}
	if n := e.notes(); len(n) != 1 || n[0].key != "assistant_toolset_unknown" || n[0].started {
		t.Fatalf("notes = %+v", n)
	}
	if len(e.comments.posted) != 1 {
		t.Fatalf("comments = %d, want the failure note", len(e.comments.posted))
	}
	if body := e.comments.posted[0].input.Body; strings.Contains(body, "no longer exists") {
		t.Fatalf("the note says the agent is gone: %q", body)
	}
	if len(e.chats.ensured) != 0 || len(e.store.marked) != 0 || len(e.chats.started) != 0 {
		t.Fatalf("the run went on: ensured %v, marked %v, started %v", e.chats.ensured, e.store.marked, e.chats.started)
	}
}

// A run whose agent was turned off or deleted while it queued fails at its
// start: it opens no chat, is marked running by no one and sends nothing.
func TestAssistantRun_AgentTurnedOffFailsAtStart(t *testing.T) {
	for _, tc := range []struct {
		name, key string
		setup     func(e *runSvcEnv)
	}{
		{"off", "transition_action_agent_not_unattended", func(e *runSvcEnv) { e.setRule("assistant", assistant.UnattendedOff) }},
		{"deleted", "transition_action_agent_unknown", func(e *runSvcEnv) {
			d := e.now
			e.agents.agents[0].DeletedAt = &d
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newRunSvcEnv(t, 2)
			r := e.queue(t)
			tc.setup(e)
			e.svc.Pass(context.Background())
			got := e.endedRuns()
			if len(got) != 1 || got[0].id != r.ID || !got[0].queued || got[0].state != model.AssistantRunFailed ||
				got[0].reason != tc.key || got[0].params["agent"] != "Assistant" {
				t.Fatalf("ended = %+v", got)
			}
			if n := e.notes(); len(n) != 1 || n[0].key != tc.key || n[0].params["agent"] != "Assistant" || n[0].started {
				t.Fatalf("notes = %+v", n)
			}
			if len(e.comments.posted) != 1 {
				t.Fatalf("comments = %d, want the failure note", len(e.comments.posted))
			}
			if len(e.chats.ensured) != 0 || len(e.store.marked) != 0 || len(e.chats.started) != 0 {
				t.Fatalf("the run went on: ensured %v, marked %v, started %v", e.chats.ensured, e.store.marked, e.chats.started)
			}
		})
	}
}

func TestAssistantRun_AnAgentLookupErrorLeavesTheRunQueued(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	e.queue(t)
	e.agents.err = errors.New("db down")
	e.svc.Pass(context.Background())
	if len(e.endedRuns()) != 0 || len(e.store.events) != 0 || len(e.chats.started) != 0 || len(e.chats.ensured) != 0 {
		t.Fatal("a transient agent lookup error touched the run")
	}
}

func TestAssistantRun_StartRecordsTheRuleAndSendsIt(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	reader := e.agentNamed("reader-bot")
	r := e.queueFor(t, reader, uuid.Nil, uuid.Nil)
	e.svc.Pass(context.Background())
	if got := e.store.rules[r.ID]; got != assistant.UnattendedReadOnly {
		t.Fatalf("marked running with rule %q, want read_only", got)
	}
	if len(e.chats.ensured) != 1 || e.chats.ensured[0] != reader.ID {
		t.Fatalf("EnsureRunChat agents = %v, want %v", e.chats.ensured, reader.ID)
	}
	if len(e.chats.started) != 1 {
		t.Fatalf("started = %+v", e.chats.started)
	}
	turn := e.chats.started[0]
	if turn.Rule != assistant.UnattendedReadOnly || turn.SkillName == nil || *turn.SkillName != "triage" {
		t.Fatalf("turn rule %q skill %v", turn.Rule, turn.SkillName)
	}
}

// The rule a run starts with is its agent's as it is when the run starts, not
// when the move queued it.
func TestAssistantRun_StartUsesTheRuleOfTheMomentOfStart(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	r := e.queue(t) // queued while the Assistant was standard
	e.setRule("assistant", assistant.UnattendedReadOnly)
	e.svc.Pass(context.Background())
	if got := e.store.rules[r.ID]; got != assistant.UnattendedReadOnly {
		t.Fatalf("marked with rule %q, want read_only", got)
	}
}

func TestAssistantRun_TwoAgentsOnOneItemDontWait(t *testing.T) {
	e := newRunSvcEnv(t, 3)
	item, user := uuid.New(), uuid.New()
	assistantRun := e.queueFor(t, e.assistantAgent(), item, user)
	reader := e.agentNamed("reader-bot")
	// Agent A's run on the item is running; B's run on it starts anyway.
	start := e.now.Add(-time.Minute)
	e.store.queued = nil
	e.store.running = []model.AssistantRun{{ID: assistantRun.ID, WorkItemID: item, UserID: user,
		AgentID: assistantRun.AgentID, StartedAt: &start}}
	b := e.queueFor(t, reader, item, user)
	a2 := e.queueFor(t, e.assistantAgent(), item, user)
	e.svc.Pass(context.Background())
	if len(e.chats.started) != 1 || e.chats.started[0].RunID != b.ID {
		t.Fatalf("started = %+v, want only agent B's run", e.chats.started)
	}
	if _, waiting := e.store.marked[a2.ID]; waiting {
		t.Fatal("a second run of agent A did not wait for the first")
	}
}

func TestAssistantRun_PromptOnlyTextIsNotASkill(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	r := e.queue(t)
	r.SkillName, r.Message = nil, "/nope go"
	e.store.queued[len(e.store.queued)-1] = r
	e.svc.Pass(context.Background())
	if len(e.chats.started) != 1 {
		t.Fatalf("started = %+v, ended = %+v", e.chats.started, e.endedRuns())
	}
	turn := e.chats.started[0]
	if turn.SkillName != nil || turn.Text != "/nope go" {
		t.Fatalf("turn = %+v", turn)
	}
	if len(e.skills.finds) != 0 || len(e.endedRuns()) != 0 {
		t.Fatalf("a skill was looked up (%+v) or the run ended (%+v)", e.skills.finds, e.endedRuns())
	}
}

func TestAssistantRunRecover_ReattachesWithTheRecordedRule(t *testing.T) {
	e := newRunSvcEnv(t, 2)
	e.setRule("assistant", assistant.UnattendedStandard)
	r := e.runningRun()
	e.store.running[0].UnattendedRule = assistant.UnattendedReadOnly
	e.chats.live = map[uuid.UUID]bool{*r.ConversationID: true}
	if err := e.svc.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := e.chats.reattachedRules[*r.ConversationID]; got != assistant.UnattendedReadOnly {
		t.Fatalf("reattached with rule %q, want the recorded read_only", got)
	}
}

func TestAssistantRun_EntriesCarryTheAgentAndSkillOnlyWhenThereIsOne(t *testing.T) {
	act := &fakeActivity{}
	e := newRunSvcEnv(t, 2, withRunLog(act))
	r := e.queue(t)
	e.svc.Pass(context.Background())
	started := act.only(t, "assistant_run.started")
	if started.Metadata["agent_id"] != r.AgentID.String() || started.Metadata["skill"] != "triage" {
		t.Fatalf("metadata = %+v", started.Metadata)
	}

	act = &fakeActivity{}
	e = newRunSvcEnv(t, 2, withRunLog(act))
	r = e.queue(t)
	r.SkillName, r.Message = nil, "go"
	e.store.queued[0] = r
	e.svc.Pass(context.Background())
	started = act.only(t, "assistant_run.started")
	if _, ok := started.Metadata["skill"]; ok || started.Metadata["agent_id"] != r.AgentID.String() {
		t.Fatalf("a prompt-only run's metadata = %+v", started.Metadata)
	}
}
