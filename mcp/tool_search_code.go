package main

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
)

// search_code: several patterns over several repositories, or over every
// repository of a project, in one call, with context around each match.

const searchCodeDefaultContext = 2

func searchCodeTool(string) mcp.Tool {
	return rawTool("search_code",
		"Search code in Weaver's read-only mirrors: several patterns over several repositories, or every repository of a project, in one call. Results are grouped by repository and file, grep-style: N:text is a match line, N-text a context line.",
		`{"type":"object","required":["queries"],"properties":{
"queries":{"type":"array","items":{"type":"string"},"description":"Patterns, literal unless regex"},
"repositories":{"type":"array","items":{"type":"string"},"description":"Repository names, full names (owner/name) or UUIDs. Give this or project"},
"project":{"type":"string","description":"Search every repository of this project: KEY or namespace/KEY"},
"path":{"type":"string","description":"Only search under this path"},
"ref":{"type":"string","description":"Branch or tag. Default: each repository's default branch"},
"regex":{"type":"boolean","description":"Patterns are POSIX extended regular expressions"},
"ignore_case":{"type":"boolean","description":"Match case-insensitively"},
"context":{"type":"integer","description":"Lines of context around each match, 0 to 5. Default 2"}}}`)
}

type searchCodeArgs struct {
	Queries      []string `json:"queries"`
	Repositories []string `json:"repositories"`
	Project      string   `json:"project"`
	Path         string   `json:"path"`
	Ref          string   `json:"ref"`
	Regex        bool     `json:"regex"`
	IgnoreCase   bool     `json:"ignore_case"`
	Context      *int     `json:"context"`
}

// searchCodeRepo is a repository to search: its ID and how to print it.
type searchCodeRepo struct {
	id, label string
}

// searchCodePair is one query's result in one repository.
type searchCodePair struct {
	res *RepoSearch
	err error
}

type searchCodeLine struct {
	text  string
	match bool
}

// searchCodeFile is every line one repository's searches print for a file:
// matches of all queries and their context, each line once.
type searchCodeFile struct {
	path  string
	lines map[int]searchCodeLine
}

func handleSearchCode(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args searchCodeArgs
	if err := request.BindArguments(&args); err != nil {
		return mcp.NewToolResultError("invalid arguments: " + err.Error()), nil
	}
	if len(args.Queries) == 0 {
		return mcp.NewToolResultError("queries is required: a list of patterns"), nil
	}
	for _, q := range args.Queries {
		if q == "" {
			return mcp.NewToolResultError("a query is empty; give each pattern as text"), nil
		}
	}
	contextLines := searchCodeDefaultContext
	if args.Context != nil {
		contextLines = *args.Context
	}
	if contextLines < 0 || contextLines > 5 {
		return mcp.NewToolResultError(fmt.Sprintf("context %d is out of range; use 0 to 5", contextLines)), nil
	}
	project := strings.TrimSpace(args.Project)
	switch {
	case len(args.Repositories) > 0 && project != "":
		return mcp.NewToolResultError("give repositories or project, not both"), nil
	case len(args.Repositories) == 0 && project == "":
		return mcp.NewToolResultError("give repositories (names, full names or UUIDs) or a project whose repositories to search"), nil
	case len(args.Repositories) > 0:
		if err := checkTargets(len(args.Repositories)*len(args.Queries), "query and repository pairs"); err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
	}
	c, err := apiClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	var repos []searchCodeRepo
	var unresolved []string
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
			repos = append(repos, searchCodeRepo{id: r.ID, label: repoNamed(r).Label})
		}
		if len(repos) == 0 {
			return mcp.NewToolResultError(fmt.Sprintf("project %s has no repositories to search; give repositories instead", project)), nil
		}
		if err := checkTargets(len(repos)*len(args.Queries), "query and repository pairs"); err != nil {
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
				repos = append(repos, searchCodeRepo{id: n.ID, label: n.Label})
			}
		}
		if len(repos) == 0 {
			return mcp.NewToolResultError(strings.Join(unresolved, "\n")), nil
		}
	}

	nq := len(args.Queries)
	pairs := parallelMap(len(repos)*nq, func(i int) searchCodePair {
		res, err := c.RepoSearch(repos[i/nq].id, args.Queries[i%nq], args.Ref, args.Path, args.Regex, args.IgnoreCase, contextLines)
		return searchCodePair{res: res, err: err}
	})

	var out output
	if contextLines > 0 {
		out.add("Match lines read N:text and context lines N-text; -- separates lines far apart.\n\n")
	}
	for _, u := range unresolved {
		out.add("FAILED " + u + "\n\n")
	}
	failed := 0
	full := false // the result has no room for more files
	contextDropped := 0
	for ri, r := range repos {
		rs := pairs[ri*nq : (ri+1)*nq]
		head := searchCodeHeader(r, args.Queries, rs)
		for _, p := range rs {
			if p.err != nil {
				failed++
			}
		}
		files := searchCodeGroup(rs)
		if full {
			block := head
			if len(files) > 0 {
				block += fmt.Sprintf("Files not shown: the result is full (%d files with matches).\n\n", len(files))
			}
			if !out.add(block) {
				out.left(fmt.Sprintf("%s: its results (%d files with matches)", r.label, len(files)))
			}
			continue
		}
		if !out.add(head) {
			full = true
			out.left(fmt.Sprintf("%s: its results (%d files with matches)", r.label, len(files)))
			continue
		}
		for fi, f := range files {
			if out.add(searchCodeFormat(f, true)) {
				continue
			}
			if contextLines > 0 && out.add(searchCodeFormat(f, false)) {
				contextDropped++
				continue
			}
			full = true
			rest := files[fi:]
			names := make([]string, 0, 8)
			for _, x := range rest[:min(8, len(rest))] {
				names = append(names, x.path)
			}
			more := ""
			if len(rest) > len(names) {
				more = fmt.Sprintf(" and %d more", len(rest)-len(names))
			}
			out.left(fmt.Sprintf("%s: %d files with matches not shown: %s%s", r.label, len(rest), strings.Join(names, ", "), more))
			break
		}
	}
	if contextDropped > 0 {
		out.left(fmt.Sprintf("the context of %d files, to fit (their match lines are shown)", contextDropped))
	}
	if full || contextDropped > 0 {
		out.left("to see more, narrow with path, search fewer repositories or queries at once, or lower context")
	}
	if failed == len(pairs) {
		return mcp.NewToolResultError(out.text()), nil
	}
	return out.result(), nil
}

// searchCodeHeader prints a repository's heading and one line per query:
// its match count, that it failed, or that the API cut its matches short.
func searchCodeHeader(r searchCodeRepo, queries []string, rs []searchCodePair) string {
	var sb strings.Builder
	sb.WriteString("## " + r.label)
	for _, p := range rs {
		if p.err == nil {
			fmt.Fprintf(&sb, " · %s (%s) · %s", p.res.Ref, shortCommit(p.res.Commit), syncedLine(p.res.SyncedAt))
			break
		}
	}
	sb.WriteString("\n")
	for qi, p := range rs {
		q := queries[qi]
		switch {
		case p.err != nil:
			fmt.Fprintf(&sb, "- %q: FAILED: %v\n", q, p.err)
		case len(p.res.Matches) == 0:
			fmt.Fprintf(&sb, "- %q: no matches\n", q)
		default:
			paths := map[string]bool{}
			for _, m := range p.res.Matches {
				paths[m.Path] = true
			}
			fmt.Fprintf(&sb, "- %q: %s in %s", q, searchCodeCount(len(p.res.Matches), "match", "matches"), searchCodeCount(len(paths), "file", "files"))
			if p.res.Truncated {
				sb.WriteString("; the API cut its matches short (it returns at most 200, 20 per file): narrow the query or path")
			}
			sb.WriteString("\n")
		}
	}
	sb.WriteString("\n")
	return sb.String()
}

func searchCodeCount(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// searchCodeGroup merges one repository's results into files, in the order
// they first appear: a line that several matches or contexts share is kept
// once, and a match wins over context.
func searchCodeGroup(rs []searchCodePair) []*searchCodeFile {
	var files []*searchCodeFile
	byPath := map[string]*searchCodeFile{}
	for _, p := range rs {
		if p.err != nil {
			continue
		}
		for _, m := range p.res.Matches {
			f := byPath[m.Path]
			if f == nil {
				f = &searchCodeFile{path: m.Path, lines: map[int]searchCodeLine{}}
				byPath[m.Path] = f
				files = append(files, f)
			}
			f.lines[m.Line] = searchCodeLine{text: m.Text, match: true}
			for k, text := range m.ContextBefore {
				f.addContext(m.Line-len(m.ContextBefore)+k, text)
			}
			for k, text := range m.ContextAfter {
				f.addContext(m.Line+1+k, text)
			}
		}
	}
	return files
}

func (f *searchCodeFile) addContext(n int, text string) {
	if n < 1 {
		return
	}
	if _, ok := f.lines[n]; !ok {
		f.lines[n] = searchCodeLine{text: text}
	}
}

// searchCodeFormat prints a file's lines in order, with or without its
// context lines.
func searchCodeFormat(f *searchCodeFile, withContext bool) string {
	nums := make([]int, 0, len(f.lines))
	hasContext := false
	for n, l := range f.lines {
		if !l.match {
			hasContext = true
			if !withContext {
				continue
			}
		}
		nums = append(nums, n)
	}
	sort.Ints(nums)
	var sb strings.Builder
	sb.WriteString("### " + f.path)
	if hasContext && !withContext {
		sb.WriteString(" (context left out to fit)")
	}
	sb.WriteString("\n")
	separate := withContext && hasContext
	prev := 0
	for _, n := range nums {
		l := f.lines[n]
		if separate && prev > 0 && n > prev+1 {
			sb.WriteString("--\n")
		}
		mark := "-"
		if l.match {
			mark = ":"
		}
		fmt.Fprintf(&sb, "%d%s%s\n", n, mark, l.text)
		prev = n
	}
	sb.WriteString("\n")
	return sb.String()
}
