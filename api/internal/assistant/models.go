package assistant

import (
	"regexp"
	"slices"
)

// Efforts are the --effort levels the assistant accepts (Claude Code's, less
// ultracode, which turns on multi-agent workflows).
var Efforts = []string{"low", "medium", "high", "xhigh", "max"}

// modelName is a model alias or ID: opus, sonnet[1m], claude-opus-5-5. It
// starts with a letter or digit, so a value can never pass as a flag.
var modelName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:\[\]-]{0,99}$`)

// ValidEffort reports whether s is one of Efforts, exactly.
func ValidEffort(s string) bool { return slices.Contains(Efforts, s) }

// ValidModel reports whether s is a model alias or ID claude's --model takes.
func ValidModel(s string) bool { return modelName.MatchString(s) }
