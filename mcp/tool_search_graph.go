package main

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
)

// search_graph: questions in plain words about one repository's code graph,
// each answered with the nodes that match and the links among them.

// graphMaxNodes is the most nodes the API answers a question with.
const graphMaxNodes = 100

func searchGraphTool(string) mcp.Tool {
	return rawTool("search_graph",
		"Ask in plain English how a repository's code fits together: the functions, types and files that match, and what they call and use, from the code graph of the default branch (no tests). For an exact definition use find_symbols, for every caller find_references.",
		`{"type":"object","required":["questions","repository"],"properties":{
"questions":{"type":"array","items":{"type":"string"},"description":"Such as: how is a mirror synced"},
"repository":{"type":"string","description":"Repository name, full name (owner/name) or UUID"},
"max_nodes":{"type":"integer","description":"Per question: default 30, at most 100"}}}`)
}

type searchGraphArgs struct {
	Questions  []string `json:"questions"`
	Repository string   `json:"repository"`
	MaxNodes   int      `json:"max_nodes,omitempty"`
}

// searchGraphBlock is what one question prints: its heading, as many nodes,
// links and comments as there is room for, and the line about its words.
type searchGraphBlock struct {
	question   string
	head, tail string
	nodes      graphList
	comments   graphList // of the nodes in turn, "" for one without
	links      graphList
	// allLinks are the links of the whole answer, and ends the nodes each
	// joins: a link is printed once both are.
	allLinks []string
	ends     [][2]int
}

func handleSearchGraph(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args searchGraphArgs
	if err := request.BindArguments(&args); err != nil {
		return mcp.NewToolResultError("invalid arguments: " + err.Error()), nil
	}
	repository := strings.TrimSpace(args.Repository)
	if repository == "" {
		return mcp.NewToolResultError("repository is required: a name, full name (owner/name) or UUID"), nil
	}
	var questions []string
	for _, q := range args.Questions {
		q = strings.TrimSpace(q)
		if q == "" {
			return mcp.NewToolResultError("a question is blank; give each in plain words"), nil
		}
		if !slices.Contains(questions, q) {
			questions = append(questions, q)
		}
	}
	if err := checkSymbolTargets(len(questions), "questions"); err != nil {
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
	limit := min(max(args.MaxNodes, 0), graphMaxNodes)

	answers, stop := runTargets(len(questions), graphTargetFailure, func(i int) (*CodeGraphAnswer, error) {
		return c.SearchCodeGraph(repo.ID, questions[i], limit)
	})

	var out output
	var header *CodeGraphMeta
	for _, a := range answers {
		if a.asked && a.err == nil {
			header = &a.res.CodeGraphMeta
			out.add(graphHeader(repo.Label, *header))
			break
		}
	}
	// A graph with code may land, or one go, in the middle of the call, so it
	// is said once only when no answer had code.
	noCode := header != nil && !slices.ContainsFunc(answers, func(a symbolAnswer[*CodeGraphAnswer]) bool {
		return a.asked && a.err == nil && a.res.FilesRead > 0
	})
	if noCode {
		out.add(graphNoCode + "\n")
	} else if header != nil {
		out.add("\n")
	}

	var blocks []*searchGraphBlock
	var unanswered []string
	for i, a := range answers {
		title := "## " + graphEcho(questions[i]) + "\n"
		switch {
		case !a.asked || (a.err != nil && !graphTargetFailure(a.err)):
			unanswered = append(unanswered, graphEcho(questions[i]))
		case a.err != nil:
			blocks = append(blocks, &searchGraphBlock{question: questions[i], head: title + "FAILED: " + graphErrorText(a.err) + "\n"})
		case a.res.FilesRead == 0:
			if !noCode {
				head := title + graphCommitNote(*header, a.res.CodeGraphMeta) + graphNoCode + "\n"
				blocks = append(blocks, &searchGraphBlock{question: questions[i], head: head})
			}
		default:
			b := planSearchGraph(a.res)
			b.question = questions[i]
			b.head = title + graphCommitNote(*header, a.res.CodeGraphMeta)
			blocks = append(blocks, b)
		}
	}
	if noCode && len(blocks) > 0 {
		out.add("\n")
	}
	stopNote := ""
	if stop != nil {
		stopNote = graphStopNote(repo.Label, stop, unanswered)
	}
	shareSearchGraph(out.room()-len(stopNote), blocks)
	for _, b := range blocks {
		out.addCut(b.text())
	}
	out.addCut(stopNote)

	searchGraphLeftOut(&out, searchGraphArgs{Repository: repository, MaxNodes: limit}, len(questions), blocks)
	if header == nil {
		return mcp.NewToolResultError(out.text()), nil
	}
	return out.result(), nil
}

// planSearchGraph builds the lines of one answer.
func planSearchGraph(res *CodeGraphAnswer) *searchGraphBlock {
	b := &searchGraphBlock{links: graphList{title: "Links\n"}}
	for _, n := range res.Nodes {
		line := graphNodeText(n)
		if n.Group != nil {
			line += "  (group " + oneLineWhole(n.Group.Name) + ")"
		}
		b.nodes.lines = append(b.nodes.lines, line+"\n")
		comment := oneLineWhole(n.Comment)
		if comment != "" {
			comment = "  " + comment + "\n"
		}
		b.comments.lines = append(b.comments.lines, comment)
	}
	for _, l := range res.Links {
		if l.From < 0 || l.To < 0 || l.From >= len(res.Nodes) || l.To >= len(res.Nodes) {
			continue
		}
		b.allLinks = append(b.allLinks,
			oneLineWhole(res.Nodes[l.From].Name)+" "+graphArrow(l, true)+" "+oneLineWhole(res.Nodes[l.To].Name)+"\n")
		b.ends = append(b.ends, [2]int{l.From, l.To})
	}
	switch {
	case len(res.Unknown) > 0:
		b.tail = "Not in this graph: " + capList(graphEchoes(res.Unknown), graphEchoMax) + ". Try other words.\n"
	case len(res.Nodes) == 0:
		b.tail = "Nothing matched. Ask with the words the code would use.\n"
	}
	return b
}

// shareSearchGraph gives the blocks their nodes first, then the links among
// the nodes each got, then those nodes' comments.
func shareSearchGraph(room int, blocks []*searchGraphBlock) {
	lists := func(of func(*searchGraphBlock) *graphList) []*graphList {
		out := make([]*graphList, len(blocks))
		for i, b := range blocks {
			out[i] = of(b)
		}
		return out
	}
	for _, b := range blocks {
		room -= len(b.head) + len(b.tail) + len("\n")
	}
	room = shareGraphRoom(room, lists(func(b *searchGraphBlock) *graphList { return &b.nodes })...)
	for _, b := range blocks {
		for i, ends := range b.ends {
			if max(ends[0], ends[1]) < b.nodes.n {
				b.links.lines = append(b.links.lines, b.allLinks[i])
			}
		}
	}
	room = shareGraphRoom(room, lists(func(b *searchGraphBlock) *graphList { return &b.links })...)
	// Comments go with the nodes that are printed.
	all := make([][]string, len(blocks))
	for i, b := range blocks {
		all[i] = b.comments.lines
		b.comments.lines = all[i][:b.nodes.n]
	}
	shareGraphRoom(room, lists(func(b *searchGraphBlock) *graphList { return &b.comments })...)
}

func (b *searchGraphBlock) text() string {
	var sb strings.Builder
	sb.WriteString(b.head)
	for i, line := range b.nodes.lines[:b.nodes.n] {
		sb.WriteString(line)
		if i < b.comments.n {
			sb.WriteString(b.comments.lines[i])
		}
	}
	sb.WriteString(b.links.text())
	sb.WriteString(b.tail + "\n")
	return sb.String()
}

// searchGraphLeftOut says what did not fit and how to get it: a question asked
// alone has the whole result to itself.
func searchGraphLeftOut(out *output, args searchGraphArgs, asked int, blocks []*searchGraphBlock) {
	var nodes, comments, links int
	var cut []string
	for _, b := range blocks {
		n, l := len(b.nodes.lines)-b.nodes.n, len(b.allLinks)-b.links.n
		c := 0
		for _, comment := range b.comments.lines[b.comments.n:] {
			if comment != "" {
				c++
			}
		}
		if n+l+c > 0 {
			cut = append(cut, b.question)
		}
		nodes, links, comments = nodes+n, links+l, comments+c
	}
	if len(cut) == 0 {
		return
	}
	var parts []string
	if nodes > 0 {
		parts = append(parts, graphNoun(nodes, "function, type or file", "functions, types and files"))
	}
	if comments > 0 {
		parts = append(parts, graphNoun(comments, "comment", "comments"))
	}
	if links > 0 {
		parts = append(parts, graphNoun(links, "link", "links"))
	}
	what := strings.Join(parts, ", ")
	if asked == 1 {
		out.left(what + " did not fit: read_code the lines shown, or ask a narrower question")
		return
	}
	out.left(what + " did not fit")
	args.Questions = cut[:1]
	if call := graphCall(args); len(call) <= restCallMax {
		out.left("for more of them, ask one question at a time, starting with: search_graph " + call)
	} else {
		out.left("for more of them, ask one question at a time, starting with: " + graphEcho(cut[0]))
	}
	if len(cut) > 1 {
		out.left(fmt.Sprintf("and the same way for: %s", capList(graphEchoes(cut[1:]), 500)))
	}
}
