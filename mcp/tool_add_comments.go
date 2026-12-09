package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
)

// add_comments: add comments to work items and edit them, many at a time.

func addCommentsTool(string) mcp.Tool {
	return rawTool("add_comments",
		"Add comments to work items, or change a comment's text. Comments run first, then edits, in order; a failure does not stop the rest and nothing is rolled back.",
		`{"type":"object","properties":{
"comments":{"type":"array","items":{"type":"object","required":["item","body"],"properties":{
"item":{"type":"string","description":"Item reference (KEY-N or namespace/KEY-N)"},
"body":{"type":"string","description":"Markdown"},
"internal":{"type":"boolean","description":"Hidden from external users (default false)"}}}},
"edits":{"type":"array","items":{"type":"object","required":["item","comment_id","body"],"properties":{
"item":{"type":"string"},
"comment_id":{"type":"string","description":"From get_items"},
"body":{"type":"string","description":"The new text"}}}}}}`)
}

type newCommentArg struct {
	Item     string `json:"item"`
	Body     string `json:"body"`
	Internal bool   `json:"internal"`
}

type commentEditArg struct {
	Item      string `json:"item"`
	CommentID string `json:"comment_id"`
	Body      string `json:"body"`
}

func handleAddComments(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args struct {
		Comments []newCommentArg  `json:"comments"`
		Edits    []commentEditArg `json:"edits"`
	}
	if err := request.BindArguments(&args); err != nil {
		return mcp.NewToolResultError("invalid arguments: " + err.Error()), nil
	}
	for i, cm := range args.Comments {
		if strings.TrimSpace(cm.Item) == "" || strings.TrimSpace(cm.Body) == "" {
			return mcp.NewToolResultError(fmt.Sprintf("comments[%d] needs item and body", i)), nil
		}
	}
	for i, e := range args.Edits {
		if strings.TrimSpace(e.Item) == "" || strings.TrimSpace(e.CommentID) == "" || strings.TrimSpace(e.Body) == "" {
			return mcp.NewToolResultError(fmt.Sprintf("edits[%d] needs item, comment_id and body", i)), nil
		}
	}
	if err := checkTargets(len(args.Comments)+len(args.Edits), "comments or edits"); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	c, err := apiClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	var rep report
	for _, cm := range args.Comments {
		loc, err := resolveItem(c, cm.Item)
		if err != nil {
			rep.fail(cm.Item, err)
			continue
		}
		comment, err := c.in(loc.Namespace).CreateComment(loc.Key, loc.Number, CreateCommentParams{
			Body:       cm.Body,
			Visibility: commentVisibility(cm.Internal),
		})
		if err != nil {
			rep.fail(cm.Item, err)
			continue
		}
		flag := ""
		if cm.Internal {
			flag = " (internal)"
		}
		rep.ok("%s: added comment %s%s", showItem(c, loc), comment.ID, flag)
	}
	for _, e := range args.Edits {
		what := e.Item + " comment " + e.CommentID
		loc, err := resolveItem(c, e.Item)
		if err != nil {
			rep.fail(what, err)
			continue
		}
		if _, err := c.in(loc.Namespace).UpdateComment(loc.Key, loc.Number, e.CommentID, e.Body); err != nil {
			rep.fail(what, err)
			continue
		}
		rep.ok("%s: edited comment %s", showItem(c, loc), e.CommentID)
	}
	return rep.result(), nil
}

func commentVisibility(internal bool) string {
	if internal {
		return "internal"
	}
	return "public"
}
