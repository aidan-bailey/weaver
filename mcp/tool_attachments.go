package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"mime"
	"path/filepath"
	"strings"
	"unicode/utf8"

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
	// The type goes into the upload's part header as it is, where a line
	// break would end the header: only a media type gets that far.
	if given := strings.TrimSpace(a.ContentType); given != "" {
		if mt, _, err := mime.ParseMediaType(given); err != nil || !strings.Contains(mt, "/") {
			return nil, fmt.Errorf("content_type %q is not a media type such as text/plain", given)
		}
	}
	var content []byte
	if a.Content != nil {
		content = []byte(*a.Content)
	} else {
		decoded, err := decodeBase64(*a.ContentBase64)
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

// decodeBase64 reads base64 in the standard or the URL-safe alphabet, padded
// or not, as different tools emit it. Models often wrap base64 in lines; the
// whitespace carries nothing and is removed first. The error is the standard
// encoding's when none of the four decodes it.
func decodeBase64(s string) ([]byte, error) {
	s = strings.Join(strings.Fields(s), "")
	var first error
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.URLEncoding, base64.RawStdEncoding, base64.RawURLEncoding} {
		decoded, err := enc.DecodeString(s)
		if err == nil {
			return decoded, nil
		}
		if first == nil {
			first = err
		}
	}
	return nil, first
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

func readAttachmentsTool(string) mcp.Tool {
	return rawTool("read_attachments",
		"Read a work item's attachments as text, with line numbers, several in one call. Files share the result's size limit; a file cut short says the start_line that continues it. Reads text files up to 1 MiB and describes any other.",
		`{"type":"object","required":["item","attachments"],"properties":{
"item":{"type":"string","description":"KEY-N or namespace/KEY-N"},
"attachments":{"type":"array","items":{"type":"object","required":["attachment_id"],"properties":{
"attachment_id":{"type":"string","description":"From get_items with include attachments"},
"start_line":{"type":"integer","description":"First line, 1-based"},
"end_line":{"type":"integer","description":"Last line, inclusive"}}}}}}`)
}

type readAttachmentArg struct {
	AttachmentID string `json:"attachment_id"`
	StartLine    int    `json:"start_line,omitempty"`
	EndLine      int    `json:"end_line,omitempty"`
}

type readAttachmentsArgs struct {
	Item        string              `json:"item"`
	Attachments []readAttachmentArg `json:"attachments"`
}

// attachmentRead is one attachment asked for: its listing entry (nil when the
// item has none with that ID), and its bytes, the download's error, or
// overLimit when it was too large to download.
type attachmentRead struct {
	att       *Attachment
	content   []byte
	err       error
	overLimit bool
}

func handleReadAttachments(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args readAttachmentsArgs
	if err := request.BindArguments(&args); err != nil {
		return mcp.NewToolResultError("invalid arguments: " + err.Error()), nil
	}
	if strings.TrimSpace(args.Item) == "" {
		return mcp.NewToolResultError("item is required: KEY-N or namespace/KEY-N"), nil
	}
	if err := checkTargets(len(args.Attachments), "attachments"); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	for i, a := range args.Attachments {
		switch {
		case strings.TrimSpace(a.AttachmentID) == "":
			return mcp.NewToolResultError(fmt.Sprintf("attachments[%d] needs attachment_id", i)), nil
		case a.StartLine < 0 || a.EndLine < 0:
			return mcp.NewToolResultError(fmt.Sprintf("attachments[%d]: start_line and end_line must be 1 or more", i)), nil
		case a.StartLine > 0 && a.EndLine > 0 && a.EndLine < a.StartLine:
			return mcp.NewToolResultError(fmt.Sprintf("attachments[%d]: end_line %d is before start_line %d", i, a.EndLine, a.StartLine)), nil
		}
	}
	c, err := apiClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	loc, err := resolveItem(c, args.Item)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	ic := c.in(loc.Namespace)
	listed, err := ic.ListAttachments(loc.Key, loc.Number)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Failed to list attachments: %v", err)), nil
	}
	byID := map[string]*Attachment{}
	for i := range listed {
		byID[listed[i].ID] = &listed[i]
	}

	reads := parallelMap(len(args.Attachments), func(i int) attachmentRead {
		att := byID[strings.TrimSpace(args.Attachments[i].AttachmentID)]
		switch {
		case att == nil:
			return attachmentRead{}
		case att.SizeBytes > maxInlineAttachmentBytes:
			return attachmentRead{att: att, overLimit: true}
		}
		content, err := ic.DownloadAttachmentContent(loc.Key, loc.Number, att.ID, maxInlineAttachmentBytes)
		return attachmentRead{att: att, content: content, err: err}
	})

	ref := showItem(c, loc)
	var out output
	out.add("# Attachments of " + ref + "\n\n")
	succeeded, failed := 0, 0
	exhausted := false
	var next []readAttachmentArg // what the next call reads: a continuation, then those not reached
	var notReached []string
	for i, a := range args.Attachments {
		r := reads[i]
		name := a.AttachmentID
		if r.att != nil {
			name = r.att.Filename + " (" + r.att.ID + ")"
		}
		skip := func() {
			exhausted = true
			next = append(next, a)
			notReached = append(notReached, name)
		}
		if exhausted {
			skip()
			continue
		}
		if r.att == nil || r.err != nil || r.overLimit || !isText(r.content) {
			var block string
			switch {
			case r.att == nil:
				failed++
				block = fmt.Sprintf("## %s\n\nFAILED: %s has no attachment %s; get_items with include attachments lists them.\n\n", a.AttachmentID, ref, a.AttachmentID)
			case r.err != nil:
				failed++
				block = fmt.Sprintf("## %s · %s\n\nFAILED: %v\n\n", r.att.Filename, r.att.ID, r.err)
			case r.overLimit:
				succeeded++
				block = fmt.Sprintf("## %s · %s\n\n%d bytes, over the 1 MiB this tool reads; open %s in the web app to get it.\n\n", r.att.Filename, r.att.ID, r.att.SizeBytes, ref)
			default:
				succeeded++
				block = fmt.Sprintf("## %s · %s\n\nThis file is %s, %d bytes, and not text; it can't be read here.\n\n", r.att.Filename, r.att.ID, r.att.ContentType, len(r.content))
			}
			if !out.add(block) {
				skip()
			}
			continue
		}

		head := fmt.Sprintf("## %s · %s · %d bytes\n", r.att.Filename, r.att.ID, len(r.content))
		if len(r.content) == 0 {
			succeeded++
			if !out.add(head + "The file is empty.\n\n") {
				skip()
			}
			continue
		}
		lines := strings.Split(strings.TrimSuffix(string(r.content), "\n"), "\n")
		for i, line := range lines {
			lines[i] = strings.TrimSuffix(line, "\r")
		}
		start := max(1, a.StartLine)
		if start > len(lines) {
			succeeded++
			if !out.add(head + noLinesText(len(lines))) {
				skip()
			}
			continue
		}
		end := len(lines)
		if a.EndLine > 0 && a.EndLine < end {
			end = a.EndLine
		}
		cont, started := addNumberedLines(&out, head, lines[start-1:end], start, len(lines), end, lineEndingNotes(r.content, end == len(lines)))
		if !started {
			skip()
			continue
		}
		succeeded++
		if cont > 0 {
			exhausted = true
			rest := a
			rest.StartLine = cont
			next = append([]readAttachmentArg{rest}, next...)
			out.left(fmt.Sprintf("%s from line %d: continue with start_line %d", name, cont, cont))
		}
	}
	if len(notReached) > 0 {
		shown, more := notReached, ""
		if len(shown) > 30 {
			more = fmt.Sprintf(" and %d more", len(shown)-30)
			shown = shown[:30]
		}
		out.left("attachments not reached: " + strings.Join(shown, ", ") + more)
	}
	if len(next) > 0 {
		call, _ := json.Marshal(readAttachmentsArgs{Item: args.Item, Attachments: next})
		if len(call) <= 1200 {
			out.left("the call that reads the rest: read_attachments " + string(call))
		} else {
			out.left("call read_attachments again with the attachments named above")
		}
	}
	if succeeded == 0 && failed > 0 {
		return mcp.NewToolResultError(out.text()), nil
	}
	return out.result(), nil
}

// lineEndingNotes says, one note per line, what the line breaks of content do
// that the numbered lines do not show: all CRLF, or a mix of CRLF and LF, and,
// when the last line is among the lines shown, that the file ends without a
// newline.
func lineEndingNotes(content []byte, showsLastLine bool) string {
	var notes strings.Builder
	breaks := bytes.Count(content, []byte("\n"))
	switch crlf := bytes.Count(content, []byte("\r\n")); {
	case crlf == 0:
	case crlf == breaks:
		notes.WriteString("(CRLF line endings)\n")
	default:
		notes.WriteString("(mixed line endings)\n")
	}
	if showsLastLine && !bytes.HasSuffix(content, []byte("\n")) {
		notes.WriteString("(no newline at end of file)\n")
	}
	return notes.String()
}

// isText reports whether content reads as text: valid UTF-8 with no NUL byte.
// The stored content type can't say: upload_attachment stores every file as
// application/octet-stream.
func isText(content []byte) bool {
	return utf8.Valid(content) && bytes.IndexByte(content, 0) < 0
}
