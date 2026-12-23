package main

import (
	"fmt"
	"slices"
	"strings"
)

// searchEntityTypes are the entity types the tool searches, in the order it
// lists them. /api/v1/search also knows github_issue, left out on purpose: the
// tool must not hand agents issue text, which strangers write, and adding the
// type would do that.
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
