package handler

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/codegraph"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// CodeGraphServicer is the part of service.CodeGraphService the handler uses.
type CodeGraphServicer interface {
	Outline(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID) (*service.CodeGraphAt, *service.CodeGraphOutline, error)
	Group(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, name string) (*service.CodeGraphAt, *service.CodeGraphGroup, error)
	Search(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, question string, limit int, expand bool) (*service.CodeGraphAt, codegraph.Answer, error)
	Paths(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, from, to string) (*service.CodeGraphAt, *service.CodeGraphPaths, error)
	Node(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, id string) (*service.CodeGraphAt, *service.CodeGraphNode, error)
}

// CodeGraphHandler serves a repository's code graph under
// /api/v1/repositories/{repoId}/graph. The service decides who may read, works out each answer and
// cuts it; the handler turns it into JSON.
//
// Everything in a graph is text a repository's author chose: it goes out as JSON strings and
// nowhere else.
type CodeGraphHandler struct {
	svc CodeGraphServicer
}

// NewCodeGraphHandler creates a CodeGraphHandler.
func NewCodeGraphHandler(svc CodeGraphServicer) *CodeGraphHandler {
	return &CodeGraphHandler{svc: svc}
}

// The MCP tools and the page declare these shapes too. A list with nothing in it is [], never
// null.

type codeGraphFailureJSON struct {
	ErrorKey string `json:"error_key"`
	Message  string `json:"message"`
}

// codeGraphMetaJSON is in every answer: what it was read from.
type codeGraphMetaJSON struct {
	Commit     string                `json:"commit"`
	BuiltAt    string                `json:"built_at"`
	HeadCommit string                `json:"head_commit"`
	Behind     bool                  `json:"behind"`
	Files      int                   `json:"files"`
	FilesRead  int                   `json:"files_read"`
	LastError  *codeGraphFailureJSON `json:"last_error"`
}

type codeGraphGroupRefJSON struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Place string `json:"place"`
}

type codeGraphNodeJSON struct {
	ID      string                 `json:"id"`
	Name    string                 `json:"name"`
	Path    string                 `json:"path"`
	Line    int                    `json:"line"`
	Kind    string                 `json:"kind"`
	Links   int                    `json:"links"`
	Comment string                 `json:"comment,omitempty"`
	Group   *codeGraphGroupRefJSON `json:"group,omitempty"`
}

// codeGraphLinkJSON joins two places in the answer's nodes.
type codeGraphLinkJSON struct {
	From     int    `json:"from"`
	To       int    `json:"to"`
	Relation string `json:"relation"`
	Guess    bool   `json:"guess"`
}

type codeGraphRelationJSON struct {
	Relation string `json:"relation"`
	Links    int    `json:"links"`
	Guesses  int    `json:"guesses"`
}

type codeGraphCountsJSON struct {
	Files       int                     `json:"files"`
	Functions   int                     `json:"functions"`
	Definitions int                     `json:"definitions"`
	Links       int                     `json:"links"`
	Guesses     int                     `json:"guesses"`
	Groups      int                     `json:"groups"`
	Relations   []codeGraphRelationJSON `json:"relations"`
}

type codeGraphSizedGroupJSON struct {
	codeGraphGroupRefJSON
	Size int      `json:"size"`
	Top  []string `json:"top"`
}

type codeGraphOutlineResponse struct {
	codeGraphMetaJSON
	Counts     codeGraphCountsJSON       `json:"counts"`
	Groups     []codeGraphSizedGroupJSON `json:"groups"`
	GroupLinks [][3]int                  `json:"group_links"` // two places in groups and their links
	MostLinked []codeGraphNodeJSON       `json:"most_linked"`
	Truncated  bool                      `json:"truncated"`
}

type codeGraphGroupJSON struct {
	codeGraphGroupRefJSON
	Size int `json:"size"`
}

type codeGraphLinkedGroupJSON struct {
	codeGraphGroupRefJSON
	Links int `json:"links"`
}

type codeGraphGroupResponse struct {
	codeGraphMetaJSON
	Group        codeGraphGroupJSON         `json:"group"`
	Nodes        []codeGraphNodeJSON        `json:"nodes"`
	Links        []codeGraphLinkJSON        `json:"links"`
	LinkedGroups []codeGraphLinkedGroupJSON `json:"linked_groups"`
	Truncated    bool                       `json:"truncated"`
}

type codeGraphSearchResponse struct {
	codeGraphMetaJSON
	Nodes   []codeGraphNodeJSON `json:"nodes"`
	Links   []codeGraphLinkJSON `json:"links"`
	Matched int                 `json:"matched"`
	Unknown []string            `json:"unknown"`
}

type codeGraphRouteJSON struct {
	Nodes []int               `json:"nodes"`
	Links []codeGraphLinkJSON `json:"links"`
}

type codeGraphPathsResponse struct {
	codeGraphMetaJSON
	Nodes  []codeGraphNodeJSON  `json:"nodes"`
	From   []int                `json:"from"`
	To     []int                `json:"to"`
	Routes []codeGraphRouteJSON `json:"routes"`
}

type codeGraphNeighbourJSON struct {
	Node     codeGraphNodeJSON `json:"node"`
	Relation string            `json:"relation"`
	Guess    bool              `json:"guess"`
	Out      bool              `json:"out"` // the link leaves the node asked about
}

type codeGraphNodeResponse struct {
	codeGraphMetaJSON
	Node  codeGraphNodeJSON        `json:"node"`
	Links []codeGraphNeighbourJSON `json:"links"`
	Total int                      `json:"total"`
}

func codeGraphMeta(at *service.CodeGraphAt) codeGraphMetaJSON {
	meta := codeGraphMetaJSON{
		Commit: at.Commit, BuiltAt: at.BuiltAt.UTC().Format(time.RFC3339), HeadCommit: at.HeadCommit,
		Behind: at.Behind(), Files: at.Files, FilesRead: at.FilesRead,
	}
	if at.LastError != "" {
		meta.LastError = &codeGraphFailureJSON{ErrorKey: at.LastError, Message: service.CodeGraphFailureText(at.LastError)}
	}
	return meta
}

func codeGraphGroupRef(x *codegraph.Index, group int) codeGraphGroupRefJSON {
	g := x.Graph().Groups[group]
	return codeGraphGroupRefJSON{ID: g.ID, Name: g.Name, Place: g.Place}
}

// codeGraphNodeOf is a node, without its comment and its group, which some answers add.
func codeGraphNodeOf(x *codegraph.Index, node int) codeGraphNodeJSON {
	n := x.Graph().Nodes[node]
	return codeGraphNodeJSON{ID: n.ID, Name: n.Name, Path: n.Path, Line: n.Line, Kind: n.Kind.String(), Links: x.Degree(node)}
}

func codeGraphGroupedNode(x *codegraph.Index, node int) codeGraphNodeJSON {
	out := codeGraphNodeOf(x, node)
	group := codeGraphGroupRef(x, x.Graph().Nodes[node].Group)
	out.Group = &group
	return out
}

func codeGraphCommentedNode(x *codegraph.Index, node int) codeGraphNodeJSON {
	out := codeGraphGroupedNode(x, node)
	out.Comment = x.Graph().Nodes[node].Comment
	return out
}

// codeGraphPlaces says where in an answer's nodes each node of the graph is.
func codeGraphPlaces(nodes []int) map[int]int {
	places := make(map[int]int, len(nodes))
	for place, node := range nodes {
		places[node] = place
	}
	return places
}

// codeGraphLinks shapes links whose ends are all among the nodes of places.
func codeGraphLinks(x *codegraph.Index, links []int, places map[int]int) []codeGraphLinkJSON {
	out := make([]codeGraphLinkJSON, len(links))
	for i, l := range links {
		link := x.Graph().Links[l]
		out[i] = codeGraphLinkJSON{From: places[link.From], To: places[link.To], Relation: link.Relation, Guess: link.Guess}
	}
	return out
}

// Outline handles GET /api/v1/repositories/{repoId}/graph.
func (h *CodeGraphHandler) Outline(w http.ResponseWriter, r *http.Request) {
	info, id, ok := beginRepoRequest(w, r)
	if !ok {
		return
	}
	at, o, err := h.svc.Outline(r.Context(), info, id)
	if err != nil {
		handleRepoCodeError(w, r, err, "repository code graph")
		return
	}
	x := at.Index
	resp := codeGraphOutlineResponse{
		codeGraphMetaJSON: codeGraphMeta(at),
		Counts: codeGraphCountsJSON{
			Files: o.Files, Functions: o.Functions, Definitions: o.Definitions, Links: o.Links, Guesses: o.Guesses,
			Groups: o.GroupCount, Relations: make([]codeGraphRelationJSON, len(o.Relations)),
		},
		Groups:     make([]codeGraphSizedGroupJSON, len(o.Groups)),
		GroupLinks: make([][3]int, len(o.GroupLinks)),
		MostLinked: make([]codeGraphNodeJSON, len(o.MostLinked)),
		Truncated:  o.Truncated,
	}
	for i, rel := range o.Relations {
		resp.Counts.Relations[i] = codeGraphRelationJSON{Relation: rel.Relation, Links: rel.Links, Guesses: rel.Guesses}
	}
	for i, g := range o.Groups {
		top := make([]string, len(g.Top))
		for j, n := range g.Top {
			top[j] = x.Graph().Nodes[n].Name
		}
		resp.Groups[i] = codeGraphSizedGroupJSON{codeGraphGroupRefJSON: codeGraphGroupRef(x, g.Group), Size: g.Size, Top: top}
	}
	for i, pair := range o.GroupLinks {
		// The groups sent are the graph's first, so a pair's indexes are places in them.
		resp.GroupLinks[i] = [3]int{pair.A, pair.B, pair.Links}
	}
	for i, n := range o.MostLinked {
		resp.MostLinked[i] = codeGraphGroupedNode(x, n)
	}
	writeData(w, http.StatusOK, resp)
}

// Group handles GET /api/v1/repositories/{repoId}/graph/group?name=.
func (h *CodeGraphHandler) Group(w http.ResponseWriter, r *http.Request) {
	info, id, ok := beginRepoRequest(w, r)
	if !ok {
		return
	}
	at, group, err := h.svc.Group(r.Context(), info, id, r.URL.Query().Get("name"))
	if err != nil {
		handleRepoCodeError(w, r, err, "repository code graph group")
		return
	}
	x := at.Index
	resp := codeGraphGroupResponse{
		codeGraphMetaJSON: codeGraphMeta(at),
		Group:             codeGraphGroupJSON{codeGraphGroupRefJSON: codeGraphGroupRef(x, group.Group), Size: group.Size},
		Nodes:             make([]codeGraphNodeJSON, len(group.Nodes)),
		Links:             codeGraphLinks(x, group.Links, codeGraphPlaces(group.Nodes)),
		LinkedGroups:      make([]codeGraphLinkedGroupJSON, len(group.Linked)),
		Truncated:         group.Truncated,
	}
	for i, n := range group.Nodes {
		resp.Nodes[i] = codeGraphNodeOf(x, n)
	}
	for i, pair := range group.Linked {
		other := pair.A
		if other == group.Group {
			other = pair.B
		}
		resp.LinkedGroups[i] = codeGraphLinkedGroupJSON{codeGraphGroupRefJSON: codeGraphGroupRef(x, other), Links: pair.Links}
	}
	writeData(w, http.StatusOK, resp)
}

// Search handles GET /api/v1/repositories/{repoId}/graph/search?q=&limit=&expand=. A limit that is
// no number, or below 1, is the default, and one too large the largest; only expand=false or 0
// gives the matches alone.
func (h *CodeGraphHandler) Search(w http.ResponseWriter, r *http.Request) {
	info, id, ok := beginRepoRequest(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	// Atoi gives 0 for what is no number, and the farthest it can for one out of its range.
	limit, _ := strconv.Atoi(q.Get("limit"))
	expand := q.Get("expand")
	at, answer, err := h.svc.Search(r.Context(), info, id, q.Get("q"), limit, expand != "false" && expand != "0")
	if err != nil {
		handleRepoCodeError(w, r, err, "repository code graph search")
		return
	}
	x := at.Index
	resp := codeGraphSearchResponse{
		codeGraphMetaJSON: codeGraphMeta(at),
		Nodes:             make([]codeGraphNodeJSON, len(answer.Nodes)),
		Links:             codeGraphLinks(x, answer.Links, codeGraphPlaces(answer.Nodes)),
		Matched:           answer.Matched,
		Unknown:           append([]string{}, answer.Unknown...),
	}
	for i, n := range answer.Nodes {
		resp.Nodes[i] = codeGraphCommentedNode(x, n)
	}
	writeData(w, http.StatusOK, resp)
}

// Paths handles GET /api/v1/repositories/{repoId}/graph/paths?from=&to=.
func (h *CodeGraphHandler) Paths(w http.ResponseWriter, r *http.Request) {
	info, id, ok := beginRepoRequest(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	at, paths, err := h.svc.Paths(r.Context(), info, id, q.Get("from"), q.Get("to"))
	if err != nil {
		handleRepoCodeError(w, r, err, "repository code graph paths")
		return
	}
	x := at.Index
	resp := codeGraphPathsResponse{
		codeGraphMetaJSON: codeGraphMeta(at),
		Nodes:             []codeGraphNodeJSON{},
		Routes:            make([]codeGraphRouteJSON, len(paths.Routes)),
	}
	// Each node once, where it first comes.
	places := map[int]int{}
	placesOf := func(nodes []int) []int {
		out := make([]int, len(nodes))
		for i, n := range nodes {
			place, listed := places[n]
			if !listed {
				place = len(resp.Nodes)
				places[n] = place
				resp.Nodes = append(resp.Nodes, codeGraphGroupedNode(x, n))
			}
			out[i] = place
		}
		return out
	}
	resp.From, resp.To = placesOf(paths.From), placesOf(paths.To)
	for i, route := range paths.Routes {
		nodes := placesOf(route.Nodes)
		resp.Routes[i] = codeGraphRouteJSON{Nodes: nodes, Links: codeGraphLinks(x, route.Links, places)}
	}
	writeData(w, http.StatusOK, resp)
}

// Node handles GET /api/v1/repositories/{repoId}/graph/node?id=.
func (h *CodeGraphHandler) Node(w http.ResponseWriter, r *http.Request) {
	info, id, ok := beginRepoRequest(w, r)
	if !ok {
		return
	}
	at, node, err := h.svc.Node(r.Context(), info, id, r.URL.Query().Get("id"))
	if err != nil {
		handleRepoCodeError(w, r, err, "repository code graph node")
		return
	}
	x := at.Index
	resp := codeGraphNodeResponse{
		codeGraphMetaJSON: codeGraphMeta(at),
		Node:              codeGraphCommentedNode(x, node.Node),
		Links:             make([]codeGraphNeighbourJSON, len(node.Links)),
		Total:             node.Total,
	}
	for i, neighbour := range node.Links {
		link := x.Graph().Links[neighbour.Link]
		resp.Links[i] = codeGraphNeighbourJSON{
			Node: codeGraphGroupedNode(x, neighbour.Node), Relation: link.Relation, Guess: link.Guess,
			Out: link.From == node.Node,
		}
	}
	writeData(w, http.StatusOK, resp)
}
