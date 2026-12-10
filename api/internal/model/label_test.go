package model

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestLabelQualifiedName(t *testing.T) {
	repoID := uuid.New()
	repo := Label{Scope: LabelScopeRepository, RepositoryID: &repoID, RepositoryName: "weaver", Name: "api"}
	if got := repo.QualifiedName(); got != "weaver/api" {
		t.Errorf("repository label: got %q, want weaver/api", got)
	}
	if got := repo.ItemLabel().QualifiedName(); got != "weaver/api" {
		t.Errorf("repository item label: got %q, want weaver/api", got)
	}
	project := Label{Scope: LabelScopeProject, Name: "bug"}
	if got := project.QualifiedName(); got != "bug" {
		t.Errorf("project label: got %q, want bug", got)
	}
}

func TestParseLabelID(t *testing.T) {
	id := uuid.New()
	for entry, want := range map[string]bool{
		id.String():                              true,
		"  " + id.String():                       false, // callers trim first
		strings.ToUpper(id.String()):             true,
		strings.ReplaceAll(id.String(), "-", ""): false,
		"{" + id.String() + "}":                  false,
		"urn:uuid:" + id.String():                false,
		"bug":                                    false,
	} {
		got, ok := ParseLabelID(entry)
		if ok != want || (ok && got != id) {
			t.Errorf("ParseLabelID(%q) = %v, %v; want ok %v", entry, got, ok, want)
		}
	}
}

func TestLabelItemLabel(t *testing.T) {
	repoID := uuid.New()
	l := Label{
		ID: uuid.New(), Scope: LabelScopeRepository, RepositoryID: &repoID, RepositoryName: "weaver",
		Name: "api", Color: "#dc2626", Description: "d",
	}
	il := l.ItemLabel()
	if il.ID != l.ID || il.Name != "api" || il.Color != "#dc2626" || il.Description != "d" || il.Scope != LabelScopeRepository {
		t.Errorf("unexpected item label: %+v", il)
	}
	if il.RepositoryID == nil || *il.RepositoryID != repoID || il.RepositoryName != "weaver" {
		t.Errorf("repository fields not carried: %+v", il)
	}

	g := Label{Scope: LabelScopeGlobal, Name: "bug", RepositoryName: "ignored"}.ItemLabel()
	if g.RepositoryID != nil || g.RepositoryName != "" {
		t.Errorf("non-repository label carries repository fields: %+v", g)
	}
}

func TestLabelPresetColors_MatchMigration(t *testing.T) {
	sql, err := os.ReadFile("../database/migrations/000086_labels.up.sql")
	if err != nil {
		t.Fatalf("reading migration: %v", err)
	}
	arr := regexp.MustCompile(`ARRAY\[([^\]]*)\]`).FindSubmatch(sql)
	if arr == nil {
		t.Fatal("no ARRAY[...] in migration")
	}
	got := regexp.MustCompile(`#[0-9a-fA-F]{6}`).FindAllString(string(arr[1]), -1)
	if len(got) != len(LabelPresetColors) {
		t.Fatalf("migration has %d colours, LabelPresetColors %d", len(got), len(LabelPresetColors))
	}
	for i := range got {
		if got[i] != LabelPresetColors[i] {
			t.Errorf("colour %d: migration %s, LabelPresetColors %s", i, got[i], LabelPresetColors[i])
		}
	}
}
