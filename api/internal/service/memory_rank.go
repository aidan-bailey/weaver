package service

import (
	"sort"
	"strings"

	"github.com/aidan-bailey/weaver/internal/model"
)

// memoryType reads a memory file's type from its frontmatter: metadata.type,
// else a top-level type, trimmed, unquoted and lowercased. A file with no
// closed frontmatter block, or no type in it, has "". The value is not
// restricted to the known types; memoryTypeRank treats an unknown one as last.
func memoryType(content string) string {
	block, ok := frontmatterBlock(content)
	if !ok {
		return ""
	}
	var top, nested string
	inMetadata := false
	for _, l := range block {
		if strings.TrimSpace(l) == "" {
			continue
		}
		if l[0] != ' ' && l[0] != '\t' {
			key, val, _ := strings.Cut(l, ":")
			inMetadata = key == "metadata" && strings.TrimSpace(val) == ""
			if key == "type" {
				top = memoryScalar(val)
			}
			continue
		}
		if !inMetadata {
			continue
		}
		if key, val, _ := strings.Cut(strings.TrimSpace(l), ":"); key == "type" {
			nested = memoryScalar(val)
		}
	}
	if nested != "" {
		return strings.ToLower(nested)
	}
	return strings.ToLower(top)
}

// memoryTypeRank orders the types a memory file may carry; others come last.
func memoryTypeRank(t string) int {
	switch t {
	case "feedback":
		return 0
	case "user":
		return 1
	case "project":
		return 2
	case "reference":
		return 3
	}
	return 4
}

// buildRankedMemoryIndex generates MEMORY.md ranked by memory type, then by
// whether the file has invalid facts (flagged files after unflagged ones),
// then newest first, then by path. Files whose every current fact is invalid
// are left out. Lines and caps are those of buildMemoryIndex.
func buildRankedMemoryIndex(files []model.MemoryVersion, view *memoryFactView) (index string, truncated bool) {
	type ranked struct {
		file    model.MemoryVersion
		typ     int
		flagged bool
	}
	kept := make([]ranked, 0, len(files))
	for _, f := range files {
		if view.allInvalid(f.Path) {
			continue
		}
		content := ""
		if f.Content != nil {
			content = *f.Content
		}
		kept = append(kept, ranked{file: f, typ: memoryTypeRank(memoryType(content)), flagged: view.invalidCount(f.Path) > 0})
	}
	sort.Slice(kept, func(i, j int) bool {
		a, b := kept[i], kept[j]
		if a.typ != b.typ {
			return a.typ < b.typ
		}
		if a.flagged != b.flagged {
			return !a.flagged
		}
		if !a.file.CreatedAt.Equal(b.file.CreatedAt) {
			return a.file.CreatedAt.After(b.file.CreatedAt)
		}
		return a.file.Path < b.file.Path
	})
	ordered := make([]model.MemoryVersion, len(kept))
	for i, r := range kept {
		ordered[i] = r.file
	}
	return writeMemoryIndex(ordered)
}
