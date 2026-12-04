package assistant

import (
	"strings"
	"testing"
)

func TestValidEffort(t *testing.T) {
	for _, ok := range []string{"low", "medium", "high", "xhigh", "max"} {
		if !ValidEffort(ok) {
			t.Errorf("%q rejected", ok)
		}
	}
	for _, bad := range []string{"", "HIGH", " high", "ultracode", "extreme"} {
		if ValidEffort(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
	if got := strings.Join(Efforts, ","); got != "low,medium,high,xhigh,max" {
		t.Fatalf("Efforts %s", got)
	}
}

func TestValidModel(t *testing.T) {
	for _, ok := range []string{"opus", "sonnet[1m]", "claude-opus-5-5", "us.anthropic.claude:1"} {
		if !ValidModel(ok) {
			t.Errorf("%q rejected", ok)
		}
	}
	for _, bad := range []string{"", "-rm", "--dangerously-skip-permissions", "op us", strings.Repeat("a", 101)} {
		if ValidModel(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
}
