package gitmirror

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"unicode"

	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/vcs"
)

// This file holds the one place Weaver writes to an upstream: Mirror.Send,
// and the push-only runner it starts git push through. Weaver's promise is
// that it writes to an upstream only when a namespace owner or admin presses
// Send to GitHub: one branch, the commit they confirmed, as a fast-forward or
// a new branch, never a force, a deletion or a tag. Two things keep it:
// pushAllowed holds exactly "push", and run starts only the argv pushArgs
// builds, so no option that forces, deletes or widens the push can reach git.

// SendRequest is one confirmed send of a branch to the upstream.
type SendRequest struct {
	Branch           string // Weaver's branch, and the branch on the upstream
	Commit           string // the commit confirmed, a full object ID
	ExpectedUpstream string // upstream's tip as confirmed; "" for a branch upstream lacks
}

// Errors Send returns for a send that cannot go ahead as confirmed.
var (
	ErrSendBranchMoved   = errors.New("branch moved since the send was confirmed")
	ErrSendUpstreamMoved = errors.New("upstream branch moved since the send was confirmed")
	ErrSendNoWriteAccess = errors.New("credential cannot write to the upstream")
)

// SendRejectedError is the upstream refusing the ref: a protected branch, a
// ruleset, a hook. Detail is the upstream's "remote:" lines, scrubbed of the
// token, without control characters, at most MaxSendDetail characters.
type SendRejectedError struct {
	Protected bool
	Detail    string
}

// MaxSendDetail is the most characters a SendRejectedError's Detail holds.
const MaxSendDetail = 500

func (e *SendRejectedError) Error() string {
	if e.Protected {
		return "upstream rejected the push: protected branch"
	}
	return "upstream rejected the push"
}

// pushAllowed is every subcommand the push-only runner will start.
var pushAllowed = map[string]bool{"push": true}

// pushRunner starts git push, and nothing else, for Send.
type pushRunner struct {
	base runner // the git path and whether file:// is allowed
}

// pushConfig is what the push's environment adds to the fetcher's. GIT_CONFIG_*
// outranks every config file, including the mirror's own and an operator's
// /etc/gitconfig, so each setting that could widen the one pushed ref is
// pinned here: push.followTags would add annotated tags the mirror holds,
// push.pushOption (an empty value clears every inherited one) and
// push.gpgSign would add an option or a signature, and push.recurseSubmodules
// a push of submodules. The rest are no hook of the upstream's (a file://
// upstream runs receive-pack as this process) and the pack memory bounds the
// serving runner uses. push.default, push.autoSetupRemote and
// remote.pushDefault act only without a refspec or a remote, push.negotiate,
// push.useBitmaps and push.useForceIfIncludes change how the pack is built
// or only guard a force, and remote.<name>.* applies only to the remote of
// that name: a URL names one only as remote.<url>.*, which checkNoRewrite
// refuses.
var pushConfig = [][2]string{
	{"core.hooksPath", "/dev/null"},
	{"pack.windowMemory", "32m"},
	{"push.followTags", "false"},
	{"push.recurseSubmodules", "no"},
	{"push.gpgSign", "false"},
	{"push.pushOption", ""},
}

// pushArgs builds the one argv a send may run, or refuses the input. The
// error wraps ErrInvalidRef for a branch or commit that is not plain.
func pushArgs(url, branch, commit string) ([]string, error) {
	if url == "" || url[0] == '-' || strings.IndexFunc(url, unicode.IsControl) >= 0 {
		return nil, fmt.Errorf("refusing to push to %q", url)
	}
	if err := checkSendRef(branch, commit); err != nil {
		return nil, err
	}
	return []string{"push", "--porcelain", url, commit + ":refs/heads/" + branch}, nil
}

// checkSendRef refuses a branch name or commit ID a refspec would read as
// anything but one commit to one branch.
func checkSendRef(branch, commit string) error {
	if err := ValidateRef(branch); err != nil {
		return err
	}
	// ValidateRef lets a leading '+' through, which a refspec reads as a force.
	if branch[0] == '+' {
		return fmt.Errorf("%w: %q", ErrInvalidRef, branch)
	}
	if !validCommit(commit) {
		return fmt.Errorf("%w: commit %q is not a full object ID", ErrInvalidRef, commit)
	}
	return nil
}

// run starts git push with args, which must be exactly what pushArgs builds,
// in o.dir and returns what git printed on stdout (with --porcelain, the
// per-ref status lines) and stderr, both scrubbed of the token. The error
// wraps ErrSubcommandNotAllowed, ErrTimeout or the *exec.ExitError; the caller
// reads the streams to say why a push failed.
func (r *pushRunner) run(ctx context.Context, o runOpts, args ...string) (stdout, stderr string, err error) {
	if len(args) == 0 || !pushAllowed[args[0]] {
		sub := ""
		if len(args) > 0 {
			sub = args[0]
		}
		return "", "", fmt.Errorf("%w: %q", ErrSubcommandNotAllowed, sub)
	}
	if !onlyPushArgv(args) {
		return "", "", fmt.Errorf("%w: push with arguments pushArgs does not build", ErrSubcommandNotAllowed)
	}
	cmd := exec.CommandContext(ctx, "/bin/sh", append([]string{"-c", oomWrapper, r.base.gitPath}, args...)...)
	cmd.Dir = o.dir
	cmd.Env = r.base.envWith(o, pushConfig)
	killGroupOnCancel(cmd)
	cmd.WaitDelay = waitDelay
	var out, errOut bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errOut
	runErr := cmd.Run()
	if runErr == nil {
		return scrub(out.String(), o.token), scrub(errOut.String(), o.token), nil
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "", "", fmt.Errorf("git push: %w", ErrTimeout)
	}
	if ctx.Err() != nil {
		return "", "", fmt.Errorf("git push: %w", ctx.Err())
	}
	return scrub(out.String(), o.token), scrub(errOut.String(), o.token), runErr
}

// onlyPushArgv reports whether args is exactly the argv pushArgs builds for
// some URL, branch and commit.
func onlyPushArgv(args []string) bool {
	if len(args) != 4 {
		return false
	}
	commit, ref, ok := strings.Cut(args[3], ":")
	branch, isBranch := strings.CutPrefix(ref, "refs/heads/")
	if !ok || !isBranch {
		return false
	}
	want, err := pushArgs(args[2], branch, commit)
	if err != nil {
		return false
	}
	for i := range want {
		if want[i] != args[i] {
			return false
		}
	}
	return true
}

// Send pushes req.Commit to refs/heads/<req.Branch> of dir's upstream. See
// spec section 5, steps 2 to 6. An upstream already at req.Commit counts as
// sent. A failure before the push comes back as the fetch runner's errors do
// (vcs.ErrAuth, vcs.ErrNotFound, ErrHostBlocked, ErrTimeout).
//
// After the push it records what the upstream now holds in
// refs/upstream/heads/<branch>, so the branch reads as in step at once; the
// next sync would write the same.
func (m *Mirror) Send(ctx context.Context, dir, token string, req SendRequest) error {
	if err := checkSendRef(req.Branch, req.Commit); err != nil {
		return err
	}
	if req.ExpectedUpstream != "" && !validCommit(req.ExpectedUpstream) {
		return fmt.Errorf("%w: expected upstream tip %q is not a full object ID", ErrInvalidRef, req.ExpectedUpstream)
	}
	if err := m.checkBranchHolds(ctx, dir, req); err != nil {
		return err
	}

	url, o, err := m.remoteTarget(ctx, dir, token)
	if err != nil {
		return err
	}
	current, err := m.upstreamTip(ctx, o, url, req.Branch)
	if err != nil {
		return err
	}
	if current == req.Commit {
		m.recordUpstream(ctx, dir, req)
		return nil
	}
	if current != req.ExpectedUpstream {
		return fmt.Errorf("%w: %s is at %q, expected %q", ErrSendUpstreamMoved, req.Branch, current, req.ExpectedUpstream)
	}

	args, err := pushArgs(url, req.Branch, req.Commit)
	if err != nil {
		return err
	}
	stdout, stderr, err := m.push.run(ctx, o, args...)
	if err != nil {
		if errors.Is(err, ErrTimeout) || errors.Is(err, ErrSubcommandNotAllowed) || ctx.Err() != nil {
			return err
		}
		return classifyPush(stdout, stderr, err, token)
	}
	m.recordUpstream(ctx, dir, req)
	return nil
}

// checkBranchHolds returns ErrSendBranchMoved unless req.Commit is Weaver's
// branch tip or an ancestor of it.
func (m *Mirror) checkBranchHolds(ctx context.Context, dir string, req SendRequest) error {
	tip, err := m.readRef(ctx, dir, localHeadsPrefix+req.Branch)
	if err != nil {
		return err
	}
	if tip == "" {
		return fmt.Errorf("%w: Weaver has no branch %s", ErrSendBranchMoved, req.Branch)
	}
	if tip == req.Commit {
		return nil
	}
	have, err := m.readRef(ctx, dir, req.Commit+"^{commit}")
	if err != nil {
		return err
	}
	if have == "" {
		return fmt.Errorf("%w: the mirror no longer holds %s", ErrSendBranchMoved, req.Commit)
	}
	ok, err := m.isAncestor(ctx, dir, req.Commit, tip)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%w: %s is no longer on %s", ErrSendBranchMoved, req.Commit, req.Branch)
	}
	return nil
}

// remoteTarget reads the mirror's effective upstream URL (after any
// insteadOf, as fetchRefs reads it), checks its host and returns the options,
// token and pinned address, later calls to it use.
func (m *Mirror) remoteTarget(ctx context.Context, dir, token string) (string, runOpts, error) {
	out, err := m.r.run(ctx, runOpts{dir: dir}, "ls-remote", "--get-url", "origin")
	if err != nil {
		return "", runOpts{}, fmt.Errorf("reading mirror url: %w", err)
	}
	url := strings.TrimSpace(out)
	if err := m.checkNoRewrite(ctx, dir, url); err != nil {
		return "", runOpts{}, err
	}
	pin := ""
	if !(m.r.allowFile && strings.HasPrefix(url, "file://")) {
		if pin, err = m.hostCheck(ctx, url, m.resolve); err != nil {
			return "", runOpts{}, err
		}
	}
	return url, runOpts{dir: dir, token: token, pin: pin}, nil
}

// checkNoRewrite refuses a send whose push could connect to a host other than
// the one checked and pinned. git rewrites a URL through config files, which
// include an operator's /etc/gitconfig (E2E's insteadOf), in three ways the
// check on url would miss: a url.<base>.pushInsteadOf rule rewrites the URL
// handed to git push, an insteadOf rule applies again to url, which is
// already the result of one rewrite, and remote.<url>.pushurl, read because
// git treats a URL as a remote named by it, replaces it. All come back as
// ErrHostBlocked, before anything connects.
func (m *Mirror) checkNoRewrite(ctx context.Context, dir, url string) error {
	if url == "" || url[0] == '-' {
		return fmt.Errorf("refusing to push to %q", url)
	}
	// --get-regexp matches the key with its section and variable names
	// lowercased (a subsection keeps its case), so pushinsteadof finds
	// pushInsteadOf in any spelling.
	out, err := m.r.run(ctx, runOpts{dir: dir}, "config", "--get-regexp", `^url\..*\.pushinsteadof$`)
	switch {
	case err == nil && strings.TrimSpace(out) != "":
		return fmt.Errorf("%w: push URL rewriting (pushInsteadOf) is configured", ErrHostBlocked)
	case err != nil && exitCode(err) != 1:
		return fmt.Errorf("reading pushInsteadOf rules: %w", err)
	}
	// git reads remote.<name>.* for a URL given as the remote, with the URL as
	// the name: its pushurl would send the push elsewhere, its receivepack
	// would start another program. Section and variable names come back
	// lowercased, a subsection as written.
	keys, err := m.r.run(ctx, runOpts{dir: dir}, "config", "--name-only", "--get-regexp", `^remote\.`)
	if err != nil && exitCode(err) != 1 {
		return fmt.Errorf("reading remote settings: %w", err)
	}
	for _, key := range strings.Split(keys, "\n") {
		if strings.HasPrefix(strings.TrimSpace(key), "remote."+url+".") {
			return fmt.Errorf("%w: the upstream URL has remote settings of its own (remote.<url>.*)", ErrHostBlocked)
		}
	}
	again, err := m.r.run(ctx, runOpts{dir: dir}, "ls-remote", "--get-url", url)
	if err != nil {
		return fmt.Errorf("reading the upstream URL again: %w", err)
	}
	if strings.TrimSpace(again) != url {
		return fmt.Errorf("%w: the upstream URL rewrites again", ErrHostBlocked)
	}
	return nil
}

// upstreamTip asks the upstream where branch is now, "" when it has none.
func (m *Mirror) upstreamTip(ctx context.Context, o runOpts, url, branch string) (string, error) {
	if url == "" || url[0] == '-' {
		return "", fmt.Errorf("refusing to ask %q", url)
	}
	ref := localHeadsPrefix + branch
	out, err := m.r.run(ctx, o, "ls-remote", url, ref)
	if err != nil {
		return "", fmt.Errorf("asking upstream where %s is: %w", branch, err)
	}
	for _, line := range strings.Split(out, "\n") {
		oid, name, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if ok && name == ref {
			return oid, nil
		}
	}
	return "", nil
}

// recordUpstream makes refs/upstream/heads/<branch> say what the upstream now
// holds, naming the value it held when the send was confirmed. A lost race
// (a sync wrote it first) is no failure: the sync's fetch writes the truth.
func (m *Mirror) recordUpstream(ctx context.Context, dir string, req SendRequest) {
	old := req.ExpectedUpstream
	if old == "" {
		old = strings.Repeat("0", len(req.Commit))
	}
	_, err := m.r.run(ctx, runOpts{dir: dir}, "update-ref", upstreamHeadsPrefix+req.Branch, req.Commit, old)
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Str("branch", req.Branch).Msg("mirror send: could not record the upstream's new tip; the next sync writes it")
	}
}

// classifyPush says why a git push failed, from its porcelain stdout, its
// stderr and the process error; token is scrubbed from every text it keeps. The
// result is ErrSendUpstreamMoved for git's own refusal of a non-fast-forward,
// a *SendRejectedError when the upstream took the connection and refused the
// ref, ErrSendNoWriteAccess for a credential that cannot push, vcs.ErrNotFound
// for a missing repository, and otherwise a plain error.
func classifyPush(stdout, stderr string, runErr error, token string) error {
	stdout, stderr = scrub(stdout, token), scrub(stderr, token)
	for _, line := range strings.Split(stdout, "\n") {
		if !strings.HasPrefix(line, "!") {
			continue
		}
		lower := strings.ToLower(line)
		switch {
		case strings.Contains(lower, "[rejected]") &&
			(strings.Contains(lower, "(fetch first)") || strings.Contains(lower, "(non-fast-forward)")):
			return fmt.Errorf("%w: git refused the push", ErrSendUpstreamMoved)
		case strings.Contains(lower, "[remote rejected]"), strings.Contains(lower, "[remote failure]"):
			all := strings.ToLower(stdout + "\n" + stderr)
			return &SendRejectedError{
				Protected: strings.Contains(all, "gh006") || strings.Contains(all, "protected branch"),
				Detail:    sendDetail(stderr, token),
			}
		}
	}
	lower := strings.ToLower(stderr)
	if strings.Contains(lower, "returned error: 403") ||
		strings.Contains(lower, "returned error: 401") ||
		strings.Contains(lower, "authentication failed") ||
		strings.Contains(lower, "could not read username") ||
		(strings.Contains(lower, "permission to ") && strings.Contains(lower, " denied to ")) {
		return fmt.Errorf("%w: %s", ErrSendNoWriteAccess, plainText(stderr))
	}
	if errors.Is(classify(lower), vcs.ErrNotFound) {
		return fmt.Errorf("git push: %w: %s", vcs.ErrNotFound, plainText(stderr))
	}
	return fmt.Errorf("git push: %w: %s", runErr, plainText(stderr))
}

// sendDetail returns the upstream's "remote:" lines from git's stderr, joined
// by spaces without the prefix, scrubbed of token, without control characters,
// at most MaxSendDetail characters.
func sendDetail(stderr, token string) string {
	stderr = scrub(stderr, token)
	var lines []string
	for _, line := range strings.FieldsFunc(stderr, func(r rune) bool { return r == '\n' || r == '\r' }) {
		rest, ok := strings.CutPrefix(strings.TrimSpace(line), "remote:")
		if !ok {
			continue
		}
		if rest = strings.TrimSpace(stripControl(rest)); rest != "" {
			lines = append(lines, rest)
		}
	}
	return truncateRunes(strings.Join(lines, " "), MaxSendDetail)
}

// plainText makes git's stderr one short line for an error message.
func plainText(s string) string {
	s = strings.Join(strings.FieldsFunc(s, func(r rune) bool { return r == '\n' || r == '\r' }), " ")
	return truncateRunes(strings.TrimSpace(stripControl(s)), 1000)
}

// stripControl drops control characters and bytes that are not UTF-8.
func stripControl(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == unicode.ReplacementChar {
			return -1
		}
		return r
	}, s)
}

func truncateRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return strings.TrimSpace(string(r[:n]))
	}
	return s
}
