package service

import (
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/codegraph"
	"github.com/aidan-bailey/weaver/internal/model"
)

const (
	cgSampleDir = "../codegraph/testdata/sample"
	cgCommit    = "c000000000000000000000000000000000000001"
	cgHead      = "c000000000000000000000000000000000000002"
	cgNext      = "c000000000000000000000000000000000000003"
)

var cgBuiltAt = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

// cgSample is the codegraph package's sample repository, read and stored.
func cgSample(t *testing.T) []byte {
	t.Helper()
	recorded, err := os.ReadFile(cgSampleDir + ".graph.json")
	if err != nil {
		t.Fatal(err)
	}
	code := os.DirFS(cgSampleDir)
	var files []string
	if err := fs.WalkDir(code, ".", func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && codegraph.IsCode(path) {
			files = append(files, path)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	g, err := codegraph.FromGraphify(bytes.NewReader(recorded), code, files)
	if err != nil {
		t.Fatal(err)
	}
	return cgEncode(t, g)
}

func cgEncode(t *testing.T, g *codegraph.Graph) []byte {
	t.Helper()
	slices.SortFunc(g.Links, func(a, b codegraph.Link) int {
		return cmp.Or(cmp.Compare(a.From, b.From), cmp.Compare(a.To, b.To))
	})
	data, err := g.Encode()
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// cgGraph is a hand-made graph of groups of these sizes, without links. Nodes are numbered in
// the groups' order.
func cgGraph(sizes ...int) *codegraph.Graph {
	g := &codegraph.Graph{}
	for group, size := range sizes {
		g.Groups = append(g.Groups, codegraph.Group{ID: fmt.Sprintf("g%05d", group), Name: fmt.Sprintf("Group%05d", group), Place: "src"})
		for range size {
			n := len(g.Nodes)
			g.Nodes = append(g.Nodes, codegraph.Node{
				ID: fmt.Sprintf("n%06d", n), Name: fmt.Sprintf("f%06d()", n), Path: "a.ts", Line: n + 1,
				Kind: codegraph.KindFunction, Group: group,
			})
		}
	}
	return g
}

// cgOnes is n groups of one node each.
func cgOnes(n int) []int {
	sizes := make([]int, n)
	for i := range sizes {
		sizes[i] = 1
	}
	return sizes
}

func cgLink(g *codegraph.Graph, from, to int) {
	g.Links = append(g.Links, codegraph.Link{From: from, To: to, Relation: "calls"})
}

// cgStore is the graphs of repositories, as the database holds them.
type cgStore struct {
	mu     sync.Mutex
	states map[uuid.UUID]model.CodeGraphState
	graphs map[uuid.UUID]model.CodeGraphStored
	reads  int               // calls of State
	loads  map[uuid.UUID]int // calls of Stored
	// Stored waits for a repository's channel to close, or for its request to end.
	hold     map[uuid.UUID]chan struct{}
	stateErr error
	// failures are what the next calls of Stored answer, one each.
	failures []error
}

func (s *cgStore) State(_ context.Context, id uuid.UUID) (*model.CodeGraphState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reads++
	state := s.states[id]
	return &state, s.stateErr
}

func (s *cgStore) Stored(ctx context.Context, id uuid.UUID) (*model.CodeGraphStored, error) {
	s.mu.Lock()
	s.loads[id]++
	hold := s.hold[id]
	s.mu.Unlock()
	if hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.failures) > 0 {
		err := s.failures[0]
		s.failures = s.failures[1:]
		return nil, err
	}
	g, ok := s.graphs[id]
	if !ok {
		return nil, model.ErrNotFound
	}
	return &g, nil
}

// put stores a graph of the head commit.
func (s *cgStore) put(id uuid.UUID, data []byte, builtAt time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.states[id] = model.CodeGraphState{
		HeadCommit: cgCommit, Commit: cgCommit, BuiltAt: builtAt, FormatVersion: codegraph.FormatVersion,
	}
	s.graphs[id] = model.CodeGraphStored{
		CodeGraphBuild: model.CodeGraphBuild{
			Commit: cgCommit, FormatVersion: codegraph.FormatVersion, Files: 10, FilesRead: 9, Data: data,
		},
		BuiltAt: builtAt,
	}
}

func (s *cgStore) change(id uuid.UUID, change func(*model.CodeGraphState)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.states[id]
	change(&state)
	s.states[id] = state
}

// build stores the graph of a commit, which is the head's from now on.
func (s *cgStore) build(id uuid.UUID, commit string, builtAt time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.states[id] = model.CodeGraphState{HeadCommit: commit, Commit: commit, BuiltAt: builtAt, FormatVersion: codegraph.FormatVersion}
	stored := s.graphs[id]
	stored.Commit, stored.BuiltAt = commit, builtAt
	s.graphs[id] = stored
}

func (s *cgStore) stateReads() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reads
}

func (s *cgStore) loadsOf(id uuid.UUID) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loads[id]
}

// held makes loads of a repository wait, and gives what lets them go.
func (s *cgStore) held(id uuid.UUID) (release func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	hold := make(chan struct{})
	s.hold[id] = hold
	return func() { close(hold) }
}

// cgFixture is the service over fakes, with the sample's graph for the repository of rcFixture,
// whose switch is on.
type cgFixture struct {
	*rcFixture
	store *cgStore
	svc   *CodeGraphService
	data  []byte // the sample's stored graph
	// A system administrator, whose access check writes nothing to the fakes, so that requests
	// may run at once.
	admin *model.AuthInfo
}

func newCGFixture(t *testing.T) *cgFixture {
	t.Helper()
	rc := newRCFixture()
	fullName := "acme/shop"
	rc.repos.repo.CodeGraph, rc.repos.repo.FullName = true, &fullName
	f := &cgFixture{
		rcFixture: rc,
		store: &cgStore{
			states: map[uuid.UUID]model.CodeGraphState{}, graphs: map[uuid.UUID]model.CodeGraphStored{},
			loads: map[uuid.UUID]int{}, hold: map[uuid.UUID]chan struct{}{},
		},
		data:  cgSample(t),
		admin: &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleAdmin},
	}
	f.store.put(f.repoID, f.data, cgBuiltAt)
	f.svc = NewCodeGraphService(rc.svc, f.store)
	return f
}

// another is one more repository, mirrored and with a graph.
func (f *cgFixture) another(data []byte) uuid.UUID {
	id := uuid.New()
	f.mirrors.status[id] = model.SourceRepoMirror{Status: model.MirrorStatusOK, LastSyncedAt: &f.synced}
	f.store.put(id, data, cgBuiltAt)
	return id
}

// ask asks one question of a repository's graph, as the administrator.
func (f *cgFixture) ask(ctx context.Context, id uuid.UUID) (*CodeGraphAt, error) {
	at, _, err := f.svc.Search(ctx, f.admin, id, "discount", 5, true)
	return at, err
}

func (f *cgFixture) mustAsk(t *testing.T, id uuid.UUID) *CodeGraphAt {
	t.Helper()
	at, err := f.ask(context.Background(), id)
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	return at
}

// askAll asks each of the five, with names and a question that the sample answers unless given.
func (f *cgFixture) askAll(ctx context.Context, info *model.AuthInfo, question, name string) map[string]error {
	group, from, id := cmp.Or(name, "OrderService"), cmp.Or(name, "OrderHandler"), name
	if id == "" {
		id = f.nodeID("discount()")
	}
	errs := map[string]error{}
	_, _, errs["outline"] = f.svc.Outline(ctx, info, f.repoID)
	_, _, errs["group"] = f.svc.Group(ctx, info, f.repoID, group)
	_, _, errs["search"] = f.svc.Search(ctx, info, f.repoID, cmp.Or(question, "discount"), 30, true)
	_, _, errs["paths"] = f.svc.Paths(ctx, info, f.repoID, from, cmp.Or(name, "OrderRepository"))
	_, _, errs["node"] = f.svc.Node(ctx, info, f.repoID, id)
	return errs
}

func (f *cgFixture) nodeID(name string) string {
	g, err := codegraph.Decode(f.data)
	if err != nil {
		panic(err)
	}
	for _, n := range g.Nodes {
		if n.Name == name {
			return n.ID
		}
	}
	panic("no node is named " + name)
}

// wantCGError checks an error's key, sentinel and params.
func wantCGError(t *testing.T, what string, err, sentinel error, key string, params map[string]string) {
	t.Helper()
	gotKey, gotParams := model.ErrorKey(err)
	if !errors.Is(err, sentinel) || gotKey != key || !maps.Equal(gotParams, params) {
		t.Errorf("%s: error = %v (key %q, params %v), want %v, %q, %v", what, err, gotKey, gotParams, sentinel, key, params)
	}
}

func wantAll(t *testing.T, errs map[string]error, sentinel error, key string, params map[string]string) {
	t.Helper()
	for what, err := range errs {
		wantCGError(t, what, err, sentinel, key, params)
	}
}

// Each step of the checks stops the request while every later one would refuse it too.
func TestCodeGraphService_Order(t *testing.T) {
	ctx := context.Background()
	long := strings.Repeat("x", 501) // a question and a name that are refused
	failed := func(s *model.CodeGraphState) {
		s.ErrorKey, s.ErrorCommit = model.CodeGraphErrTimeout, s.HeadCommit
	}
	noGraph := func(s *model.CodeGraphState) { s.Commit, s.BuiltAt, s.FormatVersion = "", time.Time{}, 0 }

	t.Run("who may not read the repository learns nothing", func(t *testing.T) {
		for name, arrange := range map[string]func(f *cgFixture){
			"a graph is there":    func(*cgFixture) {},
			"the switch is off":   func(f *cgFixture) { f.repos.repo.CodeGraph = false },
			"the build failed":    func(f *cgFixture) { f.store.change(f.repoID, noGraph); f.store.change(f.repoID, failed) },
			"it is not mirrored":  func(f *cgFixture) { f.mirrors.status = nil },
			"it does not exist":   func(f *cgFixture) { f.repos.repo, f.repos.err = nil, model.ErrNotFound },
			"the mirror is empty": func(f *cgFixture) { f.store.change(f.repoID, func(s *model.CodeGraphState) { s.HeadCommit = "" }) },
		} {
			f := newCGFixture(t)
			arrange(f)
			f.members.member, f.members.err = nil, model.ErrNotFound
			for _, question := range []string{"", long} {
				for what, err := range f.askAll(ctx, f.user, question, question) {
					if key, _ := model.ErrorKey(err); !errors.Is(err, model.ErrNotFound) || key != "" {
						t.Errorf("%s, %s: error = %v (key %q), want the bare not found", name, what, err, key)
					}
				}
			}
			if n := f.store.loadsOf(f.repoID); n != 0 {
				t.Errorf("%s: the graph was read %d times", name, n)
			}
		}
	})

	t.Run("then the mirror must be ready", func(t *testing.T) {
		f := newCGFixture(t)
		f.mirrors.status = nil
		f.repos.repo.CodeGraph = false
		f.store.change(f.repoID, noGraph)
		wantAll(t, f.askAll(ctx, f.user, long, long), model.ErrConflict, "repo_not_mirrored", nil)
	})

	t.Run("and must have a commit", func(t *testing.T) {
		f := newCGFixture(t)
		f.repos.repo.CodeGraph = false
		f.store.change(f.repoID, noGraph)
		f.store.change(f.repoID, func(s *model.CodeGraphState) { s.HeadCommit = "" })
		wantAll(t, f.askAll(ctx, f.user, long, long), model.ErrNotFound, "ref_not_found", nil)
	})

	t.Run("then the switch must be on", func(t *testing.T) {
		f := newCGFixture(t)
		f.repos.repo.CodeGraph = false
		for _, arrange := range []func(*model.CodeGraphState){func(*model.CodeGraphState) {}, noGraph, failed} {
			f.store.change(f.repoID, arrange)
			wantAll(t, f.askAll(ctx, f.user, long, long), model.ErrConflict, "code_graph_off", nil)
		}
	})

	t.Run("then there must be a graph", func(t *testing.T) {
		olderFailure := func(s *model.CodeGraphState) { failed(s); s.ErrorCommit = cgHead }
		for name, tt := range map[string]struct {
			arrange func(*model.CodeGraphState)
			key     string
			params  map[string]string
		}{
			"nothing has happened yet": {func(*model.CodeGraphState) {}, "code_graph_not_ready", map[string]string{"state": "waiting"}},
			"a build runs": {func(s *model.CodeGraphState) { s.Building = true },
				"code_graph_not_ready", map[string]string{"state": "building"}},
			"the build of this commit failed": {failed, "code_graph_timeout", nil},
			"a build of another commit failed": {olderFailure,
				"code_graph_not_ready", map[string]string{"state": "waiting"}},
			"a failure this API does not know": {func(s *model.CodeGraphState) { failed(s); s.ErrorKey = "code_graph_newer" },
				"code_graph_extract_failed", nil},
		} {
			t.Run(name, func(t *testing.T) {
				f := newCGFixture(t)
				f.store.change(f.repoID, noGraph)
				f.store.change(f.repoID, tt.arrange)
				wantAll(t, f.askAll(ctx, f.user, long, long), model.ErrConflict, tt.key, tt.params)
				if n := f.store.loadsOf(f.repoID); n != 0 {
					t.Errorf("the graph was read %d times", n)
				}
			})
		}
	})

	t.Run("then the question or name must be usable", func(t *testing.T) {
		f := newCGFixture(t)
		ask := map[string]func(text string) error{
			"search": func(q string) error { _, _, err := f.svc.Search(ctx, f.user, f.repoID, q, 30, true); return err },
			"group":  func(n string) error { _, _, err := f.svc.Group(ctx, f.user, f.repoID, n); return err },
			"node":   func(id string) error { _, _, err := f.svc.Node(ctx, f.user, f.repoID, id); return err },
			// The other name fits nothing, which is the next step's refusal.
			"from": func(n string) error { _, _, err := f.svc.Paths(ctx, f.user, f.repoID, n, "nothing"); return err },
			"to":   func(n string) error { _, _, err := f.svc.Paths(ctx, f.user, f.repoID, "nothing", n); return err },
		}
		for what, asking := range ask {
			for _, text := range []string{"", " \t\n", long, strings.Repeat("é", 501), "a\xffb"} {
				wantCGError(t, fmt.Sprintf("%s %q", what, text), asking(text), model.ErrValidation, "code_graph_query_invalid", nil)
			}
		}
		// 500 characters are taken, however many bytes, and white space around them does not count.
		for _, text := range []string{strings.Repeat("é", 500), "  " + strings.Repeat("x", 500) + "  "} {
			if err := ask["search"](text); err != nil {
				t.Errorf("search of 500 characters: %v", err)
			}
		}
	})

	t.Run("then a name must fit", func(t *testing.T) {
		f := newCGFixture(t)
		_, _, err := f.svc.Group(ctx, f.user, f.repoID, "  Nothing ")
		wantCGError(t, "group", err, model.ErrNotFound, "code_graph_name_not_found", map[string]string{"name": "Nothing"})
		_, _, err = f.svc.Node(ctx, f.user, f.repoID, "discount()") // a name is no ID
		wantCGError(t, "node", err, model.ErrNotFound, "code_graph_name_not_found", map[string]string{"name": "discount()"})
		// An ID is looked for and named as a name is, trimmed: what is echoed is at most as long as what is taken.
		_, _, err = f.svc.Node(ctx, f.user, f.repoID, strings.Repeat(" ", 600)+"gone\n")
		wantCGError(t, "padded node", err, model.ErrNotFound, "code_graph_name_not_found", map[string]string{"name": "gone"})
		_, _, err = f.svc.Paths(ctx, f.user, f.repoID, "nothing", "also nothing")
		wantCGError(t, "from", err, model.ErrNotFound, "code_graph_name_not_found", map[string]string{"name": "nothing"})
		_, _, err = f.svc.Paths(ctx, f.user, f.repoID, "OrderService", "also nothing")
		wantCGError(t, "to", err, model.ErrNotFound, "code_graph_name_not_found", map[string]string{"name": "also nothing"})
		if want := "Nothing in the code graph is called also nothing.: "; !strings.HasPrefix(err.Error(), want) {
			t.Errorf("message = %q, want it to begin %q", err, want)
		}

		// Eleven functions, and two groups, of one name.
		g := cgGraph(11, 1)
		for i := range 11 {
			g.Nodes[i].Name = fmt.Sprintf("T%02d.Run()", i)
		}
		g.Groups[0].Name, g.Groups[1].Name = "Same", "Same"
		g.Groups[1].Place = "lib"
		id := f.another(cgEncode(t, g))
		_, _, err = f.svc.Paths(ctx, f.admin, id, "Run", "Run")
		key, params := model.ErrorKey(err)
		if !errors.Is(err, model.ErrConflict) || key != "code_graph_name_ambiguous" || params["name"] != "Run" ||
			!strings.HasPrefix(params["candidates"], "T00.Run() a.ts:1, T01.Run() a.ts:2, ") ||
			strings.Count(params["candidates"], ", ") != 9 {
			t.Errorf("paths: error = %v (key %q, params %v)", err, key, params)
		}
		_, _, err = f.svc.Group(ctx, f.admin, id, "Same")
		wantCGError(t, "group", err, model.ErrConflict, "code_graph_name_ambiguous",
			map[string]string{"name": "Same", "candidates": "Same · src, Same · lib"})
	})

	t.Run("a store that fails is no refusal", func(t *testing.T) {
		f := newCGFixture(t)
		f.store.stateErr = errors.New("no database")
		for what, err := range f.askAll(ctx, f.user, "", "") {
			if key, _ := model.ErrorKey(err); err == nil || key != "" || errors.Is(err, model.ErrNotFound) {
				t.Errorf("%s: error = %v", what, err)
			}
		}
	})
}

// An upgrade that changes the stored form: the old row reads as being built.
func TestCodeGraphService_OldFormat(t *testing.T) {
	ctx := context.Background()

	t.Run("the state says so", func(t *testing.T) {
		f := newCGFixture(t)
		f.store.put(f.repoID, []byte("not even gzip"), cgBuiltAt)
		f.store.change(f.repoID, func(s *model.CodeGraphState) { s.FormatVersion = 0 })
		wantAll(t, f.askAll(ctx, f.user, "", ""), model.ErrConflict, "code_graph_not_ready", map[string]string{"state": "waiting"})
		if n := f.store.loadsOf(f.repoID); n != 0 {
			t.Errorf("the graph was read %d times", n)
		}
	})

	t.Run("a worker wrote one between the two reads", func(t *testing.T) {
		f := newCGFixture(t)
		stored := f.store.graphs[f.repoID]
		stored.FormatVersion, stored.Data = codegraph.FormatVersion+1, []byte("not even gzip")
		f.store.graphs[f.repoID] = stored
		wantAll(t, f.askAll(ctx, f.user, "", ""), model.ErrConflict, "code_graph_not_ready", map[string]string{"state": "waiting"})
	})
}

func TestCodeGraphService_LastError(t *testing.T) {
	for name, tt := range map[string]struct {
		head, errorCommit, errorKey string
		behind                      bool
		want                        string
	}{
		"behind, and the head's build failed": {cgHead, cgHead, "code_graph_too_large", true, "code_graph_too_large"},
		"behind, and an older build failed":   {cgHead, cgCommit, "code_graph_too_large", true, ""},
		"behind, and no build failed":         {cgHead, "", "", true, ""},
		"current":                             {cgCommit, cgCommit, "code_graph_too_large", false, ""},
		"a failure this API does not know":    {cgHead, cgHead, "code_graph_newer", true, "code_graph_extract_failed"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newCGFixture(t)
			f.store.change(f.repoID, func(s *model.CodeGraphState) {
				s.HeadCommit, s.ErrorCommit, s.ErrorKey = tt.head, tt.errorCommit, tt.errorKey
			})
			at := f.mustAsk(t, f.repoID)
			if at.Behind() != tt.behind || at.LastError != tt.want {
				t.Errorf("Behind = %v, LastError = %q; want %v, %q", at.Behind(), at.LastError, tt.behind, tt.want)
			}
			if at.Commit != cgCommit || at.HeadCommit != tt.head || !at.BuiltAt.Equal(cgBuiltAt) || at.Files != 10 || at.FilesRead != 9 {
				t.Errorf("at = %+v", at)
			}
		})
	}
}

// What an answer says about its graph comes from what was loaded, not from the state read first.
func TestCodeGraphService_AnswersFromWhatWasLoaded(t *testing.T) {
	f := newCGFixture(t)
	newer := f.store.graphs[f.repoID]
	newer.Commit, newer.BuiltAt, newer.Files, newer.FilesRead = cgHead, cgBuiltAt.Add(time.Hour), 20, 19
	f.store.graphs[f.repoID] = newer

	at := f.mustAsk(t, f.repoID)

	if at.Commit != cgHead || !at.BuiltAt.Equal(newer.BuiltAt) || at.Files != 20 || at.FilesRead != 19 || at.HeadCommit != cgCommit {
		t.Errorf("at = %+v, want what Stored gave", at)
	}
}

func TestCodeGraphService_RepositoryName(t *testing.T) {
	// "shop" is in the sample's paths, and a question leaves the repository's own name out.
	matched := func(t *testing.T, name string, fullName *string) int {
		t.Helper()
		f := newCGFixture(t)
		f.repos.repo.Name, f.repos.repo.FullName = name, fullName
		_, answer, err := f.svc.Search(context.Background(), f.user, f.repoID, "shop", 30, false)
		if err != nil {
			t.Fatal(err)
		}
		return answer.Matched
	}
	full, unslashed, other := "acme/group/shop", "other", "shop/other"
	if n := matched(t, "other", &full); n != 0 {
		t.Errorf("full name %q: %d matched, want none", full, n)
	}
	if n := matched(t, "shop", &unslashed); n != 0 {
		t.Errorf("full name without a slash: %d matched, want none, the name's", n)
	}
	if n := matched(t, "shop", nil); n != 0 {
		t.Errorf("no full name: %d matched, want none", n)
	}
	if n := matched(t, "shop", &other); n == 0 {
		t.Error("another name: nothing matched")
	}
}

func TestCodeGraphService_Cache(t *testing.T) {
	ctx := context.Background()

	t.Run("a second request reads no graph, and a new one is read", func(t *testing.T) {
		f := newCGFixture(t)
		first := f.mustAsk(t, f.repoID)
		if second := f.mustAsk(t, f.repoID); second.Index != first.Index {
			t.Error("the graph was decoded again")
		}
		if n := f.store.loadsOf(f.repoID); n != 1 {
			t.Fatalf("read %d times, want 1", n)
		}
		f.store.put(f.repoID, f.data, cgBuiltAt.Add(time.Second))
		if at := f.mustAsk(t, f.repoID); at.Index == first.Index || !at.BuiltAt.Equal(cgBuiltAt.Add(time.Second)) {
			t.Errorf("the old graph was answered from: %v", at.BuiltAt)
		}
		if n := f.store.loadsOf(f.repoID); n != 2 {
			t.Errorf("read %d times, want 2", n)
		}
	})

	t.Run("a graph whose time went back is read", func(t *testing.T) {
		f := newCGFixture(t)
		f.mustAsk(t, f.repoID)
		f.store.build(f.repoID, cgHead, cgBuiltAt.Add(-time.Hour)) // a clock that stepped back, a restored database
		if at := f.mustAsk(t, f.repoID); at.Commit != cgHead || !at.BuiltAt.Equal(cgBuiltAt.Add(-time.Hour)) {
			t.Errorf("answered from the graph of %s, built %v", at.Commit, at.BuiltAt)
		}
	})

	t.Run("a cached graph costs one read of the state", func(t *testing.T) {
		f := newCGFixture(t)
		f.mustAsk(t, f.repoID)
		before := f.store.stateReads()
		f.mustAsk(t, f.repoID)
		if n := f.store.stateReads() - before; n != 1 {
			t.Errorf("read the state %d times, want once", n)
		}
	})

	// cached asks each repository and says which of them it read the graph of.
	cached := func(t *testing.T, f *cgFixture, ids ...uuid.UUID) (read []int) {
		t.Helper()
		for i, id := range ids {
			before := f.store.loadsOf(id)
			f.mustAsk(t, id)
			if f.store.loadsOf(id) != before {
				read = append(read, i)
			}
		}
		return read
	}

	t.Run("a fifth graph drops the one used longest ago", func(t *testing.T) {
		f := newCGFixture(t)
		a, b, c, d, e := f.repoID, f.another(f.data), f.another(f.data), f.another(f.data), f.another(f.data)
		cached(t, f, a, b, c, d, a) // b is now the one used longest ago
		cached(t, f, e)
		if read := cached(t, f, a, c, d, e); len(read) != 0 {
			t.Errorf("read again: %v", read)
		}
		if read := cached(t, f, b); len(read) != 1 {
			t.Error("the graph used longest ago was kept")
		}
	})

	t.Run("a repository's new graph replaces its old one", func(t *testing.T) {
		f := newCGFixture(t)
		a, b, c, d := f.repoID, f.another(f.data), f.another(f.data), f.another(f.data)
		cached(t, f, a, b, c, d)
		f.store.put(d, f.data, cgBuiltAt.Add(time.Second))
		cached(t, f, d)
		if read := cached(t, f, a, b, c, d); len(read) != 0 {
			t.Errorf("read again: %v", read)
		}
	})

	t.Run("at most so much text", func(t *testing.T) {
		f := newCGFixture(t)
		size := codegraph.StoredText(f.data)
		f.svc.cache.maxText = 3*size - 1
		a, b, c := f.repoID, f.another(f.data), f.another(f.data)
		cached(t, f, a, b)
		if read := cached(t, f, a, b); len(read) != 0 {
			t.Fatalf("two graphs within the limit: read again %v", read)
		}
		cached(t, f, c) // a is the one used longest ago
		if read := cached(t, f, b, c); len(read) != 0 {
			t.Errorf("read again: %v", read)
		}
		if read := cached(t, f, a); len(read) != 1 {
			t.Error("three graphs are over the limit, and the oldest was kept")
		}
	})

	t.Run("a graph larger than the limit is kept alone", func(t *testing.T) {
		f := newCGFixture(t)
		f.svc.cache.maxText = 10
		a, b := f.repoID, f.another(f.data)
		cached(t, f, a)
		if read := cached(t, f, a); len(read) != 0 {
			t.Error("the graph was not kept")
		}
		cached(t, f, b)
		if read := cached(t, f, a); len(read) != 1 {
			t.Error("two graphs over the limit were kept")
		}
	})

	t.Run("room is made before a graph is decoded", func(t *testing.T) {
		f := newCGFixture(t)
		a := f.repoID
		// Not gzip, and by its last four bytes 100 MB of text: it takes its room, then fails.
		corrupt := binary.LittleEndian.AppendUint32(bytes.Repeat([]byte("x"), 30), 100<<20)
		b := f.another(corrupt)
		cached(t, f, a)
		if _, err := f.ask(ctx, b); err == nil {
			t.Fatal("a corrupt graph was answered from")
		}
		if read := cached(t, f, a); len(read) != 1 {
			t.Error("the older graph was still there when the decoding failed")
		}
	})

	t.Run("a graph that can't be decoded fails, and is not kept", func(t *testing.T) {
		f := newCGFixture(t)
		f.store.put(f.repoID, []byte("not even gzip"), cgBuiltAt)
		for range 2 {
			_, err := f.ask(ctx, f.repoID)
			if key, _ := model.ErrorKey(err); err == nil || key != "" || !strings.Contains(err.Error(), f.repoID.String()) {
				t.Fatalf("error = %v (key %q), want one that names the repository and has no key", err, key)
			}
			for _, sentinel := range []error{model.ErrNotFound, model.ErrConflict, model.ErrValidation, model.ErrUnavailable} {
				if errors.Is(err, sentinel) {
					t.Errorf("error = %v is a %v, which is not a 500", err, sentinel)
				}
			}
		}
		if n := f.store.loadsOf(f.repoID); n != 2 {
			t.Errorf("read %d times, want 2", n)
		}
	})

	t.Run("a graph that went between the two reads is not ready", func(t *testing.T) {
		f := newCGFixture(t)
		delete(f.store.graphs, f.repoID)
		wantAll(t, f.askAll(ctx, f.user, "", ""), model.ErrConflict, "code_graph_not_ready", map[string]string{"state": "waiting"})
	})

	t.Run("many repositories at once", func(t *testing.T) {
		f := newCGFixture(t)
		ids := []uuid.UUID{f.repoID}
		for range 5 {
			ids = append(ids, f.another(f.data))
		}
		var wg sync.WaitGroup
		for i := range 48 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if _, err := f.ask(ctx, ids[i%len(ids)]); err != nil {
					t.Error(err)
				}
			}()
		}
		wg.Wait()
	})
}

// asking runs a request of its own, and says how it ended once it has.
func (f *cgFixture) asking(ctx context.Context, id uuid.UUID) <-chan cgAnswered {
	done := make(chan cgAnswered, 1)
	go func() {
		at, err := f.ask(ctx, id)
		done <- cgAnswered{at, err}
	}()
	return done
}

type cgAnswered struct {
	at  *CodeGraphAt
	err error
}

// The tests below run inside synctest, whose Wait returns once every request is waiting for
// something, so the requests do overlap.

func TestCodeGraphService_Cache_ManyRequestsLoadOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newCGFixture(t)
		release := f.store.held(f.repoID)
		var requests []<-chan cgAnswered
		for range 8 {
			requests = append(requests, f.asking(context.Background(), f.repoID))
		}
		synctest.Wait()
		if n := f.store.loadsOf(f.repoID); n != 1 {
			t.Errorf("%d loads at once, want 1", n)
		}
		release()

		var index *codegraph.Index
		for _, request := range requests {
			got := <-request
			if got.err != nil {
				t.Fatal(got.err)
			}
			index = cmp.Or(index, got.at.Index)
			if got.at.Index != index {
				t.Error("two requests answered from two indexes")
			}
		}
		if n := f.store.loadsOf(f.repoID); n != 1 {
			t.Errorf("read %d times, want once", n)
		}
	})
}

// A request that waits its turn takes a graph that was built after it read the state.
func TestCodeGraphService_Cache_NewerGraphServesTheWaiting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newCGFixture(t)
		release := f.store.held(f.repoID)
		first := f.asking(context.Background(), f.repoID)
		second := f.asking(context.Background(), f.repoID)
		synctest.Wait()
		f.store.put(f.repoID, f.data, cgBuiltAt.Add(time.Minute)) // the worker writes between the reads
		release()

		for _, request := range []<-chan cgAnswered{first, second} {
			if got := <-request; got.err != nil || !got.at.BuiltAt.Equal(cgBuiltAt.Add(time.Minute)) {
				t.Errorf("answered %+v, %v", got.at, got.err)
			}
		}
		if n := f.store.loadsOf(f.repoID); n != 1 {
			t.Errorf("read %d times, want once", n)
		}
	})
}

// A build that lands while requests wait: what an answer says of the head and of the last failure
// is never older than its graph.
func TestCodeGraphService_StateIsReadAgainAfterAWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newCGFixture(t)
		f.store.change(f.repoID, func(s *model.CodeGraphState) {
			s.HeadCommit, s.ErrorCommit, s.ErrorKey = cgHead, cgHead, "code_graph_too_large"
		})
		release := f.store.held(f.repoID)
		loads := f.asking(context.Background(), f.repoID)
		synctest.Wait()
		waits := f.asking(context.Background(), f.repoID)
		synctest.Wait()
		f.store.build(f.repoID, cgNext, cgBuiltAt.Add(time.Minute))
		release()

		for who, request := range map[string]<-chan cgAnswered{"the one that loads": loads, "the one that waits": waits} {
			got := <-request
			if got.err != nil {
				t.Fatalf("%s: %v", who, got.err)
			}
			if at := got.at; at.Commit != cgNext || at.HeadCommit != cgNext || at.Behind() || at.LastError != "" {
				t.Errorf("%s: commit %s, head %s, last error %q; want the new graph's for all", who, at.Commit, at.HeadCommit, at.LastError)
			}
		}
	})
}

// The switch was turned off during the wait: the cache still has the graph.
func TestCodeGraphService_AGraphThatWentDuringAWaitIsNotReady(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newCGFixture(t)
		release := f.store.held(f.repoID)
		loads := f.asking(context.Background(), f.repoID)
		synctest.Wait()
		waits := f.asking(context.Background(), f.repoID)
		synctest.Wait()
		f.store.change(f.repoID, func(s *model.CodeGraphState) { *s = model.CodeGraphState{HeadCommit: cgCommit} })
		release()

		if got := <-loads; got.err != nil { // it had read the state and was reading the graph
			t.Errorf("the one that loads: %v", got.err)
		}
		wantCGError(t, "the one that waits", (<-waits).err, model.ErrConflict, "code_graph_not_ready", map[string]string{"state": "waiting"})
	})
}

func TestCodeGraphService_Cache_WaiterWhoseRequestEndsLeaves(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newCGFixture(t)
		release := f.store.held(f.repoID)
		first := f.asking(context.Background(), f.repoID)
		synctest.Wait()
		ctx, cancel := context.WithCancel(context.Background())
		second := f.asking(ctx, f.repoID)
		synctest.Wait()
		cancel()
		synctest.Wait()

		select {
		case got := <-second:
			if !errors.Is(got.err, context.Canceled) {
				t.Errorf("the waiter's error = %v", got.err)
			}
		default:
			t.Fatal("the waiter is still in the queue")
		}
		release()
		if got := <-first; got.err != nil {
			t.Errorf("the loading request's error = %v", got.err)
		}
		if n := f.store.loadsOf(f.repoID); n != 1 {
			t.Errorf("read %d times, want once", n)
		}
	})
}

func TestCodeGraphService_Cache_CancelledLoadFailsAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newCGFixture(t)
		release := f.store.held(f.repoID)
		ctx, cancel := context.WithCancel(context.Background())
		first := f.asking(ctx, f.repoID)
		synctest.Wait()
		second := f.asking(context.Background(), f.repoID)
		synctest.Wait()
		cancel()
		synctest.Wait()

		if got := <-first; !errors.Is(got.err, context.Canceled) {
			t.Errorf("the cancelled request's error = %v", got.err)
		}
		if n := f.store.loadsOf(f.repoID); n != 2 {
			t.Errorf("read %d times, want the next in line to read", n)
		}
		release()
		if got := <-second; got.err != nil {
			t.Errorf("the next request's error = %v", got.err)
		}
	})
}

func TestCodeGraphService_Cache_FailedLoadFailsAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newCGFixture(t)
		f.store.failures = []error{errors.New("connection lost")}
		release := f.store.held(f.repoID)
		first := f.asking(context.Background(), f.repoID)
		synctest.Wait()
		second := f.asking(context.Background(), f.repoID)
		synctest.Wait()
		release()

		if got := <-first; got.err == nil {
			t.Error("the failed load was answered")
		}
		if got := <-second; got.err != nil {
			t.Errorf("the next request's error = %v", got.err)
		}
		if n := f.store.loadsOf(f.repoID); n != 2 {
			t.Errorf("read %d times, want 2", n)
		}
	})
}

// A load holds nothing that a request for a cached graph needs.
func TestCodeGraphService_Cache_LoadsDoNotBlockTheCached(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newCGFixture(t)
		slow := f.another(f.data)
		f.mustAsk(t, f.repoID)
		release := f.store.held(slow)
		loading := f.asking(context.Background(), slow)
		waiting := f.asking(context.Background(), slow)
		synctest.Wait()
		cachedRequest := f.asking(context.Background(), f.repoID)
		synctest.Wait()

		select {
		case got := <-cachedRequest:
			if got.err != nil {
				t.Error(got.err)
			}
		default:
			t.Error("a cached graph's answer waits for another's load")
		}
		release()
		for _, request := range []<-chan cgAnswered{loading, waiting} {
			if got := <-request; got.err != nil {
				t.Error(got.err)
			}
		}
	})
}

// Two answers are worked out at a time, whichever of the five is asked.
func TestCodeGraphService_AnswersAtATime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newCGFixture(t)
		f.mustAsk(t, f.repoID)
		if cap(f.svc.answering) != 2 {
			t.Fatalf("%d answers at a time, want 2", cap(f.svc.answering))
		}
		// Both places are taken.
		f.svc.answering <- struct{}{}
		f.svc.answering <- struct{}{}

		ctx, cancel := context.WithCancel(context.Background())
		cancelled := make(chan map[string]error)
		go func() { cancelled <- f.askAll(ctx, f.admin, "", "") }()
		synctest.Wait()
		select {
		case errs := <-cancelled:
			t.Fatalf("answered with both places taken: %v", errs)
		default:
		}
		cancel()
		synctest.Wait()
		for what, err := range <-cancelled {
			if !errors.Is(err, context.Canceled) {
				t.Errorf("%s: error = %v, want the request's end", what, err)
			}
		}
		// With one place free, the five are answered one after another: each gives its place back.
		<-f.svc.answering
		for what, err := range f.askAll(context.Background(), f.admin, "", "") {
			if err != nil {
				t.Errorf("%s: %v", what, err)
			}
		}
		<-f.svc.answering
	})
}

// The place is held for as long as the graph is walked, not only until the work may start.
func TestCodeGraphService_AnswersAtATime_PlaceHeldForTheWork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newCGFixture(t)
		target, err := f.svc.check(context.Background(), f.admin, f.repoID)
		if err != nil {
			t.Fatal(err)
		}
		var working atomic.Int32
		finish := make(chan struct{})
		var wg sync.WaitGroup
		for range 3 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if _, err := f.svc.answer(context.Background(), target, func(*codegraph.Index) error {
					working.Add(1)
					<-finish
					return nil
				}); err != nil {
					t.Error(err)
				}
			}()
		}
		synctest.Wait()
		if n := working.Load(); n != 2 {
			t.Errorf("%d answers are worked out at once, want 2", n)
		}
		close(finish)
		wg.Wait()
		if n := working.Load(); n != 3 || len(f.svc.answering) != 0 {
			t.Errorf("%d answers worked out, %d places still taken", n, len(f.svc.answering))
		}
	})
}

// A request that has loaded its graph waits for a place with the turn to load, so of the graphs
// that have left the cache it alone is held by a waiter.
func TestCodeGraphService_AnswersAtATime_LoadedGraphWaitsForAPlace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newCGFixture(t)
		other := f.another(f.data)
		release := f.store.held(f.repoID)
		first := f.asking(context.Background(), f.repoID)
		synctest.Wait() // it reads its graph
		second := f.asking(context.Background(), other)
		synctest.Wait() // it waits for the turn to load
		f.svc.answering <- struct{}{}
		f.svc.answering <- struct{}{}
		release()
		synctest.Wait()

		select {
		case got := <-first:
			t.Fatalf("a loaded graph answered with both places taken: %v", got.err)
		default:
		}
		loads, turns, next := f.store.loadsOf(f.repoID), len(f.svc.loading), f.store.loadsOf(other)
		if loads != 1 || turns != 1 || next != 0 {
			t.Errorf("%d loads, %d turns to load taken, %d loads of the next graph; want 1, 1 and none",
				loads, turns, next)
		}

		<-f.svc.answering
		for _, request := range []<-chan cgAnswered{first, second} {
			if got := <-request; got.err != nil {
				t.Error(got.err)
			}
		}
		f.mustAsk(t, f.repoID)
		if n := f.store.loadsOf(f.repoID); n != 1 {
			t.Errorf("read %d times, want once", n)
		}
		<-f.svc.answering
		if len(f.svc.loading) != 0 || len(f.svc.answering) != 0 {
			t.Errorf("%d turns to load and %d places are still taken", len(f.svc.loading), len(f.svc.answering))
		}
	})
}

// A request that ends while it waits for a place after its load gives up the turn to load, and
// what it loaded stays cached.
func TestCodeGraphService_AnswersAtATime_CancelledLoaderGivesUpItsTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newCGFixture(t)
		release := f.store.held(f.repoID)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		first := f.asking(ctx, f.repoID)
		synctest.Wait() // it reads its graph
		f.svc.answering <- struct{}{}
		f.svc.answering <- struct{}{}
		release()
		synctest.Wait()
		if loads, turns := f.store.loadsOf(f.repoID), len(f.svc.loading); loads != 1 || turns != 1 {
			t.Fatalf("%d loads and %d turns to load taken, want it to wait for a place with the turn", loads, turns)
		}

		cancel()
		if got := <-first; !errors.Is(got.err, context.Canceled) {
			t.Errorf("error = %v, want the request's end", got.err)
		}
		if n := len(f.svc.loading); n != 0 {
			t.Fatalf("%d turns to load are still taken: no graph would be loaded again", n)
		}
		<-f.svc.answering
		<-f.svc.answering
		f.mustAsk(t, f.repoID)
		if n := f.store.loadsOf(f.repoID); n != 1 {
			t.Errorf("read %d times, want once", n)
		}
		f.mustAsk(t, f.another(f.data)) // another graph can be loaded
		if len(f.svc.answering) != 0 {
			t.Errorf("%d places are still taken", len(f.svc.answering))
		}
	})
}

func TestCodeGraphService_Limit(t *testing.T) {
	f := newCGFixture(t)
	g := cgGraph(150)
	for i := range g.Nodes {
		g.Nodes[i].Name = fmt.Sprintf("run%03d()", i)
	}
	id := f.another(cgEncode(t, g))
	for limit, want := range map[int]int{-3: 30, 0: 30, 5: 5, 100: 100, 101: 100, 1000: 100} {
		_, answer, err := f.svc.Search(context.Background(), f.admin, id, "run", limit, false)
		if err != nil {
			t.Fatal(err)
		}
		if len(answer.Nodes) != want {
			t.Errorf("limit %d: %d nodes, want %d", limit, len(answer.Nodes), want)
		}
	}
}

// Each list of an answer is cut at its limit, and the answer says so.
func TestCodeGraphService_Truncated(t *testing.T) {
	ctx := context.Background()
	outline := func(t *testing.T, g *codegraph.Graph) *CodeGraphOutline {
		t.Helper()
		f := newCGFixture(t)
		id := f.another(cgEncode(t, g))
		_, got, err := f.svc.Outline(ctx, f.admin, id)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	group := func(t *testing.T, g *codegraph.Graph) *CodeGraphGroup {
		t.Helper()
		f := newCGFixture(t)
		id := f.another(cgEncode(t, g))
		_, got, err := f.svc.Group(ctx, f.admin, id, "g00000")
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	t.Run("nothing of the sample", func(t *testing.T) {
		f := newCGFixture(t)
		_, o, err := f.svc.Outline(ctx, f.user, f.repoID)
		if err != nil {
			t.Fatal(err)
		}
		_, gr, err := f.svc.Group(ctx, f.user, f.repoID, "OrderService")
		if err != nil {
			t.Fatal(err)
		}
		if o.Truncated || gr.Truncated {
			t.Errorf("Truncated = %v, %v", o.Truncated, gr.Truncated)
		}
	})

	t.Run("groups", func(t *testing.T) {
		g := cgGraph(cgOnes(2000)...)
		if got := outline(t, g); got.Truncated || len(got.Groups) != 2000 || got.GroupCount != 2000 {
			t.Errorf("at the limit: Truncated = %v, %d of %d groups", got.Truncated, len(got.Groups), got.GroupCount)
		}
		g = cgGraph(cgOnes(2001)...)
		cgLink(g, 0, 1)
		cgLink(g, 0, 2000) // to the group that is cut away
		got := outline(t, g)
		if !got.Truncated || len(got.Groups) != 2000 || got.GroupCount != 2001 {
			t.Errorf("Truncated = %v, %d of %d groups", got.Truncated, len(got.Groups), got.GroupCount)
		}
		if want := []codegraph.GroupLink{{A: 0, B: 1, Links: 1}}; !slices.Equal(got.GroupLinks, want) {
			t.Errorf("group links = %v, want %v", got.GroupLinks, want)
		}
	})

	t.Run("pairs of groups", func(t *testing.T) {
		sizes := cgOnes(220)
		sizes[219] = 2
		g := cgGraph(sizes...)
		for a := range 219 {
			for b := a + 1; b < 220; b++ {
				cgLink(g, a, b)
			}
		}
		cgLink(g, 218, 220) // the pair that is last by group has two links
		got := outline(t, g)
		if !got.Truncated || len(got.GroupLinks) != 20000 {
			t.Fatalf("Truncated = %v, %d pairs", got.Truncated, len(got.GroupLinks))
		}
		if want := (codegraph.GroupLink{A: 218, B: 219, Links: 2}); got.GroupLinks[0] != want {
			t.Errorf("the first pair = %v, want the most linked, %v", got.GroupLinks[0], want)
		}
		if cap(got.GroupLinks) >= 24090 {
			t.Errorf("the cut list holds %d", cap(got.GroupLinks))
		}
	})

	t.Run("relations", func(t *testing.T) {
		g := cgGraph(52)
		for i := range 51 {
			g.Links = append(g.Links, codegraph.Link{From: 0, To: i + 1, Relation: fmt.Sprintf("r%02d", i)})
		}
		if got := outline(t, g); !got.Truncated || len(got.Relations) != 50 || got.Relations[49].Relation != "r49" {
			t.Errorf("Truncated = %v, %d relations", got.Truncated, len(got.Relations))
		}
		g.Links = g.Links[:50]
		if got := outline(t, g); got.Truncated || len(got.Relations) != 50 {
			t.Errorf("at the limit: Truncated = %v, %d relations", got.Truncated, len(got.Relations))
		}
	})

	t.Run("members", func(t *testing.T) {
		g := cgGraph(1000)
		if got := group(t, g); got.Truncated || len(got.Nodes) != 1000 || got.Size != 1000 {
			t.Errorf("at the limit: Truncated = %v, %d of %d members", got.Truncated, len(got.Nodes), got.Size)
		}
		g = cgGraph(3000)
		for i := range 1000 {
			cgLink(g, i, i+1) // nodes 1 to 999 have two links, 0 and 1000 one
		}
		got := group(t, g)
		if !got.Truncated || len(got.Nodes) != 1000 || got.Size != 3000 {
			t.Fatalf("Truncated = %v, %d of %d members", got.Truncated, len(got.Nodes), got.Size)
		}
		if got.Nodes[0] != 1 || got.Nodes[999] != 0 || slices.Contains(got.Nodes, 1000) {
			t.Errorf("the members kept run from %d to %d", got.Nodes[0], got.Nodes[999])
		}
		if len(got.Links) != 999 { // the link to the node that is cut away is gone
			t.Errorf("%d links, want 999", len(got.Links))
		}
		if cap(got.Nodes) >= 3000 {
			t.Errorf("the cut list holds %d", cap(got.Nodes))
		}
	})

	t.Run("links among the members", func(t *testing.T) {
		g := cgGraph(1000)
		for i := range 1000 {
			for j := 1; j <= 6 && i+j < 1000; j++ {
				cgLink(g, i, i+j)
			}
		}
		if got := group(t, g); !got.Truncated || len(got.Links) != 5000 || len(got.Nodes) != 1000 {
			t.Errorf("Truncated = %v, %d links of %d nodes", got.Truncated, len(got.Links), len(got.Nodes))
		}
	})

	t.Run("linked groups", func(t *testing.T) {
		sizes := cgOnes(502)
		sizes[501] = 2
		g := cgGraph(sizes...)
		for i := 1; i <= 501; i++ {
			cgLink(g, 0, i)
		}
		cgLink(g, 0, 502)
		got := group(t, g)
		if !got.Truncated || len(got.Linked) != 500 {
			t.Fatalf("Truncated = %v, %d linked groups", got.Truncated, len(got.Linked))
		}
		if want := (codegraph.GroupLink{A: 0, B: 501, Links: 2}); got.Linked[0] != want {
			t.Errorf("the first linked group = %v, want %v", got.Linked[0], want)
		}
		g.Links = g.Links[:500]
		if got := group(t, g); got.Truncated || len(got.Linked) != 500 {
			t.Errorf("at the limit: Truncated = %v, %d linked groups", got.Truncated, len(got.Linked))
		}
	})

	t.Run("a node's links", func(t *testing.T) {
		g := cgGraph(251)
		for i := 1; i <= 250; i++ {
			cgLink(g, 0, i)
		}
		f := newCGFixture(t)
		id := f.another(cgEncode(t, g))
		_, got, err := f.svc.Node(ctx, f.admin, id, "n000000")
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Links) != 200 || got.Total != 250 {
			t.Errorf("%d links of %d, want 200 of 250", len(got.Links), got.Total)
		}
		if cap(got.Links) >= 250 {
			t.Errorf("the cut list holds %d", cap(got.Links))
		}
	})
}
