package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteEnvFile_ReportsNamesNotValues(t *testing.T) {
	dir := plainDir(t)
	t.Chdir(dir)
	t.Setenv("WEAVER_ENV_FILE", ".env")
	f := newFakeAPI(t)
	serveAgentEnv(f, vars("A", "value-of-a-111", "B", "value-of-b-222"), []string{"GONE"})

	text, isErr := runTool(t, handleWriteEnvFile, nil)
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	for _, want := range []string{"A", "B", "GONE", ".env"} {
		if !strings.Contains(text, want) {
			t.Errorf("result %q does not name %s", text, want)
		}
	}
	for _, secret := range []string{"value-of-a-111", "value-of-b-222"} {
		if strings.Contains(text, secret) {
			t.Errorf("result %q holds a value", text)
		}
	}
	if got := readFile(t, filepath.Join(dir, ".env")); !strings.Contains(got, "A=value-of-a-111") {
		t.Errorf("file = %q", got)
	}
}

func TestWriteEnvFile_RefusesWithoutEnvFile(t *testing.T) {
	dir := plainDir(t)
	t.Chdir(dir)
	t.Setenv("WEAVER_ENV_FILE", "")
	f := newFakeAPI(t)

	text, isErr := runTool(t, handleWriteEnvFile, nil)
	if !isErr || !strings.Contains(text, "WEAVER_ENV_FILE") {
		t.Errorf("got %q, error %v", text, isErr)
	}
	if len(f.requests()) != 0 {
		t.Errorf("sent %v", f.requests())
	}
}

func TestWriteEnvFile_ReportsRefusal(t *testing.T) {
	dir := gitRepo(t)
	t.Chdir(dir)
	t.Setenv("WEAVER_ENV_FILE", ".env")
	writeFile(t, filepath.Join(dir, ".env"), "TRACKED=1\n", 0o644)
	git(t, dir, "add", ".env")
	git(t, dir, "commit", "-q", "-m", "env")
	f := newFakeAPI(t)
	serveAgentEnv(f, vars("A", "value-of-a-111"), nil)

	text, isErr := runTool(t, handleWriteEnvFile, nil)
	if !isErr || !strings.Contains(text, "tracked") {
		t.Errorf("got %q, error %v", text, isErr)
	}
	if strings.Contains(text, "value-of-a-111") {
		t.Errorf("result holds a value: %q", text)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, ".env")); string(b) != "TRACKED=1\n" {
		t.Errorf("file changed: %q", b)
	}
}
