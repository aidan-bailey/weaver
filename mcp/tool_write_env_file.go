package main

import (
	"context"
	"fmt"
	"os"

	"github.com/mark3labs/mcp-go/mcp"
)

func writeEnvFileTool(string) mcp.Tool {
	return rawTool("write_env_file",
		"Write this session's Weaver variables into its .env file again (after .env was overwritten, or to pick up a changed value). Answers with names only.",
		`{"type":"object","properties":{}}`)
}

// handleWriteEnvFile runs the startup write again and reports its outcome:
// the written names and the missing ones, never a value.
func handleWriteEnvFile(ctx context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	rel := os.Getenv("WEAVER_ENV_FILE")
	if rel == "" {
		return mcp.NewToolResultError("This session has no environment file to write (WEAVER_ENV_FILE is not set)."), nil
	}
	c, err := apiClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	dir, err := os.Getwd()
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("No working directory: %v", err)), nil
	}
	res, err := syncEnvFile(ctx, c, dir, rel)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("%s was not changed: %v", rel, err)), nil
	}
	return mcp.NewToolResultText(res.summary(rel)), nil
}
