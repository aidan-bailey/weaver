package main

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
)

// Local tools: they touch the machine the server runs on (saved credentials,
// local files). Only the full and agent tool sets carry them.

func loginToolV2(string) mcp.Tool {
	return rawTool("login",
		"Log in to Weaver through the browser: opens a window where the user authorizes access, then saves the credentials. Needs WEAVER_URL.",
		`{"type":"object","properties":{}}`)
}

func logoutToolV2(string) mcp.Tool {
	return rawTool("logout",
		"Log out of Weaver by deleting the saved credentials (a WEAVER_API_KEY in the environment still applies).",
		`{"type":"object","properties":{}}`)
}

func uploadAttachmentToolV2(string) mcp.Tool {
	return rawTool("upload_attachment",
		"Upload a local file to a work item as an attachment.",
		`{"type":"object","required":["item","file_path"],"properties":{
"item":{"type":"string","description":"KEY-N or namespace/KEY-N"},
"file_path":{"type":"string","description":"Absolute path of the local file"},
"comment":{"type":"string","description":"What the file is"}}}`)
}

func downloadAttachmentToolV2(string) mcp.Tool {
	return rawTool("download_attachment",
		"Download a work item's attachment to a local file, replacing any file at that path.",
		`{"type":"object","required":["item","attachment_id","file_path"],"properties":{
"item":{"type":"string","description":"KEY-N or namespace/KEY-N"},
"attachment_id":{"type":"string","description":"From get_items with include attachments"},
"file_path":{"type":"string","description":"Absolute path to save to"}}}`)
}

func handleLoginV2(_ context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	baseURL, _, _, _ := ResolveAuth()
	if baseURL == "" {
		return mcp.NewToolResultError("WEAVER_URL environment variable is required for login"), nil
	}

	creds, err := BrowserLogin(baseURL)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Login failed: %v", err)), nil
	}

	// Verify the key works
	client := NewClient(creds.URL, creds.APIKey, "")
	user, err := client.GetMe()
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Login succeeded but verification failed: %v", err)), nil
	}

	return mcp.NewToolResultText(fmt.Sprintf("Successfully logged in as %s (%s)\nCredentials saved to %s",
		user.DisplayName, user.Email, ConfigDir())), nil
}

func handleLogoutV2(_ context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	if err := DeleteCredentials(); err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Failed to clear credentials: %v", err)), nil
	}
	return mcp.NewToolResultText("Logged out. Credentials removed."), nil
}

func handleUploadAttachmentV2(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args struct {
		Item     string `json:"item"`
		FilePath string `json:"file_path"`
		Comment  string `json:"comment"`
	}
	if err := request.BindArguments(&args); err != nil {
		return mcp.NewToolResultError("invalid arguments: " + err.Error()), nil
	}
	if strings.TrimSpace(args.Item) == "" || strings.TrimSpace(args.FilePath) == "" {
		return mcp.NewToolResultError("give item and file_path"), nil
	}
	if _, err := os.Stat(args.FilePath); err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("File not found: %v", err)), nil
	}
	c, err := apiClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	loc, err := resolveItem(c, args.Item)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	attachment, err := c.in(loc.Namespace).UploadAttachment(loc.Key, loc.Number, args.FilePath, args.Comment)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Failed to upload attachment: %v", err)), nil
	}
	return mcp.NewToolResultText(fmt.Sprintf("Uploaded %s to %s (%s, %d bytes)\nID: %s\nDownload: %s",
		attachment.Filename, showItem(c, loc), attachment.ContentType, attachment.SizeBytes,
		attachment.ID, attachment.DownloadURL)), nil
}

func handleDownloadAttachmentV2(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args struct {
		Item         string `json:"item"`
		AttachmentID string `json:"attachment_id"`
		FilePath     string `json:"file_path"`
	}
	if err := request.BindArguments(&args); err != nil {
		return mcp.NewToolResultError("invalid arguments: " + err.Error()), nil
	}
	if strings.TrimSpace(args.Item) == "" || strings.TrimSpace(args.AttachmentID) == "" || strings.TrimSpace(args.FilePath) == "" {
		return mcp.NewToolResultError("give item, attachment_id and file_path"), nil
	}
	c, err := apiClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	loc, err := resolveItem(c, args.Item)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	n, err := c.in(loc.Namespace).DownloadAttachment(loc.Key, loc.Number, args.AttachmentID, args.FilePath)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Failed to download attachment: %v", err)), nil
	}
	return mcp.NewToolResultText(fmt.Sprintf("Downloaded attachment %s from %s to %s (%d bytes)",
		args.AttachmentID, showItem(c, loc), args.FilePath, n)), nil
}
