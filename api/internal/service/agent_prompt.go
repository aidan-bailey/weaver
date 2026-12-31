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
	// agentPromptMaxMoves is how many allowed status moves the Status section
	// lists; the rest are counted.
	agentPromptMaxMoves = 60
	// agentPromptNameCap and agentPromptNameBytes cap each workflow, status and
	// move name the Status section quotes, in runes and in bytes (both, so a
	// name of 4-byte runes stays bounded too). With them, the section's worst
	// case (50 statuses listed twice and agentPromptMaxMoves moves) is about
	// 53 KB, inside loomMaxPromptBytes without touching the description. A
	// status's name is what update_items takes, so a cut name would be wrong:
	// the caps are far above the 50 characters the API's tools allow a status
	// name, and only a name that long is cut.
	agentPromptNameCap   = 100
	agentPromptNameBytes = 160
)

//go:embed agent_prompt.tmpl
var agentPromptSource string

// agentPromptTemplate is parsed once and only read afterwards.
var agentPromptTemplate = template.Must(template.New("agent_prompt").
	Funcs(template.FuncMap{"join": strings.Join, "graphExact": graphExact, "graphInstead": graphInstead}).Parse(agentPromptSource))

// graphInstead is what the code graph's paragraph says to do where a graph
// can't answer, for the repositories it names (see graphExact for own).
func graphInstead(graph []string, own bool) string {
	switch {
	case !own:
		return "use search_code instead"
	case len(graph) == 1:
		return "grep instead"
	default:
		return "grep your worktree instead, or use search_code for the others"
	}
}

// graphExact is what the code graph's paragraph says to use for exact
// definitions and callers, which differs among the repositories it names: the
// symbol tools where they answer for one (it is in symbols), else grep for the
// session's own, which the worktree holds, and search_code for a linked one.
// own says the first name in graph is the session's own repository.
func graphExact(graph, symbols []string, own bool) string {
	var tools, grep, search bool
	for i, name := range graph {
		switch {
		case slices.Contains(symbols, name):
			tools = true
		case own && i == 0:
			grep = true
		default:
			search = true
		}
	}
	if !grep && !search {
		return "the symbol tools"
	}
	var parts []string
	if tools {
		parts = append(parts, "the symbol tools for the repositories they answer for")
	}
	if grep {
		parts = append(parts, "grep in your worktree")
	}
	if search {
		parts = append(parts, "search_code for the others")
	}
	if len(parts) == 1 {
		// One way for all of them: no "in your worktree" or "for the others".
		if grep {
			return "grep"
		}
		return "search_code"
	}
	last := len(parts) - 1
	return strings.Join(parts[:last], ", ") + ", and " + parts[last]
}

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
	// GraphRepos and SymbolRepos each name the session's repository and then the
	// linked repositories, each once, whose code graph switch (GraphRepos) or
	// code intelligence switch (SymbolRepos) is on; GraphWorktree and
	// SymbolWorktree say the session's own repository is in that list.
	GraphRepos     []string
	GraphWorktree  bool
	SymbolRepos    []string
	SymbolWorktree bool
	// ContinueBranch is the earlier branch the session starts on, "" for a new
	// branch. PullRequestRef (`<repository name>!<number>`) and PullRequestURL
	// name that branch's open pull request, now the session's; "" for none.
	ContinueBranch string
	PullRequestRef string
	PullRequestURL string
	// Status is set when the item's workflow lets the session move the item
	// (agent_moves_items); nil leaves the Status section out and keeps the
	// instruction never to change the status.
	Status *agentPromptStatus
	// Agent is the session agent the session runs as; nil for a plain session,
	// which leaves the Your role section out. Its instructions are data to the
	// template, never parsed as one.
	Agent *agentPromptAgent
}

// agentPromptAgent is the Your role section's data: the agent's name and the
// standing instructions that run.
type agentPromptAgent struct{ Name, Instructions string }

// agentPromptStatus is what the Status section tells a session that moves its
// item. Every name is one line with data tags neutralised.
type agentPromptStatus struct {
	Workflow  string                  // the workflow's name
	Current   string                  // display name of the item's status; the raw name when the workflow lacks it
	Statuses  []agentPromptStatusName // in position order
	Moves     []agentPromptMove       // at most agentPromptMaxMoves: the current status's first, then the workflow's order
	MovesMore int                     // moves left out
	Merged    string                  // display name of merged_status, "" for none
	Cancelled []string                // display names of cancelled-category statuses
}

// agentPromptStatusName is one status of the workflow: the name a person sees
// and the name update_items takes.
type agentPromptStatusName struct{ DisplayName, Name string }

// agentPromptMove is one allowed move, by display names (a display name that
// two statuses share is followed by the status's name in parentheses); Name is
// the transition's own name, "" for none.
type agentPromptMove struct{ From, To, Name string }

// agentPromptStatusFor is the prompt's Status data for an item in the status
// current, on workflow wf. It is nil when wf is nil or its agent_moves_items
// is off. Status, move and workflow names are written by Weaver's users, so
// each is put on one line, stripped of data tags and cut to agentPromptNameCap runes.
func agentPromptStatusFor(wf *model.Workflow, current string) *agentPromptStatus {
	if wf == nil || !wf.AgentMovesItems {
		return nil
	}
	clean := func(s string) string {
		// Neutralise first, so the caps bound what is written.
		return cutUTF8(cutRunes(neutralizeDataTags(oneLine(s)), agentPromptNameCap), agentPromptNameBytes)
	}
	statuses := slices.Clone(wf.Statuses)
	slices.SortStableFunc(statuses, func(a, b model.WorkflowStatus) int { return a.Position - b.Position })
	display := make(map[string]string, len(statuses))
	displayCount := make(map[string]int, len(statuses))
	st := &agentPromptStatus{Workflow: clean(wf.Name)}
	for _, s := range statuses {
		shown := s.DisplayName
		if shown == "" {
			shown = s.Name
		}
		display[s.Name] = clean(shown)
		displayCount[display[s.Name]]++
		st.Statuses = append(st.Statuses, agentPromptStatusName{DisplayName: display[s.Name], Name: clean(s.Name)})
		if s.Category == model.CategoryCancelled {
			st.Cancelled = append(st.Cancelled, display[s.Name])
		}
	}
	shown := func(name string) string {
		if d, ok := display[name]; ok {
			return d
		}
		return clean(name)
	}
	st.Current = shown(current)
	if wf.MergedStatus != nil {
		st.Merged = shown(*wf.MergedStatus)
	}
	// A move names its statuses as a person sees them, but update_items takes
	// the status's name: two statuses that share a display name are told apart
	// by it, and the rest are left as they read.
	inMove := func(name string) string {
		d := shown(name)
		if displayCount[d] > 1 {
			return d + " (" + clean(name) + ")"
		}
		return d
	}
	// The moves out of the item's status are the ones the session needs, so
	// they come before the cut.
	transitions := slices.Clone(wf.Transitions)
	slices.SortStableFunc(transitions, func(a, b model.WorkflowTransition) int {
		return outOfCurrent(a, current) - outOfCurrent(b, current)
	})
	for _, t := range transitions {
		if len(st.Moves) == agentPromptMaxMoves {
			st.MovesMore++
			continue
		}
		m := agentPromptMove{From: inMove(t.FromStatus), To: inMove(t.ToStatus)}
		if t.Name != nil {
			m.Name = clean(*t.Name)
		}
		st.Moves = append(st.Moves, m)
	}
	return st
}

// outOfCurrent is 0 for a transition out of the status current, 1 for any other.
func outOfCurrent(t model.WorkflowTransition, current string) int {
	if t.FromStatus == current {
		return 0
	}
	return 1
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
			switch f.Kind {
			case model.FindingStale:
				verb = "stale since"
			case model.FindingDuplicate:
				verb = "duplicate of"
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
