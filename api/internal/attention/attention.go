// Package attention builds the request a cheap model call uses to judge
// whether an agent chat's finished turn is waiting on the person, holds the
// system prompt for that call, and checks the model's answer. It does no I/O.
package attention

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// The verdicts a turn can get.
const (
	NeedsYou = "needs_you" // the agent cannot go on without the person
	Done     = "done"      // the task is complete and nothing is awaited
	Stopped  = "stopped"   // anything else
)

// Who sent the message that started a turn.
const (
	FromPerson  = "person"
	FromMove    = "move" // a status move started the turn unattended
	FromUnknown = ""
)

// Limits, in bytes except MaxGist, which counts runes.
const (
	MaxGist    = 100
	MaxPrompt  = 2 << 10
	MaxMessage = 8 << 10
)

const cutMark = "…"

// SystemPrompt tells the model what to judge and that the input is data.
//
//go:embed prompt.md
var SystemPrompt string

// Turn is one finished turn to judge.
type Turn struct {
	ItemDisplayID, ItemTitle string
	From                     string // FromPerson, FromMove or FromUnknown
	Prompt                   string // what the person typed, or MovePrompt's text
	Reply                    string // the turn's last text_done
}

// Request is the JSON sent as the user message.
type Request struct {
	Item        string `json:"item"` // "ADEVT-751 Designer agent: …"
	PromptFrom  string `json:"prompt_from"`
	LastPrompt  string `json:"last_prompt"`  // first MaxPrompt bytes, "…" marking a cut
	LastMessage string `json:"last_message"` // last MaxMessage bytes, "…" marking a cut
}

// NewRequest builds the request for a turn, cutting the prompt to its start
// and the reply to its end, each on a rune boundary.
func NewRequest(t Turn) Request {
	return Request{
		Item:        strings.TrimSpace(t.ItemDisplayID + " " + t.ItemTitle),
		PromptFrom:  t.From,
		LastPrompt:  keepStart(t.Prompt, MaxPrompt),
		LastMessage: keepEnd(t.Reply, MaxMessage),
	}
}

// keepStart keeps at most max bytes of s from its start, backing up to a rune
// start, and ends a cut text with "…".
func keepStart(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + cutMark
}

// keepEnd keeps at most max bytes of s from its end, moving on to a rune
// start, and begins a cut text with "…".
func keepEnd(s string, max int) string {
	if len(s) <= max {
		return s
	}
	start := len(s) - max
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	return cutMark + s[start:]
}

// MovePrompt describes a status move that started a turn unattended. An empty
// skill is a prompt-only run.
func MovePrompt(fromName, toName, skill string) string {
	if skill == "" {
		return fmt.Sprintf("A status move from %s to %s started this turn.", fromName, toName)
	}
	return fmt.Sprintf("A status move from %s to %s ran /%s.", fromName, toName, skill)
}

// Schema is the JSON schema of the model's answer.
func Schema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"verdict": map[string]any{
				"type": "string",
				"enum": []string{NeedsYou, Done, Stopped},
			},
			"gist": map[string]any{"type": "string"},
		},
		"required":             []string{"verdict", "gist"},
		"additionalProperties": false,
	}
}

// ErrBadAnswer marks an answer ParseAnswer refuses: not JSON, or a verdict
// outside the three.
var ErrBadAnswer = errors.New("attention answer")

// Answer is the model's checked verdict and gist.
type Answer struct{ Verdict, Gist string }

// ParseAnswer checks the model's JSON answer: the verdict must be one of the
// three, and the gist is cut to its first non-empty line and MaxGist runes.
func ParseAnswer(raw json.RawMessage) (Answer, error) {
	var in struct {
		Verdict string `json:"verdict"`
		Gist    string `json:"gist"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return Answer{}, fmt.Errorf("%w: %w", ErrBadAnswer, err)
	}
	switch in.Verdict {
	case NeedsYou, Done, Stopped:
	default:
		return Answer{}, fmt.Errorf("%w: unknown verdict %q", ErrBadAnswer, in.Verdict)
	}
	return Answer{Verdict: in.Verdict, Gist: oneLine(in.Gist)}, nil
}

// oneLine returns the first non-blank line of s, trimmed, cut to MaxGist runes.
func oneLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	line = strings.TrimSpace(line)
	if utf8.RuneCountInString(line) <= MaxGist {
		return line
	}
	n := 0
	for i := range line {
		if n == MaxGist {
			return line[:i]
		}
		n++
	}
	return line
}
