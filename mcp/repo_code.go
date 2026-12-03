package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
)

// Tools that read code from Weaver's read-only git mirror of a repository.
// The routes are scoped to the repository, not to a namespace, so the paths
// carry no namespace prefix.

const repoCodeDescriptionSuffix = " The repository ID comes from list_project_repositories. " +
	"ref is a branch or tag (default: the repository's default branch). " +
	"Results come from Weaver's read-only mirror of the repository, so this reads the code without going to GitHub."

type RepoBranch struct {
	Name   string `json:"name"`
	Commit string `json:"commit"`
}

type RepoBranches struct {
	DefaultBranch string       `json:"default_branch"`
	Branches      []RepoBranch `json:"branches"`
	SyncedAt      *string      `json:"synced_at"`
}

type RepoTreeEntry struct {
	Path string `json:"path"`
	Type string `json:"type"`
	Size *int64 `json:"size,omitempty"`
}

type RepoTree struct {
	Ref       string          `json:"ref"`
	Commit    string          `json:"commit"`
	Path      string          `json:"path"`
	Entries   []RepoTreeEntry `json:"entries"`
	Truncated bool            `json:"truncated"`
	SyncedAt  *string         `json:"synced_at"`
}

type RepoFile struct {
	Ref        string  `json:"ref"`
	Commit     string  `json:"commit"`
	Path       string  `json:"path"`
	Size       int64   `json:"size"`
	Binary     bool    `json:"binary"`
	Content    string  `json:"content"`
	TotalLines int     `json:"total_lines"`
	StartLine  int     `json:"start_line"`
	EndLine    int     `json:"end_line"`
	Truncated  bool    `json:"truncated"`
	SyncedAt   *string `json:"synced_at"`
}

type RepoSearchMatch struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Text string `json:"text"`
}

type RepoSearch struct {
	Ref       string            `json:"ref"`
	Commit    string            `json:"commit"`
	Matches   []RepoSearchMatch `json:"matches"`
	Truncated bool              `json:"truncated"`
	SyncedAt  *string           `json:"synced_at"`
}

// repoGet calls a repository-scoped code route and decodes the response's
// data object into out.
func (c *Client) repoGet(repoID, route string, q url.Values, out any) error {
	path := "/api/v1/repositories/" + url.PathEscape(repoID) + "/" + route
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	data, err := c.doRequest("GET", path, nil)
	if err != nil {
		return err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	if err := json.Unmarshal(resp.Data, out); err != nil {
		return fmt.Errorf("decode %s: %w", route, err)
	}
	return nil
}

func (c *Client) RepoBranches(repoID string) (*RepoBranches, error) {
	var out RepoBranches
	if err := c.repoGet(repoID, "branches", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) RepoTree(repoID, path, ref string, recursive bool) (*RepoTree, error) {
	q := url.Values{}
	setIfNotEmpty(q, "path", path)
	setIfNotEmpty(q, "ref", ref)
	if recursive {
		q.Set("recursive", "true")
	}
	var out RepoTree
	if err := c.repoGet(repoID, "tree", q, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) RepoFile(repoID, path, ref string, startLine, endLine int) (*RepoFile, error) {
	q := url.Values{}
	q.Set("path", path)
	setIfNotEmpty(q, "ref", ref)
	if startLine > 0 {
		q.Set("start_line", strconv.Itoa(startLine))
	}
	if endLine > 0 {
		q.Set("end_line", strconv.Itoa(endLine))
	}
	var out RepoFile
	if err := c.repoGet(repoID, "file", q, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) RepoSearch(repoID, query, ref, path string, regex, ignoreCase bool) (*RepoSearch, error) {
	q := url.Values{}
	q.Set("q", query)
	setIfNotEmpty(q, "ref", ref)
	setIfNotEmpty(q, "path", path)
	if regex {
		q.Set("regex", "true")
	}
	if ignoreCase {
		q.Set("ignore_case", "true")
	}
	var out RepoSearch
	if err := c.repoGet(repoID, "search", q, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func setIfNotEmpty(q url.Values, key, value string) {
	if value != "" {
		q.Set(key, value)
	}
}

// syncedLine says when the mirror last synced, so a reader can judge how fresh
// the code it saw is.
func syncedLine(syncedAt *string) string {
	if syncedAt == nil || *syncedAt == "" {
		return "Mirror last synced: unknown"
	}
	return "Mirror last synced: " + *syncedAt
}

func shortCommit(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

func listRepositoryBranchesTool() mcp.Tool {
	return mcp.NewTool("list_repository_branches",
		mcp.WithDescription("List the branches of a source repository and mark its default branch."+repoCodeDescriptionSuffix),
		mcp.WithString("repository_id", mcp.Required(), mcp.Description("Repository UUID from list_project_repositories")),
	)
}

func listRepositoryFilesTool() mcp.Tool {
	return mcp.NewTool("list_repository_files",
		mcp.WithDescription("List the files and directories at a path in a source repository."+repoCodeDescriptionSuffix),
		mcp.WithString("repository_id", mcp.Required(), mcp.Description("Repository UUID from list_project_repositories")),
		mcp.WithString("path", mcp.Description("Directory to list, relative to the repository root (default: the root)")),
		mcp.WithString("ref", mcp.Description("Branch or tag (default: the default branch)")),
		mcp.WithBoolean("recursive", mcp.Description("List everything under the path, not just its direct children")),
	)
}

func readRepositoryFileTool() mcp.Tool {
	return mcp.NewTool("read_repository_file",
		mcp.WithDescription("Read a text file from a source repository, with line numbers. Long files are cut; continue with start_line."+repoCodeDescriptionSuffix),
		mcp.WithString("repository_id", mcp.Required(), mcp.Description("Repository UUID from list_project_repositories")),
		mcp.WithString("path", mcp.Required(), mcp.Description("File path relative to the repository root")),
		mcp.WithString("ref", mcp.Description("Branch or tag (default: the default branch)")),
		mcp.WithNumber("start_line", mcp.Description("First line to return, 1-based (default 1)")),
		mcp.WithNumber("end_line", mcp.Description("Last line to return, inclusive (default: as much as fits)")),
	)
}

func searchRepositoryCodeTool() mcp.Tool {
	return mcp.NewTool("search_repository_code",
		mcp.WithDescription("Search the text of a source repository's files and return matching lines as path:line: text."+repoCodeDescriptionSuffix),
		mcp.WithString("repository_id", mcp.Required(), mcp.Description("Repository UUID from list_project_repositories")),
		mcp.WithString("query", mcp.Required(), mcp.Description("Text to search for (a literal string unless regex is set)")),
		mcp.WithString("ref", mcp.Description("Branch or tag (default: the default branch)")),
		mcp.WithString("path", mcp.Description("Only search under this path")),
		mcp.WithBoolean("regex", mcp.Description("Treat query as a regular expression")),
		mcp.WithBoolean("ignore_case", mcp.Description("Match case-insensitively")),
	)
}

func handleListRepositoryBranches(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	client, err := getClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	repoID, err := request.RequireString("repository_id")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	res, err := client.RepoBranches(repoID)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Failed to list branches: %v", err)), nil
	}
	if len(res.Branches) == 0 {
		return mcp.NewToolResultText("The repository has no branches.\n" + syncedLine(res.SyncedAt) + "\n"), nil
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "Branches (%d), default: %s\n%s\n\n", len(res.Branches), res.DefaultBranch, syncedLine(res.SyncedAt))
	for _, b := range res.Branches {
		fmt.Fprintf(&sb, "- %s %s", b.Name, shortCommit(b.Commit))
		if b.Name == res.DefaultBranch {
			sb.WriteString(" (default)")
		}
		sb.WriteString("\n")
	}
	return mcp.NewToolResultText(sb.String()), nil
}

func handleListRepositoryFiles(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	client, err := getClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	repoID, err := request.RequireString("repository_id")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	res, err := client.RepoTree(repoID, request.GetString("path", ""), request.GetString("ref", ""), request.GetBool("recursive", false))
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Failed to list files: %v", err)), nil
	}

	where := res.Path
	if where == "" {
		where = "/"
	}
	if len(res.Entries) == 0 {
		return mcp.NewToolResultText(fmt.Sprintf("No entries at %s on %s (%s).\n%s\n", where, res.Ref, shortCommit(res.Commit), syncedLine(res.SyncedAt))), nil
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "%s on %s (%s), %d entries:\n%s\n\n", where, res.Ref, shortCommit(res.Commit), len(res.Entries), syncedLine(res.SyncedAt))
	for _, e := range res.Entries {
		// Pad the type so paths line up for the common dir/file case.
		fmt.Fprintf(&sb, "%-4s %s", e.Type, e.Path)
		if e.Size != nil {
			fmt.Fprintf(&sb, " (%d bytes)", *e.Size)
		}
		sb.WriteString("\n")
	}
	if res.Truncated {
		sb.WriteString("\nThe listing was truncated; list a narrower path to see the rest.\n")
	}
	return mcp.NewToolResultText(sb.String()), nil
}

func handleReadRepositoryFile(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	client, err := getClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	repoID, err := request.RequireString("repository_id")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	path, err := request.RequireString("path")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	res, err := client.RepoFile(repoID, path, request.GetString("ref", ""), request.GetInt("start_line", 0), request.GetInt("end_line", 0))
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Failed to read file: %v", err)), nil
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "%s on %s (%s)\n%s\n", res.Path, res.Ref, shortCommit(res.Commit), syncedLine(res.SyncedAt))
	if res.Binary {
		fmt.Fprintf(&sb, "This file is binary (%d bytes); its content is not shown.\n", res.Size)
		return mcp.NewToolResultText(sb.String()), nil
	}
	if res.Content == "" {
		if res.TotalLines == 0 {
			sb.WriteString("The file is empty.\n")
		} else {
			// A start_line past the end of a file that has lines.
			noun := "lines"
			if res.TotalLines == 1 {
				noun = "line"
			}
			fmt.Fprintf(&sb, "No lines in that range; the file has %d %s.\n", res.TotalLines, noun)
		}
		return mcp.NewToolResultText(sb.String()), nil
	}

	fmt.Fprintf(&sb, "Lines %d-%d of %d\n\n", res.StartLine, res.EndLine, res.TotalLines)
	lines := strings.Split(strings.TrimSuffix(res.Content, "\n"), "\n")
	for i, line := range lines {
		fmt.Fprintf(&sb, "%6d\t%s\n", res.StartLine+i, line)
	}
	if res.Truncated {
		fmt.Fprintf(&sb, "\n[Truncated. Continue with start_line=%d of %d lines.]\n", res.EndLine+1, res.TotalLines)
	}
	return mcp.NewToolResultText(sb.String()), nil
}

func handleSearchRepositoryCode(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	client, err := getClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	repoID, err := request.RequireString("repository_id")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	query, err := request.RequireString("query")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	res, err := client.RepoSearch(repoID, query, request.GetString("ref", ""), request.GetString("path", ""),
		request.GetBool("regex", false), request.GetBool("ignore_case", false))
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Failed to search: %v", err)), nil
	}
	if len(res.Matches) == 0 {
		return mcp.NewToolResultText(fmt.Sprintf("No matches for %q on %s (%s).\n%s\n", query, res.Ref, shortCommit(res.Commit), syncedLine(res.SyncedAt))), nil
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "%d matches for %q on %s (%s):\n%s\n\n", len(res.Matches), query, res.Ref, shortCommit(res.Commit), syncedLine(res.SyncedAt))
	for _, m := range res.Matches {
		fmt.Fprintf(&sb, "%s:%d: %s\n", m.Path, m.Line, m.Text)
	}
	if res.Truncated {
		sb.WriteString("\nThe results were truncated; narrow the query or path to see more.\n")
	}
	return mcp.NewToolResultText(sb.String()), nil
}
