package main

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
)

// get_graph: the outlines of repositories' code graphs, or the members of
// named groups of one.

// graphGroupPage is how many groups of a repository one call prints.
const graphGroupPage = 40

func getGraphTool(string) mcp.Tool {
	return rawTool("get_graph",
		"Outline repositories' code graphs: counts, groups of closely linked code, the most linked functions and types. Name groups to list their members.",
		`{"type":"object","required":["repositories"],"properties":{
"repositories":{"type":"array","items":{"type":"string"},"description":"Names, full names (owner/name) or UUIDs"},
"groups":{"type":"array","items":{"type":"string"},"description":"Groups to list in full, by name. Needs one repository"},
"offset":{"type":"integer","description":"Skip this many of a cut list"}}}`)
}

type getGraphArgs struct {
	Repositories []string `json:"repositories"`
	Groups       []string `json:"groups,omitempty"`
	Offset       int      `json:"offset,omitempty"`
}

func handleGetGraph(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args getGraphArgs
	if err := request.BindArguments(&args); err != nil {
		return mcp.NewToolResultError("invalid arguments: " + err.Error()), nil
	}
	repositories, ok := graphNames(args.Repositories)
	if !ok {
		return mcp.NewToolResultError("a repository is blank; give each as a name, full name (owner/name) or UUID"), nil
	}
	if err := checkSymbolTargets(len(repositories), "repositories"); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	groups, ok := graphNames(args.Groups)
	if !ok {
		return mcp.NewToolResultError("a group is blank; give each by its name, as get_graph prints it"), nil
	}
	if len(groups) > 0 {
		if err := checkSymbolTargets(len(groups), "groups"); err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		if len(repositories) > 1 {
			return mcp.NewToolResultError("groups needs one repository; give the one whose groups you name"), nil
		}
	}
	if args.Offset < 0 {
		return mcp.NewToolResultError("offset is how many to skip, 0 or more"), nil
	}
	if args.Offset > 0 && (len(repositories) > 1 || len(groups) > 1) {
		return mcp.NewToolResultError("offset needs one repository and at most one group: it skips members of the group, or else groups of the repository"), nil
	}
	c, err := apiClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	if len(groups) > 0 {
		return getGraphGroups(c, repositories[0], groups, args.Offset)
	}
	return getGraphOutlines(c, repositories, args.Offset)
}

// graphNames trims a list's names and drops repeats; false says one is blank.
func graphNames(given []string) ([]string, bool) {
	var names []string
	for _, n := range given {
		n = strings.TrimSpace(n)
		if n == "" {
			return nil, false
		}
		if !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	return names, true
}

// graphOutlineBlock is what one repository prints: its header and counts, its
// largest groups and most linked nodes, or why it has none.
type graphOutlineBlock struct {
	ref  string // the repository as given, which a call takes back
	head string
	// groups are the page's lines without their top members, which tops adds
	// where there is room.
	groups, tops, most graphList
	// end goes where the list of groups ends, so only when the page reaches
	// the last group the API sent.
	end         string
	start, sent int // the page's first group, and how many the API sent
}

func getGraphOutlines(c *Client, refs []string, offset int) (*mcp.CallToolResult, error) {
	var blocks []*graphOutlineBlock
	answered := 0
	seen := map[string]bool{}
	for _, ref := range refs {
		repo, err := resolveRepository(c, ref)
		if err != nil {
			blocks = append(blocks, &graphOutlineBlock{ref: ref, head: "# " + graphEcho(ref) + "\nFAILED: " + oneLine(err.Error()) + "\n"})
			continue
		}
		if seen[repo.ID] {
			continue
		}
		seen[repo.ID] = true
		res, err := c.CodeGraph(repo.ID)
		if symbolRoutesMissing(err) {
			blocks = append(blocks, &graphOutlineBlock{ref: ref, head: graphOldServer + "\n"})
			break // no repository of this server has a graph
		}
		if err != nil {
			blocks = append(blocks, &graphOutlineBlock{ref: ref, head: "# " + oneLineWhole(repo.Label) + "\nFAILED: " + graphErrorText(err) + "\n"})
			continue
		}
		answered++
		b := planGraphOutline(res, offset)
		b.ref = ref
		b.head = "# " + graphHeader(repo.Label, res.CodeGraphMeta) + b.head
		blocks = append(blocks, b)
	}

	var out output
	shareGraphOutlines(out.room(), blocks)
	for _, b := range blocks {
		out.addCut(b.text())
	}
	graphOutlinesLeftOut(&out, len(refs), blocks)
	if answered == 0 {
		return mcp.NewToolResultError(out.text()), nil
	}
	return out.result(), nil
}

// planGraphOutline builds the lines of one outline, from the group at offset.
func planGraphOutline(res *CodeGraphOutline, offset int) *graphOutlineBlock {
	counts := res.Counts
	nodes := counts.Files + counts.Functions + counts.Definitions
	if nodes == 0 {
		return &graphOutlineBlock{head: graphNoCode + "\n"}
	}
	guesses := graphCount(counts.Guesses) + " of them guesses"
	if counts.Guesses == 1 {
		guesses = "1 of them a guess"
	}
	b := &graphOutlineBlock{sent: len(res.Groups), start: min(offset, len(res.Groups))}
	b.head = fmt.Sprintf("%s: %s, %s, %s. %s, %s. %s.\n",
		graphNoun(nodes, "node", "nodes"), graphNoun(counts.Files, "file", "files"),
		graphNoun(counts.Functions, "function", "functions"),
		graphNoun(counts.Definitions, "other definition", "other definitions"),
		graphNoun(counts.Links, "link", "links"), guesses, graphNoun(counts.Groups, "group", "groups"))

	b.groups.title = "Largest groups\n"
	if b.start > 0 {
		b.groups.title = "Largest groups, after the first " + graphCount(b.start) + "\n"
	}
	for _, g := range res.Groups[b.start:min(b.start+graphGroupPage, b.sent)] {
		b.groups.lines = append(b.groups.lines, graphGroupLabel(g.CodeGraphGroupRef)+"  "+graphCount(g.Size)+"\n")
		top := oneLineWhole(strings.Join(g.Top, ", "))
		if top != "" {
			top = ": " + top
		}
		b.tops.lines = append(b.tops.lines, top)
	}
	if offset > 0 && offset >= b.sent {
		b.end = fmt.Sprintf("No groups at offset %s: %s are listed.\n", graphCount(offset), graphCount(b.sent))
	}
	// The API sends the largest only; truncated is also set for other lists.
	if res.Truncated && counts.Groups > b.sent {
		b.end += fmt.Sprintf("Only the %s largest of %s groups are listed.\n", graphCount(b.sent), graphCount(counts.Groups))
	}
	// The most linked were shown with the first page.
	if offset == 0 {
		b.most.title = "Most linked\n"
		for _, n := range res.MostLinked {
			b.most.lines = append(b.most.lines, graphNodeText(n)+"  "+graphNoun(n.Links, "link", "links")+"\n")
		}
	}
	return b
}

// shareGraphOutlines gives every repository its groups, then its most linked
// nodes, then the groups' top members.
func shareGraphOutlines(room int, blocks []*graphOutlineBlock) {
	var groups, most, tops []*graphList
	for _, b := range blocks {
		room -= len(b.head) + len(b.end) + len("\n")
		groups, most, tops = append(groups, &b.groups), append(most, &b.most), append(tops, &b.tops)
	}
	room = shareGraphRoom(room, groups...)
	room = shareGraphRoom(room, most...)
	// Top members go on the lines of the groups that are printed.
	for _, b := range blocks {
		b.tops.lines = b.tops.lines[:b.groups.n]
	}
	shareGraphRoom(room, tops...)
}

// reachesEnd reports whether the block's page runs to the last group the API
// sent.
func (b *graphOutlineBlock) reachesEnd() bool { return b.start+b.groups.n >= b.sent }

func (b *graphOutlineBlock) text() string {
	var sb strings.Builder
	sb.WriteString(b.head)
	if b.groups.n > 0 {
		sb.WriteString(b.groups.title)
		for i, line := range b.groups.lines[:b.groups.n] {
			if i < b.tops.n {
				line = strings.TrimSuffix(line, "\n") + b.tops.lines[i] + "\n"
			}
			sb.WriteString(line)
		}
	}
	if b.reachesEnd() {
		sb.WriteString(b.end)
	}
	sb.WriteString(b.most.text() + "\n")
	return sb.String()
}

// graphOutlinesLeftOut names what did not fit and what pages are left. A
// repository asked alone has the whole result, so one that lost lines to the
// others is asked again alone, and one with more groups than a page from where
// its page ended.
func graphOutlinesLeftOut(out *output, asked int, blocks []*graphOutlineBlock) {
	var alone, paged, pagedNotes []string
	var next []int
	lost := 0
	for _, b := range blocks {
		cut := len(b.most.lines) - b.most.n + len(b.tops.lines) - b.tops.n
		// Lines of the page that there was no room for.
		short := len(b.groups.lines) - b.groups.n
		switch {
		case asked > 1 && cut+short > 0:
			alone = append(alone, b.ref)
		case b.start+b.groups.n < b.sent:
			paged = append(paged, b.ref)
			next = append(next, b.start+b.groups.n)
			pagedNotes = append(pagedNotes, fmt.Sprintf("%s (offset %d)", graphEcho(b.ref), b.start+b.groups.n))
			lost += cut
		default:
			lost += cut
		}
	}
	if len(alone) > 0 {
		out.left("lines cut to fit; ask a repository alone for all of its outline: get_graph " +
			graphCall(getGraphArgs{Repositories: alone[:1]}))
		if len(alone) > 1 {
			out.left("and the same way for: " + capList(graphEchoes(alone[1:]), 500))
		}
	}
	if len(paged) > 0 {
		out.left("the call for more groups: get_graph " +
			graphCall(getGraphArgs{Repositories: paged[:1], Offset: next[0]}))
		if len(paged) > 1 {
			out.left("and the same call for: " + capList(pagedNotes[1:], 500))
		}
	}
	if lost > 0 {
		out.left(graphNoun(lost, "line", "lines") + " of top members and most linked did not fit")
	}
}

// graphMembersBlock is what one named group prints: its heading and members,
// or why it has none.
type graphMembersBlock struct {
	group string // as given, which a call takes back
	// members are the lines, under the group's heading as their title: a group
	// none of whose lines fit prints nothing and is asked again.
	members graphList
	// end goes after the last member.
	end   string
	start int
}

func getGraphGroups(c *Client, ref string, groups []string, offset int) (*mcp.CallToolResult, error) {
	repo, err := resolveRepository(c, ref)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	answers, stop := runTargets(len(groups), graphTargetFailure, func(i int) (*CodeGraphGroup, error) {
		return c.CodeGraphGroup(repo.ID, groups[i])
	})

	var out output
	var header *CodeGraphMeta
	for _, a := range answers {
		if a.asked && a.err == nil {
			header = &a.res.CodeGraphMeta
			out.add("# " + graphHeader(repo.Label, *header) + "\n")
			break
		}
	}
	if header == nil && stop == nil {
		out.add(graphFailedOpening(c, repo, "# "))
	}
	var blocks []*graphMembersBlock
	var unanswered []string
	for i, a := range answers {
		title := "## " + graphEcho(groups[i]) + "\n"
		switch {
		case !a.asked || (a.err != nil && !graphTargetFailure(a.err)):
			unanswered = append(unanswered, graphEcho(groups[i]))
		case a.err != nil:
			failed := "FAILED: " + graphErrorText(a.err) + "\n"
			blocks = append(blocks, &graphMembersBlock{group: groups[i], start: offset, members: graphList{title: title, lines: []string{failed}}})
		default:
			b := planGraphMembers(a.res, offset)
			b.group = groups[i]
			b.members.title += graphCommitNote(*header, a.res.CodeGraphMeta)
			blocks = append(blocks, b)
		}
	}
	stopNote := ""
	if stop != nil {
		stopNote = graphStopNote(repo.Label, stop, unanswered)
	}
	room := out.room() - len(stopNote)
	lists := make([]*graphList, len(blocks))
	for i, b := range blocks {
		room -= len(b.end) + len("\n")
		lists[i] = &b.members
	}
	shareGraphRoom(room, lists...)
	for _, b := range blocks {
		if b.members.n == 0 {
			continue
		}
		end := b.end
		if b.members.n < len(b.members.lines) {
			end = ""
		}
		out.addCut(b.members.text() + end + "\n")
	}
	out.addCut(stopNote)

	graphMembersLeftOut(&out, ref, len(groups), blocks)
	if header == nil {
		return mcp.NewToolResultError(out.text()), nil
	}
	return out.result(), nil
}

// planGraphMembers builds the lines of one group, from the member at offset.
func planGraphMembers(res *CodeGraphGroup, offset int) *graphMembersBlock {
	sent := len(res.Nodes)
	b := &graphMembersBlock{start: min(offset, sent)}
	b.members.title = fmt.Sprintf("## %s (%s)\n", graphGroupLabel(res.Group.CodeGraphGroupRef), graphCount(res.Group.Size))
	for _, n := range res.Nodes[b.start:] {
		b.members.lines = append(b.members.lines, graphNodeText(n)+"\n")
	}
	if offset > 0 && offset >= sent {
		b.end = fmt.Sprintf("No members at offset %s: %s are listed.\n", graphCount(offset), graphCount(sent))
	}
	// Truncated is also set when only links were cut.
	if res.Truncated && res.Group.Size > sent {
		b.end += fmt.Sprintf("Only the %s most linked of %s members are listed.\n", graphCount(sent), graphCount(res.Group.Size))
	}
	// With no member to print, what stands in their place is the line the
	// heading goes with.
	if len(b.members.lines) == 0 {
		b.members.lines, b.end = []string{b.end}, ""
	}
	return b
}

// graphMembersLeftOut gives the calls for what did not fit: one for the groups
// that were not printed, and then one for the rest of each that was cut.
func graphMembersLeftOut(out *output, ref string, asked int, blocks []*graphMembersBlock) {
	var cut []*graphMembersBlock
	var rest []string
	for _, b := range blocks {
		switch {
		case b.members.n == 0:
			rest = append(rest, b.group)
		case b.members.n < len(b.members.lines):
			cut = append(cut, b)
		}
	}
	// The notes about cut groups are made first: the call to the rest is sized
	// to the room they leave in the trailer.
	var notes []string
	if len(cut) > 0 {
		first := cut[0]
		notes = append(notes, "the call for the rest of "+graphEcho(first.group)+": get_graph "+
			graphCall(getGraphArgs{Repositories: []string{ref}, Groups: []string{first.group}, Offset: first.start + first.members.n}))
		if len(cut) > 1 {
			others := make([]string, len(cut)-1)
			for i, b := range cut[1:] {
				others[i] = fmt.Sprintf("%s (offset %d)", graphEcho(b.group), b.start+b.members.n)
			}
			notes = append(notes, "and the same call for: "+capList(others, 500))
		}
	}
	switch {
	case len(rest) == 0:
	case asked == 1:
		out.left("a member is too long to print: find it with search_graph")
	default:
		call := func(k int) string {
			return graphCall(getGraphArgs{Repositories: []string{ref}, Groups: rest[:k]})
		}
		for _, line := range restCallLines("get_graph", "the call that returns the rest: get_graph ", "groups", graphEchoes(rest), call, notes...) {
			out.left(line)
		}
	}
	for _, n := range notes {
		out.left(n)
	}
}
