package main

import (
	"context"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/mark3labs/mcp-go/mcp"
)

// show_screen: one page of HTML shown beside the assistant chat.
//
// It takes one screen, not a list: a screen is one page, and nothing needs
// several in one call, so checkTargets and report (mcp/batch.go) do not apply.

// The screen's caps, restated from api/internal/model/assistant_screen.go
// (AssistantScreenMaxBytes, AssistantScreenTitleMaxRunes): this module cannot
// import the API's. The API enforces them too; checking here saves the
// request and gives the model the reason at once.
const (
	screenMaxBytes      = 256 << 10
	screenTitleMaxRunes = 80
)

// normalizeScreenTitle is a screen's title as the API stores it: control
// characters (newlines included) removed, the rest trimmed. It repeats
// model.NormalizeScreenTitle (api/internal/model/assistant_screen.go), which
// this module cannot import, so the length check here counts what the API
// counts.
func normalizeScreenTitle(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s))
}

func showScreenTool(string) mcp.Tool {
	return rawTool("show_screen",
		"Show the user an HTML screen beside the chat (mockups, layout options, a choice to click). A fragment is wrapped in the companion's frame: classes options/option, cards/card, mockup, split, pros-cons, mock-*; toggleSelect(this) marks a choice; data-choice on an element records a click, and the clicks reach you with the user's next message. A document starting <!doctype or <html is drawn as is. The page may load scripts and styles inline or from https, images and fonts from data: or https; no fetch, socket or form post. At most 256 KiB.",
		`{"type":"object","required":["title","html"],"additionalProperties":false,"properties":{
"title":{"type":"string","description":"Screen title, 1 to 80 characters"},
"html":{"type":"string","description":"The page: a fragment or a whole document"}}}`)
}

func handleShowScreen(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	if err := checkKeys(request.GetArguments(), []string{"title", "html"}, "", "show_screen"); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	var args struct {
		Title string `json:"title"`
		HTML  string `json:"html"`
	}
	if err := request.BindArguments(&args); err != nil {
		return mcp.NewToolResultError("invalid arguments: " + err.Error()), nil
	}
	title := normalizeScreenTitle(args.Title)
	if n := utf8.RuneCountInString(title); n < 1 || n > screenTitleMaxRunes {
		return mcp.NewToolResultError(fmt.Sprintf("title must be 1 to %d characters after trimming and without control characters (it has %d)", screenTitleMaxRunes, n)), nil
	}
	if args.HTML == "" {
		return mcp.NewToolResultError("html is required"), nil
	}
	if n := len(args.HTML); n > screenMaxBytes {
		return mcp.NewToolResultError(fmt.Sprintf("html is %d bytes; a screen takes at most %d (256 KiB)", n, screenMaxBytes)), nil
	}
	c, err := apiClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	screen, err := c.ShowScreen(title, args.HTML)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	return mcp.NewToolResultText(fmt.Sprintf("Showed screen %d (\"%s\") beside the chat. The user's clicks on it reach you with their next message.", screen.Number, screen.Title)), nil
}
