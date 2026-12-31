package codegraph

import (
	"path"
	"regexp"
	"strings"
)

// IgnoreFile is the name under which IgnoreText is written beside an export.
const IgnoreFile = ".graphifyignore"

// IgnoreText is what that file holds: the project files, which give no nodes.
func IgnoreText() string { return ignoreText }

// codeExtensions are the source files of the languages graphify reads.
var codeExtensions = wordSet(`.go .ts .tsx .mts .cts .js .jsx .mjs .cjs .py .sql .sh .bash .rs .java .kt .kts
	.c .h .cc .cpp .cxx .hpp .cs .rb .rake .php .swift .scala .lua .luau .vue .svelte .astro .ex .exs .erl
	.hrl .escript .zig .dart .r .jl .m .mm .ps1 .psm1 .psd1 .groovy .gradle .ml .mli .f .f90 .f95 .f03 .f08
	.pas .pp .lpr .dpr .dpk .sol .vb .v .sv .svh .vh .cls .trigger .lisp .cl .lsp .asd .cob .cbl .cobol
	.cpy .ino .cu .cuh .metal .ets`)

// leftOutDirs hold tests, vendored code and build output. The second part is graphify's own list
// (_SKIP_DIRS in its detect.py), less what the first has: it never reads these directories, and
// fails on a repository with code in them alone, which has none to map.
var leftOutDirs = wordSet(`vendor node_modules third_party bower_components test tests __tests__ testdata
	__mocks__ e2e fixtures dist build target

	venv .venv site-packages lib64 __pycache__ .pytest_cache .mypy_cache .ruff_cache .tox .nox .eggs
	graphify-out .graphify lcov-report visual-tests visual-test __snapshots__ storybook-static
	dist-protected .next .nuxt .turbo .angular .idea .cache .parcel-cache .svelte-kit .terraform
	.serverless .obsidian .smart-env .worktrees`)

var (
	leftOutNames = []string{"*_test.go", "*_test.py", "test_*.py", "conftest.py", "*.min.js", "*.d.ts"}
	// testScript is a JavaScript or TypeScript file that tests or shows another.
	testScript = regexp.MustCompile(`\.(test|spec|stories)\.(ts|tsx|mts|cts|js|jsx|mjs|cjs)$`)
)

func wordSet(words string) map[string]bool {
	set := make(map[string]bool)
	for _, w := range strings.Fields(words) {
		set[w] = true
	}
	return set
}

// IsCode reports whether the graph covers a file. file is relative to the repository's root.
func IsCode(file string) bool {
	name := path.Base(file)
	return !inLeftOutDir(file) &&
		codeExtensions[strings.ToLower(path.Ext(name))] &&
		!matchesAny(leftOutNames, name) &&
		!testScript.MatchString(name)
}

// IsProject reports whether a file is a project file, written beside the code only so that
// imports resolve.
func IsProject(file string) bool {
	return !inLeftOutDir(file) && matchesAny(strings.Fields(ignoreText), path.Base(file))
}

// inLeftOutDir reports whether any directory above the file is left out, in any case.
func inLeftOutDir(file string) bool {
	dirs := strings.Split(file, "/")
	for _, dir := range dirs[:len(dirs)-1] {
		if leftOutDirs[strings.ToLower(dir)] {
			return true
		}
	}
	return false
}

func matchesAny(patterns []string, name string) bool {
	for _, pattern := range patterns {
		// The patterns are fixed and well formed, so Match cannot fail.
		if ok, _ := path.Match(pattern, name); ok {
			return true
		}
	}
	return false
}
