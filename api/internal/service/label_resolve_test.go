package service

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

type resolveWorld struct {
	reach []model.Label
	bug   model.Label // project
	pApi  model.Label // project, literally named "weaver/api"
	blkd  model.Label // namespace
	sec   model.Label // global
	wApi  model.Label // repository weaver
	wTest model.Label // repository weaver
	lTest model.Label // repository loom
	w2Ci  model.Label // second repository named weaver
	w2Api model.Label // second repository named weaver
}

func newResolveWorld() *resolveWorld {
	mk := func(scope, repo, name string) model.Label {
		l := model.Label{ID: uuid.New(), Scope: scope, Name: name}
		if scope == model.LabelScopeRepository {
			l.RepositoryName = repo
			id := uuid.New()
			l.RepositoryID = &id
		}
		return l
	}
	w := &resolveWorld{
		bug:   mk(model.LabelScopeProject, "", "bug"),
		pApi:  mk(model.LabelScopeProject, "", "weaver/api"),
		blkd:  mk(model.LabelScopeNamespace, "", "Blocked"),
		sec:   mk(model.LabelScopeGlobal, "", "security"),
		wApi:  mk(model.LabelScopeRepository, "weaver", "api"),
		wTest: mk(model.LabelScopeRepository, "weaver", "tests"),
		lTest: mk(model.LabelScopeRepository, "loom", "tests"),
		w2Ci:  mk(model.LabelScopeRepository, "weaver", "ci"),
		w2Api: mk(model.LabelScopeRepository, "weaver", "api"),
	}
	w.reach = []model.Label{w.bug, w.pApi, w.blkd, w.sec, w.wApi, w.wTest, w.lTest, w.w2Ci}
	return w
}

func (w *resolveWorld) ids(ls []model.Label) []uuid.UUID {
	out := make([]uuid.UUID, len(ls))
	for i, l := range ls {
		out[i] = l.ID
	}
	return out
}

func TestResolveLabelEntries(t *testing.T) {
	w := newResolveWorld()
	tests := []struct {
		name    string
		entries []string
		want    []model.Label
	}{
		{"an id", []string{w.bug.ID.String()}, []model.Label{w.bug}},
		{"a name in another case", []string{"BUG"}, []model.Label{w.bug}},
		{"a qualified name matches a project label literally named so first", []string{"weaver/api"}, []model.Label{w.pApi}},
		{"a qualified repository name", []string{"loom/tests"}, []model.Label{w.lTest}},
		{"a bare repository name with one match", []string{"ci"}, []model.Label{w.w2Ci}},
		{"a name, its other case and its id are one label", []string{"bug", "Bug", w.bug.ID.String()}, []model.Label{w.bug}},
		{"blank entries are ignored", []string{"", "  ", "\t"}, nil},
		{"no entries", nil, nil},
		{"entries are trimmed", []string{"  security "}, []model.Label{w.sec}},
		{"first-seen order", []string{"security", "bug", "Blocked"}, []model.Label{w.sec, w.bug, w.blkd}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolveLabelEntries(tc.entries, w.reach)
			if err != nil {
				t.Fatalf("resolveLabelEntries: %v", err)
			}
			if !reflect.DeepEqual(w.ids(got), w.ids(tc.want)) {
				t.Errorf("got %v, want %v", w.ids(got), w.ids(tc.want))
			}
		})
	}

	t.Run("a unicode name in another case", func(t *testing.T) {
		l := model.Label{ID: uuid.New(), Scope: model.LabelScopeGlobal, Name: "ÜNÏCODE"}
		got, err := resolveLabelEntries([]string{"Ünïcode"}, []model.Label{l})
		if err != nil || len(got) != 1 || got[0].ID != l.ID {
			t.Errorf("got %v, %v", got, err)
		}
	})
}

func keyedParams(t *testing.T, err error, wantKey string) map[string]string {
	t.Helper()
	if err == nil {
		t.Fatalf("no error, want %s", wantKey)
	}
	key, params := model.ErrorKey(err)
	if key != wantKey {
		t.Fatalf("error key %q (%v), want %q", key, err, wantKey)
	}
	if !errors.Is(err, model.ErrValidation) {
		t.Errorf("error %v is not ErrValidation", err)
	}
	return params
}

// Only the canonical 36-character form is an id: a label may be named with
// 32 hex digits, or with braces or urn:uuid: around an id, and that is a name.
func TestResolveLabelEntries_OnlyCanonicalIDs(t *testing.T) {
	w := newResolveWorld()
	hex := strings.ReplaceAll(w.bug.ID.String(), "-", "")
	named := model.Label{ID: uuid.New(), Scope: model.LabelScopeProject, Name: hex}
	reach := append([]model.Label{named}, w.reach...)
	got, err := resolveLabelEntries([]string{hex}, reach)
	if err != nil || len(got) != 1 || got[0].ID != named.ID {
		t.Errorf("32 hex digits: got %v, %v; want the label named so", w.ids(got), err)
	}
	for _, entry := range []string{"{" + w.bug.ID.String() + "}", "urn:uuid:" + w.bug.ID.String()} {
		if _, err := resolveLabelEntries([]string{entry}, w.reach); err == nil {
			t.Errorf("%q resolved; want label_not_found (it is a name)", entry)
		} else {
			keyedParams(t, err, "label_not_found")
		}
	}
	upper := strings.ToUpper(w.bug.ID.String())
	if got, err := resolveLabelEntries([]string{upper}, w.reach); err != nil || len(got) != 1 || got[0].ID != w.bug.ID {
		t.Errorf("an upper-case canonical id: got %v, %v", w.ids(got), err)
	}
}

func TestResolveLabelEntries_Ambiguous(t *testing.T) {
	w := newResolveWorld()
	_, err := resolveLabelEntries([]string{"tests"}, w.reach)
	params := keyedParams(t, err, "label_ambiguous")
	if params["name"] != "tests" {
		t.Errorf("name = %q", params["name"])
	}
	for _, l := range []model.Label{w.wTest, w.lTest} {
		if want := l.QualifiedName() + " (" + l.ID.String() + ")"; !strings.Contains(params["candidates"], want) {
			t.Errorf("candidates %q lack %q", params["candidates"], want)
		}
	}
	if !strings.Contains(params["candidates"], "), ") {
		t.Errorf("candidates %q are not joined with \", \"", params["candidates"])
	}
}

func TestResolveLabelEntries_QualifiedNameWithTwoRepositoriesOfOneName(t *testing.T) {
	w := newResolveWorld()
	// weaver/ci: one match.
	got, err := resolveLabelEntries([]string{"weaver/ci"}, w.reach)
	if err != nil || len(got) != 1 || got[0].ID != w.w2Ci.ID {
		t.Fatalf("one match: %v, %v", got, err)
	}
	// Both repositories named weaver now carry ci: ambiguous.
	other := w.w2Ci
	other.ID = uuid.New()
	_, err = resolveLabelEntries([]string{"weaver/ci"}, append(append([]model.Label(nil), w.reach...), other))
	params := keyedParams(t, err, "label_ambiguous")
	if !strings.Contains(params["candidates"], w.w2Ci.ID.String()) || !strings.Contains(params["candidates"], other.ID.String()) {
		t.Errorf("candidates %q", params["candidates"])
	}
}

func TestResolveLabelEntries_NotFound(t *testing.T) {
	w := newResolveWorld()
	_, err := resolveLabelEntries([]string{"nope", "zzz", "bug"}, w.reach)
	params := keyedParams(t, err, "label_not_found")
	if params["names"] != "nope, zzz" {
		t.Errorf("names = %q, want %q", params["names"], "nope, zzz")
	}
}

func TestResolveLabelEntries_NotApplicable(t *testing.T) {
	w := newResolveWorld()
	id := uuid.New().String()
	_, err := resolveLabelEntries([]string{id}, w.reach)
	params := keyedParams(t, err, "label_not_applicable")
	if params["label"] != id {
		t.Errorf("label = %q, want %q", params["label"], id)
	}
	// A label that exists but does not reach the item is no different.
	_, err = resolveLabelEntries([]string{w.w2Api.ID.String()}, w.reach)
	keyedParams(t, err, "label_not_applicable")
}

func TestResolveLabelEntries_NoReach(t *testing.T) {
	if got, err := resolveLabelEntries([]string{" "}, nil); err != nil || len(got) != 0 {
		t.Errorf("blank entry with no reach: %v, %v", got, err)
	}
	_, err := resolveLabelEntries([]string{"bug"}, nil)
	keyedParams(t, err, "label_not_found")
}
