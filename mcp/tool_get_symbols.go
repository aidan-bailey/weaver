package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
)

// get_symbols: the outline of files of one repository, from the language
// server on the mirror's default branch, several files in one call.

func getSymbolsTool(string) mcp.Tool {
	return rawTool("get_symbols",
		"Outline files of one repository: each file's symbols (functions, types, methods, members) with line ranges, from a language server on the default branch. Read a range with read_code.",
		`{"type":"object","required":["repository","paths"],"properties":{
"repository":{"type":"string","description":"Repository name, full name (owner/name) or UUID"},
"paths":{"type":"array","items":{"type":"string"},"description":"Files, from the repository root"}}}`)
}

type getSymbolsArgs struct {
	Repository string   `json:"repository"`
	Paths      []string `json:"paths"`
}

func handleGetSymbols(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args getSymbolsArgs
	if err := request.BindArguments(&args); err != nil {
		return mcp.NewToolResultError("invalid arguments: " + err.Error()), nil
	}
	args.Repository = strings.TrimSpace(args.Repository)
	if args.Repository == "" {
		return mcp.NewToolResultError("repository is required: a name, full name (owner/name) or UUID"), nil
	}
	var paths []string
	seen := map[string]bool{}
	for _, raw := range args.Paths {
		p := cleanSymbolPath(raw)
		if p == "" {
			return mcp.NewToolResultError("a path is blank; give each file from the repository root"), nil
		}
		if !seen[p] {
			seen[p] = true
			paths = append(paths, p)
		}
	}
	if err := checkSymbolTargets(len(paths), "paths"); err != nil {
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

	answers, stop := runSymbolTargets(len(paths), func(i int) (*RepoSymbols, error) {
		return c.RepoSymbols(repo.ID, paths[i])
	})

	var out output
	out.add("# " + repo.Label + "\n\n")
	succeeded := 0
	exhausted := false
	var notReached, stopped []string
	for i, p := range paths {
		a := answers[i]
		if !a.asked || (stop != nil && a.err != nil && !symbolTargetFailure(a.err)) {
			stopped = append(stopped, p)
			continue
		}
		if exhausted {
			notReached = append(notReached, p)
			continue
		}
		if a.err != nil {
			if !out.add(fmt.Sprintf("## %s\n\nFAILED: %s\n\n", p, oneLine(a.err.Error()))) {
				exhausted = true
				notReached = append(notReached, p)
			}
			continue
		}
		cut, started := getSymbolsFile(&out, p, a.res)
		if !started {
			exhausted = true
			notReached = append(notReached, p)
			continue
		}
		succeeded++
		if cut {
			exhausted = true
		}
	}
	// A stop's note goes first when the result has no room for it: it says
	// what to do about the files the language server would not answer. The
	// call to the rest follows, shortened to leave it room; the paths are
	// named only when the call is too long to print.
	stopLeft := ""
	if stop != nil {
		if note := symbolStopNote(stop, stopped); !out.add(note) {
			stopLeft = symbolStopLeft("", stop, stopped)
			out.left(stopLeft)
		}
	}
	if len(notReached) > 0 {
		room := restCallRoom(stopLeft)
		call, _ := json.Marshal(getSymbolsArgs{Repository: args.Repository, Paths: notReached})
		if len(call) <= room {
			out.left("the call that reads the rest: get_symbols " + string(call))
		} else {
			out.left("paths not reached: " + capList(notReached, max(room-restCallFixedText, 200)))
			out.left("call get_symbols again with the paths not reached, in the order named above")
		}
	}
	if succeeded == 0 {
		return mcp.NewToolResultError(out.text()), nil
	}
	return out.result(), nil
}

// getSymbolsLines prints a file's symbols one to a line, members indented
// under their parent.
func getSymbolsLines(symbols []RepoSymbol, depth int, lines *[]string) {
	for _, s := range symbols {
		*lines = append(*lines, fmt.Sprintf("%s%s %s %s", strings.Repeat("  ", depth), s.Kind, s.NamePath, symbolRange(s.StartLine, s.EndLine)))
		getSymbolsLines(s.Children, depth+1, lines)
	}
}

// getSymbolsFile adds one file's outline, cut on a line when it does not fit
// whole. started is false when there was too little room to begin it.
func getSymbolsFile(o *output, path string, s *RepoSymbols) (cut, started bool) {
	head := fmt.Sprintf("## %s · %s (%s) · %s\n", path, s.Ref, shortCommit(s.Commit), syncedLine(s.SyncedAt))
	if len(s.Symbols) == 0 {
		return false, o.add(head + "No symbols.\n\n")
	}
	var lines []string
	getSymbolsLines(s.Symbols, 0, &lines)
	body := strings.Join(lines, "\n") + "\n"
	tail := ""
	if s.Truncated {
		tail = "The API cut this list: it holds the first 1,000 symbols.\n"
	}
	if o.add(head + body + tail + "\n") {
		return false, true
	}
	if o.room() < readCodeMinRoom {
		return false, false
	}
	// 200 bytes are kept for the two notes.
	part, _ := cutToLines(body, o.room()-len(head)-200)
	if part == "" {
		return false, false
	}
	shown := strings.Count(part, "\n") + 1
	o.add(head + part + "\n" +
		fmt.Sprintf("[Cut at the size limit: %d of %d symbols shown. find_symbols with path finds one by name.]\n", shown, len(lines)) +
		tail + "\n")
	return true, true
}
