package service

import (
	"bytes"
	_ "embed"
	"fmt"
	"slices"
	"strings"
	"text/template"
	"unicode/utf8"

	"github.com/mattn/go-runewidth"

	"github.com/aidan-bailey/weaver/internal/model"
)

const (
	// loomMaxTitleWidth is loom's core.MaxTitleWidth, in display columns.
	loomMaxTitleWidth = 32
	// loomMaxPromptBytes is the largest prompt loom's create accepts.
	loomMaxPromptBytes = 64 << 10
	// agentPromptCutSlack covers the cut note added when the description is cut.
	agentPromptCutSlack = 256
	// agentEnvPromptMax is how many variable names the prompt lists.
	agentEnvPromptMax = 50
	// agentPromptMaxFindings is how many open findings the prompt lists.
	agentPromptMaxFindings = 5
	// agentPromptFindingTitleCap is the longest other-item title a finding line
	// quotes, in runes.
	agentPromptFindingTitleCap = 200
)

//go:embed agent_prompt.tmpl
var agentPromptSource string

// agentPromptTemplate is parsed once and only read afterwards.
var agentPromptTemplate = template.Must(template.New("agent_prompt").
	Funcs(template.FuncMap{"join": strings.Join}).Parse(agentPromptSource))

// agentPromptData is what agent_prompt.tmpl renders.
type agentPromptData struct {
	DisplayID     string
	Title         string
	Type          string
	ItemURL       string
	RepoName      string
	DefaultBranch string
	// HomeRepo is set when the session runs in the project's home repository,
	// because the item is linked to none or to several; LinkedRepos then lists
	// those several (empty for none).
	HomeRepo       bool
	LinkedRepos    []agentPromptRepo
	Description    string
	DescriptionCut bool
	Labels         []agentPromptLabel // names and descriptions already neutralised
	// Findings is one line per open item-check finding, from
	// agentPromptFindingLines.
	Findings         []string
	Instructions     string
	TransitionPrompt string // the task a workflow transition gives the agent
	// PostOutput is set when Weaver posts the agent's reply as a comment, so
	// the agent is told to reply in the session instead of commenting.
	PostOutput bool
	// EnvList is the names of the variables written to the worktree's .env,
	// joined with ", " and cut at agentEnvPromptMax names; EnvMore counts the
	// names the list leaves out. Never values.
	EnvList string
	EnvMore int
	// SymbolRepos names the session's repository and the linked repositories, in
	// that order and each once, whose code intelligence switch is on; SymbolWorktree
	// says the session's own repository is one of them.
	SymbolRepos    []string
	SymbolWorktree bool
	// ContinueBranch is the earlier branch the session starts on, "" for a new
	// branch. PullRequestRef (`<repository name>!<number>`) and PullRequestURL
	// name that branch's open pull request, now the session's; "" for none.
	ContinueBranch string
	PullRequestRef string
	PullRequestURL string
}

// agentEnvPromptList is the prompt's list of variable names: the first
// agentEnvPromptMax of names joined with ", ", and how many it leaves out.
func agentEnvPromptList(names []string) (list string, more int) {
	listed := names[:min(len(names), agentEnvPromptMax)]
	return strings.Join(listed, ", "), len(names) - len(listed)
}

// agentPromptFindingLines is the prompt's line for each of the first
// agentPromptMaxFindings of findings, high-confidence ones first and each
// group in input order. The other item's title and the explanation are item
// text, so each is cut, put on one line and stripped of data tags.
func agentPromptFindingLines(findings []model.ItemFinding) []string {
	sorted := slices.Clone(findings)
	slices.SortStableFunc(sorted, func(a, b model.ItemFinding) int {
		return findingRank(a.Confidence) - findingRank(b.Confidence)
	})
	sorted = sorted[:min(len(sorted), agentPromptMaxFindings)]
	lines := make([]string, 0, len(sorted))
	for _, f := range sorted {
		var subject string
		switch f.Kind {
		case model.FindingSelfStale:
			subject = "self_stale (its own comments contradict its description)"
		default:
			title := neutralizeDataTags(oneLine(cutRunes(f.Other.Title, agentPromptFindingTitleCap)))
			verb := f.Kind + " with"
			if f.Kind == model.FindingStale {
				verb = "stale since"
			}
			subject = verb + " " + f.Other.DisplayID + ` "` + title + `"`
		}
		if f.Confidence == model.FindingConfidenceMedium {
			subject += " (less certain)"
		}
		lines = append(lines, subject+": "+neutralizeDataTags(oneLine(f.Explanation)))
	}
	return lines
}

// findingRank orders confidences for the prompt: high before everything else.
func findingRank(confidence string) int {
	if confidence == model.FindingConfidenceHigh {
		return 0
	}
	return 1
}

// agentPromptRepo is one repository the item is linked to, as the prompt lists it.
type agentPromptRepo struct {
	Name          string
	DefaultBranch string
}

// agentPromptLabel is one label of the item, as the prompt lists it.
type agentPromptLabel struct {
	Name, Description string
}

// agentSessionTitle is "[<displayID>] <title>" with whitespace collapsed, cut
// to loom's 32 display columns with a trailing "…". The ID leads, so a cut
// never reaches it.
func agentSessionTitle(displayID, title string) string {
	cond := runewidth.NewCondition()
	cond.EastAsianWidth = false
	full := "[" + displayID + "] " + strings.Join(strings.Fields(title), " ")
	if cond.StringWidth(full) <= loomMaxTitleWidth {
		return full
	}
	return cond.Truncate(full, loomMaxTitleWidth, "…")
}

// renderAgentPrompt renders the prompt, cutting only the description (at a
// rune boundary, with a note) until it fits loom's limit.
func renderAgentPrompt(d agentPromptData) (string, error) {
	out, err := execAgentPrompt(d)
	if err != nil {
		return "", err
	}
	for len(out) > loomMaxPromptBytes {
		if d.Description == "" {
			return "", fmt.Errorf("agent prompt is %d bytes without a description", len(out))
		}
		d.DescriptionCut = true
		keep := len(d.Description) - (len(out) - loomMaxPromptBytes) - agentPromptCutSlack
		d.Description = cutUTF8(d.Description, max(keep, 0))
		if out, err = execAgentPrompt(d); err != nil {
			return "", err
		}
	}
	return out, nil
}

func execAgentPrompt(d agentPromptData) (string, error) {
	var buf bytes.Buffer
	if err := agentPromptTemplate.Execute(&buf, d); err != nil {
		return "", fmt.Errorf("rendering agent prompt: %w", err)
	}
	return buf.String(), nil
}

// cutUTF8 returns at most n bytes of s, never splitting a rune.
func cutUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
