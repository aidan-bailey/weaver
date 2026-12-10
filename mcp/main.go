package main

import (
	"fmt"
	"os"

	"github.com/mark3labs/mcp-go/server"
)

func main() {
	if err := server.ServeStdio(newServer(os.Getenv)); err != nil {
		fmt.Fprintf(os.Stderr, "Server error: %v\n", err)
		os.Exit(1)
	}
}

// newServer builds the MCP server with every tool. Tools only Weaver's
// assistant gets are registered when getenv("WEAVER_ASSISTANT") is "1", which
// the assistant runner sets (api/internal/assistant/runner/args.go); Claude
// Code sessions, loom agents and the MCPB bundle run without it.
func newServer(getenv func(string) string) *server.MCPServer {
	s := server.NewMCPServer(
		"weaver",
		"0.1.0",
		server.WithToolCapabilities(false),
	)

	// Auth tools
	s.AddTool(whoamiTool(), handleWhoami)
	s.AddTool(loginTool(), handleLogin)
	s.AddTool(logoutTool(), handleLogout)

	// Work item tools
	s.AddTool(getWorkItemTool(), handleGetWorkItem)
	s.AddTool(listWorkItemsTool(), handleListWorkItems)
	s.AddTool(createWorkItemTool(), handleCreateWorkItem)
	s.AddTool(updateWorkItemTool(), handleUpdateWorkItem)

	// Comment tools
	s.AddTool(addCommentTool(), handleAddComment)
	s.AddTool(listCommentsTool(), handleListComments)

	// Activity / relation tools
	s.AddTool(listEventsTool(), handleListEvents)
	s.AddTool(createRelationTool(), handleCreateRelation)
	s.AddTool(listRelationsTool(), handleListRelations)

	// Sub-item tools
	s.AddTool(listSubItemsTool(), handleListSubItems)
	s.AddTool(createSubItemTool(), handleCreateSubItem)
	s.AddTool(linkSubItemTool(), handleLinkSubItem)
	s.AddTool(unlinkSubItemTool(), handleUnlinkSubItem)
	s.AddTool(reorderSubItemsTool(), handleReorderSubItems)

	// Source repository tools
	s.AddTool(listProjectRepositoriesTool(), handleListProjectRepositories)
	s.AddTool(linkRepositoryTool(), handleLinkRepository)
	s.AddTool(unlinkRepositoryTool(), handleUnlinkRepository)
	s.AddTool(splitWorkItemTool(), handleSplitWorkItem)
	s.AddTool(listRepositoryBranchesTool(), handleListRepositoryBranches)
	s.AddTool(listRepositoryFilesTool(), handleListRepositoryFiles)
	s.AddTool(readRepositoryFileTool(), handleReadRepositoryFile)
	s.AddTool(searchRepositoryCodeTool(), handleSearchRepositoryCode)
	s.AddTool(searchMemoriesTool(), handleSearchMemories)
	s.AddTool(readMemoryTool(), handleReadMemory)

	// Label tools
	s.AddTool(listLabelsTool(), handleListLabels)
	s.AddTool(addLabelsTool(), handleAddLabels)
	s.AddTool(removeLabelsTool(), handleRemoveLabels)

	// Attachment tools
	s.AddTool(listAttachmentsTool(), handleListAttachments)
	s.AddTool(uploadAttachmentTool(), handleUploadAttachment)
	s.AddTool(downloadAttachmentTool(), handleDownloadAttachment)

	// Project tools
	s.AddTool(listProjectsTool(), handleListProjects)
	s.AddTool(getProjectTool(), handleGetProject)

	// Time tracking tools
	s.AddTool(logTimeTool(), handleLogTime)
	s.AddTool(listTimeEntriesTool(), handleListTimeEntries)
	s.AddTool(updateTimeEntryTool(), handleUpdateTimeEntry)
	s.AddTool(deleteTimeEntryTool(), handleDeleteTimeEntry)

	// Workflow tools
	s.AddTool(listStatusesTool(), handleListStatuses)
	s.AddTool(listWorkflowsTool(), handleListWorkflows)
	s.AddTool(getWorkflowTool(), handleGetWorkflow)
	s.AddTool(listTransitionActionsTool(), handleListTransitionActions)
	s.AddTool(createTransitionActionTool(), handleCreateTransitionAction)
	s.AddTool(updateTransitionActionTool(), handleUpdateTransitionAction)
	s.AddTool(deleteTransitionActionTool(), handleDeleteTransitionAction)
	s.AddTool(reorderTransitionActionsTool(), handleReorderTransitionActions)

	// Extended work item tools
	s.AddTool(deleteWorkItemTool(), handleDeleteWorkItem)
	s.AddTool(updateCommentTool(), handleUpdateComment)
	s.AddTool(deleteCommentTool(), handleDeleteComment)
	s.AddTool(deleteRelationTool(), handleDeleteRelation)
	s.AddTool(deleteAttachmentTool(), handleDeleteAttachment)

	// Project management tools
	s.AddTool(createProjectTool(), handleCreateProject)
	s.AddTool(updateProjectTool(), handleUpdateProject)
	s.AddTool(deleteProjectTool(), handleDeleteProject)
	s.AddTool(listMembersTool(), handleListMembers)
	s.AddTool(addMemberTool(), handleAddMember)
	s.AddTool(updateMemberRoleTool(), handleUpdateMemberRole)
	s.AddTool(removeMemberTool(), handleRemoveMember)

	// User tools
	s.AddTool(searchUsersTool(), handleSearchUsers)

	// Milestone tools
	s.AddTool(listMilestonesTool(), handleListMilestones)
	s.AddTool(createMilestoneTool(), handleCreateMilestone)
	s.AddTool(getMilestoneTool(), handleGetMilestone)
	s.AddTool(updateMilestoneTool(), handleUpdateMilestone)
	s.AddTool(deleteMilestoneTool(), handleDeleteMilestone)

	// Queue tools
	s.AddTool(listQueuesTool(), handleListQueues)
	s.AddTool(createQueueTool(), handleCreateQueue)
	s.AddTool(getQueueTool(), handleGetQueue)
	s.AddTool(updateQueueTool(), handleUpdateQueue)
	s.AddTool(deleteQueueTool(), handleDeleteQueue)

	// Namespace tools
	s.AddTool(setNamespaceTool(), handleSetNamespace)
	s.AddTool(listNamespacesTool(), handleListNamespaces)

	// Inbox tools
	s.AddTool(listInboxTool(), handleListInbox)
	s.AddTool(addToInboxTool(), handleAddToInbox)
	s.AddTool(removeFromInboxTool(), handleRemoveFromInbox)
	s.AddTool(reorderInboxTool(), handleReorderInbox)
	s.AddTool(inboxCountTool(), handleInboxCount)
	s.AddTool(clearCompletedInboxTool(), handleClearCompletedInbox)

	// Assistant-only tools
	if getenv("WEAVER_ASSISTANT") == "1" {
		s.AddTool(semanticSearchTool(), handleSemanticSearch)
	}

	return s
}
