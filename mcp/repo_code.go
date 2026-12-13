package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
)

// The API calls that read code from Weaver's read-only git mirror of a
// repository, which read_code and search_code use.
// The routes are scoped to the repository, not to a namespace, so the paths
// carry no namespace prefix.

type RepoBranch struct {
	Name   string `json:"name"`
	Commit string `json:"commit"`
}

type RepoBranches struct {
	DefaultBranch string       `json:"default_branch"`
	Branches      []RepoBranch `json:"branches"`
	Tags          []RepoBranch `json:"tags"`
	Truncated     bool         `json:"truncated"`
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
	// ContextBefore and ContextAfter are the lines just before and after
	// the match, in file order, when the search asked for context.
	ContextBefore []string `json:"context_before,omitempty"`
	ContextAfter  []string `json:"context_after,omitempty"`
}

type RepoSearch struct {
	Ref       string            `json:"ref"`
	Commit    string            `json:"commit"`
	Matches   []RepoSearchMatch `json:"matches"`
	Truncated bool              `json:"truncated"`
	SyncedAt  *string           `json:"synced_at"`
}

// RepoSymbol is a symbol of the language server's answer: a file's outline
// entry, or a find result (which carries its Path). Members are Children.
type RepoSymbol struct {
	Name      string       `json:"name"`
	NamePath  string       `json:"name_path"`
	Kind      string       `json:"kind"`
	Path      string       `json:"path,omitempty"`
	StartLine int          `json:"start_line"`
	EndLine   int          `json:"end_line"`
	Body      *string      `json:"body,omitempty"`
	Children  []RepoSymbol `json:"children,omitempty"`
}

// RepoSymbols is a file's outline.
type RepoSymbols struct {
	Ref       string       `json:"ref"`
	Commit    string       `json:"commit"`
	SyncedAt  *string      `json:"synced_at"`
	Path      string       `json:"path"`
	Symbols   []RepoSymbol `json:"symbols"`
	Truncated bool         `json:"truncated"`
}

// RepoSymbolMatches is where a name is defined: the symbols that match it,
// each with its Path.
type RepoSymbolMatches struct {
	Ref       string       `json:"ref"`
	Commit    string       `json:"commit"`
	SyncedAt  *string      `json:"synced_at"`
	Symbols   []RepoSymbol `json:"symbols"`
	Truncated bool         `json:"truncated"`
}

// RepoEnclosingSymbol is the symbol that contains a reference.
type RepoEnclosingSymbol struct {
	NamePath  string `json:"name_path"`
	Kind      string `json:"kind"`
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line"`
}

// RepoReference is one use of a symbol, with the lines around it. Symbol is
// nil for a use outside any symbol.
type RepoReference struct {
	Path          string               `json:"path"`
	Line          int                  `json:"line"`
	Text          string               `json:"text"`
	ContextBefore []string             `json:"context_before"`
	ContextAfter  []string             `json:"context_after"`
	Symbol        *RepoEnclosingSymbol `json:"symbol,omitempty"`
}

// RepoReferences is every use of a symbol.
type RepoReferences struct {
	Ref        string          `json:"ref"`
	Commit     string          `json:"commit"`
	SyncedAt   *string         `json:"synced_at"`
	References []RepoReference `json:"references"`
	Truncated  bool            `json:"truncated"`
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

// RepoSearch searches a repository's code at ref, under path when given, and
// asks for up to contextLines (0 to 5) lines of context around each match.
func (c *Client) RepoSearch(repoID, query, ref, path string, regex, ignoreCase bool, contextLines int) (*RepoSearch, error) {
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
	if contextLines > 0 {
		q.Set("context", strconv.Itoa(contextLines))
	}
	var out RepoSearch
	if err := c.repoGet(repoID, "search", q, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RepoSymbols outlines the file at path on the repository's default branch.
func (c *Client) RepoSymbols(repoID, path string) (*RepoSymbols, error) {
	q := url.Values{}
	q.Set("path", path)
	var out RepoSymbols
	if err := c.repoGet(repoID, "symbols", q, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RepoFindSymbols finds the symbols called name (a name or a name path) on the
// repository's default branch, under path when given, with their source when
// body is set, and those whose name contains it when substring is set.
func (c *Client) RepoFindSymbols(repoID, name, path string, body, substring bool) (*RepoSymbolMatches, error) {
	q := url.Values{}
	q.Set("name", name)
	setIfNotEmpty(q, "path", path)
	if body {
		q.Set("body", "true")
	}
	if substring {
		q.Set("substring", "true")
	}
	var out RepoSymbolMatches
	if err := c.repoGet(repoID, "symbols/find", q, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RepoSymbolReferences lists the uses of the symbol called name (a name path)
// defined in the file path, on the repository's default branch.
func (c *Client) RepoSymbolReferences(repoID, name, path string) (*RepoReferences, error) {
	q := url.Values{}
	q.Set("name", name)
	q.Set("path", path)
	var out RepoReferences
	if err := c.repoGet(repoID, "symbols/references", q, &out); err != nil {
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
