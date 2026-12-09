package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
)

// find_memories: search repository memories and read the best matches in
// full, or read named memory files.

const findMemoriesMaxLimit = 50

func findMemoriesTool(string) mcp.Tool {
	return rawTool("find_memories",
		"Search repository memories (the topic files Claude keeps per repository) across every repository you can read, by meaning and keywords. Returns facts, each marked valid or no longer valid with what replaced it, then the matching files in full, best first. With repository and paths or version_ids, reads those files. For committed docs and CLAUDE.md, use search_code.",
		`{"type":"object","properties":{
"query":{"type":"string","description":"A short question or a few distinctive keywords"},
"repository":{"type":"string","description":"Repository name, full name or UUID: search only it, or read from it"},
"limit":{"type":"integer","description":"Most facts and most files, each (default 10, max 50)"},
"paths":{"type":"array","items":{"type":"string"},"description":"Memory file paths to read at their current version; needs repository"},
"version_ids":{"type":"array","items":{"type":"string"},"description":"Versions to read, from a search result; needs repository"},
"start_line":{"type":"integer","description":"Read the files from this line on: how to continue a file cut at the size limit"}}}`)
}

type findMemoriesArgs struct {
	Query      string   `json:"query"`
	Repository string   `json:"repository"`
	Limit      int      `json:"limit"`
	Paths      []string `json:"paths"`
	VersionIDs []string `json:"version_ids"`
	StartLine  int      `json:"start_line"`
}

// memoryRead is one memory file read in full, or why it could not be.
type memoryRead struct {
	label   string // the path or version ID asked for
	head    string
	content string
	err     error
}

func handleFindMemories(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args findMemoriesArgs
	if err := request.BindArguments(&args); err != nil {
		return mcp.NewToolResultError("invalid arguments: " + err.Error()), nil
	}
	query := strings.TrimSpace(args.Query)
	args.Repository = strings.TrimSpace(args.Repository)
	reads := len(args.Paths) + len(args.VersionIDs)
	switch {
	case query != "" && reads > 0:
		return mcp.NewToolResultError("give query to search, or paths or version_ids to read, not both"), nil
	case query == "" && reads == 0:
		return mcp.NewToolResultError("give query to search memories, or repository with paths or version_ids to read memory files"), nil
	case reads > 0 && args.Repository == "":
		return mcp.NewToolResultError("paths and version_ids need repository: the name, full name or UUID of the repository the files belong to"), nil
	case args.StartLine < 0 || (args.StartLine > 1 && reads == 0):
		return mcp.NewToolResultError("start_line is a line number from 1, and applies only when reading paths or version_ids"), nil
	case args.Limit < 0 || args.Limit > findMemoriesMaxLimit:
		return mcp.NewToolResultError(fmt.Sprintf("limit must be 1 to %d", findMemoriesMaxLimit)), nil
	}
	if reads > 0 {
		if err := checkTargets(reads, "memory files"); err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
	}
	c, err := apiClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	var repo named
	if args.Repository != "" {
		if repo, err = resolveRepository(c, args.Repository); err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
	}
	if reads > 0 {
		return findMemoriesRead(c, repo.ID, args), nil
	}
	return findMemoriesSearch(c, repo.ID, query, args.Limit), nil
}

// findMemoriesRead reads the files args names, in order, in full while they
// fit; the first is cut when even it does not, with the call that reads on
// from the cut (start_line).
func findMemoriesRead(c *Client, repoID string, args findMemoriesArgs) *mcp.CallToolResult {
	np := len(args.Paths)
	reads := parallelMap(np+len(args.VersionIDs), func(i int) memoryRead {
		if i < np {
			return memoryReadPath(c, repoID, args.Paths[i])
		}
		return memoryReadVersion(c, repoID, args.VersionIDs[i-np])
	})
	var out output
	out.add("# Memories of " + args.Repository + "\n\n")
	failed, printed, cutOne := 0, 0, false
	var leftPaths, leftVersions []string
	for i, r := range reads {
		if r.err != nil {
			failed++
			out.add(fmt.Sprintf("## %s\n\nFAILED: %v\n\n", r.label, r.err))
			continue
		}
		if cutOne {
			// Nothing follows a cut file: the reader would take it for the file's end.
			if i < np {
				leftPaths = append(leftPaths, r.label)
			} else {
				leftVersions = append(leftVersions, r.label)
			}
			continue
		}
		content, first := strings.TrimRight(r.content, "\n"), 1
		if args.StartLine > 1 {
			lines := strings.Split(content, "\n")
			if args.StartLine > len(lines) {
				out.add(fmt.Sprintf("%s\n\n(The file has %d lines; nothing from line %d on.)\n\n", r.head, len(lines), args.StartLine))
				printed++
				continue
			}
			first = args.StartLine
			content = strings.Join(lines[first-1:], "\n")
			r.head += fmt.Sprintf("\nfrom line %d of %d", first, len(lines))
		}
		if out.add(r.head + "\n\n" + content + "\n\n") {
			printed++
			continue
		}
		if printed == 0 && out.room() >= readCodeMinRoom {
			part, _ := cutToLines(content, out.room()-len(r.head)-400)
			next := first + strings.Count(part, "\n") + 1
			call := map[string]any{"repository": args.Repository, "start_line": next}
			if i < np {
				call["paths"] = []string{r.label}
			} else {
				call["version_ids"] = []string{r.label}
			}
			raw, _ := json.Marshal(call)
			out.add(fmt.Sprintf("%s\n\n%s\n[Cut at the size limit, before line %d.]\n\n", r.head, part, next))
			out.left(fmt.Sprintf("the rest of %s: find_memories %s", r.label, raw))
			printed++
			cutOne = true
			continue
		}
		if i < np {
			leftPaths = append(leftPaths, r.label)
		} else {
			leftVersions = append(leftVersions, r.label)
		}
	}
	if len(leftPaths)+len(leftVersions) > 0 {
		call := map[string]any{"repository": args.Repository}
		if len(leftPaths) > 0 {
			call["paths"] = leftPaths
		}
		if len(leftVersions) > 0 {
			call["version_ids"] = leftVersions
		}
		raw, _ := json.Marshal(call)
		out.left(fmt.Sprintf("%d files that did not fit: find_memories %s", len(leftPaths)+len(leftVersions), raw))
	}
	if failed == len(reads) {
		return mcp.NewToolResultError(out.text())
	}
	return out.result()
}

func memoryReadPath(c *Client, repoID, path string) memoryRead {
	v, err := c.MemoryFile(repoID, path)
	if err != nil {
		return memoryRead{label: path, err: err}
	}
	return memoryReadOf(path, v)
}

func memoryReadVersion(c *Client, repoID, versionID string) memoryRead {
	v, err := c.MemoryVersion(repoID, versionID)
	if err != nil {
		return memoryRead{label: versionID, err: err}
	}
	return memoryReadOf(versionID, v)
}

// memoryReadOf renders one version, read by path or by ID: the API replies
// to both with the same shape.
func memoryReadOf(label string, v *MemoryVersion) memoryRead {
	if v.Deleted || v.Content == nil {
		return memoryRead{
			label:   label,
			head:    fmt.Sprintf("## %s · v%d\nversion_id: %s", v.Path, v.Version, v.ID),
			content: fmt.Sprintf("%s was deleted at v%d (%s).", v.Path, v.Version, dayOf(v.CreatedAt)),
		}
	}
	author := v.Author
	if v.User != nil && v.User.DisplayName != "" {
		author += " (" + v.User.DisplayName + ")"
	}
	return memoryRead{
		label:   label,
		head:    fmt.Sprintf("## %s · v%d · %s · %s\nversion_id: %s", v.Path, v.Version, author, dayOf(v.CreatedAt), v.ID),
		content: *v.Content,
	}
}

// findMemoriesSearch searches, prints the facts, then the matching files in
// full, best first, while they fit, and lists the rest. Only the best match
// of each file is read in full; its other versions are listed.
func findMemoriesSearch(c *Client, repoID, query string, limit int) *mcp.CallToolResult {
	res, err := c.SearchMemories(query, repoID, limit)
	if err != nil {
		return mcp.NewToolResultError("searching memories: " + err.Error())
	}
	refs := map[string]string{}
	refOf := func(r MemoryRepoRef) string {
		if ref, ok := refs[r.ID]; ok {
			return ref
		}
		refs[r.ID] = memoryRepositoryRef(c, r.ID, r.Name)
		return refs[r.ID]
	}

	hits := res.Results
	listLines := make([]string, len(hits))
	best := make([]bool, len(hits))
	seen := map[string]bool{}
	for i, h := range hits {
		key := h.Repository.ID + "\x00" + h.Path
		best[i] = !seen[key]
		seen[key] = true
		listLines[i] = fmt.Sprintf("- %d. %s · %s · %s · version_id %s", i+1, refOf(h.Repository), h.Path, memoryStatusLabel(h), h.VersionID)
		if !best[i] {
			listLines[i] += " (another version of a file above)"
		}
		listLines[i] += "\n"
	}
	// reserve[i] is the room the listing of hits i and after can need.
	reserve := make([]int, len(hits)+1)
	for i := len(hits) - 1; i >= 0; i-- {
		reserve[i] = reserve[i+1] + len(listLines[i])
	}
	const headings = 300

	var out output
	showFacts := res.Facts != nil && len(res.Facts.Results) > 0
	if res.Facts != nil && res.Facts.Mode == "catching_up" {
		out.add("Facts for this repository are still being extracted; showing file matches only.\n\n")
	}
	if showFacts {
		var sb strings.Builder
		writeMemoryFacts(&sb, query, res.Facts)
		facts := sb.String()
		for _, f := range res.Facts.Results {
			facts = strings.ReplaceAll(facts, "repository_id: "+f.Repository.ID, "repository: "+refOf(f.Repository))
		}
		part, cut := cutToLines(facts, out.room()-reserve[0]-headings)
		out.add(part)
		if cut {
			out.add("\n")
			out.left("facts past the size limit: narrow the query or lower limit")
		}
	}
	if len(hits) == 0 {
		if !showFacts {
			out.add(fmt.Sprintf("No memories match %q. Use distinctive keywords; common words are ignored.\n", query))
		}
		return out.result()
	}
	if showFacts {
		out.add("\n")
	}
	out.add(fmt.Sprintf("Files (%d) for %q, best first:\n", len(hits), query))

	// Read the best matches in waves, best first, while more can fit.
	var queue []int
	for i := range hits {
		if best[i] {
			queue = append(queue, i)
		}
	}
	shown := make([]bool, len(hits))
	readErr := map[int]error{}
	for len(queue) > 0 && out.room()-reserve[queue[0]+1]-headings >= 500 {
		wave := queue[:min(readConcurrency, len(queue))]
		queue = queue[len(wave):]
		reads := parallelMap(len(wave), func(k int) memoryRead {
			h := hits[wave[k]]
			return memoryReadVersion(c, h.Repository.ID, h.VersionID)
		})
		for k, i := range wave {
			if reads[k].err != nil {
				readErr[i] = reads[k].err
				continue
			}
			h := hits[i]
			block := fmt.Sprintf("\n### %d. %s · %s · %s · %s · %s\nversion_id: %s\n\n%s\n", i+1, refOf(h.Repository), h.Path,
				memoryStatusLabel(h), h.Author, dayOf(h.CreatedAt), h.VersionID, strings.TrimRight(reads[k].content, "\n"))
			if len(block) <= out.room()-reserve[i+1]-headings {
				out.add(block)
				shown[i] = true
			}
		}
	}

	var rest []int
	for i := range hits {
		if !shown[i] {
			rest = append(rest, i)
		}
	}
	if len(rest) > 0 {
		var sb strings.Builder
		fmt.Fprintf(&sb, "\nNot shown in full (%d):\n", len(rest))
		for _, i := range rest {
			line := listLines[i]
			if err := readErr[i]; err != nil {
				line = strings.TrimSuffix(line, "\n") + " (could not be read: " + oneLine(err.Error()) + ")\n"
			}
			sb.WriteString(line)
		}
		if _, cut := out.addCut(sb.String()); cut {
			out.left("the end of the list of files not shown: lower limit or narrow the query")
		}
		first := hits[rest[0]]
		call, _ := json.Marshal(map[string]any{"repository": refOf(first.Repository), "version_ids": []string{first.VersionID}})
		out.left(fmt.Sprintf("%d matching files not shown in full (listed above). Read them with find_memories, e.g. %s; version_ids of one repository go in one call", len(rest), call))
	}
	if res.Truncated {
		out.left("more matches: narrow the query or raise limit (max 50)")
	}
	return out.result()
}

// memoryRepositoryRef names a repository so that resolveRepository finds it
// again: by name when no other visible repository answers to it, else by
// full name, else by ID.
func memoryRepositoryRef(c *Client, id, name string) string {
	repos, err := lookup("repos|*", false, func() ([]named, error) {
		// The cache entry resolveRepository fills, built the same way.
		list, err := c.ListAllRepositories()
		if err != nil {
			return nil, err
		}
		out := make([]named, len(list))
		for i, r := range list {
			out[i] = repoNamed(r)
		}
		return out, nil
	})
	if err != nil || name == "" {
		return id
	}
	answering := func(ref string) int {
		n := 0
		for _, r := range repos {
			for _, alias := range r.Names {
				if strings.EqualFold(alias, ref) {
					n++
					break
				}
			}
		}
		return n
	}
	for _, r := range repos {
		if r.ID != id {
			continue
		}
		if answering(name) == 1 {
			return name
		}
		if len(r.Names) > 1 && answering(r.Names[1]) == 1 {
			return r.Names[1]
		}
		break
	}
	return id
}
