package service

import (
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// resolveLabelEntries turns the entries of a request, each a label id or a
// name, into the labels of reach (the labels that reach the item), in the
// order first seen and without repeats. Blank entries are ignored.
//
// An id must be in reach. A name is compared without regard to case, in three
// steps: non-repository labels by name, repository labels by qualified name,
// repository labels by bare name. The first step that matches anything
// decides: one match is the label, several are ambiguous. Every entry no step
// matches is reported together as label_not_found.
func resolveLabelEntries(entries []string, reach []model.Label) ([]model.Label, error) {
	var (
		out     []model.Label
		seen    = map[uuid.UUID]bool{}
		unknown []string
	)
	for _, raw := range entries {
		entry := strings.TrimSpace(raw)
		if entry == "" {
			continue
		}
		var matches []model.Label
		if id, err := uuid.Parse(entry); err == nil {
			l, ok := labelByID(reach, id)
			if !ok {
				return nil, model.NewKeyedError(model.ErrValidation, "label_not_applicable",
					fmt.Sprintf("label %s does not apply to this item", entry),
					map[string]string{"label": entry})
			}
			matches = []model.Label{l}
		} else {
			matches = labelsByName(reach, entry)
		}
		switch len(matches) {
		case 0:
			unknown = append(unknown, entry)
		case 1:
			if !seen[matches[0].ID] {
				seen[matches[0].ID] = true
				out = append(out, matches[0])
			}
		default:
			candidates := make([]string, len(matches))
			for i, m := range matches {
				candidates[i] = fmt.Sprintf("%s (%s)", m.QualifiedName(), m.ID)
			}
			joined := strings.Join(candidates, ", ")
			return nil, model.NewKeyedError(model.ErrValidation, "label_ambiguous",
				fmt.Sprintf("%q matches more than one label: %s", entry, joined),
				map[string]string{"name": entry, "candidates": joined})
		}
	}
	if len(unknown) > 0 {
		names := strings.Join(unknown, ", ")
		return nil, model.NewKeyedError(model.ErrValidation, "label_not_found",
			fmt.Sprintf("no label named %s applies to this item", names),
			map[string]string{"names": names})
	}
	return out, nil
}

func labelByID(labels []model.Label, id uuid.UUID) (model.Label, bool) {
	for _, l := range labels {
		if l.ID == id {
			return l, true
		}
	}
	return model.Label{}, false
}

// labelsByName returns the labels a name stands for, by the first of the three
// steps that finds any.
func labelsByName(reach []model.Label, name string) []model.Label {
	want := strings.ToLower(name)
	steps := []func(l model.Label) bool{
		func(l model.Label) bool {
			return l.Scope != model.LabelScopeRepository && strings.ToLower(l.Name) == want
		},
		func(l model.Label) bool {
			return l.Scope == model.LabelScopeRepository && strings.ToLower(l.QualifiedName()) == want
		},
		func(l model.Label) bool {
			return l.Scope == model.LabelScopeRepository && strings.ToLower(l.Name) == want
		},
	}
	for _, match := range steps {
		var found []model.Label
		for _, l := range reach {
			if match(l) {
				found = append(found, l)
			}
		}
		if len(found) > 0 {
			return found
		}
	}
	return nil
}
