package codeintel

import (
	"path"
	"slices"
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

// maxProbeFiles is how many files ProbeFiles returns: enough that one file
// Serena refuses for a reason of its own (unreadable encoding, a path it
// skips) does not look like language servers that failed to start, few enough
// that a real failure is settled in a few calls.
const maxProbeFiles = 3

// ProbeFiles returns up to maxProbeFiles tracked source files of the language,
// best candidate first, that Serena is asked about to prove its language
// servers started: those with the fewest path segments, then the shortest
// name, then by name. It leaves out the files under directories Serena is
// configured to skip (vendor, node_modules, dot-directories) and the ignored
// ones (tracked files the checkout's .gitignore matches, which Serena does
// not index). The result is empty when there is none.
func ProbeFiles(files []string, lang string, ignored []string) []string {
	skip := make(map[string]struct{}, len(ignored))
	for _, f := range ignored {
		skip[f] = struct{}{}
	}
	var cands []string
	for _, f := range files {
		if _, skipped := skip[f]; !skipped && languageByExt[path.Ext(f)] == lang && probeable(f) {
			cands = append(cands, f)
		}
	}
	slices.SortFunc(cands, func(a, b string) int {
		if c := strings.Count(a, "/") - strings.Count(b, "/"); c != 0 {
			return c
		}
		if c := len(a) - len(b); c != 0 {
			return c
		}
		return strings.Compare(a, b)
	})
	if len(cands) > maxProbeFiles {
		cands = cands[:maxProbeFiles]
	}
	return cands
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
