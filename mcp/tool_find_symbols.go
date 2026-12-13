package main

import (
	"context"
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
	path := strings.TrimSpace(args.Path)
	project := strings.TrimSpace(args.Project)
	switch {
	case len(args.Repositories) > 0 && project != "":
		return mcp.NewToolResultError("give repositories or project, not both"), nil
	case len(args.Repositories) == 0 && project == "":
		return mcp.NewToolResultError("give repositories (names, full names or UUIDs) or a project whose repositories to ask"), nil
	case len(args.Repositories) > 0:
		if err := checkSymbolTargets(len(names)*len(args.Repositories), "name and repository pairs"); err != nil {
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
	var run findSymbolsRun
	for i, r := range repos {
		findSymbolsBlock(&out, &run, r.label, names, results[i], args.Body)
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

// findSymbolsBlock adds one repository: its heading and one summary line per
// name, the note of a stop, then a section for each name that has symbols.
func findSymbolsBlock(out *output, run *findSymbolsRun, label string, names []string, r findSymbolsResult, askedBody bool) {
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
	var left []string
	total := 0
	for i, a := range r.answers {
		switch {
		case unanswered(a):
			left = append(left, names[i])
		case a.err != nil:
			fmt.Fprintf(&head, "- %q: FAILED: %s\n", names[i], oneLine(a.err.Error()))
		case len(a.res.Symbols) == 0:
			run.answered++
			fmt.Fprintf(&head, "- %q: no symbols\n", names[i])
		default:
			run.answered++
			total += len(a.res.Symbols)
			fmt.Fprintf(&head, "- %q: %s", names[i], findSymbolsCount(len(a.res.Symbols)))
			if a.res.Truncated {
				head.WriteString("; the API cut the list at 100: narrow with path or give a fuller name path")
			}
			head.WriteString("\n")
		}
	}
	head.WriteString("\n")
	if !out.add(head.String()) {
		run.cut = true
		out.left(fmt.Sprintf("%s: its results (%s) not shown", label, findSymbolsCount(total)))
		return
	}
	if r.stop != nil {
		if note := symbolStopNote(r.stop, left); !out.add(note) {
			out.left(label + ": " + strings.TrimSpace(note))
		}
	}
	for i, a := range r.answers {
		if unanswered(a) || a.err != nil || len(a.res.Symbols) == 0 {
			continue
		}
		title := fmt.Sprintf("### %q", names[i])
		if first != nil && a.res.Commit != first.Commit {
			title += fmt.Sprintf(" · %s (%s)", a.res.Ref, shortCommit(a.res.Commit))
		}
		withBody, bare, bodies := findSymbolsSection(title, a.res, askedBody)
		switch {
		case out.add(withBody):
		case bodies > 0 && out.add(bare):
			run.dropped += bodies
		default:
			run.cut = true
			out.left(fmt.Sprintf("%s: %q (%s) not shown", label, names[i], findSymbolsCount(len(a.res.Symbols))))
		}
	}
}

// findSymbolsSection prints one name's symbols, with their bodies and without
// them, and counts the bodies it holds. With none, the two are the same.
func findSymbolsSection(title string, res *RepoSymbolMatches, askedBody bool) (withBody, bare string, bodies int) {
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
