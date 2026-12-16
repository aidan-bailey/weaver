package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/mark3labs/mcp-go/mcp"
)

// read_code: files, directory listings, branches and tags of one repository,
// read from Weaver's mirror, several paths in one call.

func readCodeTool(string) mcp.Tool {
	return rawTool("read_code",
		"Read files and list directories of a repository from Weaver's copy, with line numbers, many paths in one call. A directory path returns its listing. branches: true lists branches and tags. Paths print in order and share the result's size limit; a file cut short says the start_line that continues it.",
		`{"type":"object","required":["repository"],"properties":{
"repository":{"type":"string","description":"Repository name, full name (owner/name) or UUID"},
"ref":{"type":"string","description":"Branch or tag. Default: the default branch"},
"paths":{"type":"array","items":{"type":"object","required":["path"],"properties":{
"path":{"type":"string","description":"File or directory from the repository root; \"\" is the root"},
"start_line":{"type":"integer","description":"First line, 1-based"},
"end_line":{"type":"integer","description":"Last line, inclusive"},
"recursive":{"type":"boolean","description":"For a directory: list every file under it"}}},"description":"Paths to read, in order"},
"branches":{"type":"boolean","description":"List branches and tags"}}}`)
}

type readCodePath struct {
	Path      string `json:"path"`
	StartLine int    `json:"start_line,omitempty"`
	EndLine   int    `json:"end_line,omitempty"`
	Recursive bool   `json:"recursive,omitempty"`
}

type readCodeArgs struct {
	Repository string         `json:"repository"`
	Ref        string         `json:"ref,omitempty"`
	Paths      []readCodePath `json:"paths,omitempty"`
	Branches   bool           `json:"branches,omitempty"`
}

// readCodeRead is one path as the API answered it: a file, a directory
// listing, or an error.
type readCodeRead struct {
	file *RepoFile
	tree *RepoTree
	err  error
}

// readCodeMinRoom is the least room a file or listing starts in when it
// cannot be shown whole; with less, it is left for the next call.
const readCodeMinRoom = 1000

func handleReadCode(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args readCodeArgs
	if err := request.BindArguments(&args); err != nil {
		return mcp.NewToolResultError("invalid arguments: " + err.Error()), nil
	}
	args.Repository = strings.TrimSpace(args.Repository)
	if args.Repository == "" {
		return mcp.NewToolResultError("repository is required: a name, full name (owner/name) or UUID"), nil
	}
	if len(args.Paths) == 0 && !args.Branches {
		return mcp.NewToolResultError("nothing to read: give paths (\"\" lists the root), or branches: true"), nil
	}
	if len(args.Paths) > 0 {
		if err := checkTargets(len(args.Paths), "paths"); err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
	}
	for _, p := range args.Paths {
		if p.StartLine < 0 || p.EndLine < 0 {
			return mcp.NewToolResultError(fmt.Sprintf("%s: start_line and end_line must be 1 or more", readCodeName(p.Path))), nil
		}
		if p.StartLine > 0 && p.EndLine > 0 && p.EndLine < p.StartLine {
			return mcp.NewToolResultError(fmt.Sprintf("%s: end_line %d is before start_line %d", readCodeName(p.Path), p.EndLine, p.StartLine)), nil
		}
	}
	c, err := apiClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	repo, err := resolveRepository(c, args.Repository)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	var out output
	out.add("# " + repo.Label + "\n\n")
	succeeded, failed := 0, 0
	exhausted := false

	if args.Branches {
		b, err := c.RepoBranches(repo.ID)
		switch {
		case err != nil:
			failed++
			out.add(fmt.Sprintf("## Branches and tags\n\nFAILED: %v\n\n", err))
		default:
			succeeded++
			if _, cut := out.addCut(readCodeBranches(b)); cut {
				exhausted = true
				out.left("the rest of the branches and tags: call read_code with branches: true alone")
			}
		}
	}

	reads := parallelMap(len(args.Paths), func(i int) readCodeRead {
		return loadReadCodePath(c, repo.ID, args.Ref, args.Paths[i])
	})

	var next []readCodePath // the paths the next call reads: a continuation, then those not reached
	var notReached []string
	for i, p := range args.Paths {
		name := readCodeName(p.Path)
		if exhausted {
			next = append(next, p)
			notReached = append(notReached, name)
			continue
		}
		r := reads[i]
		switch {
		case r.err != nil:
			failed++
			if !out.add(fmt.Sprintf("## %s\n\nFAILED: %v\n\n", name, r.err)) {
				exhausted = true
				next = append(next, p)
				notReached = append(notReached, name)
			}
		case r.tree != nil:
			cut, started := readCodeTree(&out, name, r.tree)
			if !started {
				exhausted = true
				next = append(next, p)
				notReached = append(notReached, name)
				continue
			}
			succeeded++
			if cut {
				exhausted = true
				out.left(name + ": the listing was cut at the size limit; list a narrower path")
			}
		default:
			cont, started := readCodeFile(&out, name, r.file, p)
			if !started {
				exhausted = true
				next = append(next, p)
				notReached = append(notReached, name)
				continue
			}
			succeeded++
			if cont > 0 {
				exhausted = true
				rest := p
				rest.StartLine = cont
				next = append([]readCodePath{rest}, next...)
				out.left(fmt.Sprintf("%s from line %d: continue with start_line %d", name, cont, cont))
			}
		}
	}
	if len(notReached) > 0 {
		shown := notReached
		more := ""
		if len(shown) > 30 {
			more = fmt.Sprintf(" and %d more", len(shown)-30)
			shown = shown[:30]
		}
		out.left("paths not reached: " + strings.Join(shown, ", ") + more)
	}
	if len(next) > 0 {
		call, _ := json.Marshal(readCodeArgs{Repository: args.Repository, Ref: args.Ref, Paths: next})
		if len(call) <= 1200 {
			out.left("the call that reads the rest: read_code " + string(call))
		} else {
			out.left("call read_code again with the paths named above")
		}
	}
	if succeeded == 0 && failed > 0 {
		return mcp.NewToolResultError(out.text()), nil
	}
	return out.result(), nil
}

// readCodeName prints a path as given, the root as "/".
func readCodeName(path string) string {
	if p := strings.Trim(strings.TrimSpace(path), "/"); p != "" {
		return p
	}
	return "/"
}

// loadReadCodePath reads one path. The file route answers a directory as it
// answers a missing path (404 path_not_found), and the tree route answers a
// file with that file's entry alone, so a path is read as a file first and
// listed when that fails, unless it looks like a directory ("", a trailing
// slash, or recursive), when it is listed first.
func loadReadCodePath(c *Client, repoID, ref string, p readCodePath) readCodeRead {
	raw := strings.TrimSpace(p.Path)
	path := strings.Trim(raw, "/")
	if path == "" || p.Recursive || strings.HasSuffix(raw, "/") {
		tree, err := c.RepoTree(repoID, path, ref, p.Recursive)
		if err != nil {
			return readCodeRead{err: err}
		}
		if len(tree.Entries) == 1 && tree.Entries[0].Path == path && tree.Entries[0].Type == "file" {
			file, err := c.RepoFile(repoID, path, ref, p.StartLine, p.EndLine)
			return readCodeRead{file: file, err: err}
		}
		return readCodeRead{tree: tree}
	}
	file, err := c.RepoFile(repoID, path, ref, p.StartLine, p.EndLine)
	if err != nil && strings.Contains(err.Error(), "error_key path_not_found") {
		if tree, terr := c.RepoTree(repoID, path, ref, false); terr == nil {
			return readCodeRead{tree: tree}
		}
	}
	return readCodeRead{file: file, err: err}
}

func readCodeBranches(b *RepoBranches) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "## Branches and tags\nDefault branch: %s · %s\n\nBranches (%d):\n", b.DefaultBranch, syncedLine(b.SyncedAt), len(b.Branches))
	for _, br := range b.Branches {
		fmt.Fprintf(&sb, "- %s %s", br.Name, shortCommit(br.Commit))
		if br.Name == b.DefaultBranch {
			sb.WriteString(" (default)")
		}
		sb.WriteString("\n")
	}
	if len(b.Tags) == 0 {
		sb.WriteString("\nTags: none.\n")
	} else {
		fmt.Fprintf(&sb, "\nTags (%d):\n", len(b.Tags))
		for _, t := range b.Tags {
			fmt.Fprintf(&sb, "- %s %s\n", t.Name, shortCommit(t.Commit))
		}
	}
	if b.Truncated {
		sb.WriteString("\nThe API cut these lists short.\n")
	}
	sb.WriteString("\n")
	return sb.String()
}

// readCodeTree adds a directory listing, cut on an entry when it does not
// fit. started is false when there was too little room to begin it.
func readCodeTree(o *output, name string, t *RepoTree) (cut, started bool) {
	head := fmt.Sprintf("## %s · %s (%s) · %s\n", name, t.Ref, shortCommit(t.Commit), syncedLine(t.SyncedAt))
	if len(t.Entries) == 0 {
		return false, o.add(head + "No entries.\n\n")
	}
	head += fmt.Sprintf("Directory, %d entries", len(t.Entries))
	if t.Truncated {
		head += " (the API stopped listing here: list a narrower path for the rest)"
	}
	head += "\n\n"
	var body strings.Builder
	for _, e := range t.Entries {
		fmt.Fprintf(&body, "%-4s %s", e.Type, e.Path)
		if e.Size != nil {
			fmt.Fprintf(&body, " (%d bytes)", *e.Size)
		}
		body.WriteString("\n")
	}
	if o.add(head + body.String() + "\n") {
		return false, true
	}
	if o.room() < readCodeMinRoom {
		return false, false
	}
	part, _ := cutToLines(body.String(), o.room()-len(head)-120)
	n := 0
	if part != "" {
		n = strings.Count(part, "\n") + 1
	}
	o.add(head + part + "\n" + fmt.Sprintf("[Cut at the size limit: %d of %d entries shown. List a narrower path for the rest.]\n\n", n, len(t.Entries)))
	return true, true
}

// readCodeFile adds a file with line numbers, as many lines as fit. cont is
// the start_line that continues a file cut short (0 when it is whole), and
// started is false when there was too little room to begin it.
func readCodeFile(o *output, name string, f *RepoFile, want readCodePath) (cont int, started bool) {
	head := fmt.Sprintf("## %s · %s (%s) · %s\n", name, f.Ref, shortCommit(f.Commit), syncedLine(f.SyncedAt))
	if f.Binary {
		return 0, o.add(head + fmt.Sprintf("This file is binary (%d bytes); its content is not shown.\n\n", f.Size))
	}
	if f.Content == "" {
		msg := "The file is empty.\n\n"
		if f.TotalLines > 0 {
			msg = noLinesText(f.TotalLines)
		}
		return 0, o.add(head + msg)
	}

	lines := strings.Split(strings.TrimSuffix(f.Content, "\n"), "\n")
	wantEnd := f.TotalLines
	if want.EndLine > 0 && want.EndLine < wantEnd {
		wantEnd = want.EndLine
	}
	return addNumberedLines(o, head, lines, f.StartLine, f.TotalLines, wantEnd, "")
}

// noLinesText says a range asked for holds no line of a file of total lines.
func noLinesText(total int) string {
	noun := "lines"
	if total == 1 {
		noun = "line"
	}
	return fmt.Sprintf("No lines in that range; the file has %d %s.\n\n", total, noun)
}

// addNumberedLines adds head, a "Lines a-b of total" line and lines, numbered
// from first, as many as fit, cut on a line boundary; a first line longer than
// the room shows its start. wantEnd is the last line asked for. cont is the
// line a cut continues from (0 when every line to wantEnd was shown), and
// started is false when nothing was added because too little room was left.
// notes, each line ending in a newline, follow the numbered lines when every
// line to wantEnd was shown.
func addNumberedLines(o *output, head string, lines []string, first, total, wantEnd int, notes string) (cont int, started bool) {
	rangeLine := func(end int) string { return fmt.Sprintf("Lines %d-%d of %d\n\n", first, end, total) }
	// The range printed never has more digits than the last line's, and the
	// cut notice fits in the 160 bytes kept for it.
	budget := o.room() - len(head) - len(rangeLine(first+len(lines)-1)) - len(notes) - 160
	var body strings.Builder
	shown := first - 1 // the last line number printed
	for i, line := range lines {
		n := first + i
		row := fmt.Sprintf("%6d\t%s\n", n, line)
		if body.Len()+len(row) > budget {
			if i == 0 && budget >= readCodeMinRoom {
				// One line longer than the room: print its start.
				keep := budget - 120
				for keep > 0 && !utf8.RuneStart(line[keep]) {
					keep--
				}
				fmt.Fprintf(&body, "%6d\t%s\n[Line %d is cut: %d more characters not shown.]\n", n, line[:keep], n, len(line)-keep)
				shown = n
			}
			break
		}
		body.WriteString(row)
		shown = n
	}

	if shown >= wantEnd {
		o.add(head + rangeLine(shown) + body.String() + notes + "\n")
		return 0, true
	}
	if budget < readCodeMinRoom || shown < first {
		return 0, false
	}
	cont = shown + 1
	o.add(head + rangeLine(shown) + body.String() +
		fmt.Sprintf("[Cut: lines %d-%d not shown. Continue with start_line=%d.]\n\n", cont, wantEnd, cont))
	return cont, true
}
