package main

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/mark3labs/mcp-go/mcp"
)

// find_ci_runs: GitHub Actions runs Weaver copied, for the repositories of a
// project or namespace. Without `runs`: each repository's default-branch gate,
// then recent runs, one line each. With `runs`: those runs in full, with their
// jobs, steps and the end of each failed job's log.
//
// Everything GitHub wrote (a run's name and title, a branch, a job or step name
// and the log) is data an agent reads next to its instructions. A line prints
// it through ciText: one line, no control characters, cut to a length. A title
// is also quoted, and a log excerpt sits in a fence no backtick run inside it
// can close.

const (
	findCIRunsMaxRuns = 5
	// maxCIRunID is the largest run ID the API takes (2^53 - 1), so a client
	// that reads it as a JSON number keeps it exact.
	maxCIRunID = 1<<53 - 1
	// ciExcerptOverhead is what an excerpt's fence and cut note take beyond its text.
	ciExcerptOverhead = 120
	// ciExcerptMin is the least of an excerpt worth printing; below it the
	// excerpt is left out and its bare line says so.
	ciExcerptMin = 200
)

var ciStates = []string{"running", "failed", "succeeded", "cancelled"}

func findCIRunsTool(string) mcp.Tool {
	return rawTool("find_ci_runs",
		"Read GitHub Actions CI runs of a project's or namespace's repositories: each default branch's latest runs, then recent runs. Pass runs (IDs from the list) for jobs, steps and the end of each failed job's log.",
		`{"type":"object","properties":{
"project":{"type":"string","description":"KEY or namespace/KEY"},
"namespace":{"type":"string"},
"repository":{"type":"string"},
"branch":{"type":"string"},
"state":{"type":"string","enum":["running","failed","succeeded","cancelled"]},
"runs":{"type":"array","items":{"type":"integer"},"maxItems":5},
"cursor":{"type":"string"}}}`)
}

type findCIRunsArgs struct {
	Project    string  `json:"project"`
	Namespace  string  `json:"namespace"`
	Repository string  `json:"repository"`
	Branch     string  `json:"branch"`
	State      string  `json:"state"`
	Runs       []int64 `json:"runs"`
	Cursor     string  `json:"cursor"`
}

// The API's JSON (api/internal/handler/github_ci.go). A run ID is an int64: it
// goes out as a JSON number that float64 would round past 2^53.

type ciRepo struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	FullName      *string `json:"full_name"`
	DefaultBranch *string `json:"default_branch"`
	NamespaceSlug string  `json:"namespace_slug"`
}

func (r ciRepo) label() string {
	if r.FullName != nil && *r.FullName != "" {
		return ciText(*r.FullName, 80)
	}
	return ciText(r.Name, 80)
}

type ciActor struct {
	Login string `json:"login"`
}

type ciRun struct {
	Repository ciRepo     `json:"repository"`
	RunID      int64      `json:"run_id"`
	Name       string     `json:"name"`
	Title      string     `json:"title"`
	RunNumber  int        `json:"run_number"`
	RunAttempt int        `json:"run_attempt"`
	Event      string     `json:"event"`
	Status     string     `json:"status"`
	Conclusion *string    `json:"conclusion"`
	State      string     `json:"state"`
	HeadBranch *string    `json:"head_branch"`
	HeadSHA    string     `json:"head_sha"`
	Actor      *ciActor   `json:"actor"`
	HTMLURL    string     `json:"html_url"`
	CreatedAt  time.Time  `json:"created_at"`
	StartedAt  *time.Time `json:"started_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
	FailedJobs []string   `json:"failed_jobs"`
	JobsRead   bool       `json:"jobs_read"`
}

type ciStep struct {
	Number      int        `json:"number"`
	Name        string     `json:"name"`
	Conclusion  *string    `json:"conclusion"`
	State       string     `json:"state"`
	StartedAt   *time.Time `json:"started_at"`
	CompletedAt *time.Time `json:"completed_at"`
}

type ciLog struct {
	State     string  `json:"state"`
	Excerpt   *string `json:"excerpt"`
	Truncated bool    `json:"truncated"`
}

type ciJob struct {
	JobID       int64      `json:"job_id"`
	Name        string     `json:"name"`
	Conclusion  *string    `json:"conclusion"`
	State       string     `json:"state"`
	StartedAt   *time.Time `json:"started_at"`
	CompletedAt *time.Time `json:"completed_at"`
	HTMLURL     string     `json:"html_url"`
	Steps       []ciStep   `json:"steps"`
	Log         ciLog      `json:"log"`
}

type ciRunDetail struct {
	ciRun
	Jobs []ciJob `json:"jobs"`
}

type ciSummaryRepo struct {
	Repository ciRepo `json:"repository"`
	Sync       struct {
		Error *string `json:"error"`
	} `json:"sync"`
	Gate []ciRun `json:"gate"`
}

type ciSummary struct {
	Repositories []ciSummaryRepo `json:"repositories"`
	SyncEnabled  bool            `json:"sync_enabled"`
}

type ciRunList struct {
	Runs    []ciRun
	Cursor  string
	HasMore bool
}

// --- Formatting ---

// ciText prints text GitHub wrote on one line: control characters dropped,
// whitespace collapsed, cut to max characters.
func ciText(s string, max int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && !unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > max {
		s = string(r[:max]) + "…"
	}
	return s
}

func ciShortSHA(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

func ciBranch(b *string) string {
	if b == nil || *b == "" {
		return "-"
	}
	return ciText(*b, 80)
}

// ciDuration prints a duration as "2m 3s".
func ciDuration(d time.Duration) string {
	d = d.Round(time.Second)
	switch {
	case d < 0:
		return "0s"
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm %ds", int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf("%dh %dm", int(d.Hours()), int(d.Minutes())%60)
}

func ciSpan(start, end *time.Time) string {
	if start == nil || end == nil {
		return ""
	}
	return ciDuration(end.Sub(*start))
}

// ciAge prints how long ago t was, rounded down.
func ciAge(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return fmt.Sprintf("%dd ago", int(d.Hours()/24))
}

// ciStateWord is a run's, job's or step's state; other states name the
// conclusion (skipped, neutral...).
func ciStateWord(state string, conclusion *string) string {
	if state == "other" && conclusion != nil && *conclusion != "" {
		return ciText(*conclusion, 30)
	}
	return state
}

// ciRunLabel is "CI #812", with the attempt when it is a re-run.
func ciRunLabel(r ciRun) string {
	label := fmt.Sprintf("%s #%d", ciText(r.Name, 60), r.RunNumber)
	if r.RunAttempt > 1 {
		label += fmt.Sprintf(" (attempt %d)", r.RunAttempt)
	}
	return label
}

// ciRunLine is one run of the list: its state, then its label, repository,
// branch, commit, title and age. A running run's state says how long it has
// run instead ("running since 14m ago", from its start or else its
// creation), so a model can tell a new run from a stuck one.
func ciRunLine(r ciRun) string {
	state, when := r.State, " "+ciAge(r.CreatedAt)
	if r.State == "running" {
		since := r.CreatedAt
		if r.StartedAt != nil {
			since = *r.StartedAt
		}
		state, when = "running since "+ciAge(since), ""
	}
	return fmt.Sprintf("- %s %s %s %s %s %q%s run %d\n", state, ciRunLabel(r), r.Repository.label(),
		ciBranch(r.HeadBranch), ciShortSHA(r.HeadSHA), ciText(r.Title, 100), when, r.RunID)
}

func ciGateLine(s ciSummaryRepo) string {
	var sb strings.Builder
	branch := "default branch unknown"
	if s.Repository.DefaultBranch != nil && *s.Repository.DefaultBranch != "" {
		branch = ciBranch(s.Repository.DefaultBranch)
	}
	fmt.Fprintf(&sb, "- %s (%s): ", s.Repository.label(), branch)
	if len(s.Gate) == 0 {
		sb.WriteString("no runs on the default branch yet")
	}
	for i, r := range s.Gate {
		if i > 0 {
			sb.WriteString("; ")
		}
		fmt.Fprintf(&sb, "%s %s [run %d", r.State, ciText(r.Name, 60), r.RunID)
		if r.State == "failed" && len(r.FailedJobs) > 0 {
			names := make([]string, len(r.FailedJobs))
			for j, n := range r.FailedJobs {
				names[j] = ciText(n, 60)
			}
			sb.WriteString("; failed jobs: " + strings.Join(names, ", "))
		}
		sb.WriteString("]")
	}
	if s.Sync.Error != nil && *s.Sync.Error != "" {
		sb.WriteString(" -- sync error: " + ciText(*s.Sync.Error, 80))
	}
	sb.WriteString("\n")
	return sb.String()
}

// --- Handler ---

func handleFindCIRuns(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args findCIRunsArgs
	if err := request.BindArguments(&args); err != nil {
		return mcp.NewToolResultError("invalid arguments: " + err.Error()), nil
	}
	if err := checkFindCIRunsArgs(&args); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	c, err := apiClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	scope, err := ciScope(c, args)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	if len(args.Runs) > 0 {
		return findCIRunsByID(c, scope, args.Runs), nil
	}
	return listCIRuns(c, scope, args), nil
}

// checkFindCIRunsArgs refuses a call before any request. It drops duplicate
// run IDs.
func checkFindCIRunsArgs(a *findCIRunsArgs) error {
	a.Project = strings.TrimSpace(a.Project)
	a.Namespace = strings.TrimSpace(a.Namespace)
	if a.State != "" && !slices.Contains(ciStates, a.State) {
		return fmt.Errorf("unknown state %q; use one of %s", a.State, strings.Join(ciStates, ", "))
	}
	for _, id := range a.Runs {
		if id < 1 || id > maxCIRunID {
			return fmt.Errorf("%d is not a run ID: use the whole numbers find_ci_runs lists, 1 to %d", id, int64(maxCIRunID))
		}
	}
	var seen []int64
	for _, id := range a.Runs {
		if !slices.Contains(seen, id) {
			seen = append(seen, id)
		}
	}
	a.Runs = seen
	if len(a.Runs) > findCIRunsMaxRuns {
		return fmt.Errorf("at most %d runs per call; got %d. Call again with the rest", findCIRunsMaxRuns, len(a.Runs))
	}
	if len(a.Runs) > 0 {
		// In the order the schema declares them, so a call names the same one every time.
		for _, arg := range []struct {
			name  string
			given bool
		}{{"branch", a.Branch != ""}, {"state", a.State != ""}, {"cursor", a.Cursor != ""}} {
			if arg.given {
				return fmt.Errorf("runs reads the runs you name and takes no %s; drop %s", arg.name, arg.name)
			}
		}
	}
	return nil
}

// ciScope resolves the scope arguments to the API's query: project or
// namespace, and a repository's ID.
func ciScope(c *Client, a findCIRunsArgs) (url.Values, error) {
	q := url.Values{}
	switch {
	case a.Project != "":
		loc, err := resolveProject(c, qualifyProject(a.Project, a.Namespace))
		if err != nil {
			return nil, err
		}
		q.Set("project", loc.Namespace+"/"+loc.Key)
	case a.Namespace != "":
		q.Set("namespace", normalizeNamespace(a.Namespace))
	}
	if a.Repository != "" {
		repo, err := resolveRepository(c, a.Repository)
		if err != nil {
			return nil, err
		}
		q.Set("repository", repo.ID)
	}
	return q, nil
}

func encodeCIQuery(q url.Values) string {
	// A comma in run_id is a separator, not a character to escape.
	return strings.ReplaceAll(q.Encode(), "%2C", ",")
}

// --- The list ---

func listCIRuns(c *Client, scope url.Values, a findCIRunsArgs) *mcp.CallToolResult {
	out := &output{}
	const syncOffNote = "CI sync is turned off, so this copy is not being updated: what follows may be out of date.\n"
	if a.Cursor != "" {
		// The summary is read for its sync flag alone, and the page lists
		// without it when it fails: the note is advice.
		if summary, err := c.CIRunsSummary(scope); err == nil && !summary.SyncEnabled {
			out.add(syncOffNote)
		}
	} else {
		summary, err := c.CIRunsSummary(scope)
		if err != nil {
			return mcp.NewToolResultError(err.Error())
		}
		if !summary.SyncEnabled {
			out.add(syncOffNote)
		}
		if len(summary.Repositories) == 0 {
			out.add("No GitHub repositories in scope, so there are no CI runs to read.\n")
			return out.result()
		}
		out.add("## Default branches\n\n")
		shown := 0
		for _, s := range summary.Repositories {
			if !out.add(ciGateLine(s)) {
				break
			}
			shown++
		}
		if shown < len(summary.Repositories) {
			out.left(fmt.Sprintf("default branches of %d more repositories: narrow with repository or project", len(summary.Repositories)-shown))
		}
		out.add("\n")
	}

	q := url.Values{}
	for k, v := range scope {
		q[k] = v
	}
	for k, v := range map[string]string{"branch": a.Branch, "state": a.State, "cursor": a.Cursor} {
		if v != "" {
			q.Set(k, v)
		}
	}
	list, err := c.ListCIRuns(q)
	if err != nil {
		return mcp.NewToolResultError(err.Error())
	}
	out.add("## Recent runs\n\n")
	if len(list.Runs) == 0 {
		out.add("No runs match.\n")
		return out.result()
	}
	for i, r := range list.Runs {
		if !out.add(ciRunLine(r)) {
			out.left(fmt.Sprintf("%d more runs of this page: narrow with branch, state or repository", len(list.Runs)-i))
			return out.result()
		}
	}
	if list.HasMore && list.Cursor != "" {
		out.add(fmt.Sprintf("\nMore runs: call find_ci_runs with the same arguments and cursor %q.\n", list.Cursor))
	}
	out.add("\nTo read a run's jobs, steps and failed logs, call find_ci_runs with runs [<its run id>].\n")
	return out.result()
}

// --- Runs in full ---

// ciJobView is one job rendered in parts, so excerpts can share what room the
// bare form of every run leaves.
type ciJobView struct {
	head    string // the job line and its steps
	logHead string // the log's heading and notes
	excerpt string // the log's text, when it is stored
}

// ciRunView is one requested run: its header, and its jobs.
type ciRunView struct {
	id   int64
	head string
	jobs []ciJobView
}

func findCIRunsByID(c *Client, scope url.Values, ids []int64) *mcp.CallToolResult {
	q := url.Values{}
	for k, v := range scope {
		q[k] = v
	}
	idText := make([]string, len(ids))
	for i, id := range ids {
		idText[i] = strconv.FormatInt(id, 10)
	}
	q.Set("run_id", strings.Join(idText, ","))
	list, err := c.ListCIRuns(q)
	if err != nil {
		return mcp.NewToolResultError(err.Error())
	}
	byID := map[int64]ciRun{}
	for _, r := range list.Runs {
		byID[r.RunID] = r
	}
	views := parallelMap(len(ids), func(i int) ciRunView {
		run, ok := byID[ids[i]]
		if !ok {
			return ciRunView{id: ids[i], head: fmt.Sprintf("run %d: not found: no run with that ID in the repositories you can see (a run Weaver no longer keeps is gone too)\n", ids[i])}
		}
		detail, err := c.GetCIRun(run.Repository.ID, run.RunID)
		if err != nil {
			return ciRunView{id: ids[i], head: fmt.Sprintf("run %d: could not be read: %s\n", ids[i], oneLine(err.Error()))}
		}
		return viewCIRun(*detail)
	})
	return renderCIRuns(views)
}

func viewCIRun(d ciRunDetail) ciRunView {
	var sb strings.Builder
	fmt.Fprintf(&sb, "## run %d: %s %s\n", d.RunID, d.State, ciRunLabel(d.ciRun))
	by := ""
	if d.Actor != nil && d.Actor.Login != "" {
		by = ", by " + ciText(d.Actor.Login, 60)
	}
	fmt.Fprintf(&sb, "%s, branch %s, commit %s, %s%s, %s\n", d.Repository.label(), ciBranch(d.HeadBranch),
		ciShortSHA(d.HeadSHA), ciText(d.Event, 30), by, ciAge(d.CreatedAt))
	fmt.Fprintf(&sb, "title: %q\n%s\n", ciText(d.Title, 200), ciText(d.HTMLURL, 200))
	view := ciRunView{id: d.RunID}
	if !d.JobsRead {
		if d.State == "running" || d.State == "failed" {
			sb.WriteString("(jobs have not been copied yet; Weaver reads them while a run is running and after it fails: ask again shortly)\n")
		} else {
			sb.WriteString("(jobs have not been copied: Weaver reads a run's jobs only when it sees the run running or failed, and this run had finished without failing)\n")
		}
		view.head = sb.String()
		return view
	}
	sb.WriteString("\njobs:\n")
	view.head = sb.String()
	for _, j := range d.Jobs {
		view.jobs = append(view.jobs, viewCIJob(j))
	}
	if len(d.Jobs) == 0 {
		view.head += "(none)\n"
	}
	return view
}

func viewCIJob(j ciJob) ciJobView {
	var head strings.Builder
	line := fmt.Sprintf("- job %s: %s", ciText(j.Name, 80), ciStateWord(j.State, j.Conclusion))
	if span := ciSpan(j.StartedAt, j.CompletedAt); span != "" {
		line += ", " + span
	}
	fmt.Fprintf(&head, "%s (job %d)\n", line, j.JobID)
	for _, s := range j.Steps {
		mark := ciStateWord(s.State, s.Conclusion)
		if s.State == "failed" {
			mark = "FAILED"
		}
		fmt.Fprintf(&head, "  step %d %s: %s\n", s.Number, ciText(s.Name, 80), mark)
	}
	view := ciJobView{head: head.String()}
	if j.State != "failed" && (j.Log.State == "" || j.Log.State == "none") {
		return view
	}
	switch j.Log.State {
	case "stored":
		view.logHead = "  log (last lines):\n"
		if j.Log.Truncated {
			view.logHead += "  (earlier lines of this log were dropped)\n"
		}
		if j.Log.Excerpt != nil {
			view.excerpt = strings.TrimRight(*j.Log.Excerpt, "\n")
		}
		if view.excerpt == "" {
			view.logHead += "  (the stored log is empty)\n"
		}
	case "pending":
		view.logHead = "  log: not copied yet; ask again shortly\n"
	case "gone":
		view.logHead = "  log: GitHub no longer has this log\n"
	case "too_large":
		view.logHead = "  log: too large to copy; open the job on GitHub: " + ciText(j.HTMLURL, 200) + "\n"
	case "needs_credential":
		view.logHead = "  log: reading this log needs a GitHub credential on the repository, and none is set up\n"
	default:
		view.logHead = "  log: none was copied\n"
	}
	return view
}

// fenced prints text in a fence no backtick run inside it can close.
func fenced(text string) string {
	fence := promptFence(text)
	return fence + "\n" + text + "\n" + fence + "\n"
}

// cutToTail returns the longest suffix of s that starts on a line boundary and
// is at most limit bytes, and whether anything was cut. A last line longer than
// limit is cut mid-line, at a character.
func cutToTail(s string, limit int) (string, bool) {
	if len(s) <= limit {
		return s, false
	}
	if limit <= 0 {
		return "", true
	}
	start := len(s) - limit
	if s[start-1] != '\n' {
		if i := strings.Index(s[start:], "\n"); i >= 0 && start+i+1 < len(s) {
			return s[start+i+1:], true
		}
		for start < len(s) && !isRuneStart(s[start]) {
			start++
		}
	}
	return s[start:], true
}

func isRuneStart(b byte) bool { return b&0xC0 != 0x80 }

// render prints a job with its excerpt cut to its last n bytes; n 0 leaves the
// excerpt out.
func (j ciJobView) render(n int) string {
	if j.excerpt == "" {
		return j.head + j.logHead
	}
	if n <= 0 {
		return j.head + j.logHead + "  (excerpt left out to fit: see the end of this result)\n"
	}
	tail, cut := cutToTail(j.excerpt, n)
	note := ""
	if cut {
		note = "  (cut again to fit: earlier lines left out)\n"
	}
	return j.head + j.logHead + note + fenced(tail)
}

func (v ciRunView) render(allot []int) string {
	var sb strings.Builder
	sb.WriteString(v.head)
	for i, j := range v.jobs {
		n := 0
		if allot != nil {
			n = allot[i]
		}
		sb.WriteString(j.render(n))
	}
	sb.WriteString("\n")
	return sb.String()
}

// renderCIRuns builds the result. Every requested run ends up printed (a
// run not found prints its own line) or named in the trailer with the call
// that returns it. Every run's bare form (header, jobs, steps) goes in first,
// in order; a run whose bare form does not fit the room left is skipped and
// named, and later runs that fit still print. What room remains is then shared
// among the excerpts, each keeping its end.
func renderCIRuns(all []ciRunView) *mcp.CallToolResult {
	out := &output{}
	var views []ciRunView
	var dropped []ciRunView
	used := 0
	for _, v := range all {
		if size := len(v.render(nil)); used+size <= out.room() {
			views = append(views, v)
			used += size
		} else {
			dropped = append(dropped, v)
		}
	}
	var notes []string
	if len(views) == 0 && len(dropped) > 0 {
		// The first run alone is bigger than a result may be: keep its start,
		// so that asking for it alone returns something.
		v := dropped[0]
		dropped = dropped[1:]
		out.addCut(v.render(nil))
		notes = append(notes, fmt.Sprintf("the rest of run %d (more jobs and steps than one result holds): its page on GitHub has them", v.id))
	}

	// Share the room left among the excerpts, the shortest first.
	type slot struct{ run, job, size int }
	var slots []slot
	allot := make([][]int, len(views))
	for ri, v := range views {
		allot[ri] = make([]int, len(v.jobs))
		for ji, j := range v.jobs {
			if j.excerpt != "" {
				slots = append(slots, slot{ri, ji, len(j.excerpt)})
			}
		}
	}
	slices.SortStableFunc(slots, func(a, b slot) int { return a.size - b.size })
	avail := out.room() - used
	for k, s := range slots {
		take := min(s.size, avail/(len(slots)-k)-ciExcerptOverhead)
		if take < min(ciExcerptMin, s.size) {
			continue
		}
		allot[s.run][s.job] = take
		avail -= take + ciExcerptOverhead
	}

	// The estimate above guesses what a fence and a cut note take. Measure the
	// real text, and while it overflows halve the largest excerpt (down to
	// ciExcerptMin, then to nothing): the bare forms alone fit, so this ends.
	texts := make([]string, len(views))
	for {
		total := 0
		for ri, v := range views {
			texts[ri] = v.render(allot[ri])
			total += len(texts[ri])
		}
		if total <= out.room() {
			break
		}
		bi, bj, most := -1, -1, 0
		for ri := range views {
			for ji, n := range allot[ri] {
				if n > most {
					bi, bj, most = ri, ji, n
				}
			}
		}
		if bi < 0 {
			break // nothing left to cut; the bare forms fit by construction
		}
		// Halving stops at ciExcerptMin, so a step that would cross it keeps
		// an excerpt that still fits there; only one already at the minimum
		// is left out.
		allot[bi][bj] = max(most/2, ciExcerptMin)
		if most <= ciExcerptMin {
			allot[bi][bj] = 0
		}
	}

	for ri, v := range views {
		if !out.add(texts[ri]) { // not reached while the bare forms fit; never lose a run if it is
			dropped = append(dropped, v)
			continue
		}
		for ji, j := range v.jobs {
			if j.excerpt != "" && allot[ri][ji] < len(j.excerpt) {
				notes = append(notes, fmt.Sprintf("earlier log lines of run %d: call find_ci_runs with runs [%d] alone for more of them", v.id, v.id))
				break
			}
		}
	}
	for _, v := range dropped {
		notes = append(notes, fmt.Sprintf("run %d did not fit: call find_ci_runs with runs [%d] alone", v.id, v.id))
	}
	for _, n := range notes {
		out.left(n)
	}
	return out.result()
}
