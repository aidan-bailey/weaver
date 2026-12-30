package handler

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/assistant"
	"github.com/aidan-bailey/weaver/internal/crypto"
	"github.com/aidan-bailey/weaver/internal/loom"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
	"github.com/aidan-bailey/weaver/internal/storage"
)

// --- fakes (the handler tests run the real service over these) ---

type ashSessions struct {
	rows     map[uuid.UUID]*model.LoomSession
	repoName *string

	requestCloseSkips []bool // the skipWrapUp argument of each RequestClose call, in order

	// ActiveAcross records its arguments and returns acrossRows.
	acrossRows    []model.ActiveLoomSession
	acrossHasMore bool
	acrossCalls   int
	acrossIDs     []uuid.UUID
	acrossCursor  *uuid.UUID
	acrossLimit   int
	needsYou      []model.NeedsYouLoomSession
	mine          []model.NeedsYouLoomSession

	// LatestAcross records its arguments and returns latestRows.
	latestRows    []model.ActiveLoomSession
	latestHasMore bool
	latestCalls   int
	latestIDs     []uuid.UUID
	latestCursor  *uuid.UUID
	latestLimit   int

	// SetLanded and SetPushed return these, writing nothing, when set.
	setLandedErr error
	setPushedErr error
}

func (f *ashSessions) Create(_ context.Context, s *model.LoomSession) error {
	for _, r := range f.rows {
		if r.WorkItemID == s.WorkItemID && r.EndedAt == nil {
			return model.ErrConflict
		}
	}
	s.CreatedAt, s.UpdatedAt = time.Now().UTC(), time.Now().UTC()
	cp := *s
	f.rows[s.ID] = &cp
	return nil
}
func (f *ashSessions) SetAPIKey(_ context.Context, id, k uuid.UUID) error {
	f.rows[id].APIKeyID = &k
	return nil
}
func (f *ashSessions) SetLoomSessionID(_ context.Context, id uuid.UUID, l int64) error {
	f.rows[id].LoomSessionID = &l
	return nil
}
func (f *ashSessions) UpdateState(_ context.Context, id uuid.UUID, st model.LoomSessionState, at time.Time) error {
	f.rows[id].Status, f.rows[id].SyncedAt = st.Status, &at
	return nil
}
func (f *ashSessions) SetSyncError(context.Context, uuid.UUID, string, time.Time) error { return nil }
func (f *ashSessions) SetUsage(_ context.Context, id uuid.UUID, u *model.LoomSessionUsage) error {
	if r := f.rows[id]; r.EndedAt == nil {
		r.Usage = u
	}
	return nil
}
func (f *ashSessions) SetBranch(_ context.Context, id uuid.UUID, branch string) error {
	if r := f.rows[id]; r.Branch == nil {
		r.Branch = &branch
	}
	return nil
}
func (f *ashSessions) SetWhereabouts(_ context.Context, id uuid.UUID, _ model.LoomWhereaboutsRead, _ time.Time) (*model.LoomSessionWhereabouts, error) {
	r := f.rows[id]
	if r == nil || r.EndedAt != nil {
		return nil, nil
	}
	got := r.LoomSessionWhereabouts
	return &got, nil
}
func (f *ashSessions) SetLanded(_ context.Context, id uuid.UUID, base, head string, at time.Time) error {
	if f.setLandedErr != nil {
		return f.setLandedErr
	}
	if r := f.rows[id]; r != nil && r.EndedAt == nil {
		r.LandedBase, r.LandedHead, r.LandedAt = &base, &head, &at
	}
	return nil
}
func (f *ashSessions) SetPushed(_ context.Context, id uuid.UUID, at time.Time) error {
	if f.setPushedErr != nil {
		return f.setPushedErr
	}
	if r := f.rows[id]; r != nil && r.EndedAt == nil {
		r.PushedAt, r.PushedHead = &at, nil
	}
	return nil
}
func (f *ashSessions) End(_ context.Context, id uuid.UUID, at time.Time) error {
	f.rows[id].EndedAt = &at
	return nil
}
func (f *ashSessions) Delete(_ context.Context, id uuid.UUID) error { delete(f.rows, id); return nil }
func (f *ashSessions) LatestForItem(_ context.Context, itemID uuid.UUID) (*model.LoomSession, error) {
	for _, r := range f.rows {
		if r.WorkItemID == itemID {
			cp := *r
			return &cp, nil
		}
	}
	return nil, model.ErrNotFound
}
func (f *ashSessions) ActiveAcross(_ context.Context, ids []uuid.UUID, cursor *uuid.UUID, limit int) ([]model.ActiveLoomSession, bool, error) {
	f.acrossCalls++
	f.acrossIDs, f.acrossCursor, f.acrossLimit = ids, cursor, limit
	return f.acrossRows, f.acrossHasMore, nil
}
func (f *ashSessions) LatestAcross(_ context.Context, ids []uuid.UUID, cursor *uuid.UUID, limit int) ([]model.ActiveLoomSession, bool, error) {
	f.latestCalls++
	f.latestIDs, f.latestCursor, f.latestLimit = ids, cursor, limit
	return f.latestRows, f.latestHasMore, nil
}
func (f *ashSessions) NeedsYouForUser(context.Context, uuid.UUID) ([]model.NeedsYouLoomSession, error) {
	return f.needsYou, nil
}
func (f *ashSessions) ActiveForUser(context.Context, uuid.UUID) ([]model.NeedsYouLoomSession, error) {
	return f.mine, nil
}
func (f *ashSessions) ListActive(context.Context) ([]model.LoomSession, error) {
	var out []model.LoomSession
	for _, r := range f.rows {
		if r.EndedAt == nil {
			out = append(out, *r)
		}
	}
	return out, nil
}
func (f *ashSessions) ActiveForProject(context.Context, uuid.UUID) ([]model.ActiveLoomSession, error) {
	var out []model.ActiveLoomSession
	for _, r := range f.rows {
		if r.EndedAt == nil {
			out = append(out, model.ActiveLoomSession{LoomSession: *r, ItemNumber: 23, ItemTitle: "Fix login redirect", RepoName: f.repoName})
		}
	}
	return out, nil
}
func (f *ashSessions) LatestForProject(context.Context, uuid.UUID) ([]model.LoomSession, error) {
	var out []model.LoomSession
	for _, r := range f.rows {
		out = append(out, *r)
	}
	return out, nil
}

func (f *ashSessions) RequestClose(_ context.Context, id, by uuid.UUID, at time.Time, _ *string, skipWrapUp bool) error {
	f.requestCloseSkips = append(f.requestCloseSkips, skipWrapUp)
	r := f.rows[id]
	step := model.LoomCloseStepWrappingUp
	r.CloseRequestedAt, r.CloseRequestedBy, r.CloseStep = &at, &by, &step
	r.CloseError, r.CloseSkipJobs, r.CloseSkipWrapUp = nil, false, skipWrapUp
	return nil
}
func (f *ashSessions) SetWrapUpSent(_ context.Context, id uuid.UUID, sentAt time.Time, since string, _ time.Time) error {
	f.rows[id].CloseWrapUpSentAt = &sentAt
	if since != "" {
		f.rows[id].CloseWrapUpSince = &since
	}
	return nil
}
func (f *ashSessions) SetClosePromptSent(context.Context, uuid.UUID, time.Time, string, time.Time) error {
	return nil
}
func (f *ashSessions) SetCloseSkipWrapUp(_ context.Context, id uuid.UUID, _ time.Time) error {
	f.rows[id].CloseSkipWrapUp = true
	return nil
}
func (f *ashSessions) SetCloseStep(_ context.Context, id uuid.UUID, step string, _ time.Time) error {
	f.rows[id].CloseStep = &step
	return nil
}
func (f *ashSessions) SetCloseError(context.Context, uuid.UUID, string, time.Time) error { return nil }
func (f *ashSessions) SetCloseSkipJobs(_ context.Context, id uuid.UUID, _ time.Time) error {
	f.rows[id].CloseSkipJobs = true
	return nil
}
func (f *ashSessions) FailClose(context.Context, uuid.UUID, string, time.Time) error { return nil }
func (f *ashSessions) SetArchived(context.Context, uuid.UUID, *string, *int64, time.Time) error {
	return nil
}
func (f *ashSessions) EndClose(context.Context, uuid.UUID, string, *string, time.Time) error {
	return nil
}
func (f *ashSessions) EndGone(context.Context, uuid.UUID, time.Time) error          { return nil }
func (f *ashSessions) AddPendingKey(context.Context, uuid.UUID, uuid.UUID) error    { return nil }
func (f *ashSessions) ClearPendingKeys(context.Context, uuid.UUID) error            { return nil }
func (f *ashSessions) RemovePendingKey(context.Context, uuid.UUID, uuid.UUID) error { return nil }
func (f *ashSessions) LoomSessionIDHeld(context.Context, int64, uuid.UUID) (bool, error) {
	return false, nil
}
func (f *ashSessions) GetForItem(_ context.Context, id, itemID uuid.UUID) (*model.LoomSession, error) {
	if r, ok := f.rows[id]; ok && r.WorkItemID == itemID {
		cp := *r
		return &cp, nil
	}
	return nil, model.ErrNotFound
}
func (f *ashSessions) ListArchivedForItem(_ context.Context, itemID uuid.UUID) ([]model.LoomSession, error) {
	var out []model.LoomSession
	for _, r := range f.rows {
		if r.WorkItemID == itemID && r.ArchivedAt != nil {
			out = append(out, *r)
		}
	}
	return out, nil
}

func (f *ashSessions) ListBranchedForItem(context.Context, uuid.UUID) ([]model.LoomSession, error) {
	return nil, nil
}

// ashChats is the chat index fake, keyed by session row.
type ashChats struct {
	rows map[uuid.UUID][]model.LoomSessionChat
}

func (f *ashChats) Upsert(_ context.Context, c *model.LoomSessionChat) error {
	f.rows[c.LoomSessionRowID] = append(f.rows[c.LoomSessionRowID], *c)
	return nil
}
func (f *ashChats) ListBySession(_ context.Context, rowID uuid.UUID) ([]model.LoomSessionChat, error) {
	return f.rows[rowID], nil
}
func (f *ashChats) Get(_ context.Context, rowID, chatID uuid.UUID) (*model.LoomSessionChat, error) {
	for _, c := range f.rows[rowID] {
		if c.ID == chatID {
			return &c, nil
		}
	}
	return nil, model.ErrNotFound
}

// ashDocuments is the stored-document repository fake. It answers in the
// real queries' order: the item's sessions newest first, then design before
// plan, newest flow stamp first (none last), then path.
type ashDocuments struct {
	rows     []model.LoomSessionDocument
	sessions *ashSessions
	listErr  error // what ListForItem answers instead of the rows
}

func (f *ashDocuments) Upsert(_ context.Context, d *model.LoomSessionDocument) error {
	for i := range f.rows {
		if f.rows[i].LoomSessionRowID == d.LoomSessionRowID && f.rows[i].Kind == d.Kind && f.rows[i].Path == d.Path {
			d.ID = f.rows[i].ID
			f.rows[i] = *d
			return nil
		}
	}
	if d.ID == uuid.Nil {
		d.ID = uuid.New()
	}
	f.rows = append(f.rows, *d)
	return nil
}

func (f *ashDocuments) ListBySession(_ context.Context, rowID uuid.UUID) ([]model.LoomSessionDocument, error) {
	var out []model.LoomSessionDocument
	for _, d := range f.rows {
		if d.LoomSessionRowID == rowID {
			out = append(out, d)
		}
	}
	return out, nil
}

func (f *ashDocuments) ListForItem(_ context.Context, itemID uuid.UUID) ([]model.LoomSessionDocument, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	var out []model.LoomSessionDocument
	for _, d := range f.rows {
		if s := f.sessions.rows[d.LoomSessionRowID]; s != nil && s.WorkItemID == itemID {
			out = append(out, d)
		}
	}
	created := func(d model.LoomSessionDocument) time.Time { return f.sessions.rows[d.LoomSessionRowID].CreatedAt }
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if !created(a).Equal(created(b)) {
			return created(a).After(created(b))
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		switch {
		case a.LoomUpdatedAt == nil && b.LoomUpdatedAt != nil:
			return false
		case a.LoomUpdatedAt != nil && b.LoomUpdatedAt == nil:
			return true
		case a.LoomUpdatedAt != nil && !a.LoomUpdatedAt.Equal(*b.LoomUpdatedAt):
			return a.LoomUpdatedAt.After(*b.LoomUpdatedAt)
		}
		return a.Path < b.Path
	})
	return out, nil
}

func (f *ashDocuments) GetForItem(_ context.Context, id, itemID uuid.UUID) (*model.LoomSessionDocument, error) {
	for _, d := range f.rows {
		if s := f.sessions.rows[d.LoomSessionRowID]; d.ID == id && s != nil && s.WorkItemID == itemID {
			return &d, nil
		}
	}
	return nil, model.ErrNotFound
}

// ashStorage is the archive object store fake.
type ashStorage struct{ objects map[string][]byte }

func (f *ashStorage) Put(_ context.Context, key string, r io.Reader, _ int64, _ string) (*storage.ObjectInfo, error) {
	b, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	f.objects[key] = b
	return &storage.ObjectInfo{Key: key, Size: int64(len(b))}, nil
}
func (f *ashStorage) Get(_ context.Context, key string) (io.ReadCloser, *storage.ObjectInfo, error) {
	b, ok := f.objects[key]
	if !ok {
		return nil, nil, errors.New("no such object")
	}
	return io.NopCloser(bytes.NewReader(b)), &storage.ObjectInfo{Key: key, Size: int64(len(b))}, nil
}

type ashProjects struct{ p *model.Project }

func (f ashProjects) GetByKey(_ context.Context, key string) (*model.Project, error) {
	if key == f.p.Key {
		return f.p, nil
	}
	return nil, model.ErrNotFound
}

type ashMembers struct{ roles map[uuid.UUID]string }

func (f ashMembers) GetByProjectAndUser(_ context.Context, pid, uid uuid.UUID) (*model.ProjectMember, error) {
	if r, ok := f.roles[uid]; ok {
		return &model.ProjectMember{ProjectID: pid, UserID: uid, Role: r}, nil
	}
	return nil, model.ErrNotFound
}

type ashItems struct{ it *model.WorkItem }

func (f ashItems) GetByProjectAndNumber(_ context.Context, _ uuid.UUID, n int) (*model.WorkItem, error) {
	if n == f.it.ItemNumber {
		return f.it, nil
	}
	return nil, model.ErrNotFound
}

type ashLinks struct{ links []model.WorkItemSourceRepo }

func (f *ashLinks) ListByWorkItem(context.Context, uuid.UUID, uuid.UUID) ([]model.WorkItemSourceRepo, error) {
	return f.links, nil
}

// ashHome is the project's home repository: nil is none set.
type ashHome struct{ repo *model.SourceRepo }

func (f *ashHome) HomeRepo(context.Context, uuid.UUID) (*model.SourceRepo, error) {
	if f.repo == nil {
		return nil, model.ErrNotFound
	}
	r := *f.repo
	return &r, nil
}

type ashNS struct{}

func (ashNS) ResolveNamespacesByIDs(_ context.Context, ids []uuid.UUID) (map[uuid.UUID]model.ProjectNamespaceInfo, error) {
	return map[uuid.UUID]model.ProjectNamespaceInfo{ids[0]: {NamespaceSlug: "acme"}}, nil
}

type ashNamespaces struct{ ns *model.Namespace }

func (f ashNamespaces) GetBySlug(_ context.Context, slug string) (*model.Namespace, error) {
	if slug == f.ns.Slug {
		return f.ns, nil
	}
	return nil, model.ErrNotFound
}

type ashNSMembers struct{ roles map[uuid.UUID]string }

func (f ashNSMembers) GetByNamespaceAndUser(_ context.Context, nsID, uid uuid.UUID) (*model.NamespaceMember, error) {
	if r, ok := f.roles[uid]; ok {
		return &model.NamespaceMember{NamespaceID: nsID, UserID: uid, Role: r}, nil
	}
	return nil, model.ErrNotFound
}

type ashUsers struct{ u *model.User }

func (f ashUsers) GetByEmail(_ context.Context, email string) (*model.User, error) {
	if email == f.u.Email {
		return f.u, nil
	}
	return nil, model.ErrNotFound
}

// ashKeys mints keys and counts them in *minted (when set).
type ashKeys struct{ minted *int }

func (k ashKeys) CreateAPIKey(_ context.Context, uid uuid.UUID, name string, perms []string, exp *time.Time) (*model.APIKey, string, error) {
	if k.minted != nil {
		*k.minted++
	}
	return &model.APIKey{ID: uuid.New(), UserID: &uid, Name: name}, "wvk_secret", nil
}
func (ashKeys) DeleteByID(context.Context, uuid.UUID) error { return nil }

type ashLoom struct {
	sessionRaw  string
	since       string // the since loom's session read carries
	label       string // the label loom's session read carries
	sessionErr  error
	answerErr   error
	turnsQuery  url.Values
	turnsErr    error
	mockupRaw   string
	mockupErr   error
	diffRaw     string
	diffErr     error
	diffAgainst string // the against of the last Diff call
	diffCalls   int
	docRaw      string
	docErr      error
	docArgs     []string // plan + "|" + doc per FlowDoc call
	jobLogRaw   string
	jobLogErr   error
	jobLogJob   int64
	jobLogAfter string
	jobLogCalls int
	landRaw     string
	landErr     error
	landHeads   []string
	pushCalls   int
	pushErr     error
	pushRaw     string
	launch      loom.LaunchDefaults
	launchErr   error
	created     []loom.CreateRequest

	// sends, the interrupt and a cancel
	sentText     []string // the text of each SendMessage call
	sentMode     []string // the mode of each SendMessage call
	sendID       string
	sendErr      error
	interrupts   int
	interrupted  bool
	interruptErr error
	cancelled    []string
	cancelErr    error
	calls        []string // SendMessage, Session, Interrupt and CancelMessage in call order

	commandsRaw   string
	commandsErr   error
	commandsAsked []int64 // the session of each Commands call
}

func (f *ashLoom) Commands(_ context.Context, id int64) (json.RawMessage, error) {
	f.commandsAsked = append(f.commandsAsked, id)
	if f.commandsErr != nil {
		return nil, f.commandsErr
	}
	return json.RawMessage(f.commandsRaw), nil
}

func (f *ashLoom) Workspaces(context.Context) ([]loom.Workspace, error) {
	return []loom.Workspace{{Name: "weaver", Label: "Weaver"}}, nil
}
func (f *ashLoom) LaunchDefaults(context.Context, string) (loom.LaunchDefaults, error) {
	return f.launch, f.launchErr
}
func (f *ashLoom) Create(_ context.Context, req loom.CreateRequest) (int64, error) {
	f.created = append(f.created, req)
	return 42, nil
}
func (f *ashLoom) Session(context.Context, int64) (json.RawMessage, loom.SessionState, error) {
	f.calls = append(f.calls, "Session")
	if f.sessionErr != nil {
		return nil, loom.SessionState{}, f.sessionErr
	}
	return json.RawMessage(f.sessionRaw), loom.SessionState{Status: "Running", Group: "working", Since: f.since, Label: f.label}, nil
}
func (f *ashLoom) Turns(_ context.Context, _ int64, q url.Values) (json.RawMessage, error) {
	f.turnsQuery = q
	if f.turnsErr != nil {
		return nil, f.turnsErr
	}
	return json.RawMessage(`{"turns":[{"id":1}],"earlier":null}`), nil
}
func (f *ashLoom) Mockup(context.Context, int64) (json.RawMessage, error) {
	if f.mockupErr != nil {
		return nil, f.mockupErr
	}
	return json.RawMessage(f.mockupRaw), nil
}
func (f *ashLoom) Diff(_ context.Context, _ int64, against string) (json.RawMessage, error) {
	f.diffCalls++
	f.diffAgainst = against
	if f.diffErr != nil {
		return nil, f.diffErr
	}
	// A test that forgot to set a diff fails here, not on an empty body.
	if f.diffRaw == "" {
		return nil, errors.New("ashLoom: no diff set")
	}
	return json.RawMessage(f.diffRaw), nil
}
func (f *ashLoom) FlowDoc(_ context.Context, _ int64, plan, doc string) (json.RawMessage, error) {
	f.docArgs = append(f.docArgs, plan+"|"+doc)
	if f.docErr != nil {
		return nil, f.docErr
	}
	return json.RawMessage(f.docRaw), nil
}
func (f *ashLoom) JobLog(_ context.Context, _ int64, job int64, after string) (json.RawMessage, error) {
	f.jobLogJob, f.jobLogAfter = job, after
	f.jobLogCalls++
	if f.jobLogErr != nil {
		return nil, f.jobLogErr
	}
	return json.RawMessage(f.jobLogRaw), nil
}
func (f *ashLoom) Land(_ context.Context, _ int64, head string) (json.RawMessage, error) {
	f.landHeads = append(f.landHeads, head)
	if f.landErr != nil {
		return nil, f.landErr
	}
	return json.RawMessage(f.landRaw), nil
}
func (f *ashLoom) Push(context.Context, int64) (json.RawMessage, error) {
	f.pushCalls++
	if f.pushErr != nil {
		return nil, f.pushErr
	}
	return json.RawMessage(f.pushRaw), nil
}
func (f *ashLoom) Send(context.Context, int64, json.RawMessage) error { return nil }
func (f *ashLoom) SendMessage(_ context.Context, _ int64, text, mode string) (string, error) {
	f.calls = append(f.calls, "SendMessage")
	f.sentText, f.sentMode = append(f.sentText, text), append(f.sentMode, mode)
	return f.sendID, f.sendErr
}
func (f *ashLoom) Interrupt(context.Context, int64) (bool, error) {
	f.calls = append(f.calls, "Interrupt")
	f.interrupts++
	return f.interrupted, f.interruptErr
}
func (f *ashLoom) CancelMessage(_ context.Context, _ int64, msg string) error {
	f.calls = append(f.calls, "CancelMessage")
	f.cancelled = append(f.cancelled, msg)
	return f.cancelErr
}
func (f *ashLoom) Answer(context.Context, int64, string, json.RawMessage) error { return f.answerErr }
func (f *ashLoom) Kill(context.Context, int64) error                            { return nil }
func (f *ashLoom) Pause(context.Context, int64) error                           { return nil }
func (f *ashLoom) Chats(context.Context, int64) (loom.Chats, error)             { return loom.Chats{}, nil }
func (f *ashLoom) ChatTurns(context.Context, int64, string, string, string) (loom.ChatPage, error) {
	return loom.ChatPage{}, nil
}
func (f *ashLoom) FindSessions(context.Context, string, string) ([]loom.FoundSession, error) {
	return nil, nil
}
func (f *ashLoom) Resume(context.Context, int64) error { return nil }
func (f *ashLoom) ChatsArchive(context.Context, int64) (io.ReadCloser, int64, error) {
	return nil, 0, loom.ErrNotFound
}

// --- env ---

type ashEnv struct {
	h       *AgentSessionHandler
	loom    *ashLoom
	members ashMembers
	nsRoles ashNSMembers
	repo    model.SourceRepo
	links   *ashLinks
	home    *ashHome
	// sessions is the fake the service reads rows from.
	sessions *ashSessions
	chats    *ashChats
	docs     *ashDocuments
	store    *ashStorage
	item     *model.WorkItem
	project  *model.Project
	// envStore holds the agent environment variables the service reads;
	// nsID, projectID and cipher let a test put some in.
	envStore  *fakeAgentEnvStore
	cipher    *crypto.Encryptor
	nsID      uuid.UUID
	projectID uuid.UUID
	minted    int // API keys minted
	// queued is the queued starts the service reads, by work item.
	queued *ashQueuedStarts
	// pulls is the pull requests the item's GET reads, by session.
	pulls *ashPulls
	// files is the attachments a send may name.
	files *ashAttachments
	// deps are the dependencies the handler's service was built from, for a
	// test that rebuilds it without one.
	deps service.AgentSessionDeps
}

// ashPulls answers the view's pull request lookup from bySession.
type ashPulls struct {
	bySession map[uuid.UUID]*model.PullRequest
}

func (f *ashPulls) LatestForSession(_ context.Context, id uuid.UUID) (*model.PullRequest, error) {
	if pr := f.bySession[id]; pr != nil {
		return pr, nil
	}
	return nil, model.ErrNotFound
}
func (f *ashPulls) ListForBranch(context.Context, uuid.UUID, string) ([]model.PullRequest, error) {
	return []model.PullRequest{}, nil
}
func (f *ashPulls) MoveToSession(context.Context, uuid.UUID, uuid.UUID) error { return nil }

// ashQueuedStarts is the one method of the queued-start repository that the
// item's GET reads; any other call panics on the nil embedded interface.
type ashQueuedStarts struct {
	service.AgentQueuedStartRepository
	rows map[uuid.UUID]*model.AgentQueuedStart
}

func (f *ashQueuedStarts) GetForItem(_ context.Context, id uuid.UUID) (*model.AgentQueuedStart, error) {
	if r := f.rows[id]; r != nil {
		return r, nil
	}
	return nil, model.ErrNotFound
}

func newASHEnv(t *testing.T, withLoom bool, extra ...model.SourceRepo) *ashEnv {
	t.Helper()
	ns := &model.Namespace{ID: uuid.New(), Slug: "acme"}
	project := &model.Project{ID: uuid.New(), Key: "PROJ", NamespaceID: &ns.ID,
		AgentWalls: model.AgentWalls{Merge: true, Push: true, Done: true, Delete: true}, AgentWallsLoaded: true}
	item := &model.WorkItem{ID: uuid.New(), ProjectID: project.ID, ItemNumber: 23, Type: "bug", Title: "Fix login redirect"}
	ws := "weaver"
	bot := &model.User{ID: uuid.New(), Email: "agent@example.com", IsActive: true}
	e := &ashEnv{
		loom:    &ashLoom{sessionRaw: `{"id":42,"status":"Running","asks":[]}`},
		members: ashMembers{roles: map[uuid.UUID]string{bot.ID: model.ProjectRoleMember}},
		nsRoles: ashNSMembers{roles: map[uuid.UUID]string{}},
		repo:    model.SourceRepo{ID: uuid.New(), NamespaceID: ns.ID, Name: "weaver", LoomWorkspace: &ws},
	}
	links := []model.WorkItemSourceRepo{{SourceRepo: e.repo}}
	for _, r := range extra {
		links = append(links, model.WorkItemSourceRepo{SourceRepo: r})
	}
	e.links, e.home = &ashLinks{links}, &ashHome{}
	e.sessions = &ashSessions{rows: map[uuid.UUID]*model.LoomSession{}}
	e.chats = &ashChats{rows: map[uuid.UUID][]model.LoomSessionChat{}}
	e.docs = &ashDocuments{sessions: e.sessions}
	e.store = &ashStorage{objects: map[string][]byte{}}
	e.item = item
	e.queued = &ashQueuedStarts{rows: map[uuid.UUID]*model.AgentQueuedStart{}}
	e.pulls = &ashPulls{bySession: map[uuid.UUID]*model.PullRequest{}}
	e.files = &ashAttachments{rows: map[uuid.UUID]*model.Attachment{}}
	e.envStore, e.nsID, e.projectID = newFakeAgentEnvStore(), ns.ID, project.ID
	e.project = project
	cipher, err := crypto.NewEncryptor(bytes.Repeat([]byte("k"), 32))
	if err != nil {
		t.Fatal(err)
	}
	e.cipher = cipher
	deps := service.AgentSessionDeps{
		Sessions: e.sessions, Chats: e.chats, Documents: e.docs, Storage: e.store, Projects: ashProjects{project},
		Members: e.members, Items: ashItems{item}, RepoLinks: e.links, HomeRepos: e.home,
		ProjectNamespaces: ashNS{}, Namespaces: ashNamespaces{ns}, NSMembers: e.nsRoles, Users: ashUsers{bot},
		KeyMinter: ashKeys{minted: &e.minted}, KeyRevoker: ashKeys{}, AgentUserEmail: bot.Email,
		Env:            service.NewAgentEnvService(service.AgentEnvDeps{Store: e.envStore, Cipher: cipher}),
		AgentWeaverURL: "http://localhost:8080", AgentMCPCommand: "weaver-mcp", BaseURL: "http://weaver.test",
		QueuedStarts: e.queued, PullRequests: e.pulls, Attachments: e.files,
	}
	if withLoom {
		deps.Loom = e.loom
	}
	e.deps = deps
	e.h = NewAgentSessionHandler(service.NewAgentSessionService(deps))
	return e
}

func (e *ashEnv) user(role string) *model.AuthInfo {
	info := &model.AuthInfo{UserID: uuid.New(), Email: "u@test.com", GlobalRole: model.RoleUser}
	if role != "" {
		e.members.roles[info.UserID] = role
	}
	return info
}

// starter is a project user with role to whom the item is assigned: only the
// assignee may start an agent.
func (e *ashEnv) starter(role string) *model.AuthInfo {
	info := e.user(role)
	e.item.AssigneeID = &info.UserID
	return info
}

// serve routes one request through a chi router wired like main.go.
func (e *ashEnv) serve(method, target, body string, info *model.AuthInfo) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	e.router(info).ServeHTTP(w, httptest.NewRequest(method, target, bytes.NewBufferString(body)))
	return w
}

// router is a chi router wired like main.go, whose requests carry info (when
// non-nil) as the authenticated caller.
func (e *ashEnv) router(info *model.AuthInfo) http.Handler {
	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if info != nil {
				req = req.WithContext(model.ContextWithAuthInfo(req.Context(), info))
			}
			next.ServeHTTP(w, req)
		})
	})
	r.Route("/{namespace}/projects/{projectKey}/items/{itemNumber}/"+PathAgentSession, func(r chi.Router) {
		r.Get("/", e.h.Get)
		r.Post("/", e.h.Start)
		r.Get("/turns", e.h.Turns)
		r.Get("/stream", e.h.Stream)
		r.Get("/mockup", e.h.Mockup)
		r.Get("/diff", e.h.Diff)
		r.Get("/commands", e.h.Commands)
		r.Get("/document", e.h.Document)
		r.Get("/jobs/{job}/log", e.h.JobLog)
		r.Post("/land", e.h.Land)
		r.Post("/push", e.h.Push)
		r.Get("/launch-options", e.h.LaunchOptions)
		r.Post("/send", e.h.Send)
		r.Get("/tags", e.h.Tags)
		r.Post("/interrupt", e.h.Interrupt)
		r.Post("/messages/{msg}/cancel", e.h.CancelMessage)
		r.Post("/messages/{msg}/now", e.h.MessageNow)
		r.Post("/asks/{ask}/answer", e.h.Answer)
		r.Post("/close", e.h.Close)
		r.Post("/close/copy-now", e.h.CopyNow)
		r.Post("/close/skip-wrap-up", e.h.SkipWrapUp)
		r.Get("/archives", e.h.ListArchives)
		r.Get("/archives/{sessionId}/chats/{chatId}", e.h.ArchivedChat)
		r.Get("/archives/{sessionId}/zip", e.h.ArchiveZip)
		r.Get("/documents", e.h.ListDocuments)
		r.Get("/documents/{documentId}", e.h.StoredDocument)
	})
	r.Get("/{namespace}/projects/{projectKey}/"+PathAgentSessions, e.h.ListProject)
	r.Get("/{namespace}/projects/{projectKey}/"+PathAgentSessions+"/active", e.h.ListActive)
	r.Get("/user/agent-sessions", e.h.ListMine)
	r.Get("/user/agent-sessions/needs-you", e.h.ListNeedsYou)
	r.Get("/namespaces/{slug}/loom/workspaces", e.h.LoomWorkspaces)
	r.Get("/admin/loom", e.h.AdminStatus)
	return r
}

const ashBase = "/acme/projects/PROJ/items/23/agent-session"

func ashErrorKey(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var resp struct {
		Error struct {
			ErrorKey string `json:"error_key"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode error: %v (%s)", err, w.Body.String())
	}
	return resp.Error.ErrorKey
}

func TestAgentSessionHandler_StartGetRelay(t *testing.T) {
	e := newASHEnv(t, true)
	member := e.starter(model.ProjectRoleMember)
	viewer := e.user(model.ProjectRoleViewer)

	w := e.serve(http.MethodGet, ashBase+"/", "", viewer)
	if w.Code != http.StatusNotFound || ashErrorKey(t, w) != "agent_session_not_found" {
		t.Fatalf("get before start: %d %s", w.Code, w.Body.String())
	}

	w = e.serve(http.MethodPost, ashBase+"/", `{"instructions":"go"}`, viewer)
	if w.Code != http.StatusForbidden {
		t.Fatalf("viewer start: %d", w.Code)
	}

	w = e.serve(http.MethodPost, ashBase+"/", `{"source_repository_id":"`+e.repo.ID.String()+`","instructions":"go"}`, member)
	var started struct {
		Session map[string]any `json:"session"`
	}
	srData(t, w, &started)
	if w.Code != http.StatusCreated || started.Session["loom_session_id"] != float64(42) ||
		started.Session["status"] != model.LoomSessionStarting || started.Session["loom_workspace"] != "weaver" {
		t.Fatalf("start: %d %s", w.Code, w.Body.String())
	}

	w = e.serve(http.MethodPost, ashBase+"/", `{}`, member)
	if w.Code != http.StatusConflict || ashErrorKey(t, w) != "agent_session_active" {
		t.Fatalf("second start: %d %s", w.Code, w.Body.String())
	}

	w = e.serve(http.MethodGet, ashBase+"/", "", viewer)
	var view struct {
		Session   map[string]any  `json:"session"`
		Loom      json.RawMessage `json:"loom"`
		LoomError string          `json:"loom_error"`
	}
	srData(t, w, &view)
	if w.Code != http.StatusOK || string(view.Loom) != `{"id":42,"status":"Running","asks":[]}` || view.Session["status"] != "Running" {
		t.Fatalf("get: %d %s", w.Code, w.Body.String())
	}

	w = e.serve(http.MethodGet, ashBase+"/turns?before=5&agent=x", "", viewer)
	var turns map[string]any
	srData(t, w, &turns)
	if w.Code != http.StatusOK || turns["turns"] == nil || e.loom.turnsQuery.Encode() != "before=5" {
		t.Fatalf("turns: %d %s query %v", w.Code, w.Body.String(), e.loom.turnsQuery)
	}

	w = e.serve(http.MethodPost, ashBase+"/send", `{"text":"hi"}`, viewer)
	if w.Code != http.StatusForbidden {
		t.Fatalf("viewer send: %d", w.Code)
	}
	w = e.serve(http.MethodPost, ashBase+"/send", `{"text":"hi"}`, member)
	if w.Code != http.StatusOK || !slices.Equal(e.loom.sentText, []string{"hi"}) {
		t.Fatalf("send: %d sent %q", w.Code, e.loom.sentText)
	}
	w = e.serve(http.MethodPost, ashBase+"/send", `not json`, member)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid body: %d", w.Code)
	}

	// A role CanAnswerAgent rejects may read the session but not answer it.
	w = e.serve(http.MethodPost, ashBase+"/asks/q1/answer", `{"allow":true}`, viewer)
	if w.Code != http.StatusForbidden {
		t.Fatalf("viewer answer: %d %s", w.Code, w.Body.String())
	}
	w = e.serve(http.MethodPost, ashBase+"/asks/q1/answer", `{"allow":true}`, member)
	if w.Code != http.StatusNoContent {
		t.Fatalf("answer: %d %s", w.Code, w.Body.String())
	}
	e.loom.answerErr = &loom.RejectedError{Status: 409, Message: "closed"}
	w = e.serve(http.MethodPost, ashBase+"/asks/q1/answer", `{"allow":true}`, member)
	if w.Code != http.StatusConflict || ashErrorKey(t, w) != "agent_session_ask_closed" {
		t.Fatalf("closed ask: %d %s", w.Code, w.Body.String())
	}

	e.loom.sessionErr = loom.ErrUnreachable
	w = e.serve(http.MethodGet, ashBase+"/", "", viewer)
	view.Loom, view.LoomError = nil, ""
	srData(t, w, &view)
	if w.Code != http.StatusOK || view.LoomError != "loom_unreachable" || string(view.Loom) != "null" {
		t.Fatalf("get with loom down: %d %s", w.Code, w.Body.String())
	}
}

// The GET always carries queued_start: null without a row or with one waiting
// on an older session, and with a queued row its state, target status, request time (UTC) and error.
func TestAgentSessionHandler_GetQueuedStart(t *testing.T) {
	e := newASHEnv(t, true)
	member := e.starter(model.ProjectRoleMember)
	w := e.serve(http.MethodPost, ashBase+"/", `{}`, member)
	if w.Code != http.StatusCreated {
		t.Fatalf("start: %d %s", w.Code, w.Body.String())
	}
	get := func() map[string]json.RawMessage {
		t.Helper()
		w := e.serve(http.MethodGet, ashBase+"/", "", member)
		var view map[string]json.RawMessage
		srData(t, w, &view)
		if w.Code != http.StatusOK {
			t.Fatalf("get: %d %s", w.Code, w.Body.String())
		}
		return view
	}
	if raw, ok := get()["queued_start"]; !ok || string(raw) != "null" {
		t.Fatalf("queued_start without a row: %q, present %v", raw, ok)
	}

	var session struct {
		ID uuid.UUID `json:"id"`
	}
	if err := json.Unmarshal(get()["session"], &session); err != nil || session.ID == uuid.Nil {
		t.Fatalf("session %v: %v", session, err)
	}

	// A row waiting on an older session than the latest is not shown.
	older := uuid.New()
	e.queued.rows[e.item.ID] = &model.AgentQueuedStart{
		WorkItemID: e.item.ID, AfterSessionID: &older, State: model.AgentQueuedStartQueued, ToStatus: "design",
	}
	if raw := get()["queued_start"]; string(raw) != "null" {
		t.Fatalf("queued_start for an older session: %s", raw)
	}

	zone := time.FixedZone("x", 3600)
	e.queued.rows[e.item.ID] = &model.AgentQueuedStart{
		WorkItemID: e.item.ID, AfterSessionID: &session.ID, State: model.AgentQueuedStartQueued, ToStatus: "design",
		CreatedAt: time.Date(2026, 12, 11, 13, 0, 0, 0, zone),
	}
	var qs struct {
		State       string  `json:"state"`
		ToStatus    string  `json:"to_status"`
		RequestedAt string  `json:"requested_at"`
		Error       *string `json:"error"`
	}
	if err := json.Unmarshal(get()["queued_start"], &qs); err != nil {
		t.Fatal(err)
	}
	if qs.State != "queued" || qs.ToStatus != "design" || qs.RequestedAt != "2026-12-11T12:00:00Z" || qs.Error != nil {
		t.Fatalf("queued_start %+v", qs)
	}
}

// An item with no session row but a start to show answers 200 with a null
// session; the start carries what it waits on and both times, in UTC.
func TestAgentSessionHandler_Get_NoSessionWithAPendingStart(t *testing.T) {
	e := newASHEnv(t, true)
	zone := time.FixedZone("x", 3600)
	reason := "loom_unreachable"
	e.queued.rows[e.item.ID] = &model.AgentQueuedStart{
		WorkItemID: e.item.ID, State: model.AgentQueuedStartQueued, ToStatus: "design", WaitFor: model.AgentQueuedStartWaitReady,
		CreatedAt:     time.Date(2026, 12, 11, 13, 0, 0, 0, zone),
		NextAttemptAt: ptrTime(time.Date(2099, 12, 11, 13, 5, 0, 0, zone)),
		RetryUntil:    ptrTime(time.Date(2099, 12, 11, 14, 0, 0, 0, zone)),
		RetryError:    &reason,
	}
	w := e.serve(http.MethodGet, ashBase+"/", "", e.user(model.ProjectRoleViewer))
	if w.Code != http.StatusOK {
		t.Fatalf("get: %d %s", w.Code, w.Body.String())
	}
	var view map[string]json.RawMessage
	srData(t, w, &view)
	if string(view["session"]) != "null" || string(view["loom"]) != "null" {
		t.Fatalf("session %s, loom %s", view["session"], view["loom"])
	}
	var qs map[string]any
	if err := json.Unmarshal(view["queued_start"], &qs); err != nil {
		t.Fatal(err)
	}
	if qs["state"] != "queued" || qs["waiting_for"] != "loom" || qs["reason"] != "loom_unreachable" ||
		qs["next_attempt_at"] != "2099-12-11T12:05:00Z" || qs["retry_until"] != "2099-12-11T13:00:00Z" ||
		qs["requested_at"] != "2026-12-11T12:00:00Z" {
		t.Fatalf("queued_start %v", qs)
	}
}

// A failed start has no waiting_for, and a start with no times carries nulls.
func TestAgentSessionHandler_Get_QueuedStartFields(t *testing.T) {
	e := newASHEnv(t, true)
	key := "loom_rejected"
	failedAt := time.Date(2026, 12, 11, 13, 0, 0, 0, time.UTC)
	e.item.Status = "design"
	e.queued.rows[e.item.ID] = &model.AgentQueuedStart{
		WorkItemID: e.item.ID, State: model.AgentQueuedStartFailed, ToStatus: "design", Error: &key, FailedAt: &failedAt,
	}
	w := e.serve(http.MethodGet, ashBase+"/", "", e.user(model.ProjectRoleViewer))
	var view map[string]json.RawMessage
	srData(t, w, &view)
	var qs map[string]json.RawMessage
	if err := json.Unmarshal(view["queued_start"], &qs); err != nil {
		t.Fatalf("queued_start %s: %v (%d %s)", view["queued_start"], err, w.Code, w.Body.String())
	}
	if _, ok := qs["waiting_for"]; ok {
		t.Errorf("a failed start carries waiting_for: %s", qs["waiting_for"])
	}
	for _, k := range []string{"reason", "next_attempt_at", "retry_until"} {
		if raw, ok := qs[k]; !ok || string(raw) != "null" {
			t.Errorf("%s = %q, present %v; want null", k, raw, ok)
		}
	}
	if raw, ok := qs["error_params"]; ok {
		t.Errorf("a failed start without params carries error_params: %s", raw)
	}
}

// A blank retry reason (a later read reached the session) is sent as no reason.
func TestAgentSessionHandler_Get_QueuedStartBlankReasonIsNull(t *testing.T) {
	e := newASHEnv(t, true)
	blank := ""
	e.queued.rows[e.item.ID] = &model.AgentQueuedStart{
		WorkItemID: e.item.ID, State: model.AgentQueuedStartQueued, ToStatus: "design", RetryError: &blank,
	}
	w := e.serve(http.MethodGet, ashBase+"/", "", e.user(model.ProjectRoleViewer))
	if w.Code != http.StatusOK {
		t.Fatalf("get: %d %s", w.Code, w.Body.String())
	}
	var view map[string]json.RawMessage
	srData(t, w, &view)
	var qs map[string]json.RawMessage
	if err := json.Unmarshal(view["queued_start"], &qs); err != nil {
		t.Fatalf("queued_start %s: %v", view["queued_start"], err)
	}
	if raw, ok := qs["reason"]; !ok || string(raw) != "null" {
		t.Fatalf("reason = %q, present %v; want null", raw, ok)
	}
}

// A failed start whose error key has params carries them, for the Agent tab to
// fill the key's placeholders.
func TestAgentSessionHandler_Get_QueuedStartErrorParams(t *testing.T) {
	e := newASHEnv(t, true)
	key := "loom_rejected"
	failedAt := time.Date(2026, 12, 11, 13, 0, 0, 0, time.UTC)
	e.item.Status = "design"
	e.queued.rows[e.item.ID] = &model.AgentQueuedStart{
		WorkItemID: e.item.ID, State: model.AgentQueuedStartFailed, ToStatus: "design", Error: &key, FailedAt: &failedAt,
		ErrorParams: map[string]string{"message": "no such workspace"},
	}
	w := e.serve(http.MethodGet, ashBase+"/", "", e.user(model.ProjectRoleViewer))
	if w.Code != http.StatusOK {
		t.Fatalf("get: %d %s", w.Code, w.Body.String())
	}
	var view map[string]json.RawMessage
	srData(t, w, &view)
	var qs struct {
		Error       *string           `json:"error"`
		ErrorParams map[string]string `json:"error_params"`
	}
	if err := json.Unmarshal(view["queued_start"], &qs); err != nil {
		t.Fatalf("queued_start %s: %v", view["queued_start"], err)
	}
	if qs.Error == nil || *qs.Error != "loom_rejected" || !reflect.DeepEqual(qs.ErrorParams, map[string]string{"message": "no such workspace"}) {
		t.Fatalf("queued_start %s, want loom_rejected with its message", view["queued_start"])
	}
}

// The GET always carries pull_request: null without one, and with one the
// repository, number, state and title the Agent tab links.
func TestAgentSessionHandler_Get_PullRequestField(t *testing.T) {
	e := newASHEnv(t, true)
	member := e.startAgent(t)
	get := func() map[string]json.RawMessage {
		t.Helper()
		w := e.serve(http.MethodGet, ashBase+"/", "", member)
		if w.Code != http.StatusOK {
			t.Fatalf("get: %d %s", w.Code, w.Body.String())
		}
		var view map[string]json.RawMessage
		srData(t, w, &view)
		return view
	}
	if raw, ok := get()["pull_request"]; !ok || string(raw) != "null" {
		t.Fatalf("pull_request with none: %q, present %v", raw, ok)
	}

	var sessionID uuid.UUID
	for id := range e.sessions.rows {
		sessionID = id
	}
	repoID := uuid.New()
	e.pulls.bySession[sessionID] = &model.PullRequest{RepositoryID: repoID, RepositoryName: "weaver", Number: 12, State: model.PullRequestClosed, Title: "Fix login"}
	var pr map[string]any
	if err := json.Unmarshal(get()["pull_request"], &pr); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"repository_id": repoID.String(), "repository_name": "weaver", "number": float64(12), "state": "closed", "title": "Fix login"}
	if !reflect.DeepEqual(pr, want) {
		t.Fatalf("pull_request %v, want %v", pr, want)
	}
}

// The session row carries status_since: loom's since as the last read stored it, and null
// where loom sent none (an older loom, or a row not yet synced).
func TestAgentSessionHandler_Get_CarriesStatusSince(t *testing.T) {
	for _, tc := range []struct {
		name, since, want string
	}{
		{"loom sent a since", "2026-12-16T08:00:00Z", `"2026-12-16T08:00:00Z"`},
		{"loom sent none", "", "null"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newASHEnv(t, true)
			e.loom.since = tc.since
			member := e.startAgent(t)
			w := e.serve(http.MethodGet, ashBase+"/", "", member)
			if w.Code != http.StatusOK {
				t.Fatalf("get: %d %s", w.Code, w.Body.String())
			}
			var view struct {
				Session map[string]json.RawMessage `json:"session"`
			}
			srData(t, w, &view)
			if raw, ok := view.Session["status_since"]; !ok || string(raw) != tc.want {
				t.Fatalf("status_since = %q, present %v; want %s (%s)", raw, ok, tc.want, w.Body.String())
			}
		})
	}
}

// The session row carries status_label: loom's word for the status as the last read stored it,
// and null where loom sent none (an older loom, or a row not yet synced).
func TestAgentSessionHandler_Get_CarriesStatusLabel(t *testing.T) {
	for _, tc := range []struct {
		name, label, want string
	}{
		{"loom sent a label", "Asks you", `"Asks you"`},
		{"loom sent none", "", "null"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newASHEnv(t, true)
			e.loom.label = tc.label
			member := e.startAgent(t)
			w := e.serve(http.MethodGet, ashBase+"/", "", member)
			if w.Code != http.StatusOK {
				t.Fatalf("get: %d %s", w.Code, w.Body.String())
			}
			var view struct {
				Session map[string]json.RawMessage `json:"session"`
			}
			srData(t, w, &view)
			if raw, ok := view.Session["status_label"]; !ok || string(raw) != tc.want {
				t.Fatalf("status_label = %q, present %v; want %s (%s)", raw, ok, tc.want, w.Body.String())
			}
		})
	}
}

// With no session and nothing to show the route is still a 404.
func TestAgentSessionHandler_Get_NoSessionNoStartIs404(t *testing.T) {
	e := newASHEnv(t, true)
	w := e.serve(http.MethodGet, ashBase+"/", "", e.user(model.ProjectRoleViewer))
	if w.Code != http.StatusNotFound || ashErrorKey(t, w) != "agent_session_not_found" {
		t.Fatalf("get: %d %s", w.Code, w.Body.String())
	}
	// A failed start the item has moved on from does not count.
	key := "loom_rejected"
	at := time.Now()
	e.item.Status = "review"
	e.queued.rows[e.item.ID] = &model.AgentQueuedStart{
		WorkItemID: e.item.ID, State: model.AgentQueuedStartFailed, ToStatus: "design", Error: &key, FailedAt: &at,
	}
	w = e.serve(http.MethodGet, ashBase+"/", "", e.user(model.ProjectRoleViewer))
	if w.Code != http.StatusNotFound || ashErrorKey(t, w) != "agent_session_not_found" {
		t.Fatalf("get with a moved-on failure: %d %s", w.Code, w.Body.String())
	}
}

// A view with no session is null in the response, never a panic, for every
// route that answers with one.
func TestToAgentSessionViewResponse_NilSession(t *testing.T) {
	raw, err := json.Marshal(toAgentSessionViewResponse(&service.AgentSessionView{
		QueuedStart: &model.AgentQueuedStart{State: model.AgentQueuedStartQueued}, QueuedWaitingFor: "loom"}))
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if string(got["session"]) != "null" || string(got["loom"]) != "null" || string(got["queued_start"]) == "null" {
		t.Fatalf("response %s", raw)
	}
}

func ptrTime(t time.Time) *time.Time { return &t }

func TestAgentSessionHandler_LaunchOptions(t *testing.T) {
	e := newASHEnv(t, true)
	member := e.user(model.ProjectRoleMember)
	e.loom.launch = loom.LaunchDefaults{
		Account: "work", Accounts: []string{"default", "work"},
		Model: "sonnet", Models: []string{"default", "sonnet", "opus"}, Effort: "high", Efforts: []string{"default", "high"},
		Usage:            []loom.AccountUsage{{Account: "work", Plan: "max", FiveHour: &loom.UsageWindow{Pct: 42, ResetsAt: "2026-12-08T15:00:00Z"}, At: "2026-12-08T12:00:00Z"}},
		UsageStaleAfterS: 240,
	}

	w := e.serve(http.MethodGet, ashBase+"/launch-options?source_repository_id="+e.repo.ID.String(), "", member)
	var got struct {
		Account  string   `json:"account"`
		Accounts []string `json:"accounts"`
		Model    string   `json:"model"`
		Models   []string `json:"models"`
		Effort   string   `json:"effort"`
		Efforts  []string `json:"efforts"`
		Usage    []struct {
			Account  string          `json:"account"`
			FiveHour *map[string]any `json:"five_hour"`
			SevenDay *map[string]any `json:"seven_day"`
			At       string          `json:"at"`
		} `json:"usage"`
		UsageStaleAfterS int `json:"usage_stale_after_s"`
	}
	srData(t, w, &got)
	if w.Code != http.StatusOK || got.Account != "work" || strings.Join(got.Accounts, ",") != "default,work" ||
		len(got.Usage) != 1 || got.Usage[0].FiveHour == nil || (*got.Usage[0].FiveHour)["pct"] != float64(42) ||
		got.Usage[0].SevenDay != nil || got.Usage[0].At != "2026-12-08T12:00:00Z" || got.UsageStaleAfterS != 240 {
		t.Fatalf("launch options: %d %s", w.Code, w.Body.String())
	}
	if got.Model != "sonnet" || strings.Join(got.Models, ",") != "default,sonnet,opus" ||
		got.Effort != "high" || strings.Join(got.Efforts, ",") != "default,high" {
		t.Fatalf("launch options' model and effort: %s", w.Body.String())
	}

	if w := e.serve(http.MethodGet, ashBase+"/launch-options", "", member); w.Code != http.StatusOK {
		t.Fatalf("no repository given (the single link): %d %s", w.Code, w.Body.String())
	}
	if w := e.serve(http.MethodGet, ashBase+"/launch-options?source_repository_id=nope", "", member); w.Code != http.StatusBadRequest {
		t.Fatalf("bad repository id: %d", w.Code)
	}
	if w := e.serve(http.MethodGet, ashBase+"/launch-options", "", e.user(model.ProjectRoleViewer)); w.Code != http.StatusForbidden {
		t.Fatalf("viewer: %d", w.Code)
	}

	for err, key := range map[error]string{loom.ErrNotFound: "loom_launch_defaults_unsupported", loom.ErrUnreachable: "loom_unreachable"} {
		e.loom.launchErr = err
		w := e.serve(http.MethodGet, ashBase+"/launch-options", "", member)
		if w.Code != http.StatusServiceUnavailable || ashErrorKey(t, w) != key {
			t.Fatalf("loom %v: %d %s", err, w.Code, w.Body.String())
		}
	}
}

func TestAgentSessionHandler_StartSendsModelEffort(t *testing.T) {
	e := newASHEnv(t, true)
	w := e.serve(http.MethodPost, ashBase+"/", `{"model":"opus","effort":"max"}`, e.starter(model.ProjectRoleMember))
	var got struct {
		Session struct {
			Model  *string `json:"model"`
			Effort *string `json:"effort"`
		} `json:"session"`
	}
	srData(t, w, &got)
	if w.Code != http.StatusCreated || e.loom.created[0].Model != "opus" || e.loom.created[0].Effort != "max" ||
		got.Session.Model == nil || *got.Session.Model != "opus" || got.Session.Effort == nil || *got.Session.Effort != "max" {
		t.Fatalf("start with model and effort: %d %s", w.Code, w.Body.String())
	}

	e = newASHEnv(t, true)
	w = e.serve(http.MethodPost, ashBase+"/", `{}`, e.starter(model.ProjectRoleMember))
	if w.Code != http.StatusCreated || !strings.Contains(w.Body.String(), `"model":null`) || !strings.Contains(w.Body.String(), `"effort":null`) {
		t.Fatalf("start without them: %d %s", w.Code, w.Body.String())
	}

	e = newASHEnv(t, true)
	w = e.serve(http.MethodPost, ashBase+"/", `{"model":"`+strings.Repeat("x", 65)+`"}`, e.starter(model.ProjectRoleMember))
	if w.Code != http.StatusBadRequest || ashErrorKey(t, w) != "agent_launch_option_too_long" || len(e.loom.created) != 0 {
		t.Fatalf("too long: %d %s", w.Code, w.Body.String())
	}
}

func TestAgentSessionHandler_StartSendsAccount(t *testing.T) {
	e := newASHEnv(t, true)
	w := e.serve(http.MethodPost, ashBase+"/", `{"account":"work"}`, e.starter(model.ProjectRoleMember))
	if w.Code != http.StatusCreated || len(e.loom.created) != 1 || e.loom.created[0].Account != "work" {
		t.Fatalf("start with an account: %d %s creates %+v", w.Code, w.Body.String(), e.loom.created)
	}

	e = newASHEnv(t, true)
	w = e.serve(http.MethodPost, ashBase+"/", `{}`, e.starter(model.ProjectRoleMember))
	if w.Code != http.StatusCreated || len(e.loom.created) != 1 || e.loom.created[0].Account != "" {
		t.Fatalf("start without an account: %d %s creates %+v", w.Code, w.Body.String(), e.loom.created)
	}
}

func TestAgentSessionHandler_Errors(t *testing.T) {
	e := newASHEnv(t, false)
	member := e.starter(model.ProjectRoleMember)

	if w := e.serve(http.MethodGet, ashBase+"/", "", nil); w.Code != http.StatusUnauthorized {
		t.Errorf("no auth: %d", w.Code)
	}
	if w := e.serve(http.MethodGet, ashBase+"/", "", e.user(model.ProjectRoleCustomer)); w.Code != http.StatusForbidden {
		t.Errorf("customer: %d", w.Code)
	}
	if w := e.serve(http.MethodGet, "/acme/projects/PROJ/items/abc/agent-session/", "", member); w.Code != http.StatusBadRequest {
		t.Errorf("bad item number: %d", w.Code)
	}
	w := e.serve(http.MethodPost, ashBase+"/", `{}`, member)
	if w.Code != http.StatusServiceUnavailable || ashErrorKey(t, w) != "loom_not_configured" {
		t.Errorf("not configured: %d %s", w.Code, w.Body.String())
	}
	if w := e.serve(http.MethodPost, ashBase+"/", `{"source_repository_id":"nope"}`, member); w.Code != http.StatusBadRequest {
		t.Errorf("bad repository id: %d", w.Code)
	}

	e = newASHEnv(t, true)
	member = e.starter(model.ProjectRoleMember)
	w = e.serve(http.MethodPost, ashBase+"/", `{"source_repository_id":"`+uuid.NewString()+`"}`, member)
	if w.Code != http.StatusUnprocessableEntity || ashErrorKey(t, w) != "agent_repo_not_linked" {
		t.Errorf("unlinked repository: %d %s", w.Code, w.Body.String())
	}
}

func TestAgentSessionHandler_WorkspacesAndAdmin(t *testing.T) {
	e := newASHEnv(t, true)
	nsAdmin := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}
	e.nsRoles.roles[nsAdmin.UserID] = model.NamespaceRoleAdmin

	w := e.serve(http.MethodGet, "/namespaces/acme/loom/workspaces", "", nsAdmin)
	var ws []map[string]any
	srData(t, w, &ws)
	if w.Code != http.StatusOK || len(ws) != 1 || ws[0]["name"] != "weaver" || ws[0]["label"] != "Weaver" {
		t.Fatalf("workspaces: %d %s", w.Code, w.Body.String())
	}
	if w := e.serve(http.MethodGet, "/namespaces/acme/loom/workspaces", "", e.user("")); w.Code != http.StatusNotFound {
		t.Fatalf("non-member: %d", w.Code)
	}

	sysAdmin := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleAdmin}
	w = e.serve(http.MethodGet, "/admin/loom", "", sysAdmin)
	var st map[string]any
	srData(t, w, &st)
	agent, _ := st["agent_user"].(map[string]any)
	if w.Code != http.StatusOK || st["configured"] != true || st["reachable"] != true || agent["found"] != true || agent["email"] != "agent@example.com" {
		t.Fatalf("admin status: %d %s", w.Code, w.Body.String())
	}
}
func TestSystemSettingHandler_PublicLoomEnabled(t *testing.T) {
	h := &SystemSettingHandler{}
	h.SetLoomEnabled(true)
	if !h.loomEnabled {
		t.Fatal("SetLoomEnabled(true) must enable it")
	}
}

func TestAgentSessionHandler_StartMultipleRepos(t *testing.T) {
	ws := "weaver"
	e := newASHEnv(t, true, model.SourceRepo{ID: uuid.New(), Name: "web", LoomWorkspace: &ws})
	w := e.serve(http.MethodPost, ashBase, `{}`, e.starter(model.ProjectRoleMember))
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if key := ashErrorKey(t, w); key != "agent_multiple_repos" {
		t.Fatalf("error key %q", key)
	}
}

// setHome makes a repository with a workspace the project's home and returns it.
func (e *ashEnv) setHome() *model.SourceRepo {
	ws, full := "home-ws", "acme/home"
	e.home.repo = &model.SourceRepo{ID: uuid.New(), NamespaceID: e.nsID, Name: "home", FullName: &full, LoomWorkspace: &ws}
	return e.home.repo
}

func TestAgentSessionHandler_StartHomeRepo(t *testing.T) {
	ws := "weaver"
	two := model.SourceRepo{ID: uuid.New(), Name: "web", LoomWorkspace: &ws}
	cases := []struct {
		name  string
		extra []model.SourceRepo
		none  bool
		key   string // the refusal without a home repository
	}{
		{name: "no links", none: true, key: "agent_repo_not_linked"},
		{name: "two links", extra: []model.SourceRepo{two}, key: "agent_multiple_repos"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newASHEnv(t, true, c.extra...)
			if c.none {
				e.links.links = nil
			}
			member := e.starter(model.ProjectRoleMember)

			// No home repository: today's refusals.
			w := e.serve(http.MethodPost, ashBase, `{}`, member)
			if w.Code != http.StatusUnprocessableEntity || ashErrorKey(t, w) != c.key {
				t.Fatalf("without a home: %d %s", w.Code, w.Body.String())
			}

			// A home repository: the session runs there.
			home := e.setHome()
			w = e.serve(http.MethodPost, ashBase, `{"source_repository_id":"`+uuid.New().String()+`"}`, member)
			if w.Code != http.StatusUnprocessableEntity || ashErrorKey(t, w) != "agent_repo_not_home" {
				t.Fatalf("another repository: %d %s", w.Code, w.Body.String())
			}
			if len(e.sessions.rows) != 0 {
				t.Fatalf("a refused start recorded %d rows", len(e.sessions.rows))
			}
			w = e.serve(http.MethodPost, ashBase, `{}`, member)
			if w.Code != http.StatusCreated {
				t.Fatalf("with a home: %d %s", w.Code, w.Body.String())
			}
			var row *model.LoomSession
			for _, r := range e.sessions.rows {
				row = r
			}
			if row == nil || row.SourceRepositoryID == nil || *row.SourceRepositoryID != home.ID || row.LoomWorkspace != "home-ws" {
				t.Fatalf("row %+v", row)
			}
		})
	}
}

func TestAgentSessionHandler_LaunchOptionsRepository(t *testing.T) {
	type repoJSON struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		FullName string `json:"full_name"`
		Home     bool   `json:"home"`
	}
	read := func(t *testing.T, e *ashEnv, target string) repoJSON {
		t.Helper()
		w := e.serve(http.MethodGet, target, "", e.user(model.ProjectRoleMember))
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
		var resp struct {
			Data struct {
				Repository repoJSON `json:"repository"`
			} `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		return resp.Data.Repository
	}

	ws := "weaver"
	e := newASHEnv(t, true, model.SourceRepo{ID: uuid.New(), Name: "web", LoomWorkspace: &ws})
	home := e.setHome()
	got := read(t, e, ashBase+"/launch-options")
	if !got.Home || got.ID != home.ID.String() || got.Name != "home" || got.FullName != "acme/home" {
		t.Errorf("two links with a home: %+v", got)
	}

	e = newASHEnv(t, true)
	e.setHome()
	got = read(t, e, ashBase+"/launch-options")
	if got.Home || got.ID != e.repo.ID.String() || got.Name != "weaver" || got.FullName != "" {
		t.Errorf("one link: %+v", got)
	}

	// The response names its fields: nothing of model.SourceRepo leaks.
	w := e.serve(http.MethodGet, ashBase+"/launch-options", "", e.user(model.ProjectRoleMember))
	var raw struct {
		Data struct {
			Repository map[string]any `json:"repository"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &raw); err != nil || len(raw.Data.Repository) != 4 {
		t.Errorf("repository fields %v (%v), want exactly id, name, full_name, home", raw.Data.Repository, err)
	}
}

func TestAgentSessionHandler_StartNotAssignee(t *testing.T) {
	e := newASHEnv(t, true)
	w := e.serve(http.MethodPost, ashBase, `{}`, e.user(model.ProjectRoleMember))
	if w.Code != http.StatusForbidden {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if key := ashErrorKey(t, w); key != "agent_not_assignee" {
		t.Fatalf("error key %q", key)
	}
	if len(e.sessions.rows) != 0 {
		t.Fatalf("a refused start recorded %d rows", len(e.sessions.rows))
	}
}

func TestAgentSessionHandler_ListProject(t *testing.T) {
	e := newASHEnv(t, true)
	member := e.starter(model.ProjectRoleMember)
	viewer := e.user(model.ProjectRoleViewer)
	const listPath = "/acme/projects/PROJ/" + PathAgentSessions

	w := e.serve(http.MethodGet, listPath, "", viewer)
	var rows []map[string]any
	srData(t, w, &rows)
	if w.Code != http.StatusOK || rows == nil || len(rows) != 0 {
		t.Fatalf("empty list: %d %s", w.Code, w.Body.String())
	}

	if w := e.serve(http.MethodGet, listPath, "", e.user("")); w.Code != http.StatusNotFound {
		t.Fatalf("non-member: %d", w.Code)
	}
	if w := e.serve(http.MethodGet, listPath, "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", w.Code)
	}
	if w := e.serve(http.MethodGet, "/acme/projects/NOPE/"+PathAgentSessions, "", viewer); w.Code != http.StatusNotFound {
		t.Fatalf("unknown project: %d", w.Code)
	}

	w = e.serve(http.MethodPost, ashBase+"/", `{"instructions":"go"}`, member)
	if w.Code != http.StatusCreated {
		t.Fatalf("start: %d %s", w.Code, w.Body.String())
	}
	w = e.serve(http.MethodGet, listPath, "", viewer)
	rows = nil
	srData(t, w, &rows)
	if w.Code != http.StatusOK || len(rows) != 1 || rows[0]["status"] != model.LoomSessionStarting ||
		rows[0]["work_item_id"] == "" || rows[0]["loom_session_id"] != float64(42) {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	if v, ok := rows[0]["status_label"]; !ok || v != nil {
		t.Fatalf("status_label = %v (present %v), want the key present as null for a row loom never labelled", v, ok)
	}
}

// TestAgentSessionHandler_ListProject_MergeFields: every session response
// carries branch, merged_at (UTC) and merge_commit, and the keys are present
// as null for a session with no merge known.
func TestAgentSessionHandler_ListProject_MergeFields(t *testing.T) {
	e := newASHEnv(t, true)
	viewer := e.user(model.ProjectRoleViewer)
	branch, commit := "agent/7", "abc"
	mergedAt := time.Date(2026, 12, 1, 10, 0, 0, 0, time.FixedZone("EET", 2*3600))
	merged, plain := uuid.New(), uuid.New()
	now := time.Now().UTC()
	e.sessions.rows[merged] = &model.LoomSession{ID: merged, WorkItemID: uuid.New(), LoomWorkspace: "weaver", Status: "Running",
		CreatedAt: now, UpdatedAt: now, Branch: &branch, MergedAt: &mergedAt, MergeCommit: &commit}
	e.sessions.rows[plain] = &model.LoomSession{ID: plain, WorkItemID: uuid.New(), LoomWorkspace: "weaver", Status: "Running",
		CreatedAt: now, UpdatedAt: now}

	w := e.serve(http.MethodGet, "/acme/projects/PROJ/"+PathAgentSessions, "", viewer)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	var rows []map[string]any
	srData(t, w, &rows)
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2: %s", len(rows), w.Body.String())
	}
	for _, row := range rows {
		switch row["id"] {
		case merged.String():
			if row["branch"] != "agent/7" || row["merged_at"] != "2026-12-01T08:00:00Z" || row["merge_commit"] != "abc" {
				t.Errorf("merged row = %v, want branch agent/7, merged_at 2026-12-01T08:00:00Z and merge_commit abc", row)
			}
		case plain.String():
			for _, k := range []string{"branch", "merged_at", "merge_commit"} {
				if v, ok := row[k]; !ok || v != nil {
					t.Errorf("%s = %v (present %v), want the key present as null", k, v, ok)
				}
			}
		default:
			t.Errorf("unexpected row %v", row)
		}
	}
}

func TestAgentSessionHandler_ListActive(t *testing.T) {
	e := newASHEnv(t, true)
	member := e.starter(model.ProjectRoleMember)
	viewer := e.user(model.ProjectRoleViewer)
	const listPath = "/acme/projects/PROJ/" + PathAgentSessions + "/active"

	w := e.serve(http.MethodGet, listPath, "", viewer)
	var rows []map[string]any
	srData(t, w, &rows)
	if w.Code != http.StatusOK || rows == nil || len(rows) != 0 {
		t.Fatalf("empty list: %d %s", w.Code, w.Body.String())
	}
	if w := e.serve(http.MethodGet, listPath, "", e.user("")); w.Code != http.StatusNotFound {
		t.Fatalf("non-member: %d", w.Code)
	}
	if w := e.serve(http.MethodGet, listPath, "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", w.Code)
	}

	if w := e.serve(http.MethodPost, ashBase+"/", `{}`, member); w.Code != http.StatusCreated {
		t.Fatalf("start: %d %s", w.Code, w.Body.String())
	}
	w = e.serve(http.MethodGet, listPath, "", viewer)
	rows = nil
	srData(t, w, &rows)
	if w.Code != http.StatusOK || len(rows) != 1 {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	r := rows[0]
	if r["item_number"] != float64(23) || r["item_title"] != "Fix login redirect" || r["status"] != model.LoomSessionStarting ||
		r["created_at"] == nil || r["work_item_id"] == "" {
		t.Fatalf("row: %v", r)
	}
	if v, ok := r["repository_name"]; !ok || v != nil {
		t.Fatalf("repository gone: want null repository_name, got %v (present %v)", v, ok)
	}
	if v, ok := r["status_label"]; !ok || v != nil {
		t.Fatalf("status_label = %v (present %v), want the key present as null for a row loom never labelled", v, ok)
	}
}

func TestAgentSessionHandler_ListActive_Usage(t *testing.T) {
	e := newASHEnv(t, true)
	member := e.starter(model.ProjectRoleMember)
	viewer := e.user(model.ProjectRoleViewer)
	const listPath = "/acme/projects/PROJ/" + PathAgentSessions + "/active"
	if w := e.serve(http.MethodPost, ashBase+"/", `{}`, member); w.Code != http.StatusCreated {
		t.Fatalf("start: %d %s", w.Code, w.Body.String())
	}
	if len(e.sessions.rows) != 1 {
		t.Fatalf("rows = %d, want the one started session", len(e.sessions.rows))
	}
	fiveHour := 31.2
	for _, row := range e.sessions.rows {
		row.Usage = &model.LoomSessionUsage{Account: "default", USD: 10.4, USDThinking: 1.4, Plan: &model.LoomPlanShare{FiveHour: &fiveHour}}
	}

	w := e.serve(http.MethodGet, listPath, "", viewer)
	var rows []struct {
		Usage struct {
			Account     string  `json:"account"`
			USD         float64 `json:"usd"`
			USDThinking float64 `json:"usd_thinking"`
			Plan        struct {
				FiveHour float64 `json:"five_hour"`
			} `json:"plan"`
		} `json:"usage"`
	}
	srData(t, w, &rows)
	if w.Code != http.StatusOK || len(rows) != 1 {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	if u := rows[0].Usage; u.Account != "default" || u.USD != 10.4 || u.USDThinking != 1.4 || u.Plan.FiveHour != 31.2 {
		t.Fatalf("usage: %s", w.Body.String())
	}

	// A session with no figures still carries the key, as null.
	for _, row := range e.sessions.rows {
		row.Usage = nil
	}
	w = e.serve(http.MethodGet, listPath, "", viewer)
	var plain []map[string]any
	srData(t, w, &plain)
	if w.Code != http.StatusOK || len(plain) != 1 {
		t.Fatalf("list without usage: %d %s", w.Code, w.Body.String())
	}
	if v, ok := plain[0]["usage"]; !ok || v != nil {
		t.Fatalf("no figures: want usage present and null, got %v (present %v)", v, ok)
	}
}

func TestAgentSessionHandler_ListNeedsYou(t *testing.T) {
	const path = "/user/agent-sessions/needs-you"
	e := newASHEnv(t, true)
	user := e.user("")

	w := e.serve(http.MethodGet, path, "", user)
	var rows []map[string]any
	srData(t, w, &rows)
	if w.Code != http.StatusOK || rows == nil || len(rows) != 0 {
		t.Fatalf("empty list: %d %s", w.Code, w.Body.String())
	}
	if w := e.serve(http.MethodGet, path, "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", w.Code)
	}

	full := "acme/weaver"
	group, verdict := "your_turn", "done"
	e.sessions.needsYou = []model.NeedsYouLoomSession{
		{
			ActiveLoomSession: model.ActiveLoomSession{
				LoomSession: model.LoomSession{ID: uuid.New(), WorkItemID: uuid.New(), Status: "Running"},
				ItemNumber:  23, ItemTitle: "Fix login redirect", RepoFullName: &full,
			},
			ProjectKey: "PROJ", ProjectName: "Project", NamespaceSlug: "acme", NamespaceName: "Acme", Role: "member",
		},
		{
			ActiveLoomSession: model.ActiveLoomSession{
				LoomSession: model.LoomSession{ID: uuid.New(), WorkItemID: uuid.New(), Status: "Done", SessionGroup: &group, Verdict: &verdict},
				ItemNumber:  7, ItemTitle: "Tidy the docs",
			},
			ProjectKey: "OTHER", ProjectName: "Other", NamespaceSlug: "beta", NamespaceName: "Beta", Role: "viewer",
		},
	}
	w = e.serve(http.MethodGet, path, "", user)
	rows = nil
	srData(t, w, &rows)
	if w.Code != http.StatusOK || len(rows) != 2 {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	r := rows[0]
	if r["project_key"] != "PROJ" || r["project_name"] != "Project" || r["namespace_slug"] != "acme" ||
		r["namespace_name"] != "Acme" || r["item_number"] != float64(23) || r["repository_name"] != "acme/weaver" ||
		r["can_answer"] != true {
		t.Fatalf("member row: %v", r)
	}
	r = rows[1]
	if r["project_key"] != "OTHER" || r["can_answer"] != false || r["verdict"] != "done" || r["session_group"] != "your_turn" {
		t.Fatalf("viewer row: %v", r)
	}
	if v, ok := r["repository_name"]; !ok || v != nil {
		t.Fatalf("viewer row: want null repository_name, got %v (present %v)", v, ok)
	}

	// A system admin may answer on a project they only view, as Send and Answer let them.
	w = e.serve(http.MethodGet, path, "", &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleAdmin})
	rows = nil
	srData(t, w, &rows)
	if w.Code != http.StatusOK || len(rows) != 2 || rows[1]["project_key"] != "OTHER" || rows[1]["can_answer"] != true {
		t.Fatalf("system admin's viewer row: %d %s", w.Code, w.Body.String())
	}

	off := newASHEnv(t, false)
	off.sessions.needsYou = e.sessions.needsYou
	w = off.serve(http.MethodGet, path, "", off.user(""))
	rows = nil
	srData(t, w, &rows)
	if w.Code != http.StatusOK || rows == nil || len(rows) != 0 {
		t.Fatalf("loom off: %d %s", w.Code, w.Body.String())
	}
}

// A close that waits on a question is a row of the needs-you list, and the row says so: the web
// app tells it from a plain needs-you row by its close_requested_at and close_step.
func TestAgentSessionHandler_ListNeedsYou_CarriesAClosingRowsCloseState(t *testing.T) {
	e := newASHEnv(t, true)
	requested := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	sent := requested.Add(time.Minute)
	group, step := "needs_you", model.LoomCloseStepWrappingUp
	e.sessions.needsYou = []model.NeedsYouLoomSession{{
		ActiveLoomSession: model.ActiveLoomSession{
			LoomSession: model.LoomSession{
				ID: uuid.New(), WorkItemID: uuid.New(), Status: "Prompting", SessionGroup: &group,
				CloseRequestedAt: &requested, CloseStep: &step, CloseWrapUpSentAt: &sent,
			},
			ItemNumber: 23, ItemTitle: "Fix login redirect",
		},
		ProjectKey: "PROJ", ProjectName: "Project", NamespaceSlug: "acme", NamespaceName: "Acme", Role: "member",
	}}

	w := e.serve(http.MethodGet, "/user/agent-sessions/needs-you", "", e.user(""))
	var rows []map[string]any
	srData(t, w, &rows)
	if w.Code != http.StatusOK || len(rows) != 1 {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	r := rows[0]
	if r["close_requested_at"] != "2026-12-17T09:00:00Z" || r["close_step"] != "wrapping_up" ||
		r["close_wrap_up_sent_at"] != "2026-12-17T09:01:00Z" || r["close_skip_wrap_up"] != false || r["status"] != "Prompting" {
		t.Fatalf("closing row: %v", r)
	}
}

func TestAgentSessionHandler_ListMine(t *testing.T) {
	const path = "/user/agent-sessions"
	e := newASHEnv(t, true)
	user := e.user("")

	w := e.serve(http.MethodGet, path, "", user)
	var rows []map[string]any
	srData(t, w, &rows)
	if w.Code != http.StatusOK || rows == nil || len(rows) != 0 {
		t.Fatalf("empty list: %d %s", w.Code, w.Body.String())
	}
	if w := e.serve(http.MethodGet, path, "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", w.Code)
	}
	system := &model.AuthInfo{UserID: uuid.New(), KeyType: model.KeyTypeSystem}
	if w := e.serve(http.MethodGet, path, "", system); w.Code != http.StatusForbidden {
		t.Fatalf("system key: %d", w.Code)
	}

	full := "acme/weaver"
	group := "needs_you"
	label := "Asks you"
	first := model.NeedsYouLoomSession{
		ActiveLoomSession: model.ActiveLoomSession{
			LoomSession: model.LoomSession{ID: uuid.New(), WorkItemID: uuid.New(), Status: "Running"},
			ItemNumber:  23, ItemTitle: "Fix login redirect", RepoFullName: &full,
		},
		ProjectKey: "PROJ", ProjectName: "Project", NamespaceSlug: "acme", NamespaceName: "Acme", Role: "member",
	}
	second := model.NeedsYouLoomSession{
		ActiveLoomSession: model.ActiveLoomSession{
			LoomSession: model.LoomSession{ID: uuid.New(), WorkItemID: uuid.New(), Status: "Waiting", SessionGroup: &group, StatusLabel: &label},
			ItemNumber:  7, ItemTitle: "Tidy the docs",
		},
		ProjectKey: "OTHER", ProjectName: "Other", NamespaceSlug: "beta", NamespaceName: "Beta", Role: "viewer",
	}
	e.sessions.mine = []model.NeedsYouLoomSession{first, second}
	w = e.serve(http.MethodGet, path, "", user)
	rows = nil
	srData(t, w, &rows)
	if w.Code != http.StatusOK || len(rows) != 2 {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	// The handler keeps the order the store gave.
	r := rows[0]
	if r["id"] != first.ID.String() || r["project_key"] != "PROJ" || r["project_name"] != "Project" ||
		r["namespace_slug"] != "acme" || r["namespace_name"] != "Acme" || r["item_number"] != float64(23) ||
		r["can_answer"] != true {
		t.Fatalf("member row: %v", r)
	}
	r = rows[1]
	if r["id"] != second.ID.String() || r["can_answer"] != false || r["session_group"] != "needs_you" {
		t.Fatalf("viewer row: %v", r)
	}
	if r["status_label"] != "Asks you" {
		t.Fatalf("viewer row status_label = %v, want Asks you", r["status_label"])
	}
	if v, ok := rows[0]["status_label"]; !ok || v != nil {
		t.Fatalf("member row status_label = %v (present %v), want the key present as null", v, ok)
	}

	// A system admin may answer on a project they only view, as Send and Answer let them.
	w = e.serve(http.MethodGet, path, "", &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleAdmin})
	rows = nil
	srData(t, w, &rows)
	if w.Code != http.StatusOK || len(rows) != 2 || rows[1]["id"] != second.ID.String() || rows[1]["can_answer"] != true {
		t.Fatalf("system admin's viewer row: %d %s", w.Code, w.Body.String())
	}

	off := newASHEnv(t, false)
	off.sessions.mine = e.sessions.mine
	w = off.serve(http.MethodGet, path, "", off.user(""))
	rows = nil
	srData(t, w, &rows)
	if w.Code != http.StatusOK || rows == nil || len(rows) != 0 {
		t.Fatalf("loom off: %d %s", w.Code, w.Body.String())
	}
}

func TestToActiveAgentSessionResponse_RepositoryName(t *testing.T) {
	name, full := "weaver", "acme/weaver"
	cases := []struct {
		label      string
		name, full *string
		want       *string
	}{
		{"full name wins", &name, &full, &full},
		{"name without a full name", &name, nil, &name},
		{"repository gone", nil, nil, nil},
	}
	for _, c := range cases {
		got := toActiveAgentSessionResponse(&model.ActiveLoomSession{RepoName: c.name, RepoFullName: c.full}).RepositoryName
		if (got == nil) != (c.want == nil) || (got != nil && *got != *c.want) {
			t.Errorf("%s: got %v, want %v", c.label, got, c.want)
		}
	}
}

// Stubs for the cross-namespace repository listing, which these tests never call.
func (f ashNamespaces) List(_ context.Context) ([]model.Namespace, error) { return nil, nil }

func (f ashNSMembers) ListNamespaceIDsByUser(_ context.Context, _ uuid.UUID) ([]uuid.UUID, error) {
	return nil, nil
}

// --- close and archives ---

// startAgent starts an agent session as a member and returns the member.
func (e *ashEnv) startAgent(t *testing.T) *model.AuthInfo {
	t.Helper()
	member := e.starter(model.ProjectRoleMember)
	w := e.serve(http.MethodPost, ashBase+"/", `{"source_repository_id":"`+e.repo.ID.String()+`"}`, member)
	if w.Code != http.StatusCreated {
		t.Fatalf("start: %d %s", w.Code, w.Body.String())
	}
	return member
}

// seedArchive adds an archived session of the item with one stored chat (and,
// when zip is not nil, a stored zip) and returns the session row and chat.
func (e *ashEnv) seedArchive(title string, zip []byte) (*model.LoomSession, model.LoomSessionChat) {
	row := &model.LoomSession{ID: uuid.New(), WorkItemID: e.item.ID, Title: title, Status: "Paused"}
	archived := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	row.ArchivedAt, row.EndedAt = &archived, &archived
	if zip != nil {
		key, n := "loom-archives/"+row.ID.String()+"/chats.zip", int64(len(zip))
		e.store.objects[key] = zip
		row.ArchiveZipKey, row.ArchiveZipBytes = &key, &n
	}
	e.sessions.rows[row.ID] = row
	chat := model.LoomSessionChat{
		ID: uuid.New(), LoomSessionRowID: row.ID, Kind: model.LoomChatConversation,
		LoomChatID: "c1", ConversationID: "c1", IsCurrent: true, LoomBytes: 123, TurnCount: 4,
		StorageKey: "loom-archives/" + row.ID.String() + "/conversations/c1.json",
	}
	e.store.objects[chat.StorageKey] = []byte(`{"turns":[{"id":1}]}`)
	e.chats.rows[row.ID] = []model.LoomSessionChat{chat}
	return row, chat
}

// seedDocument stores a document of the session, with its object, and returns
// the row.
func (e *ashEnv) seedDocument(row *model.LoomSession, kind, path, body string) model.LoomSessionDocument {
	updated := time.Date(2026, 12, 5, 9, 30, 0, 0, time.UTC)
	id := uuid.New()
	doc := model.LoomSessionDocument{
		ID: id, LoomSessionRowID: row.ID, Kind: kind, Path: path, Title: "Title of " + path,
		FlowPlan: "docs/plans/p.md", LoomUpdatedAt: &updated, Bytes: int64(len(body)),
		StorageKey: "loom-documents/" + row.ID.String() + "/" + id.String(), CreatedAt: updated, UpdatedAt: updated,
	}
	e.store.objects[doc.StorageKey] = []byte(body)
	e.docs.rows = append(e.docs.rows, doc)
	return doc
}

func TestAgentSessionHandler_Close(t *testing.T) {
	e := newASHEnv(t, true)
	member := e.startAgent(t)
	viewer := e.user(model.ProjectRoleViewer)

	w := e.serve(http.MethodPost, ashBase+"/close", "", viewer)
	if w.Code != http.StatusForbidden {
		t.Fatalf("viewer close: %d %s", w.Code, w.Body.String())
	}
	w = e.serve(http.MethodPost, ashBase+"/close", "", member)
	var view struct {
		Session map[string]any `json:"session"`
	}
	srData(t, w, &view)
	if w.Code != http.StatusAccepted || view.Session["close_step"] != "wrapping_up" ||
		view.Session["close_requested_at"] == nil || view.Session["close_skip_jobs"] != false || view.Session["close_skip_wrap_up"] != false ||
		view.Session["close_error"] != nil || view.Session["archived_at"] != nil {
		t.Fatalf("close: %d %s", w.Code, w.Body.String())
	}
	if w = e.serve(http.MethodPost, ashBase+"/close", "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated close: %d", w.Code)
	}
}

// A close request may carry {"skip_wrap_up": true}: the row is written closing
// with the wrap-up already skipped, and the 202 shows it.
func TestAgentSessionHandler_Close_SkipWrapUp(t *testing.T) {
	e := newASHEnv(t, true)
	member := e.startAgent(t)

	w := e.serve(http.MethodPost, ashBase+"/close", `{"skip_wrap_up":true}`, member)
	var view struct {
		Session map[string]any `json:"session"`
	}
	srData(t, w, &view)
	if w.Code != http.StatusAccepted || view.Session["close_skip_wrap_up"] != true || view.Session["close_step"] != "wrapping_up" {
		t.Fatalf("close with the skip: %d %s", w.Code, w.Body.String())
	}
	if !reflect.DeepEqual(e.sessions.requestCloseSkips, []bool{true}) {
		t.Errorf("RequestClose skips = %v, want [true]", e.sessions.requestCloseSkips)
	}
}

// The close body is optional; anything but one JSON object holding only a
// boolean skip_wrap_up is a 400 that closes nothing.
func TestAgentSessionHandler_Close_BodyShapes(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		code       int
	}{
		{"no body", "", http.StatusAccepted},
		{"an empty object", `{}`, http.StatusAccepted},
		{"the skip false", `{"skip_wrap_up":false}`, http.StatusAccepted},
		{"an array", `[]`, http.StatusBadRequest},
		{"a string skip", `{"skip_wrap_up":"yes"}`, http.StatusBadRequest},
		{"an unknown field", `{"skip":true}`, http.StatusBadRequest},
		{"two objects", `{"skip_wrap_up":true}{}`, http.StatusBadRequest},
		{"not json", `not json`, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newASHEnv(t, true)
			member := e.startAgent(t)
			w := e.serve(http.MethodPost, ashBase+"/close", tc.body, member)
			if w.Code != tc.code {
				t.Fatalf("close: %d %s, want %d", w.Code, w.Body.String(), tc.code)
			}
			if tc.code != http.StatusAccepted {
				if len(e.sessions.requestCloseSkips) != 0 {
					t.Errorf("RequestClose was called %d times on a refused body", len(e.sessions.requestCloseSkips))
				}
				return
			}
			var view struct {
				Session map[string]any `json:"session"`
			}
			srData(t, w, &view)
			if view.Session["close_skip_wrap_up"] != false {
				t.Errorf("close_skip_wrap_up = %v, want false: %s", view.Session["close_skip_wrap_up"], w.Body.String())
			}
		})
	}
}

// The 202 of a close carries the session's pull request, as the item's GET does.
func TestAgentSessionHandler_Close_CarriesThePullRequest(t *testing.T) {
	e := newASHEnv(t, true)
	member := e.startAgent(t)
	var sessionID uuid.UUID
	for id := range e.sessions.rows {
		sessionID = id
	}
	repoID := uuid.New()
	e.pulls.bySession[sessionID] = &model.PullRequest{RepositoryID: repoID, RepositoryName: "weaver", Number: 12, State: model.PullRequestOpen, Title: "Fix login"}

	w := e.serve(http.MethodPost, ashBase+"/close", "", member)
	if w.Code != http.StatusAccepted {
		t.Fatalf("close: %d %s", w.Code, w.Body.String())
	}
	var view struct {
		PullRequest map[string]any `json:"pull_request"`
	}
	srData(t, w, &view)
	want := map[string]any{"repository_id": repoID.String(), "repository_name": "weaver", "number": float64(12), "state": "open", "title": "Fix login"}
	if !reflect.DeepEqual(view.PullRequest, want) {
		t.Fatalf("pull_request %v, want %v", view.PullRequest, want)
	}
}

func TestAgentSessionHandler_CopyNow(t *testing.T) {
	e := newASHEnv(t, true)
	member := e.startAgent(t)

	w := e.serve(http.MethodPost, ashBase+"/close/copy-now", "", member)
	if w.Code != http.StatusConflict || ashErrorKey(t, w) != "agent_session_not_closing" {
		t.Fatalf("copy-now before close: %d %s", w.Code, w.Body.String())
	}
	if w = e.serve(http.MethodPost, ashBase+"/close", "", member); w.Code != http.StatusAccepted {
		t.Fatalf("close: %d %s", w.Code, w.Body.String())
	}
	for _, row := range e.sessions.rows {
		step := model.LoomCloseStepWaitingJobs
		row.CloseStep = &step
	}
	w = e.serve(http.MethodPost, ashBase+"/close/copy-now", "", member)
	var view struct {
		Session map[string]any `json:"session"`
	}
	srData(t, w, &view)
	if w.Code != http.StatusAccepted || view.Session["close_skip_jobs"] != true || view.Session["close_step"] != "waiting_jobs" {
		t.Fatalf("copy-now: %d %s", w.Code, w.Body.String())
	}
}

func TestAgentSessionHandler_SkipWrapUp(t *testing.T) {
	e := newASHEnv(t, true)
	member := e.startAgent(t)

	w := e.serve(http.MethodPost, ashBase+"/close/skip-wrap-up", "", member)
	if w.Code != http.StatusConflict || ashErrorKey(t, w) != "agent_session_not_closing" {
		t.Fatalf("skip-wrap-up before close: %d %s", w.Code, w.Body.String())
	}
	if w = e.serve(http.MethodPost, ashBase+"/close", "", member); w.Code != http.StatusAccepted {
		t.Fatalf("close: %d %s", w.Code, w.Body.String())
	}
	if w = e.serve(http.MethodPost, ashBase+"/close/skip-wrap-up", "", e.user(model.ProjectRoleViewer)); w.Code != http.StatusForbidden {
		t.Fatalf("viewer skip-wrap-up: %d %s", w.Code, w.Body.String())
	}

	var before struct {
		Session map[string]any `json:"session"`
	}
	w = e.serve(http.MethodGet, ashBase+"/", "", member)
	srData(t, w, &before)
	for _, key := range []string{"close_skip_wrap_up", "close_wrap_up_sent_at"} {
		if _, ok := before.Session[key]; !ok {
			t.Errorf("session JSON lacks %s: %s", key, w.Body.String())
		}
	}

	w = e.serve(http.MethodPost, ashBase+"/close/skip-wrap-up", "", member)
	var view struct {
		Session map[string]any `json:"session"`
	}
	srData(t, w, &view)
	if w.Code != http.StatusAccepted || view.Session["close_skip_wrap_up"] != true || view.Session["close_step"] != "wrapping_up" {
		t.Fatalf("skip-wrap-up: %d %s", w.Code, w.Body.String())
	}
	if sent, ok := view.Session["close_wrap_up_sent_at"]; !ok || sent != nil {
		t.Errorf("close_wrap_up_sent_at must be present and null for a fresh close: %v (present %v)", sent, ok)
	}
}

func TestAgentSessionHandler_SkipWrapUpPastTheStepIsANoOp(t *testing.T) {
	e := newASHEnv(t, true)
	member := e.startAgent(t)
	if w := e.serve(http.MethodPost, ashBase+"/close", "", member); w.Code != http.StatusAccepted {
		t.Fatalf("close: %d %s", w.Code, w.Body.String())
	}
	for _, row := range e.sessions.rows {
		step := model.LoomCloseStepPausing
		row.CloseStep = &step
	}

	w := e.serve(http.MethodPost, ashBase+"/close/skip-wrap-up", "", member)
	var view struct {
		Session map[string]any `json:"session"`
	}
	srData(t, w, &view)
	if w.Code != http.StatusAccepted || view.Session["close_skip_wrap_up"] != false || view.Session["close_step"] != "pausing" {
		t.Fatalf("skip-wrap-up past the step: %d %s", w.Code, w.Body.String())
	}
}

// sendEnv is an env with a live agent session whose loom answers sends with
// sendID. The calls made while starting it are dropped from the log.
func sendEnv(t *testing.T) (*ashEnv, *model.AuthInfo) {
	t.Helper()
	e := newASHEnv(t, true)
	member := e.startAgent(t)
	e.loom.sendID, e.loom.calls = "00000000000000ab", nil
	return e, member
}

// send posts body to the send route, expects 200 and returns the answer's data.
func (e *ashEnv) send(t *testing.T, body string, info *model.AuthInfo) map[string]any {
	t.Helper()
	w := e.serve(http.MethodPost, ashBase+"/send", body, info)
	if w.Code != http.StatusOK {
		t.Fatalf("send %s: %d %s", body, w.Code, w.Body.String())
	}
	var data map[string]any
	srData(t, w, &data)
	return data
}

// undeliveredRaw is loom's session object listing one undelivered message.
func undeliveredRaw(id string, held bool) string {
	return fmt.Sprintf(`{"id":42,"status":"Running","asks":[],"undelivered":[{"id":%q,"mode":"when_finished","held":%t}]}`, id, held)
}

func TestAgentSessionHandler_Send_AnswersLoomsID(t *testing.T) {
	e, member := sendEnv(t)
	data := e.send(t, `{"text":"hi"}`, member)
	want := map[string]any{"id": "00000000000000ab", "command": false}
	if !reflect.DeepEqual(data, want) {
		t.Errorf("data = %v, want %v", data, want)
	}
	if !slices.Equal(e.loom.sentText, []string{"hi"}) || !slices.Equal(e.loom.sentMode, []string{""}) {
		t.Errorf("loom got text %q mode %q", e.loom.sentText, e.loom.sentMode)
	}
}

func TestAgentSessionHandler_Send_EachModeReachesLoom(t *testing.T) {
	for _, mode := range []string{"when_finished", "next_step"} {
		t.Run(mode, func(t *testing.T) {
			e, member := sendEnv(t)
			data := e.send(t, `{"text":"hi","mode":"`+mode+`"}`, member)
			if !slices.Equal(e.loom.sentText, []string{"hi"}) || !slices.Equal(e.loom.sentMode, []string{mode}) {
				t.Errorf("loom got text %q mode %q", e.loom.sentText, e.loom.sentMode)
			}
			if _, ok := data["interrupted"]; ok || !slices.Equal(e.loom.calls, []string{"SendMessage"}) {
				t.Errorf("data %v calls %v, want a send and nothing else", data, e.loom.calls)
			}
		})
	}
}

func TestAgentSessionHandler_Send_UnknownMode400(t *testing.T) {
	e, member := sendEnv(t)
	w := e.serve(http.MethodPost, ashBase+"/send", `{"text":"hi","mode":"soon"}`, member)
	if w.Code != http.StatusBadRequest || ashErrorKey(t, w) != "agent_send_mode_invalid" {
		t.Fatalf("unknown mode: %d %s", w.Code, w.Body.String())
	}
	// A caller who can't write learns nothing about the mode.
	w = e.serve(http.MethodPost, ashBase+"/send", `{"text":"hi","mode":"soon"}`, e.user(model.ProjectRoleViewer))
	if w.Code != http.StatusForbidden {
		t.Fatalf("viewer with an unknown mode: %d %s", w.Code, w.Body.String())
	}
	if len(e.loom.calls) != 0 {
		t.Errorf("loom was called: %v", e.loom.calls)
	}
}

func TestAgentSessionHandler_Send_BodyNotAnObject400(t *testing.T) {
	e, member := sendEnv(t)
	for _, body := range []string{``, `not json`, `null`, `"hi"`, `["hi"]`, `{"text":1}`, `{"text":"hi","mode":2}`, `{"text":"hi"}{}`,
		`{"text":"` + strings.Repeat("a", agentRelayMaxBody) + `"}`} {
		w := e.serve(http.MethodPost, ashBase+"/send", body, member)
		if w.Code != http.StatusBadRequest {
			t.Errorf("body %.40q: %d %s", body, w.Code, w.Body.String())
		}
	}
	if len(e.loom.calls) != 0 {
		t.Errorf("loom was called: %v", e.loom.calls)
	}
}

func TestAgentSessionHandler_Send_LoomFailureFailsTheRequest(t *testing.T) {
	e, member := sendEnv(t)
	e.loom.sendErr = &loom.RejectedError{Status: 400, Message: "too long"}
	w := e.serve(http.MethodPost, ashBase+"/send", `{"text":"hi","mode":"now"}`, member)
	if w.Code != http.StatusBadRequest || ashErrorKey(t, w) != "loom_rejected" {
		t.Fatalf("refused send: %d %s", w.Code, w.Body.String())
	}
	if !slices.Equal(e.loom.calls, []string{"SendMessage"}) {
		t.Errorf("calls = %v, want the send only", e.loom.calls)
	}
	// Every loom has the send route, so its 404 is the session gone.
	e.loom.sendErr = loom.ErrNotFound
	w = e.serve(http.MethodPost, ashBase+"/send", `{"text":"hi"}`, member)
	if ashErrorKey(t, w) != "agent_session_gone" || e.onlyRow(t).EndedAt == nil {
		t.Fatalf("send to a gone session: %d %s", w.Code, w.Body.String())
	}
}

func TestAgentSessionHandler_Send_NowSendsHeldThenInterrupts(t *testing.T) {
	e, member := sendEnv(t)
	e.loom.sessionRaw, e.loom.interrupted = undeliveredRaw(e.loom.sendID, true), true
	data := e.send(t, `{"text":"hi","mode":"now"}`, member)
	want := map[string]any{"id": "00000000000000ab", "command": false, "interrupted": true}
	if !reflect.DeepEqual(data, want) {
		t.Errorf("data = %v, want %v", data, want)
	}
	if !slices.Equal(e.loom.sentMode, []string{"when_finished"}) {
		t.Errorf("mode = %q, want when_finished", e.loom.sentMode)
	}
	if !slices.Equal(e.loom.calls, []string{"SendMessage", "Session", "Interrupt"}) {
		t.Errorf("calls = %v", e.loom.calls)
	}
}

func TestAgentSessionHandler_Send_NowLeavesAnUnheldMessageAlone(t *testing.T) {
	for name, raw := range map[string]string{
		"not listed":     undeliveredRaw("00000000000000cd", true),
		"not held":       undeliveredRaw("00000000000000ab", false),
		"an empty list":  `{"id":42,"status":"Running","asks":[],"undelivered":null}`,
		"no undelivered": `{"id":42,"status":"Running","asks":[]}`,
	} {
		t.Run(name, func(t *testing.T) {
			e, member := sendEnv(t)
			e.loom.sessionRaw, e.loom.interrupted = raw, true
			data := e.send(t, `{"text":"hi","mode":"now"}`, member)
			want := map[string]any{"id": "00000000000000ab", "command": false, "interrupted": false}
			if !reflect.DeepEqual(data, want) {
				t.Errorf("data = %v, want %v", data, want)
			}
			if e.loom.interrupts != 0 {
				t.Errorf("interrupted %d times, want none", e.loom.interrupts)
			}
		})
	}
}

func TestAgentSessionHandler_Send_NowRefusedStillAccepted(t *testing.T) {
	for name, tc := range map[string]struct {
		sessionErr, interruptErr error
		key, message             string
	}{
		"loom refuses the interrupt": {interruptErr: &loom.RejectedError{Status: 409, Message: "an ask is open"}, key: "agent_interrupt_refused", message: "an ask is open"},
		"loom lacks the route":       {interruptErr: loom.ErrNotFound, key: "agent_send_modes_unavailable"},
		"the interrupt times out":    {interruptErr: loom.ErrUnreachable, key: "loom_unreachable"},
		"the answer is unreadable":   {interruptErr: fmt.Errorf("%w: POST /interrupt", loom.ErrInvalidBody), key: "loom_unreachable"},
		"the token is refused":       {interruptErr: loom.ErrUnauthorized, key: "loom_unauthorized"},
		"the session read fails":     {sessionErr: loom.ErrUnreachable, key: "loom_unreachable"},
		"the session read is a 404":  {sessionErr: loom.ErrNotFound, key: "loom_unreachable"},
	} {
		t.Run(name, func(t *testing.T) {
			e, member := sendEnv(t)
			e.loom.sessionRaw = undeliveredRaw(e.loom.sendID, true)
			e.loom.sessionErr, e.loom.interruptErr, e.loom.interrupted = tc.sessionErr, tc.interruptErr, true
			data := e.send(t, `{"text":"hi","mode":"now"}`, member)
			want := map[string]any{"id": "00000000000000ab", "command": false, "interrupted": false,
				"refused": map[string]any{"key": tc.key, "message": tc.message}}
			if !reflect.DeepEqual(data, want) {
				t.Errorf("data = %v, want %v", data, want)
			}
			if e.onlyRow(t).EndedAt != nil {
				t.Error("the session row was ended")
			}
		})
	}
}

func TestAgentSessionHandler_Send_CommandTakesNoMode(t *testing.T) {
	for _, mode := range []string{"next_step", "now", "when_finished"} {
		t.Run(mode, func(t *testing.T) {
			e, member := sendEnv(t)
			e.loom.sessionRaw, e.loom.interrupted = undeliveredRaw(e.loom.sendID, true), true
			data := e.send(t, `{"text":" /compact now","mode":"`+mode+`"}`, member)
			want := map[string]any{"id": "00000000000000ab", "command": true}
			if !reflect.DeepEqual(data, want) {
				t.Errorf("data = %v, want %v", data, want)
			}
			if !slices.Equal(e.loom.sentMode, []string{""}) || !slices.Equal(e.loom.calls, []string{"SendMessage"}) {
				t.Errorf("mode %q calls %v, want one send with no mode", e.loom.sentMode, e.loom.calls)
			}
		})
	}
	for text, command := range map[string]bool{
		"/plugin:skill_name-2": true, "/clear\nand more": true,
		"/tmp/x is broken": false, "/ compact": false, "/": false, "fix /compact": false,
		"/" + strings.Repeat("a", 128): true, "/" + strings.Repeat("a", 129): false,
	} {
		e, member := sendEnv(t)
		body, err := json.Marshal(map[string]string{"text": text, "mode": "next_step"})
		if err != nil {
			t.Fatal(err)
		}
		data := e.send(t, string(body), member)
		wantMode := "next_step"
		if command {
			wantMode = ""
		}
		if data["command"] != command || !slices.Equal(e.loom.sentMode, []string{wantMode}) || !slices.Equal(e.loom.sentText, []string{text}) {
			t.Errorf("%q: command %v mode %q, want command %v", text, data["command"], e.loom.sentMode, command)
		}
	}
}

func TestAgentSessionHandler_SendWhileClosing409(t *testing.T) {
	e := newASHEnv(t, true)
	member := e.startAgent(t)
	if w := e.serve(http.MethodPost, ashBase+"/close", "", member); w.Code != http.StatusAccepted {
		t.Fatalf("close: %d %s", w.Code, w.Body.String())
	}
	w := e.serve(http.MethodPost, ashBase+"/send", `{"text":"hi"}`, member)
	if w.Code != http.StatusConflict || ashErrorKey(t, w) != "agent_session_closing" {
		t.Fatalf("send while closing: %d %s", w.Code, w.Body.String())
	}
}

// ashErrorMessage is the message param of an error answer.
func ashErrorMessage(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var resp struct {
		Error struct {
			Params map[string]string `json:"params"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode error: %v (%s)", err, w.Body.String())
	}
	return resp.Error.Params["message"]
}

// refusesViewerAndClosing posts to path as a viewer (403), then closes the
// session and posts as member (409 agent_session_closing). Loom hears neither.
func (e *ashEnv) refusesViewerAndClosing(t *testing.T, path string, member *model.AuthInfo) {
	t.Helper()
	w := e.serve(http.MethodPost, ashBase+path, "", e.user(model.ProjectRoleViewer))
	if w.Code != http.StatusForbidden {
		t.Fatalf("viewer %s: %d %s", path, w.Code, w.Body.String())
	}
	if w = e.serve(http.MethodPost, ashBase+"/close", "", member); w.Code != http.StatusAccepted {
		t.Fatalf("close: %d %s", w.Code, w.Body.String())
	}
	e.loom.calls = nil
	w = e.serve(http.MethodPost, ashBase+path, "", member)
	if w.Code != http.StatusConflict || ashErrorKey(t, w) != "agent_session_closing" {
		t.Fatalf("%s while closing: %d %s", path, w.Code, w.Body.String())
	}
	if len(e.loom.calls) != 0 {
		t.Errorf("loom was called: %v", e.loom.calls)
	}
}

// wantSendModesUnavailable fails unless w is the answer for a loom without the
// route and the session row is still live.
func (e *ashEnv) wantSendModesUnavailable(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	if w.Code != http.StatusNotFound || ashErrorKey(t, w) != "agent_send_modes_unavailable" {
		t.Fatalf("answer: %d %s", w.Code, w.Body.String())
	}
	if row := e.onlyRow(t); row.EndedAt != nil {
		t.Fatalf("the row was ended at %v", row.EndedAt)
	}
}

func TestAgentSessionHandler_Interrupt(t *testing.T) {
	for _, running := range []bool{true, false} {
		e, member := sendEnv(t)
		e.loom.interrupted = running
		w := e.serve(http.MethodPost, ashBase+"/interrupt", "", member)
		if w.Code != http.StatusOK {
			t.Fatalf("interrupt: %d %s", w.Code, w.Body.String())
		}
		var data map[string]any
		srData(t, w, &data)
		if want := map[string]any{"interrupted": running}; !reflect.DeepEqual(data, want) {
			t.Errorf("data = %v, want %v", data, want)
		}
		if !slices.Equal(e.loom.calls, []string{"Interrupt"}) {
			t.Errorf("calls = %v", e.loom.calls)
		}
	}

	e, member := sendEnv(t)
	e.loom.interruptErr = &loom.RejectedError{Status: 409, Message: "an ask is open"}
	w := e.serve(http.MethodPost, ashBase+"/interrupt", "", member)
	if w.Code != http.StatusConflict || ashErrorKey(t, w) != "agent_interrupt_refused" || ashErrorMessage(t, w) != "an ask is open" {
		t.Fatalf("refused interrupt: %d %s", w.Code, w.Body.String())
	}

	e.loom.interruptErr = nil
	e.refusesViewerAndClosing(t, "/interrupt", member)
}

func TestAgentSessionHandler_Interrupt_Loom404LeavesTheSessionLive(t *testing.T) {
	e, member := sendEnv(t)
	e.loom.interruptErr = loom.ErrNotFound
	e.wantSendModesUnavailable(t, e.serve(http.MethodPost, ashBase+"/interrupt", "", member))
}

const ashCancelPath = "/messages/00000000000000ab/cancel"

func TestAgentSessionHandler_CancelMessage(t *testing.T) {
	e, member := sendEnv(t)
	w := e.serve(http.MethodPost, ashBase+ashCancelPath, "", member)
	if w.Code != http.StatusNoContent || w.Body.Len() != 0 {
		t.Fatalf("cancel: %d %s", w.Code, w.Body.String())
	}
	if !slices.Equal(e.loom.cancelled, []string{"00000000000000ab"}) {
		t.Errorf("cancelled = %v", e.loom.cancelled)
	}

	e.loom.cancelErr = &loom.RejectedError{Status: 409, Message: "it is with Claude"}
	w = e.serve(http.MethodPost, ashBase+ashCancelPath, "", member)
	if w.Code != http.StatusConflict || ashErrorKey(t, w) != "agent_message_not_held" || ashErrorMessage(t, w) != "it is with Claude" {
		t.Fatalf("cancel of a message not held: %d %s", w.Code, w.Body.String())
	}

	// The id goes into loom's URL path, so only loom's own form of one passes.
	e.loom.cancelled, e.loom.calls = nil, nil
	for _, msg := range []string{"zz", url.PathEscape("../../kill"), "00000000000000ab0", "00000000000000ag"} {
		w = e.serve(http.MethodPost, ashBase+"/messages/"+msg+"/cancel", "", member)
		if w.Code != http.StatusBadRequest {
			t.Errorf("msg %q: %d %s", msg, w.Code, w.Body.String())
		}
	}
	if len(e.loom.calls) != 0 {
		t.Errorf("loom was called: %v %v", e.loom.calls, e.loom.cancelled)
	}

	e.loom.cancelErr = nil
	e.refusesViewerAndClosing(t, ashCancelPath, member)
}

func TestAgentSessionHandler_CancelMessage_Loom404LeavesTheSessionLive(t *testing.T) {
	e, member := sendEnv(t)
	e.loom.cancelErr = loom.ErrNotFound
	e.wantSendModesUnavailable(t, e.serve(http.MethodPost, ashBase+ashCancelPath, "", member))
}

const ashNowPath = "/messages/00000000000000ab/now"

// waitingRaw is loom's session object listing one undelivered message, ab.
func waitingRaw(mode string, held bool, failed string) string {
	return fmt.Sprintf(`{"id":42,"status":"Running","asks":[],"undelivered":[{"id":"00000000000000ab","mode":%q,"held":%t,"failed":%q}]}`, mode, held, failed)
}

func TestAgentSessionHandler_MessageNow(t *testing.T) {
	for name, raw := range map[string]string{
		"held until the turn ends": waitingRaw("when_finished", true, ""),
		"waiting for a next step":  waitingRaw("next_step", false, ""),
	} {
		t.Run(name, func(t *testing.T) {
			e, member := sendEnv(t)
			e.loom.sessionRaw, e.loom.interrupted = raw, true
			w := e.serve(http.MethodPost, ashBase+ashNowPath, "", member)
			if w.Code != http.StatusOK {
				t.Fatalf("now: %d %s", w.Code, w.Body.String())
			}
			var data map[string]any
			srData(t, w, &data)
			if want := map[string]any{"interrupted": true}; !reflect.DeepEqual(data, want) {
				t.Errorf("data = %v, want %v", data, want)
			}
			if !slices.Equal(e.loom.calls, []string{"Session", "Interrupt"}) {
				t.Errorf("calls = %v", e.loom.calls)
			}
		})
	}

	// A message that is not waiting may already be with Claude: nothing is cut.
	for name, raw := range map[string]string{
		"already handed to Claude": waitingRaw("when_finished", false, ""),
		"failed while held":        waitingRaw("when_finished", true, "no such pane"),
		"a failed next step":       waitingRaw("next_step", false, "no such pane"),
		"not listed":               undeliveredRaw("00000000000000cd", true),
		"a loom with no list":      `{"id":42,"status":"Running","asks":[]}`,
	} {
		t.Run(name, func(t *testing.T) {
			e, member := sendEnv(t)
			e.loom.sessionRaw, e.loom.interrupted = raw, true
			w := e.serve(http.MethodPost, ashBase+ashNowPath, "", member)
			if w.Code != http.StatusConflict || ashErrorKey(t, w) != "agent_message_not_waiting" {
				t.Fatalf("now: %d %s", w.Code, w.Body.String())
			}
			if e.loom.interrupts != 0 {
				t.Errorf("interrupted %d times, want none", e.loom.interrupts)
			}
		})
	}

	// The session read and the interrupt fail as interrupt's own do.
	for name, tc := range map[string]struct {
		sessionErr, interruptErr error
		code                     int
		key                      string
	}{
		"the session read fails":     {sessionErr: loom.ErrUnreachable, code: http.StatusServiceUnavailable, key: "loom_unreachable"},
		"loom refuses the interrupt": {interruptErr: &loom.RejectedError{Status: 409, Message: "an ask is open"}, code: http.StatusConflict, key: "agent_interrupt_refused"},
	} {
		t.Run(name, func(t *testing.T) {
			e, member := sendEnv(t)
			e.loom.sessionRaw = waitingRaw("when_finished", true, "")
			e.loom.sessionErr, e.loom.interruptErr = tc.sessionErr, tc.interruptErr
			w := e.serve(http.MethodPost, ashBase+ashNowPath, "", member)
			if w.Code != tc.code || ashErrorKey(t, w) != tc.key {
				t.Fatalf("now: %d %s", w.Code, w.Body.String())
			}
		})
	}

	e, member := sendEnv(t)
	e.loom.sessionRaw = waitingRaw("when_finished", true, "")
	for _, msg := range []string{"zz", url.PathEscape("../../kill")} {
		w := e.serve(http.MethodPost, ashBase+"/messages/"+msg+"/now", "", member)
		if w.Code != http.StatusBadRequest {
			t.Errorf("msg %q: %d %s", msg, w.Code, w.Body.String())
		}
	}
	if len(e.loom.calls) != 0 {
		t.Errorf("loom was called: %v", e.loom.calls)
	}
	e.refusesViewerAndClosing(t, ashNowPath, member)
}

func TestAgentSessionHandler_MessageNow_Loom404LeavesTheSessionLive(t *testing.T) {
	for name, tc := range map[string]struct{ sessionErr, interruptErr error }{
		"from the session read": {sessionErr: loom.ErrNotFound},
		"from the interrupt":    {interruptErr: loom.ErrNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			e, member := sendEnv(t)
			e.loom.sessionRaw = waitingRaw("when_finished", true, "")
			e.loom.sessionErr, e.loom.interruptErr = tc.sessionErr, tc.interruptErr
			e.wantSendModesUnavailable(t, e.serve(http.MethodPost, ashBase+ashNowPath, "", member))
		})
	}
}

func TestAgentSessionHandler_ListArchives(t *testing.T) {
	e := newASHEnv(t, true)
	viewer := e.user(model.ProjectRoleViewer)

	w := e.serve(http.MethodGet, ashBase+"/archives", "", viewer)
	var empty []any
	srData(t, w, &empty)
	if w.Code != http.StatusOK || empty == nil || len(empty) != 0 {
		t.Fatalf("no archives: %d %s", w.Code, w.Body.String())
	}

	withZip, chat := e.seedArchive("[PROJ-23] Fix login", []byte("PK-zip"))
	w = e.serve(http.MethodGet, ashBase+"/archives", "", viewer)
	var list []struct {
		Session map[string]any `json:"session"`
		Chats   []struct {
			ID        string `json:"id"`
			Kind      string `json:"kind"`
			IsCurrent bool   `json:"is_current"`
			Bytes     int64  `json:"bytes"`
			TurnCount int    `json:"turn_count"`
		} `json:"chats"`
		Zip *struct {
			Bytes int64 `json:"bytes"`
		} `json:"zip"`
	}
	srData(t, w, &list)
	if w.Code != http.StatusOK || len(list) != 1 {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	got := list[0]
	if got.Session["id"] != withZip.ID.String() || got.Session["archived_at"] != "2026-12-03T10:00:00Z" ||
		len(got.Chats) != 1 || got.Chats[0].ID != chat.ID.String() || got.Chats[0].Kind != model.LoomChatConversation ||
		!got.Chats[0].IsCurrent || got.Chats[0].Bytes != 123 || got.Chats[0].TurnCount != 4 ||
		got.Zip == nil || got.Zip.Bytes != int64(len("PK-zip")) {
		t.Fatalf("archive: %s", w.Body.String())
	}

	// A session archived without a zip serializes "zip": null.
	delete(e.sessions.rows, withZip.ID)
	e.seedArchive("[PROJ-23] No zip", nil)
	w = e.serve(http.MethodGet, ashBase+"/archives", "", viewer)
	if w.Code != http.StatusOK || !bytes.Contains(w.Body.Bytes(), []byte(`"zip":null`)) {
		t.Fatalf("no zip: %d %s", w.Code, w.Body.String())
	}
	if w = e.serve(http.MethodGet, ashBase+"/archives", "", e.user("")); w.Code != http.StatusNotFound {
		t.Fatalf("non-member: %d", w.Code)
	}
}

func TestAgentSessionHandler_ListArchives_Usage(t *testing.T) {
	e := newASHEnv(t, true)
	viewer := e.user(model.ProjectRoleViewer)
	row, _ := e.seedArchive("[PROJ-23] Fix login", nil)
	row.Usage = &model.LoomSessionUsage{Account: "work", USD: 3.25}

	w := e.serve(http.MethodGet, ashBase+"/archives", "", viewer)
	var list []struct {
		Session struct {
			Usage *struct {
				Account string  `json:"account"`
				USD     float64 `json:"usd"`
			} `json:"usage"`
		} `json:"session"`
	}
	srData(t, w, &list)
	if w.Code != http.StatusOK || len(list) != 1 {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	if u := list[0].Session.Usage; u == nil || u.Account != "work" || u.USD != 3.25 {
		t.Fatalf("archive usage: %s", w.Body.String())
	}
}

func TestAgentSessionHandler_ArchiveChat(t *testing.T) {
	e := newASHEnv(t, true)
	viewer := e.user(model.ProjectRoleViewer)
	row, chat := e.seedArchive("[PROJ-23] Fix login", nil)

	w := e.serve(http.MethodGet, ashBase+"/archives/"+row.ID.String()+"/chats/"+chat.ID.String(), "", viewer)
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/json" ||
		w.Body.String() != `{"turns":[{"id":1}]}` {
		t.Fatalf("archived chat: %d %q %s", w.Code, w.Header().Get("Content-Type"), w.Body.String())
	}
}

func TestAgentSessionHandler_ArchiveChat_OtherItem404(t *testing.T) {
	e := newASHEnv(t, true)
	viewer := e.user(model.ProjectRoleViewer)
	row, chat := e.seedArchive("[PROJ-23] Fix login", nil)
	row.WorkItemID = uuid.New() // another item's session

	w := e.serve(http.MethodGet, ashBase+"/archives/"+row.ID.String()+"/chats/"+chat.ID.String(), "", viewer)
	if w.Code != http.StatusNotFound || ashErrorKey(t, w) != "agent_archive_not_found" {
		t.Fatalf("other item: %d %s", w.Code, w.Body.String())
	}
	w = e.serve(http.MethodGet, ashBase+"/archives/"+row.ID.String()+"/zip", "", viewer)
	if w.Code != http.StatusNotFound || ashErrorKey(t, w) != "agent_archive_not_found" {
		t.Fatalf("other item zip: %d %s", w.Code, w.Body.String())
	}
}

func TestAgentSessionHandler_ArchiveChat_BadUUID400(t *testing.T) {
	e := newASHEnv(t, true)
	viewer := e.user(model.ProjectRoleViewer)
	row, chat := e.seedArchive("[PROJ-23] Fix login", []byte("zip"))
	for _, path := range []string{
		"/archives/nope/chats/" + chat.ID.String(),
		"/archives/" + row.ID.String() + "/chats/nope",
		"/archives/nope/zip",
	} {
		w := e.serve(http.MethodGet, ashBase+path, "", viewer)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
	}
}

func TestAgentSessionHandler_ArchiveZip(t *testing.T) {
	e := newASHEnv(t, true)
	viewer := e.user(model.ProjectRoleViewer)
	row, _ := e.seedArchive("[PROJ-1] Fix: login/redirect", []byte("PK-zip-bytes"))

	w := e.serve(http.MethodGet, ashBase+"/archives/"+row.ID.String()+"/zip", "", viewer)
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/zip" ||
		w.Header().Get("Content-Disposition") != `attachment; filename="-PROJ-1--Fix--login-redirect-chats.zip"` ||
		w.Header().Get("Content-Length") != "12" || w.Body.String() != "PK-zip-bytes" {
		t.Fatalf("zip: %d %v %q", w.Code, w.Header(), w.Body.String())
	}

	noZip, _ := e.seedArchive("[PROJ-23] No zip", nil)
	w = e.serve(http.MethodGet, ashBase+"/archives/"+noZip.ID.String()+"/zip", "", viewer)
	if w.Code != http.StatusNotFound || ashErrorKey(t, w) != "agent_archive_not_found" {
		t.Fatalf("no zip: %d %s", w.Code, w.Body.String())
	}
}

// --- agent environment variables ---

// putEnv stores a secret variable named name, holding value, on the owner of
// scope: the harness's namespace, project or repository.
func (e *ashEnv) putEnv(t *testing.T, scope, name, value string) {
	t.Helper()
	enc, err := e.cipher.Encrypt(value)
	if err != nil {
		t.Fatal(err)
	}
	v := model.AgentEnvVar{ID: uuid.New(), Scope: scope, Name: name, Secret: true, ValueEnc: enc}
	switch scope {
	case model.AgentEnvScopeNamespace:
		v.NamespaceID = &e.nsID
	case model.AgentEnvScopeProject:
		v.ProjectID = &e.projectID
	default:
		v.RepositoryID = &e.repo.ID
	}
	e.envStore.vars = append(e.envStore.vars, v)
}

// seedEnv is the world of the launch tests: R_ONLY on the repository; N_DEF on
// the namespace, a default; P_OFF on the project, not a default; CLASH on the
// project and the repository; NP on the namespace and the project.
func (e *ashEnv) seedEnv(t *testing.T) {
	t.Helper()
	e.putEnv(t, model.AgentEnvScopeRepository, "R_ONLY", "plain-r-only-value")
	e.putEnv(t, model.AgentEnvScopeNamespace, "N_DEF", "plain-n-def-value")
	e.putEnv(t, model.AgentEnvScopeProject, "P_OFF", "plain-p-off-value")
	e.putEnv(t, model.AgentEnvScopeProject, "CLASH", "plain-clash-project-value")
	e.putEnv(t, model.AgentEnvScopeRepository, "CLASH", "plain-clash-repo-value")
	e.putEnv(t, model.AgentEnvScopeNamespace, "NP", "plain-np-namespace-value")
	e.putEnv(t, model.AgentEnvScopeProject, "NP", "plain-np-project-value")
	e.envStore.defaults[e.repo.ID] = []string{"N_DEF"}
}

// onlyRow is the one session row the fake holds.
func (e *ashEnv) onlyRow(t *testing.T) *model.LoomSession {
	t.Helper()
	if len(e.sessions.rows) != 1 {
		t.Fatalf("want one session row, have %d", len(e.sessions.rows))
	}
	for _, r := range e.sessions.rows {
		return r
	}
	return nil
}

// nothingCreated fails unless the start left no row, no minted key and no loom create.
func (e *ashEnv) nothingCreated(t *testing.T) {
	t.Helper()
	if len(e.sessions.rows) != 0 || e.minted != 0 || len(e.loom.created) != 0 {
		t.Fatalf("a refused start left %d rows, %d keys, %d loom creates", len(e.sessions.rows), e.minted, len(e.loom.created))
	}
}

func TestAgentSessionLaunchOptions_EnvDefaultsAndClashes(t *testing.T) {
	e := newASHEnv(t, true)
	e.loom.launch = loom.LaunchDefaults{Account: "work", Accounts: []string{"default", "work"}, UsageStaleAfterS: 240}
	member := e.user(model.ProjectRoleMember)

	w := e.serve(http.MethodGet, ashBase+"/launch-options", "", member)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"env":[]`) {
		t.Fatalf("nothing in reach: %d %s", w.Code, w.Body.String())
	}

	e.seedEnv(t)
	w = e.serve(http.MethodGet, ashBase+"/launch-options", "", member)
	var got struct {
		Account          string   `json:"account"`
		Accounts         []string `json:"accounts"`
		UsageStaleAfterS int      `json:"usage_stale_after_s"`
		Env              []struct {
			Name    string `json:"name"`
			Secret  bool   `json:"secret"`
			Owner   string `json:"owner"`
			Default bool   `json:"default"`
		} `json:"env"`
	}
	srData(t, w, &got)
	if w.Code != http.StatusOK || got.Account != "work" || strings.Join(got.Accounts, ",") != "default,work" || got.UsageStaleAfterS != 240 {
		t.Fatalf("the loom fields: %d %s", w.Code, w.Body.String())
	}
	type opt struct {
		name, owner string
		def         bool
	}
	want := []opt{{"CLASH", "repository", true}, {"NP", "project", false}, {"N_DEF", "namespace", true}, {"P_OFF", "project", false}, {"R_ONLY", "repository", true}}
	if len(got.Env) != len(want) {
		t.Fatalf("env: %s", w.Body.String())
	}
	for i, o := range got.Env {
		if o.Name != want[i].name || o.Owner != want[i].owner || o.Default != want[i].def || !o.Secret {
			t.Errorf("env[%d] = %+v, want %+v", i, o, want[i])
		}
	}
	if strings.Contains(w.Body.String(), "plain-") {
		t.Fatalf("launch options leak a value: %s", w.Body.String())
	}
}

func TestAgentSessionLaunchOptions_EnvStoreError(t *testing.T) {
	e := newASHEnv(t, true)
	e.envStore.listInReachErr = errors.New("db down")
	if w := e.serve(http.MethodGet, ashBase+"/launch-options", "", e.user(model.ProjectRoleMember)); w.Code != http.StatusInternalServerError {
		t.Fatalf("store error: %d %s", w.Code, w.Body.String())
	}
}

func TestAgentSessionStart_EnvAbsentGetsDefaults(t *testing.T) {
	e := newASHEnv(t, true)
	e.seedEnv(t)
	w := e.serve(http.MethodPost, ashBase+"/", `{}`, e.starter(model.ProjectRoleMember))
	if w.Code != http.StatusCreated {
		t.Fatalf("start: %d %s", w.Code, w.Body.String())
	}
	if got := strings.Join(e.onlyRow(t).EnvNames, ","); got != "CLASH,N_DEF,R_ONLY" {
		t.Fatalf("env names: %q", got)
	}
}

func TestAgentSessionStart_EnvPicks(t *testing.T) {
	e := newASHEnv(t, true)
	e.seedEnv(t)
	w := e.serve(http.MethodPost, ashBase+"/", `{"env":[]}`, e.starter(model.ProjectRoleMember))
	if w.Code != http.StatusCreated {
		t.Fatalf("start with []: %d %s", w.Code, w.Body.String())
	}
	if got := e.onlyRow(t).EnvNames; got == nil || len(got) != 0 {
		t.Fatalf("env names with []: %#v", got)
	}

	e = newASHEnv(t, true)
	e.seedEnv(t)
	w = e.serve(http.MethodPost, ashBase+"/", `{"env":["P_OFF","R_ONLY","P_OFF"]}`, e.starter(model.ProjectRoleMember))
	if w.Code != http.StatusCreated {
		t.Fatalf("start with picks: %d %s", w.Code, w.Body.String())
	}
	if got := strings.Join(e.onlyRow(t).EnvNames, ","); got != "P_OFF,R_ONLY" {
		t.Fatalf("env names: %q", got)
	}
}

func TestAgentSessionStart_EnvRefusedBeforeAnything(t *testing.T) {
	many := make([]string, model.MaxAgentEnvNames+1)
	for i := range many {
		many[i] = `"R_ONLY"`
	}
	cases := []struct {
		name, body string
		storeErr   error
		status     int
		key        string
	}{
		{"unknown name", `{"env":["NOPE"]}`, nil, http.StatusBadRequest, "agent_env_pick_unknown"},
		{"invalid name", `{"env":["1A"]}`, nil, http.StatusBadRequest, "agent_env_name_invalid"},
		{"too many", `{"env":[` + strings.Join(many, ",") + `]}`, nil, http.StatusBadRequest, "agent_env_picks_too_many"},
		{"store error", `{}`, errors.New("db down"), http.StatusInternalServerError, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newASHEnv(t, true)
			e.seedEnv(t)
			e.envStore.listInReachErr = tc.storeErr
			w := e.serve(http.MethodPost, ashBase+"/", tc.body, e.starter(model.ProjectRoleMember))
			if w.Code != tc.status || (tc.key != "" && ashErrorKey(t, w) != tc.key) {
				t.Fatalf("%d %s", w.Code, w.Body.String())
			}
			e.nothingCreated(t)
		})
	}
	// The unknown name is named in the error's params.
	e := newASHEnv(t, true)
	w := e.serve(http.MethodPost, ashBase+"/", `{"env":["NOPE"]}`, e.starter(model.ProjectRoleMember))
	if !strings.Contains(w.Body.String(), `"name":"NOPE"`) {
		t.Fatalf("the error carries the name: %s", w.Body.String())
	}
}

func TestAgentSessionStart_EnvFileSwitchAndPrompt(t *testing.T) {
	e := newASHEnv(t, true)
	e.seedEnv(t)
	member := e.starter(model.ProjectRoleMember)
	if w := e.serve(http.MethodPost, ashBase+"/", `{"env":["R_ONLY","P_OFF"]}`, member); w.Code != http.StatusCreated {
		t.Fatalf("start with picks: %d %s", w.Code, w.Body.String())
	}
	req := e.loom.created[0]
	if got := req.MCPServers["weaver"].Env["WEAVER_ENV_FILE"]; got != ".env" {
		t.Fatalf("WEAVER_ENV_FILE with picks: %q", got)
	}
	if !strings.Contains(req.Prompt, "## Environment") || !strings.Contains(req.Prompt, "P_OFF, R_ONLY") {
		t.Fatalf("the prompt names the picks:\n%s", req.Prompt)
	}
	if strings.Contains(req.Prompt, "plain-") {
		t.Fatalf("the prompt holds a value:\n%s", req.Prompt)
	}

	e = newASHEnv(t, true)
	e.seedEnv(t)
	if w := e.serve(http.MethodPost, ashBase+"/", `{"env":[]}`, e.starter(model.ProjectRoleMember)); w.Code != http.StatusCreated {
		t.Fatalf("start with []: %d %s", w.Code, w.Body.String())
	}
	req = e.loom.created[0]
	if got := req.MCPServers["weaver"].Env["WEAVER_ENV_FILE"]; got != ".env" {
		t.Fatalf("WEAVER_ENV_FILE with []: %q", got)
	}
	if strings.Contains(req.Prompt, "## Environment") {
		t.Fatalf("no variables, no section:\n%s", req.Prompt)
	}
}

// TestAgentSessionStart_AgentBotCantPickEnv: the agent bot, assigned to the
// item (it can assign itself through update_items), may start a session but
// never choose its variables; a start without env gets the defaults.
func TestAgentSessionStart_AgentBotCantPickEnv(t *testing.T) {
	botInfo := func(e *ashEnv) *model.AuthInfo {
		info := e.starter(model.ProjectRoleMember)
		info.Email = "Agent@Example.com" // the configured agent user, matched case-insensitively
		info.KeyType = model.KeyTypeUser
		return info
	}

	e := newASHEnv(t, true)
	e.seedEnv(t)
	w := e.serve(http.MethodPost, ashBase+"/", `{"env":["R_ONLY"]}`, botInfo(e))
	if w.Code != http.StatusForbidden || ashErrorKey(t, w) != "agent_env_agent_refused" {
		t.Fatalf("bot start with env: %d %s", w.Code, w.Body.String())
	}
	e.nothingCreated(t)

	e = newASHEnv(t, true)
	e.seedEnv(t)
	w = e.serve(http.MethodPost, ashBase+"/", `{"env":[]}`, botInfo(e))
	if w.Code != http.StatusForbidden || ashErrorKey(t, w) != "agent_env_agent_refused" {
		t.Fatalf("bot start with env []: %d %s", w.Code, w.Body.String())
	}
	e.nothingCreated(t)

	e = newASHEnv(t, true)
	e.seedEnv(t)
	w = e.serve(http.MethodPost, ashBase+"/", `{}`, botInfo(e))
	if w.Code != http.StatusCreated {
		t.Fatalf("bot start without env: %d %s", w.Code, w.Body.String())
	}
	if got := strings.Join(e.onlyRow(t).EnvNames, ","); got != "CLASH,N_DEF,R_ONLY" {
		t.Fatalf("a bot start gets the defaults: %q", got)
	}
}

// An agent user starts no session, whatever it asks for and whether or not the
// item is assigned to it: the refusal comes before the other checks.
func TestPlanStartFor_AgentUserRefused(t *testing.T) {
	e := newASHEnv(t, true)
	e.seedEnv(t)
	e.withAgents(ashSessionAgent("implementer", "Implementer"))
	agent := e.user(model.ProjectRoleMember)
	agent.Kind, agent.KeyType = model.UserKindAgent, model.KeyTypeUser

	refused := func(body string) {
		t.Helper()
		w := e.serve(http.MethodPost, ashBase+"/", body, agent)
		assertRefused(t, w, http.StatusBadRequest, "agent_user_not_allowed")
		e.nothingCreated(t)
	}
	refused(`{}`) // not the assignee
	e.item.AssigneeID = &agent.UserID
	refused(`{}`)
	refused(`{"env":["R_ONLY"]}`)
	refused(`{"agent":"implementer"}`)
}

// --- mockup ---

const ashMockupPage = `{"screen":"layout.html","changed":"2026-12-11T10:00:00Z","html":"<h2>hi</h2>"}`

func TestAgentSessionHandler_Mockup(t *testing.T) {
	e := newASHEnv(t, true)
	viewer := e.user(model.ProjectRoleViewer)

	w := e.serve(http.MethodGet, ashBase+"/mockup", "", viewer)
	if w.Code != http.StatusNotFound || ashErrorKey(t, w) != "agent_session_not_found" {
		t.Fatalf("mockup before start: %d %s", w.Code, w.Body.String())
	}

	e.startAgent(t)
	e.loom.mockupRaw = ashMockupPage
	w = e.serve(http.MethodGet, ashBase+"/mockup", "", viewer)
	var page struct {
		Screen string `json:"screen"`
		HTML   string `json:"html"`
	}
	srData(t, w, &page)
	if w.Code != http.StatusOK || page.Screen != "layout.html" || page.HTML != "<h2>hi</h2>" {
		t.Fatalf("mockup: %d %s", w.Code, w.Body.String())
	}

	// A user with no project role is refused as the turns route refuses them.
	stranger := e.user("")
	turns := e.serve(http.MethodGet, ashBase+"/turns", "", stranger)
	w = e.serve(http.MethodGet, ashBase+"/mockup", "", stranger)
	if w.Code == http.StatusOK || w.Code != turns.Code {
		t.Fatalf("stranger: mockup %d, turns %d", w.Code, turns.Code)
	}
	refusal := func(w *httptest.ResponseRecorder) string {
		t.Helper()
		var body struct {
			Error struct {
				Code     string `json:"code"`
				ErrorKey string `json:"error_key"`
			} `json:"error"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.Error.Code == "" {
			t.Fatalf("no error code in %s (%v)", w.Body.String(), err)
		}
		return body.Error.Code + " " + body.Error.ErrorKey
	}
	if got, want := refusal(w), refusal(turns); got != want {
		t.Fatalf("stranger: mockup refused with %q, turns with %q", got, want)
	}
}

func TestAgentSessionHandler_Mockup_LoomErrors(t *testing.T) {
	rejected := &loom.RejectedError{Status: 409, Message: "no brainstorm companion is running in this session's worktree"}
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantKey    string
	}{
		{"rejected", rejected, http.StatusConflict, "loom_rejected"},
		{"unreachable", loom.ErrUnreachable, http.StatusServiceUnavailable, "loom_unreachable"},
		{"unauthorized", loom.ErrUnauthorized, 0, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newASHEnv(t, true)
			viewer := e.user(model.ProjectRoleViewer)
			e.startAgent(t)
			if tc.wantStatus == 0 {
				e.loom.turnsErr = tc.err
				turns := e.serve(http.MethodGet, ashBase+"/turns", "", viewer)
				e.loom.turnsErr = nil
				tc.wantStatus, tc.wantKey = turns.Code, ashErrorKey(t, turns)
				if tc.wantKey != "loom_unauthorized" {
					t.Fatalf("turns for ErrUnauthorized: %d %s", turns.Code, turns.Body.String())
				}
			}
			e.loom.mockupErr = tc.err
			w := e.serve(http.MethodGet, ashBase+"/mockup", "", viewer)
			if w.Code != tc.wantStatus || ashErrorKey(t, w) != tc.wantKey {
				t.Fatalf("mockup: %d %s, want %d %s", w.Code, w.Body.String(), tc.wantStatus, tc.wantKey)
			}
			if tc.err == rejected && !strings.Contains(w.Body.String(), rejected.Message) {
				t.Fatalf("body lacks loom's reason: %s", w.Body.String())
			}
		})
	}
}

// A loom without the mockup route answers 404 for a session that is live, so
// the read must not end the row the way the turns route does.
func TestAgentSessionHandler_Mockup_Loom404LeavesTheSessionLive(t *testing.T) {
	e := newASHEnv(t, true)
	viewer := e.user(model.ProjectRoleViewer)
	e.startAgent(t)
	e.loom.mockupErr = loom.ErrNotFound

	w := e.serve(http.MethodGet, ashBase+"/mockup", "", viewer)
	if w.Code != http.StatusNotFound || ashErrorKey(t, w) != "agent_mockup_unavailable" {
		t.Fatalf("mockup: %d %s", w.Code, w.Body.String())
	}
	if row := e.onlyRow(t); row.EndedAt != nil {
		t.Fatalf("the row was ended at %v", row.EndedAt)
	}
	w = e.serve(http.MethodGet, ashBase+"/", "", viewer)
	var view struct {
		Session map[string]any `json:"session"`
	}
	srData(t, w, &view)
	if w.Code != http.StatusOK || view.Session["ended_at"] != nil {
		t.Fatalf("get after: %d %s", w.Code, w.Body.String())
	}
}

// --- diff ---

const ashPatch = `{"base":"6aebaa2","files":[{"path":"a.go","old_path":"","status":"M","binary":false,"added":1,"removed":0,"hunks":[{"header":"@@ -1 +1,2 @@","lines":[" a","+b"],"cut":null}],"omitted":""}]}`

func TestAgentSessionHandler_Diff(t *testing.T) {
	e := newASHEnv(t, true)
	viewer := e.user(model.ProjectRoleViewer)

	w := e.serve(http.MethodGet, ashBase+"/diff", "", viewer)
	if w.Code != http.StatusNotFound || ashErrorKey(t, w) != "agent_session_not_found" {
		t.Fatalf("diff before start: %d %s", w.Code, w.Body.String())
	}

	e.startAgent(t)
	e.loom.diffRaw = ashPatch
	w = e.serve(http.MethodGet, ashBase+"/diff", "", viewer)
	var patch struct {
		Base  string `json:"base"`
		Files []struct {
			Path string `json:"path"`
		} `json:"files"`
	}
	srData(t, w, &patch)
	if w.Code != http.StatusOK || patch.Base != "6aebaa2" || len(patch.Files) != 1 || patch.Files[0].Path != "a.go" {
		t.Fatalf("diff: %d %s", w.Code, w.Body.String())
	}

	// A user with no project role is refused as the turns route refuses them.
	stranger := e.user("")
	turns := e.serve(http.MethodGet, ashBase+"/turns", "", stranger)
	w = e.serve(http.MethodGet, ashBase+"/diff", "", stranger)
	if w.Code == http.StatusOK || w.Code != turns.Code {
		t.Fatalf("stranger: diff %d, turns %d", w.Code, turns.Code)
	}
}

func TestAgentSessionHandler_Diff_LoomErrors(t *testing.T) {
	rejected := &loom.RejectedError{Status: 409, Message: "the worktree is gone"}
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantKey    string
	}{
		{"rejected", rejected, http.StatusConflict, "loom_rejected"},
		{"unreachable", loom.ErrUnreachable, http.StatusServiceUnavailable, "loom_unreachable"},
		{"unreadable", fmt.Errorf("%w: GET /sessions/1/diff", loom.ErrInvalidBody), http.StatusServiceUnavailable, "agent_diff_unreadable"},
		{"unauthorized", loom.ErrUnauthorized, 0, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newASHEnv(t, true)
			viewer := e.user(model.ProjectRoleViewer)
			e.startAgent(t)
			if tc.wantStatus == 0 {
				e.loom.turnsErr = tc.err
				turns := e.serve(http.MethodGet, ashBase+"/turns", "", viewer)
				e.loom.turnsErr = nil
				tc.wantStatus, tc.wantKey = turns.Code, ashErrorKey(t, turns)
				if tc.wantKey != "loom_unauthorized" {
					t.Fatalf("turns for ErrUnauthorized: %d %s", turns.Code, turns.Body.String())
				}
			}
			e.loom.diffErr = tc.err
			w := e.serve(http.MethodGet, ashBase+"/diff", "", viewer)
			if w.Code != tc.wantStatus || ashErrorKey(t, w) != tc.wantKey {
				t.Fatalf("diff: %d %s, want %d %s", w.Code, w.Body.String(), tc.wantStatus, tc.wantKey)
			}
			if tc.err == rejected && !strings.Contains(w.Body.String(), rejected.Message) {
				t.Fatalf("body lacks loom's reason: %s", w.Body.String())
			}
		})
	}
}

// The page's against reaches loom as it was sent, and a read without one asks loom
// for the full diff as before.
func TestAgentSessionHandler_Diff_RelaysAgainst(t *testing.T) {
	e := newASHEnv(t, true)
	viewer := e.user(model.ProjectRoleViewer)
	e.startAgent(t)
	e.loom.diffRaw = `{"base":"6aebaa2","head":"","against":"head","files":[]}`

	w := e.serve(http.MethodGet, ashBase+"/diff?against=head", "", viewer)
	if w.Code != http.StatusOK || e.loom.diffAgainst != "head" {
		t.Fatalf("against=head: %d %s, loom asked %q", w.Code, w.Body.String(), e.loom.diffAgainst)
	}
	if !strings.Contains(w.Body.String(), `"against":"head"`) {
		t.Fatalf("loom's against not relayed: %s", w.Body.String())
	}
	w = e.serve(http.MethodGet, ashBase+"/diff", "", viewer)
	if w.Code != http.StatusOK || e.loom.diffAgainst != "" {
		t.Fatalf("plain diff: %d %s, loom asked %q", w.Code, w.Body.String(), e.loom.diffAgainst)
	}
}

// An against loom doesn't know is refused before loom is asked, and only once the
// caller may read the session, so it tells a stranger nothing.
func TestAgentSessionHandler_Diff_BadAgainst(t *testing.T) {
	e := newASHEnv(t, true)
	viewer := e.user(model.ProjectRoleViewer)

	w := e.serve(http.MethodGet, ashBase+"/diff?against=tip", "", viewer)
	if w.Code != http.StatusNotFound || ashErrorKey(t, w) != "agent_session_not_found" {
		t.Fatalf("before start: %d %s", w.Code, w.Body.String())
	}
	e.startAgent(t)
	w = e.serve(http.MethodGet, ashBase+"/diff?against=tip", "", viewer)
	if w.Code != http.StatusBadRequest || ashErrorKey(t, w) != "agent_diff_against_invalid" {
		t.Fatalf("against=tip: %d %s", w.Code, w.Body.String())
	}
	if e.loom.diffCalls != 0 {
		t.Fatalf("loom was asked %d times", e.loom.diffCalls)
	}
}

// A loom without the diff route answers 404 for a session that is live, so
// the read must not end the row the way the turns route does.
func TestAgentSessionHandler_Diff_Loom404LeavesTheSessionLive(t *testing.T) {
	e := newASHEnv(t, true)
	viewer := e.user(model.ProjectRoleViewer)
	e.startAgent(t)
	e.loom.diffErr = loom.ErrNotFound

	w := e.serve(http.MethodGet, ashBase+"/diff", "", viewer)
	if w.Code != http.StatusNotFound || ashErrorKey(t, w) != "agent_diff_unavailable" {
		t.Fatalf("diff: %d %s", w.Code, w.Body.String())
	}
	if row := e.onlyRow(t); row.EndedAt != nil {
		t.Fatalf("the row was ended at %v", row.EndedAt)
	}
	w = e.serve(http.MethodGet, ashBase+"/", "", viewer)
	var view struct {
		Session map[string]any `json:"session"`
	}
	srData(t, w, &view)
	if w.Code != http.StatusOK || view.Session["ended_at"] != nil {
		t.Fatalf("get after: %d %s", w.Code, w.Body.String())
	}
}

// --- commands ---

func TestAgentSessionHandler_Commands(t *testing.T) {
	e := newASHEnv(t, true)
	member := e.user(model.ProjectRoleMember)

	w := e.serve(http.MethodGet, ashBase+"/commands", "", member)
	if w.Code != http.StatusNotFound || ashErrorKey(t, w) != "agent_session_not_found" {
		t.Fatalf("commands before start: %d %s", w.Code, w.Body.String())
	}

	e.startAgent(t)
	// A field Weaver doesn't know reaches the page as loom sent it.
	e.loom.commandsRaw = `{"commands":[{"name":"compact","description":"Compact","runnable":true,"later":1}]}`
	for _, role := range []string{model.ProjectRoleOwner, model.ProjectRoleAdmin, model.ProjectRoleMember} {
		w = e.serve(http.MethodGet, ashBase+"/commands", "", e.user(role))
		var data json.RawMessage
		srData(t, w, &data)
		if w.Code != http.StatusOK || string(data) != e.loom.commandsRaw {
			t.Fatalf("%s: %d %s", role, w.Code, w.Body.String())
		}
	}
	if !slices.Equal(e.loom.commandsAsked, []int64{42, 42, 42}) {
		t.Errorf("asked about sessions %v", e.loom.commandsAsked)
	}

	// The list is for those who may run a command.
	e.loom.commandsAsked = nil
	w = e.serve(http.MethodGet, ashBase+"/commands", "", e.user(model.ProjectRoleViewer))
	if w.Code != http.StatusForbidden {
		t.Fatalf("viewer: %d %s", w.Code, w.Body.String())
	}
	if len(e.loom.commandsAsked) != 0 {
		t.Errorf("loom was asked for a viewer")
	}
}

func TestAgentSessionHandler_Commands_LoomRefusalLeavesTheSessionLive(t *testing.T) {
	const ours = "loom can't list this session's commands"
	tests := []struct {
		name        string
		err         error
		wantStatus  int
		wantKey     string
		wantMessage string // the answer's English message
		wantWords   string // loom's words, the answer's message parameter
	}{
		{"404, a loom without the list", loom.ErrNotFound,
			http.StatusConflict, "agent_commands_unavailable", ours, ""},
		{"409, not now", &loom.RejectedError{Status: 409, Message: "the session is paused"},
			http.StatusConflict, "agent_commands_unavailable", ours + ": the session is paused", "the session is paused"},
		{"409 without words", &loom.RejectedError{Status: 409},
			http.StatusConflict, "agent_commands_unavailable", ours, ""},
		{"504", fmt.Errorf("%w: GET /sessions/42/commands answered 504", loom.ErrUnreachable),
			http.StatusServiceUnavailable, "loom_unreachable", "", ""},
		{"a list that is not JSON", fmt.Errorf("%w: GET /sessions/42/commands", loom.ErrInvalidBody),
			http.StatusInternalServerError, "", "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newASHEnv(t, true)
			member := e.startAgent(t)
			e.loom.commandsErr = tc.err

			w := e.serve(http.MethodGet, ashBase+"/commands", "", member)
			if w.Code != tc.wantStatus || ashErrorKey(t, w) != tc.wantKey || ashErrorMessage(t, w) != tc.wantWords {
				t.Fatalf("commands: %d %s", w.Code, w.Body.String())
			}
			var body struct {
				Error struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			// The answer's message ends in the error's kind, as every keyed one does.
			if want := tc.wantMessage + ": conflict"; tc.wantMessage != "" && body.Error.Message != want {
				t.Errorf("message = %q, want %q", body.Error.Message, want)
			}
			if row := e.onlyRow(t); row.EndedAt != nil {
				t.Fatalf("the row was ended at %v", row.EndedAt)
			}
		})
	}
}

// --- documents ---

const ashDocURL = ashBase + "/document?plan=docs%2Fsuperpowers%2Fspecs%2Fa-design.md&doc=spec"

func TestAgentSessionHandler_Document_RelaysLoomsJSON(t *testing.T) {
	e := newASHEnv(t, true)
	viewer := e.user(model.ProjectRoleViewer)
	e.startAgent(t)
	e.loom.docRaw = `{"path":"docs/superpowers/specs/a-design.md","blocks":[],"cut":false}`
	w := e.serve(http.MethodGet, ashDocURL, "", viewer)
	var got map[string]any
	srData(t, w, &got)
	if w.Code != http.StatusOK || got["path"] != "docs/superpowers/specs/a-design.md" {
		t.Fatalf("document: %d %s", w.Code, w.Body.String())
	}
	if len(e.loom.docArgs) != 1 || e.loom.docArgs[0] != "docs/superpowers/specs/a-design.md|spec" {
		t.Fatalf("loom was asked for %v", e.loom.docArgs)
	}
}

func TestAgentSessionHandler_Document_BadQueryIs400AndLoomIsNotCalled(t *testing.T) {
	e := newASHEnv(t, true)
	viewer := e.user(model.ProjectRoleViewer)
	e.startAgent(t)
	for _, q := range []string{"?plan=p.md&doc=record", "?plan=&doc=spec", "?doc=plan", "?plan=p.md"} {
		w := e.serve(http.MethodGet, ashBase+"/document"+q, "", viewer)
		if w.Code != http.StatusBadRequest || ashErrorKey(t, w) != "agent_document_invalid" {
			t.Fatalf("%s: %d %s", q, w.Code, w.Body.String())
		}
	}
	if len(e.loom.docArgs) != 0 {
		t.Fatalf("loom was called: %v", e.loom.docArgs)
	}
}

func TestAgentSessionHandler_Document_LoomErrors(t *testing.T) {
	rejected := &loom.RejectedError{Status: 409, Message: "no flow"}
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantKey    string
	}{
		{"rejected", rejected, http.StatusConflict, "loom_rejected"},
		{"unreadable", fmt.Errorf("%w: GET /sessions/1/flow/doc", loom.ErrInvalidBody), http.StatusServiceUnavailable, "agent_document_unreadable"},
		{"unreachable", loom.ErrUnreachable, 0, ""},
		{"unauthorized", loom.ErrUnauthorized, 0, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newASHEnv(t, true)
			viewer := e.user(model.ProjectRoleViewer)
			e.startAgent(t)
			if tc.wantStatus == 0 {
				// The status and key the turns route answers for the same error.
				e.loom.turnsErr = tc.err
				turns := e.serve(http.MethodGet, ashBase+"/turns", "", viewer)
				e.loom.turnsErr = nil
				tc.wantStatus, tc.wantKey = turns.Code, ashErrorKey(t, turns)
				if tc.wantKey != "loom_unreachable" && tc.wantKey != "loom_unauthorized" {
					t.Fatalf("turns for %v: %d %s", tc.err, turns.Code, turns.Body.String())
				}
			}
			e.loom.docErr = tc.err
			w := e.serve(http.MethodGet, ashDocURL, "", viewer)
			if w.Code != tc.wantStatus || ashErrorKey(t, w) != tc.wantKey {
				t.Fatalf("document: %d %s, want %d %s", w.Code, w.Body.String(), tc.wantStatus, tc.wantKey)
			}
			if tc.err == rejected && !strings.Contains(w.Body.String(), rejected.Message) {
				t.Fatalf("body lacks loom's reason: %s", w.Body.String())
			}
		})
	}
}

// A loom without the flow-document route answers 404 for a session that is
// live, so the read must not end the row the way the turns route does.
func TestAgentSessionHandler_Document_Loom404LeavesTheSessionLive(t *testing.T) {
	e := newASHEnv(t, true)
	viewer := e.user(model.ProjectRoleViewer)
	e.startAgent(t)
	e.loom.docErr = loom.ErrNotFound

	w := e.serve(http.MethodGet, ashDocURL, "", viewer)
	if w.Code != http.StatusNotFound || ashErrorKey(t, w) != "agent_document_unavailable" {
		t.Fatalf("document: %d %s", w.Code, w.Body.String())
	}
	if row := e.onlyRow(t); row.EndedAt != nil {
		t.Fatalf("the row was ended at %v", row.EndedAt)
	}
	w = e.serve(http.MethodGet, ashBase+"/", "", viewer)
	var view struct {
		Session map[string]any `json:"session"`
	}
	srData(t, w, &view)
	if w.Code != http.StatusOK || view.Session["ended_at"] != nil {
		t.Fatalf("get after: %d %s", w.Code, w.Body.String())
	}
}

func TestAgentSessionHandler_Document_NonMemberIs404(t *testing.T) {
	e := newASHEnv(t, true)
	e.startAgent(t)
	w := e.serve(http.MethodGet, ashDocURL, "", e.user(""))
	if w.Code != http.StatusNotFound {
		t.Fatalf("stranger: %d %s", w.Code, w.Body.String())
	}
	if len(e.loom.docArgs) != 0 {
		t.Fatalf("loom was called: %v", e.loom.docArgs)
	}
}

// A caller with no access learns nothing of the query's shape: a bad query
// from a non-member is a 404, not the 400 a member gets.
func TestAgentSessionHandler_Document_NonMemberWithABadQueryIs404(t *testing.T) {
	e := newASHEnv(t, true)
	e.startAgent(t)
	for _, q := range []string{"", "?plan=a.md", "?doc=spec", "?plan=a.md&doc=nope"} {
		w := e.serve(http.MethodGet, ashBase+"/document"+q, "", e.user(""))
		if w.Code != http.StatusNotFound {
			t.Errorf("non-member with query %q: %d %s, want 404", q, w.Code, w.Body.String())
		}
	}
	if len(e.loom.docArgs) != 0 {
		t.Fatalf("loom was called: %v", e.loom.docArgs)
	}
}

// --- land ---

const ashLanded = `{"base":"main","head":"0123456789abcdef0123456789abcdef01234567","already":false,"notices":null}`

const ashHead = "0123456789abcdef0123456789abcdef01234567"

func TestAgentSessionHandler_Land(t *testing.T) {
	e := newASHEnv(t, true)
	viewer := e.user(model.ProjectRoleViewer)

	w := e.serve(http.MethodPost, ashBase+"/land", "", e.user(model.ProjectRoleMember))
	if w.Code != http.StatusNotFound || ashErrorKey(t, w) != "agent_session_not_found" {
		t.Fatalf("land before start: %d %s", w.Code, w.Body.String())
	}

	member := e.startAgent(t)
	e.loom.landRaw = ashLanded
	w = e.serve(http.MethodPost, ashBase+"/land", `{"head":"`+ashHead+`"}`, member)
	var landed struct {
		Base    string `json:"base"`
		Head    string `json:"head"`
		Already bool   `json:"already"`
	}
	srData(t, w, &landed)
	if w.Code != http.StatusOK || landed.Base != "main" || landed.Head != ashHead || landed.Already {
		t.Fatalf("land: %d %s", w.Code, w.Body.String())
	}
	if got := e.loom.landHeads; len(got) != 1 || got[0] != ashHead {
		t.Fatalf("heads sent to loom: %q", got)
	}

	// No head: an empty body, an empty object, an empty and a null head all land
	// whatever the branch holds.
	for _, body := range []string{"", "{}", `{"head":""}`, `{"head":null}`} {
		before := len(e.loom.landHeads)
		w = e.serve(http.MethodPost, ashBase+"/land", body, member)
		if w.Code != http.StatusOK {
			t.Fatalf("land %q: %d %s", body, w.Code, w.Body.String())
		}
		if got := e.loom.landHeads; len(got) != before+1 || got[before] != "" {
			t.Fatalf("land %q: heads sent to loom: %q", body, got)
		}
	}

	head64 := strings.Repeat("ab", 32)
	before := len(e.loom.landHeads)
	w = e.serve(http.MethodPost, ashBase+"/land", `{"head":"`+head64+`"}`, member)
	if w.Code != http.StatusOK || len(e.loom.landHeads) != before+1 || e.loom.landHeads[before] != head64 {
		t.Fatalf("64-hex head: %d %s, heads %q", w.Code, w.Body.String(), e.loom.landHeads)
	}

	// A viewer may not land, and a user with no role is refused as /send
	// refuses them.
	before = len(e.loom.landHeads)
	if w = e.serve(http.MethodPost, ashBase+"/land", "", viewer); w.Code != http.StatusForbidden {
		t.Fatalf("viewer land: %d %s", w.Code, w.Body.String())
	}
	stranger := e.user("")
	send := e.serve(http.MethodPost, ashBase+"/send", `{"text":"x"}`, stranger)
	w = e.serve(http.MethodPost, ashBase+"/land", "", stranger)
	if w.Code == http.StatusOK || w.Code != send.Code {
		t.Fatalf("stranger: land %d, send %d", w.Code, send.Code)
	}
	if len(e.loom.landHeads) != before {
		t.Fatalf("a refused land reached loom: %q", e.loom.landHeads)
	}
}

func TestAgentSessionHandler_Land_BadBody(t *testing.T) {
	bodies := []string{
		`{"head":"abc123"}`,
		`{"head":"0123456789ABCDEF0123456789ABCDEF01234567"}`,
		`{"head":5}`,
		`null`,
		`[]`,
		`"x"`,
		`{"head":`,
		`{"hed":"` + ashHead + `"}`,
		`{"head":"` + ashHead + `","x":1}`,
		`{"head":"` + ashHead + `"}{}`,
		`{"head":"` + ashHead + `"} x`,
	}
	for _, body := range bodies {
		t.Run(body, func(t *testing.T) {
			e := newASHEnv(t, true)
			member := e.startAgent(t)
			w := e.serve(http.MethodPost, ashBase+"/land", body, member)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("land %s: %d %s", body, w.Code, w.Body.String())
			}
			if len(e.loom.landHeads) != 0 {
				t.Fatalf("a refused body reached loom: %q", e.loom.landHeads)
			}
		})
	}
}

// A body over the relay's cap is refused before loom is asked, even one that is
// a valid land once its padding is trimmed.
func TestAgentSessionHandler_Land_BodyTooLarge(t *testing.T) {
	e := newASHEnv(t, true)
	member := e.startAgent(t)
	body := `{"head":"` + ashHead + `"}` + strings.Repeat(" ", agentRelayMaxBody)

	w := e.serve(http.MethodPost, ashBase+"/land", body, member)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "invalid request body") {
		t.Fatalf("land: %d %s", w.Code, w.Body.String())
	}
	if len(e.loom.landHeads) != 0 {
		t.Fatalf("a refused body reached loom: %q", e.loom.landHeads)
	}
}

func TestAgentSessionHandler_Land_LoomErrors(t *testing.T) {
	rejected := &loom.RejectedError{Status: 409, Message: "land x: the branch is behind main: merge main into the session first"}
	refused := &loom.RejectedError{Status: 400, Message: "land x: head is not a commit of the session's branch"}
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantKey    string
	}{
		{"rejected", rejected, http.StatusConflict, "loom_rejected"},
		{"refused", refused, http.StatusBadRequest, "loom_rejected"},
		{"no answer", loom.ErrUnreachable, http.StatusServiceUnavailable, "agent_land_unconfirmed"},
		{"unreadable answer", fmt.Errorf("%w: POST /sessions/1/land", loom.ErrInvalidBody), http.StatusServiceUnavailable, "agent_land_unconfirmed"},
		{"not sent", loom.ErrNotSent, http.StatusServiceUnavailable, "loom_unreachable"},
		{"unauthorized", loom.ErrUnauthorized, 0, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newASHEnv(t, true)
			member := e.startAgent(t)
			if tc.wantStatus == 0 {
				e.loom.turnsErr = tc.err
				turns := e.serve(http.MethodGet, ashBase+"/turns", "", member)
				e.loom.turnsErr = nil
				tc.wantStatus, tc.wantKey = turns.Code, ashErrorKey(t, turns)
				if tc.wantKey != "loom_unauthorized" {
					t.Fatalf("turns for ErrUnauthorized: %d %s", turns.Code, turns.Body.String())
				}
			}
			e.loom.landErr = tc.err
			w := e.serve(http.MethodPost, ashBase+"/land", "", member)
			if w.Code != tc.wantStatus || ashErrorKey(t, w) != tc.wantKey {
				t.Fatalf("land: %d %s, want %d %s", w.Code, w.Body.String(), tc.wantStatus, tc.wantKey)
			}
			var rej *loom.RejectedError
			if errors.As(tc.err, &rej) && !strings.Contains(w.Body.String(), rej.Message) {
				t.Fatalf("body lacks loom's reason: %s", w.Body.String())
			}
		})
	}
}

// A loom without the land route answers 404 for a session that is live, so
// the land must not end the row the way the turns route does.
func TestAgentSessionHandler_Land_Loom404LeavesTheSessionLive(t *testing.T) {
	e := newASHEnv(t, true)
	member := e.startAgent(t)
	e.loom.landErr = loom.ErrNotFound

	w := e.serve(http.MethodPost, ashBase+"/land", "", member)
	if w.Code != http.StatusNotFound || ashErrorKey(t, w) != "agent_land_unavailable" {
		t.Fatalf("land: %d %s", w.Code, w.Body.String())
	}
	if row := e.onlyRow(t); row.EndedAt != nil {
		t.Fatalf("the row was ended at %v", row.EndedAt)
	}
	w = e.serve(http.MethodGet, ashBase+"/", "", member)
	var view struct {
		Session map[string]any `json:"session"`
	}
	srData(t, w, &view)
	if w.Code != http.StatusOK || view.Session["ended_at"] != nil {
		t.Fatalf("get after: %d %s", w.Code, w.Body.String())
	}
}

func TestAgentSessionHandler_Land_ClosingSessionRefused(t *testing.T) {
	e := newASHEnv(t, true)
	member := e.startAgent(t)
	if w := e.serve(http.MethodPost, ashBase+"/close", "", member); w.Code != http.StatusAccepted {
		t.Fatalf("close: %d %s", w.Code, w.Body.String())
	}
	w := e.serve(http.MethodPost, ashBase+"/land", "", member)
	if w.Code != http.StatusConflict || ashErrorKey(t, w) != "agent_session_closing" {
		t.Fatalf("land while closing: %d %s", w.Code, w.Body.String())
	}
	if len(e.loom.landHeads) != 0 {
		t.Fatalf("a refused land reached loom: %q", e.loom.landHeads)
	}
}

// --- stored documents ---

type ashStoredDoc struct {
	ID            string  `json:"id"`
	Kind          string  `json:"kind"`
	Path          string  `json:"path"`
	Title         string  `json:"title"`
	LoomUpdatedAt *string `json:"loom_updated_at"`
	UpdatedAt     string  `json:"updated_at"`
	Cut           bool    `json:"cut"`
	Bytes         int64   `json:"bytes"`
}

func TestAgentSessionHandler_ListDocuments(t *testing.T) {
	e := newASHEnv(t, true)
	viewer := e.user(model.ProjectRoleViewer)

	w := e.serve(http.MethodGet, ashBase+"/documents", "", viewer)
	var empty []any
	srData(t, w, &empty)
	if w.Code != http.StatusOK || empty == nil || len(empty) != 0 {
		t.Fatalf("no documents: %d %s", w.Code, w.Body.String())
	}

	older, _ := e.seedArchive("[PROJ-23] Older", nil)
	older.CreatedAt = time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	live := &model.LoomSession{
		ID: uuid.New(), WorkItemID: e.item.ID, Title: "[PROJ-23] Live", Status: "Running",
		CreatedAt: time.Date(2026, 12, 4, 8, 0, 0, 0, time.UTC),
	}
	e.sessions.rows[live.ID] = live
	bare := &model.LoomSession{ID: uuid.New(), WorkItemID: e.item.ID, Title: "No documents", CreatedAt: time.Date(2026, 12, 3, 8, 0, 0, 0, time.UTC)}
	e.sessions.rows[bare.ID] = bare
	other := &model.LoomSession{ID: uuid.New(), WorkItemID: uuid.New(), Title: "Another item", CreatedAt: time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)}
	e.sessions.rows[other.ID] = other

	// Seeded out of order: the answer is ordered by the session, then the kind.
	e.seedDocument(older, model.LoomDocumentPlan, "docs/old-plan.md", "{}")
	e.seedDocument(other, model.LoomDocumentDesign, "docs/other.md", "{}")
	livePlan := e.seedDocument(live, model.LoomDocumentPlan, "docs/live-plan.md", "{}")
	liveDesign := e.seedDocument(live, model.LoomDocumentDesign, "docs/live-design.md", "{}")
	e.docs.rows[3].Cut, e.docs.rows[3].Bytes = true, 123
	e.seedDocument(older, model.LoomDocumentDesign, "docs/old-design.md", "{}")

	w = e.serve(http.MethodGet, ashBase+"/documents", "", viewer)
	var list []struct {
		Session   map[string]any `json:"session"`
		Documents []ashStoredDoc `json:"documents"`
	}
	srData(t, w, &list)
	if w.Code != http.StatusOK || len(list) != 2 {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	if list[0].Session["id"] != live.ID.String() || list[1].Session["id"] != older.ID.String() {
		t.Fatalf("sessions not newest first: %s", w.Body.String())
	}
	if len(list[0].Documents) != 2 || list[0].Documents[0].ID != liveDesign.ID.String() || list[0].Documents[1].ID != livePlan.ID.String() {
		t.Fatalf("live documents not design then plan: %s", w.Body.String())
	}
	if len(list[1].Documents) != 2 || list[1].Documents[0].Kind != model.LoomDocumentDesign || list[1].Documents[1].Kind != model.LoomDocumentPlan {
		t.Fatalf("older documents not design then plan: %s", w.Body.String())
	}
	d := list[0].Documents[0]
	if d.Kind != "design" || d.Path != "docs/live-design.md" || d.Title != "Title of docs/live-design.md" ||
		d.LoomUpdatedAt == nil || *d.LoomUpdatedAt != "2026-12-05T09:30:00Z" || d.UpdatedAt != "2026-12-05T09:30:00Z" ||
		!d.Cut || d.Bytes != 123 {
		t.Fatalf("document fields: %+v", d)
	}

	// Exactly the documented fields, and a live session has a null ended_at.
	var raw []map[string]json.RawMessage
	srData(t, w, &raw)
	keys := func(m map[string]json.RawMessage) []string {
		var out []string
		for k := range m {
			out = append(out, k)
		}
		sort.Strings(out)
		return out
	}
	var sess map[string]json.RawMessage
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw[0]["session"], &sess); err != nil {
		t.Fatal(err)
	}
	var docs []map[string]json.RawMessage
	if err := json.Unmarshal(raw[0]["documents"], &docs); err != nil {
		t.Fatal(err)
	}
	doc = docs[0]
	if got := strings.Join(keys(raw[0]), ","); got != "documents,session" {
		t.Fatalf("entry fields: %s", got)
	}
	if got := strings.Join(keys(sess), ","); got != "created_at,ended_at,id,title" {
		t.Fatalf("session fields: %s", got)
	}
	if string(sess["ended_at"]) != "null" {
		t.Fatalf("live session ended_at: %s", sess["ended_at"])
	}
	if got := strings.Join(keys(doc), ","); got != "bytes,cut,id,kind,loom_updated_at,path,title,updated_at" {
		t.Fatalf("document json fields: %s", got)
	}
}

func TestAgentSessionHandler_ListDocuments_WorksWithTheIntegrationOff(t *testing.T) {
	e := newASHEnv(t, false)
	viewer := e.user(model.ProjectRoleViewer)
	row, _ := e.seedArchive("[PROJ-23] Fix login", nil)
	doc := e.seedDocument(row, model.LoomDocumentDesign, "docs/design.md", "{}")

	w := e.serve(http.MethodGet, ashBase+"/documents", "", viewer)
	var list []struct {
		Documents []ashStoredDoc `json:"documents"`
	}
	srData(t, w, &list)
	if w.Code != http.StatusOK || len(list) != 1 || len(list[0].Documents) != 1 || list[0].Documents[0].ID != doc.ID.String() {
		t.Fatalf("integration off: %d %s", w.Code, w.Body.String())
	}
}

func TestAgentSessionHandler_ListDocuments_NonMemberIs404(t *testing.T) {
	e := newASHEnv(t, true)
	if w := e.serve(http.MethodGet, ashBase+"/documents", "", e.user("")); w.Code != http.StatusNotFound {
		t.Fatalf("non-member: %d %s", w.Code, w.Body.String())
	}
}

func TestAgentSessionHandler_StoredDocument(t *testing.T) {
	e := newASHEnv(t, true)
	viewer := e.user(model.ProjectRoleViewer)
	row, _ := e.seedArchive("[PROJ-23] Fix login", nil)
	body := `{"content":"# Design\n","cut":false}`
	doc := e.seedDocument(row, model.LoomDocumentDesign, "docs/design.md", body)

	w := e.serve(http.MethodGet, ashBase+"/documents/"+doc.ID.String(), "", viewer)
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/json" || w.Body.String() != body {
		t.Fatalf("stored document: %d %q %s", w.Code, w.Header().Get("Content-Type"), w.Body.String())
	}
}

func TestAgentSessionHandler_StoredDocument_WorksWithTheIntegrationOff(t *testing.T) {
	e := newASHEnv(t, false)
	viewer := e.user(model.ProjectRoleViewer)
	row, _ := e.seedArchive("[PROJ-23] Fix login", nil)
	body := `{"content":"# Design\n","cut":false}`
	doc := e.seedDocument(row, model.LoomDocumentDesign, "docs/design.md", body)

	w := e.serve(http.MethodGet, ashBase+"/documents/"+doc.ID.String(), "", viewer)
	if w.Code != http.StatusOK || w.Body.String() != body {
		t.Fatalf("integration off: %d %s", w.Code, w.Body.String())
	}
}

// The customer role has no read access to an item's agent sessions, whatever
// is stored: both read routes answer as the session's own read does.
func TestAgentSessionHandler_Documents_CustomerIsForbidden(t *testing.T) {
	e := newASHEnv(t, true)
	row, _ := e.seedArchive("[PROJ-23] Fix login", nil)
	doc := e.seedDocument(row, model.LoomDocumentDesign, "docs/design.md", "{}")
	customer := e.user(model.ProjectRoleCustomer)
	for _, target := range []string{ashBase + "/documents", ashBase + "/documents/" + doc.ID.String()} {
		w := e.serve(http.MethodGet, target, "", customer)
		if w.Code != http.StatusForbidden {
			t.Errorf("customer GET %s: %d %s, want 403", target, w.Code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), "design.md") {
			t.Errorf("customer GET %s leaked a document: %s", target, w.Body.String())
		}
	}
}

func TestAgentSessionHandler_ListDocuments_RepositoryErrorIs500(t *testing.T) {
	e := newASHEnv(t, true)
	e.docs.listErr = errors.New("database down")
	w := e.serve(http.MethodGet, ashBase+"/documents", "", e.user(model.ProjectRoleViewer))
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("list error: %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "database down") {
		t.Errorf("the internal error reached the client: %s", w.Body.String())
	}
}

// A service without a stored-document repository lists nothing and finds no
// stored document.
func TestAgentSessionHandler_Documents_WithoutARepository(t *testing.T) {
	e := newASHEnv(t, true)
	deps := e.deps
	deps.Documents = nil
	e.h = NewAgentSessionHandler(service.NewAgentSessionService(deps))
	viewer := e.user(model.ProjectRoleViewer)

	w := e.serve(http.MethodGet, ashBase+"/documents", "", viewer)
	var list []json.RawMessage
	srData(t, w, &list)
	if w.Code != http.StatusOK || list == nil || len(list) != 0 {
		t.Fatalf("list: %d %s, want an empty array", w.Code, w.Body.String())
	}
	w = e.serve(http.MethodGet, ashBase+"/documents/"+uuid.NewString(), "", viewer)
	if w.Code != http.StatusNotFound || ashErrorKey(t, w) != "agent_document_not_found" {
		t.Fatalf("stored document: %d %s", w.Code, w.Body.String())
	}
}

func TestAgentSessionHandler_StoredDocument_OtherItem404(t *testing.T) {
	e := newASHEnv(t, true)
	viewer := e.user(model.ProjectRoleViewer)
	row, _ := e.seedArchive("[PROJ-23] Fix login", nil)
	doc := e.seedDocument(row, model.LoomDocumentDesign, "docs/design.md", "{}")
	row.WorkItemID = uuid.New() // another item's session

	w := e.serve(http.MethodGet, ashBase+"/documents/"+doc.ID.String(), "", viewer)
	if w.Code != http.StatusNotFound || ashErrorKey(t, w) != "agent_document_not_found" {
		t.Fatalf("other item: %d %s", w.Code, w.Body.String())
	}
	w = e.serve(http.MethodGet, ashBase+"/documents/"+uuid.NewString(), "", viewer)
	if w.Code != http.StatusNotFound || ashErrorKey(t, w) != "agent_document_not_found" {
		t.Fatalf("unknown document: %d %s", w.Code, w.Body.String())
	}
}

func TestAgentSessionHandler_StoredDocument_BadUUID400(t *testing.T) {
	e := newASHEnv(t, true)
	viewer := e.user(model.ProjectRoleViewer)
	if w := e.serve(http.MethodGet, ashBase+"/documents/nope", "", viewer); w.Code != http.StatusBadRequest {
		t.Fatalf("bad uuid: %d %s", w.Code, w.Body.String())
	}
}

func TestAgentSessionHandler_StoredDocument_MissingObjectIsServerError(t *testing.T) {
	e := newASHEnv(t, true)
	viewer := e.user(model.ProjectRoleViewer)
	row, _ := e.seedArchive("[PROJ-23] Fix login", nil)
	doc := e.seedDocument(row, model.LoomDocumentDesign, "docs/design.md", "{}")
	delete(e.store.objects, doc.StorageKey)

	if w := e.serve(http.MethodGet, ashBase+"/documents/"+doc.ID.String(), "", viewer); w.Code != http.StatusInternalServerError {
		t.Fatalf("missing object: %d %s", w.Code, w.Body.String())
	}
}

// --- job log ---

const ashJobLog = `{"text":"ok\n","start":12,"end":15,"cut":false,"reset":false}`

func TestAgentSessionHandler_JobLog(t *testing.T) {
	e := newASHEnv(t, true)
	viewer := e.user(model.ProjectRoleViewer)

	w := e.serve(http.MethodGet, ashBase+"/jobs/216/log", "", viewer)
	if w.Code != http.StatusNotFound || ashErrorKey(t, w) != "agent_session_not_found" {
		t.Fatalf("log before start: %d %s", w.Code, w.Body.String())
	}

	e.startAgent(t)
	e.loom.jobLogRaw = ashJobLog
	w = e.serve(http.MethodGet, ashBase+"/jobs/216/log?after=12&x=1", "", viewer)
	var page struct {
		Text string `json:"text"`
		End  int64  `json:"end"`
	}
	srData(t, w, &page)
	if w.Code != http.StatusOK || page.Text != "ok\n" || page.End != 15 {
		t.Fatalf("log: %d %s", w.Code, w.Body.String())
	}
	if e.loom.jobLogJob != 216 || e.loom.jobLogAfter != "12" {
		t.Fatalf("loom was asked for job %d after %q", e.loom.jobLogJob, e.loom.jobLogAfter)
	}

	w = e.serve(http.MethodGet, ashBase+"/jobs/216/log", "", viewer)
	if w.Code != http.StatusOK || e.loom.jobLogAfter != "" {
		t.Fatalf("log without after: %d %s, after %q", w.Code, w.Body.String(), e.loom.jobLogAfter)
	}

	// A user with no project role is refused as the turns route refuses them.
	stranger := e.user("")
	turns := e.serve(http.MethodGet, ashBase+"/turns", "", stranger)
	w = e.serve(http.MethodGet, ashBase+"/jobs/216/log", "", stranger)
	if w.Code == http.StatusOK || w.Code != turns.Code {
		t.Fatalf("stranger: log %d, turns %d", w.Code, turns.Code)
	}
}

func TestAgentSessionHandler_JobLog_InvalidParams(t *testing.T) {
	e := newASHEnv(t, true)
	viewer := e.user(model.ProjectRoleViewer)
	e.startAgent(t)
	e.loom.jobLogRaw = ashJobLog
	for _, path := range []string{
		"/jobs/0/log", "/jobs/-1/log", "/jobs/x/log", "/jobs/99999999999999999999/log",
		"/jobs/216/log?after=-1", "/jobs/216/log?after=x", "/jobs/216/log?after=",
	} {
		t.Run(path, func(t *testing.T) {
			w := e.serve(http.MethodGet, ashBase+path, "", viewer)
			var resp struct {
				Error struct {
					Code string `json:"code"`
				} `json:"error"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
				t.Fatalf("decode error: %v (%s)", err, w.Body.String())
			}
			if w.Code != http.StatusBadRequest || resp.Error.Code != CodeValidationError {
				t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
			}
			if e.loom.jobLogCalls != 0 {
				t.Fatalf("loom was called %d times", e.loom.jobLogCalls)
			}
		})
	}
}

func TestAgentSessionHandler_JobLog_LoomErrors(t *testing.T) {
	bad := &loom.RejectedError{Status: 400, Message: "bad after"}
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantKey    string
	}{
		{"gone", &loom.RejectedError{Status: 409, Message: "job 216 is not in the queue"}, http.StatusConflict, "agent_job_log_gone"},
		{"rejected", bad, http.StatusBadRequest, "loom_rejected"},
		{"unreachable", loom.ErrUnreachable, http.StatusServiceUnavailable, "loom_unreachable"},
		{"unauthorized", loom.ErrUnauthorized, 0, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newASHEnv(t, true)
			viewer := e.user(model.ProjectRoleViewer)
			e.startAgent(t)
			if tc.wantStatus == 0 {
				e.loom.turnsErr = tc.err
				turns := e.serve(http.MethodGet, ashBase+"/turns", "", viewer)
				e.loom.turnsErr = nil
				tc.wantStatus, tc.wantKey = turns.Code, ashErrorKey(t, turns)
				if tc.wantKey != "loom_unauthorized" {
					t.Fatalf("turns for ErrUnauthorized: %d %s", turns.Code, turns.Body.String())
				}
			}
			e.loom.jobLogErr = tc.err
			w := e.serve(http.MethodGet, ashBase+"/jobs/216/log", "", viewer)
			if w.Code != tc.wantStatus || ashErrorKey(t, w) != tc.wantKey {
				t.Fatalf("log: %d %s, want %d %s", w.Code, w.Body.String(), tc.wantStatus, tc.wantKey)
			}
			if tc.err == bad && !strings.Contains(w.Body.String(), bad.Message) {
				t.Fatalf("body lacks loom's reason: %s", w.Body.String())
			}
		})
	}
}

// A loom without the job log route answers 404 for a session that is live, so
// the read must not end the row the way the turns route does.
func TestAgentSessionHandler_JobLog_Loom404LeavesTheSessionLive(t *testing.T) {
	e := newASHEnv(t, true)
	viewer := e.user(model.ProjectRoleViewer)
	e.startAgent(t)
	e.loom.jobLogErr = loom.ErrNotFound

	w := e.serve(http.MethodGet, ashBase+"/jobs/216/log", "", viewer)
	if w.Code != http.StatusNotFound || ashErrorKey(t, w) != "agent_job_log_unavailable" {
		t.Fatalf("log: %d %s", w.Code, w.Body.String())
	}
	if row := e.onlyRow(t); row.EndedAt != nil {
		t.Fatalf("the row was ended at %v", row.EndedAt)
	}
	w = e.serve(http.MethodGet, ashBase+"/", "", viewer)
	var view struct {
		Session map[string]any `json:"session"`
	}
	srData(t, w, &view)
	if w.Code != http.StatusOK || view.Session["ended_at"] != nil {
		t.Fatalf("get after: %d %s", w.Code, w.Body.String())
	}
}

// --- push ---

const ashPushed = `{"notices":[{"text":"pushed agent/1","error":false,"at":"2026-12-13T00:00:00Z"}]}`

func TestAgentSessionHandler_Push(t *testing.T) {
	e := newASHEnv(t, true)

	w := e.serve(http.MethodPost, ashBase+"/push", "", e.user(model.ProjectRoleMember))
	if w.Code != http.StatusNotFound || ashErrorKey(t, w) != "agent_session_not_found" {
		t.Fatalf("push before start: %d %s", w.Code, w.Body.String())
	}

	member := e.startAgent(t)
	e.loom.pushRaw = ashPushed
	w = e.serve(http.MethodPost, ashBase+"/push", "", member)
	var pushed struct {
		Notices []struct {
			Text string `json:"text"`
		} `json:"notices"`
	}
	srData(t, w, &pushed)
	if w.Code != http.StatusOK || len(pushed.Notices) != 1 || pushed.Notices[0].Text != "pushed agent/1" {
		t.Fatalf("push: %d %s", w.Code, w.Body.String())
	}
	if e.loom.pushCalls != 1 {
		t.Fatalf("push calls %d, want 1", e.loom.pushCalls)
	}

	// A viewer may not push, and a user with no role is refused as /send.
	viewer := e.user(model.ProjectRoleViewer)
	if w = e.serve(http.MethodPost, ashBase+"/push", "", viewer); w.Code != http.StatusForbidden {
		t.Fatalf("viewer push: %d %s", w.Code, w.Body.String())
	}
	stranger := e.user("")
	send := e.serve(http.MethodPost, ashBase+"/send", `{"text":"hi"}`, stranger)
	w = e.serve(http.MethodPost, ashBase+"/push", "", stranger)
	if w.Code != send.Code || w.Code == http.StatusOK {
		t.Fatalf("stranger: push %d, send %d", w.Code, send.Code)
	}
	if e.loom.pushCalls != 1 {
		t.Fatalf("a refused push reached loom: %d calls", e.loom.pushCalls)
	}
}

func TestAgentSessionHandler_Push_LoomErrors(t *testing.T) {
	rejected := &loom.RejectedError{Status: 409, Message: "push x: failed to push branch: rejected"}
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantKey    string
	}{
		{"rejected", rejected, http.StatusConflict, "loom_rejected"},
		{"no answer", loom.ErrUnreachable, http.StatusServiceUnavailable, "agent_push_unconfirmed"},
		{"unreadable answer", fmt.Errorf("%w: POST /sessions/1/push", loom.ErrInvalidBody), http.StatusServiceUnavailable, "agent_push_unconfirmed"},
		{"not sent", loom.ErrNotSent, http.StatusServiceUnavailable, "loom_unreachable"},
		{"unauthorized", loom.ErrUnauthorized, 0, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newASHEnv(t, true)
			member := e.startAgent(t)
			if tc.wantStatus == 0 {
				e.loom.turnsErr = tc.err
				turns := e.serve(http.MethodGet, ashBase+"/turns", "", member)
				e.loom.turnsErr = nil
				tc.wantStatus, tc.wantKey = turns.Code, ashErrorKey(t, turns)
				if tc.wantKey != "loom_unauthorized" {
					t.Fatalf("turns for ErrUnauthorized: %d %s", turns.Code, turns.Body.String())
				}
			}
			e.loom.pushErr = tc.err
			w := e.serve(http.MethodPost, ashBase+"/push", "", member)
			if w.Code != tc.wantStatus || ashErrorKey(t, w) != tc.wantKey {
				t.Fatalf("push: %d %s, want %d %s", w.Code, w.Body.String(), tc.wantStatus, tc.wantKey)
			}
			if tc.err == rejected && !strings.Contains(w.Body.String(), rejected.Message) {
				t.Fatalf("body lacks loom's reason: %s", w.Body.String())
			}
		})
	}
}

// A loom without the push route answers 404 for a session that is live, so
// the push must not end the row the way the turns route does.
func TestAgentSessionHandler_Push_Loom404LeavesTheSessionLive(t *testing.T) {
	e := newASHEnv(t, true)
	member := e.startAgent(t)
	e.loom.pushErr = loom.ErrNotFound

	w := e.serve(http.MethodPost, ashBase+"/push", "", member)
	if w.Code != http.StatusNotFound || ashErrorKey(t, w) != "agent_push_unavailable" {
		t.Fatalf("push: %d %s", w.Code, w.Body.String())
	}
	if row := e.onlyRow(t); row.EndedAt != nil {
		t.Fatalf("the row was ended at %v", row.EndedAt)
	}
	w = e.serve(http.MethodGet, ashBase+"/", "", member)
	var view struct {
		Session map[string]any `json:"session"`
	}
	srData(t, w, &view)
	if w.Code != http.StatusOK || view.Session["ended_at"] != nil {
		t.Fatalf("get after: %d %s", w.Code, w.Body.String())
	}
}

func TestAgentSessionHandler_Push_ClosingSessionRefused(t *testing.T) {
	e := newASHEnv(t, true)
	member := e.startAgent(t)
	if w := e.serve(http.MethodPost, ashBase+"/close", "", member); w.Code != http.StatusAccepted {
		t.Fatalf("close: %d %s", w.Code, w.Body.String())
	}
	w := e.serve(http.MethodPost, ashBase+"/push", "", member)
	if w.Code != http.StatusConflict || ashErrorKey(t, w) != "agent_session_closing" {
		t.Fatalf("push while closing: %d %s", w.Code, w.Body.String())
	}
	if e.loom.pushCalls != 0 {
		t.Fatalf("a refused push reached loom: %d calls", e.loom.pushCalls)
	}
}

// --- the live-update stream ---

// ashStreamer is a service.LoomStreamer the test drives: each Stream call
// signals opened, then hands the events the test sends to onEvent,
// acknowledging each once onEvent returns, until ctx ends.
type ashStreamer struct {
	opened chan struct{}
	events chan loom.StreamEvent
	acks   chan struct{}
}

func newASHStreamer() *ashStreamer {
	return &ashStreamer{opened: make(chan struct{}, 10), events: make(chan loom.StreamEvent), acks: make(chan struct{})}
}

func (f *ashStreamer) Stream(ctx context.Context, onEvent func(loom.StreamEvent)) error {
	f.opened <- struct{}{}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case ev := <-f.events:
			onEvent(ev)
			select {
			case f.acks <- struct{}{}:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
}

const ashStreamWait = 5 * time.Second

// send hands ev to the open stream and waits until the feed has handled it.
func (f *ashStreamer) send(t *testing.T, ev loom.StreamEvent) {
	t.Helper()
	select {
	case f.events <- ev:
	case <-time.After(ashStreamWait):
		t.Fatalf("no open stream took the %s event", ev.Kind)
	}
	select {
	case <-f.acks:
	case <-time.After(ashStreamWait):
		t.Fatalf("the %s event was never handled", ev.Kind)
	}
}

func (f *ashStreamer) waitOpen(t *testing.T) {
	t.Helper()
	select {
	case <-f.opened:
	case <-time.After(ashStreamWait):
		t.Fatal("the feed never opened loom's stream")
	}
}

// newASHStreamEnv is an env with loom on and a fake stream, whose feed runs
// until the test ends. stopFeed ends it sooner.
func newASHStreamEnv(t *testing.T) (e *ashEnv, stream *ashStreamer, stopFeed context.CancelFunc) {
	t.Helper()
	e = newASHEnv(t, true)
	stream = newASHStreamer()
	e.deps.Stream = stream
	svc := service.NewAgentSessionService(e.deps)
	e.h = NewAgentSessionHandler(svc)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		svc.RunFeed(ctx)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return e, stream, cancel
}

// addActiveSession gives the item an active session with loom ID id.
func (e *ashEnv) addActiveSession(id int64) {
	rowID := uuid.New()
	e.sessions.rows[rowID] = &model.LoomSession{ID: rowID, WorkItemID: e.item.ID, LoomSessionID: &id, Status: "Running"}
}

// ashFrame is one server-sent event, or a comment line (event "", data the text).
type ashFrame struct{ event, data string }

// openStream opens the item's stream as info and returns the response and a
// channel of its frames, which closes when the body ends.
func openStream(t *testing.T, e *ashEnv, info *model.AuthInfo) (*http.Response, <-chan ashFrame) {
	t.Helper()
	srv := httptest.NewServer(e.router(info))
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+ashBase+"/stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	frames := make(chan ashFrame, 64)
	go func() {
		defer close(frames)
		sc := bufio.NewScanner(resp.Body)
		var cur ashFrame
		for sc.Scan() {
			line := sc.Text()
			switch {
			case line == "":
				if cur != (ashFrame{}) {
					frames <- cur
				}
				cur = ashFrame{}
			case strings.HasPrefix(line, ": "):
				cur = ashFrame{data: line}
			case strings.HasPrefix(line, "event: "):
				cur.event = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				cur.data = strings.TrimPrefix(line, "data: ")
			}
		}
	}()
	return resp, frames
}

func nextFrame(t *testing.T, frames <-chan ashFrame) ashFrame {
	t.Helper()
	select {
	case f, ok := <-frames:
		if !ok {
			t.Fatal("the stream ended")
		}
		return f
	case <-time.After(ashStreamWait):
		t.Fatal("no frame arrived")
	}
	return ashFrame{}
}

func wantFrame(t *testing.T, frames <-chan ashFrame, event, data string) {
	t.Helper()
	if f := nextFrame(t, frames); f.event != event || f.data != data {
		t.Fatalf("frame = %s %s, want %s %s", f.event, f.data, event, data)
	}
}

const ashSignalData = `{"namespace":"acme","project_key":"PROJ","item_number":23}`

func TestAgentSessionHandler_Stream_Access(t *testing.T) {
	e, _, _ := newASHStreamEnv(t)
	path := ashBase + "/stream"
	if w := e.serve(http.MethodGet, path, "", nil); w.Code != http.StatusUnauthorized {
		t.Errorf("no auth: %d", w.Code)
	}
	if w := e.serve(http.MethodGet, path, "", e.user(model.ProjectRoleCustomer)); w.Code != http.StatusForbidden {
		t.Errorf("customer: %d", w.Code)
	}
	if w := e.serve(http.MethodGet, path, "", e.user("")); w.Code != http.StatusNotFound {
		t.Errorf("non-member: %d", w.Code)
	}
	if w := e.serve(http.MethodGet, "/acme/projects/PROJ/items/abc/agent-session/stream", "", e.user(model.ProjectRoleViewer)); w.Code != http.StatusBadRequest {
		t.Errorf("bad item number: %d", w.Code)
	}

	off := newASHEnv(t, false)
	w := off.serve(http.MethodGet, path, "", off.user(model.ProjectRoleViewer))
	if w.Code != http.StatusServiceUnavailable || ashErrorKey(t, w) != "loom_not_configured" {
		t.Errorf("loom off: %d %s", w.Code, w.Body.String())
	}
}

func TestAgentSessionHandler_Stream_RelaysSignals(t *testing.T) {
	e, stream, _ := newASHStreamEnv(t)
	e.addActiveSession(42)
	resp, frames := openStream(t, e, e.user(model.ProjectRoleViewer))

	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Errorf("Content-Type = %q", ct)
	}
	if v := resp.Header.Get("X-Accel-Buffering"); v != "no" {
		t.Errorf("X-Accel-Buffering = %q", v)
	}
	wantFrame(t, frames, "ready", `{"live":false}`)

	stream.waitOpen(t)
	stream.send(t, loom.StreamEvent{Kind: loom.StreamSnapshot, Sessions: []loom.StreamSession{{ID: 42, State: loom.SessionState{Status: "Running"}}}})
	wantFrame(t, frames, "live", `{"live":true}`)
	wantFrame(t, frames, "session", ashSignalData)
	wantFrame(t, frames, "turns", ashSignalData)

	stream.send(t, loom.StreamEvent{Kind: loom.StreamTurns, Session: 42})
	wantFrame(t, frames, "turns", ashSignalData)
}

func TestAgentSessionHandler_Stream_SignalsCarryNoSessionData(t *testing.T) {
	e, stream, _ := newASHStreamEnv(t)
	e.addActiveSession(42)
	_, frames := openStream(t, e, e.user(model.ProjectRoleViewer))
	wantFrame(t, frames, "ready", `{"live":false}`)
	stream.waitOpen(t)
	stream.send(t, loom.StreamEvent{Kind: loom.StreamSnapshot, Sessions: []loom.StreamSession{{ID: 42, State: loom.SessionState{Status: "Running", Branch: "secret-branch"}}}})
	frames1 := []ashFrame{nextFrame(t, frames), nextFrame(t, frames), nextFrame(t, frames)}
	stream.send(t, loom.StreamEvent{Kind: loom.StreamSessionChanged, Sessions: []loom.StreamSession{{ID: 42, State: loom.SessionState{Status: "Ready"}}}})
	all := append(frames1, nextFrame(t, frames))

	if all[3].event != "session" {
		t.Errorf("the changed event's frame = %s", all[3].event)
	}
	for _, f := range all {
		if f.event == "session" || f.event == "turns" {
			if f.data != ashSignalData {
				t.Errorf("%s data = %s, want %s", f.event, f.data, ashSignalData)
			}
		}
		if strings.Contains(f.data, "status") || strings.Contains(f.data, "Ready") || strings.Contains(f.data, "secret-branch") {
			t.Errorf("a frame carries session data: %s %s", f.event, f.data)
		}
	}
}

func TestAgentSessionHandler_Stream_Pings(t *testing.T) {
	e, _, _ := newASHStreamEnv(t)
	e.h.heartbeat = 50 * time.Millisecond
	_, frames := openStream(t, e, e.user(model.ProjectRoleViewer))
	wantFrame(t, frames, "ready", `{"live":false}`)
	if f := nextFrame(t, frames); f.event != "" || f.data != ": ping" {
		t.Fatalf("frame = %+v, want a ping", f)
	}
}

func TestAgentSessionHandler_Stream_EndsWhenFeedStops(t *testing.T) {
	e, _, stopFeed := newASHStreamEnv(t)
	_, frames := openStream(t, e, e.user(model.ProjectRoleViewer))
	wantFrame(t, frames, "ready", `{"live":false}`)
	stopFeed()
	select {
	case f, ok := <-frames:
		if ok {
			t.Fatalf("a frame after the feed stopped: %+v", f)
		}
	case <-time.After(time.Second):
		t.Fatal("the response outlived the feed")
	}
}

func TestAgentSessionHandler_Stream_EndsWhenClientLeaves(t *testing.T) {
	e, _, _ := newASHStreamEnv(t)
	router := e.router(e.user(model.ProjectRoleViewer))
	returned := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(returned)
		router.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+ashBase+"/stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	// The ready frame is the handler's last write before its loop, so the
	// client leaves only once the loop is what must notice it.
	body := bufio.NewReader(resp.Body)
	for first := true; ; first = false {
		line, err := body.ReadString('\n')
		if err != nil {
			t.Fatalf("reading the ready frame: %v", err)
		}
		if first && line != "event: ready\n" {
			t.Fatalf("first line = %q, want the ready frame", line)
		}
		if line == "\n" {
			break
		}
	}
	cancel()
	select {
	case <-returned:
	case <-time.After(ashStreamWait):
		t.Fatal("the handler outlived its client")
	}
}

// --- where a session's work went: land and push results, and the branch keys ---

func TestAgentSessionHandler_Land_RecordsTheLand(t *testing.T) {
	e := newASHEnv(t, true)
	member := e.startAgent(t)
	row := e.onlyRow(t)
	resetLand := func() { row.LandedBase, row.LandedHead, row.LandedAt = nil, nil, nil }
	notRecorded := func(what string) {
		t.Helper()
		if row.LandedBase != nil || row.LandedHead != nil || row.LandedAt != nil {
			t.Fatalf("%s recorded a land: %v %v %v", what, row.LandedBase, row.LandedHead, row.LandedAt)
		}
	}

	e.loom.landRaw = ashLanded
	w := e.serve(http.MethodPost, ashBase+"/land", `{"head":"`+ashHead+`"}`, member)
	if w.Code != http.StatusOK {
		t.Fatalf("land: %d %s", w.Code, w.Body.String())
	}
	if row.LandedBase == nil || *row.LandedBase != "main" || row.LandedHead == nil || *row.LandedHead != ashHead || row.LandedAt == nil {
		t.Fatalf("recorded land: %v %v %v", row.LandedBase, row.LandedHead, row.LandedAt)
	}

	w = e.serve(http.MethodGet, ashBase, "", e.user(model.ProjectRoleViewer))
	var got struct {
		Session struct {
			Landed *struct {
				Base string    `json:"base"`
				Head string    `json:"head"`
				At   time.Time `json:"at"`
			} `json:"landed"`
		} `json:"session"`
	}
	srData(t, w, &got)
	if l := got.Session.Landed; l == nil || l.Base != "main" || l.Head != ashHead || !l.At.Equal(*row.LandedAt) {
		t.Fatalf("GET landed: %s", w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"at":"`+row.LandedAt.UTC().Format(time.RFC3339Nano)+`"`) {
		t.Fatalf("landed.at is not RFC 3339 UTC: %s", w.Body.String())
	}

	// A repeat land is a land too.
	resetLand()
	e.loom.landRaw = `{"base":"main","head":"` + ashHead + `","already":true,"notices":null}`
	if w = e.serve(http.MethodPost, ashBase+"/land", "", member); w.Code != http.StatusOK {
		t.Fatalf("repeat land: %d %s", w.Code, w.Body.String())
	}
	if row.LandedBase == nil || *row.LandedBase != "main" || row.LandedHead == nil || *row.LandedHead != ashHead || row.LandedAt == nil {
		t.Fatalf("repeat land recorded: %v %v %v", row.LandedBase, row.LandedHead, row.LandedAt)
	}

	// A refusal records nothing.
	resetLand()
	e.loom.landErr = &loom.RejectedError{Status: 409, Message: "moved"}
	if w = e.serve(http.MethodPost, ashBase+"/land", "", member); w.Code == http.StatusOK {
		t.Fatalf("refused land answered %d", w.Code)
	}
	notRecorded("a refused land")

	// An answer without base and head lands as loom answered, and records nothing.
	e.loom.landErr, e.loom.landRaw = nil, "{}"
	if w = e.serve(http.MethodPost, ashBase+"/land", "", member); w.Code != http.StatusOK {
		t.Fatalf("land answering {}: %d %s", w.Code, w.Body.String())
	}
	notRecorded("an answer of {}")
}

func TestAgentSessionHandler_Land_StoreErrorStillLands(t *testing.T) {
	e := newASHEnv(t, true)
	member := e.startAgent(t)
	e.loom.landRaw = ashLanded
	e.sessions.setLandedErr = errors.New("db down")

	w := e.serve(http.MethodPost, ashBase+"/land", "", member)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), ashHead) {
		t.Fatalf("land with a failing store: %d %s", w.Code, w.Body.String())
	}
	if row := e.onlyRow(t); row.LandedAt != nil {
		t.Fatalf("a failed store left a land: %v", row.LandedAt)
	}
}

// The session's pushed record is where the branch last went to origin: Weaver's own Push or loom's
// push-on-commit (its push block, stored apart by ADEVT-1168), whichever is later.
func TestAgentSessionHandler_Get_PushedIsTheLaterPush(t *testing.T) {
	e := newASHEnv(t, true)
	e.startAgent(t)
	row := e.onlyRow(t)
	at := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	later := at.Add(10 * time.Second)
	weavers, looms := "w1", "l1"
	tp := func(t time.Time) *time.Time { return &t }

	for _, c := range []struct {
		name                 string
		pushedAt, loomAt     *time.Time
		pushedHead, loomHead *string
		want                 string // the pushed JSON
	}{
		{"loom's push alone", nil, tp(at), nil, &looms, `"pushed":{"at":"2026-12-15T10:00:00Z","head":"l1"}`},
		{"Weaver's push after loom's", tp(later), tp(at), nil, &looms, `"pushed":{"at":"2026-12-15T10:00:10Z","head":null}`},
		{"loom's push after Weaver's", tp(at), tp(later), &weavers, &looms, `"pushed":{"at":"2026-12-15T10:00:10Z","head":"l1"}`},
		{"loom's push with an unreadable time", nil, nil, nil, &looms, `"pushed":null`},
	} {
		row.PushedAt, row.PushedHead, row.LoomPushAt, row.LoomPushHead = c.pushedAt, c.pushedHead, c.loomAt, c.loomHead
		w := e.serve(http.MethodGet, ashBase, "", e.user(model.ProjectRoleViewer))
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), c.want) {
			t.Errorf("%s: want %s in %d %s", c.name, c.want, w.Code, w.Body.String())
		}
	}
}

func TestAgentSessionHandler_Push_RecordsThePush(t *testing.T) {
	e := newASHEnv(t, true)
	member := e.startAgent(t)
	row := e.onlyRow(t)
	old := "old"
	row.PushedHead = &old
	e.loom.pushRaw = ashPushed

	if w := e.serve(http.MethodPost, ashBase+"/push", "", member); w.Code != http.StatusOK {
		t.Fatalf("push: %d %s", w.Code, w.Body.String())
	}
	if row.PushedAt == nil || row.PushedHead != nil {
		t.Fatalf("recorded push: at %v head %v", row.PushedAt, row.PushedHead)
	}
	w := e.serve(http.MethodGet, ashBase, "", e.user(model.ProjectRoleViewer))
	var got struct {
		Session struct {
			Pushed *struct {
				At   time.Time `json:"at"`
				Head *string   `json:"head"`
			} `json:"pushed"`
		} `json:"session"`
	}
	srData(t, w, &got)
	if p := got.Session.Pushed; p == nil || !p.At.Equal(*row.PushedAt) || p.Head != nil {
		t.Fatalf("GET pushed: %s", w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"pushed":{"at":"`+row.PushedAt.UTC().Format(time.RFC3339Nano)+`","head":null}`) {
		t.Fatalf("pushed is not {at: RFC 3339 UTC, head: null}: %s", w.Body.String())
	}

	for name, err := range map[string]error{
		"a refusal":   &loom.RejectedError{Status: 409, Message: "no"},
		"unreachable": loom.ErrUnreachable,
	} {
		row.PushedAt = nil
		e.loom.pushErr = err
		if w = e.serve(http.MethodPost, ashBase+"/push", "", member); w.Code == http.StatusOK {
			t.Fatalf("%s: push answered 200", name)
		}
		if row.PushedAt != nil {
			t.Fatalf("%s recorded a push: %v", name, row.PushedAt)
		}
	}
}

func TestAgentSessionHandler_Push_StoreErrorStillPushes(t *testing.T) {
	e := newASHEnv(t, true)
	member := e.startAgent(t)
	e.loom.pushRaw = ashPushed
	e.sessions.setPushedErr = errors.New("db down")

	w := e.serve(http.MethodPost, ashBase+"/push", "", member)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "pushed agent/1") {
		t.Fatalf("push with a failing store: %d %s", w.Code, w.Body.String())
	}
	if row := e.onlyRow(t); row.PushedAt != nil {
		t.Fatalf("a failed store left a push: %v", row.PushedAt)
	}
}

func TestAgentSessionHandler_Get_BranchFields(t *testing.T) {
	e := newASHEnv(t, true)
	e.startAgent(t)
	viewer := e.user(model.ProjectRoleViewer)
	row := e.onlyRow(t)

	// A row from before the fields: every key is there, null.
	w := e.serve(http.MethodGet, ashBase, "", viewer)
	for _, key := range []string{"branch", "head", "ahead", "pr", "landed", "pushed"} {
		if !strings.Contains(w.Body.String(), `"`+key+`":null`) {
			t.Fatalf("key %q is not present and null: %s", key, w.Body.String())
		}
	}

	type answer struct {
		Branch *string `json:"branch"`
		Head   *string `json:"head"`
		Ahead  *int    `json:"ahead"`
		PR     *struct {
			Number int     `json:"number"`
			URL    *string `json:"url"`
		} `json:"pr"`
		Pushed *struct {
			At   time.Time `json:"at"`
			Head *string   `json:"head"`
		} `json:"pushed"`
	}
	h, branch, pushedAt := "abc123", "agent/1", time.Date(2026, 12, 13, 8, 0, 0, 0, time.UTC)
	two, pr := 2, 12
	row.Branch, row.HeadCommit, row.Ahead, row.AheadHead = &branch, &h, &two, &h
	row.PRNumber, row.PRURL = &pr, nil
	row.PushedAt, row.PushedHead = &pushedAt, &h

	w = e.serve(http.MethodGet, ashBase, "", viewer)
	var wrapped struct {
		Session answer `json:"session"`
	}
	srData(t, w, &wrapped)
	got := wrapped.Session
	if got.Branch == nil || *got.Branch != "agent/1" || got.Head == nil || *got.Head != h || got.Ahead == nil || *got.Ahead != 2 {
		t.Fatalf("branch facts: %s", w.Body.String())
	}
	if got.PR == nil || got.PR.Number != 12 || got.PR.URL != nil {
		t.Fatalf("pr: %s", w.Body.String())
	}
	if got.Pushed == nil || !got.Pushed.At.Equal(pushedAt) || got.Pushed.Head == nil || *got.Pushed.Head != h {
		t.Fatalf("pushed: %s", w.Body.String())
	}

	// A pull request with a URL sends it.
	prURL := "https://github.com/acme/repo/pull/12"
	row.PRURL = &prURL
	w = e.serve(http.MethodGet, ashBase, "", viewer)
	wrapped.Session = answer{}
	srData(t, w, &wrapped)
	if got := wrapped.Session; got.PR == nil || got.PR.Number != 12 || got.PR.URL == nil || *got.PR.URL != prURL {
		t.Fatalf("pr with a url: %s", w.Body.String())
	}

	// A count made at another head is not usable.
	other := "other"
	row.AheadHead = &other
	w = e.serve(http.MethodGet, ashBase, "", viewer)
	wrapped.Session = answer{}
	srData(t, w, &wrapped)
	got = wrapped.Session
	if got.Ahead != nil || !strings.Contains(w.Body.String(), `"ahead":null`) {
		t.Fatalf("ahead counted at another head: %s", w.Body.String())
	}
}

func TestAgentSessionHandler_ListArchives_BranchFields(t *testing.T) {
	e := newASHEnv(t, true)
	row, _ := e.seedArchive("[PROJ-23] Fix login", nil)
	branch, base, head := "agent/1", "main", ashHead
	landedAt := time.Date(2026, 12, 4, 11, 0, 0, 0, time.UTC)
	row.Branch, row.LandedBase, row.LandedHead, row.LandedAt = &branch, &base, &head, &landedAt

	w := e.serve(http.MethodGet, ashBase+"/archives", "", e.user(model.ProjectRoleViewer))
	var list []struct {
		Session struct {
			Branch *string `json:"branch"`
			Landed *struct {
				Base string    `json:"base"`
				Head string    `json:"head"`
				At   time.Time `json:"at"`
			} `json:"landed"`
		} `json:"session"`
	}
	srData(t, w, &list)
	if w.Code != http.StatusOK || len(list) != 1 {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	s := list[0].Session
	if s.Branch == nil || *s.Branch != "agent/1" || s.Landed == nil || s.Landed.Base != "main" || s.Landed.Head != ashHead || !s.Landed.At.Equal(landedAt) {
		t.Fatalf("archive branch facts: %s", w.Body.String())
	}
}

// ashTypeWorkflows maps the item's type to one workflow; any other type has no mapping.
type ashTypeWorkflows struct {
	service.ProjectTypeWorkflowRepository
	itemType   string
	workflowID uuid.UUID
}

func (f ashTypeWorkflows) GetByProjectAndType(_ context.Context, projectID uuid.UUID, itemType string) (*model.ProjectTypeWorkflow, error) {
	if itemType != f.itemType {
		return nil, model.ErrNotFound
	}
	return &model.ProjectTypeWorkflow{ProjectID: projectID, WorkItemType: itemType, WorkflowID: f.workflowID}, nil
}

type ashWorkflows struct{ wf *model.Workflow }

func (f ashWorkflows) GetByID(_ context.Context, id uuid.UUID) (*model.Workflow, error) {
	if id == f.wf.ID {
		return f.wf, nil
	}
	return nil, model.ErrNotFound
}

func TestAgentSessionHandler_Start_StatusSection(t *testing.T) {
	const noStatusLine = "Never change the item's status"
	start := func(t *testing.T, itemType string, movesItems bool) string {
		t.Helper()
		e := newASHEnv(t, true)
		wf := &model.Workflow{
			ID: uuid.New(), Name: "Superpowers Workflow", AgentMovesItems: movesItems,
			Statuses: []model.WorkflowStatus{
				{Name: "design", DisplayName: "Design", Category: model.CategoryInProgress},
				{Name: "plan", DisplayName: "Plan", Category: model.CategoryInProgress, Position: 1},
			},
			Transitions: []model.WorkflowTransition{{FromStatus: "design", ToStatus: "plan"}},
		}
		e.item.Status = "design"
		deps := e.deps
		deps.Workflows = service.NewItemWorkflowResolver(ashTypeWorkflows{itemType: itemType, workflowID: wf.ID}, ashWorkflows{wf})
		e.h = NewAgentSessionHandler(service.NewAgentSessionService(deps))
		w := e.serve(http.MethodPost, ashBase+"/", `{}`, e.starter(model.ProjectRoleMember))
		if w.Code != http.StatusCreated || len(e.loom.created) != 1 {
			t.Fatalf("start: %d %s", w.Code, w.Body.String())
		}
		return e.loom.created[0].Prompt
	}

	t.Run("a workflow whose sessions move items gives a Status section", func(t *testing.T) {
		prompt := start(t, "bug", true)
		for _, want := range []string{"## Status", "runs on Superpowers Workflow", "It is now Design.", "- Design → Plan"} {
			if !strings.Contains(prompt, want) {
				t.Errorf("prompt should contain %q:\n%s", want, prompt)
			}
		}
		if strings.Contains(prompt, noStatusLine) {
			t.Errorf("prompt should not forbid a status change:\n%s", prompt)
		}
	})
	t.Run("the setting off keeps the old rule", func(t *testing.T) {
		prompt := start(t, "bug", false)
		if strings.Contains(prompt, "## Status") || !strings.Contains(prompt, noStatusLine) {
			t.Errorf("prompt should have no Status section and forbid a status change:\n%s", prompt)
		}
	})
	t.Run("an item with no workflow keeps the old rule", func(t *testing.T) {
		prompt := start(t, "task", true) // the mapping is for bugs; the project has no default
		if strings.Contains(prompt, "## Status") || !strings.Contains(prompt, noStatusLine) {
			t.Errorf("prompt should have no Status section and forbid a status change:\n%s", prompt)
		}
	})
}

// --- starting as a session agent ---

// withAgents puts the given agent rows behind the handler's service, as the
// server wires its session agents, and returns the repository.
func (e *ashEnv) withAgents(rows ...model.AssistantAgent) *aahRepo {
	repo := &aahRepo{rows: rows}
	e.deps.Agents = service.NewAssistantAgentService(service.AssistantAgentDeps{Repo: repo}).In(assistant.PlaceSession)
	e.h = NewAgentSessionHandler(service.NewAgentSessionService(e.deps))
	return repo
}

// ashSessionAgent is a custom session agent that sets every setting.
func ashSessionAgent(key, name string) model.AssistantAgent {
	instructions, mdl, effort, account, mode := "Build it.", "opus", "high", "work", "auto"
	return model.AssistantAgent{
		ID: uuid.New(), Key: key, Name: name, Description: name + " builds", Icon: "hammer",
		Instructions: &instructions, ToolSet: assistant.ToolSetAgent, UnattendedRule: assistant.UnattendedOff,
		Model: &mdl, Effort: &effort, Account: &account, PermissionMode: &mode, Place: assistant.PlaceSession,
	}
}

// ashChatAgent is a custom chat agent.
func ashChatAgent(key, name string) model.AssistantAgent {
	instructions := "Design it."
	return model.AssistantAgent{
		ID: uuid.New(), Key: key, Name: name, Instructions: &instructions,
		ToolSet: assistant.ToolSetAssistant, UnattendedRule: assistant.UnattendedStandard, Place: assistant.PlaceChat,
	}
}

func TestAgentSessionHandler_Start_AsAnAgent(t *testing.T) {
	e := newASHEnv(t, true)
	agent := ashSessionAgent("implementer", "Implementer")
	e.withAgents(agent)

	w := e.serve(http.MethodPost, ashBase+"/", `{"agent":"implementer"}`, e.starter(model.ProjectRoleMember))
	if w.Code != http.StatusCreated {
		t.Fatalf("start as an agent: %d %s", w.Code, w.Body.String())
	}
	if len(e.loom.created) != 1 {
		t.Fatalf("loom creates = %d, want 1", len(e.loom.created))
	}
	req := e.loom.created[0]
	if req.Model != "opus" || req.Effort != "high" || req.Account != "work" || req.PermissionMode != "auto" {
		t.Fatalf("create = model %q effort %q account %q mode %q, want the agent's", req.Model, req.Effort, req.Account, req.PermissionMode)
	}
	if got := req.MCPServers["weaver"].Env["WEAVER_TOOLSET"]; got != "agent" {
		t.Fatalf("WEAVER_TOOLSET = %q, want the agent's tool set", got)
	}
	row := e.onlyRow(t)
	if row.AgentID == nil || *row.AgentID != agent.ID {
		t.Fatalf("row AgentID = %v, want %s", row.AgentID, agent.ID)
	}
	if row.Model == nil || *row.Model != "opus" || row.Effort == nil || *row.Effort != "high" {
		t.Fatalf("row model/effort = %v/%v, want what was sent", row.Model, row.Effort)
	}
}

func TestAgentSessionHandler_Start_DialogValueWins(t *testing.T) {
	e := newASHEnv(t, true)
	e.withAgents(ashSessionAgent("implementer", "Implementer"))

	w := e.serve(http.MethodPost, ashBase+"/", `{"agent":"implementer","model":" sonnet "}`, e.starter(model.ProjectRoleMember))
	if w.Code != http.StatusCreated {
		t.Fatalf("start: %d %s", w.Code, w.Body.String())
	}
	req := e.loom.created[0]
	if req.Model != "sonnet" || req.Effort != "high" || req.Account != "work" {
		t.Fatalf("create = model %q effort %q account %q, want the dialog's sonnet over the agent's high and work", req.Model, req.Effort, req.Account)
	}
	if row := e.onlyRow(t); row.Model == nil || *row.Model != "sonnet" {
		t.Fatalf("row model = %v, want sonnet", row.Model)
	}
}

func TestAgentSessionHandler_Start_UnknownAgent(t *testing.T) {
	e := newASHEnv(t, true)
	e.withAgents(ashSessionAgent("implementer", "Implementer"))

	w := e.serve(http.MethodPost, ashBase+"/", `{"agent":"nobody"}`, e.starter(model.ProjectRoleMember))
	if w.Code != http.StatusBadRequest || ashErrorKey(t, w) != "agent_session_agent_unknown" {
		t.Fatalf("unknown agent: %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"agent":"nobody"`) {
		t.Fatalf("the error should carry the key as its agent param: %s", w.Body.String())
	}
	e.nothingCreated(t)
}

// A session agent whose stored tool set is not a session tool set is refused
// as an unknown agent, the start's input, before loom is called.
func TestAgentSessionHandler_Start_UnknownToolSetIsUnknown(t *testing.T) {
	e := newASHEnv(t, true)
	agent := ashSessionAgent("odd-tools", "Odd Tools")
	agent.ToolSet = "no-such-set"
	e.withAgents(agent)

	w := e.serve(http.MethodPost, ashBase+"/", `{"agent":"odd-tools"}`, e.starter(model.ProjectRoleMember))
	if w.Code != http.StatusBadRequest || ashErrorKey(t, w) != "agent_session_agent_unknown" {
		t.Fatalf("agent with an unknown tool set: %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"agent":"odd-tools"`) {
		t.Fatalf("the error should carry the key as its agent param: %s", w.Body.String())
	}
	e.nothingCreated(t)
}

func TestAgentSessionHandler_Start_NoAgentServiceIsUnknown(t *testing.T) {
	e := newASHEnv(t, true) // no Agents dep
	w := e.serve(http.MethodPost, ashBase+"/", `{"agent":"implementer"}`, e.starter(model.ProjectRoleMember))
	if w.Code != http.StatusBadRequest || ashErrorKey(t, w) != "agent_session_agent_unknown" {
		t.Fatalf("agent without a service: %d %s", w.Code, w.Body.String())
	}
	e.nothingCreated(t)
}

func TestAgentSessionHandler_Start_ChatAgentIsUnknown(t *testing.T) {
	e := newASHEnv(t, true)
	e.withAgents(ashSessionAgent("implementer", "Implementer"), ashChatAgent("designer", "Designer"))

	w := e.serve(http.MethodPost, ashBase+"/", `{"agent":"designer"}`, e.starter(model.ProjectRoleMember))
	if w.Code != http.StatusBadRequest || ashErrorKey(t, w) != "agent_session_agent_unknown" {
		t.Fatalf("chat agent: %d %s", w.Code, w.Body.String())
	}
	e.nothingCreated(t)
}

// The bot may start a plain session, never one as an agent: a session could
// otherwise start another under a looser permission mode than its own.
func TestAgentSessionHandler_Start_BotMayNotNameAnAgent(t *testing.T) {
	e := newASHEnv(t, true)
	e.withAgents(ashSessionAgent("implementer", "Implementer"))
	bot := e.starter(model.ProjectRoleMember)
	bot.Email = "Agent@Example.com" // the configured agent user, matched case-insensitively
	bot.KeyType = model.KeyTypeUser

	w := e.serve(http.MethodPost, ashBase+"/", `{"agent":"implementer"}`, bot)
	if w.Code != http.StatusForbidden || ashErrorKey(t, w) != "agent_session_agent_refused" {
		t.Fatalf("bot start as an agent: %d %s", w.Code, w.Body.String())
	}
	e.nothingCreated(t)

	// Refused before the key is looked up, so an unknown key tells the bot nothing.
	w = e.serve(http.MethodPost, ashBase+"/", `{"agent":"nobody"}`, bot)
	if w.Code != http.StatusForbidden || ashErrorKey(t, w) != "agent_session_agent_refused" {
		t.Fatalf("bot start as an unknown agent: %d %s", w.Code, w.Body.String())
	}
	e.nothingCreated(t)

	if w := e.serve(http.MethodPost, ashBase+"/", `{}`, bot); w.Code != http.StatusCreated {
		t.Fatalf("bot plain start: %d %s", w.Code, w.Body.String())
	}
	if row := e.onlyRow(t); row.AgentID != nil {
		t.Fatalf("a plain bot start stored AgentID %v", row.AgentID)
	}
}

// A start that names no agent sends loom what it always did, with the agent
// service wired or not.
func TestAgentSessionHandler_Start_PlainIsUnchanged(t *testing.T) {
	for _, wired := range []bool{false, true} {
		t.Run(fmt.Sprint("agents wired: ", wired), func(t *testing.T) {
			e := newASHEnv(t, true)
			if wired {
				e.withAgents(ashSessionAgent("implementer", "Implementer"))
			}
			w := e.serve(http.MethodPost, ashBase+"/", `{"account":"work","model":"opus","effort":"high"}`, e.starter(model.ProjectRoleMember))
			if w.Code != http.StatusCreated {
				t.Fatalf("plain start: %d %s", w.Code, w.Body.String())
			}
			req := e.loom.created[0]
			raw, err := json.Marshal(req)
			if err != nil {
				t.Fatal(err)
			}
			var keys map[string]json.RawMessage
			if err := json.Unmarshal(raw, &keys); err != nil {
				t.Fatal(err)
			}
			names := make([]string, 0, len(keys))
			for k := range keys {
				names = append(names, k)
			}
			sort.Strings(names)
			if got := strings.Join(names, ","); got != "account,effort,mcp_servers,model,prompt,title,workspace" {
				t.Fatalf("create's keys = %s; a plain start has no permission_mode or branch", got)
			}
			if req.Account != "work" || req.Model != "opus" || req.Effort != "high" {
				t.Fatalf("create = %+v, want the dialog's values", req)
			}
			if got := req.MCPServers["weaver"].Env["WEAVER_TOOLSET"]; got != "agent" {
				t.Fatalf("WEAVER_TOOLSET = %q, want agent", got)
			}
			if row := e.onlyRow(t); row.AgentID != nil {
				t.Fatalf("row AgentID = %v, want nil", row.AgentID)
			}
		})
	}
}

// A failed read of the session agents answers agents [] and keeps the rest:
// the Start dialog still opens for a plain start.
func TestAgentSessionHandler_LaunchOptions_AgentListFailureLeavesTheRest(t *testing.T) {
	e := newASHEnv(t, true)
	_, agents := e.withCountedAgents(ashSessionAgent("implementer", "Implementer"))
	agents.listErr = errors.New("boom")
	e.loom.launch = loom.LaunchDefaults{Account: "work", Accounts: []string{"default", "work"}, Model: "sonnet", Models: []string{"default", "sonnet"}}

	w := e.serve(http.MethodGet, ashBase+"/launch-options", "", e.user(model.ProjectRoleMember))
	var got struct {
		Account  string   `json:"account"`
		Accounts []string `json:"accounts"`
		Model    string   `json:"model"`
		Agents   []any    `json:"agents"`
	}
	srData(t, w, &got)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"agents":[]`) || len(got.Agents) != 0 {
		t.Fatalf("launch options with a failing agent list: %d %s", w.Code, w.Body.String())
	}
	if got.Account != "work" || strings.Join(got.Accounts, ",") != "default,work" || got.Model != "sonnet" {
		t.Fatalf("the other fields = %+v, want the launch defaults intact", got)
	}
}

func TestAgentSessionHandler_LaunchOptions_ListsSessionAgents(t *testing.T) {
	e := newASHEnv(t, true)
	member := e.user(model.ProjectRoleMember) // not the assignee: reading starts nothing
	type agentOut struct {
		Key            string  `json:"key"`
		Name           string  `json:"name"`
		Description    string  `json:"description"`
		Icon           string  `json:"icon"`
		Model          *string `json:"model"`
		Effort         *string `json:"effort"`
		Account        *string `json:"account"`
		PermissionMode *string `json:"permission_mode"`
	}
	read := func() (raw string, agents []agentOut) {
		t.Helper()
		w := e.serve(http.MethodGet, ashBase+"/launch-options", "", member)
		if w.Code != http.StatusOK {
			t.Fatalf("launch options: %d %s", w.Code, w.Body.String())
		}
		var got struct {
			Agents []agentOut `json:"agents"`
		}
		srData(t, w, &got)
		return w.Body.String(), got.Agents
	}

	// Without the agent service, or with no session agent, agents is [].
	if raw, agents := read(); len(agents) != 0 || !strings.Contains(raw, `"agents":[]`) {
		t.Fatalf("no agent service: %s", raw)
	}
	bare := ashSessionAgent("bare", "Bare")
	bare.Model, bare.Effort, bare.Account, bare.PermissionMode = nil, nil, nil, nil
	e.withAgents(ashChatAgent("designer", "Designer"))
	if raw, _ := read(); !strings.Contains(raw, `"agents":[]`) {
		t.Fatalf("only a chat agent: %s", raw)
	}

	implementer := ashSessionAgent("implementer", "Implementer")
	e.withAgents(implementer, ashChatAgent("designer", "Designer"), bare)
	raw, agents := read()
	if len(agents) != 2 || agents[0].Key != "bare" || agents[1].Key != "implementer" {
		t.Fatalf("agents = %+v, want the two session agents by name", agents)
	}
	if a := agents[1]; a.Name != "Implementer" || a.Description != "Implementer builds" || a.Icon != "hammer" ||
		a.Model == nil || *a.Model != "opus" || a.Effort == nil || *a.Effort != "high" ||
		a.Account == nil || *a.Account != "work" || a.PermissionMode == nil || *a.PermissionMode != "auto" {
		t.Fatalf("implementer = %+v", a)
	}
	if a := agents[0]; a.Model != nil || a.Effort != nil || a.Account != nil || a.PermissionMode != nil {
		t.Fatalf("bare = %+v, want unset settings", a)
	}
	if !strings.Contains(raw, `"model":null`) || strings.Contains(raw, "Build it.") {
		t.Fatalf("unset settings are null and the instructions are not listed: %s", raw)
	}
}

// --- every session names its agent ---

// ashAgentRefs is the session agents of a handler test, counting the Refs
// lookups and failing them when err is set, and failing the list when listErr
// is.
type ashAgentRefs struct {
	service.AgentSessionAgents
	calls   int
	err     error
	listErr error // fails ListResolved
}

func (a *ashAgentRefs) ListResolved(ctx context.Context) ([]service.ResolvedAgent, error) {
	if a.listErr != nil {
		return nil, a.listErr
	}
	return a.AgentSessionAgents.ListResolved(ctx)
}

func (a *ashAgentRefs) Refs(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]model.AssistantAgentRef, error) {
	a.calls++
	if a.err != nil {
		return nil, a.err
	}
	return a.AgentSessionAgents.Refs(ctx, ids)
}

// withCountedAgents is withAgents with its lookups counted.
func (e *ashEnv) withCountedAgents(rows ...model.AssistantAgent) (*aahRepo, *ashAgentRefs) {
	repo := e.withAgents(rows...)
	counted := &ashAgentRefs{AgentSessionAgents: e.deps.Agents}
	e.deps.Agents = counted
	e.h = NewAgentSessionHandler(service.NewAgentSessionService(e.deps))
	return repo, counted
}

// ashWantAgent fails unless the session object has an agent key holding the
// implementer's key, name and icon, or null when want is false.
func ashWantAgent(t *testing.T, session map[string]any, want bool) {
	t.Helper()
	got, ok := session["agent"]
	if !ok {
		t.Fatalf("session has no agent key: %v", session)
	}
	if !want {
		if got != nil {
			t.Fatalf("agent = %v, want null", got)
		}
		return
	}
	if !reflect.DeepEqual(got, map[string]any{"key": "implementer", "name": "Implementer", "icon": "hammer"}) {
		t.Fatalf("agent = %v, want the implementer's key, name and icon", got)
	}
}

// ashSeedRow adds an active session of a new item running as agentID (when
// non-nil) and returns it.
func (e *ashEnv) ashSeedRow(agentID *uuid.UUID) *model.LoomSession {
	row := &model.LoomSession{ID: uuid.New(), WorkItemID: uuid.New(), LoomWorkspace: "weaver", Status: "Running", AgentID: agentID,
		CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}
	e.sessions.rows[row.ID] = row
	return row
}

// ashRowsByID decodes a list of session objects by id.
func ashRowsByID(t *testing.T, w *httptest.ResponseRecorder) map[string]map[string]any {
	t.Helper()
	var rows []map[string]any
	srData(t, w, &rows)
	if w.Code != http.StatusOK {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	out := map[string]map[string]any{}
	for _, r := range rows {
		out[r["id"].(string)] = r
	}
	return out
}

func TestAgentSessionHandler_Start_AnswerNamesTheAgent(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       bool
	}{
		{"as an agent", `{"agent":"implementer"}`, true},
		{"plain", `{"instructions":"go"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newASHEnv(t, true)
			e.withAgents(ashSessionAgent("implementer", "Implementer"))
			w := e.serve(http.MethodPost, ashBase+"/", tc.body, e.starter(model.ProjectRoleMember))
			var got struct {
				Session map[string]any `json:"session"`
			}
			srData(t, w, &got)
			if w.Code != http.StatusCreated {
				t.Fatalf("start: %d %s", w.Code, w.Body.String())
			}
			ashWantAgent(t, got.Session, tc.want)
		})
	}
}

func TestAgentSessionHandler_Get_NamesTheAgent(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       bool
	}{
		{"as an agent", `{"agent":"implementer"}`, true},
		{"plain", `{"instructions":"go"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newASHEnv(t, true)
			e.withAgents(ashSessionAgent("implementer", "Implementer"))
			member := e.starter(model.ProjectRoleMember)
			if w := e.serve(http.MethodPost, ashBase+"/", tc.body, member); w.Code != http.StatusCreated {
				t.Fatalf("start: %d %s", w.Code, w.Body.String())
			}
			w := e.serve(http.MethodGet, ashBase+"/", "", member)
			var got struct {
				Session map[string]any `json:"session"`
			}
			srData(t, w, &got)
			if w.Code != http.StatusOK {
				t.Fatalf("get: %d %s", w.Code, w.Body.String())
			}
			ashWantAgent(t, got.Session, tc.want)
		})
	}
}

// Close, copy-now and skip-wrap-up answer with the session as Get does.
func TestAgentSessionHandler_CloseRoutes_NameTheAgent(t *testing.T) {
	e := newASHEnv(t, true)
	e.withAgents(ashSessionAgent("implementer", "Implementer"))
	member := e.starter(model.ProjectRoleMember)
	if w := e.serve(http.MethodPost, ashBase+"/", `{"agent":"implementer"}`, member); w.Code != http.StatusCreated {
		t.Fatalf("start: %d %s", w.Code, w.Body.String())
	}
	for _, path := range []string{"/close", "/close/copy-now", "/close/skip-wrap-up"} {
		w := e.serve(http.MethodPost, ashBase+path, "", member)
		var got struct {
			Session map[string]any `json:"session"`
		}
		srData(t, w, &got)
		if w.Code != http.StatusAccepted {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
		ashWantAgent(t, got.Session, true)
	}
}

func TestAgentSessionHandler_ListProject_NamesTheAgent(t *testing.T) {
	e := newASHEnv(t, true)
	agent := ashSessionAgent("implementer", "Implementer")
	e.withAgents(agent)
	with, plain := e.ashSeedRow(&agent.ID), e.ashSeedRow(nil)

	rows := ashRowsByID(t, e.serve(http.MethodGet, "/acme/projects/PROJ/"+PathAgentSessions, "", e.user(model.ProjectRoleViewer)))
	ashWantAgent(t, rows[with.ID.String()], true)
	ashWantAgent(t, rows[plain.ID.String()], false)
}

func TestAgentSessionHandler_ListActive_NamesTheAgent(t *testing.T) {
	e := newASHEnv(t, true)
	agent := ashSessionAgent("implementer", "Implementer")
	e.withAgents(agent)
	with, plain := e.ashSeedRow(&agent.ID), e.ashSeedRow(nil)

	rows := ashRowsByID(t, e.serve(http.MethodGet, "/acme/projects/PROJ/"+PathAgentSessions+"/active", "", e.user(model.ProjectRoleViewer)))
	ashWantAgent(t, rows[with.ID.String()], true)
	ashWantAgent(t, rows[plain.ID.String()], false)
}

func TestAgentSessionHandler_ListNeedsYouAndMine_NameTheAgent(t *testing.T) {
	e := newASHEnv(t, true)
	agent := ashSessionAgent("implementer", "Implementer")
	e.withAgents(agent)
	needs := func(agentID *uuid.UUID) model.NeedsYouLoomSession {
		return model.NeedsYouLoomSession{
			ActiveLoomSession: model.ActiveLoomSession{
				LoomSession: model.LoomSession{ID: uuid.New(), WorkItemID: uuid.New(), Status: "Running", AgentID: agentID},
				ItemNumber:  23, ItemTitle: "Fix login redirect",
			},
			ProjectKey: "PROJ", ProjectName: "Project", NamespaceSlug: "acme", NamespaceName: "Acme", Role: "member",
		}
	}
	with, plain := needs(&agent.ID), needs(nil)
	e.sessions.needsYou = []model.NeedsYouLoomSession{with, plain}
	e.sessions.mine = []model.NeedsYouLoomSession{plain, with}
	for _, path := range []string{"/user/agent-sessions/needs-you", "/user/agent-sessions"} {
		rows := ashRowsByID(t, e.serve(http.MethodGet, path, "", e.user("")))
		ashWantAgent(t, rows[with.ID.String()], true)
		ashWantAgent(t, rows[plain.ID.String()], false)
	}
}

func TestAgentSessionHandler_ListArchives_NamesTheAgent(t *testing.T) {
	e := newASHEnv(t, true)
	agent := ashSessionAgent("implementer", "Implementer")
	e.withAgents(agent)
	row, _ := e.seedArchive("[PROJ-23] Fix login", nil)
	row.AgentID = &agent.ID

	w := e.serve(http.MethodGet, ashBase+"/archives", "", e.user(model.ProjectRoleViewer))
	var list []struct {
		Session map[string]any `json:"session"`
	}
	srData(t, w, &list)
	if w.Code != http.StatusOK || len(list) != 1 {
		t.Fatalf("archives: %d %s", w.Code, w.Body.String())
	}
	ashWantAgent(t, list[0].Session, true)
}

// The archive list asks for the agents' names once, however many archives ran
// as an agent.
func TestAgentSessionHandler_ListArchives_LooksUpAgentsOnce(t *testing.T) {
	e := newASHEnv(t, true)
	a, b := ashSessionAgent("implementer", "Implementer"), ashSessionAgent("reviewer", "Reviewer")
	_, refs := e.withCountedAgents(a, b)
	first, _ := e.seedArchive("[PROJ-23] Fix login", nil)
	second, _ := e.seedArchive("[PROJ-23] Review login", nil)
	first.AgentID, second.AgentID = &a.ID, &b.ID

	w := e.serve(http.MethodGet, ashBase+"/archives", "", e.user(model.ProjectRoleViewer))
	var list []struct {
		Session map[string]any `json:"session"`
	}
	srData(t, w, &list)
	if w.Code != http.StatusOK || len(list) != 2 {
		t.Fatalf("archives: %d %s", w.Code, w.Body.String())
	}
	if refs.calls != 1 {
		t.Fatalf("Refs calls for two archives that ran as agents = %d, want 1", refs.calls)
	}
	names := map[string]bool{}
	for _, item := range list {
		agent, ok := item.Session["agent"].(map[string]any)
		if !ok {
			t.Fatalf("an archive has no agent: %v", item.Session)
		}
		names[agent["name"].(string)] = true
	}
	if !names["Implementer"] || !names["Reviewer"] {
		t.Fatalf("agent names = %v, want both agents named", names)
	}
}

// Review Focus 3: the name a session shows is the agent's as it is now.
func TestAgentSessionHandler_Get_DeletedAgentKeepsItsName(t *testing.T) {
	e := newASHEnv(t, true)
	agent := ashSessionAgent("implementer", "Implementer")
	repo := e.withAgents(agent)
	member := e.starter(model.ProjectRoleMember)
	if w := e.serve(http.MethodPost, ashBase+"/", `{"agent":"implementer"}`, member); w.Code != http.StatusCreated {
		t.Fatalf("start: %d %s", w.Code, w.Body.String())
	}
	now := time.Now().UTC()
	repo.rows[0].DeletedAt = &now

	w := e.serve(http.MethodGet, ashBase+"/", "", member)
	var got struct {
		Session map[string]any `json:"session"`
	}
	srData(t, w, &got)
	if w.Code != http.StatusOK {
		t.Fatalf("get: %d %s", w.Code, w.Body.String())
	}
	ashWantAgent(t, got.Session, true)
}

func TestAgentSessionHandler_Get_RenamedAgentShowsItsNewName(t *testing.T) {
	e := newASHEnv(t, true)
	repo := e.withAgents(ashSessionAgent("implementer", "Implementer"))
	member := e.starter(model.ProjectRoleMember)
	if w := e.serve(http.MethodPost, ashBase+"/", `{"agent":"implementer"}`, member); w.Code != http.StatusCreated {
		t.Fatalf("start: %d %s", w.Code, w.Body.String())
	}
	repo.rows[0].Name, repo.rows[0].Icon = "Builder", "wrench"

	w := e.serve(http.MethodGet, ashBase+"/", "", member)
	var got struct {
		Session map[string]any `json:"session"`
	}
	srData(t, w, &got)
	if w.Code != http.StatusOK {
		t.Fatalf("get: %d %s", w.Code, w.Body.String())
	}
	if want := (map[string]any{"key": "implementer", "name": "Builder", "icon": "wrench"}); !reflect.DeepEqual(got.Session["agent"], want) {
		t.Fatalf("agent = %v, want %v", got.Session["agent"], want)
	}
}

// A list asks for the names once, for the distinct agents of its rows, and a
// list of plain sessions asks for none.
func TestAgentSessionHandler_List_LooksUpAgentsOncePerResponse(t *testing.T) {
	e := newASHEnv(t, true)
	a, b := ashSessionAgent("implementer", "Implementer"), ashSessionAgent("reviewer", "Reviewer")
	_, refs := e.withCountedAgents(a, b)
	viewer := e.user(model.ProjectRoleViewer)
	const listPath = "/acme/projects/PROJ/" + PathAgentSessions

	e.ashSeedRow(nil)
	e.ashSeedRow(nil)
	if w := e.serve(http.MethodGet, listPath, "", viewer); w.Code != http.StatusOK {
		t.Fatalf("plain list: %d %s", w.Code, w.Body.String())
	}
	if refs.calls != 0 {
		t.Fatalf("Refs calls for plain sessions = %d, want 0", refs.calls)
	}

	e.ashSeedRow(&a.ID)
	e.ashSeedRow(&a.ID)
	e.ashSeedRow(&b.ID)
	rows := ashRowsByID(t, e.serve(http.MethodGet, listPath, "", viewer))
	if refs.calls != 1 {
		t.Fatalf("Refs calls for a list of rows sharing and differing in agents = %d, want 1", refs.calls)
	}
	byKey := map[string]int{}
	for _, r := range rows {
		if agent, ok := r["agent"].(map[string]any); ok {
			byKey[agent["key"].(string)]++
		}
	}
	if byKey["implementer"] != 2 || byKey["reviewer"] != 1 {
		t.Fatalf("agents by key = %v, want two implementer rows and one reviewer row", byKey)
	}
}

// A failed name lookup is logged and never fails the route: the session shows
// with agent null.
func TestAgentSessionHandler_FailedAgentLookupLeavesAgentNull(t *testing.T) {
	e := newASHEnv(t, true)
	agent := ashSessionAgent("implementer", "Implementer")
	_, refs := e.withCountedAgents(agent)
	member := e.starter(model.ProjectRoleMember)
	if w := e.serve(http.MethodPost, ashBase+"/", `{"agent":"implementer"}`, member); w.Code != http.StatusCreated {
		t.Fatalf("start: %d %s", w.Code, w.Body.String())
	}
	refs.err = errors.New("boom")

	w := e.serve(http.MethodGet, ashBase+"/", "", member)
	var got struct {
		Session map[string]any `json:"session"`
	}
	srData(t, w, &got)
	if w.Code != http.StatusOK {
		t.Fatalf("get with a failing lookup: %d %s", w.Code, w.Body.String())
	}
	ashWantAgent(t, got.Session, false)

	w = e.serve(http.MethodGet, "/acme/projects/PROJ/"+PathAgentSessions, "", e.user(model.ProjectRoleViewer))
	rows := ashRowsByID(t, w)
	if len(rows) != 1 {
		t.Fatalf("list = %d rows, want 1: %s", len(rows), w.Body.String())
	}
	for _, r := range rows {
		ashWantAgent(t, r, false)
	}
	if refs.calls < 2 {
		t.Fatalf("Refs calls = %d, want the failing lookups made", refs.calls)
	}
}

// ashTags stands in for the tag service: it renders any refs to one fixed block
// and records who asked.
type ashTags struct {
	results []model.AssistantTagResult
	err     error
	info    *model.AuthInfo
	context model.AssistantTagContext
	refs    []model.AssistantTagRef
	q       string
	renders int
}

func (f *ashTags) Search(_ context.Context, info *model.AuthInfo, q string, c model.AssistantTagContext) ([]model.AssistantTagResult, error) {
	f.info, f.q, f.context = info, q, c
	return f.results, f.err
}

func (f *ashTags) Render(_ context.Context, info *model.AuthInfo, refs []model.AssistantTagRef, c model.AssistantTagContext) (string, []model.AssistantStoredTag, error) {
	f.info, f.refs, f.context = info, refs, c
	f.renders++
	if f.err != nil {
		return "", nil, f.err
	}
	return "[Weaver tagged context: entities the user tagged in this message]\nWork item PROJ-7: Fix it\n[End tagged context]",
		[]model.AssistantStoredTag{{Kind: model.AssistantTagWorkItem, Label: "@PROJ-7", Path: "/acme/projects/PROJ/items/7", Ref: ashTagRef}}, nil
}

var ashTagRef = model.AssistantTagRef{Kind: model.AssistantTagWorkItem, Namespace: "acme", ProjectKey: "PROJ", Number: 7}

const (
	ashTagJSON = `{"kind":"work_item","namespace":"acme","project_key":"PROJ","number":7}`
	// ashTagged is the tag block as loom gets it, behind the person's words.
	ashTagged = "[Weaver tagged context: entities the user tagged in this message]\n" +
		`Tags: [{"kind":"work_item","label":"@PROJ-7","path":"/acme/projects/PROJ/items/7","ref":` + ashTagJSON + "}]\n" +
		"Work item PROJ-7: Fix it\n[End tagged context]"
)

// taggedSendEnv is sendEnv with a tag service.
func taggedSendEnv(t *testing.T) (*ashEnv, *model.AuthInfo, *ashTags) {
	t.Helper()
	e, member := sendEnv(t)
	tags := &ashTags{}
	e.h.svc.SetTags(tags)
	return e, member, tags
}

// taggedBody is a send's body with one tag.
func taggedBody(t *testing.T, text, mode string) string {
	t.Helper()
	quoted, err := json.Marshal(text)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf(`{"text":%s,"mode":%q,"tags":[%s]}`, quoted, mode, ashTagJSON)
}

// wantNoSend fails unless a send was refused with status and key, and loom was
// not called.
func (e *ashEnv) wantNoSend(t *testing.T, body string, info *model.AuthInfo, status int, key string) {
	t.Helper()
	w := e.serve(http.MethodPost, ashBase+"/send", body, info)
	if w.Code != status || ashErrorKey(t, w) != key {
		t.Fatalf("send %.80s: %d %s, want %d %s", body, w.Code, w.Body.String(), status, key)
	}
	if len(e.loom.calls) != 0 {
		t.Errorf("loom was called: %v", e.loom.calls)
	}
}

func TestAgentSessionHandler_Send_TagsReachLoom(t *testing.T) {
	e, member, tags := taggedSendEnv(t)
	data := e.send(t, taggedBody(t, "  look at @PROJ-7 ", "next_step"), member)
	want := "  look at @PROJ-7 \n\n" + ashTagged
	if !slices.Equal(e.loom.sentText, []string{want}) || !slices.Equal(e.loom.sentMode, []string{"next_step"}) {
		t.Errorf("loom got text %q mode %q, want %q next_step", e.loom.sentText, e.loom.sentMode, want)
	}
	if data["id"] != "00000000000000ab" || data["command"] != false {
		t.Errorf("data = %v", data)
	}
	// The details are read with the sender's own access, in the URL's place.
	if tags.info != member || tags.context != (model.AssistantTagContext{Namespace: "acme", ProjectKey: "PROJ"}) ||
		!slices.Equal(tags.refs, []model.AssistantTagRef{ashTagRef}) {
		t.Errorf("render got info %+v context %+v refs %+v", tags.info, tags.context, tags.refs)
	}
}

// The role and mode checks come before any tag is read.
func TestAgentSessionHandler_Send_TagsAfterTheChecks(t *testing.T) {
	e, member, tags := taggedSendEnv(t)
	w := e.serve(http.MethodPost, ashBase+"/send", taggedBody(t, "hi", ""), e.user(model.ProjectRoleViewer))
	if w.Code != http.StatusForbidden {
		t.Errorf("viewer: %d %s", w.Code, w.Body.String())
	}
	e.wantNoSend(t, taggedBody(t, "hi", "soon"), member, http.StatusBadRequest, "agent_send_mode_invalid")
	if tags.renders != 0 {
		t.Errorf("tags rendered %d times", tags.renders)
	}
}

func TestAgentSessionHandler_Send_CommandTakesNoExtras(t *testing.T) {
	e, member, tags := taggedSendEnv(t)
	for _, text := range []string{"/compact", "  /model opus  "} {
		e.wantNoSend(t, taggedBody(t, text, "now"), member, http.StatusBadRequest, "agent_command_takes_no_extras")
	}
	if tags.renders != 0 {
		t.Errorf("tags rendered %d times", tags.renders)
	}
	// Nor a file, which would travel as the command's argument too.
	file := e.attach(e.item.ID, "shot.png", "image/png", 1).String()
	e.wantNoSend(t, filesBody(t, "/compact", "", false, file), member, http.StatusBadRequest, "agent_command_takes_no_extras")
	// A path is not a command, so it takes a tag as any words do.
	e.send(t, taggedBody(t, "/etc/hosts", ""), member)
	if want := "/etc/hosts\n\n" + ashTagged; !slices.Equal(e.loom.sentText, []string{want}) {
		t.Errorf("loom got %q, want %q", e.loom.sentText, want)
	}
}

func TestAgentSessionHandler_Send_TagUnavailable(t *testing.T) {
	e, member, tags := taggedSendEnv(t)
	tags.err = model.NewKeyedError(model.ErrValidation, "assistant_tag_unavailable",
		"@PROJ-7 can't be found, or you can't see it", map[string]string{"tag": "@PROJ-7"})
	e.wantNoSend(t, taggedBody(t, "hi", "now"), member, http.StatusBadRequest, "assistant_tag_unavailable")

	// Without a tag service no tag can be read.
	e.h.svc.SetTags(nil)
	e.wantNoSend(t, taggedBody(t, "hi", ""), member, http.StatusBadRequest, "assistant_tag_unavailable")
}

func TestAgentSessionHandler_Send_TooLongWithTags(t *testing.T) {
	e, member, _ := taggedSendEnv(t)
	fits := strings.Repeat("a", 65536-len("\n\n"+ashTagged))
	e.send(t, taggedBody(t, fits, ""), member)
	if want := fits + "\n\n" + ashTagged; len(want) != 65536 || !slices.Equal(e.loom.sentText, []string{want}) {
		t.Fatalf("loom got %d sends, the composed text has %d bytes", len(e.loom.sentText), len(want))
	}

	e.loom.calls, e.loom.sentText = nil, nil
	e.wantNoSend(t, taggedBody(t, fits+"a", ""), member, http.StatusBadRequest, "agent_message_too_long")

	// Plain text keeps loom's own answer, however long.
	plain := strings.Repeat("a", 65537)
	e.send(t, `{"text":"`+plain+`"}`, member)
	if !slices.Equal(e.loom.sentText, []string{plain}) {
		t.Errorf("loom got %d sends of plain text", len(e.loom.sentText))
	}
}

func TestAgentSessionHandler_Send_PlainBodyUnchanged(t *testing.T) {
	e, member, tags := taggedSendEnv(t)
	e.send(t, `{"text":"  hi there \n\n"}`, member)
	e.send(t, `{"text":" hi ","tags":[],"attachments":[]}`, member)
	if want := []string{"  hi there \n\n", " hi "}; !slices.Equal(e.loom.sentText, want) {
		t.Errorf("loom got %q, want %q", e.loom.sentText, want)
	}
	if tags.renders != 0 {
		t.Errorf("tags rendered %d times", tags.renders)
	}
}

// The tags' details are not a message of their own: with no words the text goes
// as it came, and loom refuses it as it does today.
func TestAgentSessionHandler_Send_TagsWithNoWords(t *testing.T) {
	e, member, _ := taggedSendEnv(t)
	e.loom.sendErr = &loom.RejectedError{Status: 400, Message: "the message is empty"}
	w := e.serve(http.MethodPost, ashBase+"/send", taggedBody(t, " \n ", ""), member)
	if w.Code != http.StatusBadRequest || ashErrorKey(t, w) != "loom_rejected" {
		t.Fatalf("send: %d %s", w.Code, w.Body.String())
	}
	if !slices.Equal(e.loom.sentText, []string{" \n "}) {
		t.Errorf("loom got %q", e.loom.sentText)
	}
}

// ashAttachments holds the attachments by id. As the repository's GetByID, it
// finds no deleted one: a test deletes by leaving it out.
type ashAttachments struct {
	rows  map[uuid.UUID]*model.Attachment
	err   error
	reads int
}

func (f *ashAttachments) GetByID(_ context.Context, id uuid.UUID) (*model.Attachment, error) {
	f.reads++
	if f.err != nil {
		return nil, f.err
	}
	if a, ok := f.rows[id]; ok {
		return a, nil
	}
	return nil, model.ErrNotFound
}

// attach puts an attachment on the item itemID and returns its id.
func (e *ashEnv) attach(itemID uuid.UUID, name, contentType string, size int64) uuid.UUID {
	id := uuid.New()
	e.files.rows[id] = &model.Attachment{ID: id, WorkItemID: itemID, Filename: name, ContentType: contentType, SizeBytes: size}
	return id
}

// ashFileBlock is the file block as loom gets it, with these lines.
func ashFileBlock(lines ...string) string {
	return "[Weaver attachments: files on PROJ-23 sent with this message. Fetch one with the weaver MCP tool download_attachment (item, attachment_id, file_path).]\n" +
		strings.Join(lines, "\n") + "\n[End attachments]"
}

// filesBody is a send's body naming attachments, with one tag when tagged.
func filesBody(t *testing.T, text, mode string, tagged bool, ids ...string) string {
	t.Helper()
	body := map[string]any{"text": text, "mode": mode, "attachments": ids}
	if tagged {
		body["tags"] = []json.RawMessage{json.RawMessage(ashTagJSON)}
	}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// filesSendEnv is taggedSendEnv with two files on the item, and their lines.
func filesSendEnv(t *testing.T) (e *ashEnv, member *model.AuthInfo, tags *ashTags, ids, lines []string) {
	t.Helper()
	e, member, tags = taggedSendEnv(t)
	shot := e.attach(e.item.ID, "shot.png", "image/png", 1234)
	notes := e.attach(e.item.ID, "notes.txt", "text/plain", 5)
	return e, member, tags, []string{shot.String(), notes.String()}, []string{
		"- shot.png (image/png, 1234 bytes) attachment_id " + shot.String(),
		"- notes.txt (text/plain, 5 bytes) attachment_id " + notes.String(),
	}
}

func TestAgentSessionHandler_Send_AttachmentsReachLoom(t *testing.T) {
	e, member, tags, ids, lines := filesSendEnv(t)
	both := ashFileBlock(lines...)
	for _, c := range []struct {
		name, text, mode string
		tagged           bool
		ids              []string
		want             string
	}{
		{"two files and words", " look ", "next_step", false, ids, " look \n\n" + both},
		{"in the body's order", "look", "", false, []string{ids[1], ids[0]}, "look\n\n" + ashFileBlock(lines[1], lines[0])},
		{"each once, however its id is written", "look", "", false, []string{ids[1], ids[0], strings.ToUpper(ids[1])}, "look\n\n" + ashFileBlock(lines[1], lines[0])},
		{"files only", "", "", false, ids, both},
		{"blank words", " \n ", "", false, ids[:1], ashFileBlock(lines[0])},
		{"files and tags", "look at @PROJ-7", "", true, ids, "look at @PROJ-7\n\n" + both + "\n\n" + ashTagged},
		{"files and tags, no words", "", "", true, ids, both + "\n\n" + ashTagged},
	} {
		t.Run(c.name, func(t *testing.T) {
			e.loom.sentText, e.loom.sentMode, tags.renders = nil, nil, 0
			e.send(t, filesBody(t, c.text, c.mode, c.tagged, c.ids...), member)
			if !slices.Equal(e.loom.sentText, []string{c.want}) || !slices.Equal(e.loom.sentMode, []string{c.mode}) {
				t.Errorf("loom got text %q mode %q, want %q %q", e.loom.sentText, e.loom.sentMode, c.want, c.mode)
			}
			if want := map[bool]int{true: 1}[c.tagged]; tags.renders != want {
				t.Errorf("tags rendered %d times, want %d", tags.renders, want)
			}
		})
	}
}

// refuseFiles fails unless a send of ids, with words and a tag, is refused as a
// file that can't be sent: before any tag is read, and without a word of which
// case it was.
func (e *ashEnv) refuseFiles(t *testing.T, tags *ashTags, member *model.AuthInfo, ids ...string) {
	t.Helper()
	body := filesBody(t, "look at @PROJ-7", "now", true, ids...)
	e.wantNoSend(t, body, member, http.StatusBadRequest, "agent_attachment_unavailable")
	w := e.serve(http.MethodPost, ashBase+"/send", body, member)
	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"error": map[string]any{
		"code": "VALIDATION_ERROR", "error_key": "agent_attachment_unavailable",
		"message": "a file of this message can't be sent: it is no longer on the item, or there are more than 10 files: validation error",
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("body = %s", w.Body.String())
	}
	if tags.renders != 0 {
		t.Errorf("tags rendered %d times", tags.renders)
	}
}

func TestAgentSessionHandler_Send_AttachmentOfAnotherItem(t *testing.T) {
	e, member, tags, ids, _ := filesSendEnv(t)
	other := e.attach(uuid.New(), "secret.txt", "text/plain", 1).String()
	e.refuseFiles(t, tags, member, other)
	e.refuseFiles(t, tags, member, ids[0], other)
}

func TestAgentSessionHandler_Send_AttachmentGone(t *testing.T) {
	e, member, tags, ids, _ := filesSendEnv(t)
	e.refuseFiles(t, tags, member, ids[0], uuid.NewString())
	for _, malformed := range []string{"", "nope", ids[0] + "0"} {
		e.refuseFiles(t, tags, member, ids[0], malformed)
	}

	// Without a repository no attachment can be read.
	e.deps.Attachments = nil
	e.h = NewAgentSessionHandler(service.NewAgentSessionService(e.deps))
	e.h.svc.SetTags(tags)
	e.refuseFiles(t, tags, member, ids[0])
}

func TestAgentSessionHandler_Send_ElevenAttachments(t *testing.T) {
	e, member, tags := taggedSendEnv(t)
	ids := make([]string, 11)
	for i := range ids {
		ids[i] = e.attach(e.item.ID, fmt.Sprintf("f%d", i), "text/plain", 1).String()
	}
	e.refuseFiles(t, tags, member, ids...)

	// Ten are sent, with repeats over.
	e.send(t, filesBody(t, "", "", false, append(ids[:10:10], ids[0], ids[9])...), member)
	if len(e.loom.sentText) != 1 || strings.Count(e.loom.sentText[0], " attachment_id ") != 10 {
		t.Errorf("loom got %q", e.loom.sentText)
	}
}

// A file that can't be read says nothing about the file.
func TestAgentSessionHandler_Send_AttachmentReadFails(t *testing.T) {
	e, member, _, ids, _ := filesSendEnv(t)
	e.files.err = errors.New("the database is away")
	w := e.serve(http.MethodPost, ashBase+"/send", filesBody(t, "look", "", false, ids...), member)
	if w.Code != http.StatusInternalServerError || ashErrorKey(t, w) != "" {
		t.Errorf("send: %d %s", w.Code, w.Body.String())
	}
	if len(e.loom.calls) != 0 {
		t.Errorf("loom was called: %v", e.loom.calls)
	}
}

// The role, mode, command and closing checks come before any attachment is read.
func TestAgentSessionHandler_Send_AttachmentsAfterTheChecks(t *testing.T) {
	e, member, tags, ids, _ := filesSendEnv(t)
	w := e.serve(http.MethodPost, ashBase+"/send", filesBody(t, "hi", "", false, ids...), e.user(model.ProjectRoleViewer))
	if w.Code != http.StatusForbidden {
		t.Errorf("viewer: %d %s", w.Code, w.Body.String())
	}
	e.wantNoSend(t, filesBody(t, "hi", "soon", false, ids...), member, http.StatusBadRequest, "agent_send_mode_invalid")
	e.wantNoSend(t, filesBody(t, "/compact", "", false, "nope"), member, http.StatusBadRequest, "agent_command_takes_no_extras")
	// So does the closing session's, for a tag as for a file.
	if w := e.serve(http.MethodPost, ashBase+"/close", "", member); w.Code != http.StatusAccepted {
		t.Fatalf("close: %d %s", w.Code, w.Body.String())
	}
	e.loom.calls = nil
	e.wantNoSend(t, filesBody(t, "hi", "", true, ids...), member, http.StatusConflict, "agent_session_closing")
	if e.files.reads != 0 {
		t.Errorf("attachments read %d times", e.files.reads)
	}
	if tags.renders != 0 {
		t.Errorf("tags rendered %d times", tags.renders)
	}
}

// A message with tags and files sent "now" is sent and then cut as a plain one
// is, and one loom refuses cuts no turn.
func TestAgentSessionHandler_Send_NowWithTagsAndFiles(t *testing.T) {
	e, member, tags, ids, lines := filesSendEnv(t)
	activity := &ashActivity{}
	e.deps.Log = activity
	e.h = NewAgentSessionHandler(service.NewAgentSessionService(e.deps))
	e.h.svc.SetTags(tags)
	e.loom.sessionRaw, e.loom.interrupted = undeliveredRaw(e.loom.sendID, true), true
	body := filesBody(t, "look at @PROJ-7", "now", true, ids...)
	want := "look at @PROJ-7\n\n" + ashFileBlock(lines...) + "\n\n" + ashTagged

	data := e.send(t, body, member)
	if !slices.Equal(e.loom.calls, []string{"SendMessage", "Session", "Interrupt"}) {
		t.Errorf("loom calls = %v", e.loom.calls)
	}
	if !slices.Equal(e.loom.sentText, []string{want}) || !slices.Equal(e.loom.sentMode, []string{"when_finished"}) {
		t.Errorf("loom got text %q mode %q, want %q when_finished", e.loom.sentText, e.loom.sentMode, want)
	}
	if data["interrupted"] != true {
		t.Errorf("data = %v", data)
	}

	e.loom.calls, activity.entries = nil, nil
	e.loom.sendErr = &loom.RejectedError{Status: 400, Message: "the message is refused"}
	w := e.serve(http.MethodPost, ashBase+"/send", body, member)
	if w.Code != http.StatusBadRequest || ashErrorKey(t, w) != "loom_rejected" {
		t.Fatalf("send: %d %s", w.Code, w.Body.String())
	}
	if !slices.Equal(e.loom.calls, []string{"SendMessage"}) {
		t.Errorf("loom calls = %v", e.loom.calls)
	}
	counts := map[string]any{"tags": 1, "attachments": 2, "mode": "now"}
	if len(activity.entries) != 1 || activity.entries[0].Outcome != model.ServerLogOutcomeError ||
		!reflect.DeepEqual(activity.entries[0].Metadata, counts) {
		t.Errorf("activity = %+v, want one failed entry with %v", activity.entries, counts)
	}
}

func TestAgentSessionHandler_Send_TooLongWithFiles(t *testing.T) {
	e, member, _, ids, lines := filesSendEnv(t)
	rest := "\n\n" + ashFileBlock(lines[0])
	fits := strings.Repeat("a", 65536-len(rest))
	e.send(t, filesBody(t, fits, "", false, ids[0]), member)
	if want := fits + rest; !slices.Equal(e.loom.sentText, []string{want}) {
		t.Fatalf("loom got %d sends, the composed text has %d bytes", len(e.loom.sentText), len(want))
	}
	e.loom.calls, e.loom.sentText = nil, nil
	e.wantNoSend(t, filesBody(t, fits+"a", "", false, ids[0]), member, http.StatusBadRequest, "agent_message_too_long")
}

// ashActivity keeps the activity log's entries.
type ashActivity struct{ entries []model.ServerLogEntry }

func (a *ashActivity) Record(_ context.Context, e model.ServerLogEntry) {
	a.entries = append(a.entries, e)
}

// The activity log and the server log hold how many tags and files a message
// went with, never its words or a file's name.
func TestAgentSessionHandler_Send_RecordsCountsOnly(t *testing.T) {
	e, member, tags, ids, _ := filesSendEnv(t)
	activity := &ashActivity{}
	e.deps.Log = activity
	e.h = NewAgentSessionHandler(service.NewAgentSessionService(e.deps))
	e.h.svc.SetTags(tags)

	var logged bytes.Buffer
	send := func(body string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, ashBase+"/send", strings.NewReader(body))
		req = req.WithContext(zerolog.New(&logged).WithContext(req.Context()))
		w := httptest.NewRecorder()
		e.router(member).ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("send %s: %d %s", body, w.Code, w.Body.String())
		}
	}

	for _, c := range []struct {
		body string
		want map[string]any
	}{
		{filesBody(t, "private words", "next_step", true, ids...), map[string]any{"tags": 1, "attachments": 2, "mode": "next_step"}},
		{filesBody(t, "private words", "", false, ids[0], ids[0]), map[string]any{"attachments": 1}},
		{taggedBody(t, "private words", ""), map[string]any{"tags": 1}},
	} {
		activity.entries, logged = nil, bytes.Buffer{}
		send(c.body)
		if len(activity.entries) != 1 || !reflect.DeepEqual(activity.entries[0].Metadata, c.want) {
			t.Errorf("activity = %+v, want one entry with %v", activity.entries, c.want)
		}
		var line map[string]any
		if err := json.Unmarshal(logged.Bytes(), &line); err != nil {
			t.Fatalf("log = %q: %v", logged.String(), err)
		}
		want := map[string]any{"level": "info", "message": "sending an agent message with tags or attachments"}
		for k, v := range c.want {
			if n, ok := v.(int); ok {
				want[k] = float64(n)
			}
		}
		row, _ := line["loom_session_row"].(string)
		if id, err := uuid.Parse(row); err != nil || e.sessions.rows[id] == nil {
			t.Errorf("log names no session row: %v", line)
		}
		delete(line, "loom_session_row")
		if !reflect.DeepEqual(line, want) {
			t.Errorf("log line = %v, want %v", line, want)
		}
	}
}

func TestAgentSessionHandler_Tags(t *testing.T) {
	// The env has no assistant and no live session: the search needs neither.
	e := newASHEnv(t, true)
	tags := &ashTags{results: []model.AssistantTagResult{{Kind: model.AssistantTagWorkItem, Label: "@PROJ-7", Title: "Fix it", Ref: ashTagRef}}}
	e.h.svc.SetTags(tags)
	member := e.user(model.ProjectRoleMember)

	w := e.serve(http.MethodGet, ashBase+"/tags?q=fix+it", "", member)
	var got []model.AssistantTagResult
	srData(t, w, &got)
	if w.Code != http.StatusOK || !reflect.DeepEqual(got, tags.results) {
		t.Fatalf("search: %d %s", w.Code, w.Body.String())
	}
	if tags.info != member || tags.q != "fix it" || tags.context != (model.AssistantTagContext{Namespace: "acme", ProjectKey: "PROJ"}) {
		t.Errorf("search got info %+v q %q context %+v", tags.info, tags.q, tags.context)
	}

	for _, role := range []string{model.ProjectRoleOwner, model.ProjectRoleAdmin} {
		if w := e.serve(http.MethodGet, ashBase+"/tags", "", e.user(role)); w.Code != http.StatusOK {
			t.Errorf("%s: %d %s", role, w.Code, w.Body.String())
		}
	}
	if w := e.serve(http.MethodGet, ashBase+"/tags", "", e.user(model.ProjectRoleViewer)); w.Code != http.StatusForbidden {
		t.Errorf("viewer: %d %s", w.Code, w.Body.String())
	}
	if w := e.serve(http.MethodGet, ashBase+"/tags", "", e.user("")); w.Code != http.StatusNotFound {
		t.Errorf("stranger: %d %s", w.Code, w.Body.String())
	}

	// An empty result is a list, with and without a tag service.
	tags.results = nil
	for _, name := range []string{"no match", "no tag service"} {
		w = e.serve(http.MethodGet, ashBase+"/tags?q=zzz", "", member)
		if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"data":[]}` {
			t.Errorf("%s: %d %s", name, w.Code, w.Body.String())
		}
		e.h.svc.SetTags(nil)
	}

	e.h.svc.SetTags(&ashTags{err: errors.New("the database is away")})
	if w := e.serve(http.MethodGet, ashBase+"/tags", "", member); w.Code != http.StatusInternalServerError {
		t.Errorf("failed search: %d %s", w.Code, w.Body.String())
	}

	other := strings.Replace(ashBase, "/items/23/", "/items/99/", 1)
	if w := e.serve(http.MethodGet, other+"/tags", "", member); w.Code != http.StatusNotFound {
		t.Errorf("unknown item: %d %s", w.Code, w.Body.String())
	}

	off := newASHEnv(t, false)
	w = off.serve(http.MethodGet, ashBase+"/tags", "", off.user(model.ProjectRoleMember))
	if w.Code != http.StatusServiceUnavailable || ashErrorKey(t, w) != "loom_not_configured" {
		t.Errorf("no loom: %d %s", w.Code, w.Body.String())
	}
}
