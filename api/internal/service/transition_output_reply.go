package service

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// agentOutputMaxBytes caps an output comment's body, header and cut note
	// included.
	agentOutputMaxBytes = 32 << 10

	// outputCutNote ends a comment whose reply was cut, by the cap or by loom.
	outputCutNote = "_(Cut to fit. The full reply is in the item's agent chat.)_"
)

// loomTurnsPage is the part of loom's turns page the collector reads.
type loomTurnsPage struct {
	Conversation string     `json:"conversation"`
	Turns        []loomTurn `json:"turns"`
	Earlier      *int64     `json:"earlier"`
	// Reset is true when loom answered an older-page query with the newest
	// page of its current conversation, the one asked for being gone.
	Reset bool `json:"reset"`
}

// loomTurn is one turn of a loom conversation. From is "you", "plugin",
// "peer", "task" or "brief"; At is RFC 3339.
type loomTurn struct {
	ID      int64      `json:"id"`
	At      string     `json:"at"`
	From    string     `json:"from"`
	Partial bool       `json:"partial"`
	Items   []loomItem `json:"items"`
}

// loomItem is one piece of a turn: "text", "thinking", "steps", "compacted"
// or "note". Text is the raw Markdown of a text item; an older loom omits it.
type loomItem struct {
	Kind      string  `json:"kind"`
	Text      *string `json:"text"`
	Truncated bool    `json:"truncated"`
	Error     bool    `json:"error"`
}

// replyText is the agent's reply read from a turn.
type replyText struct {
	Text        string
	Truncated   bool
	ErrorNote   string // the text of a final error note; "" when none
	MissingText bool   // a text item without `text`: an older loom
}

// parseTurnsPage decodes the body of loom's turns endpoint.
func parseTurnsPage(raw json.RawMessage) (loomTurnsPage, error) {
	var p loomTurnsPage
	if err := json.Unmarshal(raw, &p); err != nil {
		return loomTurnsPage{}, fmt.Errorf("decoding a loom turns page: %w", err)
	}
	return p, nil
}

// mergeOlderPage joins an older page of turns to a newer one. A partial first
// turn on the newer page is the tail of the older page's last turn: its items
// are appended there and the partial is dropped. Neither input is modified.
func mergeOlderPage(older, newer []loomTurn) []loomTurn {
	if len(older) == 0 {
		return newer
	}
	out := make([]loomTurn, 0, len(older)+len(newer))
	out = append(out, older...)
	if len(newer) > 0 && newer[0].Partial {
		last := &out[len(out)-1]
		items := make([]loomItem, 0, len(last.Items)+len(newer[0].Items))
		items = append(items, last.Items...)
		last.Items = append(items, newer[0].Items...)
		newer = newer[1:]
	}
	return append(out, newer...)
}

// turnAt parses a turn's `at` and truncates it to the second, the grain the
// send time is compared at.
func turnAt(t loomTurn) (time.Time, bool) {
	at, err := time.Parse(time.RFC3339Nano, t.At)
	if err != nil {
		return time.Time{}, false
	}
	return at.Truncate(time.Second), true
}

// reachesBefore reports whether a page of turns reaches back past the send:
// its first turn is whole and began before the second the prompt was sent in.
// Only then is the reply turn certain to be on the page.
func reachesBefore(turns []loomTurn, sentAt time.Time) bool {
	if len(turns) == 0 || turns[0].Partial {
		return false
	}
	at, ok := turnAt(turns[0])
	return ok && at.Before(sentAt.UTC().Truncate(time.Second))
}

// replyTurnIndex returns the index of the first whole turn from "you" at or
// after the second the prompt was sent in, or -1.
func replyTurnIndex(turns []loomTurn, sentAt time.Time) int {
	from := sentAt.UTC().Truncate(time.Second)
	for i, t := range turns {
		if t.From != "you" || t.Partial {
			continue
		}
		if at, ok := turnAt(t); ok && !at.Before(from) {
			return i
		}
	}
	return -1
}

// replyOutput reads the agent's reply from a turn: the text items after the
// last steps item (every text item when there is none), joined by blank
// lines and trimmed. Thinking is left out.
func replyOutput(t loomTurn) replyText {
	var r replyText
	start := 0
	for i, it := range t.Items {
		if it.Kind == "steps" {
			start = i + 1
		}
	}
	var parts []string
	for _, it := range t.Items[start:] {
		if it.Kind != "text" {
			continue
		}
		if it.Text == nil {
			r.MissingText = true
			continue
		}
		if it.Truncated {
			r.Truncated = true
		}
		if *it.Text != "" {
			parts = append(parts, *it.Text)
		}
	}
	r.Text = strings.TrimSpace(strings.Join(parts, "\n\n"))
	if n := len(t.Items); n > 0 {
		if last := t.Items[n-1]; last.Kind == "note" && last.Error && last.Text != nil {
			r.ErrorNote = *last.Text
		}
	}
	return r
}

// transitionHeader is the bold first line of an output comment.
func transitionHeader(from, to string) string {
	return fmt.Sprintf("**Agent output: %s → %s**", from, to)
}

// outputCommentBody builds the comment for a reply, within agentOutputMaxBytes.
// A reply cut to fit, or cut by loom (truncated), ends in the cut note. A cut
// inside a fenced code block closes the fence first, so the note is not
// swallowed by it.
func outputCommentBody(from, to, output string, truncated bool) string {
	prefix := transitionHeader(from, to) + "\n\n"
	if !truncated && len(prefix)+len(output) <= agentOutputMaxBytes {
		return prefix + output
	}
	budget := agentOutputMaxBytes - len(prefix) - len("\n```") - len("\n\n") - len(outputCutNote)
	if budget < 0 {
		budget = 0
	}
	kept := output
	if len(kept) > budget {
		cut := budget
		for cut > 0 && !utf8.RuneStart(kept[cut]) {
			cut--
		}
		kept = kept[:cut]
	}
	fences := 0
	for _, line := range strings.Split(kept, "\n") {
		if strings.HasPrefix(strings.TrimLeft(line, " "), "```") {
			fences++
		}
	}
	if fences%2 == 1 {
		kept += "\n```"
	}
	return prefix + kept + "\n\n" + outputCutNote
}

// failureNoteBody builds the comment for an action whose reply was not
// collected. position is the action's zero-based position; the note counts
// from 1.
func failureNoteBody(from, to string, position int, actionType, reason string) string {
	return fmt.Sprintf("%s\n\nNo reply was collected for action %d (%s): %s.",
		transitionHeader(from, to), position+1, actionType, reason)
}

// durationWords words a whole number of minutes ("30 minutes", "1 minute"),
// and any other duration as time.Duration prints it.
func durationWords(d time.Duration) string {
	if n := int(d / time.Minute); d >= time.Minute && d%time.Minute == 0 {
		if n == 1 {
			return "1 minute"
		}
		return fmt.Sprintf("%d minutes", n)
	}
	return d.String()
}
