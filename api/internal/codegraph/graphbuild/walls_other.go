//go:build unix && !linux

package graphbuild

import (
	"fmt"
	"os/exec"
)

// The walls need Linux. Elsewhere graphify runs without a root alone, as a developer's own
// program, with the network and all.

func enterRoot() error {
	return fmt.Errorf("%w: that needs Linux", ErrExtractorBlocked)
}

func endStrays() error { return nil }

func startWalled(cmd *exec.Cmd) error { return cmd.Start() }
