package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/mark3labs/mcp-go/server"
)

func main() {
	s, err := newServer(os.Getenv)
	if err != nil {
		fmt.Fprintf(os.Stderr, "weaver-mcp: %v\n", err)
		os.Exit(1)
	}
	// The session's .env is written, or the attempt is over, before the first
	// tool result; a failure is printed and never stops the server.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	writeEnvAtStartup(ctx, os.Getenv, os.Stderr)
	cancel()
	if err := server.ServeStdio(s); err != nil {
		fmt.Fprintf(os.Stderr, "Server error: %v\n", err)
		os.Exit(1)
	}
}

// toolImpls is every tool's definition and handler, by the name toolset.json
// gives it.
var toolImpls = map[string]toolImpl{
	"get_items":               {getItemsTool, handleGetItems},
	"find_items":              {findItemsTool, handleFindItems},
	"get_projects":            {getProjectsTool, handleGetProjects},
	"read_code":               {readCodeTool, handleReadCode},
	"read_attachments":        {readAttachmentsTool, handleReadAttachments},
	"search_code":             {searchCodeTool, handleSearchCode},
	"get_symbols":             {getSymbolsTool, handleGetSymbols},
	"find_symbols":            {findSymbolsTool, handleFindSymbols},
	"find_references":         {findReferencesTool, handleFindReferences},
	"search_graph":            {searchGraphTool, handleSearchGraph},
	"find_graph_paths":        {findGraphPathsTool, handleFindGraphPaths},
	"get_graph":               {getGraphTool, handleGetGraph},
	"find_memories":           {findMemoriesTool, handleFindMemories},
	"get_workflows":           {getWorkflowsTool, handleGetWorkflows},
	"find_users":              {findUsersTool, handleFindUsers},
	"find_ci_runs":            {findCIRunsTool, handleFindCIRuns},
	"create_items":            {createItemsTool, handleCreateItems},
	"update_items":            {updateItemsTool, handleUpdateItems},
	"add_comments":            {addCommentsTool, handleAddComments},
	"add_attachments":         {addAttachmentsTool, handleAddAttachments},
	"show_screen":             {showScreenTool, handleShowScreen},
	"open_pull_request":       {openPullRequestTool, handleOpenPullRequest},
	"relate_items":            {relateItemsTool, handleRelateItems},
	"split_item":              {splitItemTool, handleSplitItem},
	"log_time":                {logTimeTool, handleLogTime},
	"update_project":          {updateProjectTool, handleUpdateProject},
	"save_transition_actions": {saveTransitionActionsTool, handleSaveTransitionActions},
	"save_labels":             {saveLabelsTool, handleSaveLabels},
	"save_workflow":           {saveWorkflowTool, handleSaveWorkflow},
	"delete":                  {deleteTool, handleDelete},
	"login":                   {loginTool, handleLogin},
	"logout":                  {logoutTool, handleLogout},
	"upload_attachment":       {uploadAttachmentTool, handleUploadAttachment},
	"download_attachment":     {downloadAttachmentTool, handleDownloadAttachment},
	"write_env_file":          {writeEnvFileTool, handleWriteEnvFile},
}

// newServer builds the MCP server with the tools of the set WEAVER_TOOLSET
// names: full when unset, assistant for Weaver's in-app assistant
// (api/internal/assistant/runner/args.go), agent for the loom agent sessions
// Weaver starts (api/internal/service/agent_session.go). An unknown set is an
// error, so a typo cannot start a server with the wrong tools.
func newServer(getenv func(string) string) (*server.MCPServer, error) {
	set, err := resolveToolSet(getenv)
	if err != nil {
		return nil, err
	}
	s := server.NewMCPServer(
		"weaver",
		"0.1.0",
		server.WithToolCapabilities(false),
	)
	if err := registerToolSet(s, set, toolImpls); err != nil {
		return nil, err
	}
	return s, nil
}
