package gitmirror

import (
	"context"
	"encoding/base64"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aidan-bailey/weaver/internal/vcs"
)

const sendHex = "0123456789abcdef0123456789abcdef01234567"

func TestPushRunner_RejectsEverythingButPush(t *testing.T) {
	// A git path that does not exist proves no process is started: the
	// allow-list refuses before exec.
	r := pushRunner{base: runner{gitPath: "/nonexistent/git"}}
	for _, sub := range []string{"fetch", "send-pack", "receive-pack", "remote", "config", "update-ref", "ls-remote", ""} {
		_, _, err := r.run(context.Background(), runOpts{}, sub, "origin")
		if !errors.Is(err, ErrSubcommandNotAllowed) {
			t.Errorf("run(%q) error = %v, want ErrSubcommandNotAllowed", sub, err)
		}
	}
	if _, _, err := r.run(context.Background(), runOpts{}); !errors.Is(err, ErrSubcommandNotAllowed) {
		t.Errorf("run() with no args error = %v, want ErrSubcommandNotAllowed", err)
	}
	if len(pushAllowed) != 1 || !pushAllowed["push"] {
		t.Errorf("pushAllowed = %v, want exactly push", pushAllowed)
	}
}

func TestPushRunner_RefusesPushWithOtherArguments(t *testing.T) {
	// Behind the subcommand list, run starts only the one argv pushArgs
	// builds.
	r := pushRunner{base: runner{gitPath: "/nonexistent/git"}}
	refspec := sendHex + ":refs/heads/main"
	for _, args := range [][]string{
		{"push"},
		{"push", "--porcelain", "file:///u.git"},
		{"push", "--force", "file:///u.git", refspec},
		{"push", "--porcelain", "--force", "file:///u.git", refspec},
		{"push", "--porcelain", "file:///u.git", "+" + refspec},
		{"push", "--porcelain", "file:///u.git", refspec, "--delete"},
		{"push", "--porcelain", "file:///u.git", sendHex + ":refs/tags/v1"},
		{"push", "--porcelain", "--mirror", refspec},
		{"push", "--porcelain", "file:///u.git", "HEAD:refs/heads/main"},
	} {
		_, _, err := r.run(context.Background(), runOpts{}, args...)
		if !errors.Is(err, ErrSubcommandNotAllowed) {
			t.Errorf("run(%q) error = %v, want ErrSubcommandNotAllowed", args, err)
		}
	}
	// The valid shape gets as far as starting git, which does not exist.
	args, err := pushArgs("file:///u.git", "main", sendHex)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.run(context.Background(), runOpts{}, args...); errors.Is(err, ErrSubcommandNotAllowed) {
		t.Errorf("run(pushArgs) error = %v, want it to pass the allow-list", err)
	}
}

func TestPushArgs(t *testing.T) {
	got, err := pushArgs("file:///u.git", "main", sendHex)
	if err != nil {
		t.Fatalf("pushArgs: %v", err)
	}
	want := []string{"push", "--porcelain", "file:///u.git", sendHex + ":refs/heads/main"}
	if strings.Join(got, "\x00") != strings.Join(want, "\x00") {
		t.Errorf("pushArgs = %q, want %q", got, want)
	}
	if got, err := pushArgs("file:///u.git", "feature/retry-floor", sendHex); err != nil || got[3] != sendHex+":refs/heads/feature/retry-floor" {
		t.Errorf("pushArgs(feature/retry-floor) = %q, %v", got, err)
	}
	sha256 := strings.Repeat("ab", 32)
	if _, err := pushArgs("file:///u.git", "main", sha256); err != nil {
		t.Errorf("pushArgs with a 64-digit ID: %v", err)
	}

	for _, branch := range []string{"+main", "main:refs/tags/x", "-f", "a b", "", "--delete", "refs/../x", "a\nb", "x:y"} {
		if _, err := pushArgs("file:///u.git", branch, sendHex); !errors.Is(err, ErrInvalidRef) {
			t.Errorf("pushArgs(branch %q) error = %v, want ErrInvalidRef", branch, err)
		}
	}
	for _, commit := range []string{"abc123", "HEAD", sendHex + " ", "+" + sendHex, "", strings.ToUpper(sendHex), sendHex + ":refs/tags/x", "main"} {
		if _, err := pushArgs("file:///u.git", "main", commit); !errors.Is(err, ErrInvalidRef) {
			t.Errorf("pushArgs(commit %q) error = %v, want ErrInvalidRef", commit, err)
		}
	}
	for _, url := range []string{"", "-oProxyCommand=x", "--upload-pack=x", "file:///u\n.git"} {
		if _, err := pushArgs(url, "main", sendHex); err == nil {
			t.Errorf("pushArgs(url %q) = nil error, want a refusal", url)
		}
	}

	for _, branch := range []string{"main", "feature/retry-floor", "release-1.2"} {
		args, err := pushArgs("https://example.com/o/r.git", branch, sendHex)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range args {
			for _, bad := range []string{"--force", "--delete", "--mirror", "--all", "--tags", "--prune", "--follow-tags", "-f", "+"} {
				if strings.HasPrefix(a, bad) {
					t.Errorf("pushArgs(%q) holds %q, which starts with %q", branch, a, bad)
				}
			}
		}
		if strings.Contains(args[3], "+") && !strings.Contains(branch, "+") {
			t.Errorf("refspec %q holds a +", args[3])
		}
	}
}

// sendFixture is an upstream (bare, so it takes a push to any branch), a
// mirror of it that has been through one sync, and a working copy of the
// mirror to commit from.
type sendFixture struct {
	t     *testing.T
	up    string // the bare upstream
	m     *Mirror
	dir   string // the mirror
	clone string // Weaver's clone of the mirror
	a     string // main's tip in both at the start
	log   string // every git argv the mirror ran
}

func newSendFixture(t *testing.T) *sendFixture {
	t.Helper()
	work := newUpstream(t)
	up := filepath.Join(t.TempDir(), "up.git")
	gitT(t, work, "clone", "--quiet", "--bare", fileURL(work), up)
	// A wrapper that records every argv before running the real git, so a
	// test can tell what did and did not start.
	log := filepath.Join(t.TempDir(), "argv")
	git := fakeGit(t, `echo "$*" >> `+log+"\nexec git \"$@\"")
	dir := mirrorDir(t)
	m := New(Options{AllowFileProtocol: true, GitPath: git})
	if err := m.Ensure(context.Background(), dir, fileURL(up)); err != nil {
		t.Fatal(err)
	}
	fetchT(t, m, dir)
	f := &sendFixture{t: t, up: up, m: m, dir: dir, a: refT(t, dir, "refs/heads/main"), log: log}
	f.clone = weaverCloneT(t, dir)
	return f
}

// commit makes a commit on Weaver's branch, off from, pushes it to the mirror
// (forced) and returns its ID.
func (f *sendFixture) commit(branch, from string) string {
	f.t.Helper()
	return weaverCommitT(f.t, f.dir, f.clone, branch, from)
}

// upstreamAt moves the upstream's branch to commit, which the clone holds.
func (f *sendFixture) upstreamAt(branch, commit string) {
	f.t.Helper()
	gitT(f.t, f.clone, "push", "--quiet", "--force", fileURL(f.up), commit+":refs/heads/"+branch)
}

// upstreamCommit makes a commit on the upstream's branch from outside Weaver.
func (f *sendFixture) upstreamCommit(branch, from string) string {
	f.t.Helper()
	c := f.t.TempDir()
	gitT(f.t, c, "clone", "--quiet", fileURL(f.up), ".")
	gitT(f.t, c, "checkout", "--quiet", "-B", branch, from)
	gitT(f.t, c, "commit", "--allow-empty", "--quiet", "-m", "upstream on "+branch)
	gitT(f.t, c, "push", "--quiet", "--force", fileURL(f.up), branch)
	return gitT(f.t, c, "rev-parse", "HEAD")
}

func (f *sendFixture) send(req SendRequest) error {
	f.t.Helper()
	return f.m.Send(context.Background(), f.dir, "", req)
}

// pushes counts the git push processes the mirror started.
func (f *sendFixture) pushes() int {
	b, _ := os.ReadFile(f.log)
	n := 0
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "push ") {
			n++
		}
	}
	return n
}

func (f *sendFixture) wantUpstream(branch, want string) {
	f.t.Helper()
	if got := refT(f.t, f.up, "refs/heads/"+branch); got != want {
		f.t.Errorf("upstream %s = %q, want %q", branch, got, want)
	}
}

func TestSend_FastForward(t *testing.T) {
	f := newSendFixture(t)
	c := f.commit("main", f.a)
	if err := f.send(SendRequest{Branch: "main", Commit: c, ExpectedUpstream: f.a}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	f.wantUpstream("main", c)
	if got := refT(t, f.dir, "refs/upstream/heads/main"); got != c {
		t.Errorf("refs/upstream/heads/main = %q, want %q", got, c)
	}
	if got := refT(t, f.dir, "refs/heads/main"); got != c {
		t.Errorf("refs/heads/main = %q, want %q: a send does not move Weaver's branch", got, c)
	}
	if got := gitT(t, f.dir, "config", "remote.origin.pushurl"); got != pushURL {
		t.Errorf("remote.origin.pushurl = %q, want %q", got, pushURL)
	}
	if f.pushes() != 1 {
		t.Errorf("pushes = %d, want 1", f.pushes())
	}
}

func TestSend_NewBranch(t *testing.T) {
	f := newSendFixture(t)
	c := f.commit("topic", f.a)
	f.wantUpstream("topic", "")
	if err := f.send(SendRequest{Branch: "topic", Commit: c}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	f.wantUpstream("topic", c)
	if got := refT(t, f.dir, "refs/upstream/heads/topic"); got != c {
		t.Errorf("refs/upstream/heads/topic = %q, want %q", got, c)
	}
}

func TestSend_SendsTheCommitNotTheBranch(t *testing.T) {
	f := newSendFixture(t)
	c := f.commit("main", f.a)
	d := f.commit("main", c) // Weaver's branch moved on after the press
	if err := f.send(SendRequest{Branch: "main", Commit: c, ExpectedUpstream: f.a}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	f.wantUpstream("main", c)
	if got := refT(t, f.dir, "refs/heads/main"); got != d {
		t.Errorf("refs/heads/main = %q, want %q", got, d)
	}
}

func TestSend_BranchRewound(t *testing.T) {
	f := newSendFixture(t)
	c := f.commit("main", f.a)
	gitT(t, f.dir, "update-ref", "refs/heads/main", f.a) // rewound: C is no longer on the branch
	err := f.send(SendRequest{Branch: "main", Commit: c, ExpectedUpstream: f.a})
	if !errors.Is(err, ErrSendBranchMoved) {
		t.Fatalf("Send error = %v, want ErrSendBranchMoved", err)
	}
	f.wantUpstream("main", f.a)
	if f.pushes() != 0 {
		t.Errorf("pushes = %d, want none", f.pushes())
	}

	// A branch Weaver no longer has, and a commit the mirror does not hold.
	gitT(t, f.dir, "update-ref", "-d", "refs/heads/main")
	if err := f.send(SendRequest{Branch: "main", Commit: c, ExpectedUpstream: f.a}); !errors.Is(err, ErrSendBranchMoved) {
		t.Errorf("Send with the branch deleted: error = %v, want ErrSendBranchMoved", err)
	}
	if err := f.send(SendRequest{Branch: "main", Commit: sendHex, ExpectedUpstream: f.a}); !errors.Is(err, ErrSendBranchMoved) {
		t.Errorf("Send with an unknown commit: error = %v, want ErrSendBranchMoved", err)
	}
	if f.pushes() != 0 {
		t.Errorf("pushes = %d, want none", f.pushes())
	}
}

func TestSend_UpstreamMoved(t *testing.T) {
	t.Run("moved to a commit the push would fast-forward", func(t *testing.T) {
		f := newSendFixture(t)
		b := f.commit("main", f.a)
		c := f.commit("main", b)
		f.upstreamAt("main", b) // Weaver's chain is A, B, C: C would fast-forward B
		err := f.send(SendRequest{Branch: "main", Commit: c, ExpectedUpstream: f.a})
		if !errors.Is(err, ErrSendUpstreamMoved) {
			t.Fatalf("Send error = %v, want ErrSendUpstreamMoved", err)
		}
		f.wantUpstream("main", b)
		if f.pushes() != 0 {
			t.Errorf("pushes = %d, want none: the check is Weaver's own, before git", f.pushes())
		}
	})
	t.Run("moved to a commit Weaver lacks", func(t *testing.T) {
		f := newSendFixture(t)
		c := f.commit("main", f.a)
		x := f.upstreamCommit("main", f.a)
		err := f.send(SendRequest{Branch: "main", Commit: c, ExpectedUpstream: f.a})
		if !errors.Is(err, ErrSendUpstreamMoved) {
			t.Fatalf("Send error = %v, want ErrSendUpstreamMoved", err)
		}
		f.wantUpstream("main", x)
	})
	t.Run("expected none but the branch exists", func(t *testing.T) {
		f := newSendFixture(t)
		feature := refT(t, f.dir, "refs/heads/feature")
		c := f.commit("feature", feature)
		err := f.send(SendRequest{Branch: "feature", Commit: c})
		if !errors.Is(err, ErrSendUpstreamMoved) {
			t.Fatalf("Send error = %v, want ErrSendUpstreamMoved", err)
		}
		f.wantUpstream("feature", feature)
	})
	t.Run("expected a tip but the branch is gone", func(t *testing.T) {
		f := newSendFixture(t)
		c := f.commit("topic", f.a)
		err := f.send(SendRequest{Branch: "topic", Commit: c, ExpectedUpstream: f.a})
		if !errors.Is(err, ErrSendUpstreamMoved) {
			t.Fatalf("Send error = %v, want ErrSendUpstreamMoved", err)
		}
		f.wantUpstream("topic", "")
	})
}

func TestSend_AlreadyThere(t *testing.T) {
	f := newSendFixture(t)
	c := f.commit("main", f.a)
	f.upstreamAt("main", c) // a worker that died after its push, or a push by hand
	if err := f.send(SendRequest{Branch: "main", Commit: c, ExpectedUpstream: f.a}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if f.pushes() != 0 {
		t.Errorf("pushes = %d, want none", f.pushes())
	}
	f.wantUpstream("main", c)
	if got := refT(t, f.dir, "refs/upstream/heads/main"); got != c {
		t.Errorf("refs/upstream/heads/main = %q, want %q", got, c)
	}
	// Sent again after the copy already says so: still nil.
	if err := f.send(SendRequest{Branch: "main", Commit: c, ExpectedUpstream: f.a}); err != nil {
		t.Errorf("second Send: %v", err)
	}
}

func TestSend_Diverged(t *testing.T) {
	f := newSendFixture(t)
	x := f.upstreamCommit("main", f.a)
	fetchT(t, f.m, f.dir) // Weaver's main follows upstream to X
	c := f.commit("main", f.a)
	err := f.send(SendRequest{Branch: "main", Commit: c, ExpectedUpstream: x})
	if !errors.Is(err, ErrSendUpstreamMoved) {
		t.Fatalf("Send error = %v, want ErrSendUpstreamMoved", err)
	}
	if f.pushes() != 1 {
		t.Errorf("pushes = %d, want 1: git itself refused it", f.pushes())
	}
	f.wantUpstream("main", x)
	if got := refT(t, f.dir, "refs/upstream/heads/main"); got != x {
		t.Errorf("refs/upstream/heads/main = %q, want %q (unchanged)", got, x)
	}
}

func TestSend_Rejected(t *testing.T) {
	// A non-bare upstream with main checked out: git answers
	// "[remote rejected] ... (branch is currently checked out)".
	up := newUpstream(t)
	dir := mirrorDir(t)
	m := testMirror()
	if err := m.Ensure(context.Background(), dir, fileURL(up)); err != nil {
		t.Fatal(err)
	}
	fetchT(t, m, dir)
	a := refT(t, dir, "refs/heads/main")
	c := weaverCommitT(t, dir, weaverCloneT(t, dir), "main", a)
	err := m.Send(context.Background(), dir, "", SendRequest{Branch: "main", Commit: c, ExpectedUpstream: a})
	var rej *SendRejectedError
	if !errors.As(err, &rej) {
		t.Fatalf("Send error = %v, want *SendRejectedError", err)
	}
	if rej.Protected {
		t.Error("Protected = true, want false")
	}
	if !strings.Contains(rej.Detail, "refusing to update checked out branch") {
		t.Errorf("Detail = %q, want it to hold the upstream's reason", rej.Detail)
	}
	if got := refT(t, up, "refs/heads/main"); got != a {
		t.Errorf("upstream main = %q, want %q (unchanged)", got, a)
	}
	if got := refT(t, dir, "refs/upstream/heads/main"); got != a {
		t.Errorf("refs/upstream/heads/main = %q, want %q (unchanged)", got, a)
	}
}

func TestSendDetail(t *testing.T) {
	const token = "s3cr3t-token"
	basic := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + token))
	bare := base64.StdEncoding.EncodeToString([]byte(token))
	stderr := strings.Join([]string{
		"Enumerating objects: 5, done.",
		"remote: Resolving deltas: 100% (1/1), completed with 1 local object.",
		"remote: error: GH006: Protected branch update failed for refs/heads/main.",
		"remote: error: Changes must be made through a pull request.",
		"remote:",
		"remote: leaked " + token + " and " + basic + " and " + bare,
		"remote: a\x1b[31mred\x1b[0m line\r",
		"To https://example.com/o/r.git",
		" ! [remote rejected] abc:refs/heads/main (protected branch hook declined)",
		"error: failed to push some refs to 'https://example.com/o/r.git'",
	}, "\n")
	got := sendDetail(stderr, token)
	for _, want := range []string{
		"error: GH006: Protected branch update failed for refs/heads/main.",
		"error: Changes must be made through a pull request.",
		"Resolving deltas",
		"a[31mred[0m line",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("sendDetail = %q, want it to hold %q", got, want)
		}
	}
	for _, bad := range []string{"remote:", "Enumerating", "To https", "error: failed to push", token, basic, bare, "\x1b", "\r", "\n"} {
		if strings.Contains(got, bad) {
			t.Errorf("sendDetail = %q, must not hold %q", got, bad)
		}
	}
	if !strings.Contains(got, "***") {
		t.Errorf("sendDetail = %q, want the token replaced with ***", got)
	}

	long := "remote: " + strings.Repeat("é", 2000)
	got = sendDetail(long, "")
	if n := len([]rune(got)); n != MaxSendDetail {
		t.Errorf("long detail has %d characters, want %d", n, MaxSendDetail)
	}
	if got := sendDetail("fatal: nothing from the remote here", ""); got != "" {
		t.Errorf("sendDetail with no remote lines = %q, want empty", got)
	}
}

func TestSend_HostBlocked(t *testing.T) {
	f := newSendFixture(t)
	c := f.commit("main", f.a)
	// An https upstream, so the host check applies; the host is refused
	// before git connects.
	gitT(t, f.dir, "config", "remote.origin.url", "https://blocked.example.com/o/r.git")
	f.m.hostCheck = func(context.Context, string, Resolver) (string, error) { return "", ErrHostBlocked }
	err := f.send(SendRequest{Branch: "main", Commit: c, ExpectedUpstream: f.a})
	if !errors.Is(err, ErrHostBlocked) {
		t.Fatalf("Send error = %v, want ErrHostBlocked", err)
	}
	if f.pushes() != 0 {
		t.Errorf("pushes = %d, want none", f.pushes())
	}
	b, _ := os.ReadFile(f.log)
	if strings.Contains(string(b), "blocked.example.com/o/r.git refs/heads/main") {
		t.Errorf("git was asked about the blocked host:\n%s", b)
	}
	f.wantUpstream("main", f.a)
}

// secondUpstream is a bare copy of the fixture's upstream: where a rewritten
// push would go.
func (f *sendFixture) secondUpstream() string {
	f.t.Helper()
	second := filepath.Join(f.t.TempDir(), "second.git")
	gitT(f.t, f.up, "clone", "--quiet", "--bare", fileURL(f.up), second)
	return second
}

func TestSend_PushInsteadOfIsRefused(t *testing.T) {
	f := newSendFixture(t)
	c := f.commit("main", f.a)
	second := f.secondUpstream()
	// git reads the variable name in any case, so the check must too.
	gitT(t, f.dir, "config", "url."+fileURL(second)+".PushInsteadOf", fileURL(f.up))
	err := f.send(SendRequest{Branch: "main", Commit: c, ExpectedUpstream: f.a})
	if !errors.Is(err, ErrHostBlocked) {
		t.Fatalf("Send error = %v, want ErrHostBlocked", err)
	}
	if !strings.Contains(err.Error(), "pushInsteadOf") {
		t.Errorf("error = %v, want it to say why", err)
	}
	if f.pushes() != 0 {
		t.Errorf("pushes = %d, want none", f.pushes())
	}
	f.wantUpstream("main", f.a)
	if got := refT(t, second, "refs/heads/main"); got != f.a {
		t.Errorf("second upstream main = %q, want %q (unchanged)", got, f.a)
	}
}

func TestSend_UnstableRewriteIsRefused(t *testing.T) {
	f := newSendFixture(t)
	c := f.commit("main", f.a)
	second, third := f.secondUpstream(), f.secondUpstream()
	// up -> second, and second -> third: the effective URL (second) rewrites
	// again, so a push to it would connect to third.
	gitT(t, f.dir, "config", "url."+fileURL(second)+".insteadOf", fileURL(f.up))
	gitT(t, f.dir, "config", "url."+fileURL(third)+".insteadOf", fileURL(second))
	err := f.send(SendRequest{Branch: "main", Commit: c, ExpectedUpstream: f.a})
	if !errors.Is(err, ErrHostBlocked) {
		t.Fatalf("Send error = %v, want ErrHostBlocked", err)
	}
	if !strings.Contains(err.Error(), "rewrites again") {
		t.Errorf("error = %v, want it to say why", err)
	}
	if f.pushes() != 0 {
		t.Errorf("pushes = %d, want none", f.pushes())
	}
	for name, dir := range map[string]string{"upstream": f.up, "second": second, "third": third} {
		if got := refT(t, dir, "refs/heads/main"); got != f.a {
			t.Errorf("%s main = %q, want %q (unchanged)", name, got, f.a)
		}
	}
}

func TestSend_RemoteSettingsOfTheURLAreRefused(t *testing.T) {
	// git reads remote.<url>.pushurl for a push to that URL, which would
	// connect to a host nobody checked.
	f := newSendFixture(t)
	c := f.commit("main", f.a)
	second := f.secondUpstream()
	gitT(t, f.dir, "config", "remote."+fileURL(f.up)+".pushurl", fileURL(second))
	err := f.send(SendRequest{Branch: "main", Commit: c, ExpectedUpstream: f.a})
	if !errors.Is(err, ErrHostBlocked) {
		t.Fatalf("Send error = %v, want ErrHostBlocked", err)
	}
	if f.pushes() != 0 {
		t.Errorf("pushes = %d, want none", f.pushes())
	}
	f.wantUpstream("main", f.a)
	if got := refT(t, second, "refs/heads/main"); got != f.a {
		t.Errorf("second upstream main = %q, want %q (unchanged)", got, f.a)
	}
}

func TestSend_ConfigCannotWidenThePush(t *testing.T) {
	// Each of these, set in the mirror's own config (an operator's
	// /etc/gitconfig reads the same), would add to the one pushed ref: the
	// annotated tag on Commit, a push option, a signature. The file:// server
	// refuses the last two outright, so a push that is not pinned fails here.
	f := newSendFixture(t)
	c := f.commit("main", f.a)
	gitT(t, f.clone, "tag", "-a", "-m", "release", "v-send", c)
	gitT(t, f.clone, "push", "--quiet", fileURL(f.dir), "refs/tags/v-send")
	for k, v := range map[string]string{
		"push.followTags":        "true",
		"push.pushOption":        "x=1",
		"push.gpgSign":           "true",
		"push.recurseSubmodules": "on-demand",
		"remote.origin.push":     "refs/tags/*",
		"remote.origin.mirror":   "true",
		"remote.pushDefault":     "origin",
		"push.default":           "matching",
	} {
		gitT(t, f.dir, "config", k, v)
	}
	if got := refT(t, f.dir, "refs/tags/v-send"); got == "" {
		t.Fatal("setup: the mirror has no tag on the commit")
	}
	if err := f.send(SendRequest{Branch: "main", Commit: c, ExpectedUpstream: f.a}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	f.wantUpstream("main", c)
	if got := gitT(t, f.up, "for-each-ref", "--format=%(refname)", "refs/tags"); strings.Contains(got, "v-send") {
		t.Errorf("upstream tags = %q, want no v-send: a send never pushes a tag", got)
	}
	if got := gitT(t, f.up, "for-each-ref", "--format=%(refname)", "refs/heads"); strings.Count(got, "\n") != 1 {
		t.Errorf("upstream branches = %q, want main and feature only", got)
	}
}

func TestSend_TokenFormsNeverInErrorOrDetail(t *testing.T) {
	// A token with characters that change under base64 and percent-encoding.
	const token = "s3cr3t/to+ken?"
	forms := []string{token, basicAuth(token), base64.StdEncoding.EncodeToString([]byte(token)), url.QueryEscape(token)}
	leak := strings.Join(forms, " | ")
	check := func(t *testing.T, err error) {
		t.Helper()
		if err == nil {
			t.Fatal("Send: want an error")
		}
		texts := []string{err.Error()}
		var rej *SendRejectedError
		if errors.As(err, &rej) {
			texts = append(texts, rej.Detail)
		}
		for _, text := range texts {
			for _, form := range forms {
				if strings.Contains(text, form) {
					t.Errorf("%q leaks %q", text, form)
				}
			}
		}
	}
	for name, body := range map[string]string{
		"a push that fails": `if [ "$1" = push ]; then echo "fatal: ` + leak + `" >&2; exit 128; fi`,
		"a push refused": `if [ "$1" = push ]; then printf '!\t%s:refs/heads/main\t[remote rejected] (hook declined)\n' ` + sendHex + `
  echo "remote: error: ` + leak + `" >&2; exit 1; fi`,
		"a push without access":    `if [ "$1" = push ]; then echo "fatal: unable to access: The requested URL returned error: 403 ` + leak + `" >&2; exit 128; fi`,
		"the read of the upstream": `if [ "$1" = ls-remote ] && [ "$2" != --get-url ] && [ "$2" != --symref ]; then echo "fatal: ` + leak + `" >&2; exit 128; fi`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newSendFixture(t)
			c := f.commit("main", f.a)
			git := fakeGit(t, body+"\nexec git \"$@\"")
			f.m.r.gitPath = git
			f.m.push.base.gitPath = git
			check(t, f.m.Send(context.Background(), f.dir, token, SendRequest{Branch: "main", Commit: c, ExpectedUpstream: f.a}))
		})
	}
}

func TestSend_SingleInsteadOfStillSends(t *testing.T) {
	f := newSendFixture(t)
	c := f.commit("main", f.a)
	gitT(t, f.dir, "config", "remote.origin.url", "weaver-alias://up")
	gitT(t, f.dir, "config", "url."+fileURL(f.up)+".insteadOf", "weaver-alias://up")
	if err := f.send(SendRequest{Branch: "main", Commit: c, ExpectedUpstream: f.a}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	f.wantUpstream("main", c)
}

func TestSend_TokenNeverInArgvOrError(t *testing.T) {
	const token = "s3cr3t-token"
	basic := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + token))
	f := newSendFixture(t)
	c := f.commit("main", f.a)
	rec := filepath.Join(t.TempDir(), "push-record")
	// The fake git runs everything but push for real, and fails a push after
	// recording, and echoing, its argv and environment.
	git := fakeGit(t, `if [ "$1" = push ]; then
  echo "ARGV: $*" >> `+rec+`
  env | sed 's/^/ENV: /' >> `+rec+`
  echo "fatal: argv $*" >&2
  env >&2
  exit 1
fi
exec git "$@"`)
	f.m.r.gitPath = git
	f.m.push.base.gitPath = git
	err := f.m.Send(context.Background(), f.dir, token, SendRequest{Branch: "main", Commit: c, ExpectedUpstream: f.a})
	if err == nil {
		t.Fatal("Send with a failing push: want an error")
	}
	if strings.Contains(err.Error(), token) || strings.Contains(err.Error(), basic) {
		t.Errorf("error leaks the token: %v", err)
	}
	var rej *SendRejectedError
	if errors.As(err, &rej) && (strings.Contains(rej.Detail, token) || strings.Contains(rej.Detail, basic)) {
		t.Errorf("detail leaks the token: %q", rej.Detail)
	}
	b, rerr := os.ReadFile(rec)
	if rerr != nil {
		t.Fatalf("the push never ran: %v", rerr)
	}
	var sawHeader, sawHooks bool
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "ARGV: ") && (strings.Contains(line, token) || strings.Contains(line, basic)) {
			t.Errorf("token in argv: %s", line)
		}
		if strings.HasPrefix(line, "ENV: GIT_CONFIG_VALUE_") && strings.HasSuffix(line, "Authorization: Basic "+basic) {
			sawHeader = true
		}
		if strings.HasPrefix(line, "ENV: GIT_CONFIG_VALUE_") && strings.HasSuffix(line, "=/dev/null") {
			sawHooks = true
		}
		if strings.HasPrefix(line, "ENV: ") && !strings.HasPrefix(line, "ENV: GIT_CONFIG_VALUE_") && strings.Contains(line, token) {
			t.Errorf("token in the environment outside GIT_CONFIG_VALUE_n: %s", line)
		}
	}
	if !sawHeader {
		t.Errorf("the token did not reach the push's http.extraHeader:\n%s", b)
	}
	if !sawHooks {
		t.Errorf("core.hooksPath=/dev/null did not reach the push:\n%s", b)
	}
	if !strings.Contains(string(b), "ARGV: push --porcelain file://"+f.up+" "+c+":refs/heads/main\n") {
		t.Errorf("push argv is not the one shape:\n%s", b)
	}
}

func TestClassifyPush(t *testing.T) {
	const token = "tok"
	runErr := errors.New("exit status 1")
	line := func(status string) string {
		return "To https://example.com/o/r.git\n!\t" + sendHex + ":refs/heads/main\t" + status + "\nDone\n"
	}
	tests := []struct {
		name           string
		stdout, stderr string
		check          func(t *testing.T, err error)
	}{
		{name: "fetch first", stdout: line("[rejected] (fetch first)"), check: wantIs(ErrSendUpstreamMoved)},
		{name: "non-fast-forward", stdout: line("[rejected] (non-fast-forward)"), check: wantIs(ErrSendUpstreamMoved)},
		{name: "protected branch hook", stdout: line("[remote rejected] (protected branch hook declined)"), check: wantRejected(true)},
		{
			name: "GH006 in stderr", stdout: line("[remote rejected] (hook declined)"),
			stderr: "remote: error: GH006: Protected branch update failed for refs/heads/main.\nremote: error: At least 1 approving review is required.",
			check:  wantRejected(true),
		},
		{
			name: "protected branch in stderr", stdout: line("[remote rejected] (hook declined)"),
			stderr: "remote: error: Cannot update a Protected Branch", check: wantRejected(true),
		},
		{
			name: "repository rule violations", stdout: line("[remote rejected] (push declined due to repository rule violations)"),
			stderr: "remote: error: GH013: Repository rule violations found for refs/heads/main.", check: wantRejected(false),
		},
		{name: "403", stderr: "fatal: unable to access 'https://example.com/o/r.git/': The requested URL returned error: 403", check: wantIs(ErrSendNoWriteAccess)},
		{name: "permission denied", stderr: "remote: Permission to o/r.git denied to x.\nfatal: unable to access", check: wantIs(ErrSendNoWriteAccess)},
		{name: "401", stderr: "remote: Invalid username or token.\nfatal: Authentication failed for 'https://example.com/o/r.git/'", check: wantIs(ErrSendNoWriteAccess)},
		{name: "no credential", stderr: "fatal: could not read Username for 'https://example.com': terminal prompts disabled", check: wantIs(ErrSendNoWriteAccess)},
		{name: "not found", stderr: "remote: Repository not found.\nfatal: repository 'https://example.com/o/r.git/' not found", check: wantIs(vcs.ErrNotFound)},
		{name: "anything else", stderr: "fatal: the remote end hung up unexpectedly", check: wantPlain},
		{name: "unknown rejection", stdout: line("[remote failure] (unpacker error)"), stderr: "remote: boom", check: wantRejected(false)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := classifyPush(tt.stdout, tt.stderr, runErr, token)
			if err == nil {
				t.Fatal("classifyPush = nil")
			}
			tt.check(t, err)
		})
	}

	t.Run("the token is scrubbed from a plain error", func(t *testing.T) {
		err := classifyPush("", "fatal: bad header "+token+" and "+basicAuth(token), runErr, token)
		if strings.Contains(err.Error(), token) || strings.Contains(err.Error(), basicAuth(token)) {
			t.Errorf("error leaks the token: %v", err)
		}
	})
}

func wantIs(target error) func(*testing.T, error) {
	return func(t *testing.T, err error) {
		t.Helper()
		if !errors.Is(err, target) {
			t.Errorf("error = %v, want %v", err, target)
		}
	}
}

func wantRejected(protected bool) func(*testing.T, error) {
	return func(t *testing.T, err error) {
		t.Helper()
		var rej *SendRejectedError
		if !errors.As(err, &rej) {
			t.Fatalf("error = %v, want *SendRejectedError", err)
		}
		if rej.Protected != protected {
			t.Errorf("Protected = %v, want %v", rej.Protected, protected)
		}
	}
}

func wantPlain(t *testing.T, err error) {
	t.Helper()
	var rej *SendRejectedError
	for _, target := range []error{ErrSendUpstreamMoved, ErrSendNoWriteAccess, ErrSendBranchMoved, vcs.ErrAuth, vcs.ErrNotFound} {
		if errors.Is(err, target) {
			t.Errorf("error = %v, want none of the named sentinels, got %v", err, target)
		}
	}
	if errors.As(err, &rej) {
		t.Errorf("error = %v, want not a *SendRejectedError", err)
	}
}
