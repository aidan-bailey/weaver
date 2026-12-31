package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/codegraph"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs/gitmirror"
)

// A graph can be made to be large by code that broke into the extractor, so nothing here assumes
// the size of a real one.

// How much one answer holds. A cut list is the front of one that is in order of what matters.
const (
	codeGraphMaxRelations    = 50
	codeGraphMaxGroups       = 2000  // the largest
	codeGraphMaxGroupPairs   = 20000 // between the groups sent, those with the most links
	codeGraphMaxMembers      = 1000  // the most linked
	codeGraphMaxMemberLinks  = 5000  // among the members sent
	codeGraphMaxLinkedGroups = 500   // those with the most links
	codeGraphMaxNodeLinks    = 200
	codeGraphTopMembers      = 3
)

// How much a caller may ask.
const (
	codeGraphMaxQuery     = 500 // characters of a question or a name
	codeGraphDefaultNodes = 30  // of a question's answer
	codeGraphMaxNodes     = 100
)

// How much the API holds and does at once: it has 512 MB.
const (
	codeGraphCachedGraphs = 4
	// Of stored text. A graph takes eight times its text while it is decoded, and nearly four
	// times once it is.
	codeGraphCachedText = 48 << 20
	// Answers worked out at once. A route search takes 33 bytes a node, and seconds on a graph
	// made for it.
	codeGraphAnswersAtATime = 2
)

// Why there is no answer. The keys are translated as errors.<key>, so never rename one.
const (
	codeGraphOff           = "code_graph_off"
	codeGraphNotReady      = "code_graph_not_ready"
	codeGraphNameNotFound  = "code_graph_name_not_found"
	codeGraphNameAmbiguous = "code_graph_name_ambiguous"
	codeGraphQueryInvalid  = "code_graph_query_invalid"
)

// The state of a repository that has no graph yet, as the state param of code_graph_not_ready.
const (
	codeGraphWaiting  = "waiting"
	codeGraphBuilding = "building"
)

// codeGraphFailures is the English text of each reason a build can fail for, equal to errors.<key>
// in web/src/i18n/en.json.
var codeGraphFailures = map[string]string{
	model.CodeGraphErrExtractorMissing: "graphify, which builds code graphs, is not installed where Weaver's worker runs.",
	model.CodeGraphErrExtractorBlocked: "Weaver's worker may not start graphify in a directory of its own. Its container must run as root, with Docker's default capabilities and without an init process.",
	model.CodeGraphErrExtractorVersion: "The graphify installed where Weaver's worker runs is not the version this Weaver needs.",
	model.CodeGraphErrTimeout:          "Building the code graph took too long.",
	model.CodeGraphErrTooLarge:         "This repository has too much code to map: more than 20,000 files or 200 MB, or more functions and links than a graph can hold.",
	model.CodeGraphErrExtractFailed:    "Weaver could not build the code graph. The worker's log has the reason.",
}

// codeGraphFailureKey is the key a stored failure is answered with: a worker newer or older than
// this API can store one it does not know.
func codeGraphFailureKey(key string) string {
	if _, known := codeGraphFailures[key]; known {
		return key
	}
	return model.CodeGraphErrExtractFailed
}

// CodeGraphFailureText is the English text of a failure key.
func CodeGraphFailureText(key string) string { return codeGraphFailures[codeGraphFailureKey(key)] }

// CodeGraphStore reads the stored code graphs (*repository.CodeGraphRepository).
type CodeGraphStore interface {
	State(ctx context.Context, id uuid.UUID) (*model.CodeGraphState, error)
	Stored(ctx context.Context, id uuid.UUID) (*model.CodeGraphStored, error)
}

// CodeGraphAt is what an answer was read from.
type CodeGraphAt struct {
	Index              *codegraph.Index
	Commit, HeadCommit string // the graph's, and the mirror's
	BuiltAt            time.Time
	Files, FilesRead   int    // the source files of the commit, and those the graph has
	LastError          string // the key of a newer build's failure; "" otherwise
}

// Behind says that the mirror has moved on from the commit the graph was built from.
func (a *CodeGraphAt) Behind() bool { return a.Commit != a.HeadCommit }

// The parts of an answer. Nodes and groups are indexes into the graph of CodeGraphAt, and links
// into its Links.

// CodeGraphOutline is a graph as a whole, with its lists cut.
type CodeGraphOutline struct {
	// GroupLinks holds pairs of the groups in Groups only.
	codegraph.Outline
	// Groups are the graph's first, its largest, so a group's place here is its index.
	Groups     []CodeGraphGroupSize
	GroupCount int // how many the graph has
	Truncated  bool
}

// CodeGraphGroupSize is a group, its size and its most linked members.
type CodeGraphGroupSize struct {
	Group, Size int
	Top         []int
}

// CodeGraphGroup is one group.
type CodeGraphGroup struct {
	Group, Size int
	Nodes       []int                 // its members, the most linked first
	Links       []int                 // among Nodes
	Linked      []codegraph.GroupLink // with other groups, the most linked first
	Truncated   bool
}

// CodeGraphPaths is the nodes that two names fit, and the routes between them.
type CodeGraphPaths struct {
	From, To []int
	Routes   []codegraph.Route
}

// CodeGraphNode is one node and its links, either way.
type CodeGraphNode struct {
	Node  int
	Links []codegraph.Neighbour
	Total int // the links it has
}

// CodeGraphService answers questions about the stored code graphs of repositories. It reads a
// graph when it is first asked for, one at a time, keeps the last few decoded, and works out a
// few answers at a time.
type CodeGraphService struct {
	code  *RepoCodeService
	store CodeGraphStore
	cache codeGraphCache
	// loading is held by the one request that reads and decodes a graph.
	loading chan struct{}
	// answering is held while an answer is worked out, and never while a graph is waited for.
	answering chan struct{}
}

// NewCodeGraphService creates a CodeGraphService. code decides who may read a repository and
// whether its mirror is ready.
func NewCodeGraphService(code *RepoCodeService, store CodeGraphStore) *CodeGraphService {
	return &CodeGraphService{
		code:      code,
		store:     store,
		cache:     codeGraphCache{maxText: codeGraphCachedText},
		loading:   make(chan struct{}, 1),
		answering: make(chan struct{}, codeGraphAnswersAtATime),
	}
}

// Outline gives the graph as a whole.
func (s *CodeGraphService) Outline(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID) (*CodeGraphAt, *CodeGraphOutline, error) {
	target, err := s.check(ctx, info, repoID)
	if err != nil {
		return nil, nil, err
	}
	var out *CodeGraphOutline
	at, err := s.answer(ctx, target, func(x *codegraph.Index) error {
		out = codeGraphOutline(x)
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return at, out, nil
}

// Group gives one group, by its ID, its "name · place" or its name.
func (s *CodeGraphService) Group(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, name string) (*CodeGraphAt, *CodeGraphGroup, error) {
	target, err := s.check(ctx, info, repoID)
	if err != nil {
		return nil, nil, err
	}
	name, err = codeGraphText(name)
	if err != nil {
		return nil, nil, err
	}
	var out *CodeGraphGroup
	at, err := s.answer(ctx, target, func(x *codegraph.Index) error {
		group, err := x.FindGroup(name)
		if err != nil {
			return codeGraphNameError(err)
		}
		out = codeGraphGroup(x, group)
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return at, out, nil
}

// Search answers a question with at most limit nodes, codeGraphDefaultNodes when limit is below 1
// (see codegraph.Index.Search for expand).
func (s *CodeGraphService) Search(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, question string, limit int, expand bool) (*CodeGraphAt, codegraph.Answer, error) {
	target, err := s.check(ctx, info, repoID)
	if err != nil {
		return nil, codegraph.Answer{}, err
	}
	question, err = codeGraphText(question)
	if err != nil {
		return nil, codegraph.Answer{}, err
	}
	if limit < 1 {
		limit = codeGraphDefaultNodes
	}
	limit = min(limit, codeGraphMaxNodes)
	var out codegraph.Answer
	at, err := s.answer(ctx, target, func(x *codegraph.Index) error {
		out = x.Search(question, limit, expand)
		return nil
	})
	if err != nil {
		return nil, codegraph.Answer{}, err
	}
	return at, out, nil
}

// Paths gives routes from what one name fits to what another does (see codegraph.Index.Find).
func (s *CodeGraphService) Paths(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, from, to string) (*CodeGraphAt, *CodeGraphPaths, error) {
	target, err := s.check(ctx, info, repoID)
	if err != nil {
		return nil, nil, err
	}
	// Both names are checked before either is looked for.
	if from, err = codeGraphText(from); err != nil {
		return nil, nil, err
	}
	if to, err = codeGraphText(to); err != nil {
		return nil, nil, err
	}
	out := &CodeGraphPaths{}
	at, err := s.answer(ctx, target, func(x *codegraph.Index) error {
		var err error
		if out.From, err = x.Find(from); err != nil {
			return codeGraphNameError(err)
		}
		if out.To, err = x.Find(to); err != nil {
			return codeGraphNameError(err)
		}
		out.Routes = x.Routes(out.From, out.To)
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return at, out, nil
}

// Node gives one node, by its ID, and its links.
func (s *CodeGraphService) Node(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, id string) (*CodeGraphAt, *CodeGraphNode, error) {
	target, err := s.check(ctx, info, repoID)
	if err != nil {
		return nil, nil, err
	}
	if id, err = codeGraphText(id); err != nil {
		return nil, nil, err
	}
	var out *CodeGraphNode
	at, err := s.answer(ctx, target, func(x *codegraph.Index) error {
		node, ok := x.ByID(id)
		if !ok {
			return codeGraphNameError(&codegraph.NotFoundError{Name: id})
		}
		links := x.Neighbours(node)
		out = &CodeGraphNode{Node: node, Links: codeGraphFront(links, codeGraphMaxNodeLinks), Total: len(links)}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return at, out, nil
}

// codeGraphFront is at most n of a list's first. A list that is cut is copied, so that the answer
// does not keep the whole of it in memory while it is sent.
func codeGraphFront[T any](list []T, n int) []T {
	if len(list) <= n {
		return list
	}
	return slices.Clone(list[:n])
}

func codeGraphOutline(x *codegraph.Index) *CodeGraphOutline {
	g, o := x.Graph(), x.Outline()
	sent := min(len(g.Groups), codeGraphMaxGroups)
	out := &CodeGraphOutline{
		Outline:    o,
		Groups:     make([]CodeGraphGroupSize, sent),
		GroupCount: len(g.Groups),
		Truncated:  sent < len(g.Groups) || len(o.Relations) > codeGraphMaxRelations,
	}
	out.Relations = codeGraphFront(o.Relations, codeGraphMaxRelations)
	for i := range out.Groups {
		members := x.Members(i)
		out.Groups[i] = CodeGraphGroupSize{Group: i, Size: len(members), Top: codeGraphFront(members, codeGraphTopMembers)}
	}
	pairs := make([]codegraph.GroupLink, 0, min(len(o.GroupLinks), codeGraphMaxGroupPairs))
	for _, pair := range o.GroupLinks {
		if pair.B >= sent { // A is the lower
			out.Truncated = true
			continue
		}
		if len(pairs) == codeGraphMaxGroupPairs {
			out.Truncated = true
			break
		}
		pairs = append(pairs, pair)
	}
	out.GroupLinks = pairs
	return out
}

func codeGraphGroup(x *codegraph.Index, group int) *CodeGraphGroup {
	members, linked := x.Members(group), x.GroupLinks(group)
	nodes := codeGraphFront(members, codeGraphMaxMembers)
	links := x.LinksAmong(nodes)
	return &CodeGraphGroup{
		Group:  group,
		Size:   len(members),
		Nodes:  nodes,
		Links:  codeGraphFront(links, codeGraphMaxMemberLinks),
		Linked: codeGraphFront(linked, codeGraphMaxLinkedGroups),
		Truncated: len(members) > codeGraphMaxMembers || len(links) > codeGraphMaxMemberLinks ||
			len(linked) > codeGraphMaxLinkedGroups,
	}
}

// codeGraphText is a question or a name as it is looked for.
func codeGraphText(text string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" || !utf8.ValidString(text) || utf8.RuneCountInString(text) > codeGraphMaxQuery {
		return "", model.NewKeyedError(model.ErrValidation, codeGraphQueryInvalid,
			"Give a question or a name of at most 500 characters.", nil)
	}
	return text, nil
}

// codeGraphNameError says why a name found nothing to answer from.
func codeGraphNameError(err error) error {
	var none *codegraph.NotFoundError
	if errors.As(err, &none) {
		return model.NewKeyedError(model.ErrNotFound, codeGraphNameNotFound,
			"Nothing in the code graph is called "+none.Name+".", map[string]string{"name": none.Name})
	}
	var many *codegraph.AmbiguousError
	if errors.As(err, &many) {
		candidates := strings.Join(many.Candidates, ", ")
		return model.NewKeyedError(model.ErrConflict, codeGraphNameAmbiguous,
			many.Name+" fits too many things in the code graph. Some of them: "+candidates,
			map[string]string{"name": many.Name, "candidates": candidates})
	}
	return fmt.Errorf("finding a name in the code graph: %w", err)
}

func errCodeGraphNotReady(state string) error {
	return model.NewKeyedError(model.ErrConflict, codeGraphNotReady,
		"The code graph is being built. Try again in a minute.", map[string]string{"state": state})
}

// codeGraphTarget is a repository that has a graph the caller may ask.
type codeGraphTarget struct {
	repoID uuid.UUID
	name   string // the repository's short name, which questions leave out
	state  *model.CodeGraphState
}

// check refuses a request that no graph may answer. The order of the checks is what a caller
// learns: nothing about a repository it may not read.
func (s *CodeGraphService) check(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID) (*codeGraphTarget, error) {
	repo, err := s.code.visibleRepo(ctx, info, repoID)
	if err != nil {
		return nil, err
	}
	if _, err := s.code.mirrorReady(ctx, repoID); err != nil {
		return nil, err
	}
	state, err := s.state(ctx, repoID)
	if err != nil {
		return nil, err
	}
	switch {
	case state.HeadCommit == "": // an empty repository, answered as the Code tab answers one
		return nil, mapRepoCodeError(gitmirror.ErrRefNotFound)
	case !repo.CodeGraph:
		return nil, model.NewKeyedError(model.ErrConflict, codeGraphOff,
			"The code graph is off for this repository. A system administrator can turn it on.", nil)
	case codeGraphReadable(state):
		return &codeGraphTarget{repoID: repoID, name: codeGraphRepoName(repo), state: state}, nil
	case state.Building:
		return nil, errCodeGraphNotReady(codeGraphBuilding)
	case state.ErrorKey != "" && state.ErrorCommit == state.HeadCommit:
		key := codeGraphFailureKey(state.ErrorKey)
		return nil, model.NewKeyedError(model.ErrConflict, key, CodeGraphFailureText(key), nil)
	default:
		return nil, errCodeGraphNotReady(codeGraphWaiting)
	}
}

func (s *CodeGraphService) state(ctx context.Context, repoID uuid.UUID) (*model.CodeGraphState, error) {
	state, err := s.store.State(ctx, repoID)
	if err != nil {
		return nil, fmt.Errorf("reading the code graph's state of repository %s: %w", repoID, err)
	}
	return state, nil
}

// codeGraphReadable says that there is a graph, in the form this version reads.
func codeGraphReadable(state *model.CodeGraphState) bool {
	return state.Commit != "" && state.FormatVersion == codegraph.FormatVersion
}

// stateNow reads the state again after a wait, in which the graph may have gone.
func (s *CodeGraphService) stateNow(ctx context.Context, repoID uuid.UUID) (*model.CodeGraphState, error) {
	state, err := s.state(ctx, repoID)
	if err != nil {
		return nil, err
	}
	if !codeGraphReadable(state) {
		return nil, errCodeGraphNotReady(codeGraphWaiting)
	}
	return state, nil
}

// codeGraphRepoName is what follows the last "/" of the repository's full name, or its name where
// there is none.
func codeGraphRepoName(repo *model.SourceRepo) string {
	if repo.FullName != nil {
		if slash := strings.LastIndexByte(*repo.FullName, '/'); slash >= 0 {
			return (*repo.FullName)[slash+1:]
		}
	}
	return repo.Name
}

// answer runs work over the target's graph as one of the answers worked out at a time, and says
// what it was read from. Everything that walks a graph is work.
func (s *CodeGraphService) answer(ctx context.Context, target *codeGraphTarget, work func(*codegraph.Index) error) (*CodeGraphAt, error) {
	graph, state, err := s.enter(ctx, target)
	if err != nil {
		return nil, err
	}
	defer func() { <-s.answering }()
	if err := work(graph.index); err != nil {
		return nil, err
	}
	at := &CodeGraphAt{
		Index: graph.index, Commit: graph.commit, BuiltAt: graph.builtAt, Files: graph.files, FilesRead: graph.filesRead,
		HeadCommit: state.HeadCommit,
	}
	if at.Behind() && state.ErrorKey != "" && state.ErrorCommit == state.HeadCommit {
		at.LastError = codeGraphFailureKey(state.ErrorKey)
	}
	return at, nil
}

// enter gives the target's graph together with a place among the answers, which the caller gives
// back, and the state as last read, which is never older than the graph. No place is held while a
// graph is waited for or loaded, so a load blocks no cached graph. A graph is taken from the cache
// only if it was built when the state says, not if it is newer: built_at goes back with the
// database's clock and with a restored database.
func (s *CodeGraphService) enter(ctx context.Context, target *codeGraphTarget) (*codeGraph, *model.CodeGraphState, error) {
	if err := takeCodeGraphPlace(ctx, s.answering); err != nil {
		return nil, nil, err
	}
	if graph := s.cache.get(target.repoID, target.state.BuiltAt); graph != nil {
		return graph, target.state, nil
	}
	<-s.answering

	if err := takeCodeGraphPlace(ctx, s.loading); err != nil {
		return nil, nil, err
	}
	// The turn to load is kept until the place is taken, so that of the graphs that have left the
	// cache at most one is held by a request that waits.
	defer func() { <-s.loading }()
	state, err := s.stateNow(ctx, target.repoID)
	if err != nil {
		return nil, nil, err
	}
	// Who had the turn before may have loaded it.
	graph := s.cache.get(target.repoID, state.BuiltAt)
	if graph == nil {
		if graph, err = s.load(ctx, target); err != nil {
			return nil, nil, err
		}
		if !graph.builtAt.Equal(state.BuiltAt) { // a build landed between the two reads
			if state, err = s.stateNow(ctx, target.repoID); err != nil {
				return nil, nil, err
			}
		}
	}
	if err := takeCodeGraphPlace(ctx, s.answering); err != nil {
		return nil, nil, err
	}
	return graph, state, nil
}

// takeCodeGraphPlace waits for a place in the channel, or for the request's end.
func takeCodeGraphPlace(ctx context.Context, places chan<- struct{}) error {
	select {
	case places <- struct{}{}:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("waiting to read the code graph: %w", ctx.Err())
	}
}

// load reads the repository's graph, decodes it and caches it. The caller holds the turn to load.
func (s *CodeGraphService) load(ctx context.Context, target *codeGraphTarget) (*codeGraph, error) {
	stored, err := s.store.Stored(ctx, target.repoID)
	if errors.Is(err, model.ErrNotFound) { // it went since the state was read
		return nil, errCodeGraphNotReady(codeGraphWaiting)
	}
	if err != nil {
		return nil, fmt.Errorf("reading the code graph of repository %s: %w", target.repoID, err)
	}
	if stored.FormatVersion != codegraph.FormatVersion { // another version's worker wrote since
		return nil, errCodeGraphNotReady(codeGraphWaiting)
	}
	size := codegraph.StoredText(stored.Data)
	// Before decoding, which is what takes the most memory.
	s.cache.makeRoom(target.repoID, size)
	g, err := codegraph.Decode(stored.Data)
	if err != nil {
		return nil, fmt.Errorf("the code graph of repository %s: %w", target.repoID, err)
	}
	graph := &codeGraph{
		repoID: target.repoID, builtAt: stored.BuiltAt, commit: stored.Commit,
		files: stored.Files, filesRead: stored.FilesRead, size: size,
		index: codegraph.NewIndex(g, target.name),
	}
	s.cache.add(graph)
	return graph, nil
}

// codeGraph is a repository's graph, decoded. It is not changed once it is made.
type codeGraph struct {
	repoID           uuid.UUID
	builtAt          time.Time
	index            *codegraph.Index
	commit           string
	files, filesRead int
	size             int // bytes of its stored text
}

// codeGraphCache keeps the graphs used last: at most codeGraphCachedGraphs of them, one of a
// repository, of at most maxText bytes of stored text in all, unless one alone is larger. Its lock
// is held for no longer than it takes to look through them.
type codeGraphCache struct {
	mu      sync.Mutex
	graphs  []*codeGraph // the one used last first
	maxText int
}

// get gives the repository's graph if it was built at builtAt, or nil.
func (c *codeGraphCache) get(repoID uuid.UUID, builtAt time.Time) *codeGraph {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, graph := range c.graphs {
		if graph.repoID == repoID && graph.builtAt.Equal(builtAt) {
			copy(c.graphs[1:i+1], c.graphs[:i])
			c.graphs[0] = graph
			return graph
		}
	}
	return nil
}

// makeRoom drops the repository's graph, and then those used longest ago until one of size fits.
func (c *codeGraphCache) makeRoom(repoID uuid.UUID, size int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.graphs = slices.DeleteFunc(c.graphs, func(graph *codeGraph) bool { return graph.repoID == repoID })
	text := size
	for _, graph := range c.graphs {
		text += graph.size
	}
	for n := len(c.graphs); n > 0 && (n >= codeGraphCachedGraphs || text > c.maxText); n-- {
		text -= c.graphs[n-1].size
		c.graphs = slices.Delete(c.graphs, n-1, n) // which clears the slot, so the graph is freed
	}
}

// add keeps a graph that room was made for.
func (c *codeGraphCache) add(graph *codeGraph) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.graphs = slices.Insert(c.graphs, 0, graph)
}
