package service

import (
	"fmt"
	"strings"
	"testing"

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
	})
	want := "- [a](a.md)\n- [Bee](b.md) — the b one\n- [See](sub/c.md)\n"
	if idx != want || trunc {
		t.Errorf("index = %q, %v; want %q, false", idx, trunc, want)
	}
}

func TestBuildMemoryIndex_CRLFAndBOM(t *testing.T) {
	idx, _ := buildMemoryIndex([]model.MemoryVersion{memFile("c.md", "\uFEFF---\r\nname: Crlf\r\ndescription: d\r\n---\r\nbody\r\n")})
	if idx != "- [Crlf](c.md) — d\n" {
		t.Errorf("index = %q", idx)
	}
}

func TestBuildMemoryIndex_BlockScalarIgnored(t *testing.T) {
	idx, _ := buildMemoryIndex([]model.MemoryVersion{memFile("x.md", "---\nname: X\ndescription: >\n  folded\n---\n")})
	if idx != "- [X](x.md)\n" {
		t.Errorf("index = %q", idx)
	}
}

func TestBuildMemoryIndex_UnclosedFrontmatterFallsBack(t *testing.T) {
	idx, _ := buildMemoryIndex([]model.MemoryVersion{memFile("y.md", "---\nname: Y\nno closing line")})
	if idx != "- [y](y.md)\n" {
		t.Errorf("index = %q", idx)
	}
}

func TestBuildMemoryIndex_TruncatesLines(t *testing.T) {
	var files []model.MemoryVersion
	for i := 0; i < 201; i++ {
		files = append(files, memFile(fmt.Sprintf("f%03d.md", i), ""))
	}
	idx, trunc := buildMemoryIndex(files)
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
	idx, trunc := buildMemoryIndex(files)
	if len(idx) > 25000 || !trunc || !strings.HasSuffix(idx, "\n") {
		t.Errorf("bytes = %d, truncated = %v, whole lines = %v", len(idx), trunc, strings.HasSuffix(idx, "\n"))
	}
}
