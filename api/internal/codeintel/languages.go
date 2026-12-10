package codeintel

import (
	"path"
	"sort"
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
