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

// Tools that search and read repository memories: the topic files Claude
// keeps per repository, with their version history. Search spans every
// repository the caller can read, so its route carries no repository ID; the
// two read routes are scoped to one repository.

type MemoryRepoRef struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	NamespaceSlug string `json:"namespace_slug"`
}

type MemorySearchHit struct {
	Repository     MemoryRepoRef `json:"repository"`
	Path           string        `json:"path"`
	VersionID      string        `json:"version_id"`
	Version        int           `json:"version"`
	CurrentVersion int           `json:"current_version"`
	Status         string        `json:"status"`
	Author         string        `json:"author"`
	CreatedAt      string        `json:"created_at"`
	DeletedAt      *string       `json:"deleted_at"`
	Snippet        string        `json:"snippet"`
}

type MemorySearch struct {
	Results   []MemorySearchHit `json:"results"`
	Truncated bool              `json:"truncated"`
}

type MemoryFile struct {
	Path      string `json:"path"`
	Version   int    `json:"version"`
	VersionID string `json:"version_id"`
	Content   string `json:"content"`
	Author    string `json:"author"`
	UpdatedAt string `json:"updated_at"`
}

type MemoryVersion struct {
	ID      string `json:"id"`
	Path    string `json:"path"`
	Version int    `json:"version"`
	Deleted bool   `json:"deleted"`
	Author  string `json:"author"`
	User    *struct {
		ID          string `json:"id"`
		DisplayName string `json:"display_name"`
	} `json:"user"`
	CreatedAt string  `json:"created_at"`
	Content   *string `json:"content"`
}

func (c *Client) SearchMemories(query, repoID string, limit int) (*MemorySearch, error) {
	q := url.Values{}
	q.Set("q", query)
	setIfNotEmpty(q, "repository_id", repoID)
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	data, err := c.doRequest("GET", "/api/v1/memories/search?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var out MemorySearch
	if err := json.Unmarshal(resp.Data, &out); err != nil {
		return nil, fmt.Errorf("decode memory search: %w", err)
	}
	return &out, nil
}

func (c *Client) MemoryFile(repoID, path string) (*MemoryFile, error) {
	q := url.Values{}
	q.Set("path", path)
	var out MemoryFile
	if err := c.repoGet(repoID, "memories/file", q, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) MemoryVersion(repoID, versionID string) (*MemoryVersion, error) {
	var out MemoryVersion
	if err := c.repoGet(repoID, "memories/versions/"+url.PathEscape(versionID), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func searchMemoriesTool() mcp.Tool {
	return mcp.NewTool("search_memories",
		mcp.WithDescription("Search repository memories (Claude's memory topic files) across every repository you can read, including older versions and deleted files, beyond the MEMORY.md loaded at session start. Use a few distinctive keywords; \"quoted phrases\", or, and -exclude work. Each file appears once: its current version if that matches, else the newest matching older version. For committed docs and CLAUDE.md, use search_repository_code. Read a hit in full with read_memory."),
		mcp.WithString("query", mcp.Required(), mcp.Description("Keywords to search for")),
		mcp.WithString("repository_id", mcp.Description("Only search this repository (UUID from list_project_repositories or a previous result)")),
		mcp.WithNumber("limit", mcp.Description("Most files to return (default 10, max 50)")),
	)
}

func readMemoryTool() mcp.Tool {
	return mcp.NewTool("read_memory",
		mcp.WithDescription("Read a repository memory file in full: its current version by path, or any version by version_id (from search_memories)."),
		mcp.WithString("repository_id", mcp.Required(), mcp.Description("Repository UUID from list_project_repositories or a search_memories result")),
		mcp.WithString("path", mcp.Description("Memory file path; reads its current version. Give this or version_id, not both")),
		mcp.WithString("version_id", mcp.Description("Version UUID from search_memories; reads that version. Give this or path, not both")),
	)
}

// dayOf is the date part of an RFC 3339 timestamp.
func dayOf(ts string) string {
	if len(ts) > 10 {
		return ts[:10]
	}
	return ts
}

func memoryStatusLabel(h MemorySearchHit) string {
	switch {
	case h.DeletedAt != nil:
		return fmt.Sprintf("v%d (deleted %s)", h.Version, dayOf(*h.DeletedAt))
	case h.Version == h.CurrentVersion:
		return fmt.Sprintf("v%d (current)", h.Version)
	default:
		return fmt.Sprintf("v%d of %d (superseded)", h.Version, h.CurrentVersion)
	}
}

func handleSearchMemories(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	client, err := getClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	query, err := request.RequireString("query")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	res, err := client.SearchMemories(query, request.GetString("repository_id", ""), request.GetInt("limit", 0))
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Failed to search memories: %v", err)), nil
	}
	if len(res.Results) == 0 {
		return mcp.NewToolResultText(fmt.Sprintf("No memories match %q. Use distinctive keywords; common words are ignored.\n", query)), nil
	}

	noun := "memories"
	if len(res.Results) == 1 {
		noun = "memory"
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "Found %d %s for %q:\n", len(res.Results), noun, query)
	for i, h := range res.Results {
		fmt.Fprintf(&sb, "\n%d. %s/%s · %s · %s · %s · %s\n", i+1, h.Repository.NamespaceSlug, h.Repository.Name,
			h.Path, memoryStatusLabel(h), h.Author, dayOf(h.CreatedAt))
		fmt.Fprintf(&sb, "   repository_id: %s · version_id: %s\n", h.Repository.ID, h.VersionID)
		if snippet := strings.Join(strings.Fields(h.Snippet), " "); snippet != "" {
			fmt.Fprintf(&sb, "   %s\n", snippet)
		}
	}
	if res.Truncated {
		sb.WriteString("\nMore matches exist; narrow the query or raise limit (max 50).\n")
	}
	return mcp.NewToolResultText(sb.String()), nil
}

func handleReadMemory(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	client, err := getClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	repoID, err := request.RequireString("repository_id")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	path := request.GetString("path", "")
	versionID := request.GetString("version_id", "")
	if (path == "") == (versionID == "") {
		return mcp.NewToolResultError("Give exactly one of path or version_id."), nil
	}

	if path != "" {
		res, err := client.MemoryFile(repoID, path)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("Failed to read memory: %v", err)), nil
		}
		return mcp.NewToolResultText(fmt.Sprintf("%s · v%d · %s · %s\n\n%s", res.Path, res.Version, res.Author, dayOf(res.UpdatedAt), res.Content)), nil
	}

	res, err := client.MemoryVersion(repoID, versionID)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Failed to read memory: %v", err)), nil
	}
	if res.Deleted || res.Content == nil {
		return mcp.NewToolResultText(fmt.Sprintf("%s was deleted at v%d (%s).\n", res.Path, res.Version, dayOf(res.CreatedAt))), nil
	}
	author := res.Author
	if res.User != nil && res.User.DisplayName != "" {
		author += " (" + res.User.DisplayName + ")"
	}
	return mcp.NewToolResultText(fmt.Sprintf("%s · v%d · %s · %s\n\n%s", res.Path, res.Version, author, dayOf(res.CreatedAt), *res.Content)), nil
}
