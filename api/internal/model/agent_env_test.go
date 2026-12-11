package model

import (
	"strings"
	"testing"
)

func TestValidAgentEnvName(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want bool
	}{
		{"single letter", "A", true},
		{"leading underscore", "_x", true},
		{"typical", "ANTHROPIC_API_KEY", true},
		{"digit after first", "a1", true},
		{"128 bytes", strings.Repeat("A", 128), true},
		{"empty", "", false},
		{"leading digit", "1A", false},
		{"hyphen", "A-B", false},
		{"space", "A B", false},
		{"non-ASCII letter", "É", false},
		{"129 bytes", strings.Repeat("A", 129), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ValidAgentEnvName(tt.in); got != tt.want {
				t.Errorf("ValidAgentEnvName(%q) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}
