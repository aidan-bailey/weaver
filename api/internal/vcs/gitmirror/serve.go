package gitmirror

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

// ErrServeBusy is returned by Serve when every slot is taken. The caller
// answers 503 with a Retry-After; Serve never queues.
var ErrServeBusy = errors.New("mirror serve busy")

// The two git services Weaver runs on a mirror for a client.
const (
	ServiceUploadPack  = "upload-pack"  // clone and fetch
	ServiceReceivePack = "receive-pack" // push
)

// servedServices is every subcommand the Server will start. It is separate
// from the fetcher's allowedSubcommands on purpose: that list holds the
// commands that may write to a mirror's own refs, this one the two a client
// drives over HTTP. Neither may grow to cover the other.
var servedServices = map[string]bool{
	ServiceUploadPack:  true,
	ServiceReceivePack: true,
}

// The Server's defaults for a zero option; config uses the same values for
// MIRROR_SERVE_CONCURRENCY and MIRROR_PUSH_MAX_BYTES.
const (
	DefaultServeConcurrency       = 2
	DefaultPushMaxBytes     int64 = 1 << 30
)

// serveStderrCap is how much of git's stderr an error from Serve keeps.
const serveStderrCap = 8 << 10

// protocolHeader is what a Git-Protocol header must match to reach git as
// GIT_PROTOCOL ("version=2", "version=2:version=1"). Anything else is dropped,
// so a client cannot put a newline or a second variable into the environment.
var protocolHeader = regexp.MustCompile(`^[a-z0-9=:]{1,64}$`)

// CleanProtocol returns a Git-Protocol header as git will see it: the header
// itself when it is well formed, else "". A caller that must decide anything
// from the header (whether the response carries a "# service" line) decides
// from this value, the one Serve passes on, never from the raw header.
func CleanProtocol(header string) string {
	if protocolHeader.MatchString(header) {
		return header
	}
	return ""
}

// IsProtocolV2 reports whether a cleaned Git-Protocol value (CleanProtocol's
// result) asks for protocol version 2: one of its colon-separated entries is
// exactly "version=2". A value that only contains that text ("version=22",
// "xversion=2") does not, because git reads the entries whole.
func IsProtocolV2(cleaned string) bool {
	return slices.Contains(strings.Split(cleaned, ":"), "version=2")
}

// ServerOptions configures a Server.
type ServerOptions struct {
	Root          string // directory holding <repo id>.git
	GitPath       string // "" = "git" on PATH
	MaxConcurrent int    // git processes at once; 0 = DefaultServeConcurrency
	PushMaxBytes  int64  // receive.maxInputSize; 0 = DefaultPushMaxBytes
}

// Server starts git upload-pack and git receive-pack on a hosted repository.
// It is a runner of its own, with its own allowlist: a client drives these
// two commands and nothing else.
type Server struct {
	root         string
	gitPath      string
	pushMaxBytes int64
	slots        chan struct{}
}

// NewServer returns a Server with the options' defaults filled in.
func NewServer(o ServerOptions) *Server {
	if o.GitPath == "" {
		o.GitPath = "git"
	}
	if o.MaxConcurrent <= 0 {
		o.MaxConcurrent = DefaultServeConcurrency
	}
	if o.PushMaxBytes <= 0 {
		o.PushMaxBytes = DefaultPushMaxBytes
	}
	return &Server{
		root:         o.Root,
		gitPath:      o.GitPath,
		pushMaxBytes: o.PushMaxBytes,
		slots:        make(chan struct{}, o.MaxConcurrent),
	}
}

// ServeRequest is one smart-HTTP exchange with a hosted repository.
type ServeRequest struct {
	RepoID        uuid.UUID
	Service       string    // ServiceUploadPack or ServiceReceivePack
	AdvertiseRefs bool      // the info/refs form
	Protocol      string    // the Git-Protocol header; dropped unless it matches ^[a-z0-9=:]{1,64}$
	In            io.Reader // the request body; nil for AdvertiseRefs
	Out           io.Writer // git's stdout, the response body
}

func (s *Server) dir(repoID uuid.UUID) string {
	return filepath.Join(s.root, repoID.String()+".git")
}

// Serve runs git <service> --stateless-rpc on the repository, streaming
// req.In to git and git's stdout to req.Out. It returns ErrServeBusy at once
// when every slot is taken. When ctx ends it kills git and its children and
// returns an error wrapping ctx's error; either error carries at most 8 KiB
// of git's trimmed stderr when it said anything, and that never reaches req.Out.
func (s *Server) Serve(ctx context.Context, req ServeRequest) error {
	if !servedServices[req.Service] {
		return fmt.Errorf("%w: %q", ErrSubcommandNotAllowed, req.Service)
	}
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	default:
		return ErrServeBusy
	}

	args := []string{"-c", oomWrapper, s.gitPath, req.Service, "--stateless-rpc"}
	if req.AdvertiseRefs {
		args = append(args, "--advertise-refs")
	}
	args = append(args, s.dir(req.RepoID))

	cmd := exec.CommandContext(ctx, "/bin/sh", args...)
	cmd.Env = s.env(req.Protocol, s.dir(req.RepoID))
	killGroupOnCancel(cmd)
	cmd.WaitDelay = waitDelay
	cmd.Stdin = req.In
	cmd.Stdout = req.Out
	stderr := &cappedBuffer{limit: serveStderrCap}
	cmd.Stderr = stderr

	err := cmd.Run()
	if err == nil {
		return nil
	}
	msg := strings.TrimSpace(stderr.String())
	if ctx.Err() != nil {
		if msg == "" {
			return fmt.Errorf("git %s: %w", req.Service, ctx.Err())
		}
		return fmt.Errorf("git %s: %w: %s", req.Service, ctx.Err(), msg)
	}
	return fmt.Errorf("git %s: %w: %s", req.Service, err, msg)
}

// env builds git's environment from scratch, as runner.env does, with the
// rules a client's push must obey. Unlike the fetcher it sets
// GIT_CONFIG_NOSYSTEM: nothing outside this list may change what a push is
// allowed to do. dir is the one repository this process serves.
func (s *Server) env(protocol, dir string) []string {
	env := []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + os.TempDir(),
		"LC_ALL=C",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0",
	}
	if protocol = CleanProtocol(protocol); protocol != "" {
		env = append(env, "GIT_PROTOCOL="+protocol)
	}
	// An ordered list, not a map: for receive.hideRefs git applies the entries
	// in order and the last match wins, so refs/ (hide everything) must come
	// before !refs/heads/ (show branches again).
	cfg := [][2]string{
		{"core.hooksPath", "/dev/null"}, // a pushed repository holds no hooks, but never run one
		// The worker made the directory, possibly as another user, and
		// receive-pack refuses a repository it does not own ("dubious
		// ownership"). Trusting this one directory, never "*", lets a push
		// through without trusting anything else on the volume.
		{"safe.directory", dir},
		{"receive.hideRefs", "refs/"},
		{"receive.hideRefs", "!refs/heads/"}, // a push may touch branches only
		{"receive.denyDeleteCurrent", "refuse"},
		{"receive.autogc", "false"}, // a push never starts a gc inside the request
		{"receive.maxInputSize", strconv.FormatInt(s.pushMaxBytes, 10)},
		{"pack.threads", "1"},
		{"pack.windowMemory", "32m"},
		{"uploadpack.allowFilter", "true"},
		{"uploadpack.hideRefs", "refs/weaver"}, // the followed-upstream bookkeeping stays private
	}
	env = append(env, "GIT_CONFIG_COUNT="+strconv.Itoa(len(cfg)))
	for i, kv := range cfg {
		n := strconv.Itoa(i)
		env = append(env, "GIT_CONFIG_KEY_"+n+"="+kv[0], "GIT_CONFIG_VALUE_"+n+"="+kv[1])
	}
	return env
}

// Exists reports whether the repository's directory is on disk.
func (s *Server) Exists(repoID uuid.UUID) bool {
	fi, err := os.Stat(s.dir(repoID))
	return err == nil && fi.IsDir()
}

// CheckLayout is CheckLayout of the repository's directory: whether it holds
// the fork layout, and an error wrapping ErrUnknownLayout for a version this
// build does not know.
func (s *Server) CheckLayout(repoID uuid.UUID) (bool, error) { return CheckLayout(s.dir(repoID)) }

// Writable reports whether the repository's directory exists and this process
// may write it. A push into a directory it cannot write fails inside git with
// an error a client cannot act on; the caller checks first.
func (s *Server) Writable(repoID uuid.UUID) bool { return dirWritable(s.dir(repoID)) }

// RootWritable reports whether the directory holding the repositories exists
// and this process may write it.
func (s *Server) RootWritable() bool { return dirWritable(s.root) }

func dirWritable(dir string) bool {
	fi, err := os.Stat(dir)
	return err == nil && fi.IsDir() && accessWritable(dir)
}

// cappedBuffer keeps the first limit bytes written to it and drops the rest,
// always reporting a full write so git never blocks on its stderr.
type cappedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	if room := c.limit - c.buf.Len(); room > 0 {
		c.buf.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}

func (c *cappedBuffer) String() string { return c.buf.String() }
