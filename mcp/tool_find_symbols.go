package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
)

// find_symbols: where symbols are defined, several names over several
// repositories or every repository of a project, from the language server on
// the mirror's default branch.

func findSymbolsTool(string) mcp.Tool {
	return rawTool("find_symbols",
		"Find where symbols are defined, by name, over several repositories or every repository of a project: kind, path and line range, from a language server on the default branch. Use search_code for text that is not a symbol name.",
		`{"type":"object","required":["names"],"properties":{
"names":{"type":"array","items":{"type":"string"},"description":"Names or name paths: Total, Circle/Area"},
"repositories":{"type":"array","items":{"type":"string"},"description":"Repository names, full names (owner/name) or UUIDs. Give this or project"},
"project":{"type":"string","description":"Every repository of this project: KEY or namespace/KEY"},
"path":{"type":"string","description":"Only in this file or directory. A search without it can be slow"},
"body":{"type":"boolean","description":"Include each symbol's source"},
"substring":{"type":"boolean","description":"Match names that contain the text"}}}`)
}

type findSymbolsArgs struct {
	Names        []string `json:"names"`
	Repositories []string `json:"repositories"`
	Project      string   `json:"project"`
	Path         string   `json:"path"`
	Body         bool     `json:"body"`
	Substring    bool     `json:"substring"`
}

// findSymbolsRepo is a repository to ask: its ID and how to print it.
type findSymbolsRepo struct {
	id, label string
}

// findSymbolsResult is what one repository answered for each name.
type findSymbolsResult struct {
	answers []symbolAnswer[*RepoSymbolMatches]
	stop    error
}

// findSymbolsRun is what the repositories' blocks add up to.
type findSymbolsRun struct {
	answered int  // names that got an answer, in any repository
	dropped  int  // bodies left out to fit
	cut      bool // something was left out to fit
	// notes are the trailer's lines about what was left out, per name or
	// repository; restNames and restRepos are what a call would ask again.
	notes []string
	// stops are the trailer's notes of repositories that stopped and had no
	// room for the note in the result; they go ahead of the call to the rest.
	stops     []string
	restNames map[string]bool
	restRepos map[string]bool
}

func (r *findSymbolsRun) leaveName(n string) {
	if r.restNames == nil {
		r.restNames = map[string]bool{}
	}
	r.restNames[n] = true
}

func (r *findSymbolsRun) leaveRepo(label string) {
	if r.restRepos == nil {
		r.restRepos = map[string]bool{}
	}
	r.restRepos[label] = true
}

func handleFindSymbols(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args findSymbolsArgs
	if err := request.BindArguments(&args); err != nil {
		return mcp.NewToolResultError("invalid arguments: " + err.Error()), nil
	}
	var names []string
	seenName := map[string]bool{}
	for _, raw := range args.Names {
		n := strings.TrimSpace(raw)
		if n == "" {
			return mcp.NewToolResultError("a name is blank; give each symbol's name or name path"), nil
		}
		if !seenName[n] {
			seenName[n] = true
			names = append(names, n)
		}
	}
	if err := checkSymbolTargets(len(names), "names"); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	path := cleanSymbolPath(args.Path)
	project := strings.TrimSpace(args.Project)
	switch {
	case len(args.Repositories) > 0 && project != "":
		return mcp.NewToolResultError("give repositories or project, not both"), nil
	case len(args.Repositories) == 0 && project == "":
		return mcp.NewToolResultError("give repositories (names, full names or UUIDs) or a project whose repositories to ask"), nil
	case len(args.Repositories) > 0:
		// Distinct as given: a repository named twice is asked once.
		distinct := map[string]bool{}
		for _, ref := range args.Repositories {
			ref = strings.TrimSpace(ref)
			if ref == "" {
				return mcp.NewToolResultError("a repository is blank; give each as a name, full name (owner/name) or UUID"), nil
			}
			distinct[ref] = true
		}
		if err := checkSymbolTargets(len(names)*len(distinct), "name and repository pairs"); err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
	}
	c, err := apiClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	var repos []findSymbolsRepo
	var unresolved, off []string
	if project != "" {
		loc, err := resolveProject(c, project)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		list, err := c.in(loc.Namespace).ListProjectRepos(loc.Key)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("listing the repositories of %s: %v", project, err)), nil
		}
		for _, r := range list {
			label := repoNamed(r).Label
			if r.CodeIntelligence {
				repos = append(repos, findSymbolsRepo{id: r.ID, label: label})
			} else {
				off = append(off, label)
			}
		}
		if len(repos) == 0 {
			return mcp.NewToolResultError(fmt.Sprintf("project %s has no repository with code intelligence on; use search_code", project)), nil
		}
		if err := checkSymbolTargets(len(names)*len(repos), "name and repository pairs"); err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
	} else {
		seen := map[string]bool{}
		for _, ref := range args.Repositories {
			n, err := resolveRepository(c, ref)
			if err != nil {
				unresolved = append(unresolved, fmt.Sprintf("%s: %v", ref, err))
				continue
			}
			if !seen[n.ID] {
				seen[n.ID] = true
				repos = append(repos, findSymbolsRepo{id: n.ID, label: n.Label})
			}
		}
		if len(repos) == 0 {
			return mcp.NewToolResultError(strings.Join(unresolved, "\n")), nil
		}
	}

	results := parallelMap(len(repos), func(i int) findSymbolsResult {
		answers, stop := runSymbolTargets(len(names), func(j int) (*RepoSymbolMatches, error) {
			return c.RepoFindSymbols(repos[i].id, names[j], path, args.Body, args.Substring)
		})
		return findSymbolsResult{answers: answers, stop: stop}
	})

	var out output
	for _, u := range unresolved {
		out.add("FAILED " + u + "\n\n")
	}
	if len(off) > 0 {
		out.add("Code intelligence is off for: " + strings.Join(off, ", ") + ".\n\n")
	}
	plans := make([]findSymbolsPlan, len(repos))
	var run findSymbolsRun
	for i, r := range repos {
		plans[i] = planFindSymbols(r.label, names, results[i], args.Body)
		run.answered += plans[i].answered
	}
	findSymbolsPrint(&out, &run, plans)

	// A stop's note goes first: it says what to do about a repository that
	// answered nothing. The call to the rest follows, shortened to leave it
	// room, and then the notes that may be long.
	for _, n := range run.stops {
		out.left(n)
	}
	room := restCallRoom(run.stops...)
	rest := findSymbolsRestCall(args, names, repos, &run, room)
	switch {
	case rest.call != "":
		out.left("the call that returns the rest: find_symbols " + rest.call)
		if len(rest.more) > 0 {
			out.left(fmt.Sprintf("%d more names were left out of that call: %s; ask for them next", len(rest.more), capList(rest.more, 250)))
		}
	case len(rest.names) > 0 && len(rest.repos) > 0:
		out.left("names not reached, in " + capList(rest.repos, 150) + ": " + capList(rest.names, max(room-restCallFixedText-150, 150)))
		out.left("call find_symbols again with the names not reached, in the order named above")
	}
	if run.dropped > 0 {
		noun := "bodies of " + fmt.Sprint(run.dropped) + " symbols"
		if run.dropped == 1 {
			noun = "body of 1 symbol"
		}
		out.left("the " + noun + ", to fit: read the ranges shown with read_code")
	}
	if run.cut || run.dropped > 0 {
		out.left("to see more: narrow with path, ask for fewer names, or read a range shown with read_code")
	}
	for _, n := range run.notes {
		out.left(n)
	}
	if run.answered == 0 {
		return mcp.NewToolResultError(out.text()), nil
	}
	return out.result(), nil
}

// findSymbolsCount is "1 symbol", "3 symbols".
func findSymbolsCount(n int) string {
	if n == 1 {
		return "1 symbol"
	}
	return fmt.Sprintf("%d symbols", n)
}

// findSymbolsCall is the call that returns what a result left out. Its
// fields follow the tool's own, and path, body and substring are as given.
type findSymbolsCall struct {
	Names        []string `json:"names"`
	Repositories []string `json:"repositories"`
	Path         string   `json:"path,omitempty"`
	Body         bool     `json:"body,omitempty"`
	Substring    bool     `json:"substring,omitempty"`
}

// findSymbolsRest is what a result left out, as a call.
type findSymbolsRest struct {
	// call is the call for the names left out, over the repositories they were
	// left out of, in as many names as fit the room: "" when nothing was left
	// out, no repository could be asked again, or not even one name fits.
	call string
	// more are the names left out of call to make it fit, in order.
	more []string
	// names and repos are everything left out, for a list when there is no call.
	names, repos []string
}

// findSymbolsMoreRoom is what the line naming the names left out of a
// shortened call takes of its room.
const findSymbolsMoreRoom = 380

// findSymbolsRestCall renders the call for the names left out, over the
// repositories they were left out of. A call over limit bytes is cut to the
// names that fit, whole, within limit less the line that names the others.
func findSymbolsRestCall(args findSymbolsArgs, names []string, repos []findSymbolsRepo, run *findSymbolsRun, limit int) findSymbolsRest {
	call := findSymbolsCall{Path: cleanSymbolPath(args.Path), Body: args.Body, Substring: args.Substring}
	for _, n := range names {
		if run.restNames[n] {
			call.Names = append(call.Names, n)
		}
	}
	for _, r := range repos {
		if run.restRepos[r.label] {
			call.Repositories = append(call.Repositories, r.label)
		}
	}
	if len(call.Names) == 0 || len(call.Repositories) == 0 {
		return findSymbolsRest{}
	}
	rest := findSymbolsRest{names: call.Names, repos: call.Repositories}
	raw, _ := json.Marshal(call)
	if len(raw) <= limit {
		rest.call = string(raw)
		return rest
	}
	for k := len(call.Names) - 1; k > 0; k-- {
		cut := call
		cut.Names = call.Names[:k]
		raw, _ := json.Marshal(cut)
		if len(raw) <= limit-findSymbolsMoreRoom {
			rest.call, rest.more = string(raw), call.Names[k:]
			break
		}
	}
	return rest
}

// findSymbolsSection is one name's symbols in a repository, printed with
// their bodies and without; bodies counts those that have one. With none, the
// two texts are the same.
type findSymbolsSection struct {
	name, withBody, bare string
	symbols, bodies      int
}

// findSymbolsPlan is what a repository prints, built before any of it is
// added, so the room can be shared out between repositories.
type findSymbolsPlan struct {
	label    string
	head     string // the heading and a line per name
	stop     error  // why the repository stopped, if it did
	stopNote string // the stop's note under the heading
	unsent   []string
	// answers lists each name answered, for the note of a heading that did not fit.
	answers  []string
	answered int
	sections []findSymbolsSection
}

// planFindSymbols builds one repository's heading, the note of a stop, and a
// section for each name that has symbols.
func planFindSymbols(label string, names []string, r findSymbolsResult, askedBody bool) findSymbolsPlan {
	p := findSymbolsPlan{label: label, stop: r.stop}
	// A name is unanswered when it was never sent or met the stop.
	unanswered := func(a symbolAnswer[*RepoSymbolMatches]) bool {
		return !a.asked || (r.stop != nil && a.err != nil && !symbolTargetFailure(a.err))
	}
	var first *RepoSymbolMatches
	for _, a := range r.answers {
		if !unanswered(a) && a.err == nil {
			first = a.res
			break
		}
	}
	var head strings.Builder
	head.WriteString("## " + label)
	if first != nil {
		fmt.Fprintf(&head, " · %s (%s) · %s", first.Ref, shortCommit(first.Commit), syncedLine(first.SyncedAt))
	}
	head.WriteString("\n")
	for i, a := range r.answers {
		switch {
		case unanswered(a):
			p.unsent = append(p.unsent, names[i])
		case a.err != nil:
			fmt.Fprintf(&head, "- %q: FAILED: %s\n", names[i], oneLine(a.err.Error()))
			p.answers = append(p.answers, fmt.Sprintf("%q (failed)", names[i]))
		case len(a.res.Symbols) == 0:
			p.answered++
			fmt.Fprintf(&head, "- %q: no symbols\n", names[i])
			p.answers = append(p.answers, fmt.Sprintf("%q (no symbols)", names[i]))
		default:
			p.answered++
			fmt.Fprintf(&head, "- %q: %s", names[i], findSymbolsCount(len(a.res.Symbols)))
			if a.res.Truncated {
				head.WriteString("; the API cut the list at 100: narrow with path or give a fuller name path")
			}
			head.WriteString("\n")
			p.answers = append(p.answers, fmt.Sprintf("%q (%s)", names[i], findSymbolsCount(len(a.res.Symbols))))
		}
	}
	head.WriteString("\n")
	p.head = head.String()
	if r.stop != nil {
		p.stopNote = symbolStopNote(r.stop, p.unsent)
	}
	for i, a := range r.answers {
		if unanswered(a) || a.err != nil || len(a.res.Symbols) == 0 {
			continue
		}
		title := fmt.Sprintf("### %q", names[i])
		if first != nil && a.res.Commit != first.Commit {
			title += fmt.Sprintf(" · %s (%s)", a.res.Ref, shortCommit(a.res.Commit))
		}
		sec := findSymbolsSection{name: names[i], symbols: len(a.res.Symbols)}
		sec.withBody, sec.bare, sec.bodies = findSymbolsText(title, a.res, askedBody)
		p.sections = append(p.sections, sec)
	}
	return p
}

// findSymbolsReserve says, for each section of each plan, how many bytes the
// bare form of everything after it needs: the sections, headings and stop
// notes that will still fit when every body is dropped. A section keeps its
// bodies only while that much room remains behind it.
func findSymbolsReserve(room int, plans []findSymbolsPlan) [][]int {
	type fitted struct {
		head, stop int
		sections   []int
	}
	fit := make([]fitted, len(plans))
	for i, p := range plans {
		fit[i].sections = make([]int, len(p.sections))
		if len(p.head) > room {
			continue
		}
		room -= len(p.head)
		fit[i].head = len(p.head)
		if p.stop != nil && len(p.stopNote) <= room {
			room -= len(p.stopNote)
			fit[i].stop = len(p.stopNote)
		}
		for j, sec := range p.sections {
			if len(sec.bare) <= room {
				room -= len(sec.bare)
				fit[i].sections[j] = len(sec.bare)
			}
		}
	}
	reserve := make([][]int, len(plans))
	after := 0
	for i := len(plans) - 1; i >= 0; i-- {
		reserve[i] = make([]int, len(plans[i].sections))
		for j := len(plans[i].sections) - 1; j >= 0; j-- {
			reserve[i][j] = after
			after += fit[i].sections[j]
		}
		after += fit[i].head + fit[i].stop
	}
	return reserve
}

// findSymbolsPrint adds the plans' repositories in order, leaving out
// bodies before anything else, and whole names only when even their bare
// symbol lines do not fit. What it leaves out is recorded in run.
func findSymbolsPrint(out *output, run *findSymbolsRun, plans []findSymbolsPlan) {
	reserve := findSymbolsReserve(out.room(), plans)
	for i, p := range plans {
		// A repository that will never answer is left out of the call to the
		// rest, and so are the names only it left unanswered.
		again := p.stop == nil || !symbolStopPermanent(p.stop)
		if !out.add(p.head) {
			run.cut = true
			if again || len(p.sections) > 0 {
				run.leaveRepo(p.label)
			}
			if len(p.answers) > 0 {
				run.notes = append(run.notes, p.label+": heading and answers not shown: "+capList(p.answers, 600))
			}
			if p.stop != nil {
				run.stops = append(run.stops, symbolStopLeft(p.label, p.stop, p.unsent))
			}
			if again {
				for _, n := range p.unsent {
					run.leaveName(n)
				}
			}
			for _, sec := range p.sections {
				run.leaveName(sec.name)
			}
			continue
		}
		if p.stop != nil {
			if again {
				for _, n := range p.unsent {
					run.leaveName(n)
				}
				if len(p.unsent) > 0 {
					run.leaveRepo(p.label)
				}
			}
			if !out.add(p.stopNote) {
				run.stops = append(run.stops, symbolStopLeft(p.label, p.stop, p.unsent))
			}
		}
		for j, sec := range p.sections {
			switch {
			case sec.bodies > 0 && len(sec.withBody) <= out.room()-reserve[i][j] && out.add(sec.withBody):
			case out.add(sec.bare):
				run.dropped += sec.bodies
			default:
				run.cut = true
				run.leaveName(sec.name)
				run.leaveRepo(p.label)
				run.notes = append(run.notes, fmt.Sprintf("%s: %q (%s) not shown", p.label, sec.name, findSymbolsCount(sec.symbols)))
			}
		}
	}
}

// findSymbolsText prints one name's symbols, with their bodies and without
// them, and counts the bodies it holds. With none, the two are the same.
func findSymbolsText(title string, res *RepoSymbolMatches, askedBody bool) (withBody, bare string, bodies int) {
	var full, short strings.Builder
	full.WriteString(title + "\n")
	short.WriteString(title + "\n")
	for _, s := range res.Symbols {
		line := fmt.Sprintf("%s %s · %s:%s", s.Kind, s.NamePath, s.Path, symbolRange(s.StartLine, s.EndLine))
		hasBody := s.Body != nil && *s.Body != ""
		if askedBody && res.Truncated && !hasBody {
			line += " (body left out by the API: read_code this range)"
		}
		full.WriteString(line + "\n")
		short.WriteString(line + "\n")
		if hasBody {
			bodies++
			for k, text := range strings.Split(strings.TrimSuffix(*s.Body, "\n"), "\n") {
				fmt.Fprintf(&full, "%6d\t%s\n", s.StartLine+k, text)
			}
		}
	}
	full.WriteString("\n")
	short.WriteString("\n")
	return full.String(), short.String(), bodies
}
