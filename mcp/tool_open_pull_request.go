package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
)

// open_pull_request: the agent session's own branch, offered for review.
//
// It takes no target: the API reads the session from the key, so a session
// opens a pull request for its own branch and no other. It opens one, not a
// list, so checkTargets and report (mcp/batch.go) do not apply.

// worktreeTimeout bounds the two git calls that read the agent's worktree.
const worktreeTimeout = 5 * time.Second

func openPullRequestTool(string) mcp.Tool {
	return rawTool("open_pull_request",
		"Open a Weaver pull request for this session's branch onto the repository's default branch. Use it when you finish implementing, or when asked; commit everything first. If one is already open, it is returned unchanged. Weaver sends the branch to GitHub and opens the pull request there, so never use gh.",
		`{"type":"object","required":["title"],"additionalProperties":false,"properties":{
"title":{"type":"string","description":"Short title"},
"description":{"type":"string","description":"Markdown: what changed and how you tested it"}}}`)
}

func handleOpenPullRequest(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	if err := checkKeys(request.GetArguments(), []string{"title", "description"}, "", "open_pull_request"); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	var args struct {
		Title       string `json:"title"`
		Description string `json:"description"`
	}
	if err := request.BindArguments(&args); err != nil {
		return mcp.NewToolResultError("invalid arguments: " + err.Error()), nil
	}
	title := strings.TrimSpace(args.Title)
	if title == "" {
		return mcp.NewToolResultError("title is required"), nil
	}
	c, err := apiClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	pr, err := c.OpenAgentPullRequest(ctx, title, args.Description)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	var lines []string
	if pr.AlreadyOpen {
		lines = append(lines, fmt.Sprintf("Pull request #%d is already open (left unchanged): %s", pr.Number, pr.Title))
	} else {
		lines = append(lines, fmt.Sprintf("Opened pull request #%d: %s", pr.Number, pr.Title))
	}
	if pr.URL != "" {
		lines = append(lines, pr.URL)
	}
	if pr.GitHubURL != nil && *pr.GitHubURL != "" {
		lines = append(lines, "On GitHub: "+*pr.GitHubURL)
	} else {
		lines = append(lines, "Weaver sends the branch to GitHub and opens the pull request there; don't use gh.")
	}
	shown := ""
	switch {
	case pr.HeadCommit != nil && *pr.HeadCommit != "":
		shown = *pr.HeadCommit
	case pr.OpenedCommit != nil && *pr.OpenedCommit != "":
		shown = *pr.OpenedCommit
	}
	if shown != "" {
		lines = append(lines, "It shows "+shortCommit(shown))
	}
	if dir, err := os.Getwd(); err == nil {
		if head, uncommitted, ok := worktreeState(ctx, dir); ok {
			if shown != "" && !sameCommit(head, shown) {
				lines = append(lines, fmt.Sprintf("Your branch is at %s; the pull request shows it once loom pushes it and Weaver's mirror syncs.", shortCommit(head)))
			}
			switch {
			case uncommitted == 1:
				lines = append(lines, "1 file has uncommitted changes, which the pull request doesn't include: commit them.")
			case uncommitted > 1:
				lines = append(lines, fmt.Sprintf("%d files have uncommitted changes, which the pull request doesn't include: commit them.", uncommitted))
			}
		}
	}
	return mcp.NewToolResultText(strings.Join(lines, "\n")), nil
}

// sameCommit reports whether a and b, neither empty, name one commit: one is
// the other or its abbreviation. The local HEAD is a full hash, and nothing
// makes the API's a full one.
func sameCommit(a, b string) bool {
	return strings.HasPrefix(a, b) || strings.HasPrefix(b, a)
}

// worktreeState reads the work tree at dir: its HEAD commit and how many
// tracked files differ from it (untracked files are not counted: a pull
// request never held them, and a scratch file is not unfinished work). ok is
// false when git is missing or HEAD can't be read, and the caller then says
// nothing about the work tree. The two reads fail apart: when only the status
// read fails, HEAD is still returned, with no files counted.
func worktreeState(ctx context.Context, dir string) (head string, uncommitted int, ok bool) {
	ctx, cancel := context.WithTimeout(ctx, worktreeTimeout)
	defer cancel()
	head, _, err := gitOutput(ctx, dir, "rev-parse", "HEAD")
	if err != nil || head == "" {
		return "", 0, false
	}
	status, _, err := gitOutput(ctx, dir, "status", "--porcelain", "--untracked-files=no")
	if err != nil {
		return head, 0, true
	}
	for _, line := range strings.Split(status, "\n") {
		if strings.TrimSpace(line) != "" {
			uncommitted++
		}
	}
	return head, uncommitted, true
}
