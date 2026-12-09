package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
)

// log_time: log time on work items and change logged entries, many at a time.
// The Go names carry "Batch" because the old log_time tool still holds
// logTimeTool and handleLogTime until the switch.

func logTimeBatchTool(string) mcp.Tool {
	return rawTool("log_time",
		"Log time spent on work items, or change a logged entry. Entries run first, then edits, in order; a failure does not stop the rest and nothing is rolled back.",
		`{"type":"object","properties":{
"entries":{"type":"array","items":{"type":"object","required":["item","minutes"],"properties":{
"item":{"type":"string","description":"Item reference (KEY-N or namespace/KEY-N)"},
"minutes":{"type":"integer","minimum":1},
"started_at":{"type":"string","description":"RFC 3339; default now minus minutes"},
"description":{"type":"string"}}}},
"edits":{"type":"array","items":{"type":"object","required":["item","entry_id"],"properties":{
"item":{"type":"string"},
"entry_id":{"type":"string","description":"From get_items with include time"},
"minutes":{"type":"integer","minimum":1},
"started_at":{"type":"string","description":"RFC 3339"},
"description":{"type":"string","description":"An empty string clears it"}}}}}}`)
}

type timeEntryArg struct {
	Item        string `json:"item"`
	Minutes     int    `json:"minutes"`
	StartedAt   string `json:"started_at"`
	Description string `json:"description"`
}

type timeEditArg struct {
	Item        string  `json:"item"`
	EntryID     string  `json:"entry_id"`
	Minutes     *int    `json:"minutes"`
	StartedAt   *string `json:"started_at"`
	Description *string `json:"description"`
}

func handleLogTimeBatch(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args struct {
		Entries []timeEntryArg `json:"entries"`
		Edits   []timeEditArg  `json:"edits"`
	}
	if err := request.BindArguments(&args); err != nil {
		return mcp.NewToolResultError("invalid arguments: " + err.Error()), nil
	}
	for i, e := range args.Entries {
		if strings.TrimSpace(e.Item) == "" {
			return mcp.NewToolResultError(fmt.Sprintf("entries[%d] has no item", i)), nil
		}
		if e.Minutes < 1 {
			return mcp.NewToolResultError(fmt.Sprintf("entries[%d]: minutes must be at least 1", i)), nil
		}
	}
	for i, e := range args.Edits {
		if strings.TrimSpace(e.Item) == "" || strings.TrimSpace(e.EntryID) == "" {
			return mcp.NewToolResultError(fmt.Sprintf("edits[%d] needs item and entry_id", i)), nil
		}
		if e.Minutes == nil && e.StartedAt == nil && e.Description == nil {
			return mcp.NewToolResultError(fmt.Sprintf("edits[%d] changes nothing: give minutes, started_at or description", i)), nil
		}
		if e.Minutes != nil && *e.Minutes < 1 {
			return mcp.NewToolResultError(fmt.Sprintf("edits[%d]: minutes must be at least 1", i)), nil
		}
	}
	if err := checkTargets(len(args.Entries)+len(args.Edits), "entries or edits"); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	c, err := apiClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	var rep report
	for _, e := range args.Entries {
		loc, err := resolveItem(c, e.Item)
		if err != nil {
			rep.fail(e.Item, err)
			continue
		}
		seconds := e.Minutes * 60
		started := strings.TrimSpace(e.StartedAt)
		if started == "" {
			started = time.Now().Add(-time.Duration(seconds) * time.Second).UTC().Format(time.RFC3339)
		}
		entry, err := c.in(loc.Namespace).CreateTimeEntry(loc.Key, loc.Number, CreateTimeEntryParams{
			StartedAt: started, DurationSeconds: seconds, Description: e.Description,
		})
		if err != nil {
			rep.fail(e.Item, err)
			continue
		}
		rep.ok("%s: logged %s (entry %s)", showItem(c, loc), formatMinutes(seconds), entry.ID)
	}
	for _, e := range args.Edits {
		what := e.Item + " entry " + e.EntryID
		loc, err := resolveItem(c, e.Item)
		if err != nil {
			rep.fail(what, err)
			continue
		}
		updates := map[string]any{}
		var changed []string
		if e.Minutes != nil {
			updates["duration_seconds"] = *e.Minutes * 60
			changed = append(changed, formatMinutes(*e.Minutes*60))
		}
		if e.StartedAt != nil {
			updates["started_at"] = *e.StartedAt
			changed = append(changed, "started "+*e.StartedAt)
		}
		if e.Description != nil {
			updates["description"] = *e.Description
			if *e.Description == "" {
				changed = append(changed, "description cleared")
			} else {
				changed = append(changed, "description")
			}
		}
		if _, err := c.in(loc.Namespace).UpdateTimeEntry(loc.Key, loc.Number, e.EntryID, updates); err != nil {
			rep.fail(what, err)
			continue
		}
		rep.ok("%s: entry %s → %s", showItem(c, loc), e.EntryID, strings.Join(changed, ", "))
	}
	return rep.result(), nil
}
