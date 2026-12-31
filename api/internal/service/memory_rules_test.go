package service

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/aidan-bailey/weaver/internal/model"
)

func TestValidateMemoryPath(t *testing.T) {
	for _, p := range []string{"a.md", "feedback_tests.md", "sub/dir/x.md", "a/b/c/d.md", "sub/MEMORY.md", "1.md", "_x.md", "a-b.c.md"} {
		if err := validateMemoryPath(p); err != nil {
			t.Errorf("validateMemoryPath(%q) = %v, want nil", p, err)
		}
	}
	for _, p := range []string{"MEMORY.md", "memory.md", "Memory.MD"} {
		if got := errKey(validateMemoryPath(p)); got != "memory_index_not_storable" {
			t.Errorf("validateMemoryPath(%q) key = %q, want memory_index_not_storable", p, got)
		}
	}
	for _, p := range []string{
		"", "/a.md", `a\b.md`, "./a.md", "../a.md", "a//b.md", "a.md/", ".hidden.md", "a.txt", "A.MD",
		"café.md", "a/b/c/d/e.md", strings.Repeat("a", 253) + ".md", ".md", "a b.md", "sub/.md",
	} {
		if got := errKey(validateMemoryPath(p)); got != "memory_path_invalid" {
			t.Errorf("validateMemoryPath(%q) key = %q, want memory_path_invalid", p, got)
		}
	}
}

func TestValidateMemoryPath_LongestAllowed(t *testing.T) {
	p := strings.Repeat("a", 252) + ".md" // 255 bytes
	if err := validateMemoryPath(p); err != nil {
		t.Errorf("255-byte path refused: %v", err)
	}
}

func TestValidateMemoryContent(t *testing.T) {
	if err := validateMemoryContent(""); err != nil {
		t.Errorf("empty content refused: %v", err)
	}
	if err := validateMemoryContent(strings.Repeat("a", 262144)); err != nil {
		t.Errorf("256 KiB refused: %v", err)
	}
	if got := errKey(validateMemoryContent(strings.Repeat("a", 262145))); got != "memory_content_too_large" {
		t.Errorf("256 KiB + 1 key = %q", got)
	}
	if got := errKey(validateMemoryContent("\xff")); got != "memory_content_invalid" {
		t.Errorf("invalid UTF-8 key = %q", got)
	}
}

func strp(s string) *string { return &s }

func TestNormalizeMemoryMeta(t *testing.T) {
	got, err := normalizeMemoryMeta(model.MemoryWriteMeta{LoomWorkspace: strp("  weaver "), LoomSession: strp("   ")})
	if err != nil {
		t.Fatal(err)
	}
	if got.LoomWorkspace == nil || *got.LoomWorkspace != "weaver" {
		t.Errorf("workspace = %v, want weaver", got.LoomWorkspace)
	}
	if got.LoomSession != nil || got.Agent != nil {
		t.Errorf("blank and absent fields should be nil: %v %v", got.LoomSession, got.Agent)
	}
	_, err = normalizeMemoryMeta(model.MemoryWriteMeta{Agent: strp(strings.Repeat("x", 201))})
	if errKey(err) != "memory_metadata_too_long" {
		t.Errorf("201-byte agent key = %q", errKey(err))
	}
	if _, err := normalizeMemoryMeta(model.MemoryWriteMeta{Agent: strp(strings.Repeat("x", 200))}); err != nil {
		t.Errorf("200-byte agent refused: %v", err)
	}
}

func TestMemoryContentHash(t *testing.T) {
	if got := memoryContentHash("test"); got != "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08" {
		t.Errorf("hash = %s", got)
	}
}

func memFile(path, content string) model.MemoryVersion {
	return model.MemoryVersion{Path: path, Content: &content}
}

func TestBuildMemoryIndex_Frontmatter(t *testing.T) {
	idx, trunc := buildMemoryIndex([]model.MemoryVersion{
		memFile("b.md", "---\nname: Bee\ndescription: \"the b one\"\n---\nbody"),
		memFile("a.md", "no frontmatter"),
		memFile("sub/c.md", "---\nname: 'See'\n---\n"),
	}, nil)
	want := "- [a](a.md)\n- [Bee](b.md) — the b one\n- [See](sub/c.md)\n"
	if idx != want || trunc {
		t.Errorf("index = %q, %v; want %q, false", idx, trunc, want)
	}
}

func TestBuildMemoryIndex_CRLFAndBOM(t *testing.T) {
	idx, _ := buildMemoryIndex([]model.MemoryVersion{memFile("c.md", "\uFEFF---\r\nname: Crlf\r\ndescription: d\r\n---\r\nbody\r\n")}, nil)
	if idx != "- [Crlf](c.md) — d\n" {
		t.Errorf("index = %q", idx)
	}
}

func TestBuildMemoryIndex_BlockScalarIgnored(t *testing.T) {
	idx, _ := buildMemoryIndex([]model.MemoryVersion{memFile("x.md", "---\nname: X\ndescription: >\n  folded\n---\n")}, nil)
	if idx != "- [X](x.md)\n" {
		t.Errorf("index = %q", idx)
	}
}

func TestBuildMemoryIndex_UnclosedFrontmatterFallsBack(t *testing.T) {
	idx, _ := buildMemoryIndex([]model.MemoryVersion{memFile("y.md", "---\nname: Y\nno closing line")}, nil)
	if idx != "- [y](y.md)\n" {
		t.Errorf("index = %q", idx)
	}
}

func TestBuildMemoryIndex_TruncatesLines(t *testing.T) {
	var files []model.MemoryVersion
	for i := 0; i < 201; i++ {
		files = append(files, memFile(fmt.Sprintf("f%03d.md", i), ""))
	}
	idx, trunc := buildMemoryIndex(files, nil)
	if n := strings.Count(idx, "\n"); n != 200 || !trunc {
		t.Errorf("lines = %d, truncated = %v; want 200, true", n, trunc)
	}
}

func TestBuildMemoryIndex_TruncatesBytes(t *testing.T) {
	desc := strings.Repeat("d", 300)
	var files []model.MemoryVersion
	for i := 0; i < 100; i++ {
		files = append(files, memFile(fmt.Sprintf("f%03d.md", i), "---\ndescription: "+desc+"\n---\n"))
	}
	idx, trunc := buildMemoryIndex(files, nil)
	if len(idx) > 25000 || !trunc || !strings.HasSuffix(idx, "\n") {
		t.Errorf("bytes = %d, truncated = %v, whole lines = %v", len(idx), trunc, strings.HasSuffix(idx, "\n"))
	}
}

func describedFile(path, name, desc string) model.MemoryVersion {
	return memFile(path, "---\nname: "+name+"\ndescription: "+desc+"\n---\n")
}

func TestMemoryIndexLine(t *testing.T) {
	const head = "- [n](n.md) — "
	room := MemoryIndexShortLineBytes - len(head) - len("…")
	longPath, tooLongPath := strings.Repeat("p", 237)+".md", strings.Repeat("p", 247)+".md"
	for _, c := range []struct {
		name  string
		file  model.MemoryVersion
		limit int
		want  string
	}{
		{"no limit", describedFile("n.md", "n", strings.Repeat("w", 400)), 0, head + strings.Repeat("w", 400)},
		{"already short enough", describedFile("n.md", "n", "short"), 250, head + "short"},
		{"cut at the last whole word", describedFile("n.md", "n", strings.Repeat("a", room-10)+" "+strings.Repeat("b", 50)), 250,
			head + strings.Repeat("a", room-10) + "…"},
		{"a word that ends at the limit stays", describedFile("n.md", "n", strings.Repeat("a", room)+" tail"), 250,
			head + strings.Repeat("a", room) + "…"},
		{"punctuation before the cut goes", describedFile("n.md", "n", strings.Repeat("a", room-10)+",; "+strings.Repeat("b", 50)), 250,
			head + strings.Repeat("a", room-10) + "…"},
		{"no word boundary: cut on a whole character", describedFile("n.md", "n", strings.Repeat("語", 200)), 250,
			head + strings.Repeat("語", room/len("語")) + "…"},
		{"an early space before text without spaces", describedFile("n.md", "n", "Weaver "+strings.Repeat("語", 200)), 250,
			head + "Weaver " + strings.Repeat("語", (room-len("Weaver "))/len("語")) + "…"},
		{"an early space before a long URL", describedFile("n.md", "n", "See https://"+strings.Repeat("x", 300)), 250,
			head + "See https://" + strings.Repeat("x", room-len("See https://")) + "…"},
		{"no room for a description", describedFile(longPath, "n", "some words here"), 250, "- [n](" + longPath + ")"},
		{"a name too long for the line", describedFile("n.md", strings.Repeat("n", 300), "d"), 250, "- [n.md](n.md)"},
		{"a path too long for the line", describedFile(tooLongPath, "n", "d"), 250, "- [n](" + tooLongPath + ")"},
	} {
		got := memoryIndexLine(c.file, c.limit)
		if got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
		if !utf8.ValidString(got) {
			t.Errorf("%s: not valid UTF-8: %q", c.name, got)
		}
	}
}

// The room left for a description varies with the path, so over three path
// lengths the limit falls on each byte of a three-byte character.
func TestMemoryIndexLine_NeverSplitsACharacter(t *testing.T) {
	for n := 1; n <= 3; n++ {
		path := strings.Repeat("p", n) + ".md"
		got := memoryIndexLine(describedFile(path, "n", strings.Repeat("語", 200)), MemoryIndexShortLineBytes)
		if !utf8.ValidString(got) || !strings.HasSuffix(got, "語…") || len(got) > MemoryIndexShortLineBytes || len(got) < MemoryIndexShortLineBytes-2 {
			t.Errorf("path %s: %d bytes, valid UTF-8 %v: %q", path, len(got), utf8.ValidString(got), got)
		}
	}
}

func TestMemoryIndexClosing(t *testing.T) {
	const advice = " Search the memory folder for a topic before concluding that nothing is recorded about it.)\n"
	files := []model.MemoryVersion{rankFile("o1.md", "gadget", 1), rankFile("f.md", "feedback", 1), rankFile("o2.md", "", 1)}
	if got, want := memoryIndexClosing(rankMemoryFiles(files, nil)), "(3 more memory files are not listed here: 1 feedback, 2 other."+advice; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got, want := memoryIndexClosing(rankMemoryFiles(files[1:2], nil)), "(1 more memory file is not listed here: 1 feedback."+advice; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestBuildMemoryIndex_FitsWhole(t *testing.T) {
	var short, long, exact []model.MemoryVersion
	for i := 0; i < MemoryIndexMaxLines; i++ {
		short = append(short, memFile(fmt.Sprintf("f%03d.md", i), ""))
	}
	for i := 0; i < 10; i++ {
		long = append(long, describedFile(fmt.Sprintf("f%03d.md", i), "n", strings.Repeat("word ", 80)+"end"))
	}
	// 100 lines of 250 bytes, newline included, are exactly the 25,000 allowed.
	fill := 250 - len("- [n](f000.md) — \n")
	for i := 0; i < 100; i++ {
		exact = append(exact, describedFile(fmt.Sprintf("f%03d.md", i), "n", strings.Repeat("d", fill)))
	}
	for _, c := range []struct {
		name  string
		files []model.MemoryVersion
		lines int
	}{{"200 short lines", short, 200}, {"long lines that fit together", long, 10}, {"exactly 25,000 bytes", exact, 100}} {
		idx, trunc := buildMemoryIndex(c.files, nil)
		if n := strings.Count(idx, "\n"); n != c.lines || trunc || strings.Contains(idx, "…") || strings.Contains(idx, "not listed") {
			t.Errorf("%s: %d lines, truncated %v, want %d whole lines and no closing line; ends %q", c.name, n, trunc, c.lines, idx[max(0, len(idx)-80):])
		}
	}

	over := append(append([]model.MemoryVersion{}, exact...), memFile("z.md", ""))
	idx, trunc := buildMemoryIndex(over, nil)
	listed := strings.Count(idx, "\n") - 1
	if len(idx) > MemoryIndexMaxBytes || !trunc || !strings.Contains(idx, fmt.Sprintf("(%d more memory files are not listed here", len(over)-listed)) {
		t.Errorf("one line over: %d bytes, %d of %d listed, truncated %v, ends %q", len(idx), listed, len(over), trunc, idx[len(idx)-200:])
	}
}

func TestBuildMemoryIndex_ShortensBeforeCutting(t *testing.T) {
	var files []model.MemoryVersion
	for i := 0; i < 80; i++ {
		files = append(files, describedFile(fmt.Sprintf("f%03d.md", i), "n", strings.Repeat("word ", 80)+"end"))
	}
	idx, trunc := buildMemoryIndex(files, nil)
	lines := strings.Split(strings.TrimSuffix(idx, "\n"), "\n")
	if len(lines) != 80 || trunc {
		t.Fatalf("%d lines, truncated %v; want all 80 listed", len(lines), trunc)
	}
	for _, l := range lines {
		if len(l) > MemoryIndexShortLineBytes || !strings.HasSuffix(l, " word…") {
			t.Fatalf("line of %d bytes: %q", len(l), l)
		}
	}
}

func TestBuildMemoryIndex_CutIsBalanced(t *testing.T) {
	var files []model.MemoryVersion
	total := map[string]int{"feedback": 100, "project": 300, "reference": 150}
	for typ, n := range total {
		for i := 0; i < n; i++ {
			files = append(files, memFile(fmt.Sprintf("%s_%03d.md", typ, i),
				"---\ndescription: "+strings.Repeat("word ", 60)+"end\nmetadata:\n  type: "+typ+"\n---\n"))
		}
	}
	idx, trunc := buildMemoryIndex(files, nil)
	if len(idx) > MemoryIndexMaxBytes || strings.Count(idx, "\n") > MemoryIndexMaxLines || !trunc {
		t.Fatalf("%d bytes, %d lines, truncated %v", len(idx), strings.Count(idx, "\n"), trunc)
	}
	listed := func(s, typ string) int { return strings.Count(s, "]("+typ+"_") }
	f, p, r := listed(idx, "feedback"), listed(idx, "project"), listed(idx, "reference")
	if p == 0 || r == 0 || f < 2*p-2 || f > 2*p+2 || f < 2*r-2 || f > 2*r+2 {
		t.Errorf("listed %d feedback, %d project, %d reference; want two feedback for each other one", f, p, r)
	}
	if len(idx) < MemoryIndexMaxBytes-2*MemoryIndexShortLineBytes {
		t.Errorf("only %d of %d bytes used", len(idx), MemoryIndexMaxBytes)
	}
	closing := fmt.Sprintf("(%d more memory files are not listed here: %d feedback, %d project, %d reference.",
		550-f-p-r, 100-f, 300-p, 150-r)
	if !strings.Contains(idx[strings.LastIndex(strings.TrimSuffix(idx, "\n"), "\n")+1:], closing) {
		t.Errorf("closing line = %q, want %q", idx[strings.LastIndex(strings.TrimSuffix(idx, "\n"), "\n")+1:], closing)
	}
	// The assistant shows a chat only the first 8 KB of a tagged repository's index.
	head := idx[:tagMemoryIndexMax]
	if f, p, r := listed(head, "feedback"), listed(head, "project"), listed(head, "reference"); f == 0 || p == 0 || r == 0 {
		t.Errorf("first 8 KB lists %d feedback, %d project, %d reference; want some of each", f, p, r)
	}
}
