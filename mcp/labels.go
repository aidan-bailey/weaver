package main

import (
	"fmt"
	"net/url"
	"strings"
)

// Labels at their four scopes, for save_labels and delete's label kind. The
// API decides who may manage a scope's labels (LabelService.check,
// api/internal/service/label.go); a 403 is only reworded here.

// labelScopeKeys are the fields that name a label's scope. An entry gives at
// most one; none means a global label.
var labelScopeKeys = []string{"namespace", "project", "repository"}

// labelScope is where a label lives, resolved.
type labelScope struct {
	Scope string // global, namespace, project or repository: a label's own scope field
	Name  string // how a result line names it: "global", "namespace acme", "project TF"
	Path  string // the scope's collection route
	Who   string // who may manage its labels, for a 403
}

// pickLabelScope returns the one scope field of an entry and its value,
// ("", "") for a global label.
func pickLabelScope(entry map[string]string) (key, ref string, err error) {
	for _, k := range labelScopeKeys {
		v, ok := entry[k]
		if !ok {
			continue
		}
		if key != "" {
			return "", "", fmt.Errorf("give at most one of %s", strings.Join(labelScopeKeys, ", "))
		}
		key, ref = k, v
	}
	return key, ref, nil
}

// describeLabel names an entry from its fields as given, for a failure line.
func describeLabel(key, ref, label string) string {
	if key == "" {
		return "global label " + label
	}
	return fmt.Sprintf("%s %s label %s", key, ref, label)
}

// resolveLabelScope resolves a scope field (key "" for global) to its route.
func resolveLabelScope(c *Client, key, ref string) (labelScope, error) {
	switch key {
	case "":
		return labelScope{Scope: "global", Name: "global", Path: "/api/v1/admin/labels", Who: "global labels need a system admin"}, nil
	case "namespace":
		slug := normalizeNamespace(ref)
		return labelScope{
			Scope: "namespace", Name: "namespace " + slug,
			Path: "/api/v1/namespaces/" + url.PathEscape(slug) + "/labels",
			Who:  fmt.Sprintf("labels of namespace %s need its owner or admin", slug),
		}, nil
	case "project":
		p, err := resolveProject(c, ref)
		if err != nil {
			return labelScope{}, err
		}
		shown := showProject(c, p)
		return labelScope{
			Scope: "project", Name: "project " + shown,
			Path: "/api/v1" + c.in(p.Namespace).nsPrefix() + "/projects/" + url.PathEscape(p.Key) + "/labels",
			Who:  fmt.Sprintf("labels of project %s need its owner or admin", shown),
		}, nil
	case "repository":
		id, name, ns, err := resolveLabelRepository(c, ref)
		if err != nil {
			return labelScope{}, err
		}
		return labelScope{
			Scope: "repository", Name: "repository " + name,
			Path: "/api/v1/namespaces/" + url.PathEscape(ns) + "/repositories/" + url.PathEscape(id) + "/labels",
			Who:  fmt.Sprintf("labels of repository %s need an owner or admin of its namespace", name),
		}, nil
	}
	return labelScope{}, fmt.Errorf("unknown label scope %q", key)
}

// resolveLabelRepository resolves a repository by name, full name or ID among
// those the caller can see, with its namespace's slug, which a repository's
// label route needs. Unlike resolveRepository it lists even for an ID.
func resolveLabelRepository(c *Client, ref string) (id, name, namespace string, err error) {
	for _, refresh := range []bool{false, true} {
		repos, err := lookup("repos|labels", refresh, c.ListAllRepositories)
		if err != nil {
			return "", "", "", fmt.Errorf("listing repositories: %w", err)
		}
		candidates := make([]named, len(repos))
		for i, r := range repos {
			candidates[i] = repoNamed(r)
		}
		got, ok, err := pickNamed("repository", ref, candidates)
		if err != nil {
			return "", "", "", err
		}
		if !ok {
			continue
		}
		for _, r := range repos {
			if r.ID == got.ID {
				return r.ID, got.Label, normalizeNamespace(r.NamespaceSlug), nil
			}
		}
	}
	return "", "", "", fmt.Errorf("no repository %q among the repositories you can see", ref)
}

// resolveOwnLabel finds ref, an ID or a name (case-insensitive), among the
// labels s itself owns. A scope's list also holds the labels it inherits,
// which are left out, so an edit or delete never reaches a label of another
// scope. The list is cached and fetched again once on a miss: an earlier
// entry of the same call may have just created the label.
func resolveOwnLabel(c *Client, s labelScope, ref string) (Label, error) {
	for _, refresh := range []bool{false, true} {
		labels, err := lookup(s.cacheKey(), refresh, func() ([]Label, error) { return c.ListScopeLabels(s.Path) })
		if err != nil {
			return Label{}, labelPermission(s, fmt.Errorf("listing labels: %w", err))
		}
		var own []Label
		var candidates []named
		for _, l := range labels {
			if l.Scope == s.Scope {
				own = append(own, l)
				candidates = append(candidates, named{ID: l.ID, Names: []string{l.Name}, Label: l.Name})
			}
		}
		got, ok, err := pickNamed("label", ref, candidates)
		if err != nil {
			return Label{}, err
		}
		if !ok {
			continue
		}
		for _, l := range own {
			if l.ID == got.ID {
				return l, nil
			}
		}
	}
	return Label{}, fmt.Errorf("no label %q of %s", ref, s.Name)
}

// cacheKey is the lookup key of the scope's label list.
func (s labelScope) cacheKey() string { return "labels|" + s.Path }

// forgetLabels drops the scope's cached label list after a write to it. A
// miss refetches, but a hit does not: after a rename and a create of the old
// name, a stale list would still find the renamed label by that name.
func (s labelScope) forgetLabels() { forgetLookup(s.cacheKey()) }

// labelPermission says who may manage s's labels when the API refused the
// call as forbidden.
func labelPermission(s labelScope, err error) error {
	if err != nil && strings.Contains(err.Error(), "HTTP 403") {
		return fmt.Errorf("%s: %w", s.Who, err)
	}
	return err
}
