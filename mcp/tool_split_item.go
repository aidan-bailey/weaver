package main

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
)

// split_item: one work item per linked repository.

func splitItemTool(string) mcp.Tool {
	return rawTool("split_item",
		"Split a work item linked to several repositories into one new item per repository. Each new item takes its repository and blocks the original, which keeps no repository, so each can start its own agent session.",
		`{"type":"object","required":["item"],"properties":{
"item":{"type":"string","description":"Item reference (KEY-N or namespace/KEY-N)"},
"titles":{"type":"object","additionalProperties":{"type":"string"},"description":"New items' titles keyed by repository name or full name; default \"<title> (<repository>)\""}}}`)
}

func handleSplitItem(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args struct {
		Item   string            `json:"item"`
		Titles map[string]string `json:"titles"`
	}
	if err := request.BindArguments(&args); err != nil {
		return mcp.NewToolResultError("invalid arguments: " + err.Error()), nil
	}
	if strings.TrimSpace(args.Item) == "" {
		return mcp.NewToolResultError("item is required"), nil
	}
	c, err := apiClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	var rep report
	loc, err := resolveItem(c, args.Item)
	if err != nil {
		rep.fail(args.Item, err)
		return rep.result(), nil
	}
	nc := c.in(loc.Namespace)
	repos, err := nc.ListItemRepos(loc.Key, loc.Number)
	if err != nil {
		rep.fail(args.Item, fmt.Errorf("listing its repositories: %w", err))
		return rep.result(), nil
	}
	inputs := make([]SplitItemInput, len(repos))
	names := make([]string, len(repos))
	used := map[string]bool{}
	for i, r := range repos {
		names[i] = r.Name
		title, key := args.Titles[r.Name], r.Name
		if r.FullName != nil && *r.FullName != "" {
			names[i] = *r.FullName
			if t, ok := args.Titles[*r.FullName]; ok {
				title, key = t, *r.FullName
			}
		}
		if _, ok := args.Titles[key]; ok {
			used[key] = true
		}
		inputs[i] = SplitItemInput{SourceRepositoryID: r.ID, Title: title}
	}
	// A title keyed by a repository the item is not linked to would be
	// dropped without a word; refuse it instead.
	var unknown []string
	for k := range args.Titles {
		if !used[k] {
			unknown = append(unknown, k)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		rep.fail(args.Item, fmt.Errorf("titles name %s, which %s is not linked to; its repositories: %s",
			strings.Join(unknown, ", "), loc.ID(), strings.Join(names, ", ")))
		return rep.result(), nil
	}

	items, err := nc.SplitWorkItem(loc.Key, loc.Number, inputs)
	if err != nil {
		rep.fail(args.Item, err)
		return rep.result(), nil
	}
	if len(items) == 0 {
		rep.fail(args.Item, fmt.Errorf("the split created no items"))
		return rep.result(), nil
	}
	original := showItem(c, loc)
	for i, it := range items {
		line := fmt.Sprintf("%s %q", showItem(c, itemLoc{projectLoc: loc.projectLoc, Number: it.ItemNumber}), it.Title)
		if i < len(names) {
			line += " (" + names[i] + ")"
		}
		line += " blocks " + original
		if it.URL != "" {
			line += " " + it.URL
		}
		rep.ok("%s", line)
	}
	return rep.result(), nil
}
