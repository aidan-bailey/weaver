package gitmirror

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// gitT runs the real git for test setup (upstream repositories). Only tests
// may call git directly; production code goes through the runner.
func gitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	return gitEnvT(t, dir, nil, args...)
}

// gitAtT is gitT with the author and committer dates pinned to date, an RFC
// 3339 UTC time.
func gitAtT(t *testing.T, dir, date string, args ...string) string {
	t.Helper()
	return gitEnvT(t, dir, []string{"GIT_COMMITTER_DATE=" + date, "GIT_AUTHOR_DATE=" + date}, args...)
}

func gitEnvT(t *testing.T, dir string, env []string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{
		"-c", "user.name=Test", "-c", "user.email=test@example.com",
		"-c", "init.defaultBranch=main", "-c", "protocol.file.allow=always",
	}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1"), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// newUpstream creates a working repository with branches main and feature
// and tag v1, HEAD on main.
func newUpstream(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	gitT(t, dir, "init", "--quiet")
	gitT(t, dir, "commit", "--allow-empty", "--quiet", "-m", "first")
	gitT(t, dir, "tag", "v1")
	gitT(t, dir, "branch", "feature")
	gitT(t, dir, "commit", "--allow-empty", "--quiet", "-m", "second")
	return dir
}

func fileURL(dir string) string { return "file://" + dir }

func testMirror() *Mirror { return New(Options{AllowFileProtocol: true}) }

// fakeGit writes an executable shell script standing in for git and returns
// its path. body runs with the git arguments as "$@".
func fakeGit(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "git")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func staticResolver(ips ...string) Resolver {
	return func(context.Context, string) ([]net.IP, error) {
		out := make([]net.IP, len(ips))
		for i, s := range ips {
			out[i] = net.ParseIP(s)
		}
		return out, nil
	}
}
