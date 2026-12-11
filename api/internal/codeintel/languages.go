package codeintel

import (
	"path"
	"sort"
	"strings"
)

// minLanguageFiles is how many tracked files a language needs to count, so one
// stray script does not add a language server.
const minLanguageFiles = 5

// languageByExt maps a file extension to the language key Serena is given.
var languageByExt = map[string]string{
	".go":  "go",
	".ts":  "typescript",
	".tsx": "typescript",
	".py":  "python",
}

// DetectLanguages returns the languages with at least minLanguageFiles of the
// given repository-relative paths, most files first and by name on a tie, so
// the first is the repository's main language. It returns an empty, non-nil
// slice when no language qualifies.
func DetectLanguages(files []string) []string {
	counts := map[string]int{}
	for _, f := range files {
		if lang, ok := languageByExt[path.Ext(f)]; ok {
			counts[lang]++
		}
	}
	langs := []string{}
	for lang, n := range counts {
		if n >= minLanguageFiles {
			langs = append(langs, lang)
		}
	}
	sort.Slice(langs, func(i, j int) bool {
		if counts[langs[i]] != counts[langs[j]] {
			return counts[langs[i]] > counts[langs[j]]
		}
		return langs[i] < langs[j]
	})
	return langs
}

// ProbeFile returns the tracked source file of the language that Serena is
// asked about to prove its language servers started: the one with the fewest
// path segments, then the shortest name, then the first by name, outside the
// directories Serena is configured to leave out and the dot-directories. It
// returns "" when there is none.
func ProbeFile(files []string, lang string) string {
	best, bestDepth := "", 0
	for _, f := range files {
		if languageByExt[path.Ext(f)] != lang || !probeable(f) {
			continue
		}
		depth := strings.Count(f, "/")
		if best == "" || depth < bestDepth || (depth == bestDepth && (len(f) < len(best) || (len(f) == len(best) && f < best))) {
			best, bestDepth = f, depth
		}
	}
	return best
}

// probeable reports whether Serena indexes the file: not under vendor,
// node_modules or a dot-directory (ignoredPaths, and Serena's own skips).
func probeable(file string) bool {
	segments := strings.Split(file, "/")
	for _, s := range segments[:len(segments)-1] {
		if s == "vendor" || s == "node_modules" || strings.HasPrefix(s, ".") {
			return false
		}
	}
	return true
}
