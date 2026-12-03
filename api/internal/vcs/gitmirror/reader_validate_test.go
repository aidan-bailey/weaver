package gitmirror

import (
	"errors"
	"strings"
	"testing"
)

func TestValidateRef(t *testing.T) {
	for _, ok := range []string{"main", "feature/x", "v1.2", "release-2026"} {
		if err := ValidateRef(ok); err != nil {
			t.Errorf("ValidateRef(%q) = %v, want nil", ok, err)
		}
	}
	bad := []string{
		"", "-x", "--output=/tmp/x", "a..b", "HEAD@{1}", "@", "a b", "a~1", "a^",
		"a:b", "a?", "a*", "a[", `a\b`, ".hidden", "a/.b", "a/", "a//b",
		"a.lock", "a/b.lock", "a.", strings.Repeat("a", 256), "a\x01b", "a\x7fb", "/a",
	}
	for _, ref := range bad {
		if err := ValidateRef(ref); !errors.Is(err, ErrInvalidRef) {
			t.Errorf("ValidateRef(%q) = %v, want ErrInvalidRef", ref, err)
		}
	}
	if err := ValidateRef(strings.Repeat("a", 255)); err != nil {
		t.Errorf("ValidateRef(255 bytes) = %v, want nil", err)
	}
}

func TestCleanPath(t *testing.T) {
	for in, want := range map[string]string{"": "", "src/": "src", "src/a.go": "src/a.go", "a/b/": "a/b"} {
		got, err := CleanPath(in)
		if err != nil || got != want {
			t.Errorf("CleanPath(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	bad := []string{"/etc/passwd", "/", "../x", "a/../b", "./a", "a//b", "a\x00b", "a//", "..", ".", strings.Repeat("a", 4097)}
	for _, p := range bad {
		if _, err := CleanPath(p); !errors.Is(err, ErrInvalidPath) {
			t.Errorf("CleanPath(%q) = %v, want ErrInvalidPath", p, err)
		}
	}
	if _, err := CleanPath(strings.Repeat("a", 4096)); err != nil {
		t.Errorf("CleanPath(4096 bytes) = %v, want nil", err)
	}
}

func TestValidCommit(t *testing.T) {
	for _, ok := range []string{strings.Repeat("a", 40), strings.Repeat("0", 64)} {
		if !validCommit(ok) {
			t.Errorf("validCommit(%q) = false", ok)
		}
	}
	for _, bad := range []string{"", "main", strings.Repeat("a", 39), strings.Repeat("A", 40), strings.Repeat("g", 40), strings.Repeat("a", 41)} {
		if validCommit(bad) {
			t.Errorf("validCommit(%q) = true", bad)
		}
	}
}
