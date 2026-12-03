//go:build !unix

package gitmirror

import "os/exec"

// killGroupOnCancel leaves the default (kill git alone); cmd.WaitDelay still
// bounds how long run waits for its children's pipes.
func killGroupOnCancel(*exec.Cmd) {}
