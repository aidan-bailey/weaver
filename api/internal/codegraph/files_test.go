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
