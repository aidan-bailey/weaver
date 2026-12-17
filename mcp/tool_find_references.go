package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
)

// find_references: every use of symbols of one repository, from the language
// server on the mirror's default branch, grouped by file in grep style.

func findReferencesTool(string) mcp.Tool {
	return rawTool("find_references",
		"List every use of symbols of one repository, exact, from a language server on the default branch: each reference's path, line and the symbol it is in.",
		`{"type":"object","required":["repository","symbols"],"properties":{
"repository":{"type":"string","description":"Repository name, full name (owner/name) or UUID"},
"symbols":{"type":"array","items":{"type":"object","required":["name","path"],"properties":{
"name":{"type":"string","description":"Name path, as get_symbols and find_symbols print it"},
"path":{"type":"string","description":"The file that defines it"}}},"description":"Symbols to list the uses of"}}}`)
}

type findReferencesSymbol struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type findReferencesArgs struct {
	Repository string                 `json:"repository"`
	Symbols    []findReferencesSymbol `json:"symbols"`
}

// label is how a symbol is named in headings and notes.
func (s findReferencesSymbol) label() string {
	return s.Name + " (" + s.Path + ")"
}

// findReferencesFile is what one symbol's references print for a file: the
// index of the symbols that hold them and every line, each once.
type findReferencesFile struct {
	lines  searchCodeFile
	groups []*findReferencesGroup
	byKey  map[string]*findReferencesGroup
}

// findReferencesGroup is the references one enclosing symbol holds in a file;
// enclosing is nil for those outside any symbol.
type findReferencesGroup struct {
	enclosing *RepoEnclosingSymbol
	lines     []int
}

func handleFindReferences(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args findReferencesArgs
	if err := request.BindArguments(&args); err != nil {
		return mcp.NewToolResultError("invalid arguments: " + err.Error()), nil
	}
	args.Repository = strings.TrimSpace(args.Repository)
	if args.Repository == "" {
		return mcp.NewToolResultError("repository is required: a name, full name (owner/name) or UUID"), nil
	}
	var symbols []findReferencesSymbol
	seen := map[findReferencesSymbol]bool{}
	for _, raw := range args.Symbols {
		s := findReferencesSymbol{Name: strings.TrimSpace(raw.Name), Path: cleanSymbolPath(raw.Path)}
		if s.Name == "" {
			return mcp.NewToolResultError("a symbol has no name; give each as {name, path}, the name path get_symbols or find_symbols prints"), nil
		}
		if s.Path == "" {
			return mcp.NewToolResultError(fmt.Sprintf("symbol %q has no path; give the file that defines it", s.Name)), nil
		}
		if !seen[s] {
			seen[s] = true
			symbols = append(symbols, s)
		}
	}
	if err := checkSymbolTargets(len(symbols), "symbols"); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	c, err := apiClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	repo, err := resolveRepository(c, args.Repository)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	answers, stop := runSymbolTargets(len(symbols), func(i int) (*RepoReferences, error) {
		return c.RepoSymbolReferences(repo.ID, symbols[i].Name, symbols[i].Path)
	})

	// Each symbol's block is planned before any is printed, so the room can
	// be shared out: context is kept only in what the bare blocks still to
	// come leave over.
	plans := make([]findReferencesPlan, len(symbols))
	printed := make([]bool, len(symbols))
	// A symbol the stop left unanswered has no block.
	unanswered := func(a symbolAnswer[*RepoReferences]) bool {
		return !a.asked || (stop != nil && a.err != nil && !symbolTargetFailure(a.err))
	}
	for i, s := range symbols {
		if !unanswered(answers[i]) {
			printed[i] = true
			plans[i] = planFindReferences(s, answers[i])
		}
	}

	var out output
	out.add("# " + repo.Label + "\n\n")
	reserve := findReferencesReserve(out.room(), plans, printed)
	succeeded := 0
	exhausted := false
	var notReached []int // indexes of symbols the room did not reach
	var stopped, fileNotes []string
	contextDropped := 0
	for i, s := range symbols {
		a := answers[i]
		if unanswered(a) {
			stopped = append(stopped, s.label())
			continue
		}
		if exhausted {
			notReached = append(notReached, i)
			continue
		}
		if a.err != nil {
			if !out.add(plans[i].failed) {
				exhausted = true
				notReached = append(notReached, i)
			}
			continue
		}
		started, cut, dropped, note := findReferencesBlock(&out, s, plans[i], reserve[i])
		if !started {
			exhausted = true
			notReached = append(notReached, i)
			continue
		}
		succeeded++
		contextDropped += dropped
		if note != "" {
			fileNotes = append(fileNotes, note)
		}
		if cut {
			exhausted = true
		}
	}
	// A stop's note goes first when the result has no room for it: it says
	// what to do about the symbols the language server would not answer. The
	// call to the rest follows in the room the note leaves, over the first
	// symbols not reached when it cannot ask them all; the notes about files
	// come last, as they may be cut.
	var stopNotes []string
	if stop != nil {
		if note := symbolStopNote(stop, stopped); !out.add(note) {
			stopNotes = append(stopNotes, symbolStopLeft("", stop, stopped))
			out.left(stopNotes[0])
		}
	}
	if len(notReached) > 0 {
		rest := make([]findReferencesSymbol, len(notReached))
		labels := make([]string, len(notReached))
		for k, i := range notReached {
			rest[k] = symbols[i]
			labels[k] = symbols[i].label()
		}
		call := func(k int) string {
			raw, _ := json.Marshal(findReferencesArgs{Repository: args.Repository, Symbols: rest[:k]})
			return string(raw)
		}
		for _, line := range restCallLines("find_references", "the call that returns the rest: find_references ", "symbols", labels, call, stopNotes...) {
			out.left(line)
		}
	}
	if contextDropped > 0 {
		noun := fmt.Sprintf("%d files", contextDropped)
		if contextDropped == 1 {
			noun = "1 file"
		}
		out.left("the context of " + noun + ", to fit (their reference lines are shown)")
	}
	if len(fileNotes) > 0 {
		out.left("to see the files not shown: read_code a file named below, or search_code the name with path")
	}
	for _, n := range fileNotes {
		out.left(n)
	}
	if succeeded == 0 {
		return mcp.NewToolResultError(out.text()), nil
	}
	return out.result(), nil
}

// findReferencesPlan is what one symbol prints, built before any of it is
// added: its heading and count, and each file with and without context. failed
// is the block of a symbol whose query failed, and empty for the others.
type findReferencesPlan struct {
	head, count string
	files       []*findReferencesFile
	withContext []string
	bare        []string
	failed      string
}

// planFindReferences builds the blocks of a symbol answered with a.
func planFindReferences(s findReferencesSymbol, a symbolAnswer[*RepoReferences]) findReferencesPlan {
	if a.err != nil {
		return findReferencesPlan{failed: fmt.Sprintf("## %s\n\nFAILED: %s\n\n", s.label(), oneLine(a.err.Error()))}
	}
	res := a.res
	p := findReferencesPlan{head: fmt.Sprintf("## %s · %s (%s) · %s\n", s.label(), res.Ref, shortCommit(res.Commit), syncedLine(res.SyncedAt))}
	if len(res.References) == 0 {
		p.head += "No references.\n\n"
		return p
	}
	p.files = findReferencesMerge(res.References)
	p.count = fmt.Sprintf("%s in %s. Reference lines read N:text and context lines N-text.\n",
		searchCodeCount(len(res.References), "reference", "references"), searchCodeCount(len(p.files), "file", "files"))
	if res.Truncated {
		p.count += "The API cut this list: it holds the first 200 references.\n"
	}
	p.count += "\n"
	p.withContext = make([]string, len(p.files))
	p.bare = make([]string, len(p.files))
	for i, f := range p.files {
		p.withContext[i] = findReferencesFormat(f, true)
		p.bare[i] = findReferencesFormat(f, false)
	}
	return p
}

// bareSize is how many bytes the block takes with every reference line and
// no context.
func (p findReferencesPlan) bareSize() int {
	if p.failed != "" {
		return len(p.failed)
	}
	n := len(p.head) + len(p.count)
	for _, b := range p.bare {
		n += len(b)
	}
	return n
}

// findReferencesReserve says, for each symbol that will be printed, how many
// bytes the bare blocks after it need, up to the room that is left: the
// symbol's context is kept only in the room beyond that, so a symbol's
// context cannot take the room of the reference lines of the next.
func findReferencesReserve(room int, plans []findReferencesPlan, printed []bool) []int {
	take := make([]int, len(plans))
	for i, p := range plans {
		if printed[i] {
			take[i] = min(p.bareSize(), room)
			room -= take[i]
		}
	}
	reserve := make([]int, len(plans))
	after := 0
	for i := len(plans) - 1; i >= 0; i-- {
		reserve[i] = after
		after += take[i]
	}
	return reserve
}

// findReferencesBlock adds one symbol's references. started is false when
// there was no room for even its heading. cut is true when files were left
// out, which the note names; dropped counts the files printed without their
// context. reserve is the room kept free for the symbols after this one.
func findReferencesBlock(o *output, s findReferencesSymbol, p findReferencesPlan, reserve int) (started, cut bool, dropped int, note string) {
	if len(p.files) == 0 {
		return o.add(p.head), false, 0, ""
	}
	if !o.add(p.head + p.count) {
		return false, false, 0, ""
	}
	files, withContext, bare := p.files, p.withContext, p.bare
	// Context goes first, and for the whole symbol: files are left out only
	// when even their reference lines do not fit.
	if all := strings.Join(withContext, ""); len(all) <= o.room()-reserve && o.add(all) {
		return true, false, 0, ""
	}
	if o.add(strings.Join(bare, "")) {
		return true, false, len(files), ""
	}
	for fi := range files {
		if o.add(bare[fi]) {
			dropped++
			continue
		}
		rest := files[fi:]
		names := make([]string, 0, 8)
		for _, x := range rest[:min(8, len(rest))] {
			names = append(names, x.lines.path)
		}
		more := ""
		if len(rest) > len(names) {
			more = fmt.Sprintf(" and %d more", len(rest)-len(names))
		}
		note = oneLine(fmt.Sprintf("%s: %d files with references not shown: %s%s", s.label(), len(rest), strings.Join(names, ", "), more))
		return true, true, dropped, note
	}
	return true, false, dropped, ""
}

// findReferencesMerge merges one symbol's references into files, in the order
// they first appear: a line that several references or contexts share is kept
// once, and a reference wins over context.
func findReferencesMerge(refs []RepoReference) []*findReferencesFile {
	var files []*findReferencesFile
	byPath := map[string]*findReferencesFile{}
	for _, r := range refs {
		f := byPath[r.Path]
		if f == nil {
			f = &findReferencesFile{
				lines: searchCodeFile{path: r.Path, lines: map[int]searchCodeLine{}},
				byKey: map[string]*findReferencesGroup{},
			}
			byPath[r.Path] = f
			files = append(files, f)
		}
		f.lines.lines[r.Line] = searchCodeLine{text: r.Text, match: true}
		for k, text := range r.ContextBefore {
			f.lines.addContext(r.Line-len(r.ContextBefore)+k, text)
		}
		for k, text := range r.ContextAfter {
			f.lines.addContext(r.Line+1+k, text)
		}
		key := ""
		if r.Symbol != nil {
			key = fmt.Sprintf("%s\x00%s\x00%d\x00%d", r.Symbol.Kind, r.Symbol.NamePath, r.Symbol.StartLine, r.Symbol.EndLine)
		}
		g := f.byKey[key]
		if g == nil {
			g = &findReferencesGroup{enclosing: r.Symbol}
			f.byKey[key] = g
			f.groups = append(f.groups, g)
		}
		dup := false
		for _, n := range g.lines {
			dup = dup || n == r.Line
		}
		if !dup {
			g.lines = append(g.lines, r.Line)
		}
	}
	return files
}

// findReferencesFormat prints a file: its heading, the index of the symbols
// that hold its references, then its lines as search_code prints them.
func findReferencesFormat(f *findReferencesFile, withContext bool) string {
	head, body, _ := strings.Cut(searchCodeFormat(&f.lines, withContext), "\n")
	var sb strings.Builder
	sb.WriteString(head + "\n")
	for _, g := range f.groups {
		nums := make([]string, len(g.lines))
		for i, n := range g.lines {
			nums[i] = fmt.Sprint(n)
		}
		sb.WriteString(strings.Join(nums, ", "))
		if g.enclosing == nil {
			sb.WriteString(" at the top level\n")
		} else {
			fmt.Fprintf(&sb, " in %s %s (%s)\n", g.enclosing.Kind, g.enclosing.NamePath, symbolRange(g.enclosing.StartLine, g.enclosing.EndLine))
		}
	}
	sb.WriteString(body)
	return sb.String()
}
