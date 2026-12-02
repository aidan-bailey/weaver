package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/aidan-bailey/weaver/internal/assistant"
)

const statusTimeout = 10 * time.Second

// ProbeStatus asks the claude CLI for its version and sign-in state
// (`claude --version`, `claude auth status`; shapes in testdata/SPIKE.md).
func ProbeStatus(ctx context.Context, claudePath string) assistant.Status {
	ctx, cancel := context.WithTimeout(ctx, statusTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, claudePath, "--version").Output()
	if err != nil {
		return assistant.Status{Error: fmt.Sprintf("running claude --version: %v", err)}
	}
	st := assistant.Status{}
	if f := strings.Fields(string(out)); len(f) > 0 {
		st.Version = f[0]
	}
	// `auth status` exits 1 when signed out but still prints its JSON.
	out, err = exec.CommandContext(ctx, claudePath, "auth", "status").Output()
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		st.Error = fmt.Sprintf("running claude auth status: %v", err)
		return st
	}
	var auth struct {
		LoggedIn bool `json:"loggedIn"`
	}
	if jerr := json.Unmarshal(out, &auth); jerr != nil {
		st.Error = "unreadable claude auth status output"
		return st
	}
	st.SignedIn = auth.LoggedIn
	return st
}
