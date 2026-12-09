package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// The API calls and formatting for repository memories, which find_memories
// uses: the topic files Claude keeps per repository, with their version history. Search spans every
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

type MemoryFactSource struct {
	Path      string `json:"path"`
	Version   int    `json:"version"`
	VersionID string `json:"version_id"`
}

type MemoryFactRef struct {
	ID   string `json:"id"`
	Fact string `json:"fact"`
}

type MemoryFactHit struct {
	ID            string             `json:"id"`
	Kind          string             `json:"kind"`
	Fact          string             `json:"fact"`
	Valid         bool               `json:"valid"`
	CurrentIn     []string           `json:"current_in"`
	Repository    MemoryRepoRef      `json:"repository"`
	InvalidatedBy *MemoryFactSource  `json:"invalidated_by"`
	ReplacedBy    []MemoryFactRef    `json:"replaced_by"`
	Sources       []MemoryFactSource `json:"sources"`
}

type MemoryFactSearch struct {
	Mode      string          `json:"mode"`
	Results   []MemoryFactHit `json:"results"`
	Truncated bool            `json:"truncated"`
}

type MemorySearch struct {
	// Facts is nil from a Weaver that predates fact search.
	Facts     *MemoryFactSearch `json:"facts"`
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

// maxFactSources is how many of a fact's sources the output lists, newest
// last as the API orders them.
const maxFactSources = 3

func writeMemoryFacts(sb *strings.Builder, query string, facts *MemoryFactSearch) {
	fmt.Fprintf(sb, "Facts (%d) for %q:\n", len(facts.Results), query)
	if facts.Mode == "keyword" {
		sb.WriteString("   (matched by keyword only: meaning search is unavailable right now)\n")
	}
	for i, f := range facts.Results {
		repo := f.Repository.NamespaceSlug + "/" + f.Repository.Name
		// Where a fact is stated follows current_in alone, whatever its
		// validity: empty means historical, and an invalid fact a live file
		// still states is not.
		location := "historical"
		if len(f.CurrentIn) > 0 {
			location = "current in " + strings.Join(f.CurrentIn, ", ")
		}
		if f.Valid {
			fmt.Fprintf(sb, "%d. ✓ valid · %s\n", i+1, f.Fact)
		} else {
			fmt.Fprintf(sb, "%d. ✗ no longer valid · %s\n", i+1, f.Fact)
			if len(f.ReplacedBy) > 0 {
				replacements := make([]string, len(f.ReplacedBy))
				for j, r := range f.ReplacedBy {
					replacements[j] = r.Fact
				}
				fmt.Fprintf(sb, "   replaced by: %s", strings.Join(replacements, "; "))
				if f.InvalidatedBy != nil {
					fmt.Fprintf(sb, " (%s v%d)", f.InvalidatedBy.Path, f.InvalidatedBy.Version)
				}
				sb.WriteString("\n")
			} else if f.InvalidatedBy != nil {
				fmt.Fprintf(sb, "   contradicted by %s v%d\n", f.InvalidatedBy.Path, f.InvalidatedBy.Version)
			}
		}
		fmt.Fprintf(sb, "   %s · %s · repository_id: %s\n", repo, location, f.Repository.ID)
		writeFactSources(sb, f.Sources)
	}
	if facts.Truncated {
		sb.WriteString("\nMore facts exist; narrow the query or raise limit (max 50).\n")
	}
}

func writeFactSources(sb *strings.Builder, sources []MemoryFactSource) {
	if len(sources) == 0 {
		return
	}
	shown := sources
	if len(shown) > maxFactSources {
		shown = shown[len(shown)-maxFactSources:]
	}
	parts := make([]string, len(shown))
	for i, src := range shown {
		parts[i] = fmt.Sprintf("%s v%d (version_id: %s)", src.Path, src.Version, src.VersionID)
	}
	fmt.Fprintf(sb, "   stated in: %s", strings.Join(parts, ", "))
	if more := len(sources) - len(shown); more > 0 {
		fmt.Fprintf(sb, " · and %d more", more)
	}
	sb.WriteString("\n")
}
