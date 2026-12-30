package service

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

func TestMemoryType_Variants(t *testing.T) {
	for _, c := range []struct{ name, content, want string }{
		{"metadata type", "---\nname: n\nmetadata:\n  type: feedback\n---\nbody", "feedback"},
		{"top-level type, mixed case", "---\ntype: User\n---\n", "user"},
		{"quoted", "---\nmetadata:\n  type: 'project'\n---\n", "project"},
		{"double quoted", "---\nmetadata:\n  type: \"Reference\"\n---\n", "reference"},
		{"metadata wins over top-level", "---\ntype: user\nmetadata:\n  type: feedback\n---\n", "feedback"},
		{"top-level after metadata block", "---\nmetadata:\n  node_type: memory\ntype: project\n---\n", "project"},
		{"CRLF and BOM", "\uFEFF---\r\nmetadata:\r\n  type: feedback\r\n---\r\n", "feedback"},
		{"no frontmatter", "type: feedback\nbody", ""},
		{"unclosed block", "---\ntype: feedback\nno closing", ""},
		{"unknown type", "---\ntype: gadget\n---\n", "gadget"},
		{"type in the body", "---\nname: n\n---\ntype: feedback\n", ""},
		{"indented type outside metadata", "---\nother:\n  type: feedback\n---\n", ""},
		{"empty", "", ""},
	} {
		if got := memoryType(c.content); got != c.want {
			t.Errorf("%s: memoryType = %q, want %q", c.name, got, c.want)
		}
	}
}

// rankFile is a live memory file of a type, created at a day offset.
func rankFile(path, typ string, day int) model.MemoryVersion {
	f := memFile(path, "---\nname: "+strings.TrimSuffix(path, ".md")+"\nmetadata:\n  type: "+typ+"\n---\n")
	f.CreatedAt = time.Date(2026, 1, day, 0, 0, 0, 0, time.UTC)
	return f
}

// flagFact gives the file one valid fact and, when invalid, a second that a
// live version of another file invalidated: the file is flagged, not all invalid.
// With onlyInvalid the file holds just the invalid fact, so every fact is invalid.
func flagFact(x *factFixture, path string, invalid, onlyInvalid bool) {
	_, v := x.file(path, 1)
	if !onlyInvalid {
		x.fact("valid fact of "+path, uuid.New(), uuid.New(), nil, v)
	}
	if invalid {
		o, _ := x.file("other-"+path, 1)
		inv := x.version(o, 1, true)
		x.fact("invalid fact of "+path, uuid.New(), uuid.New(), &inv, v)
	}
}

func indexPaths(idx string) []string {
	var out []string
	for _, l := range strings.Split(strings.TrimSuffix(idx, "\n"), "\n") {
		if l == "" {
			continue
		}
		out = append(out, l[strings.Index(l, "(")+1:strings.Index(l, ")")])
	}
	return out
}

func samePaths(got, want []string) bool { return strings.Join(got, ",") == strings.Join(want, ",") }

func TestRankedIndex_TypeOrder(t *testing.T) {
	files := []model.MemoryVersion{
		rankFile("a-other.md", "gadget", 1), rankFile("b-ref.md", "reference", 1), rankFile("c-proj.md", "project", 1),
		rankFile("d-user.md", "user", 1), rankFile("e-fb.md", "feedback", 1),
		memFile("f-none.md", "no frontmatter"),
	}
	idx, trunc := buildMemoryIndex(files, computeFactView(newFactFixture().g))
	want := []string{"e-fb.md", "d-user.md", "c-proj.md", "b-ref.md", "a-other.md", "f-none.md"}
	if got := indexPaths(idx); !samePaths(got, want) || trunc {
		t.Errorf("order = %v (truncated %v), want %v", got, trunc, want)
	}
}

func TestRankedIndex_FlaggedSinkWithinType(t *testing.T) {
	x := newFactFixture()
	flagFact(x, "fb-flagged.md", true, false)
	flagFact(x, "fb-clean.md", false, false)
	flagFact(x, "user-clean.md", false, false)
	files := []model.MemoryVersion{
		rankFile("user-clean.md", "user", 9),
		rankFile("fb-flagged.md", "feedback", 9),
		rankFile("fb-clean.md", "feedback", 1),
	}
	idx, _ := buildMemoryIndex(files, computeFactView(x.g))
	// A flagged feedback file sinks below the unflagged feedback one, but stays above user.
	want := []string{"fb-clean.md", "fb-flagged.md", "user-clean.md"}
	if got := indexPaths(idx); !samePaths(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
}

func TestRankedIndex_RecencyThenPathTiebreak(t *testing.T) {
	files := []model.MemoryVersion{
		rankFile("old.md", "project", 1), rankFile("z-same.md", "project", 5),
		rankFile("a-same.md", "project", 5), rankFile("new.md", "project", 9),
	}
	idx, _ := buildMemoryIndex(files, computeFactView(newFactFixture().g))
	want := []string{"new.md", "a-same.md", "z-same.md", "old.md"}
	if got := indexPaths(idx); !samePaths(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
}

func TestRankedIndex_LeavesOutAllInvalid(t *testing.T) {
	x := newFactFixture()
	flagFact(x, "dead.md", true, true)
	flagFact(x, "fine.md", false, false)
	files := []model.MemoryVersion{
		rankFile("dead.md", "feedback", 1), rankFile("fine.md", "feedback", 1),
		rankFile("nofacts.md", "feedback", 1), // not in the graph at all
	}
	idx, _ := buildMemoryIndex(files, computeFactView(x.g))
	want := []string{"fine.md", "nofacts.md"}
	if got := indexPaths(idx); !samePaths(got, want) {
		t.Errorf("paths = %v, want %v (dead.md left out, a file with no facts kept)", got, want)
	}
}

func TestMemoryWrittenAt(t *testing.T) {
	received := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	wrote := time.Date(2026, 8, 5, 9, 30, 0, 123e6, time.UTC)
	const old = "2026-08-05T09:30:00.123Z"
	for _, c := range []struct {
		name     string
		version  int
		agent    string
		modified string
		want     time.Time
	}{
		{"an edited file: when the edit arrived", 2, "loom-watcher", old, received},
		{"never edited: the date it records", 1, "loom-watcher", old, wrote},
		{"an import: the date it records", 1, "loom-import", old, wrote},
		{"a recorded date after the version", 1, "claude", "2027-01-01T00:00:00Z", received},
		{"an import with a date after the version", 1, "loom-import", "2027-01-01T00:00:00Z", received},
		{"no recorded date", 1, "claude", "", received},
		{"a malformed date", 1, "claude", "last Tuesday", received},
		{"no recorded date and no agent", 1, "", "", received},
		{"an import with no recorded date", 1, "loom-import", "", time.Time{}},
		{"an import with a malformed date", 1, "loom-import", "last Tuesday", time.Time{}},
	} {
		f := memFile("a.md", "---\nmetadata:\n  modified: "+c.modified+"\n---\n")
		f.Version, f.CreatedAt = c.version, received
		if c.agent != "" {
			f.Agent = &c.agent
		}
		if got := memoryWrittenAt(f); !got.Equal(c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	top := memFile("a.md", "---\nmodified: "+old+"\n---\n")
	top.Version, top.CreatedAt = 1, received
	if got := memoryWrittenAt(top); !got.Equal(wrote) {
		t.Errorf("top-level modified: %v, want %v", got, wrote)
	}
}

func rankedPaths(files []model.MemoryVersion, view *memoryFactView) []string {
	var out []string
	for _, r := range rankMemoryFiles(files, view) {
		out = append(out, r.file.Path)
	}
	return out
}

func TestRankMemoryFiles_DealsInTurns(t *testing.T) {
	var files []model.MemoryVersion
	for _, c := range []struct {
		typ string
		n   int
	}{{"", 1}, {"reference", 1}, {"project", 3}, {"user", 2}, {"feedback", 5}} {
		for i := 1; i <= c.n; i++ {
			letter := "o"
			if c.typ != "" {
				letter = c.typ[:1]
			}
			files = append(files, rankFile(fmt.Sprintf("%s%d.md", letter, i), c.typ, 1))
		}
	}
	want := []string{
		"f1.md", "f2.md", "u1.md", "p1.md", "r1.md", "o1.md",
		"f3.md", "f4.md", "u2.md", "p2.md",
		"f5.md", "p3.md",
	}
	if got := rankedPaths(files, nil); !samePaths(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
}

func TestRankMemoryFiles_WithinType(t *testing.T) {
	x := newFactFixture()
	flagFact(x, "flagged.md", true, false)
	imported := func(path string) model.MemoryVersion {
		f, agent := rankFile(path, "project", 20), "loom-import"
		f.Version, f.Agent = 1, &agent
		return f
	}
	files := []model.MemoryVersion{
		rankFile("flagged.md", "project", 28), imported("b-undated.md"), imported("a-undated.md"),
		rankFile("older.md", "project", 2), rankFile("newest.md", "project", 9),
	}
	want := []string{"newest.md", "older.md", "a-undated.md", "b-undated.md", "flagged.md"}
	if got := rankedPaths(files, computeFactView(x.g)); !samePaths(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
}

func TestMemoryService_ListRankedOnlyWhenCaughtUp(t *testing.T) {
	ctx := context.Background()
	x := newFactFixture()
	flagFact(x, "dead.md", true, true)
	x.file("a.md", 1)
	x.file("b.md", 1)
	files := []model.MemoryVersion{
		rankFile("a.md", "project", 1), rankFile("b.md", "feedback", 1), rankFile("dead.md", "feedback", 1),
	}

	for _, c := range []struct {
		name       string
		caughtUp   bool
		wantSource string
		wantOrder  []string
	}{
		{"caught up", true, "ranked", []string{"b.md", "a.md"}},
		{"still catching up", false, "frontmatter", []string{"b.md", "dead.md", "a.md"}},
	} {
		e := newFactsEnv(&memFacts{graph: x.g, status: &model.MemoryGraphRepoStatus{CaughtUp: c.caughtUp}}, &memGraphStatus{up: true})
		e.store.current = files
		set, err := e.svc.List(ctx, e.info, e.repoID, false)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if set.IndexSource != c.wantSource || !samePaths(indexPaths(set.Index), c.wantOrder) {
			t.Errorf("%s: source %q, order %v; want %q, %v", c.name, set.IndexSource, indexPaths(set.Index), c.wantSource, c.wantOrder)
		}
	}

	// Graphiti off: the same order, with no facts to leave a file out.
	e := newFactsEnv(nil, nil)
	e.store.current = files
	set, err := e.svc.List(ctx, e.info, e.repoID, false)
	if err != nil || set.IndexSource != "frontmatter" || !samePaths(indexPaths(set.Index), []string{"b.md", "dead.md", "a.md"}) {
		t.Errorf("disabled: %+v, %v", set, err)
	}
}
