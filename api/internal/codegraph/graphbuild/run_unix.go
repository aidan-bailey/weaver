//go:build unix

package graphbuild

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"syscall"
)

const canExtract = true

const withoutWaiting = syscall.O_NONBLOCK

// extract runs graphify on the code in w, ends whatever it leaves running, opens its answer
// and gives the lines it warned in.
func (b *Builder) extract(ctx context.Context, w *work) (*madeFile, string, error) {
	cmd, err := b.command(ctx, w.name)
	if err != nil {
		return nil, "", err
	}
	printed, warns := &tail{}, &warnings{}
	both := io.MultiWriter(printed, warns)
	cmd.Stdout, cmd.Stderr = both, both // one writer, so that nothing writes to them at once
	if err := startWalled(cmd); err != nil {
		if ctx.Err() != nil {
			return nil, "", fmt.Errorf("starting graphify: %w", ctx.Err())
		}
		return nil, "", startError(err, b.opts.Root != "")
	}
	// The first to go when memory runs out. It has no /proc of its own to do this itself.
	_ = os.WriteFile(fmt.Sprintf("/proc/%d/oom_score_adj", cmd.Process.Pid), []byte("1000"), 0)

	failed := cmd.Wait()
	// Nothing of it stays, however it ended: it has read this code, and with a root the next
	// repository's would be in its reach.
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	if b.opts.Root != "" {
		failed = errors.Join(failed, endStrays())
	}
	switch {
	case ctx.Err() != nil:
		return nil, "", fmt.Errorf("running graphify: %w: %v: %s", ctx.Err(), failed, printed)
	case failed != nil:
		return nil, "", fmt.Errorf("%w: %v: %s", ErrExtract, failed, printed)
	}
	answer, err := openMade(w.out, "graphify-out/graph.json", maxGraphJSON)
	if err != nil {
		return nil, "", fmt.Errorf("opening graphify's answer: %w", err)
	}
	return answer, warns.String(), nil
}

// command is graphify's, for the work directory of that name. With a root it runs in it as
// extractorID, and is never looked for outside. Its variables are these three and no secret.
func (b *Builder) command(ctx context.Context, name string) (*exec.Cmd, error) {
	bin, dir, search := b.opts.Bin, "/work/"+name, "/usr/local/bin:/usr/bin:/bin"
	attr := &syscall.SysProcAttr{Setpgid: true}
	if b.opts.Root != "" {
		if !strings.Contains(bin, "/") {
			bin = "/usr/local/bin/" + bin
		}
		attr.Chroot = b.opts.Root
		attr.Credential = &syscall.Credential{Uid: extractorID, Gid: extractorID}
	} else {
		found, err := exec.LookPath(bin)
		if err == nil {
			found, err = filepath.Abs(found)
		}
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrExtractorMissing, err)
		}
		bin, dir, search = found, filepath.Join(b.opts.TempDir, name), os.Getenv("PATH")
	}
	cmd := exec.CommandContext(ctx, bin, "extract", path.Join(dir, codeDir), "--code-only", "--out", path.Join(dir, outDir), "--max-workers", "2")
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + search, "HOME=" + path.Join(dir, homeDir), "LANG=C.UTF-8"}
	cmd.SysProcAttr = attr
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) } // the whole group
	cmd.WaitDelay = b.waitDelay
	return cmd, nil
}

// startError says why graphify did not start.
func startError(err error, rooted bool) error {
	kind := ErrExtract
	switch {
	case errors.Is(err, ErrExtractorBlocked):
		return err
	case errors.Is(err, syscall.ENOENT), errors.Is(err, syscall.EACCES):
		kind = ErrExtractorMissing // the program, its loader or the root
	case rooted && errors.Is(err, syscall.EPERM):
		kind = ErrExtractorBlocked
	}
	return fmt.Errorf("%w: %v", kind, err)
}
