package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
)

func listLabelsTool() mcp.Tool {
	return mcp.NewTool("list_labels",
		mcp.WithDescription("List the labels a project's work items can carry, or those that reach one work item. Give exactly one of project and display_id. Use a label's name or id with add_labels, remove_labels, create_work_item, update_work_item and the list_work_items label filters; a repository's label is written <repository>/<label>."),
		mcp.WithString("project", mcp.Description("Project key, e.g. TF: every label that reaches the project")),
		mcp.WithString("display_id", mcp.Description("Work item display ID, e.g. TF-141: the labels that reach that item")),
	)
}

func addLabelsTool() mcp.Tool {
	return mcp.NewTool("add_labels",
		mcp.WithDescription("Add labels to a work item, keeping the ones it has. Each label must already exist (see list_labels)."),
		mcp.WithString("display_id", mcp.Required(), mcp.Description("Work item display ID, e.g. TF-141")),
		mcp.WithArray("labels", mcp.Required(), mcp.WithStringItems(), mcp.Description("Labels to add, by name or id; a repository's label is written <repository>/<label>")),
	)
}

func removeLabelsTool() mcp.Tool {
	return mcp.NewTool("remove_labels",
		mcp.WithDescription("Remove labels from a work item, keeping the others."),
		mcp.WithString("display_id", mcp.Required(), mcp.Description("Work item display ID, e.g. TF-141")),
		mcp.WithArray("labels", mcp.Required(), mcp.WithStringItems(), mcp.Description("Labels to remove, by name or id; a repository's label is written <repository>/<label>")),
	)
}

func handleListLabels(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	project := request.GetString("project", "")
	displayID := request.GetString("display_id", "")
	if (project == "") == (displayID == "") {
		return mcp.NewToolResultError("Give exactly one of project and display_id."), nil
	}

	var (
		target string
		labels []ItemLabel
	)
	if displayID != "" {
		client, projectKey, itemNumber, prompt, err := getClientForDisplayID(displayID)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		if prompt != "" {
			return mcp.NewToolResultText(prompt), nil
		}
		target = displayID
		labels, err = client.ListItemLabels(projectKey, itemNumber)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("Failed to list labels: %v", err)), nil
		}
	} else {
		client, err := getClient()
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		target = project
		labels, err = client.ListProjectLabels(project)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("Failed to list labels: %v", err)), nil
		}
	}

	if len(labels) == 0 {
		return mcp.NewToolResultText(fmt.Sprintf("No labels are available on %s.", target)), nil
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "Labels available on %s (%d):\n\n", target, len(labels))
	for _, l := range labels {
		fmt.Fprintf(&sb, "- **%s** [%s]", l.QualifiedName(), l.Scope)
		if l.Description != "" {
			fmt.Fprintf(&sb, " %s", l.Description)
		}
		fmt.Fprintf(&sb, " [id: %s]\n", l.ID)
	}
	return mcp.NewToolResultText(sb.String()), nil
}

func handleAddLabels(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	return changeLabels(request, true)
}

func handleRemoveLabels(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	return changeLabels(request, false)
}

// changeLabels adds the request's labels to a work item or removes them, and
// reports the labels the item has afterwards.
func changeLabels(request mcp.CallToolRequest, add bool) (*mcp.CallToolResult, error) {
	displayID, err := request.RequireString("display_id")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	labels := request.GetStringSlice("labels", nil)
	if len(labels) == 0 {
		return mcp.NewToolResultError("labels must name at least one label"), nil
	}

	client, projectKey, itemNumber, prompt, err := getClientForDisplayID(displayID)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	if prompt != "" {
		return mcp.NewToolResultText(prompt), nil
	}

	verb := "remove"
	var item *WorkItem
	if add {
		verb = "add"
		item, err = client.ChangeItemLabels(projectKey, itemNumber, labels, nil)
	} else {
		item, err = client.ChangeItemLabels(projectKey, itemNumber, nil, labels)
	}
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Failed to %s labels on %s: %v", verb, displayID, err)), nil
	}

	names := make([]string, len(item.LabelDetails))
	for i, l := range item.LabelDetails {
		names[i] = l.QualifiedName()
	}
	if len(item.LabelDetails) == 0 {
		names = item.Labels
	}
	current := "none"
	if len(names) > 0 {
		current = strings.Join(names, ", ")
	}
	return mcp.NewToolResultText(fmt.Sprintf("Labels on %s: %s", displayID, current)), nil
}

// formatItemLabels lists labels as "name (description)", leaving the
// parenthesis out when a label has no description.
func formatItemLabels(labels []ItemLabel) string {
	parts := make([]string, len(labels))
	for i, l := range labels {
		parts[i] = l.QualifiedName()
		if l.Description != "" {
			parts[i] += " (" + l.Description + ")"
		}
	}
	return strings.Join(parts, ", ")
}
