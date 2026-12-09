package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
)

// find_users: who you are, or the users matching a name or email fragment.

func findUsersTool(string) mcp.Tool {
	return rawTool("find_users",
		"Find users by name or email; each prints with the email to pass as a user reference. Without query: who you are (name, email, role) and the Weaver instance.",
		`{"type":"object","properties":{
"query":{"type":"string","description":"Part of a name or email"}}}`)
}

func handleFindUsers(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args struct {
		Query string `json:"query"`
	}
	if err := request.BindArguments(&args); err != nil {
		return mcp.NewToolResultError("invalid arguments: " + err.Error()), nil
	}
	query := strings.TrimSpace(args.Query)
	c, err := apiClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	if query == "" {
		me, err := c.GetMe()
		if err != nil {
			return mcp.NewToolResultError("looking up the current user: " + err.Error()), nil
		}
		return mcp.NewToolResultText(fmt.Sprintf("You are %s <%s>, role %s, on the Weaver instance at %s.\n",
			me.DisplayName, me.Email, me.GlobalRole, c.baseURL)), nil
	}
	users, err := c.SearchUsers(query)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("searching users for %q: %v", query, err)), nil
	}
	var out output
	if len(users) == 0 {
		out.add(fmt.Sprintf("No user matches %q. The search covers users who share a project with you, by name or email.\n", query))
		return out.result(), nil
	}
	out.add(fmt.Sprintf("Users matching %q (%d):\n\n", query, len(users)))
	shown := 0
	for _, u := range users {
		line := "- " + u.DisplayName
		if u.Email != "" {
			line += " <" + u.Email + ">"
		} else {
			// Nothing else identifies this user.
			line += " (user id " + u.ID + ")"
		}
		if !out.add(line + "\n") {
			break
		}
		shown++
	}
	if shown < len(users) {
		out.left(fmt.Sprintf("%d more users: call find_users with a longer query", len(users)-shown))
	}
	return out.result(), nil
}
