package service

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

func assertKeyedValidation(t *testing.T, err error, key string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error %q, got nil", key)
	}
	if got, _ := model.ErrorKey(err); got != key {
		t.Errorf("key = %q, want %q", got, key)
	}
	if !errors.Is(err, model.ErrValidation) {
		t.Errorf("error does not wrap ErrValidation: %v", err)
	}
}

func TestNormalizeLabelName(t *testing.T) {
	cases := []struct{ in, want, key string }{
		{"  bug  ", "bug", ""},
		{"Needs Design", "Needs Design", ""},
		{"weaver/api", "weaver/api", ""},
		{strings.Repeat("🙂", 100), strings.Repeat("🙂", 100), ""},
		{strings.Repeat("🙂", 101), "", "label_name_too_long"},
		{"   ", "", "label_name_required"},
		{"", "", "label_name_required"},
		{"a,b", "", "label_name_has_comma"},
	}
	for _, tc := range cases {
		got, err := normalizeLabelName(tc.in)
		if tc.key == "" {
			if err != nil || got != tc.want {
				t.Errorf("normalizeLabelName(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
			}
			continue
		}
		assertKeyedValidation(t, err, tc.key)
	}
}

func TestNormalizeLabelName_TooLongParams(t *testing.T) {
	_, err := normalizeLabelName(strings.Repeat("x", 101))
	if _, params := model.ErrorKey(err); params["max"] != "100" {
		t.Errorf("params = %v, want max=100", params)
	}
}

func TestNormalizeLabelColor(t *testing.T) {
	got, err := normalizeLabelColor("#DC2626")
	if err != nil || got != "#dc2626" {
		t.Errorf("got %q, %v; want #dc2626", got, err)
	}
	for _, in := range []string{"dc2626", "#fff", "#gggggg", "", "#dc26261", " #dc2626"} {
		_, err := normalizeLabelColor(in)
		assertKeyedValidation(t, err, "label_color_invalid")
	}
}

func TestNormalizeLabelDescription(t *testing.T) {
	got, err := normalizeLabelDescription("  hello  ")
	if err != nil || got != "hello" {
		t.Errorf("got %q, %v; want hello", got, err)
	}
	if got, err := normalizeLabelDescription(""); err != nil || got != "" {
		t.Errorf("empty description: got %q, %v", got, err)
	}
	if _, err := normalizeLabelDescription(strings.Repeat("🙂", 500)); err != nil {
		t.Errorf("500 runes rejected: %v", err)
	}
	_, err = normalizeLabelDescription(strings.Repeat("🙂", 501))
	assertKeyedValidation(t, err, "label_description_too_long")
	if _, params := model.ErrorKey(err); params["max"] != "500" {
		t.Errorf("params = %v, want max=500", params)
	}
}

// Fixture: namespaces N1, N2; projects P1 and P2 (in N1), P3 (in N2);
// repositories R1 (in N1, assigned to P1) and R2 (in N1, assigned to nothing).
type labelFixture struct {
	n1, n2, p1, p2, p3, r1, r2 uuid.UUID
	peers                      map[string]model.LabelPeer
}

func newLabelFixture() labelFixture {
	f := labelFixture{
		n1: uuid.New(), n2: uuid.New(), p1: uuid.New(), p2: uuid.New(), p3: uuid.New(),
		r1: uuid.New(), r2: uuid.New(),
	}
	peer := func(scope string, mod func(l *model.Label)) model.LabelPeer {
		l := model.Label{ID: uuid.New(), Scope: scope, Name: "x"}
		mod(&l)
		return model.LabelPeer{Label: l}
	}
	g := peer(model.LabelScopeGlobal, func(l *model.Label) {})
	n1 := peer(model.LabelScopeNamespace, func(l *model.Label) { l.NamespaceID = &f.n1; l.OwnerNamespaceID = &f.n1; l.NamespaceSlug = "one" })
	n2 := peer(model.LabelScopeNamespace, func(l *model.Label) { l.NamespaceID = &f.n2; l.OwnerNamespaceID = &f.n2; l.NamespaceSlug = "two" })
	proj := func(id, ns uuid.UUID, key string, repos ...uuid.UUID) model.LabelPeer {
		p := peer(model.LabelScopeProject, func(l *model.Label) { l.ProjectID = &id; l.OwnerNamespaceID = &ns; l.ProjectKey = key })
		p.LinkedIDs = repos
		return p
	}
	repo := func(id uuid.UUID, name string, projects ...uuid.UUID) model.LabelPeer {
		p := peer(model.LabelScopeRepository, func(l *model.Label) { l.RepositoryID = &id; l.OwnerNamespaceID = &f.n1; l.RepositoryName = name })
		p.LinkedIDs = projects
		return p
	}
	f.peers = map[string]model.LabelPeer{
		"g": g, "n1": n1, "n2": n2,
		"p1": proj(f.p1, f.n1, "P1", f.r1), "p2": proj(f.p2, f.n1, "P2"), "p3": proj(f.p3, f.n2, "P3"),
		"r1": repo(f.r1, "R1", f.p1), "r2": repo(f.r2, "R2"),
	}
	return f
}

func TestLabelClashes(t *testing.T) {
	f := newLabelFixture()
	order := []string{"g", "n1", "n2", "p1", "p2", "p3", "r1", "r2"}
	var all []model.LabelPeer
	byID := map[uuid.UUID]string{}
	for _, k := range order {
		all = append(all, f.peers[k])
		byID[f.peers[k].ID] = k
	}

	cases := []struct {
		name   string
		target LabelTarget
		want   []string
	}{
		{"global", LabelTarget{Scope: model.LabelScopeGlobal}, order},
		{"namespace N1", LabelTarget{Scope: model.LabelScopeNamespace, NamespaceID: &f.n1}, []string{"g", "n1", "p1", "p2", "r1", "r2"}},
		{"project P1", LabelTarget{Scope: model.LabelScopeProject, NamespaceID: &f.n1, ProjectID: &f.p1}, []string{"g", "n1", "p1", "r1"}},
		{"project P2", LabelTarget{Scope: model.LabelScopeProject, NamespaceID: &f.n1, ProjectID: &f.p2}, []string{"g", "n1", "p2"}},
		{"repository R1", LabelTarget{Scope: model.LabelScopeRepository, NamespaceID: &f.n1, RepositoryID: &f.r1}, []string{"g", "n1", "p1", "r1"}},
		{"repository R2", LabelTarget{Scope: model.LabelScopeRepository, NamespaceID: &f.n1, RepositoryID: &f.r2}, []string{"g", "n1", "r2"}},
		{"project with nil namespace", LabelTarget{Scope: model.LabelScopeProject, ProjectID: &f.p1}, []string{"g", "p1", "r1"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			for _, c := range LabelClashes(tc.target, all) {
				got = append(got, byID[c.ID])
			}
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Errorf("clashes = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestLabelClashes_NamespacePeerWithoutOwnerNamespaceID(t *testing.T) {
	n := uuid.New()
	peer := model.LabelPeer{Label: model.Label{Scope: model.LabelScopeNamespace, NamespaceID: &n}}
	target := LabelTarget{Scope: model.LabelScopeProject, NamespaceID: &n}
	if got := LabelClashes(target, []model.LabelPeer{peer}); len(got) != 1 {
		t.Errorf("namespace peer with only NamespaceID set not matched: %v", got)
	}
}

func TestLabelClashes_NoPeers(t *testing.T) {
	if got := LabelClashes(LabelTarget{Scope: model.LabelScopeGlobal}, nil); len(got) != 0 {
		t.Errorf("got %v, want none", got)
	}
}

func TestLabelNameTakenError(t *testing.T) {
	f := newLabelFixture()
	one := []struct {
		peer, key, owner string
	}{
		{"g", "label_name_taken_global", ""},
		{"n1", "label_name_taken_namespace", "one"},
		{"p1", "label_name_taken_project", "P1"},
		{"r1", "label_name_taken_repository", "R1"},
	}
	for _, tc := range one {
		err := labelNameTakenError("x", []model.LabelPeer{f.peers[tc.peer]})
		if !errors.Is(err, model.ErrAlreadyExists) {
			t.Errorf("%s: does not wrap ErrAlreadyExists: %v", tc.peer, err)
		}
		key, params := model.ErrorKey(err)
		if key != tc.key {
			t.Errorf("%s: key = %q, want %q", tc.peer, key, tc.key)
		}
		if params["name"] != "x" {
			t.Errorf("%s: name = %q", tc.peer, params["name"])
		}
		owner, has := params["owner"]
		if owner != tc.owner || has != (tc.owner != "") {
			t.Errorf("%s: owner = %q (present %v), want %q", tc.peer, owner, has, tc.owner)
		}
	}

	many := []model.LabelPeer{f.peers["g"], f.peers["n1"], f.peers["p1"], f.peers["p2"], f.peers["r1"], f.peers["r2"]}
	err := labelNameTakenError("x", many)
	if !errors.Is(err, model.ErrAlreadyExists) {
		t.Errorf("many: does not wrap ErrAlreadyExists: %v", err)
	}
	key, params := model.ErrorKey(err)
	if key != "label_name_taken_many" {
		t.Errorf("key = %q", key)
	}
	if params["count"] != "6" || params["name"] != "x" {
		t.Errorf("params = %v", params)
	}
	if params["places"] != "one, P1, P2" {
		t.Errorf("places = %q, want one, P1, P2", params["places"])
	}

	two := labelNameTakenError("x", []model.LabelPeer{f.peers["g"], f.peers["r2"]})
	if key, params := model.ErrorKey(two); key != "label_name_taken_many" || params["count"] != "2" || params["places"] != "R2" {
		t.Errorf("two clashes: %q %v", key, params)
	}
}
