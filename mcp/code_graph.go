package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Code shared by search_graph, find_graph_paths and get_graph, which ask the
// code graphs of repositories. Each question, pair, group and repository of a
// call is one request, and they go out one after another: the API works out
// two answers at a time and loads one graph at a time.
//
// Everything in a graph is text that a repository's author chose. It is
// printed with oneLineWhole: on the line it belongs to, and whole, since the
// graph bounds it and a path that was cut names nothing.

const (
	graphNoCode    = "There is no code to map in this repository."
	graphOldServer = "This Weaver server has no code graphs. Use search_code."
	// graphLeftOut ends the lines an answer opens with. It names what the
	// graph's builder leaves out (api/internal/codegraph/files.go).
	graphLeftOut = `Tests, vendored code, build output and configuration files are left out. "~" marks a guess.`
	// graphEchoMax is the most of a caller's own text (a question, a name, a
	// repository) that a heading or a note repeats, so that the headings of a
	// whole call leave room for the answers. A printed call keeps all of it.
	graphEchoMax = 200
	// graphFailureMax is the most of one failure's text: with it a failure
	// asked alone always fits a result, so asking again ends.
	graphFailureMax = 8000
)

// graphCut is s, or when it is over limit bytes its start, cut at a character
// and ending in "…".
func graphCut(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	end := limit
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end] + "…"
}

// graphEcho is the caller's own text as a heading or a note repeats it.
func graphEcho(s string) string { return graphCut(oneLineWhole(s), graphEchoMax) }

func graphEchoes(items []string) []string {
	out := make([]string, len(items))
	for i, s := range items {
		out[i] = graphEcho(s)
	}
	return out
}

// graphTargetKeys are the error keys that are about the question, pair or
// group asked, so the next one may be. Any other error is about the
// repository.
var graphTargetKeys = map[string]bool{
	"code_graph_name_not_found": true,
	"code_graph_name_ambiguous": true,
	"code_graph_query_invalid":  true,
}

func graphTargetFailure(err error) bool { return graphTargetKeys[apiErrorKey(err)] }

// graphSentinels are what the API's message of a keyed error ends in.
var graphSentinels = []string{": conflict", ": not found", ": validation error", ": dependency unavailable"}

// graphErrorText is why there is no answer. A keyed error of the API is its
// message alone, whole up to graphFailureMax: an ambiguous name's lists what
// the name fits.
func graphErrorText(err error) string {
	// A body that is not JSON: the server has no such route.
	if symbolRoutesMissing(err) {
		return graphOldServer
	}
	var api *APIError
	if !errors.As(err, &api) || api.Key == "" {
		return oneLine(err.Error())
	}
	message := api.Message
	for _, sentinel := range graphSentinels {
		if cut, ok := strings.CutSuffix(message, sentinel); ok {
			message = cut
			break
		}
	}
	return graphCut(oneLineWhole(message), graphFailureMax)
}

// graphStopNote says why a repository stopped answering, what to use instead
// and what it left unanswered. Where the graph is not the reason (no mirror
// yet, a lost connection), search_code would fail the same way and is not
// named.
func graphStopNote(label string, stop error, unanswered []string) string {
	head := graphErrorText(stop)
	if !symbolRoutesMissing(stop) {
		head = oneLineWhole(label) + ": " + head
	}
	switch key := apiErrorKey(stop); {
	case key == "code_graph_not_ready":
		head += " Use search_code until then."
	case strings.HasPrefix(key, "code_graph_"):
		head += " Use search_code instead."
	}
	return head + "\nNot answered: " + capList(unanswered, 600) + ".\n\n"
}

// graphHeader is the lines an answer opens with: the graph it was read from,
// whether the default branch has moved on, and what a graph does not hold.
func graphHeader(label string, m CodeGraphMeta) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s, code graph at %s, built %s.\n", oneLineWhole(label), shortCommit(m.Commit), graphTime(m.BuiltAt))
	if m.Behind {
		why := " and a new graph is on its way."
		if m.LastError != nil && m.LastError.Message != "" {
			why = ", and building its graph failed: " + oneLineWhole(m.LastError.Message)
		}
		fmt.Fprintf(&sb, "Behind: the default branch is at %s%s\n", shortCommit(m.HeadCommit), why)
	}
	sb.WriteString(graphLeftOut)
	if missing := m.Files - m.FilesRead; missing > 0 {
		are := "are"
		if missing == 1 {
			are = "is"
		}
		fmt.Fprintf(&sb, " %s of %s %s missing: over 1 MB, or nothing graphify reads.",
			graphCount(missing), graphNoun(m.Files, "file", "files"), are)
	}
	sb.WriteString("\n")
	return sb.String()
}

// graphFailedOpening is what an answer opens with when no name of the call was
// found: the graph that was looked in, asked for once, since the API's error
// does not say it. mark goes before the header.
func graphFailedOpening(c *Client, repo named, mark string) string {
	res, err := c.CodeGraph(repo.ID)
	if err != nil {
		return oneLineWhole(repo.Label) + ": " + graphErrorText(err) + "\n\n"
	}
	opening := mark + graphHeader(repo.Label, res.CodeGraphMeta)
	if res.FilesRead == 0 {
		opening += graphNoCode + "\n"
	}
	return opening + "\n"
}

// graphCommitNote goes under a heading whose answer was read from a graph
// built since the one the header names.
func graphCommitNote(header, m CodeGraphMeta) string {
	if m.Commit == header.Commit {
		return ""
	}
	return "(from the code graph at " + shortCommit(m.Commit) + ")\n"
}

// graphTime is an API time to the minute, in UTC.
func graphTime(s string) string {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return oneLineWhole(s)
	}
	return t.UTC().Format("2006-01-02 15:04 UTC")
}

// graphCount writes a number as people read it: 1,496.
func graphCount(n int) string {
	s := strconv.Itoa(n)
	for at := len(s) - 3; at > 0 && s[at-1] != '-'; at -= 3 {
		s = s[:at] + "," + s[at:]
	}
	return s
}

// graphNoun is "1 file", "1,496 files".
func graphNoun(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return graphCount(n) + " " + many
}

// graphNodeText is a node as it is printed: its name, then where it is. A file
// has no line.
func graphNodeText(n CodeGraphNode) string {
	text, where := oneLineWhole(n.Name), oneLineWhole(n.Path)
	if where == "" {
		return text
	}
	if n.Line > 0 {
		where += ":" + strconv.Itoa(n.Line)
	}
	return text + "  " + where
}

// graphGroupLabel is "name · folder", which get_graph takes back; a group of
// the root folder is its name.
func graphGroupLabel(g CodeGraphGroupRef) string {
	name, place := oneLineWhole(g.Name), oneLineWhole(g.Place)
	if place == "" {
		return name
	}
	return name + " · " + place
}

// graphArrow is a link's relation as printed: "-calls->" for a sure link and
// "~calls~>" for a guess, turned round when the link points against the way it
// is read.
func graphArrow(l CodeGraphLink, forward bool) string {
	relation := strings.ReplaceAll(oneLineWhole(l.Relation), "_", " ")
	mark := "-"
	if l.Guess {
		mark = "~"
	}
	if forward {
		return mark + relation + mark + ">"
	}
	return "<" + mark + relation + mark
}

// graphList is lines of a result of which as many as there is room for are
// printed, the first first.
type graphList struct {
	title string // printed above the lines when any of them is
	lines []string
	n     int // how many are printed
}

func (l graphList) text() string {
	if l.n == 0 {
		return ""
	}
	return l.title + strings.Join(l.lines[:l.n], "")
}

// shareGraphRoom gives the lists a line each in turn, until the next line of
// none of them fits, and returns what is left of room. So every list has its
// first lines before any has more, and a short list is printed whole however
// long the others are. A tool shares what a result must hold before what it
// may drop: a call to it with every such list, then another with the rest.
func shareGraphRoom(room int, lists ...*graphList) int {
	for round, more := 0, true; more; round++ {
		more = false
		for _, l := range lists {
			// A list that missed a turn is full.
			if l.n != round || round >= len(l.lines) {
				continue
			}
			cost := len(l.lines[round])
			if round == 0 {
				cost += len(l.title)
			}
			if cost > room {
				continue
			}
			room -= cost
			l.n++
			more = true
		}
	}
	return room
}

// graphCall is the arguments of a call, as a result prints them.
func graphCall(args any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false) // names like List<T> stay readable
	_ = enc.Encode(args)     // strings, lists and numbers always encode
	return strings.TrimSuffix(buf.String(), "\n")
}
