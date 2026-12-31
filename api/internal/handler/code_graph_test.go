package handler

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/codegraph"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// The handler is tested over the real service, so that an answer's JSON is what a graph gives.
// These are the service's collaborators: one repository, mirrored, with its graph.
type cgBackend struct {
	repo     *model.SourceRepo
	mirrored bool
	member   bool // whether a plain user reaches the repository
	state    model.CodeGraphState
	stored   model.CodeGraphStored
}

func (b *cgBackend) GetByID(context.Context, uuid.UUID) (*model.SourceRepo, error) {
	return b.repo, nil
}

func (b *cgBackend) GetByNamespaceAndUser(context.Context, uuid.UUID, uuid.UUID) (*model.NamespaceMember, error) {
	if !b.member {
		return nil, model.ErrNotFound
	}
	return &model.NamespaceMember{Role: model.NamespaceRoleOwner}, nil
}

func (b *cgBackend) UserHasProjectAccess(context.Context, uuid.UUID, uuid.UUID) (bool, error) {
	return false, nil
}

func (b *cgBackend) Statuses(_ context.Context, ids []uuid.UUID) (map[uuid.UUID]model.SourceRepoMirror, error) {
	if !b.mirrored {
		return nil, nil
	}
	synced := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	return map[uuid.UUID]model.SourceRepoMirror{ids[0]: {Status: model.MirrorStatusOK, LastSyncedAt: &synced}}, nil
}

// cgMirror is a mirror that exists; the code graph reads nothing from it.
type cgMirror struct{ service.RepoCodeReader }

func (cgMirror) Exists(uuid.UUID) bool { return true }

func (b *cgBackend) State(ctx context.Context, _ uuid.UUID) (*model.CodeGraphState, error) {
	if err := ctx.Err(); err != nil { // as the database answers a request that ended
		return nil, err
	}
	state := b.state
	return &state, nil
}

func (b *cgBackend) Stored(context.Context, uuid.UUID) (*model.CodeGraphStored, error) {
	stored := b.stored
	return &stored, nil
}

const (
	cgCommit = "c000000000000000000000000000000000000001"
	cgHead   = "c000000000000000000000000000000000000002"
)

// cgSampleGraph is the codegraph package's sample repository, read.
func cgSampleGraph(t *testing.T) *codegraph.Graph {
	t.Helper()
	const dir = "../codegraph/testdata/sample"
	recorded, err := os.ReadFile(dir + ".graph.json")
	if err != nil {
		t.Fatal(err)
	}
	code := os.DirFS(dir)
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
	return g
}

// cgServer serves the five routes, wired as the router wires them.
type cgServer struct {
	backend *cgBackend
	graph   *codegraph.Graph
	info    *model.AuthInfo
	router  chi.Router
	id      uuid.UUID
}

func newCGServer(t *testing.T, g *codegraph.Graph) *cgServer {
	t.Helper()
	slices.SortFunc(g.Links, func(a, b codegraph.Link) int {
		return cmp.Or(cmp.Compare(a.From, b.From), cmp.Compare(a.To, b.To))
	})
	data, err := g.Encode()
	if err != nil {
		t.Fatal(err)
	}
	fullName := "acme/shop"
	builtAt := time.Date(2026, 12, 30, 12, 30, 45, 0, time.FixedZone("x", 2*3600))
	s := &cgServer{
		graph: g,
		id:    uuid.New(),
		info:  &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser},
		backend: &cgBackend{
			repo:     &model.SourceRepo{NamespaceID: uuid.New(), Name: "shop", FullName: &fullName, CodeGraph: true},
			mirrored: true,
			member:   true,
			state: model.CodeGraphState{
				HeadCommit: cgCommit, Commit: cgCommit, BuiltAt: builtAt, FormatVersion: codegraph.FormatVersion,
			},
			stored: model.CodeGraphStored{
				CodeGraphBuild: model.CodeGraphBuild{
					Commit: cgCommit, FormatVersion: codegraph.FormatVersion, Files: 10, FilesRead: 9, Data: data,
				},
				BuiltAt: builtAt,
			},
		},
	}
	code := service.NewRepoCodeService(service.RepoCodeDeps{
		Repos: s.backend, NamespaceMembers: s.backend, ProjectAccess: s.backend, Mirrors: s.backend, Reader: cgMirror{},
	})
	h := NewCodeGraphHandler(service.NewCodeGraphService(code, s.backend))
	s.router = chi.NewRouter()
	s.router.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(model.ContextWithAuthInfo(r.Context(), s.info)))
		})
	})
	s.router.Route("/api/v1/"+PathRepositories+"/{repoId}", func(r chi.Router) {
		r.Get("/graph", h.Outline)
		r.Get("/graph/group", h.Group)
		r.Get("/graph/search", h.Search)
		r.Get("/graph/paths", h.Paths)
		r.Get("/graph/node", h.Node)
	})
	return s
}

// get asks a route, which is the path after the repository, with its query.
func (s *cgServer) get(route string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, repoCodeURL(s.id, route), nil))
	return w
}

// cgRoute writes a route with its query, escaped.
func cgRoute(path string, query ...string) string {
	values := url.Values{}
	for i := 0; i+1 < len(query); i += 2 {
		values.Set(query[i], query[i+1])
	}
	return path + "?" + values.Encode()
}

// The shapes of the answers, as the clients declare them.
type (
	cgMetaBody struct {
		Commit     string             `json:"commit"`
		BuiltAt    string             `json:"built_at"`
		HeadCommit string             `json:"head_commit"`
		Behind     bool               `json:"behind"`
		Files      int                `json:"files"`
		FilesRead  int                `json:"files_read"`
		LastError  *map[string]string `json:"last_error"`
	}
	cgRefBody struct {
		ID    string `json:"id"`
		Name  string `json:"name"`
		Place string `json:"place"`
	}
	cgNodeBody struct {
		ID      string     `json:"id"`
		Name    string     `json:"name"`
		Path    string     `json:"path"`
		Line    int        `json:"line"`
		Kind    string     `json:"kind"`
		Links   int        `json:"links"`
		Comment string     `json:"comment"`
		Group   *cgRefBody `json:"group"`
	}
	cgLinkBody struct {
		From     int    `json:"from"`
		To       int    `json:"to"`
		Relation string `json:"relation"`
		Guess    bool   `json:"guess"`
	}
	cgOutlineBody struct {
		cgMetaBody
		Counts struct {
			Files       int `json:"files"`
			Functions   int `json:"functions"`
			Definitions int `json:"definitions"`
			Links       int `json:"links"`
			Guesses     int `json:"guesses"`
			Groups      int `json:"groups"`
			Relations   []struct {
				Relation string `json:"relation"`
				Links    int    `json:"links"`
				Guesses  int    `json:"guesses"`
			} `json:"relations"`
		} `json:"counts"`
		Groups []struct {
			cgRefBody
			Size int      `json:"size"`
			Top  []string `json:"top"`
		} `json:"groups"`
		GroupLinks [][3]int     `json:"group_links"`
		MostLinked []cgNodeBody `json:"most_linked"`
		Truncated  bool         `json:"truncated"`
	}
	cgGroupBody struct {
		cgMetaBody
		Group struct {
			cgRefBody
			Size int `json:"size"`
		} `json:"group"`
		Nodes        []cgNodeBody `json:"nodes"`
		Links        []cgLinkBody `json:"links"`
		LinkedGroups []struct {
			cgRefBody
			Links int `json:"links"`
		} `json:"linked_groups"`
		Truncated bool `json:"truncated"`
	}
	cgSearchBody struct {
		cgMetaBody
		Nodes   []cgNodeBody `json:"nodes"`
		Links   []cgLinkBody `json:"links"`
		Matched int          `json:"matched"`
		Unknown []string     `json:"unknown"`
	}
	cgPathsBody struct {
		cgMetaBody
		Nodes  []cgNodeBody `json:"nodes"`
		From   []int        `json:"from"`
		To     []int        `json:"to"`
		Routes []struct {
			Nodes []int        `json:"nodes"`
			Links []cgLinkBody `json:"links"`
		} `json:"routes"`
	}
	cgNodeLinksBody struct {
		cgMetaBody
		Node  cgNodeBody `json:"node"`
		Links []struct {
			Node     cgNodeBody `json:"node"`
			Relation string     `json:"relation"`
			Guess    bool       `json:"guess"`
			Out      bool       `json:"out"`
		} `json:"links"`
		Total int `json:"total"`
	}
)

var cgMetaKeys = []string{"behind", "built_at", "commit", "files", "files_read", "head_commit", "last_error"}

// cgDecode reads a 200 answer into its shape, and checks that its data has these keys beside the
// meta ones, no other key anywhere that the shape does not have, and null nowhere but last_error.
func cgDecode[T any](t *testing.T, w *httptest.ResponseRecorder, keys ...string) T {
	t.Helper()
	var body T
	data := repoCodeData(t, w)
	want := slices.Sorted(slices.Values(append(keys, cgMetaKeys...)))
	if got := slices.Sorted(maps.Keys(data)); !slices.Equal(got, want) {
		t.Errorf("data has %q, want %q", got, want)
	}
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		t.Fatalf("decoding %s: %v", raw, err)
	}
	if strings.Contains(strings.Replace(w.Body.String(), `"last_error":null`, "", 1), "null") {
		t.Errorf("null in %s", w.Body)
	}
	return body
}

// cgKeys is the keys of one object of an answer's data.
func cgKeys(t *testing.T, w *httptest.ResponseRecorder, find func(data map[string]any) any) []string {
	t.Helper()
	object, ok := find(repoCodeData(t, w)).(map[string]any)
	if !ok {
		t.Fatalf("no object there in %s", w.Body)
	}
	return slices.Sorted(maps.Keys(object))
}

func first(field string) func(map[string]any) any {
	return func(data map[string]any) any { return data[field].([]any)[0] }
}

func cgNames(nodes []cgNodeBody) []string {
	names := make([]string, len(nodes))
	for i, n := range nodes {
		names[i] = n.Name
	}
	return names
}

func cgPrinted(t *testing.T, nodes []cgNodeBody, links []cgLinkBody) []string {
	t.Helper()
	out := make([]string, len(links))
	for i, l := range links {
		if l.From < 0 || l.From >= len(nodes) || l.To < 0 || l.To >= len(nodes) {
			t.Fatalf("link %+v is between places that %d nodes do not have", l, len(nodes))
		}
		out[i] = nodes[l.From].Name + " -" + l.Relation + "> " + nodes[l.To].Name
	}
	return out
}

func (s *cgServer) node(t *testing.T, name string) codegraph.Node {
	t.Helper()
	for _, n := range s.graph.Nodes {
		if n.Name == name {
			return n
		}
	}
	t.Fatalf("no node is named %q", name)
	return codegraph.Node{}
}

func (s *cgServer) degree(n codegraph.Node) int {
	degree := 0
	for _, l := range s.graph.Links {
		for _, end := range []int{l.From, l.To} {
			if s.graph.Nodes[end].ID == n.ID {
				degree++
			}
		}
	}
	return degree
}

var cgNodeKeys = []string{"id", "kind", "line", "links", "name", "path"}

func cgWith(keys []string, more ...string) []string {
	return slices.Sorted(slices.Values(append(slices.Clone(keys), more...)))
}

func TestCodeGraphHandler_Outline(t *testing.T) {
	s := newCGServer(t, cgSampleGraph(t))
	w := s.get("graph")
	got := cgDecode[cgOutlineBody](t, w, "counts", "groups", "group_links", "most_linked", "truncated")

	meta := cgMetaBody{Commit: cgCommit, BuiltAt: "2026-12-30T10:30:45Z", HeadCommit: cgCommit, Files: 10, FilesRead: 9}
	if got.cgMetaBody != meta {
		t.Errorf("meta = %+v, want %+v", got.cgMetaBody, meta)
	}
	c := got.Counts
	if c.Files != 9 || c.Functions != 21 || c.Definitions != 13 || c.Links != 66 || c.Guesses != 7 || c.Groups != 11 || got.Truncated {
		t.Errorf("counts = %+v, truncated %v", c, got.Truncated)
	}
	relations := fmt.Sprint(c.Relations[:4])
	if want := "[{contains 23 0} {references 14 0} {calls 11 4} {method 11 0}]"; len(c.Relations) != 9 || relations != want {
		t.Errorf("%d relations, the first %s, want 9, %s", len(c.Relations), relations, want)
	}

	groups := make([]string, len(got.Groups))
	for i, g := range got.Groups {
		groups[i] = fmt.Sprintf("%s · %s (%d)", g.Name, g.Place, g.Size)
		if g.ID != s.graph.Groups[i].ID || len(g.Top) != min(3, g.Size) {
			t.Errorf("group %d: id %q, %d top of %d", i, g.ID, len(g.Top), g.Size)
		}
	}
	wantGroups := []string{
		"PaperSender · internal/service (8)", "OrderService · internal/service (7)", "fetchOrders() · web/src/api (6)",
		"Order · internal/store (5)", "main() · cmd/shop (4)", "OrderHandler · internal/api (3)", "orders · internal/store (3)",
		"daily_report() · tools (3)", "OrderService.Place() · internal/service (2)",
		"OrderHandler.ServeHTTP() · internal/api (1)", "EmailSender.Send() · internal/service (1)",
	}
	if !slices.Equal(groups, wantGroups) {
		t.Errorf("groups = %q, want %q", groups, wantGroups)
	}
	// The three most linked members, which the group's own route lists first.
	members := cgDecode[cgGroupBody](t, s.get(cgRoute("graph/group", "name", got.Groups[0].ID)),
		"group", "nodes", "links", "linked_groups", "truncated")
	if top := cgNames(members.Nodes[:3]); !slices.Equal(got.Groups[0].Top, top) {
		t.Errorf("top = %q, want %q", got.Groups[0].Top, top)
	}

	if len(got.GroupLinks) != 11 || got.GroupLinks[0][2] != 4 {
		t.Fatalf("group links = %v", got.GroupLinks)
	}
	a, b := got.Groups[got.GroupLinks[0][0]].Name, got.Groups[got.GroupLinks[0][1]].Name
	if pair := []string{a, b}; !slices.Equal(pair, []string{"OrderService", "OrderService.Place()"}) {
		t.Errorf("the strongest pair is %q", pair)
	}

	most := []string{"OrderService", "Order", "OrderService.Place()", "OrderStore", "OrderRepository"}
	if len(got.MostLinked) != 20 || !slices.Equal(cgNames(got.MostLinked[:5]), most) {
		t.Errorf("most linked = %q", cgNames(got.MostLinked))
	}
	top := got.MostLinked[2]
	place := s.node(t, "OrderService.Place()")
	ref := s.graph.Groups[place.Group]
	wantNode := cgNodeBody{
		ID: place.ID, Name: place.Name, Path: "internal/service/orders.go", Line: place.Line, Kind: "function",
		Links: s.degree(place), Group: &cgRefBody{ID: ref.ID, Name: ref.Name, Place: ref.Place},
	}
	if !reflect.DeepEqual(top, wantNode) {
		t.Errorf("node = %+v %+v, want %+v %+v", top, top.Group, wantNode, wantNode.Group)
	}
	if keys := cgKeys(t, w, first("most_linked")); !slices.Equal(keys, cgWith(cgNodeKeys, "group")) {
		t.Errorf("a most linked node has %q", keys)
	}
	if keys := cgKeys(t, w, first("groups")); !slices.Equal(keys, []string{"id", "name", "place", "size", "top"}) {
		t.Errorf("a group has %q", keys)
	}
}

func TestCodeGraphHandler_Group(t *testing.T) {
	s := newCGServer(t, cgSampleGraph(t))
	w := s.get("graph/group?name=OrderService")
	got := cgDecode[cgGroupBody](t, w, "group", "nodes", "links", "linked_groups", "truncated")

	if got.Group.Name != "OrderService" || got.Group.Place != "internal/service" || got.Group.Size != 7 || got.Truncated {
		t.Errorf("group = %+v, truncated %v", got.Group, got.Truncated)
	}
	x := codegraph.NewIndex(s.graph, "shop")
	group := s.node(t, "OrderService").Group
	members := x.Members(group)
	want := make([]string, len(members))
	for i, n := range members {
		want[i] = s.graph.Nodes[n].Name
	}
	if !slices.Equal(cgNames(got.Nodes), want) {
		t.Errorf("members = %q, want %q", cgNames(got.Nodes), want)
	}
	links := x.LinksAmong(members)
	if len(got.Links) != len(links) || len(links) == 0 {
		t.Fatalf("%d links, want %d", len(got.Links), len(links))
	}
	for i, l := range links {
		link, shown := s.graph.Links[l], got.Links[i]
		if got.Nodes[shown.From].ID != s.graph.Nodes[link.From].ID || got.Nodes[shown.To].ID != s.graph.Nodes[link.To].ID ||
			shown.Relation != link.Relation || shown.Guess != link.Guess {
			t.Errorf("link %d = %+v, want %+v", i, shown, link)
		}
	}
	pairs := x.GroupLinks(group)
	if len(got.LinkedGroups) != len(pairs) || len(pairs) == 0 {
		t.Fatalf("%d linked groups, want %d", len(got.LinkedGroups), len(pairs))
	}
	for i, p := range pairs {
		other := s.graph.Groups[p.A+p.B-group]
		if g := got.LinkedGroups[i]; g.ID != other.ID || g.Name != other.Name || g.Place != other.Place || g.Links != p.Links {
			t.Errorf("linked group %d = %+v, want %+v with %d links", i, g, other, p.Links)
		}
	}
	if keys := cgKeys(t, w, first("nodes")); !slices.Equal(keys, cgNodeKeys) {
		t.Errorf("a member has %q, want no comment and no group", keys)
	}
	if keys := cgKeys(t, w, first("linked_groups")); !slices.Equal(keys, []string{"id", "links", "name", "place"}) {
		t.Errorf("a linked group has %q", keys)
	}
}

func TestCodeGraphHandler_Search(t *testing.T) {
	s := newCGServer(t, cgSampleGraph(t))
	w := s.get(cgRoute("graph/search", "q", "how is an order's price worked out?", "limit", "8"))
	got := cgDecode[cgSearchBody](t, w, "nodes", "links", "matched", "unknown")

	want := []string{
		"OrderService.Place()", "OrderRow()", "orders_by_price", "discount()",
		"Order", "OrderRepository", "OrdersPage()", "OrderService",
	}
	if !slices.Equal(cgNames(got.Nodes), want) {
		t.Fatalf("nodes = %q, want %q", cgNames(got.Nodes), want)
	}
	if got.Matched != 29 || !slices.Equal(got.Unknown, []string{"worked"}) {
		t.Errorf("matched %d, unknown %q; want 29 and worked", got.Matched, got.Unknown)
	}
	links := cgPrinted(t, got.Nodes, got.Links)
	slices.Sort(links)
	wantLinks := []string{
		"OrderService -method> OrderService.Place()",
		"OrderService.Place() -calls> discount()",
		"OrdersPage() -calls> OrderRow()",
	}
	if !slices.Equal(links, wantLinks) {
		t.Errorf("links = %q, want %q", links, wantLinks)
	}
	for _, n := range got.Nodes {
		node := s.node(t, n.Name)
		if n.Name == "Order" {
			continue // two nodes have the name
		}
		if n.ID != node.ID || n.Comment != node.Comment || n.Group == nil || n.Group.ID != s.graph.Groups[node.Group].ID {
			t.Errorf("node = %+v, want %+v", n, node)
		}
	}
	if got.Nodes[3].Comment == "" {
		t.Error("discount() has no comment")
	}
}

func TestCodeGraphHandler_Paths(t *testing.T) {
	s := newCGServer(t, cgSampleGraph(t))
	w := s.get("graph/paths?from=OrderHandler&to=OrderRepository")
	got := cgDecode[cgPathsBody](t, w, "nodes", "from", "to", "routes")

	named := func(places []int) []string {
		names := make([]string, len(places))
		for i, p := range places {
			names[i] = got.Nodes[p].Name
		}
		return names
	}
	if from, to := named(got.From), named(got.To); !slices.Equal(from, []string{"OrderHandler"}) || !slices.Equal(to, []string{"OrderRepository"}) {
		t.Errorf("from %q, to %q", from, to)
	}
	routes := make([]string, len(got.Routes))
	for i, r := range got.Routes {
		routes[i] = strings.Join(named(r.Nodes), " ")
		if len(r.Links) != len(r.Nodes)-1 {
			t.Fatalf("route %d has %d nodes and %d links", i, len(r.Nodes), len(r.Links))
		}
		cgPrinted(t, got.Nodes, r.Links)
		for j, l := range r.Links {
			a, b := r.Nodes[j], r.Nodes[j+1]
			if !(l.From == a && l.To == b) && !(l.From == b && l.To == a) {
				t.Errorf("route %d, link %d joins %d and %d, not %d and %d", i, j, l.From, l.To, a, b)
			}
		}
	}
	want := []string{
		"OrderHandler OrderService OrderStore OrderRepository",
		"OrderHandler NewOrderHandler() main() NewOrderRepository() OrderRepository",
		"OrderHandler OrderHandler.ServeHTTP() OrderService.Place() OrderStore.LoadOrder() Order OrderRepository",
	}
	if !slices.Equal(routes, want) {
		t.Errorf("routes = %q, want %q", routes, want)
	}
	// A link points the way it does in the graph, whichever way the route goes over it.
	for _, r := range got.Routes {
		for _, l := range r.Links {
			if !slices.ContainsFunc(s.graph.Links, func(link codegraph.Link) bool {
				return s.graph.Nodes[link.From].ID == got.Nodes[l.From].ID && s.graph.Nodes[link.To].ID == got.Nodes[l.To].ID &&
					link.Relation == l.Relation && link.Guess == l.Guess
			}) {
				t.Errorf("the graph has no link %+v", l)
			}
		}
	}
	// Each node once.
	ids := map[string]bool{}
	for _, n := range got.Nodes {
		if ids[n.ID] {
			t.Errorf("%s is listed twice", n.Name)
		}
		ids[n.ID] = true
	}
	if keys := cgKeys(t, w, first("nodes")); !slices.Equal(keys, cgWith(cgNodeKeys, "group")) {
		t.Errorf("a node has %q, want a group and no comment", keys)
	}

	// Two names that fit one node have no route between them, and still say what they fit.
	same := cgDecode[cgPathsBody](t, s.get("graph/paths?from=discount()&to=discount"), "nodes", "from", "to", "routes")
	if len(same.Nodes) != 1 || !slices.Equal(same.From, []int{0}) || !slices.Equal(same.To, []int{0}) || len(same.Routes) != 0 {
		t.Errorf("from a node to itself: %+v", same)
	}
}

func TestCodeGraphHandler_Node(t *testing.T) {
	s := newCGServer(t, cgSampleGraph(t))
	place := s.node(t, "OrderService.Place()")
	w := s.get(cgRoute("graph/node", "id", place.ID))
	got := cgDecode[cgNodeLinksBody](t, w, "node", "links", "total")

	ref := s.graph.Groups[place.Group]
	wantNode := cgNodeBody{
		ID: place.ID, Name: place.Name, Path: place.Path, Line: place.Line, Kind: "function", Links: s.degree(place),
		Comment: place.Comment, Group: &cgRefBody{ID: ref.ID, Name: ref.Name, Place: ref.Place},
	}
	if !reflect.DeepEqual(got.Node, wantNode) || place.Comment == "" {
		t.Errorf("node = %+v %+v, want %+v %+v", got.Node, got.Node.Group, wantNode, wantNode.Group)
	}
	if got.Total != wantNode.Links || len(got.Links) != got.Total {
		t.Fatalf("%d links of %d, want %d", len(got.Links), got.Total, wantNode.Links)
	}
	x := codegraph.NewIndex(s.graph, "shop")
	n, _ := x.ByID(place.ID)
	outs := 0
	for i, neighbour := range x.Neighbours(n) {
		link, shown := s.graph.Links[neighbour.Link], got.Links[i]
		out := link.From == n
		if out {
			outs++
		}
		if shown.Node.ID != s.graph.Nodes[neighbour.Node].ID || shown.Relation != link.Relation ||
			shown.Guess != link.Guess || shown.Out != out || shown.Node.Group == nil || shown.Node.Comment != "" {
			t.Errorf("link %d = %+v, want %+v (out %v)", i, shown, link, out)
		}
	}
	if outs == 0 || outs == len(got.Links) {
		t.Errorf("%d of %d links leave the node: both ways are wanted", outs, len(got.Links))
	}
}

// A request its client gave up is no failure of Weaver's.
func TestCodeGraphHandler_AnAbandonedRequestIsNoError(t *testing.T) {
	s := newCGServer(t, cgSampleGraph(t))
	var logged bytes.Buffer
	ctx, cancel := context.WithCancel(zerolog.New(&logged).WithContext(context.Background()))
	cancel()
	s.router.ServeHTTP(httptest.NewRecorder(),
		httptest.NewRequest(http.MethodGet, repoCodeURL(s.id, "graph"), nil).WithContext(ctx))
	if got := logged.String(); !strings.Contains(got, `"level":"debug"`) || strings.Contains(got, `"level":"error"`) {
		t.Errorf("logged %q, want one line at debug", got)
	}
}

func TestCodeGraphHandler_Behind(t *testing.T) {
	s := newCGServer(t, cgSampleGraph(t))
	s.backend.state.HeadCommit = cgHead
	s.backend.state.ErrorKey, s.backend.state.ErrorCommit = model.CodeGraphErrTooLarge, cgHead
	for _, route := range []string{
		"graph", "graph/group?name=OrderService", "graph/search?q=discount", "graph/paths?from=main&to=discount",
		cgRoute("graph/node", "id", s.graph.Nodes[0].ID),
	} {
		data := repoCodeData(t, s.get(route))
		want := map[string]any{"error_key": "code_graph_too_large", "message": cgEnglish(t, "code_graph_too_large", nil)}
		if data["behind"] != true || data["head_commit"] != cgHead || data["commit"] != cgCommit ||
			!reflect.DeepEqual(data["last_error"], want) {
			t.Errorf("%s: behind %v, head %v, last error %v", route, data["behind"], data["head_commit"], data["last_error"])
		}
	}
}

// cgEnglish is the English text of a key, from the web app's locale file.
func cgEnglish(t *testing.T, key string, params map[string]string) string {
	t.Helper()
	data, err := os.ReadFile("../../../web/src/i18n/en.json")
	if err != nil {
		t.Fatal(err)
	}
	var texts map[string]string
	if err := json.Unmarshal(data, &texts); err != nil {
		t.Fatal(err)
	}
	text := texts["errors."+key]
	for name, value := range params {
		text = strings.ReplaceAll(text, "{{"+name+"}}", value)
	}
	return text
}

func TestCodeGraphHandler_Errors(t *testing.T) {
	noGraph := func(s *cgServer) {
		s.backend.state.Commit, s.backend.state.FormatVersion = "", 0
	}
	failed := func(key string) func(s *cgServer) {
		return func(s *cgServer) {
			noGraph(s)
			s.backend.state.ErrorKey, s.backend.state.ErrorCommit = key, s.backend.state.HeadCommit
		}
	}
	type row struct {
		name       string
		arrange    func(*cgServer)
		route      string
		status     int
		code, key  string
		params     map[string]string
		retryAfter string
		// sentinel is what a keyed error's message ends with.
		sentinel string
	}
	conflict := func(name, key string, arrange func(*cgServer)) row {
		return row{name: name, arrange: arrange, route: "graph", status: http.StatusConflict, code: CodeConflict, key: key, sentinel: "conflict"}
	}
	notReady := func(name, state string, arrange func(*cgServer)) row {
		r := conflict(name, "code_graph_not_ready", arrange)
		r.params, r.retryAfter = map[string]string{"state": state}, "30"
		return r
	}
	invalid := func(name, route string) row {
		return row{name: name, route: route, status: http.StatusBadRequest, code: CodeValidationError,
			key: "code_graph_query_invalid", sentinel: "validation error"}
	}
	unnamed := func(route, name string) row {
		return row{name: "a name that fits nothing: " + route, route: route, status: http.StatusNotFound, code: CodeNotFound,
			key: "code_graph_name_not_found", params: map[string]string{"name": name}, sentinel: "not found"}
	}

	rows := []row{
		conflict("off", "code_graph_off", func(s *cgServer) { s.backend.repo.CodeGraph = false }),
		notReady("waiting", "waiting", noGraph),
		notReady("building", "building", func(s *cgServer) { noGraph(s); s.backend.state.Building = true }),
		conflict("not mirrored", "repo_not_mirrored", func(s *cgServer) { s.backend.mirrored = false }),
		{name: "an empty repository", arrange: func(s *cgServer) { s.backend.state.HeadCommit = "" }, route: "graph",
			status: http.StatusNotFound, code: CodeNotFound, key: "ref_not_found", sentinel: "not found"},
		invalid("no name", "graph/group"),
		invalid("no question", "graph/search?q=%20"),
		invalid("no to", "graph/paths?from=main"),
		invalid("no from", "graph/paths?to=main"),
		invalid("no id", "graph/node"),
		invalid("a long question", "graph/search?q="+strings.Repeat("x", 501)),
		unnamed("graph/group?name=Nothing", "Nothing"),
		unnamed("graph/paths?from=Nothing&to=main", "Nothing"),
		unnamed("graph/paths?from=main&to=Nothing", "Nothing"),
		unnamed("graph/node?id=nothing", "nothing"),
	}
	for _, key := range []string{
		"code_graph_extractor_missing", "code_graph_extractor_blocked", "code_graph_extractor_version",
		"code_graph_timeout", "code_graph_too_large", "code_graph_extract_failed",
	} {
		rows = append(rows, conflict(key, key, failed(key)))
	}

	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			s := newCGServer(t, cgSampleGraph(t))
			if tt.arrange != nil {
				tt.arrange(s)
			}
			w := s.get(tt.route)
			got := cgError(t, w)
			if w.Code != tt.status || got.Code != tt.code || got.ErrorKey != tt.key || !maps.Equal(got.Params, tt.params) {
				t.Errorf("status %d, %+v; want %d, %s, %s, %v", w.Code, got, tt.status, tt.code, tt.key, tt.params)
			}
			// The message is the English text of the key.
			if want := cgEnglish(t, tt.key, tt.params); tt.key != "ref_not_found" && tt.key != "repo_not_mirrored" &&
				got.Message != want+": "+tt.sentinel {
				t.Errorf("message = %q, want %q", got.Message, want+": "+tt.sentinel)
			}
			if after := w.Header().Get("Retry-After"); after != tt.retryAfter {
				t.Errorf("Retry-After = %q, want %q", after, tt.retryAfter)
			}
		})
	}

	t.Run("an ambiguous name", func(t *testing.T) {
		g := &codegraph.Graph{Groups: []codegraph.Group{{ID: "n00", Name: "Run"}}}
		for i := range 11 {
			g.Nodes = append(g.Nodes, codegraph.Node{ID: fmt.Sprintf("n%02d", i), Name: fmt.Sprintf("T%02d.Run()", i),
				Path: "a.ts", Line: i + 1, Kind: codegraph.KindFunction})
		}
		s := newCGServer(t, g)
		w := s.get("graph/paths?from=Run&to=Run")
		got := cgError(t, w)
		candidates := got.Params["candidates"]
		if w.Code != http.StatusConflict || got.ErrorKey != "code_graph_name_ambiguous" || got.Params["name"] != "Run" ||
			!strings.HasPrefix(candidates, "T00.Run() a.ts:1, T01.Run() a.ts:2, ") || strings.Count(candidates, ", ") != 9 {
			t.Errorf("status %d, %+v", w.Code, got)
		}
		if want := cgEnglish(t, got.ErrorKey, got.Params) + ": conflict"; got.Message != want {
			t.Errorf("message = %q, want %q", got.Message, want)
		}
	})

	t.Run("who may not read the repository gets the bare not found", func(t *testing.T) {
		var bodies []string
		for _, arrange := range []func(*cgServer){
			func(*cgServer) {},
			func(s *cgServer) { s.backend.repo.CodeGraph = false },
			func(s *cgServer) { s.backend.mirrored = false },
			noGraph,
			failed("code_graph_timeout"),
		} {
			s := newCGServer(t, cgSampleGraph(t))
			arrange(s)
			s.backend.member = false
			for _, route := range []string{"graph", "graph/group?name=main", "graph/search", "graph/paths?from=a&to=b", "graph/node?id=x"} {
				w := s.get(route)
				if w.Code != http.StatusNotFound || w.Header().Get("Retry-After") != "" {
					t.Errorf("%s: %d %s", route, w.Code, w.Body)
				}
				bodies = append(bodies, w.Body.String())
			}
		}
		want := `{"error":{"code":"NOT_FOUND","message":"repository not found"}}` + "\n"
		if slices.ContainsFunc(bodies, func(body string) bool { return body != want }) {
			t.Errorf("bodies = %q, want only %q", slices.Compact(bodies), want)
		}
	})

	t.Run("a malformed repository ID is the same not found", func(t *testing.T) {
		s := newCGServer(t, cgSampleGraph(t))
		for _, route := range []string{"graph", "graph/group", "graph/search", "graph/paths", "graph/node"} {
			w := httptest.NewRecorder()
			s.router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/"+PathRepositories+"/nope/"+route, nil))
			if got := cgError(t, w); w.Code != http.StatusNotFound || got.ErrorKey != "" || got.Message != "repository not found" {
				t.Errorf("%s: %d %+v", route, w.Code, got)
			}
		}
	})

	t.Run("a graph that can't be read is a 500", func(t *testing.T) {
		s := newCGServer(t, cgSampleGraph(t))
		s.backend.stored.Data = []byte("not even gzip")
		w := s.get("graph")
		if got := cgError(t, w); w.Code != http.StatusInternalServerError || got.ErrorKey != "" || got.Message != "internal server error" {
			t.Errorf("%d %+v", w.Code, got)
		}
	})
}

type cgErrorBody struct {
	Code     string            `json:"code"`
	ErrorKey string            `json:"error_key"`
	Message  string            `json:"message"`
	Params   map[string]string `json:"params"`
}

func cgError(t *testing.T, w *httptest.ResponseRecorder) cgErrorBody {
	t.Helper()
	var body struct {
		Error cgErrorBody `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decoding %s: %v", w.Body, err)
	}
	return body.Error
}

// cgRuns is a graph of 150 functions that all match "run".
func cgRuns() *codegraph.Graph {
	g := &codegraph.Graph{Groups: []codegraph.Group{{ID: "n000", Name: "run000()"}}}
	for i := range 150 {
		g.Nodes = append(g.Nodes, codegraph.Node{ID: fmt.Sprintf("n%03d", i), Name: fmt.Sprintf("run%03d()", i),
			Path: "a.ts", Line: i + 1, Kind: codegraph.KindFunction})
	}
	return g
}

func TestCodeGraphHandler_Limit(t *testing.T) {
	s := newCGServer(t, cgRuns())
	for limit, want := range map[string]int{
		"": 30, "0": 30, "x": 30, "-5": 30, "-99999999999999999999": 30,
		"7": 7, "100": 100, "1000": 100, "99999999999999999999": 100,
	} {
		got := cgDecode[cgSearchBody](t, s.get(cgRoute("graph/search", "q", "run", "expand", "false", "limit", limit)),
			"nodes", "links", "matched", "unknown")
		if len(got.Nodes) != want {
			t.Errorf("limit=%q: %d nodes, want %d", limit, len(got.Nodes), want)
		}
	}
}

func TestCodeGraphHandler_Expand(t *testing.T) {
	s := newCGServer(t, cgSampleGraph(t))
	count := func(expand string) int {
		t.Helper()
		route := "graph/search?q=discount"
		if expand != "" {
			route += "&expand=" + expand
		}
		return len(cgDecode[cgSearchBody](t, s.get(route), "nodes", "links", "matched", "unknown").Nodes)
	}
	grown, matches := count(""), count("false")
	if matches != 2 || grown <= matches {
		t.Fatalf("%d nodes grown, %d matches; want the two that have the word, and more", grown, matches)
	}
	for expand, want := range map[string]int{"0": matches, "1": grown, "true": grown, "no": grown, "FALSE": grown} {
		if got := count(expand); got != want {
			t.Errorf("expand=%s: %d nodes, want %d", expand, got, want)
		}
	}
}

func TestCodeGraphHandler_NodeLinks(t *testing.T) {
	g := cgRuns()
	for i := 150; i < 251; i++ {
		g.Nodes = append(g.Nodes, codegraph.Node{ID: fmt.Sprintf("n%03d", i), Name: fmt.Sprintf("run%03d()", i),
			Path: "a.ts", Line: i + 1, Kind: codegraph.KindFunction})
	}
	for i := 1; i < 251; i++ {
		g.Links = append(g.Links, codegraph.Link{From: 0, To: i, Relation: "calls"})
	}
	s := newCGServer(t, g)
	got := cgDecode[cgNodeLinksBody](t, s.get("graph/node?id=n000"), "node", "links", "total")
	if len(got.Links) != 200 || got.Total != 250 || got.Node.Links != 250 {
		t.Errorf("%d links of %d, the node has %d; want 200 of 250", len(got.Links), got.Total, got.Node.Links)
	}
}

// A repository with no code to map: a graph with nothing in it is answered, with empty lists.
func TestCodeGraphHandler_NoCode(t *testing.T) {
	s := newCGServer(t, &codegraph.Graph{})
	s.backend.stored.Files, s.backend.stored.FilesRead = 0, 0

	w := s.get("graph")
	got := cgDecode[cgOutlineBody](t, w, "counts", "groups", "group_links", "most_linked", "truncated")
	c := got.Counts
	if c.Files+c.Functions+c.Definitions+c.Links+c.Guesses+c.Groups+got.Files+got.FilesRead != 0 || got.Truncated {
		t.Errorf("counts = %+v", c)
	}
	for _, list := range []string{`"relations":[]`, `"groups":[]`, `"group_links":[]`, `"most_linked":[]`} {
		if !strings.Contains(w.Body.String(), list) {
			t.Errorf("no %s in %s", list, w.Body)
		}
	}

	w = s.get("graph/search?q=discount")
	cgDecode[cgSearchBody](t, w, "nodes", "links", "matched", "unknown")
	if !strings.Contains(w.Body.String(), `"links":[]`) || !strings.Contains(w.Body.String(), `"nodes":[]`) {
		t.Errorf("search = %s", w.Body)
	}
	for _, route := range []string{"graph/group?name=a", "graph/paths?from=a&to=b", "graph/node?id=a"} {
		if w := s.get(route); w.Code != http.StatusNotFound || cgError(t, w).ErrorKey != "code_graph_name_not_found" {
			t.Errorf("%s: %d %s", route, w.Code, w.Body)
		}
	}
}

// Lists with nothing in them are [], in every shape.
func TestCodeGraphHandler_EmptyLists(t *testing.T) {
	s := newCGServer(t, &codegraph.Graph{
		Groups: []codegraph.Group{{ID: "a", Name: "a"}, {ID: "b", Name: "b"}},
		Nodes: []codegraph.Node{
			{ID: "a", Name: "a()", Path: "a.ts", Line: 1, Kind: codegraph.KindFunction},
			{ID: "b", Name: "b()", Path: "b.ts", Line: 1, Kind: codegraph.KindFunction, Group: 1},
		},
	})
	for route, lists := range map[string][]string{
		"graph":                   {`"relations":[]`, `"group_links":[]`},
		"graph/group?name=a":      {`"links":[]`, `"linked_groups":[]`},
		"graph/search?q=zebra":    {`"nodes":[]`, `"links":[]`},
		"graph/search?q=a":        {`"unknown":[]`, `"links":[]`},
		"graph/paths?from=a&to=b": {`"routes":[]`},
		"graph/node?id=a":         {`"links":[]`},
	} {
		w := s.get(route)
		repoCodeData(t, w)
		for _, list := range lists {
			if !strings.Contains(w.Body.String(), list) {
				t.Errorf("%s: no %s in %s", route, list, w.Body)
			}
		}
	}
}

// Past a limit, the answers say that they are cut, and no link or pair names what was cut away.
func TestCodeGraphHandler_Truncated(t *testing.T) {
	g := &codegraph.Graph{}
	node := func(group int) {
		i := len(g.Nodes)
		g.Nodes = append(g.Nodes, codegraph.Node{ID: fmt.Sprintf("n%05d", i), Name: fmt.Sprintf("f%05d()", i),
			Path: "a.ts", Line: i + 1, Kind: codegraph.KindFunction, Group: group})
	}
	for i := range 2001 {
		g.Groups = append(g.Groups, codegraph.Group{ID: fmt.Sprintf("g%05d", i), Name: fmt.Sprintf("Group%05d", i)})
	}
	for range 1001 {
		node(0)
	}
	for group := 1; group < 2001; group++ {
		node(group)
	}
	link := func(from, to int) {
		g.Links = append(g.Links, codegraph.Link{From: from, To: to, Relation: "calls"})
	}
	for i := range 1000 {
		link(i, i+1) // the last member has one link, and is cut away
	}
	link(1, 1001)           // to group 1
	link(2, len(g.Nodes)-1) // to the last group, which the outline cuts away
	s := newCGServer(t, g)

	outline := cgDecode[cgOutlineBody](t, s.get("graph"), "counts", "groups", "group_links", "most_linked", "truncated")
	if !outline.Truncated || len(outline.Groups) != 2000 || outline.Counts.Groups != 2001 || outline.Groups[0].Size != 1001 {
		t.Errorf("truncated %v, %d of %d groups", outline.Truncated, len(outline.Groups), outline.Counts.Groups)
	}
	if want := [][3]int{{0, 1, 1}}; !slices.Equal(outline.GroupLinks, want) {
		t.Errorf("group links = %v, want %v", outline.GroupLinks, want)
	}

	got := cgDecode[cgGroupBody](t, s.get("graph/group?name=g00000"), "group", "nodes", "links", "linked_groups", "truncated")
	if !got.Truncated || len(got.Nodes) != 1000 || got.Group.Size != 1001 || len(got.Links) != 999 {
		t.Errorf("truncated %v, %d of %d members, %d links", got.Truncated, len(got.Nodes), got.Group.Size, len(got.Links))
	}
	cgPrinted(t, got.Nodes, got.Links)
	for _, l := range got.Links {
		// Each link of the chain joins a node and the next by number.
		var from, to int
		fmt.Sscanf(got.Nodes[l.From].ID, "n%d", &from)
		fmt.Sscanf(got.Nodes[l.To].ID, "n%d", &to)
		if to != from+1 {
			t.Fatalf("link %+v joins %d and %d", l, from, to)
		}
	}
}
