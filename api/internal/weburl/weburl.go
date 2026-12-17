// Package weburl is the single source of truth for constructing absolute URLs
// to Weaver web resources (work items, projects, ...). Both API responses
// and background notifications build links through here so that no client ever
// has to infer the URL format.
package weburl

import (
	"fmt"
	"net/url"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// Segment maps a namespace slug to its URL path segment, mirroring the frontend
// helper in web/src/hooks/useNamespacePath.ts: the default namespace is rendered
// as "d", all other slugs are used verbatim. An empty slug is treated as the
// default namespace so links remain valid when the slug cannot be resolved.
func Segment(namespaceSlug string) string {
	if namespaceSlug == "" || namespaceSlug == model.DefaultNamespaceSlug {
		return "d"
	}
	return namespaceSlug
}

// WorkItem returns the absolute URL to a work item detail page for the given
// namespace slug, project key, and item number. baseURL is the public web base
// (e.g. https://weaver.example.com) with no trailing slash.
func WorkItem(baseURL, namespaceSlug, projectKey string, itemNumber int) string {
	return fmt.Sprintf("%s/%s/projects/%s/items/%d", baseURL, Segment(namespaceSlug), projectKey, itemNumber)
}

// Project returns the absolute URL to a project's main page.
func Project(baseURL, namespaceSlug, projectKey string) string {
	return fmt.Sprintf("%s/%s/projects/%s", baseURL, Segment(namespaceSlug), projectKey)
}

// PullRequest returns the absolute URL to a pull request page: the project's
// pull-requests route, then the repository and the number within it.
func PullRequest(baseURL, namespaceSlug, projectKey string, repoID uuid.UUID, number int) string {
	return fmt.Sprintf("%s/pull-requests/%s/%d", Project(baseURL, namespaceSlug, projectKey), repoID, number)
}

// SupportTicket returns the customer portal URL of a work item, the page a
// project's customers open instead of the staff item page.
func SupportTicket(baseURL, namespaceSlug, projectKey string, itemNumber int) string {
	return fmt.Sprintf("%s/support/%d", Project(baseURL, namespaceSlug, projectKey), itemNumber)
}

// Feed returns the absolute URL to the user's Feed page.
func Feed(baseURL string) string {
	return baseURL + "/user/feed"
}

// WorkItemAgentTab returns the work item page with ?tab=agent, which opens the
// Agents dock on it. It mirrors itemAgentTabPath in web/src/utils/needsYou.ts.
func WorkItemAgentTab(baseURL, namespaceSlug, projectKey string, itemNumber int) string {
	return WorkItem(baseURL, namespaceSlug, projectKey, itemNumber) + "?tab=agent"
}

// WorkItemChat returns the work item page with ?tab=assistant, which opens the
// dock on the item's chat; with a non-empty agentKey, on that agent's chat. It
// mirrors itemChatPath in web/src/utils/needsYou.ts.
func WorkItemChat(baseURL, namespaceSlug, projectKey string, itemNumber int, agentKey string) string {
	u := WorkItem(baseURL, namespaceSlug, projectKey, itemNumber) + "?tab=assistant"
	if agentKey != "" {
		u += "&agent=" + url.QueryEscape(agentKey)
	}
	return u
}
