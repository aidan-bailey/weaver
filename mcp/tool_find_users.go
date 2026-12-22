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
		"Find users or agents by name or email; each prints with the email to pass as a user reference. Without query: who you are (name, email, role) and the Weaver instance.",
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
	if len(query) < 2 {
		// The API answers a shorter query with nobody.
		return mcp.NewToolResultError("query needs at least 2 characters of a name or email"), nil
	}
	users, err := c.SearchUsers(query)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("searching users for %q: %v", query, err)), nil
	}
	// The API's search leaves out the caller.
	you := ""
	if me, err := currentUser(c); err == nil && userMatches(me, query) {
		users, you = append([]User{*me}, users...), me.ID
	}
	var out output
	if len(users) == 0 {
		out.add(fmt.Sprintf("No user matches %q. The search covers you, the people who share a project with you and every active agent, by name or email.\n", query))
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
		if u.ID == you {
			line += " (you)"
		}
		if u.Kind == kindAgent {
			line += " (agent)"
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

// userMatches reports whether query is part of the user's name or email, the
// way the API's search matches.
func userMatches(u *User, query string) bool {
	q := strings.ToLower(query)
	return strings.Contains(strings.ToLower(u.Email), q) || strings.Contains(strings.ToLower(u.DisplayName), q)
}
