package service

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

var labelColorPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// normalizeLabelName trims a label name and checks it is 1 to MaxLabelNameLen
// runes with no comma. The typed case is kept: names are compared
// case-insensitively, not stored folded.
func normalizeLabelName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", model.NewKeyedError(model.ErrValidation, "label_name_required", "label name is required", nil)
	}
	if utf8.RuneCountInString(name) > model.MaxLabelNameLen {
		return "", model.NewKeyedError(model.ErrValidation, "label_name_too_long",
			fmt.Sprintf("label name exceeds %d characters", model.MaxLabelNameLen),
			map[string]string{"max": strconv.Itoa(model.MaxLabelNameLen)})
	}
	if strings.Contains(name, ",") {
		return "", model.NewKeyedError(model.ErrValidation, "label_name_has_comma", "label name must not contain a comma", nil)
	}
	return name, nil
}

// normalizeLabelColor checks a #rrggbb colour and returns it lower-cased.
func normalizeLabelColor(raw string) (string, error) {
	if !labelColorPattern.MatchString(raw) {
		return "", model.NewKeyedError(model.ErrValidation, "label_color_invalid", "label colour must be #rrggbb", nil)
	}
	return strings.ToLower(raw), nil
}

// normalizeLabelDescription trims a label description and caps its length in runes.
func normalizeLabelDescription(raw string) (string, error) {
	desc := strings.TrimSpace(raw)
	if utf8.RuneCountInString(desc) > model.MaxLabelDescriptionLen {
		return "", model.NewKeyedError(model.ErrValidation, "label_description_too_long",
			fmt.Sprintf("label description exceeds %d characters", model.MaxLabelDescriptionLen),
			map[string]string{"max": strconv.Itoa(model.MaxLabelDescriptionLen)})
	}
	return desc, nil
}

// LabelTarget is where a label is being created or renamed.
type LabelTarget struct {
	Scope        string
	NamespaceID  *uuid.UUID // the namespace the label lives in: its own, its project's or its repository's
	ProjectID    *uuid.UUID
	RepositoryID *uuid.UUID
}

// LabelClashes returns the peers (labels with the same name) whose names the
// target may not take, in the order given. The rule: a global label clashes
// with everything; a namespace label with anything in its namespace; a project
// label with its own project and the repositories assigned to it; a repository
// label with its own repository and the projects it is assigned to. Two
// different repositories never clash.
func LabelClashes(target LabelTarget, peers []model.LabelPeer) []model.LabelPeer {
	var out []model.LabelPeer
	for _, p := range peers {
		if labelClashes(target, p) {
			out = append(out, p)
		}
	}
	return out
}

func labelClashes(t LabelTarget, p model.LabelPeer) bool {
	if t.Scope == model.LabelScopeGlobal || p.Scope == model.LabelScopeGlobal {
		return true
	}
	switch t.Scope {
	case model.LabelScopeNamespace:
		switch p.Scope {
		case model.LabelScopeNamespace:
			return sameID(t.NamespaceID, p.NamespaceID)
		case model.LabelScopeProject, model.LabelScopeRepository:
			return sameID(t.NamespaceID, p.OwnerNamespaceID)
		}
	case model.LabelScopeProject:
		switch p.Scope {
		case model.LabelScopeNamespace:
			return sameID(t.NamespaceID, peerNamespace(p))
		case model.LabelScopeProject:
			return sameID(t.ProjectID, p.ProjectID)
		case model.LabelScopeRepository:
			return t.ProjectID != nil && containsID(p.LinkedIDs, *t.ProjectID)
		}
	case model.LabelScopeRepository:
		switch p.Scope {
		case model.LabelScopeNamespace:
			return sameID(t.NamespaceID, peerNamespace(p))
		case model.LabelScopeRepository:
			return sameID(t.RepositoryID, p.RepositoryID)
		case model.LabelScopeProject:
			return t.RepositoryID != nil && containsID(p.LinkedIDs, *t.RepositoryID)
		}
	}
	return false
}

// peerNamespace is the namespace a namespace-scope peer owns.
func peerNamespace(p model.LabelPeer) *uuid.UUID {
	if p.OwnerNamespaceID != nil {
		return p.OwnerNamespaceID
	}
	return p.NamespaceID
}

// sameID reports whether both IDs are set and equal; an unset ID matches nothing.
func sameID(a, b *uuid.UUID) bool {
	return a != nil && b != nil && *a == *b
}

func containsID(ids []uuid.UUID, id uuid.UUID) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

// labelOwner is the name of the place a label lives, shown in a clash error.
func labelOwner(l model.Label) string {
	switch l.Scope {
	case model.LabelScopeNamespace:
		return l.NamespaceSlug
	case model.LabelScopeProject:
		return l.ProjectKey
	case model.LabelScopeRepository:
		return l.RepositoryName
	}
	return ""
}

// labelNameTakenError builds the 409 for a name the duplicate rule refuses.
// One clash names its scope and owner; several name the count and the owners
// of the first three non-global ones.
func labelNameTakenError(name string, clashes []model.LabelPeer) error {
	if len(clashes) == 1 {
		c := clashes[0].Label
		params := map[string]string{"name": name}
		if c.Scope != model.LabelScopeGlobal {
			params["owner"] = labelOwner(c)
		}
		return model.NewKeyedError(model.ErrAlreadyExists, "label_name_taken_"+c.Scope,
			fmt.Sprintf("%q is already a label at %s scope", name, c.Scope), params)
	}
	var places []string
	for _, c := range clashes {
		if c.Scope == model.LabelScopeGlobal || len(places) == 3 {
			continue
		}
		places = append(places, labelOwner(c.Label))
	}
	joined := strings.Join(places, ", ")
	return model.NewKeyedError(model.ErrAlreadyExists, "label_name_taken_many",
		fmt.Sprintf("%q is already a label in %d places (%s)", name, len(clashes), joined),
		map[string]string{"name": name, "count": strconv.Itoa(len(clashes)), "places": joined})
}
