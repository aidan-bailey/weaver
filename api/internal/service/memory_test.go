package service

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

type memStore struct {
	current  []model.MemoryVersion
	deleted  []model.MemoryVersion
	file     *model.MemoryVersion
	version  *model.MemoryVersion
	versions []model.MemoryVersion
	created  bool
	ever     bool
	everErr  error
	err      error

	calls        int
	deletedCalls int
	lastWrite    model.MemoryWrite
	lastCuration model.MemoryCurationWrite
	curationErr  error
	lastDelete   model.MemoryDelete
	lastBefore   int
	lastLimit    int
	lastPath     string

	searchHits  []model.MemorySearchHit
	searchErr   error
	searchCalls int
	lastSearch  model.MemorySearch
}

func (f *memStore) ListCurrent(_ context.Context, _ uuid.UUID) ([]model.MemoryVersion, error) {
	f.calls++
	return f.current, f.err
}

func (f *memStore) ListDeleted(_ context.Context, _ uuid.UUID) ([]model.MemoryVersion, error) {
	f.calls++
	f.deletedCalls++
	return f.deleted, f.err
}

func (f *memStore) EverWritten(_ context.Context, _ uuid.UUID) (bool, error) {
	f.calls++
	if f.everErr != nil {
		return false, f.everErr
	}
	return f.ever, f.err
}

func (f *memStore) GetCurrent(_ context.Context, _ uuid.UUID, path string) (*model.MemoryVersion, error) {
	f.calls++
	f.lastPath = path
	return f.file, f.err
}

func (f *memStore) Put(_ context.Context, w model.MemoryWrite) (*model.MemoryVersion, bool, error) {
	f.calls++
	f.lastWrite = w
	return f.file, f.created, f.err
}

func (f *memStore) PutCuration(_ context.Context, w model.MemoryCurationWrite) ([]model.MemoryVersion, error) {
	f.calls++
	f.lastCuration = w
	if f.curationErr != nil {
		return nil, f.curationErr
	}
	out := make([]model.MemoryVersion, 0, len(w.Files))
	for _, cf := range w.Files {
		content, hash, user := cf.Content, cf.ContentHash, w.UserID
		out = append(out, model.MemoryVersion{
			ID: uuid.New(), FileID: uuid.New(), Path: cf.Path, Version: 4, Content: &content, ContentHash: &hash,
			Author: model.MemoryAuthorCuration, UserID: &user,
		})
	}
	return out, nil
}

func (f *memStore) Delete(_ context.Context, d model.MemoryDelete) (*model.MemoryVersion, error) {
	f.calls++
	f.lastDelete = d
	return f.file, f.err
}

func (f *memStore) ListVersions(_ context.Context, _ uuid.UUID, path string, before, limit int) ([]model.MemoryVersion, error) {
	f.calls++
	f.lastPath, f.lastBefore, f.lastLimit = path, before, limit
	if limit < len(f.versions) {
		return f.versions[:limit], f.err
	}
	return f.versions, f.err
}

func (f *memStore) GetVersion(_ context.Context, _, _ uuid.UUID) (*model.MemoryVersion, error) {
	f.calls++
	if f.version == nil {
		return nil, model.ErrNotFound
	}
	return f.version, nil
}

func (f *memStore) Search(_ context.Context, q model.MemorySearch) ([]model.MemorySearchHit, error) {
	f.searchCalls++
	f.lastSearch = q
	return f.searchHits, f.searchErr
}

type memScope struct {
	scope *model.ProjectScope
	err   error
	calls int
}

func (f *memScope) ResolveScope(_ context.Context, _ *model.AuthInfo, _ model.ScopeQuery) (*model.ProjectScope, error) {
	f.calls++
	return f.scope, f.err
}

type memNSIDs struct {
	ids   []uuid.UUID
	err   error
	calls int
}

func (f *memNSIDs) ListNamespaceIDsByUser(_ context.Context, _ uuid.UUID) ([]uuid.UUID, error) {
	f.calls++
	return f.ids, f.err
}

type memAccess struct {
	read, write bool
	writeErr    error
	writeCalls  int
}

func (f *memAccess) UserHasProjectAccess(_ context.Context, _, _ uuid.UUID) (bool, error) {
	return f.read, nil
}

func (f *memAccess) UserHasProjectWriteAccess(_ context.Context, _, _ uuid.UUID) (bool, error) {
	f.writeCalls++
	return f.write, f.writeErr
}

type memUsers struct {
	user  *model.User
	err   error
	calls int
}

func (f *memUsers) GetByEmail(_ context.Context, _ string) (*model.User, error) {
	f.calls++
	return f.user, f.err
}

type memEnv struct {
	svc     *MemoryService
	store   *memStore
	repos   *rcRepos
	members *rcMembers
	access  *memAccess
	users   *memUsers
	scope   *memScope
	nsIDs   *memNSIDs
	repoID  uuid.UUID
	info    *model.AuthInfo
}

// newMemEnv is a service where a plain user is a namespace member of the
// repository, and the Loom Agent user is someone else.
func newMemEnv(agentEmail string) *memEnv {
	repo := &model.SourceRepo{ID: uuid.New(), NamespaceID: uuid.New()}
	e := &memEnv{
		store:   &memStore{created: true, file: &model.MemoryVersion{ID: uuid.New(), Path: "a.md", Version: 1}},
		repos:   &rcRepos{repo: repo},
		members: &rcMembers{member: &model.NamespaceMember{}},
		access:  &memAccess{},
		users:   &memUsers{user: &model.User{ID: uuid.New()}},
		scope:   &memScope{scope: &model.ProjectScope{}},
		nsIDs:   &memNSIDs{},
		repoID:  repo.ID,
		info:    &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser},
	}
	e.svc = NewMemoryService(MemoryDeps{
		Store: e.store, Repos: e.repos, NamespaceMembers: e.members, ProjectAccess: e.access,
		Users: e.users, AgentUserEmail: agentEmail, Scope: e.scope, NamespaceIDs: e.nsIDs,
	})
	return e
}

// asProjectMember makes the caller reach the repository only through a project.
func (e *memEnv) asProjectMember(canWrite bool) {
	e.members.member, e.members.err = nil, model.ErrNotFound
	e.access.read, e.access.write = true, canWrite
}

func (e *memEnv) put(path, content string) (*model.MemoryVersion, bool, error) {
	return e.svc.Put(context.Background(), e.info, e.repoID, path, content, model.MemoryWriteMeta{})
}

func TestMemoryList_BuildsIndex(t *testing.T) {
	e := newMemEnv("")
	e.store.current = []model.MemoryVersion{memFile("b.md", "---\nname: Bee\n---\n"), memFile("a.md", "")}
	set, err := e.svc.List(context.Background(), e.info, e.repoID, false)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := buildMemoryIndex(e.store.current)
	if len(set.Files) != 2 || set.Index != want || set.IndexTruncated {
		t.Errorf("set = %+v, want two files and index %q", set, want)
	}
}

func TestMemoryList_ReportsEverWritten(t *testing.T) {
	for _, ever := range []bool{false, true} {
		e := newMemEnv("")
		e.store.ever = ever
		set, err := e.svc.List(context.Background(), e.info, e.repoID, false)
		if err != nil {
			t.Fatal(err)
		}
		if set.EverWritten != ever {
			t.Errorf("EverWritten = %v, want the store's %v", set.EverWritten, ever)
		}
	}
}

func TestMemoryList_EverWrittenErrorFails(t *testing.T) {
	boom := errors.New("boom")
	e := newMemEnv("")
	e.store.everErr = boom
	if _, err := e.svc.List(context.Background(), e.info, e.repoID, false); !errors.Is(err, boom) {
		t.Errorf("err = %v, want boom wrapped", err)
	}
}

func TestMemoryList_CanWriteForMember(t *testing.T) {
	e := newMemEnv("")
	e.asProjectMember(true)
	set, err := e.svc.List(context.Background(), e.info, e.repoID, false)
	if err != nil || !set.CanWrite {
		t.Errorf("CanWrite = %v, err = %v, want true", set != nil && set.CanWrite, err)
	}
}

func TestMemoryList_CanWriteFalseForViewer(t *testing.T) {
	e := newMemEnv("")
	e.asProjectMember(false)
	set, err := e.svc.List(context.Background(), e.info, e.repoID, false)
	if err != nil {
		t.Fatalf("viewer list: %v", err)
	}
	if set.CanWrite {
		t.Errorf("CanWrite = true for a project viewer")
	}
}

func TestMemoryList_CanWriteTrueForNamespaceMemberAndAdmin(t *testing.T) {
	e := newMemEnv("")
	set, err := e.svc.List(context.Background(), e.info, e.repoID, false)
	if err != nil || !set.CanWrite {
		t.Errorf("namespace member: CanWrite = %v, err = %v", set != nil && set.CanWrite, err)
	}
	if e.access.writeCalls != 0 {
		t.Errorf("project write access queried for a namespace member")
	}
	e.members.member, e.members.err = nil, model.ErrNotFound
	e.info = &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleAdmin}
	set, err = e.svc.List(context.Background(), e.info, e.repoID, false)
	if err != nil || !set.CanWrite {
		t.Errorf("admin: CanWrite = %v, err = %v", set != nil && set.CanWrite, err)
	}
}

func TestMemoryList_WriteCheckErrorFails(t *testing.T) {
	e := newMemEnv("")
	e.asProjectMember(true)
	e.access.writeErr = errors.New("db down")
	if _, err := e.svc.List(context.Background(), e.info, e.repoID, false); err == nil {
		t.Errorf("List succeeded although the write check failed")
	}
}

func TestMemoryList_DeletedOnlyWhenAsked(t *testing.T) {
	e := newMemEnv("")
	e.store.current = []model.MemoryVersion{memFile("a.md", "")}
	e.store.deleted = []model.MemoryVersion{{ID: uuid.New(), Path: "gone.md", Version: 2, Deleted: true}}
	ctx := context.Background()

	off, err := e.svc.List(ctx, e.info, e.repoID, false)
	if err != nil {
		t.Fatal(err)
	}
	if off.Deleted != nil || e.store.deletedCalls != 0 {
		t.Errorf("Deleted = %v, ListDeleted calls = %d, want nil and none", off.Deleted, e.store.deletedCalls)
	}
	on, err := e.svc.List(ctx, e.info, e.repoID, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(on.Deleted) != 1 || on.Deleted[0].Path != "gone.md" || e.store.deletedCalls != 1 {
		t.Errorf("Deleted = %v, calls = %d, want the fake's tombstone", on.Deleted, e.store.deletedCalls)
	}
	if len(off.Files) != 1 || len(on.Files) != 1 || off.Index != on.Index {
		t.Errorf("Files changed with includeDeleted: %v vs %v", off.Files, on.Files)
	}
}

func TestMemory_ReadAccessDenied(t *testing.T) {
	cases := map[string]func(e *memEnv){
		"outsider": func(e *memEnv) { e.members.member, e.members.err = nil, model.ErrNotFound },
		"system key": func(e *memEnv) {
			e.info = &model.AuthInfo{UserID: uuid.New(), KeyType: model.KeyTypeSystem}
		},
		"deleted repo": func(e *memEnv) { e.repos.repo, e.repos.err = nil, model.ErrNotFound },
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			e := newMemEnv("")
			setup(e)
			ctx := context.Background()
			_, err1 := e.svc.List(ctx, e.info, e.repoID, false)
			_, err2 := e.svc.Get(ctx, e.info, e.repoID, "a.md")
			_, _, err3 := e.put("a.md", "x")
			err4 := e.svc.Delete(ctx, e.info, e.repoID, "a.md", model.MemoryWriteMeta{})
			_, err5 := e.svc.Versions(ctx, e.info, e.repoID, "a.md", nil, 0)
			_, err6 := e.svc.Version(ctx, e.info, e.repoID, uuid.New())
			for i, err := range []error{err1, err2, err3, err4, err5, err6} {
				if err != model.ErrNotFound {
					t.Errorf("call %d: err = %v, want bare model.ErrNotFound", i+1, err)
				}
			}
			if e.store.calls != 0 {
				t.Errorf("store called %d times", e.store.calls)
			}
		})
	}
}

func TestMemoryPut_ViewerForbidden(t *testing.T) {
	e := newMemEnv("")
	e.asProjectMember(false)
	_, _, err := e.put("a.md", "x")
	if !errors.Is(err, model.ErrForbidden) || errKey(err) != "memory_write_forbidden" {
		t.Errorf("put err = %v, want memory_write_forbidden", err)
	}
	err = e.svc.Delete(context.Background(), e.info, e.repoID, "a.md", model.MemoryWriteMeta{})
	if errKey(err) != "memory_write_forbidden" {
		t.Errorf("delete err = %v, want memory_write_forbidden", err)
	}
	if e.store.calls != 0 {
		t.Errorf("store called %d times", e.store.calls)
	}
	// A viewer still reads.
	if _, err := e.svc.List(context.Background(), e.info, e.repoID, false); err != nil {
		t.Errorf("viewer list: %v", err)
	}
}

func TestMemoryPut_ProjectMemberAllowed(t *testing.T) {
	e := newMemEnv("")
	e.asProjectMember(true)
	if _, created, err := e.put("a.md", "x"); err != nil || !created {
		t.Errorf("put = %v, %v", created, err)
	}
}

func TestMemoryPut_NamespaceMemberAllowed(t *testing.T) {
	e := newMemEnv("")
	if _, _, err := e.put("a.md", "x"); err != nil {
		t.Fatal(err)
	}
	if e.access.writeCalls != 0 {
		t.Errorf("project write access queried for a namespace member")
	}
}

func TestMemoryPut_AdminAllowed(t *testing.T) {
	e := newMemEnv("")
	e.members.member, e.members.err = nil, model.ErrNotFound
	e.info.GlobalRole = model.RoleAdmin
	if _, _, err := e.put("a.md", "x"); err != nil {
		t.Fatal(err)
	}
}

func TestMemoryPut_AuthorClaudeForAgentUser(t *testing.T) {
	e := newMemEnv("loom-agent@x")
	e.users.user = &model.User{ID: e.info.UserID}
	if _, _, err := e.put("a.md", "x"); err != nil {
		t.Fatal(err)
	}
	w := e.store.lastWrite
	if w.Author != model.MemoryAuthorClaude || w.UserID == nil || *w.UserID != e.info.UserID {
		t.Errorf("write = %+v, want claude by the agent user", w)
	}
}

// An agent user, told by its kind, writes as Claude whether or not Loom is
// configured, with no lookup of the Loom Agent user.
func TestMemoryAuthor_AgentUserIsClaude(t *testing.T) {
	for _, loomEmail := range []string{"", "loom-agent@x"} {
		e := newMemEnv(loomEmail)
		e.info.Kind = model.UserKindAgent
		if _, _, err := e.put("a.md", "x"); err != nil {
			t.Fatal(err)
		}
		if got := e.store.lastWrite.Author; got != model.MemoryAuthorClaude {
			t.Errorf("loom %q: write author = %q, want claude", loomEmail, got)
		}
		if err := e.svc.Delete(context.Background(), e.info, e.repoID, "a.md", model.MemoryWriteMeta{}); err != nil {
			t.Fatal(err)
		}
		if got := e.store.lastDelete.Author; got != model.MemoryAuthorClaude {
			t.Errorf("loom %q: delete author = %q, want claude", loomEmail, got)
		}
		if e.users.calls != 0 {
			t.Errorf("loom %q: looked the agent user up %d times", loomEmail, e.users.calls)
		}
	}
}

func TestMemoryPut_AuthorHumanForOthers(t *testing.T) {
	e := newMemEnv("loom-agent@x")
	if _, _, err := e.put("a.md", "x"); err != nil {
		t.Fatal(err)
	}
	if e.store.lastWrite.Author != model.MemoryAuthorHuman {
		t.Errorf("author = %q, want human", e.store.lastWrite.Author)
	}
}

func TestMemoryPut_AuthorHumanWhenLoomUnconfigured(t *testing.T) {
	e := newMemEnv("")
	if _, _, err := e.put("a.md", "x"); err != nil {
		t.Fatal(err)
	}
	if e.store.lastWrite.Author != model.MemoryAuthorHuman || e.users.calls != 0 {
		t.Errorf("author = %q, lookups = %d; want human, 0", e.store.lastWrite.Author, e.users.calls)
	}
}

func TestMemoryPut_AuthorHumanWhenAgentUserMissing(t *testing.T) {
	e := newMemEnv("loom-agent@x")
	e.users.user, e.users.err = nil, model.ErrNotFound
	if _, _, err := e.put("a.md", "x"); err != nil {
		t.Fatal(err)
	}
	if e.store.lastWrite.Author != model.MemoryAuthorHuman {
		t.Errorf("author = %q, want human", e.store.lastWrite.Author)
	}
}

func TestMemoryPut_AgentLookupErrorReturned(t *testing.T) {
	boom := errors.New("boom")
	e := newMemEnv("loom-agent@x")
	e.users.user, e.users.err = nil, boom
	if _, _, err := e.put("a.md", "x"); !errors.Is(err, boom) || err == boom {
		t.Errorf("err = %v, want wrapped boom", err)
	}
	if e.store.calls != 0 {
		t.Errorf("store written despite the lookup error")
	}
}

func TestMemoryPut_PassesHashAndCap(t *testing.T) {
	e := newMemEnv("")
	_, _, err := e.svc.Put(context.Background(), e.info, e.repoID, "a.md", "test",
		model.MemoryWriteMeta{LoomWorkspace: strp(" weaver ")})
	if err != nil {
		t.Fatal(err)
	}
	w := e.store.lastWrite
	if w.ContentHash != memoryContentHash("test") || w.MaxLiveFiles != MemoryMaxLiveFiles ||
		w.RepoID != e.repoID || w.Path != "a.md" || w.Content != "test" {
		t.Errorf("write = %+v", w)
	}
	if w.Meta.LoomWorkspace == nil || *w.Meta.LoomWorkspace != "weaver" {
		t.Errorf("meta not trimmed: %v", w.Meta.LoomWorkspace)
	}
}

func TestMemoryPut_CheckOrder(t *testing.T) {
	e := newMemEnv("")
	e.members.member, e.members.err = nil, model.ErrNotFound
	if _, _, err := e.put("../bad", "\xff"); err != model.ErrNotFound {
		t.Errorf("outsider with bad input: err = %v, want bare not found", err)
	}
	e = newMemEnv("")
	if _, _, err := e.put("../bad", "\xff"); errKey(err) != "memory_path_invalid" {
		t.Errorf("member with bad path and content: key = %q, want memory_path_invalid", errKey(err))
	}
	e = newMemEnv("")
	e.asProjectMember(false)
	if _, _, err := e.put("../bad", "x"); errKey(err) != "memory_write_forbidden" {
		t.Errorf("viewer with bad path: key = %q, want memory_write_forbidden", errKey(err))
	}
	e = newMemEnv("")
	if _, _, err := e.put("a.md", "\xff"); errKey(err) != "memory_content_invalid" {
		t.Errorf("bad content: key = %q", errKey(err))
	}
	e = newMemEnv("")
	_, _, err := e.svc.Put(context.Background(), e.info, e.repoID, "a.md", "x",
		model.MemoryWriteMeta{Agent: strp(string(make([]byte, 201)))})
	if errKey(err) != "memory_metadata_too_long" {
		t.Errorf("long meta: key = %q", errKey(err))
	}
}

// A repository worked on daily by agent sessions had 562 topic files within a
// year. A cap below that refuses every new memory while edits still succeed,
// and Loom's one-time import drops the files past it.
func TestMemoryPut_CapHoldsALargeRepository(t *testing.T) {
	const largestSeen = 562
	e := newMemEnv("")
	if _, _, err := e.put("a.md", "x"); err != nil {
		t.Fatal(err)
	}
	if got := e.store.lastWrite.MaxLiveFiles; got < 2*largestSeen {
		t.Errorf("MaxLiveFiles = %d, want at least twice the %d files of the largest repository seen", got, largestSeen)
	}
}

func TestMemoryPut_StoreErrorsPassThrough(t *testing.T) {
	e := newMemEnv("")
	e.store.err = model.NewKeyedError(model.ErrConflict, "memory_file_limit_reached", "full", nil)
	if _, _, err := e.put("a.md", "x"); errKey(err) != "memory_file_limit_reached" {
		t.Errorf("key = %q, want memory_file_limit_reached", errKey(err))
	}
}

func TestMemoryGet_IndexPathRefused(t *testing.T) {
	e := newMemEnv("")
	if _, err := e.svc.Get(context.Background(), e.info, e.repoID, "MEMORY.md"); errKey(err) != "memory_index_not_storable" {
		t.Errorf("key = %q", errKey(err))
	}
}

func TestMemoryGet_Found(t *testing.T) {
	e := newMemEnv("")
	v, err := e.svc.Get(context.Background(), e.info, e.repoID, "a.md")
	if err != nil || v != e.store.file || e.store.lastPath != "a.md" {
		t.Errorf("get = %v, %v", v, err)
	}
}

func TestMemoryGet_NotFoundKeyed(t *testing.T) {
	e := newMemEnv("")
	e.store.err = model.ErrNotFound
	if _, err := e.svc.Get(context.Background(), e.info, e.repoID, "a.md"); errKey(err) != "memory_file_not_found" || !errors.Is(err, model.ErrNotFound) {
		t.Errorf("err = %v", err)
	}
}

func TestMemoryDelete_NotFoundKeyed(t *testing.T) {
	e := newMemEnv("")
	e.store.err = model.ErrNotFound
	if err := e.svc.Delete(context.Background(), e.info, e.repoID, "a.md", model.MemoryWriteMeta{}); errKey(err) != "memory_file_not_found" {
		t.Errorf("err = %v", err)
	}
}

func TestMemoryDelete_RecordsAuthorAndMeta(t *testing.T) {
	e := newMemEnv("loom-agent@x")
	e.users.user = &model.User{ID: e.info.UserID}
	err := e.svc.Delete(context.Background(), e.info, e.repoID, "a.md", model.MemoryWriteMeta{Agent: strp("claude-code")})
	if err != nil {
		t.Fatal(err)
	}
	d := e.store.lastDelete
	if d.Author != model.MemoryAuthorClaude || d.Path != "a.md" || d.Meta.Agent == nil || *d.Meta.Agent != "claude-code" {
		t.Errorf("delete = %+v", d)
	}
}

func versionsN(path string, from, n int) []model.MemoryVersion {
	var out []model.MemoryVersion
	for v := from; v > from-n && v > 0; v-- {
		out = append(out, model.MemoryVersion{ID: uuid.New(), Path: path, Version: v})
	}
	return out
}

func TestMemoryVersions_FirstPageEmptyIsNotFound(t *testing.T) {
	e := newMemEnv("")
	_, err := e.svc.Versions(context.Background(), e.info, e.repoID, "a.md", nil, 0)
	if errKey(err) != "memory_file_not_found" {
		t.Errorf("err = %v", err)
	}
}

func TestMemoryVersions_Cursor(t *testing.T) {
	e := newMemEnv("")
	cursor := uuid.New()
	e.store.version = &model.MemoryVersion{ID: cursor, Path: "a.md", Version: 7}
	e.store.versions = versionsN("a.md", 6, 6)
	page, err := e.svc.Versions(context.Background(), e.info, e.repoID, "a.md", &cursor, 2)
	if err != nil {
		t.Fatal(err)
	}
	if e.store.lastBefore != 7 || e.store.lastLimit != 3 {
		t.Errorf("store asked before %d limit %d; want 7, 3", e.store.lastBefore, e.store.lastLimit)
	}
	if len(page.Versions) != 2 || page.NextCursor == nil || *page.NextCursor != page.Versions[1].ID {
		t.Errorf("page = %d versions, next %v", len(page.Versions), page.NextCursor)
	}
}

func TestMemoryVersions_LastPageHasNoCursor(t *testing.T) {
	e := newMemEnv("")
	e.store.versions = versionsN("a.md", 2, 2)
	page, err := e.svc.Versions(context.Background(), e.info, e.repoID, "a.md", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if e.store.lastLimit != MemoryHistoryDefaultLimit+1 || e.store.lastBefore != 0 {
		t.Errorf("store asked before %d limit %d", e.store.lastBefore, e.store.lastLimit)
	}
	if len(page.Versions) != 2 || page.NextCursor != nil {
		t.Errorf("page = %d versions, next %v", len(page.Versions), page.NextCursor)
	}
}

func TestMemoryVersions_LimitClamped(t *testing.T) {
	e := newMemEnv("")
	e.store.versions = versionsN("a.md", 1, 1)
	if _, err := e.svc.Versions(context.Background(), e.info, e.repoID, "a.md", nil, 500); err != nil {
		t.Fatal(err)
	}
	if e.store.lastLimit != MemoryHistoryMaxLimit+1 {
		t.Errorf("limit = %d, want %d", e.store.lastLimit, MemoryHistoryMaxLimit+1)
	}
}

func TestMemoryVersions_ForeignCursor(t *testing.T) {
	cursor := uuid.New()
	for name, v := range map[string]*model.MemoryVersion{
		"other file":       {ID: cursor, Path: "b.md", Version: 3},
		"other or no repo": nil,
	} {
		t.Run(name, func(t *testing.T) {
			e := newMemEnv("")
			e.store.version = v
			e.store.versions = versionsN("a.md", 2, 2)
			_, err := e.svc.Versions(context.Background(), e.info, e.repoID, "a.md", &cursor, 0)
			if errKey(err) != "memory_version_not_found" {
				t.Errorf("err = %v, want memory_version_not_found", err)
			}
		})
	}
}

func TestMemoryVersions_BadPath(t *testing.T) {
	e := newMemEnv("")
	if _, err := e.svc.Versions(context.Background(), e.info, e.repoID, "MEMORY.md", nil, 0); errKey(err) != "memory_index_not_storable" {
		t.Errorf("err = %v", err)
	}
}

func TestMemoryVersion_Found(t *testing.T) {
	e := newMemEnv("")
	e.store.version = &model.MemoryVersion{ID: uuid.New(), Path: "a.md", Version: 1}
	v, err := e.svc.Version(context.Background(), e.info, e.repoID, e.store.version.ID)
	if err != nil || v != e.store.version {
		t.Errorf("version = %v, %v", v, err)
	}
}

func TestMemoryVersion_NotFoundKeyed(t *testing.T) {
	e := newMemEnv("")
	if _, err := e.svc.Version(context.Background(), e.info, e.repoID, uuid.New()); errKey(err) != "memory_version_not_found" {
		t.Errorf("err = %v", err)
	}
}

func TestMemory_StoreErrorsWrapped(t *testing.T) {
	boom := errors.New("boom")
	e := newMemEnv("")
	e.store.err = boom
	ctx := context.Background()
	_, err1 := e.svc.List(ctx, e.info, e.repoID, false)
	_, err2 := e.svc.Get(ctx, e.info, e.repoID, "a.md")
	err3 := e.svc.Delete(ctx, e.info, e.repoID, "a.md", model.MemoryWriteMeta{})
	_, err4 := e.svc.Versions(ctx, e.info, e.repoID, "a.md", nil, 0)
	for i, err := range []error{err1, err2, err3, err4} {
		if !errors.Is(err, boom) {
			t.Errorf("call %d: err = %v, want boom", i+1, err)
		}
	}
}

func TestMemorySearch_RepoModeChecksAccess(t *testing.T) {
	e := newMemEnv("")
	e.members.member, e.members.err = nil, model.ErrNotFound
	e.access.read = false
	_, err := e.svc.Search(context.Background(), e.info, "x", &e.repoID, 0)
	if !errors.Is(err, model.ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
	if e.store.searchCalls != 0 {
		t.Errorf("searchCalls = %d, want 0", e.store.searchCalls)
	}
}

func TestMemorySearch_RepoModeSearchesOneRepo(t *testing.T) {
	e := newMemEnv("")
	if _, err := e.svc.Search(context.Background(), e.info, "x", &e.repoID, 0); err != nil {
		t.Fatal(err)
	}
	got := e.store.lastSearch
	if got.RepoID == nil || *got.RepoID != e.repoID || got.All || e.scope.calls != 0 {
		t.Errorf("search = %+v, scope calls = %d, want one repo and no scope lookup", got, e.scope.calls)
	}
}

func TestMemorySearch_ScopedPassesScope(t *testing.T) {
	e := newMemEnv("")
	p1, p2, n1 := uuid.New(), uuid.New(), uuid.New()
	e.scope.scope = &model.ProjectScope{Projects: []model.ScopedProject{{ProjectID: p1}, {ProjectID: p2}}}
	e.nsIDs.ids = []uuid.UUID{n1}
	if _, err := e.svc.Search(context.Background(), e.info, "rollback", nil, 0); err != nil {
		t.Fatal(err)
	}
	got := e.store.lastSearch
	if got.Query != "rollback" || got.RepoID != nil || got.All {
		t.Errorf("search = %+v, want query rollback, no repo, not all", got)
	}
	if len(got.ProjectIDs) != 2 || got.ProjectIDs[0] != p1 || got.ProjectIDs[1] != p2 {
		t.Errorf("ProjectIDs = %v, want [%v %v]", got.ProjectIDs, p1, p2)
	}
	if len(got.NamespaceIDs) != 1 || got.NamespaceIDs[0] != n1 {
		t.Errorf("NamespaceIDs = %v, want [%v]", got.NamespaceIDs, n1)
	}
}

func TestMemorySearch_ScopedAllForAdmin(t *testing.T) {
	e := newMemEnv("")
	e.info.GlobalRole = model.RoleAdmin
	e.scope.scope = &model.ProjectScope{AllProjects: true}
	if _, err := e.svc.Search(context.Background(), e.info, "x", nil, 0); err != nil {
		t.Fatal(err)
	}
	if !e.store.lastSearch.All || e.nsIDs.calls != 0 {
		t.Errorf("All = %v, namespace lookups = %d, want true and 0", e.store.lastSearch.All, e.nsIDs.calls)
	}
}

func TestMemorySearch_SystemKeyGetsNothing(t *testing.T) {
	e := newMemEnv("")
	e.info.KeyType = model.KeyTypeSystem
	res, err := e.svc.Search(context.Background(), e.info, "x", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Hits) != 0 || res.Truncated || e.scope.calls != 0 || e.store.searchCalls != 0 {
		t.Errorf("res = %+v, scope calls = %d, store calls = %d, want nothing", res, e.scope.calls, e.store.searchCalls)
	}
}

func TestMemorySearch_NoScopeSkipsStore(t *testing.T) {
	e := newMemEnv("")
	res, err := e.svc.Search(context.Background(), e.info, "x", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Hits) != 0 || e.store.searchCalls != 0 {
		t.Errorf("hits = %d, store calls = %d, want none", len(res.Hits), e.store.searchCalls)
	}
}

func TestMemorySearch_LimitDefaultAndClamp(t *testing.T) {
	for limit, want := range map[int]int{0: 11, -3: 11, 7: 8, 500: 51} {
		e := newMemEnv("")
		if _, err := e.svc.Search(context.Background(), e.info, "x", &e.repoID, limit); err != nil {
			t.Fatal(err)
		}
		if e.store.lastSearch.Limit != want {
			t.Errorf("limit %d: store Limit = %d, want %d", limit, e.store.lastSearch.Limit, want)
		}
	}
}

func TestMemorySearch_Truncated(t *testing.T) {
	for n, want := range map[int]bool{3: true, 2: false} {
		e := newMemEnv("")
		e.store.searchHits = make([]model.MemorySearchHit, n)
		res, err := e.svc.Search(context.Background(), e.info, "x", &e.repoID, 2)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Hits) != 2 || res.Truncated != want {
			t.Errorf("%d hits: got %d hits, truncated %v, want 2 and %v", n, len(res.Hits), res.Truncated, want)
		}
	}
}

func TestMemorySearch_EmptyResultIsNonNil(t *testing.T) {
	e := newMemEnv("")
	res, err := e.svc.Search(context.Background(), e.info, "x", &e.repoID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Hits == nil {
		t.Error("Hits is nil, want an empty slice")
	}
}

func TestMemorySearch_ErrorsWrapped(t *testing.T) {
	errBoom := errors.New("boom")
	cases := map[string]func(e *memEnv){
		"scope": func(e *memEnv) { e.scope.err = errBoom },
		"namespaces": func(e *memEnv) {
			e.scope.scope = &model.ProjectScope{}
			e.nsIDs.err = errBoom
		},
		"store": func(e *memEnv) { e.store.searchErr = errBoom },
	}
	for name, setup := range cases {
		e := newMemEnv("")
		setup(e)
		var repo *uuid.UUID
		if name == "store" {
			repo = &e.repoID
		}
		_, err := e.svc.Search(context.Background(), e.info, "x", repo, 0)
		if !errors.Is(err, errBoom) || err == errBoom {
			t.Errorf("%s: err = %v, want errBoom wrapped", name, err)
		}
	}
}
