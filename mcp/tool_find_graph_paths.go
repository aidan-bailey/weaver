package main

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
)

// find_graph_paths: short routes between two names of one repository's code
// graph, several pairs at once.

// graphMaxSteps is the longest route the API gives
// (api/internal/codegraph/routes.go).
const graphMaxSteps = 8

func findGraphPathsTool(string) mcp.Tool {
	return rawTool("find_graph_paths",
		"Show how two functions, types or files connect in a repository's code graph: up to three short routes, whichever way the links point. It has no links across HTTP or between languages, so finding none proves nothing.",
		`{"type":"object","required":["paths","repository"],"properties":{
"paths":{"type":"array","items":{"type":"object","required":["from","to"],"properties":{
"from":{"type":"string"},
"to":{"type":"string"}}},"description":"Names as printed (MirrorTask.Run), file paths, or path:name"},
"repository":{"type":"string","description":"Repository name, full name (owner/name) or UUID"}}}`)
}

type graphPair struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type findGraphPathsArgs struct {
	Paths      []graphPair `json:"paths"`
	Repository string      `json:"repository"`
}

// label is how a pair is named in headings and notes.
func (p graphPair) label() string { return graphEcho(p.From) + " to " + graphEcho(p.To) }

// graphPathsBlock is what one pair prints: its heading, what each name fits
// when it fits several, and the routes or the line that says why there are
// none.
type graphPathsBlock struct {
	pair graphPair
	fits graphList
	// first is the one line the pair is not printed without: its first route,
	// or why it has none. Its title is the pair's heading, so a pair that does
	// not fit prints nothing and is asked again.
	first  graphList
	others graphList // the second and third routes
}

// reached reports whether there was room for the pair.
func (b *graphPathsBlock) reached() bool { return b.first.n > 0 }

func handleFindGraphPaths(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args findGraphPathsArgs
	if err := request.BindArguments(&args); err != nil {
		return mcp.NewToolResultError("invalid arguments: " + err.Error()), nil
	}
	repository := strings.TrimSpace(args.Repository)
	if repository == "" {
		return mcp.NewToolResultError("repository is required: a name, full name (owner/name) or UUID"), nil
	}
	var pairs []graphPair
	for _, p := range args.Paths {
		p = graphPair{From: strings.TrimSpace(p.From), To: strings.TrimSpace(p.To)}
		if p.From == "" || p.To == "" {
			return mcp.NewToolResultError("a path has a blank from or to; give both names of each"), nil
		}
		if !slices.Contains(pairs, p) {
			pairs = append(pairs, p)
		}
	}
	if err := checkSymbolTargets(len(pairs), "paths"); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	c, err := apiClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	repo, err := resolveRepository(c, repository)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	answers, stop := runTargets(len(pairs), graphTargetFailure, func(i int) (*CodeGraphRoutes, error) {
		return c.CodeGraphPaths(repo.ID, pairs[i].From, pairs[i].To)
	})

	var out output
	var header *CodeGraphMeta
	for _, a := range answers {
		if a.asked && a.err == nil {
			header = &a.res.CodeGraphMeta
			out.add(graphHeader(repo.Label, *header) + "\n")
			break
		}
	}
	if header == nil && stop == nil {
		out.add(graphFailedOpening(c, repo, ""))
	}
	var blocks []*graphPathsBlock
	var unanswered []string
	for i, a := range answers {
		title := "## " + pairs[i].label() + "\n"
		switch {
		case !a.asked || (a.err != nil && !graphTargetFailure(a.err)):
			unanswered = append(unanswered, pairs[i].label())
		case a.err != nil:
			failed := "FAILED: " + graphErrorText(a.err) + "\n"
			blocks = append(blocks, &graphPathsBlock{pair: pairs[i], first: graphList{title: title, lines: []string{failed}}})
		default:
			b := planGraphPaths(pairs[i], a.res)
			b.first.title = title + graphCommitNote(*header, a.res.CodeGraphMeta)
			blocks = append(blocks, b)
		}
	}
	stopNote := ""
	if stop != nil {
		stopNote = graphStopNote(repo.Label, stop, unanswered)
	}
	shareGraphPaths(out.room()-len(stopNote), blocks)
	for _, b := range blocks {
		if b.reached() {
			out.addCut(b.first.title + b.fits.text() + b.first.lines[0] + b.others.text() + "\n")
		}
	}
	out.addCut(stopNote)

	graphPathsLeftOut(&out, repository, len(pairs), blocks)
	if header == nil {
		return mcp.NewToolResultError(out.text()), nil
	}
	return out.result(), nil
}

// planGraphPaths builds the lines of one answer.
func planGraphPaths(pair graphPair, res *CodeGraphRoutes) *graphPathsBlock {
	b := &graphPathsBlock{pair: pair}
	node := func(i int) string {
		if i < 0 || i >= len(res.Nodes) {
			return ""
		}
		return graphNodeText(res.Nodes[i])
	}
	list := func(places []int) string {
		texts := make([]string, len(places))
		for i, p := range places {
			texts[i] = node(p)
		}
		return strings.Join(texts, ", ")
	}
	for _, end := range []struct {
		name   string
		places []int
	}{{pair.From, res.From}, {pair.To, res.To}} {
		if len(end.places) > 1 {
			b.fits.lines = append(b.fits.lines, fmt.Sprintf("%s fits %d: %s\n", graphEcho(end.name), len(end.places), list(end.places)))
		}
	}
	for k, route := range res.Routes {
		if len(route.Nodes) == 0 {
			continue
		}
		var sb strings.Builder
		fmt.Fprintf(&sb, "Route %d\n%s\n", k+1, node(route.Nodes[0]))
		for i, l := range route.Links {
			if i+1 >= len(route.Nodes) {
				break
			}
			// A link from the node the route leaves points the route's way.
			sb.WriteString("  " + graphArrow(l, l.From == route.Nodes[i]) + " " + node(route.Nodes[i+1]) + "\n")
		}
		if len(b.first.lines) == 0 {
			b.first.lines = []string{sb.String()}
		} else {
			b.others.lines = append(b.others.lines, sb.String())
		}
	}
	if len(b.first.lines) > 0 {
		return b
	}
	// The API gives no route from a node to itself: a node that both names fit
	// is a start only.
	if !slices.ContainsFunc(res.To, func(p int) bool { return !slices.Contains(res.From, p) }) {
		b.first.lines = []string{"Both names fit the same: " + list(res.To) + ". There is no route between them.\n"}
	} else {
		b.first.lines = []string{fmt.Sprintf("No route of at most %d steps. The graph has no links across HTTP or between languages, so this does not prove them unrelated.\n", graphMaxSteps)}
	}
	return b
}

// shareGraphPaths gives every pair its first line before anything else, then
// what its names fit, then the other routes.
func shareGraphPaths(room int, blocks []*graphPathsBlock) {
	var first, fits, others []*graphList
	for _, b := range blocks {
		room -= len("\n")
		first, fits, others = append(first, &b.first), append(fits, &b.fits), append(others, &b.others)
	}
	room = shareGraphRoom(room, first...)
	// A pair that is not printed takes no more.
	var reached []*graphList
	for i, b := range blocks {
		if b.reached() {
			reached = append(reached, fits[i])
		}
	}
	room = shareGraphRoom(room, reached...)
	for i, b := range blocks {
		if !b.reached() {
			others[i] = &graphList{}
		}
	}
	shareGraphRoom(room, others...)
}

// graphPathsLeftOut says what did not fit and the calls that return it: the
// pairs that were not printed, and then, a pair at a time, those that lack a
// route or the list of what a name fits.
func graphPathsLeftOut(out *output, repository string, asked int, blocks []*graphPathsBlock) {
	var rest []graphPair
	var restLabels, cut []string
	var cutPairs []graphPair
	routes, fits := 0, 0
	for _, b := range blocks {
		if !b.reached() {
			rest = append(rest, b.pair)
			restLabels = append(restLabels, b.pair.label())
			continue
		}
		r, f := len(b.others.lines)-b.others.n, len(b.fits.lines)-b.fits.n
		if r+f > 0 {
			cut = append(cut, b.pair.label())
			cutPairs = append(cutPairs, b.pair)
		}
		routes, fits = routes+r, fits+f
	}
	// The notes about cut pairs are made first: the call to the rest is sized
	// to the room they leave in the trailer.
	var notes []string
	if len(cut) > 0 {
		var parts []string
		if routes > 0 {
			parts = append(parts, graphNoun(routes, "more route", "more routes"))
		}
		if fits > 0 {
			parts = append(parts, graphNoun(fits, "list of what a name fits", "lists of what a name fits"))
		}
		what := strings.Join(parts, " and ") + " did not fit"
		if asked == 1 {
			notes = append(notes, what+": read the lines shown with read_code")
		} else {
			// A call too long to print gives way to the pair's name.
			start := cut[0]
			if call := graphCall(findGraphPathsArgs{Paths: cutPairs[:1], Repository: repository}); len(call) <= 600 {
				start = "find_graph_paths " + call
			}
			notes = append(notes, what+"; ask one pair at a time, starting with: "+start)
			if len(cut) > 1 {
				notes = append(notes, "and the same way for: "+capList(cut[1:], 250))
			}
		}
	}
	switch {
	case len(rest) == 0:
	case asked == 1:
		out.left("the routes of " + capList(restLabels, 600) + " are too long to print: read the files with read_code")
	default:
		call := func(k int) string {
			return graphCall(findGraphPathsArgs{Paths: rest[:k], Repository: repository})
		}
		for _, line := range restCallLines("find_graph_paths", "the call that returns the rest: find_graph_paths ", "pairs", restLabels, call, notes...) {
			out.left(line)
		}
	}
	for _, n := range notes {
		out.left(n)
	}
}
