package main

import (
	"context"
	"encoding/base64"
	"fmt"
	"mime"
	"path/filepath"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
)

// Inline attachment tools: the file's content travels in the call and in the
// result, never through a local path, so Weaver's assistant runner, whose
// process has no files, can carry them. upload_attachment and
// download_attachment (tool_local.go) are the file-path tools.

// maxInlineAttachmentBytes is the most one file may hold, either way: far
// above what an agent writes in one call, and small enough to hold in memory.
const maxInlineAttachmentBytes = 1 << 20

func addAttachmentsTool(string) mcp.Tool {
	return rawTool("add_attachments",
		"Upload files to work items as attachments, with the content in the call: content for text, content_base64 for any other file, exactly one per file, at most 1 MiB each. Uploads run in order; a failure does not stop the rest and nothing is rolled back.",
		`{"type":"object","required":["attachments"],"properties":{
"attachments":{"type":"array","items":{"type":"object","required":["item","filename"],"properties":{
"item":{"type":"string","description":"KEY-N or namespace/KEY-N"},
"filename":{"type":"string","description":"e.g. spec.md"},
"content":{"type":"string","description":"The file as text (UTF-8)"},
"content_base64":{"type":"string","description":"The file's bytes, base64"},
"content_type":{"type":"string","description":"Default: from the filename"},
"comment":{"type":"string","description":"What the file is"}}}}}}`)
}

type addAttachmentArg struct {
	Item          string  `json:"item"`
	Filename      string  `json:"filename"`
	Content       *string `json:"content"`
	ContentBase64 *string `json:"content_base64"`
	ContentType   string  `json:"content_type"`
	Comment       string  `json:"comment"`
}

func handleAddAttachments(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args struct {
		Attachments []addAttachmentArg `json:"attachments"`
	}
	if err := request.BindArguments(&args); err != nil {
		return mcp.NewToolResultError("invalid arguments: " + err.Error()), nil
	}
	if err := checkTargets(len(args.Attachments), "attachments"); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	// Every file is checked and decoded before the first upload.
	contents := make([][]byte, len(args.Attachments))
	for i, a := range args.Attachments {
		content, err := inlineContent(a)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("attachments[%d] (%s): %v", i, a.Filename, err)), nil
		}
		contents[i] = content
	}
	c, err := apiClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	var rep report
	for i, a := range args.Attachments {
		what := a.Item + " " + a.Filename
		loc, err := resolveItem(c, a.Item)
		if err != nil {
			rep.fail(what, err)
			continue
		}
		contentType := inlineContentType(a.Filename, a.ContentType, a.ContentBase64 != nil)
		att, err := c.in(loc.Namespace).UploadAttachmentContent(loc.Key, loc.Number, a.Filename, contentType, contents[i], a.Comment)
		if err != nil {
			rep.fail(what, err)
			continue
		}
		rep.ok("%s: added %s (%s, %d bytes), ID %s", showItem(c, loc), att.Filename, att.ContentType, att.SizeBytes, att.ID)
	}
	return rep.result(), nil
}

// inlineContent checks one entry and returns its file's bytes.
func inlineContent(a addAttachmentArg) ([]byte, error) {
	switch {
	case strings.TrimSpace(a.Item) == "" || strings.TrimSpace(a.Filename) == "":
		return nil, fmt.Errorf("give item and filename")
	case a.Content != nil && a.ContentBase64 != nil:
		return nil, fmt.Errorf("give content or content_base64, not both")
	case a.Content == nil && a.ContentBase64 == nil:
		return nil, fmt.Errorf("give content (text) or content_base64 (any other file)")
	}
	var content []byte
	if a.Content != nil {
		content = []byte(*a.Content)
	} else {
		// Models often wrap base64 in lines; the whitespace carries nothing.
		decoded, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(*a.ContentBase64), ""))
		if err != nil {
			return nil, fmt.Errorf("content_base64 is not valid base64: %v", err)
		}
		content = decoded
	}
	if len(content) > maxInlineAttachmentBytes {
		return nil, fmt.Errorf("%d bytes, over the 1 MiB limit; upload it in the web app", len(content))
	}
	return content, nil
}

// inlineContentType is the type an inline upload is sent with: the one given,
// else the filename's, else text for content and bytes for content_base64.
// Markdown and plain text come first because mime.TypeByExtension reads the
// host's MIME files, which may not know them.
func inlineContentType(filename, given string, isBase64 bool) string {
	if t := strings.TrimSpace(given); t != "" {
		return t
	}
	ext := strings.ToLower(filepath.Ext(filename))
	switch ext {
	case ".md", ".markdown":
		return "text/markdown; charset=utf-8"
	case ".txt":
		return "text/plain; charset=utf-8"
	}
	if t := mime.TypeByExtension(ext); t != "" {
		return t
	}
	if isBase64 {
		return "application/octet-stream"
	}
	return "text/plain; charset=utf-8"
}
