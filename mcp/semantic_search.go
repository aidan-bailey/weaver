package main

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
)

// searchEntityTypes are the entity types /api/v1/search indexes, in the order
// the tool lists them.
var searchEntityTypes = []string{"work_item", "project", "milestone", "queue", "team", "comment", "attachment"}

// keywordBlindTypes are the entity types full-text search does not cover, in
// the order the fallback note names them, with their plural nouns.
var keywordBlindTypes = []struct{ entityType, plural string }{
	{"project", "projects"},
	{"comment", "comments"},
	{"attachment", "attachments"},
}

const (
	semanticSearchDefaultLimit = 10
	semanticSearchMaxLimit     = 100
	searchSnippetRunes         = 200
	// searchMaxQueryBytes is the endpoint's model.MaxSearchQueryLen, counted
	// in bytes; a longer query fails there as an unexplained HTTP 500.
	searchMaxQueryBytes = 200
)

// semanticSearchTool is registered only for Weaver's assistant (see newServer).
func semanticSearchTool() mcp.Tool {
	return mcp.NewTool("semantic_search",
		mcp.WithDescription("Search Weaver by meaning across the work items, projects, milestones, queues, teams, comments and attachments you can access, with the same search as the Ctrl+K palette. Returns semantic matches first, then keyword matches the semantic search missed, each with a link. If semantic search is off or unavailable, returns keyword matches only and says so. Searches every namespace unless you pass namespace or project; the namespace chosen with set_namespace does not apply."),
		mcp.WithString("query", mcp.Required(), mcp.Description("What to look for, in natural language or keywords (at most 200 bytes)")),
		mcp.WithString("entity_types", mcp.Description("Comma-separated types to return: work_item, project, milestone, queue, team, comment, attachment (default: all)")),
		mcp.WithString("project", mcp.Description("Project key; narrows every type except project to this project. Keys can repeat across namespaces: pass namespace too, or the first project with this key is used")),
		mcp.WithString("namespace", mcp.Description("Namespace slug; narrows every type, projects included, to this namespace")),
		mcp.WithNumber("limit", mcp.Description("Most results per section (default 10, max 100)")),
	)
}

func handleSemanticSearch(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	query := strings.TrimSpace(request.GetString("query", ""))
	if query == "" {
		return mcp.NewToolResultError("query is required"), nil
	}
	if len(query) > searchMaxQueryBytes {
		return mcp.NewToolResultError(fmt.Sprintf("query is too long (%d bytes; the search takes at most %d). Shorten it to its key words.", len(query), searchMaxQueryBytes)), nil
	}
	types, err := parseEntityTypes(request.GetString("entity_types", ""))
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	namespace := strings.TrimSpace(request.GetString("namespace", ""))
	if namespace == "d" { // the default namespace's URL segment, as links show it
		namespace = "default"
	}
	limit := request.GetInt("limit", semanticSearchDefaultLimit)
	if limit <= 0 {
		limit = semanticSearchDefaultLimit
	}
	limit = min(limit, semanticSearchMaxLimit)

	client, err := getClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	res, err := client.SearchAll(SearchParams{
		Query:       query,
		EntityTypes: strings.Join(types, ","),
		Project:     strings.TrimSpace(request.GetString("project", "")),
		Namespace:   namespace,
		Limit:       limit,
	})
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Search failed: %v", err)), nil
	}
	return mcp.NewToolResultText(formatSearch(query, types, limit, res)), nil
}

// parseEntityTypes normalises a comma-separated entity type list (trimmed,
// lowercased, empty parts dropped) and rejects a type the endpoint doesn't index.
func parseEntityTypes(raw string) ([]string, error) {
	var types []string
	for _, part := range strings.Split(raw, ",") {
		t := strings.ToLower(strings.TrimSpace(part))
		if t == "" {
			continue
		}
		if !slices.Contains(searchEntityTypes, t) {
			return nil, fmt.Errorf("Unknown entity type %q. Use one of: %s.", t, strings.Join(searchEntityTypes, ", "))
		}
		types = append(types, t)
	}
	return types, nil
}

// formatSearch renders the response: semantic hits then the keyword hits they
// missed, or, when semantic search is off or failed, the keyword hits alone
// with a note on what keyword search can't find. Each section holds at most
// limit results.
func formatSearch(query string, types []string, limit int, res *SearchResponse) string {
	var sb strings.Builder
	semanticWorks := res.Semantic.Available && res.Semantic.Status != "error"

	if !semanticWorks {
		reason := "Semantic search is turned off"
		if res.Semantic.Available {
			reason = "Semantic search is unavailable right now"
		}
		keyword := capResults(interleaveByType(res.FTS.Results), limit)
		if len(keyword) == 0 {
			fmt.Fprintf(&sb, "%s, and keyword search found no matches for %q.\n", reason, query)
		} else {
			fmt.Fprintf(&sb, "%s, so these are keyword matches for %q (%d):\n", reason, query, len(keyword))
			writeHits(&sb, keyword, false)
		}
		if blind := keywordBlindNote(types); blind != "" {
			fmt.Fprintf(&sb, "\nKeyword search can't find %s.\n", blind)
		}
		return sb.String()
	}

	semantic := capResults(res.Semantic.Results, limit)
	seen := make(map[string]bool, len(semantic))
	for _, r := range semantic {
		seen[r.EntityType+":"+r.EntityID] = true
	}
	var missed []SearchResult
	for _, r := range interleaveByType(res.FTS.Results) {
		if !seen[r.EntityType+":"+r.EntityID] {
			missed = append(missed, r)
		}
	}
	missed = capResults(missed, limit)

	if len(semantic) == 0 && len(missed) == 0 {
		return fmt.Sprintf("No results for %q.\n", query)
	}
	if len(semantic) == 0 {
		fmt.Fprintf(&sb, "No semantic matches for %q.\n", query)
	} else {
		fmt.Fprintf(&sb, "Semantic matches for %q (%d):\n", query, len(semantic))
		writeHits(&sb, semantic, true)
	}
	if len(missed) > 0 {
		fmt.Fprintf(&sb, "\nKeyword matches the semantic search missed (%d):\n", len(missed))
		writeHits(&sb, missed, false)
	}
	return sb.String()
}

// interleaveByType deals results round-robin across entity types, in the order
// each type first appears, keeping each type's own order. The endpoint lists
// keyword hits grouped by source (work items, then teams, queues, milestones),
// so capping that list would drop every other type whenever limit work items
// match.
func interleaveByType(results []SearchResult) []SearchResult {
	var order []string
	byType := map[string][]SearchResult{}
	for _, r := range results {
		if _, ok := byType[r.EntityType]; !ok {
			order = append(order, r.EntityType)
		}
		byType[r.EntityType] = append(byType[r.EntityType], r)
	}
	out := make([]SearchResult, 0, len(results))
	for i := 0; len(out) < len(results); i++ {
		for _, t := range order {
			if i < len(byType[t]) {
				out = append(out, byType[t][i])
			}
		}
	}
	return out
}

func capResults(results []SearchResult, limit int) []SearchResult {
	if len(results) > limit {
		return results[:limit]
	}
	return results
}

// writeHits writes numbered results: a label line, then the snippet and the
// link, each indented and omitted when empty.
func writeHits(sb *strings.Builder, hits []SearchResult, withScore bool) {
	for i, h := range hits {
		fmt.Fprintf(sb, "%d. %s", i+1, searchLabel(h))
		if h.EntityType == "work_item" && h.Status != "" {
			fmt.Fprintf(sb, " · %s", h.Status)
		}
		if withScore {
			fmt.Fprintf(sb, " · score %.2f", h.Score)
		}
		sb.WriteString("\n")
		if snippet := truncateRunes(strings.Join(strings.Fields(h.Content), " "), searchSnippetRunes); snippet != "" {
			fmt.Fprintf(sb, "   %s\n", snippet)
		}
		if h.URL != "" {
			fmt.Fprintf(sb, "   %s\n", h.URL)
		}
	}
}

// searchLabel names a result: KEY-N for a work item, "comment on KEY-N",
// "project KEY", "milestone in KEY". A result missing its key or number falls
// back to its type alone.
func searchLabel(h SearchResult) string {
	if h.ProjectKey == "" {
		return h.EntityType
	}
	switch h.EntityType {
	case "work_item", "comment", "attachment":
		if h.ItemNumber == nil {
			return h.EntityType + " in " + h.ProjectKey
		}
		item := fmt.Sprintf("%s-%d", h.ProjectKey, *h.ItemNumber)
		if h.EntityType == "work_item" {
			return item
		}
		return h.EntityType + " on " + item
	case "project":
		return "project " + h.ProjectKey
	default:
		return h.EntityType + " in " + h.ProjectKey
	}
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// keywordBlindNote lists, as prose, the requested types full-text search can't
// return ("projects, comments or attachments"); every type counts as requested
// when types is empty. It is "" when none of them was requested.
func keywordBlindNote(types []string) string {
	var names []string
	for _, b := range keywordBlindTypes {
		if len(types) == 0 || slices.Contains(types, b.entityType) {
			names = append(names, b.plural)
		}
	}
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	default:
		return strings.Join(names[:len(names)-1], ", ") + " or " + names[len(names)-1]
	}
}
