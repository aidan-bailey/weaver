package gitmirror

import (
	"fmt"
	"strings"
)

const (
	maxRefLen  = 255
	maxPathLen = 4096
)

// ValidateRef reports whether ref is a branch or tag name the reader accepts.
// It is stricter than git: it refuses everything git would read as an option,
// a revision expression or a pathspec, so the name can only ever select
// refs/heads/<ref> or refs/tags/<ref>. The error wraps ErrInvalidRef.
func ValidateRef(ref string) error {
	if ref == "" || len(ref) > maxRefLen {
		return fmt.Errorf("%w: length must be 1 to %d bytes", ErrInvalidRef, maxRefLen)
	}
	if ref[0] == '-' || ref == "@" || strings.Contains(ref, "..") || strings.Contains(ref, "@{") || strings.HasSuffix(ref, ".") {
		return fmt.Errorf("%w: %q", ErrInvalidRef, ref)
	}
	for i := 0; i < len(ref); i++ {
		c := ref[i]
		if c < 0x20 || c == 0x7f || strings.IndexByte(" ~^:?*[\\", c) >= 0 {
			return fmt.Errorf("%w: forbidden character", ErrInvalidRef)
		}
	}
	for _, part := range strings.Split(ref, "/") {
		if part == "" || part[0] == '.' || strings.HasSuffix(part, ".lock") {
			return fmt.Errorf("%w: %q", ErrInvalidRef, ref)
		}
	}
	return nil
}

// CleanPath validates a path inside a repository and returns it without a
// trailing slash. "" is the repository root. The error wraps ErrInvalidPath.
func CleanPath(path string) (string, error) {
	if len(path) > maxPathLen {
		return "", fmt.Errorf("%w: longer than %d bytes", ErrInvalidPath, maxPathLen)
	}
	if strings.IndexByte(path, 0) >= 0 {
		return "", fmt.Errorf("%w: NUL byte", ErrInvalidPath)
	}
	if path == "" {
		return "", nil
	}
	if path[0] == '/' {
		return "", fmt.Errorf("%w: must be relative", ErrInvalidPath)
	}
	path = strings.TrimSuffix(path, "/")
	for _, part := range strings.Split(path, "/") {
		if part == "" || part == "." || part == ".." {
			return "", fmt.Errorf("%w: %q", ErrInvalidPath, path)
		}
	}
	return path, nil
}

// validCommit reports whether s is a full object ID: 40 (SHA-1) or 64
// (SHA-256) lowercase hex digits.
func validCommit(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
