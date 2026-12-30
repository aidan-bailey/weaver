//go:build unix

package graphbuild

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/aidan-bailey/weaver/internal/codegraph"
)

const canExtract = true

// extract runs graphify on the code in w, ends whatever it leaves running and opens its answer.
func (b *Builder) extract(ctx context.Context, w *work) (*os.File, error) {
	cmd, err := b.command(ctx, w.name)
	if err != nil {
		return nil, err
	}
	printed := &tail{}
	cmd.Stdout, cmd.Stderr = printed, printed
	if err := cmd.Start(); err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("starting graphify: %w", ctx.Err())
		}
		return nil, startError(err, b.opts.Root != "")
	}
	// The first to go when memory runs out. It has no /proc of its own to do this itself.
	_ = os.WriteFile(fmt.Sprintf("/proc/%d/oom_score_adj", cmd.Process.Pid), []byte("1000"), 0)

	failed := cmd.Wait()
	// Nothing of it stays, however it ended: it has read this code, and with a root the next
	// repository's would be in its reach.
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	if b.opts.Root != "" {
		failed = errors.Join(failed, endStrays(extractorID))
	}
	switch {
	case ctx.Err() != nil:
		return nil, fmt.Errorf("running graphify: %w: %v: %s", ctx.Err(), failed, printed)
	case failed != nil:
		return nil, fmt.Errorf("%w: %v: %s", ErrExtract, failed, printed)
	}
	return openGraph(w.out)
}

// command is graphify's, for the work directory of that name. With a root it runs in it as
// nobody, and is never looked for outside. Its variables are these three and no secret.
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
	cmd.WaitDelay = 3 * time.Second
	return cmd, nil
}

// startError says why graphify did not start.
func startError(err error, rooted bool) error {
	kind := ErrExtract
	switch {
	case errors.Is(err, syscall.ENOENT), errors.Is(err, syscall.EACCES):
		kind = ErrExtractorMissing // the program, its loader or the root
	case rooted && errors.Is(err, syscall.EPERM):
		kind = ErrExtractorBlocked
	}
	return fmt.Errorf("%w: %v", kind, err)
}

// endStrays kills and reaps the children of this process that run as uid. What leaves the
// extractor's group becomes a child of PID 1 when its parent ends, and that is the worker in its
// container. So does what is under a stray, once the stray ends: hence the looks.
func endStrays(uid uint32) error {
	const looks, pause = 300, 10 * time.Millisecond
	for range looks {
		strays := childrenOf(os.Getpid(), uid)
		if len(strays) == 0 {
			return nil
		}
		for _, pid := range strays {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			_, _ = syscall.Wait4(pid, nil, syscall.WNOHANG, nil)
		}
		time.Sleep(pause)
	}
	return errors.New("something it left running did not end")
}

// childrenOf lists the processes of a user whose parent is the one given, zombies included. It
// finds none where there is no /proc.
func childrenOf(parent int, uid uint32) []int {
	entries, _ := os.ReadDir("/proc")
	var children []int
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		dir := "/proc/" + entry.Name()
		var owner syscall.Stat_t
		if syscall.Stat(dir, &owner) != nil || owner.Uid != uid {
			continue
		}
		data, _ := os.ReadFile(dir + "/stat")
		stat := string(data) // "pid (name) state parent ...", and a name may hold ")"
		fields := strings.Fields(stat[strings.LastIndexByte(stat, ')')+1:])
		if len(fields) > 1 && fields[1] == strconv.Itoa(parent) {
			children = append(children, pid)
		}
	}
	return children
}

// openGraph opens graphify's answer. The extractor may have written anything to its output
// directory: a link that leads out of it, a pipe that nobody fills, a file without an end.
func openGraph(out *os.Root) (*os.File, error) {
	file, err := out.OpenFile("graphify-out/graph.json", os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("%w: opening its answer: %v", ErrExtract, err)
	}
	info, err := file.Stat()
	switch {
	case err != nil:
		err = fmt.Errorf("%w: its answer: %v", ErrExtract, err)
	case !info.Mode().IsRegular():
		err = fmt.Errorf("%w: its answer is not a regular file but %v", ErrExtract, info.Mode())
	case info.Size() > maxGraphJSON:
		err = fmt.Errorf("%w: graphify's answer has %d bytes", codegraph.ErrTooLarge, info.Size())
	}
	if err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}
