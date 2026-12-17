package main

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
)

// get_items: whole work items in one call.

var getItemsIncludes = []string{"comments", "relations", "sub_items", "repositories", "history", "attachments", "time", "problems"}

var getItemsDefaultIncludes = []string{"comments", "relations", "sub_items", "repositories", "problems"}

func getItemsTool(string) mcp.Tool {
	return rawTool("get_items",
		"Read work items in full: every field, the description and, by default, comments, relations, sub-items, linked repositories and possible problems. Pass every item you need in one call.",
		`{"type":"object","required":["items"],"properties":{
"items":{"type":"array","items":{"type":"string"},"description":"Item references: KEY-N, or namespace/KEY-N when the key exists in several namespaces"},
"include":{"type":"array","items":{"type":"string","enum":["comments","relations","sub_items","repositories","history","attachments","time","problems"]},"description":"Sections to add. Default: comments, relations, sub_items, repositories, problems"},
"comments_skip":{"type":"integer","description":"Skip this many of the newest comments, to read older ones"}}}`)
}

type getItemsArgs struct {
	Items        []string `json:"items"`
	Include      []string `json:"include"`
	CommentsSkip int      `json:"comments_skip"`
}

// itemView is one item rendered in parts, so the size limit can keep the
// parts that matter most.
type itemView struct {
	ref      string
	err      error
	head     string   // title and fields
	desc     string   // description
	sections string   // every included section but comments
	comments []string // oldest first
	// withComments is whether comments were asked for (and read).
	withComments bool
}

func handleGetItems(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args getItemsArgs
	if err := request.BindArguments(&args); err != nil {
		return mcp.NewToolResultError("invalid arguments: " + err.Error()), nil
	}
	if err := checkTargets(len(args.Items), "items"); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	include := args.Include
	if len(include) == 0 {
		include = getItemsDefaultIncludes
	}
	for _, inc := range include {
		if !slices.Contains(getItemsIncludes, inc) {
			return mcp.NewToolResultError(fmt.Sprintf("unknown include %q; use any of %s", inc, strings.Join(getItemsIncludes, ", "))), nil
		}
	}
	if args.CommentsSkip < 0 {
		return mcp.NewToolResultError("comments_skip must be 0 or more"), nil
	}
	c, err := apiClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	// Load the project directory once, before the parallel reads share it.
	if _, err := projectDirectory(c, false); err != nil {
		return mcp.NewToolResultError("listing projects: " + err.Error()), nil
	}

	views := parallelMap(len(args.Items), func(i int) itemView {
		return loadItemView(c, args.Items[i], include, args.CommentsSkip)
	})
	return renderItemViews(views, args.CommentsSkip), nil
}

// loadItemView reads one item and its included sections.
func loadItemView(c *Client, ref string, include []string, commentsSkip int) itemView {
	v := itemView{ref: ref}
	loc, err := resolveItem(c, ref)
	if err != nil {
		v.err = err
		return v
	}
	nc := c.in(loc.Namespace)
	item, err := nc.GetWorkItem(loc.Key, loc.Number)
	if err != nil {
		v.err = err
		return v
	}
	v.ref = showItem(c, loc)
	names := userNames(nc, loc.Key)
	v.head = formatItemHead(nc, v.ref, item, names)
	if item.Description != nil && strings.TrimSpace(*item.Description) != "" {
		v.desc = "\n### Description\n\n" + strings.TrimRight(*item.Description, "\n") + "\n"
	}

	var sections strings.Builder
	for _, inc := range include {
		switch inc {
		case "comments":
			comments, err := nc.ListComments(loc.Key, loc.Number)
			if err != nil {
				fmt.Fprintf(&sections, "\n### Comments\n\nCould not be read: %v\n", err)
				continue
			}
			v.withComments = true
			if commentsSkip > 0 {
				comments = comments[:max(0, len(comments)-commentsSkip)]
			}
			for _, cm := range comments {
				v.comments = append(v.comments, formatComment(cm, names))
			}
		case "relations":
			sections.WriteString(sectionOrError("Relations", func() (string, error) {
				rels, err := nc.ListRelations(loc.Key, loc.Number)
				if err != nil {
					return "", err
				}
				var sb strings.Builder
				for _, r := range rels {
					fmt.Fprintf(&sb, "- %s %s %s (%s → %s)\n", r.SourceDisplayID, r.RelationType, r.TargetDisplayID, r.SourceTitle, r.TargetTitle)
				}
				return sb.String(), nil
			}))
		case "sub_items":
			sections.WriteString(sectionOrError("Sub-items", func() (string, error) {
				subs, err := nc.ListSubItems(loc.Key, loc.Number)
				if err != nil {
					return "", err
				}
				var sb strings.Builder
				for _, s := range subs.Items {
					who := "unassigned"
					if s.AssigneeDisplayName != nil && *s.AssigneeDisplayName != "" {
						who = *s.AssigneeDisplayName
					}
					fmt.Fprintf(&sb, "- %s [%s] %s (%s, %s, %s)\n", s.DisplayID, s.Type, s.Title, s.Status, s.Priority, who)
				}
				return sb.String(), nil
			}))
		case "repositories":
			sections.WriteString(sectionOrError("Repositories", func() (string, error) {
				repos, err := nc.ListItemRepos(loc.Key, loc.Number)
				if err != nil {
					return "", err
				}
				var sb strings.Builder
				for _, r := range repos {
					fmt.Fprintf(&sb, "- %s\n", formatRepoLine(r))
				}
				return sb.String(), nil
			}))
		case "history":
			sections.WriteString(sectionOrError("History", func() (string, error) {
				events, err := nc.ListEvents(loc.Key, loc.Number)
				if err != nil {
					return "", err
				}
				var sb strings.Builder
				for _, e := range events {
					actor := "system"
					if e.Actor != nil && e.Actor.DisplayName != "" {
						actor = e.Actor.DisplayName
					}
					fmt.Fprintf(&sb, "- %s %s by %s", e.CreatedAt, e.EventType, actor)
					if name := viaAgentName(e.Metadata["via_agent_name"]); name != "" {
						fmt.Fprintf(&sb, " via %s", name)
					}
					if e.FieldName != nil {
						fmt.Fprintf(&sb, " (%s: %s → %s)", *e.FieldName, deref(e.OldValue, "none"), deref(e.NewValue, "none"))
					}
					sb.WriteString("\n")
				}
				return sb.String(), nil
			}))
		case "attachments":
			sections.WriteString(sectionOrError("Attachments", func() (string, error) {
				atts, err := nc.ListAttachments(loc.Key, loc.Number)
				if err != nil {
					return "", err
				}
				var sb strings.Builder
				for _, a := range atts {
					fmt.Fprintf(&sb, "- %s (%s, %d bytes) id %s", a.Filename, a.ContentType, a.SizeBytes, a.ID)
					if a.Comment != "" {
						fmt.Fprintf(&sb, " — %s", a.Comment)
					}
					if a.DownloadURL != "" {
						fmt.Fprintf(&sb, " %s", a.DownloadURL)
					}
					sb.WriteString("\n")
				}
				return sb.String(), nil
			}))
		case "problems":
			if item.OpenFindingsCount == 0 {
				continue
			}
			findings, err := nc.ListFindings(loc.Key, loc.Number)
			switch {
			case err != nil:
				fmt.Fprintf(&sections, "\n### Problems\n\nCould not be read: %v\n", err)
			case len(findings) > 0:
				sections.WriteString("\n### Problems\n\n" + formatProblems(v.ref, findings))
			}
		case "time":
			sections.WriteString(sectionOrError("Time logged", func() (string, error) {
				list, err := nc.ListTimeEntries(loc.Key, loc.Number)
				if err != nil {
					return "", err
				}
				var sb strings.Builder
				for _, e := range list.Entries {
					fmt.Fprintf(&sb, "- %s by %s, started %s, entry id %s", formatMinutes(e.DurationSeconds), nameOr(names, e.UserID), e.StartedAt, e.ID)
					if e.Description != nil && *e.Description != "" {
						fmt.Fprintf(&sb, " — %s", *e.Description)
					}
					sb.WriteString("\n")
				}
				if len(list.Entries) > 0 {
					fmt.Fprintf(&sb, "Total: %s\n", formatMinutes(list.TotalLoggedSeconds))
				}
				return sb.String(), nil
			}))
		}
	}
	v.sections = sections.String()
	return v
}

// maxProblemFindings caps the findings the Problems section lists, so an item
// with a long run of them does not fill the result.
const maxProblemFindings = 20

// formatProblems renders the Problems section's body, one finding per entry,
// at most maxProblemFindings of them in the order given, then a line counting
// the rest. Finding text is item text, so each statement and explanation is
// put on one line.
func formatProblems(displayID string, findings []Finding) string {
	var sb strings.Builder
	sb.WriteString("Found by Weaver's automatic item check, which can be wrong: read the other item before relying on a finding.\n\n")
	shown := findings[:min(len(findings), maxProblemFindings)]
	for _, f := range shown {
		lead := f.Kind
		// A self_stale finding's other is the item itself, so its line names
		// no other item.
		if f.Kind != "self_stale" && f.Other.DisplayID != "" {
			otherRef := fmt.Sprintf("%s (%s)", f.Other.DisplayID, oneLineWhole(f.Other.Title))
			switch f.Kind {
			case "duplicate":
				lead = "duplicate of " + otherRef
			case "overlap", "conflict":
				lead = f.Kind + " with " + otherRef
			case "stale":
				lead = "stale since " + otherRef
			default:
				lead = f.Kind + " " + otherRef
			}
		}
		if f.Confidence == "medium" {
			lead += ", less certain"
		}
		fmt.Fprintf(&sb, "- %s: %s\n", lead, oneLineWhole(f.Explanation))
		mine, theirs := displayID, f.Other.DisplayID
		if f.Kind == "self_stale" {
			mine, theirs = "Description", "Comments"
		}
		if f.Statement != "" {
			fmt.Fprintf(&sb, "  %s: %q\n", mine, oneLineWhole(f.Statement))
		}
		if f.OtherStatement != "" {
			fmt.Fprintf(&sb, "  %s: %q\n", theirs, oneLineWhole(f.OtherStatement))
		}
	}
	switch rest := len(findings) - len(shown); rest {
	case 0:
	case 1:
		sb.WriteString("…and 1 more open finding.\n")
	default:
		fmt.Fprintf(&sb, "…and %d more open findings.\n", rest)
	}
	return sb.String()
}

// oneLineWhole joins the words of s with single spaces, so text holding
// newlines prints on one line; unlike oneLine it never cuts the text short.
func oneLineWhole(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// sectionOrError renders a titled section, "none" when it is empty, or the
// reason it could not be read.
func sectionOrError(title string, body func() (string, error)) string {
	text, err := body()
	switch {
	case err != nil:
		return fmt.Sprintf("\n### %s\n\nCould not be read: %v\n", title, err)
	case text == "":
		return fmt.Sprintf("\n### %s\n\nNone.\n", title)
	}
	return fmt.Sprintf("\n### %s\n\n%s", title, text)
}

func deref(s *string, fallback string) string {
	if s == nil || *s == "" {
		return fallback
	}
	return *s
}

// nameOr returns the display name for a user ID, or the ID when unknown.
func nameOr(names map[string]string, id string) string {
	if n := names[id]; n != "" {
		return n
	}
	return id
}

// formatMinutes renders a duration in seconds as "1h 30m" or "45m".
func formatMinutes(seconds int) string {
	m := seconds / 60
	if m >= 60 {
		if m%60 == 0 {
			return fmt.Sprintf("%dh", m/60)
		}
		return fmt.Sprintf("%dh %dm", m/60, m%60)
	}
	return fmt.Sprintf("%dm", m)
}

// formatRepoLine prints a repository by the name that selects it.
func formatRepoLine(r SourceRepo) string {
	name := r.Name
	if r.FullName != nil && *r.FullName != "" {
		name = *r.FullName
	}
	if r.DefaultBranch != nil && *r.DefaultBranch != "" {
		name += " (default branch " + *r.DefaultBranch + ")"
	}
	if r.Archived != nil && *r.Archived {
		name += " (archived)"
	}
	return name
}

// viaAgentName is the agent name a via-agent mark shows, or "" for none: a
// name that is not a string, or is blank after trimming, draws no mark, as on
// the web (web/src/utils/viaAgent.ts).
func viaAgentName(name any) string {
	s, _ := name.(string)
	return strings.TrimSpace(s)
}

func formatComment(cm Comment, names map[string]string) string {
	author := "unknown"
	if cm.AuthorID != nil {
		author = nameOr(names, *cm.AuthorID)
	}
	flag := ""
	if cm.Visibility == "internal" {
		flag = " [internal]"
	}
	via := ""
	if cm.ViaAgent != nil {
		if name := viaAgentName(cm.ViaAgent.Name); name != "" {
			via = " · via " + name
		}
	}
	return fmt.Sprintf("**%s**%s · %s · comment id %s%s\n%s\n\n", author, via, cm.CreatedAt, cm.ID, flag, strings.TrimRight(cm.Body, "\n"))
}

// formatItemHead prints an item's title and every field that has a value.
// c must be in the item's namespace: milestone and queue names come from it.
func formatItemHead(c *Client, ref string, item *WorkItem, names map[string]string) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "## %s: %s\n\n", ref, item.Title)
	field := func(name, value string) {
		if value != "" {
			fmt.Fprintf(&sb, "- **%s**: %s\n", name, value)
		}
	}
	field("Link", item.URL)
	field("Type", item.Type)
	field("Status", item.Status)
	field("Priority", item.Priority)
	if item.Parent != nil {
		field("Parent", fmt.Sprintf("%s (%s) [%s]", item.Parent.DisplayID, item.Parent.Title, item.Parent.Status))
	}
	if s := item.SubItemSummary; s != nil && s.Total > 0 {
		text := fmt.Sprintf("%d/%d completed", s.Completed, s.Total)
		if s.Blocked > 0 {
			text += fmt.Sprintf(", %d blocked", s.Blocked)
		}
		field("Sub-items", text)
	}
	if item.BlockerSummary != nil && item.BlockerSummary.Open > 0 {
		field("Blocked by", fmt.Sprintf("%d open item(s)", item.BlockerSummary.Open))
	}
	if item.AssigneeID != nil {
		field("Assignee", nameOr(names, *item.AssigneeID))
	} else {
		field("Assignee", "unassigned")
	}
	if item.ReporterName != "" {
		field("Reporter", item.ReporterName)
	} else if item.ReporterID != "" {
		field("Reporter", nameOr(names, item.ReporterID))
	}
	if item.MilestoneID != nil {
		field("Milestone", milestoneName(c, item.ProjectKey, *item.MilestoneID))
	}
	if item.QueueID != nil {
		name := *item.QueueID
		if q, err := resolveQueue(c, item.ProjectKey, *item.QueueID); err == nil {
			name = q.Label
		}
		field("Queue", name)
	}
	field("Labels", strings.Join(item.Labels, ", "))
	field("Due date", deref(item.DueDate, ""))
	if item.EstimatedSeconds != nil && *item.EstimatedSeconds > 0 {
		field("Estimate", formatMinutes(*item.EstimatedSeconds))
	}
	if item.Complexity != nil {
		field("Complexity", *item.Complexity)
	}
	field("Visibility", item.Visibility)
	field("Resolved", deref(item.ResolvedAt, ""))
	field("Created", item.CreatedAt)
	field("Updated", item.UpdatedAt)
	return sb.String()
}

// renderItemViews fits the items into the result. When everything fits it is
// all printed. Otherwise each item gets an equal share: its fields, then its
// description, then its other sections, then its newest comments; what did
// not fit is named with the call that returns it.
func renderItemViews(views []itemView, commentsSkip int) *mcp.CallToolResult {
	var out output
	failed := 0
	total := 0
	for _, v := range views {
		total += len(v.head) + len(v.desc) + len(v.sections) + 40
		for _, cm := range v.comments {
			total += len(cm)
		}
	}
	fits := total <= out.room()
	share := out.room() / max(1, len(views))
	const minShare = 1500
	if share < minShare {
		share = minShare
	}

	var notShown []string
	for _, v := range views {
		if v.err != nil {
			failed++
			out.add(fmt.Sprintf("## %s\n\nFAILED: %v\n\n", v.ref, v.err))
			continue
		}
		if fits {
			out.add(v.head + v.desc + v.sections)
			if v.withComments {
				out.add(commentsSection(v.comments, 0, commentsSkip))
			}
			out.add("\n")
			continue
		}
		if out.room() < len(v.head)+200 {
			notShown = append(notShown, v.ref)
			continue
		}
		budget := min(share, out.room())
		out.add(v.head)
		budget -= len(v.head)

		if v.desc != "" {
			if len(v.desc) <= budget {
				out.add(v.desc)
				budget -= len(v.desc)
			} else {
				kept, _ := cutToLines(v.desc, max(0, budget-200))
				out.add(kept + "\n(description cut: " + fmt.Sprint(len(v.desc)-len(kept)) + " more characters)\n")
				budget -= len(kept) + 60
				out.left(fmt.Sprintf("%s: the rest of its description, its sections and comments. Call get_items with it alone", v.ref))
				out.add("\n")
				continue
			}
		}
		if len(v.sections) <= budget {
			out.add(v.sections)
			budget -= len(v.sections)
		} else if v.sections != "" {
			out.left(fmt.Sprintf("%s: its sections and comments. Call get_items with it alone", v.ref))
			out.add("\n")
			continue
		}
		// Newest comments first, until the share is used.
		keep := 0
		for i := len(v.comments) - 1; i >= 0; i-- {
			if len(v.comments[i]) > budget-80 {
				break
			}
			budget -= len(v.comments[i])
			keep++
		}
		older := len(v.comments) - keep
		if v.withComments {
			out.add(commentsSection(v.comments[older:], older, commentsSkip))
		}
		if older > 0 {
			out.left(fmt.Sprintf("%s: %d earlier comments. Call get_items with items [%s], include [comments], comments_skip %d",
				v.ref, older, v.ref, commentsSkip+keep))
		}
		out.add("\n")
	}
	if len(notShown) > 0 {
		out.left("items not shown, call get_items with them: " + strings.Join(notShown, ", "))
	}
	if failed == len(views) {
		return mcp.NewToolResultError(out.text())
	}
	return out.result()
}

// commentsSection prints comments oldest first. older is how many earlier
// comments are not printed, and skipped how many newer ones the caller asked
// to skip.
func commentsSection(comments []string, older, skipped int) string {
	if len(comments) == 0 && older == 0 && skipped == 0 {
		return "\n### Comments\n\nNone.\n"
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "\n### Comments (%d shown", len(comments))
	if older > 0 {
		fmt.Fprintf(&sb, ", %d earlier left out", older)
	}
	if skipped > 0 {
		fmt.Fprintf(&sb, ", %d newer skipped", skipped)
	}
	sb.WriteString(")\n\n")
	for _, cm := range comments {
		sb.WriteString(cm)
	}
	return sb.String()
}
