package main

import (
	"os"
	"path/filepath"
	"testing"
)

// repoRoot is the checkout this package sits in.
func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	require.NoError(t, err)
	require.FileExists(t, filepath.Join(root, "mise.toml"))
	return root
}

// TestRepo_ClaudeMDStructure holds this repo's docs to the conventions:
// budgets, phrases, shape, coverage of every Go and npm package, links, orphan
// guides, the skills list and the strong identifiers. tools/ is its own
// module, so the root is two dirs up, beside mise.toml. A budget overrun is
// fixed by moving context into a docs/claude guide, not by raising it.
func TestRepo_ClaudeMDStructure(t *testing.T) {
	root := repoRoot(t)
	pkgs, err := packageDirs(root)
	require.NoError(t, err)
	found, err := findDocs(root)
	require.NoError(t, err)
	// Floors, not counts: they catch a walk that silently finds nothing.
	npm, err := npmDirs(root)
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(pkgs), 15, "Go package dirs found")
	require.GreaterOrEqual(t, len(npm), 2, "npm package dirs found")
	require.GreaterOrEqual(t, len(found.claude), 6, "CLAUDE.md files found")
	ps, err := check(root, repoConfig)
	require.NoError(t, err)
	for _, p := range ps {
		t.Error(p)
	}
}

// TestRepo_ClaudeMDIdents logs the backticked symbols the docs name that no
// source file holds. Advisory: it fails only with WEAVER_CLAUDEMD_STRICT=1.
func TestRepo_ClaudeMDIdents(t *testing.T) {
	ps, err := idents(repoRoot(t))
	require.NoError(t, err)
	strict := os.Getenv("WEAVER_CLAUDEMD_STRICT") == "1"
	for _, p := range ps {
		if strict {
			t.Error(p)
		} else {
			t.Log("advisory:", p)
		}
	}
}
