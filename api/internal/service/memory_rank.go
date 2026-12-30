package service

import (
	"sort"
	"strings"
	"time"

	"github.com/aidan-bailey/weaver/internal/model"
)

// memoryImportAgent is the agent Loom names on the files of its one-time
// import of a repository's existing memories.
const memoryImportAgent = "loom-import"

// memoryMetaField reads a scalar of a memory file's frontmatter: metadata.<key>,
// else a top-level <key>, trimmed and unquoted. A file with no closed
// frontmatter block, or no such key in it, has "".
func memoryMetaField(content, field string) string {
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
			if key == field {
				top = memoryScalar(val)
			}
			continue
		}
		if !inMetadata {
			continue
		}
		if key, val, _ := strings.Cut(strings.TrimSpace(l), ":"); key == field {
			nested = memoryScalar(val)
		}
	}
	if nested != "" {
		return nested
	}
	return top
}

// memoryType reads a memory file's type from its frontmatter, lowercased. The
// value is not restricted to the known types; memoryTypeRank treats an unknown
// one as last.
func memoryType(content string) string {
	return strings.ToLower(memoryMetaField(content, "type"))
}

// memoryWrittenAt is when a file's current content was written, or the zero
// time when that isn't known. A version's own time is when Weaver received it,
// which is right for an edit and for a new file, but not for a file that
// existed before Weaver held it: that one's frontmatter records when it was
// written, and an import without that record is undated. The recorded time is
// not used for an edited file, since an edit made outside Claude's Write tool
// leaves it as it was.
func memoryWrittenAt(f model.MemoryVersion) time.Time {
	if f.Version > 1 {
		return f.CreatedAt
	}
	recorded, err := time.Parse(time.RFC3339, memoryMetaField(memoryContent(f), "modified"))
	switch {
	case err == nil && recorded.Before(f.CreatedAt):
		return recorded
	case err != nil && f.Agent != nil && *f.Agent == memoryImportAgent:
		return time.Time{}
	}
	return f.CreatedAt
}

func memoryContent(f model.MemoryVersion) string {
	if f.Content == nil {
		return ""
	}
	return *f.Content
}

// memoryTypeNames are the types a memory file may carry, in index order.
// Any other type, or none, ranks last, as "other".
var memoryTypeNames = [...]string{"feedback", "user", "project", "reference", "other"}

func memoryTypeRank(t string) int {
	for i, name := range memoryTypeNames {
		if t == name {
			return i
		}
	}
	return len(memoryTypeNames) - 1
}

// memoryTurn is how many files of a type each round of the index takes.
// Feedback holds the user's working rules, so it takes two.
func memoryTurn(typ int) int {
	if typ == 0 {
		return 2
	}
	return 1
}

// rankedMemory is a file of the index, with what orders it.
type rankedMemory struct {
	file    model.MemoryVersion
	typ     int // index in memoryTypeNames
	flagged bool
	written time.Time
}

// rankMemoryFiles orders the files of MEMORY.md. They are dealt in rounds, two
// feedback files and then one of each other type, so that any first part of the
// index holds every type. Within a type, files with invalid facts come after
// the others, then the most recently written first, undated ones last, then by
// path. A file whose every current fact is invalid is left out. A nil view
// means there are no facts.
func rankMemoryFiles(files []model.MemoryVersion, view *memoryFactView) []rankedMemory {
	if view == nil {
		view = &memoryFactView{}
	}
	var byType [len(memoryTypeNames)][]rankedMemory
	kept := 0
	for _, f := range files {
		if view.allInvalid(f.Path) {
			continue
		}
		typ := memoryTypeRank(memoryType(memoryContent(f)))
		byType[typ] = append(byType[typ], rankedMemory{
			file: f, typ: typ, flagged: view.invalidCount(f.Path) > 0, written: memoryWrittenAt(f),
		})
		kept++
	}
	for _, group := range byType {
		sort.Slice(group, func(i, j int) bool {
			a, b := group[i], group[j]
			if a.flagged != b.flagged {
				return !a.flagged
			}
			if !a.written.Equal(b.written) {
				return a.written.After(b.written)
			}
			return a.file.Path < b.file.Path
		})
	}
	out := make([]rankedMemory, 0, kept)
	for len(out) < kept {
		for typ, group := range byType {
			n := min(memoryTurn(typ), len(group))
			out = append(out, group[:n]...)
			byType[typ] = group[n:]
		}
	}
	return out
}
