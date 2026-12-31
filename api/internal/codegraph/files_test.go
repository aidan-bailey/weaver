package codegraph

import (
	"strings"
	"testing"
)

func TestIsCode(t *testing.T) {
	kept := []string{
		"api/cmd/server/main.go", "web/src/App.TSX", "db/schema.sql", "latest/contest.go", "src/builder/a.ts",
	}
	for _, path := range kept {
		if !IsCode(path) {
			t.Errorf("IsCode(%q) = false, want true", path)
		}
	}
	left := []string{
		"api/x_test.go", "test/e2e/a.ts", "src/a.test.ts", "src/a.spec.tsx", "src/a.stories.jsx", "Vendor/x.go",
		"web/node_modules/a.js", "x/testdata/a.go", "dist/a.js", "target/a.rs", "lib/jquery.min.js", "types/a.d.ts",
		"conftest.py", "test_a.py", "a_test.py", "README.md", "a.json", "go.mod", "Dockerfile", ".graphifyignore",
	}
	for _, path := range left {
		if IsCode(path) {
			t.Errorf("IsCode(%q) = true, want false", path)
		}
	}
}

// graphify never reads these, so a repository with code in them alone has none to map.
func TestIsCode_LeavesOutWhatGraphifySkips(t *testing.T) {
	for _, dir := range strings.Fields(`venv .venv site-packages lib64 __pycache__ .pytest_cache .mypy_cache .ruff_cache
		.tox .nox .eggs graphify-out .graphify lcov-report visual-tests visual-test __snapshots__ storybook-static
		dist-protected .next .nuxt .turbo .angular .idea .cache .parcel-cache .svelte-kit .terraform .serverless
		.obsidian .smart-env .worktrees`) {
		if IsCode(dir+"/a.py") || IsCode("web/"+dir+"/deep/a.ts") || IsProject(dir+"/package.json") {
			t.Errorf("a file in %s is kept", dir)
		}
		if !IsCode("web/" + dir + ".py") {
			t.Errorf("a file called %s.py is left out", dir)
		}
	}
	// It reads these unless they look generated, which a list of names can't tell.
	for _, dir := range []string{"env", "coverage", "out", "obj", "bin", "snapshots"} {
		if !IsCode(dir + "/a.py") {
			t.Errorf("a file in %s is left out", dir)
		}
	}
}

func TestIsProject(t *testing.T) {
	projects := []string{
		"go.mod", "web/tsconfig.app.json", "web/package.json", "Cargo.toml", "pnpm-workspace.yaml", "web/jsconfig.json",
	}
	for _, path := range projects {
		if !IsProject(path) {
			t.Errorf("IsProject(%q) = false, want true", path)
		}
	}
	others := []string{"go.sum", "web/package-lock.json", "test/e2e/package.json", "web/node_modules/react/package.json"}
	for _, path := range others {
		if IsProject(path) {
			t.Errorf("IsProject(%q) = true, want false", path)
		}
	}
}

func TestIgnoreText_NamesTheProjectFiles(t *testing.T) {
	if IgnoreFile != ".graphifyignore" {
		t.Errorf("IgnoreFile = %q", IgnoreFile)
	}
	for _, name := range []string{"go.mod", "package.json", "pnpm-workspace.yaml", "tsconfig*.json", "jsconfig.json", "Cargo.toml"} {
		if !strings.Contains("\n"+IgnoreText(), "\n"+name+"\n") {
			t.Errorf("IgnoreText() has no line %q", name)
		}
	}
}
