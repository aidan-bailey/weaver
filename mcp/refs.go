package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// References. A tool call names what it acts on; the server keeps no "current
// namespace". An item is KEY-N or namespace/KEY-N, a project KEY or
// namespace/KEY, and users, milestones, queues and repositories are given by
// name. A bare key resolves against the projects the caller can see; a name
// that matches nothing, or several things, fails with the candidates.

const defaultNamespace = "default"

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func isUUID(s string) bool { return uuidPattern.MatchString(s) }

// normalizeNamespace maps the spellings of the default namespace ("", "d",
// "default") to "default" and leaves any other slug alone.
func normalizeNamespace(ns string) string {
	ns = strings.TrimSpace(ns)
	if ns == "" || ns == "d" || ns == defaultNamespace {
		return defaultNamespace
	}
	return ns
}

// apiClient returns a client for the configured Weaver instance. Its
// namespace is unset: a tool places it with in() once a reference resolves.
func apiClient() (*Client, error) {
	baseURL, apiKey, _, err := ResolveAuth()
	if err != nil {
		return nil, fmt.Errorf("authentication error: %w", err)
	}
	if baseURL == "" {
		return nil, fmt.Errorf("WEAVER_URL not set. Set the environment variable or run the login tool first")
	}
	if apiKey == "" {
		return nil, fmt.Errorf("not authenticated. Set WEAVER_API_KEY environment variable or run the login tool")
	}
	return NewClient(baseURL, apiKey, ""), nil
}

// in returns a copy of the client whose project routes use namespace ns.
func (c *Client) in(ns string) *Client {
	cp := *c
	cp.namespace = normalizeNamespace(ns)
	return &cp
}

// --- Lookup cache ---

// lookupTTL bounds how long a name lookup (the project directory, a project's
// milestones, queues or repositories) is reused. Nothing else is kept between
// tool calls.
const lookupTTL = 60 * time.Second

type lookupEntry struct {
	value any
	at    time.Time
}

var (
	lookupMu    sync.Mutex
	lookupStore = map[string]lookupEntry{}
)

// resetLookups empties the lookup cache.
func resetLookups() {
	lookupMu.Lock()
	defer lookupMu.Unlock()
	lookupStore = map[string]lookupEntry{}
}

// forgetLookup drops one cached value, after a write that changed it.
func forgetLookup(key string) {
	lookupMu.Lock()
	defer lookupMu.Unlock()
	delete(lookupStore, key)
}

// lookup returns the cached value for key, or fetches and caches it. With
// refresh it always fetches: a name that missed the cache may be new.
func lookup[T any](key string, refresh bool, fetch func() (T, error)) (T, error) {
	if !refresh {
		lookupMu.Lock()
		e, ok := lookupStore[key]
		lookupMu.Unlock()
		if ok && time.Since(e.at) < lookupTTL {
			if v, ok := e.value.(T); ok {
				return v, nil
			}
		}
	}
	v, err := fetch()
	if err != nil {
		var zero T
		return zero, err
	}
	lookupMu.Lock()
	lookupStore[key] = lookupEntry{value: v, at: time.Now()}
	lookupMu.Unlock()
	return v, nil
}

// --- Projects and items ---

// ListAllProjects lists every project the caller can see, across namespaces.
func (c *Client) ListAllProjects() ([]Project, error) {
	data, err := c.doRequest("GET", "/api/v1/projects", nil)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var projects []Project
	if err := json.Unmarshal(resp.Data, &projects); err != nil {
		return nil, fmt.Errorf("decode projects: %w", err)
	}
	for i := range projects {
		projects[i].NamespaceSlug = normalizeNamespace(projects[i].NamespaceSlug)
	}
	return projects, nil
}

// projectDirectory is every project the caller can see.
func projectDirectory(c *Client, refresh bool) ([]Project, error) {
	return lookup("projects", refresh, c.ListAllProjects)
}

// projectLoc is a resolved project: its namespace slug and canonical key.
type projectLoc struct {
	Namespace string
	Key       string
}

// splitNamespace splits "namespace/rest" into its parts; ns is "" when the
// reference is bare.
func splitNamespace(ref string) (ns, rest string) {
	ref = strings.TrimSpace(ref)
	if i := strings.Index(ref, "/"); i >= 0 {
		return normalizeNamespace(ref[:i]), strings.TrimSpace(ref[i+1:])
	}
	return "", ref
}

// resolveProject resolves a project reference (KEY or namespace/KEY).
func resolveProject(c *Client, ref string) (projectLoc, error) {
	ns, key := splitNamespace(ref)
	if key == "" {
		return projectLoc{}, fmt.Errorf("empty project reference; give KEY or namespace/KEY")
	}
	for _, refresh := range []bool{false, true} {
		projects, err := projectDirectory(c, refresh)
		if err != nil {
			return projectLoc{}, fmt.Errorf("listing projects: %w", err)
		}
		var matches []projectLoc
		for _, p := range projects {
			if strings.EqualFold(p.Key, key) && (ns == "" || p.NamespaceSlug == ns) {
				matches = append(matches, projectLoc{Namespace: p.NamespaceSlug, Key: p.Key})
			}
		}
		switch {
		case len(matches) == 1:
			return matches[0], nil
		case len(matches) > 1:
			if home := os.Getenv("WEAVER_NAMESPACE"); home != "" {
				for _, m := range matches {
					if m.Namespace == normalizeNamespace(home) {
						return m, nil
					}
				}
			}
			names := make([]string, len(matches))
			for i, m := range matches {
				names[i] = m.Namespace + "/" + m.Key
			}
			sort.Strings(names)
			return projectLoc{}, fmt.Errorf("project %s exists in several namespaces: %s. Use one of those qualified forms", key, strings.Join(names, ", "))
		}
	}
	if ns != "" {
		// A qualified reference the directory does not list (a project made a
		// moment ago, or one the caller cannot see): let the API answer.
		return projectLoc{Namespace: ns, Key: key}, nil
	}
	return projectLoc{}, fmt.Errorf("no project %s among the projects you can see; get_projects lists them", key)
}

// itemLoc is a resolved work item.
type itemLoc struct {
	projectLoc
	Number int
}

// ID is the item's display ID, KEY-N.
func (l itemLoc) ID() string { return fmt.Sprintf("%s-%d", l.Key, l.Number) }

// resolveItem resolves an item reference (KEY-N or namespace/KEY-N).
func resolveItem(c *Client, ref string) (itemLoc, error) {
	ns, rest := splitNamespace(ref)
	i := strings.LastIndex(rest, "-")
	if i <= 0 || i == len(rest)-1 {
		return itemLoc{}, fmt.Errorf("invalid item reference %q: expected KEY-N or namespace/KEY-N (e.g. TF-141)", ref)
	}
	n, err := strconv.Atoi(rest[i+1:])
	if err != nil || n <= 0 {
		return itemLoc{}, fmt.Errorf("invalid item number in %q: expected KEY-N or namespace/KEY-N (e.g. TF-141)", ref)
	}
	projectRef := rest[:i]
	if ns != "" {
		projectRef = ns + "/" + projectRef
	}
	p, err := resolveProject(c, projectRef)
	if err != nil {
		return itemLoc{}, err
	}
	return itemLoc{projectLoc: p, Number: n}, nil
}

// showProject prints a project so it can be passed back as a reference: the
// bare key, or namespace/KEY when the key exists in more than one visible
// namespace.
func showProject(c *Client, p projectLoc) string {
	projects, err := projectDirectory(c, false)
	if err != nil {
		return p.Namespace + "/" + p.Key
	}
	seen := 0
	for _, q := range projects {
		if strings.EqualFold(q.Key, p.Key) {
			seen++
		}
	}
	if seen > 1 {
		return p.Namespace + "/" + p.Key
	}
	return p.Key
}

// showItem prints an item so it can be passed back as a reference.
func showItem(c *Client, l itemLoc) string {
	return fmt.Sprintf("%s-%d", showProject(c, l.projectLoc), l.Number)
}

// --- Users ---

// resolveUser resolves a user reference (email, exact display name, "me" or
// a UUID) to the user's ID.
func resolveUser(c *Client, ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	switch {
	case ref == "":
		return "", fmt.Errorf("empty user reference")
	case isUUID(ref):
		return ref, nil
	case strings.EqualFold(ref, "me"):
		me, err := c.GetMe()
		if err != nil {
			return "", fmt.Errorf("looking up the current user: %w", err)
		}
		return me.ID, nil
	}
	users, err := c.SearchUsers(ref)
	if err != nil {
		return "", fmt.Errorf("looking up user %q: %w", ref, err)
	}
	var byEmail, byName []User
	for _, u := range users {
		if strings.EqualFold(u.Email, ref) {
			byEmail = append(byEmail, u)
		}
		if strings.EqualFold(u.DisplayName, ref) {
			byName = append(byName, u)
		}
	}
	if len(byEmail) == 1 {
		return byEmail[0].ID, nil
	}
	// The API's search leaves out the caller, so their own email or name is
	// matched here. A name they share with someone else is ambiguous, like any
	// other shared name.
	me, err := currentUser(c)
	switch {
	case err != nil && len(byName) == 1:
		return "", fmt.Errorf("checking whether %q is also your own name: %w", ref, err)
	case err == nil && strings.EqualFold(me.Email, ref):
		return me.ID, nil
	case err == nil && strings.EqualFold(me.DisplayName, ref):
		users, byName = append(users, *me), append(byName, *me)
	}
	if len(byName) == 1 {
		return byName[0].ID, nil
	}
	if len(users) == 0 {
		return "", fmt.Errorf("no user matches %q; find_users searches by name or email", ref)
	}
	names := make([]string, 0, len(users))
	for _, u := range users {
		names = append(names, fmt.Sprintf("%s <%s>", u.DisplayName, u.Email))
	}
	return "", fmt.Errorf("user %q is not an exact email or name. Candidates: %s", ref, strings.Join(names, "; "))
}

// currentUser is the user the API key belongs to, cached like other lookups.
func currentUser(c *Client) (*User, error) {
	return lookup("me", false, c.GetMe)
}

// userNames resolves user IDs to display names for printing, through the
// members of the project the IDs came from. An ID it cannot name is left out,
// and the caller prints the ID.
func userNames(c *Client, projectKey string) map[string]string {
	members, err := lookup("members|"+c.namespace+"|"+projectKey, false, func() ([]ProjectMember, error) {
		return c.ListMembers(projectKey)
	})
	names := map[string]string{}
	if err != nil {
		return names
	}
	for _, m := range members {
		names[m.UserID] = m.DisplayName
	}
	return names
}

// --- Things named within a project ---

// named is one candidate of a by-name lookup.
type named struct {
	ID    string
	Names []string // every spelling that selects it
	Label string   // how to print it
}

// pickNamed finds ref among candidates by ID or by any of its names,
// case-insensitively. what names the kind of thing, for errors.
func pickNamed(what, ref string, candidates []named) (named, bool, error) {
	ref = strings.TrimSpace(ref)
	if isUUID(ref) {
		ref = strings.ToLower(ref) // the API prints IDs in lower case
	}
	var matches []named
	for _, c := range candidates {
		if c.ID == ref {
			return c, true, nil
		}
		for _, n := range c.Names {
			if n != "" && strings.EqualFold(n, ref) {
				matches = append(matches, c)
				break
			}
		}
	}
	switch len(matches) {
	case 1:
		return matches[0], true, nil
	case 0:
		return named{}, false, nil
	}
	labels := make([]string, len(matches))
	for i, m := range matches {
		labels[i] = fmt.Sprintf("%s (id %s)", m.Label, m.ID)
	}
	return named{}, false, fmt.Errorf("%s %q matches several: %s. Use the id", what, ref, strings.Join(labels, ", "))
}

// resolveNamed resolves ref against a cached list, refetching once when the
// name is missing (it may have been created since the list was cached).
func resolveNamed(what, ref, cacheKey string, list func() ([]named, error)) (named, error) {
	var last []named
	for _, refresh := range []bool{false, true} {
		candidates, err := lookup(cacheKey, refresh, list)
		if err != nil {
			return named{}, fmt.Errorf("listing %ss: %w", what, err)
		}
		last = candidates
		got, ok, err := pickNamed(what, ref, candidates)
		if err != nil {
			return named{}, err
		}
		if ok {
			return got, nil
		}
	}
	labels := make([]string, len(last))
	for i, c := range last {
		labels[i] = c.Label
	}
	if len(labels) == 0 {
		return named{}, fmt.Errorf("no %s %q: there are none here", what, ref)
	}
	return named{}, fmt.Errorf("no %s %q. There are: %s", what, ref, strings.Join(labels, ", "))
}

// resolveMilestone resolves a milestone by name or ID within c's namespace
// and the project.
func resolveMilestone(c *Client, projectKey, ref string) (named, error) {
	return resolveNamed("milestone", ref, "milestones|"+c.namespace+"|"+projectKey, func() ([]named, error) {
		ms, err := c.ListMilestones(projectKey)
		if err != nil {
			return nil, err
		}
		out := make([]named, len(ms))
		for i, m := range ms {
			out[i] = named{ID: m.ID, Names: []string{m.Name}, Label: m.Name}
		}
		return out, nil
	})
}

// milestoneName returns the name of the project's milestone with this ID, or
// the ID when it cannot be found.
func milestoneName(c *Client, projectKey, id string) string {
	m, err := resolveMilestone(c, projectKey, id)
	if err != nil {
		return id
	}
	return m.Label
}

// resolveQueue resolves a queue by name or ID within the project.
func resolveQueue(c *Client, projectKey, ref string) (named, error) {
	return resolveNamed("queue", ref, "queues|"+c.namespace+"|"+projectKey, func() ([]named, error) {
		qs, err := c.ListQueues(projectKey)
		if err != nil {
			return nil, err
		}
		out := make([]named, len(qs))
		for i, q := range qs {
			out[i] = named{ID: q.ID, Names: []string{q.Name}, Label: q.Name}
		}
		return out, nil
	})
}

func repoNamed(r SourceRepo) named {
	n := named{ID: r.ID, Names: []string{r.Name}, Label: r.Name}
	if r.FullName != nil && *r.FullName != "" {
		n.Names = append(n.Names, *r.FullName)
		n.Label = *r.FullName
	}
	return n
}

// resolveProjectRepository resolves a repository assigned to the project by
// name, full name (owner/name) or ID.
func resolveProjectRepository(c *Client, projectKey, ref string) (named, error) {
	return resolveNamed("repository", ref, "repos|"+c.namespace+"|"+projectKey, func() ([]named, error) {
		repos, err := c.ListProjectRepos(projectKey)
		if err != nil {
			return nil, err
		}
		out := make([]named, len(repos))
		for i, r := range repos {
			out[i] = repoNamed(r)
		}
		return out, nil
	})
}

// ListAllRepositories lists every repository the caller can see, across
// namespaces, following the list's cursor to its end.
func (c *Client) ListAllRepositories() ([]SourceRepo, error) {
	var all []SourceRepo
	cursor := ""
	for page := 0; page < 50; page++ {
		q := url.Values{"limit": {"100"}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		data, err := c.doRequest("GET", "/api/v1/repositories?"+q.Encode(), nil)
		if err != nil {
			return nil, err
		}
		var resp apiResponse
		if err := json.Unmarshal(data, &resp); err != nil {
			return nil, fmt.Errorf("decode response: %w", err)
		}
		var repos []SourceRepo
		if err := json.Unmarshal(resp.Data, &repos); err != nil {
			return nil, fmt.Errorf("decode repositories: %w", err)
		}
		all = append(all, repos...)
		if resp.Meta == nil || !resp.Meta.HasMore || resp.Meta.Cursor == nil || *resp.Meta.Cursor == "" {
			break
		}
		cursor = *resp.Meta.Cursor
	}
	return all, nil
}

// resolveRepository resolves a repository by name, full name or ID among
// every repository the caller can see. The code and memory tools use it:
// their routes are keyed by repository alone.
func resolveRepository(c *Client, ref string) (named, error) {
	if isUUID(strings.TrimSpace(ref)) {
		id := strings.TrimSpace(ref)
		return named{ID: id, Label: id}, nil
	}
	return resolveNamed("repository", ref, "repos|*", func() ([]named, error) {
		repos, err := c.ListAllRepositories()
		if err != nil {
			return nil, err
		}
		out := make([]named, len(repos))
		for i, r := range repos {
			out[i] = repoNamed(r)
		}
		return out, nil
	})
}
