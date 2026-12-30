package runner

import (
	"encoding/json"
	"strings"

	"github.com/aidan-bailey/weaver/internal/assistant"
)

// Parser turns Claude Code stream-json lines into events. It is stateful:
// it remembers the session, tool names by tool_use_id, and whether the
// current turn already reported an error or gave the text a stop cut off.
// Seq and At are left zero.
type Parser struct {
	session     string
	toolNames   map[string]string
	turnError   bool
	stoppedText bool
}

// Output is what one stdout line means.
type Output struct {
	Events  []assistant.Event
	Line    *LineState     // a command_lifecycle line
	Control *ControlAnswer // a control_response line
	TurnEnd *TurnEnd       // a result line
}

// LineState is where one user line stands. State is as Claude Code says it:
// queued, started, completed, cancelled.
type LineState struct{ ID, State string }

// ControlAnswer is Claude Code's answer to a control request.
type ControlAnswer struct {
	RequestID string
	OK        bool     // subtype "success"
	Cancelled []string // the ids of the lines an interrupt dropped
}

// TurnEnd is a turn's result: the ids of the lines the turn took in, and
// whether it was stopped.
type TurnEnd struct {
	Lines   []string
	Stopped bool
}

type streamLine struct {
	Type      string         `json:"type"`
	Subtype   string         `json:"subtype"`
	SessionID string         `json:"session_id"`
	Error     string         `json:"error"`
	IsError   bool           `json:"is_error"`
	Result    string         `json:"result"`
	APIError  string         `json:"api_error"`
	Event     *streamEvent   `json:"event"`
	Message   *streamMessage `json:"message"`
	// Aborted marks the assistant line holding the text a stop cut off.
	Aborted          bool             `json:"aborted"`
	TerminalReason   string           `json:"terminal_reason"`
	UserMessageUUIDs []string         `json:"user_message_uuids"`
	CommandUUID      string           `json:"command_uuid"`
	State            string           `json:"state"`
	Response         *controlResponse `json:"response"`
}

type controlResponse struct {
	Subtype   string `json:"subtype"`
	RequestID string `json:"request_id"`
	Response  struct {
		Cancelled []string `json:"cancelled"`
	} `json:"response"`
}

type streamEvent struct {
	Type  string `json:"type"`
	Delta *struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"delta"`
}

type streamMessage struct {
	Content json.RawMessage `json:"content"`
}

type contentBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	IsError   bool            `json:"is_error"`
}

// shortTool strips an MCP tool's mcp__<server>__ prefix.
func shortTool(name string) string {
	if !strings.HasPrefix(name, "mcp__") {
		return name
	}
	if i := strings.Index(name[len("mcp__"):], "__"); i >= 0 {
		return name[len("mcp__")+i+2:]
	}
	return name
}

func blocks(m *streamMessage) []contentBlock {
	if m == nil || len(m.Content) == 0 || m.Content[0] != '[' {
		return nil
	}
	var out []contentBlock
	if err := json.Unmarshal(m.Content, &out); err != nil {
		return nil
	}
	return out
}

// Line parses one stdout line. Unknown and malformed lines yield nothing.
func (p *Parser) Line(line []byte) Output {
	var l streamLine
	if err := json.Unmarshal(line, &l); err != nil {
		return Output{}
	}
	switch l.Type {
	case "system":
		if l.Subtype == "init" && l.SessionID != "" && l.SessionID != p.session {
			p.session = l.SessionID
			return Output{Events: []assistant.Event{{Type: assistant.EventSession, SessionID: l.SessionID}}}
		}
	case "stream_event":
		if l.Event != nil && l.Event.Type == "content_block_delta" && l.Event.Delta != nil &&
			l.Event.Delta.Type == "text_delta" && l.Event.Delta.Text != "" {
			return Output{Events: []assistant.Event{{Type: assistant.EventTextDelta, Text: l.Event.Delta.Text}}}
		}
	case "assistant":
		return Output{Events: p.assistantLine(l)}
	case "user":
		var out []assistant.Event
		for _, b := range blocks(l.Message) {
			if b.Type == "tool_result" {
				out = append(out, assistant.Event{Type: assistant.EventToolFinished, ToolUseID: b.ToolUseID,
					Tool: p.toolNames[b.ToolUseID], IsError: b.IsError})
			}
		}
		return Output{Events: out}
	case "result":
		return p.resultLine(l)
	case "command_lifecycle":
		if l.CommandUUID != "" && l.State != "" {
			return Output{Line: &LineState{ID: l.CommandUUID, State: l.State}}
		}
	case "control_response":
		if r := l.Response; r != nil {
			return Output{Control: &ControlAnswer{RequestID: r.RequestID, OK: r.Subtype == "success",
				Cancelled: r.Response.Cancelled}}
		}
	}
	return Output{}
}

// resultLine ends a turn. A turn stopped by an interrupt says is_error too, so
// terminal_reason is read first.
func (p *Parser) resultLine(l streamLine) Output {
	stopped := l.TerminalReason == "aborted_streaming" || l.TerminalReason == "aborted_tools"
	var out []assistant.Event
	switch {
	case stopped:
		if !p.stoppedText {
			out = append(out, assistant.Event{Type: assistant.EventTextDone, Stopped: true})
		}
	case l.IsError && !p.turnError:
		out = append(out, assistant.Event{Type: assistant.EventError, Code: ClassifyError(l.Result + " " + l.APIError)})
	}
	p.turnError, p.stoppedText = false, false
	out = append(out, assistant.Event{Type: assistant.EventTurnDone, Stopped: stopped})
	return Output{Events: out, TurnEnd: &TurnEnd{Lines: l.UserMessageUUIDs, Stopped: stopped}}
}

func (p *Parser) assistantLine(l streamLine) []assistant.Event {
	bs := blocks(l.Message)
	if l.Error != "" {
		var text strings.Builder
		for _, b := range bs {
			text.WriteString(b.Text)
		}
		p.turnError = true
		return []assistant.Event{{Type: assistant.EventError, Code: ClassifyError(l.Error + " " + text.String())}}
	}
	var out []assistant.Event
	for _, b := range bs {
		switch b.Type {
		case "text":
			if b.Text != "" {
				p.stoppedText = p.stoppedText || l.Aborted
				out = append(out, assistant.Event{Type: assistant.EventTextDone, Text: b.Text, Stopped: l.Aborted})
			}
		case "tool_use":
			short := shortTool(b.Name)
			if p.toolNames == nil {
				p.toolNames = map[string]string{}
			}
			p.toolNames[b.ID] = short
			out = append(out, assistant.Event{Type: assistant.EventToolStarted, ToolUseID: b.ID, Tool: short,
				Summary: Summarize(short, b.Input)})
		}
	}
	return out
}

// ClassifyError maps Claude Code's error text to an assistant error code.
func ClassifyError(text string) string {
	t := strings.ToLower(text)
	switch {
	case strings.Contains(t, "not logged in"), strings.Contains(t, "invalid api key"),
		strings.Contains(t, "oauth token has expired"), strings.Contains(t, "authentication_failed"),
		strings.Contains(t, "no_credential"):
		return assistant.ErrCodeNotSignedIn
	case strings.Contains(t, "usage limit"), strings.Contains(t, "rate_limit"), strings.Contains(t, "rate limit"):
		return assistant.ErrCodeUsageLimit
	}
	return assistant.ErrCodeTurnFailed
}
