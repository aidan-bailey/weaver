package gitmirror

import (
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aidan-bailey/weaver/internal/vcs"
)

func mirrorDir(t *testing.T) string { return filepath.Join(t.TempDir(), "mirrors", "repo.git") }

func TestEnsure_CreatesReadOnlyBareMirror(t *testing.T) {
	up := newUpstream(t)
	dir := mirrorDir(t)
	if err := testMirror().Ensure(context.Background(), dir, fileURL(up)); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if got := gitT(t, dir, "config", "core.bare"); got != "true" {
		t.Errorf("core.bare = %q, want true", got)
	}
	if got := gitT(t, dir, "config", "remote.origin.pushurl"); got != "no-push://weaver-mirror-is-read-only" {
		t.Errorf("pushurl = %q", got)
	}
	if got := gitT(t, dir, "config", "--get-all", "remote.origin.fetch"); got != strings.Join(fetchRefspecs, "\n") {
		t.Errorf("fetch refspecs = %q", got)
	}
	if out, _ := os.ReadFile(filepath.Join(dir, "config")); strings.Contains(string(out), "mirror = true") {
		t.Error("remote.origin.mirror is set")
	}
	entries, _ := os.ReadDir(filepath.Dir(dir))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".tmp-") {
			t.Errorf("temp dir %s left behind", e.Name())
		}
	}
	// Ensure on an existing mirror is a no-op.
	if err := testMirror().Ensure(context.Background(), dir, fileURL(up)); err != nil {
		t.Fatalf("second Ensure: %v", err)
	}
}

func TestEnsure_NewMirrorHasNewLayout(t *testing.T) {
	up := newUpstream(t)
	dir := mirrorDir(t)
	if err := testMirror().Ensure(context.Background(), dir, fileURL(up)); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if got := gitT(t, dir, "config", "--get-all", "remote.origin.fetch"); got != strings.Join(fetchRefspecs, "\n") {
		t.Errorf("fetch refspecs = %q, want %q", got, fetchRefspecs)
	}
	if !HasLayout(dir) {
		t.Error("HasLayout = false for a new mirror")
	}
	if got := gitT(t, dir, "config", "remote.origin.pushurl"); got != pushURL {
		t.Errorf("pushurl = %q, want %q", got, pushURL)
	}
}

// oldMirrorT builds a mirror the way the code before the fork layout did,
// holding up's branches and tags in refs/heads and refs/tags, without a
// layout file.
func oldMirrorT(t *testing.T, up string) string {
	t.Helper()
	dir := mirrorDir(t)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	gitT(t, dir, "init", "--bare", "--quiet")
	gitT(t, dir, "config", "remote.origin.url", fileURL(up))
	gitT(t, dir, "config", "remote.origin.fetch", oldHeadsRefspec)
	gitT(t, dir, "config", "--add", "remote.origin.fetch", "+refs/tags/*:refs/tags/*")
	gitT(t, dir, "config", "remote.origin.pushurl", pushURL)
	gitT(t, dir, "fetch", "--quiet", "origin")
	return dir
}

func setNewRefspecsT(t *testing.T, dir string) {
	t.Helper()
	gitT(t, dir, "config", "--replace-all", "remote.origin.fetch", fetchRefspecs[0])
	gitT(t, dir, "config", "--add", "remote.origin.fetch", fetchRefspecs[1])
}

func TestEnsure_ConvertsOldLayout(t *testing.T) {
	up := newUpstream(t)
	dir := oldMirrorT(t, up)
	if HasLayout(dir) {
		t.Fatal("old mirror already has a layout")
	}
	before := gitT(t, dir, "for-each-ref", "--format=%(refname) %(objectname)", "refs/heads")
	if err := testMirror().Ensure(context.Background(), dir, fileURL(up)); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	for _, b := range []string{"main", "feature"} {
		want := gitT(t, dir, "rev-parse", "refs/heads/"+b)
		for _, prefix := range []string{"refs/upstream/heads/", "refs/weaver/followed/"} {
			if got := gitT(t, dir, "rev-parse", prefix+b); got != want {
				t.Errorf("%s%s = %s, want %s", prefix, b, got, want)
			}
		}
	}
	if got := gitT(t, dir, "config", "--get-all", "remote.origin.fetch"); got != strings.Join(fetchRefspecs, "\n") {
		t.Errorf("fetch refspecs = %q", got)
	}
	if !HasLayout(dir) {
		t.Error("HasLayout = false after conversion")
	}
	if got := gitT(t, dir, "for-each-ref", "--format=%(refname) %(objectname)", "refs/heads"); got != before {
		t.Errorf("refs/heads changed: %q, was %q", got, before)
	}
}

func TestEnsure_FinishesConversionCutShort(t *testing.T) {
	tests := []struct {
		name string
		cut  func(t *testing.T, dir string) (moved string)
	}{
		{"nothing done", func(t *testing.T, dir string) string { return "" }},
		{"refs copied, old refspec", func(t *testing.T, dir string) string {
			for _, b := range []string{"main", "feature"} {
				gitT(t, dir, "update-ref", "refs/upstream/heads/"+b, gitT(t, dir, "rev-parse", "refs/heads/"+b))
			}
			return ""
		}},
		{"new refspecs, upstream ref moved, no layout file", func(t *testing.T, dir string) string {
			for _, b := range []string{"main", "feature"} {
				gitT(t, dir, "update-ref", "refs/upstream/heads/"+b, gitT(t, dir, "rev-parse", "refs/heads/"+b))
			}
			setNewRefspecsT(t, dir)
			moved := gitT(t, dir, "rev-parse", "refs/heads/main~1")
			gitT(t, dir, "update-ref", "refs/upstream/heads/main", moved)
			return moved
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			up := newUpstream(t)
			dir := oldMirrorT(t, up)
			moved := tt.cut(t, dir)
			if err := testMirror().Ensure(context.Background(), dir, fileURL(up)); err != nil {
				t.Fatalf("Ensure: %v", err)
			}
			if !HasLayout(dir) {
				t.Error("HasLayout = false")
			}
			if got := gitT(t, dir, "config", "--get-all", "remote.origin.fetch"); got != strings.Join(fetchRefspecs, "\n") {
				t.Errorf("fetch refspecs = %q", got)
			}
			if moved != "" {
				if got := gitT(t, dir, "rev-parse", "refs/upstream/heads/main"); got != moved {
					t.Errorf("refs/upstream/heads/main = %s, want %s kept (the copy step must be skipped)", got, moved)
				}
			}
		})
	}
}

func TestCheckLayout(t *testing.T) {
	tests := []struct {
		name      string
		content   *string // nil: no layout file
		converted bool
		unknown   bool
	}{
		{"absent", nil, false, false},
		{"version 2", ptr("2\n"), true, false},
		{"version 2 without a newline", ptr("2"), true, false},
		{"empty, as a write cut short leaves it", ptr(""), false, false},
		{"only whitespace", ptr(" \n"), false, false},
		{"a later version", ptr("3\n"), false, true},
		{"an earlier version", ptr("1\n"), false, true},
		{"text", ptr("two\n"), false, true},
		{"version 2 and more", ptr("2\n3\n"), false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if tt.content != nil {
				if err := os.WriteFile(filepath.Join(dir, LayoutFile), []byte(*tt.content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			converted, err := CheckLayout(dir)
			if converted != tt.converted || errors.Is(err, ErrUnknownLayout) != tt.unknown || (err != nil) != tt.unknown {
				t.Errorf("CheckLayout = %v, %v; want converted=%v, unknown version error=%v", converted, err, tt.converted, tt.unknown)
			}
			if got := HasLayout(dir); got != tt.converted {
				t.Errorf("HasLayout = %v, want %v: only version 2 is a converted mirror", got, tt.converted)
			}
		})
	}
}

func ptr(s string) *string { return &s }

func TestCheckLayout_UnreadableFileIsNotAnUnknownVersion(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, LayoutFile), 0o755); err != nil { // a directory cannot be read as a file
		t.Fatal(err)
	}
	converted, err := CheckLayout(dir)
	if converted || err == nil || errors.Is(err, ErrUnknownLayout) {
		t.Errorf("CheckLayout = %v, %v; want false and a read error that is not ErrUnknownLayout", converted, err)
	}
}

// A layout file this build cannot read means a newer Weaver converted the
// mirror: Ensure stops with a clear error instead of converting it back.
func TestEnsure_UnknownLayoutIsNotConverted(t *testing.T) {
	up := newUpstream(t)
	dir := oldMirrorT(t, up)
	before := gitT(t, dir, "config", "--get-all", "remote.origin.fetch")
	if err := os.WriteFile(filepath.Join(dir, LayoutFile), []byte("3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := testMirror().Ensure(context.Background(), dir, fileURL(up))
	if !errors.Is(err, ErrUnknownLayout) || !strings.Contains(err.Error(), `"3"`) {
		t.Fatalf("Ensure = %v, want ErrUnknownLayout naming the version", err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, LayoutFile)); string(b) != "3\n" {
		t.Errorf("layout file = %q, want 3 left as it was", b)
	}
	if got := gitT(t, dir, "config", "--get-all", "remote.origin.fetch"); got != before {
		t.Errorf("fetch refspecs = %q, want %q untouched", got, before)
	}
	if got := gitT(t, dir, "for-each-ref", "refs/upstream"); got != "" {
		t.Errorf("refs/upstream = %q, want none: nothing was converted", got)
	}
}

func TestEnsure_ConvertedMirrorIsLeftAlone(t *testing.T) {
	ctx := context.Background()
	up := newUpstream(t)
	dir := mirrorDir(t)
	m := testMirror()
	if err := m.Ensure(ctx, dir, fileURL(up)); err != nil {
		t.Fatal(err)
	}
	moved := gitT(t, up, "rev-parse", "main~1")
	gitT(t, dir, "fetch", "--quiet", "origin")
	gitT(t, dir, "update-ref", "refs/upstream/heads/main", moved)
	if err := m.Ensure(ctx, dir, fileURL(up)); err != nil {
		t.Fatalf("second Ensure: %v", err)
	}
	if got := gitT(t, dir, "rev-parse", "refs/upstream/heads/main"); got != moved {
		t.Errorf("refs/upstream/heads/main = %s, want %s untouched", got, moved)
	}
}

// The layout file is what says a mirror is converted. A converted mirror's
// refspecs already make a second conversion a no-op for its refs, so the state
// here is built to show it: the old fetch refspec, which conversion would
// answer by copying refs/heads/* into refs/upstream/heads/* and
// refs/weaver/followed/*, beside a layout file holding 2.
func TestEnsure_LayoutFileStopsAConversion(t *testing.T) {
	up := newUpstream(t)
	dir := oldMirrorT(t, up)
	if err := writeLayout(dir); err != nil {
		t.Fatal(err)
	}
	if err := testMirror().Ensure(context.Background(), dir, fileURL(up)); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	for _, ns := range []string{"refs/upstream", "refs/weaver"} {
		if got := gitT(t, dir, "for-each-ref", ns); got != "" {
			t.Errorf("%s holds %q after Ensure on a mirror with the layout file, want nothing: it converted again", ns, got)
		}
	}
	if got := gitT(t, dir, "config", "--get-all", "remote.origin.fetch"); !strings.Contains(got, oldHeadsRefspec) {
		t.Errorf("fetch refspecs = %q, want the old refspec left alone", got)
	}
}

func TestEnsure_UpdatesChangedURL(t *testing.T) {
	up, up2 := newUpstream(t), newUpstream(t)
	dir := mirrorDir(t)
	m := testMirror()
	if err := m.Ensure(context.Background(), dir, fileURL(up)); err != nil {
		t.Fatal(err)
	}
	if err := m.Ensure(context.Background(), dir, fileURL(up2)); err != nil {
		t.Fatal(err)
	}
	if got := gitT(t, dir, "config", "remote.origin.url"); got != fileURL(up2) {
		t.Errorf("url = %q, want %q", got, fileURL(up2))
	}
}

func refs(t *testing.T, dir string) string {
	return gitT(t, dir, "for-each-ref", "--format=%(refname) %(objectname)", "refs/heads", "refs/tags")
}

// upstreamRefs lists refs/upstream/heads as refs lists refs/heads and tags, so
// the two read alike.
func upstreamRefs(t *testing.T, dir string) string {
	t.Helper()
	heads := gitT(t, dir, "for-each-ref", "--format=%(refname) %(objectname)", "refs/upstream/heads")
	tags := gitT(t, dir, "for-each-ref", "--format=%(refname) %(objectname)", "refs/tags")
	return strings.TrimSpace(strings.ReplaceAll(heads, "refs/upstream/heads/", "refs/heads/") + "\n" + tags)
}

func TestFetch_FollowsUpstream(t *testing.T) {
	ctx := context.Background()
	up := newUpstream(t)
	dir := mirrorDir(t)
	m := testMirror()
	if err := m.Ensure(ctx, dir, fileURL(up)); err != nil {
		t.Fatal(err)
	}
	if err := m.Fetch(ctx, dir, ""); err != nil {
		t.Fatalf("first Fetch: %v", err)
	}
	if got, want := refs(t, dir), refs(t, up); got != want {
		t.Fatalf("after first fetch refs = %q, want %q", got, want)
	}
	if got, want := upstreamRefs(t, dir), refs(t, up); got != want {
		t.Fatalf("after first fetch refs/upstream/heads = %q, want upstream's %q", got, want)
	}
	if got := symrefT(t, dir); got != "refs/heads/main" {
		t.Errorf("HEAD -> %s, want refs/heads/main", got)
	}
	if got, want := refT(t, dir, "refs/weaver/followed/main"), gitT(t, up, "rev-parse", "main"); got != want {
		t.Errorf("refs/weaver/followed/main = %s, want upstream's %s", got, want)
	}
	info, err := m.Inspect(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if info.DefaultBranch != "main" || info.BranchCount != 2 {
		t.Errorf("first Inspect = %+v, want main with 2 branches", info)
	}

	// Force-push main, delete feature and v1, add next, move HEAD to next.
	gitT(t, up, "commit", "--amend", "--allow-empty", "--quiet", "-m", "rewritten")
	gitT(t, up, "branch", "-D", "feature")
	gitT(t, up, "tag", "-d", "v1")
	gitT(t, up, "branch", "next")
	gitT(t, up, "commit", "--allow-empty", "--quiet", "-m", "on main only")
	gitT(t, up, "symbolic-ref", "HEAD", "refs/heads/next")

	if err := m.Fetch(ctx, dir, ""); err != nil {
		t.Fatalf("second Fetch: %v", err)
	}
	if got, want := refs(t, dir), refs(t, up); got != want {
		t.Errorf("after second fetch refs = %q, want %q", got, want)
	}
	if got, want := upstreamRefs(t, dir), refs(t, up); got != want {
		t.Errorf("after second fetch refs/upstream/heads = %q, want upstream's %q", got, want)
	}
	info, err = m.Inspect(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if info.DefaultBranch != "next" {
		t.Errorf("DefaultBranch = %q, want next", info.DefaultBranch)
	}
	if want := gitT(t, up, "rev-parse", "refs/heads/next"); info.HeadSHA != want {
		t.Errorf("HeadSHA = %q, want %q", info.HeadSHA, want)
	}
	if info.BranchCount != 2 {
		t.Errorf("BranchCount = %d, want 2", info.BranchCount)
	}
	if info.SizeBytes <= 0 {
		t.Errorf("SizeBytes = %d, want > 0", info.SizeBytes)
	}
}

func TestInspect_EmptyMirror(t *testing.T) {
	up := t.TempDir()
	gitT(t, up, "init", "--quiet")
	dir := mirrorDir(t)
	m := testMirror()
	if err := m.Ensure(context.Background(), dir, fileURL(up)); err != nil {
		t.Fatal(err)
	}
	info, err := m.Inspect(context.Background(), dir)
	if err != nil {
		t.Fatalf("Inspect: %v", err)
	}
	if info.HeadSHA != "" || info.BranchCount != 0 {
		t.Errorf("Inspect on empty mirror = %+v, want no head and no branches", info)
	}
}

func TestFetch_ScrubsTokenFromErrors(t *testing.T) {
	const token = "s3cr3t-token"
	dir := mirrorDir(t)
	m := testMirror()
	// The token appears in the URL so that git's error output carries it.
	if err := m.Ensure(context.Background(), dir, "file:///does/not/exist/"+token); err != nil {
		t.Fatal(err)
	}
	err := m.Fetch(context.Background(), dir, token)
	if err == nil {
		t.Fatal("Fetch from a missing upstream: want error")
	}
	header := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + token))
	if strings.Contains(err.Error(), token) || strings.Contains(err.Error(), header) {
		t.Errorf("error leaks the token: %v", err)
	}
	if !strings.Contains(err.Error(), "***") {
		t.Errorf("error = %v, want the token replaced with ***", err)
	}
}

func TestFetch_TokenOnlyInEnv(t *testing.T) {
	const token = "s3cr3t-token"
	log := filepath.Join(t.TempDir(), "log")
	git := fakeGit(t, `echo "ARGS: $*" >> `+log+`
env | sed 's/^/ENV: /' >> `+log+`
if [ "$1" = ls-remote ] && [ "$2" = --get-url ]; then echo https://example.com/r.git; fi
exit 0`)
	dir := t.TempDir()
	m := New(Options{GitPath: git, Resolve: staticResolver("93.184.216.34")})
	if err := m.Fetch(context.Background(), dir, token); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	out, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	header := "Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+token))
	var sawHeader, sawPin, sawFetch bool
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(line, "ARGS: ") && strings.Contains(line, token) {
			t.Errorf("token in argv: %s", line)
		}
		if strings.HasPrefix(line, "ARGS: fetch") {
			sawFetch = true
		}
		if strings.HasPrefix(line, "ENV: GIT_CONFIG_VALUE_") && strings.HasSuffix(line, header) {
			sawHeader = true
		}
		if strings.HasPrefix(line, "ENV: GIT_CONFIG_VALUE_") && strings.HasSuffix(line, "=example.com:443:93.184.216.34") {
			sawPin = true
		}
		if strings.HasPrefix(line, "ENV: ") && strings.Contains(line, token) {
			t.Errorf("raw token in env: %s", line)
		}
	}
	if !sawFetch || !sawHeader || !sawPin {
		t.Errorf("fetch=%v header=%v pin=%v, want all true; log:\n%s", sawFetch, sawHeader, sawPin, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "config")); err == nil {
		t.Error("Fetch wrote a config file")
	}
}

func TestFetch_HostBlockedStartsNoFetch(t *testing.T) {
	log := filepath.Join(t.TempDir(), "log")
	git := fakeGit(t, `echo "$*" >> `+log+`
if [ "$1" = ls-remote ] && [ "$2" = --get-url ]; then echo https://metadata.example/r.git; fi`)
	m := New(Options{GitPath: git, Resolve: staticResolver("169.254.169.254")})
	err := m.Fetch(context.Background(), t.TempDir(), "")
	if !errors.Is(err, ErrHostBlocked) {
		t.Fatalf("Fetch error = %v, want ErrHostBlocked", err)
	}
	out, _ := os.ReadFile(log)
	if strings.Contains(string(out), "fetch") {
		t.Errorf("git fetch ran for a blocked host:\n%s", out)
	}
}

func TestFetch_Timeout(t *testing.T) {
	up := newUpstream(t)
	dir := mirrorDir(t)
	m := testMirror()
	if err := m.Ensure(context.Background(), dir, fileURL(up)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	if err := m.Fetch(ctx, dir, ""); !errors.Is(err, ErrTimeout) {
		t.Errorf("Fetch error = %v, want ErrTimeout", err)
	}
}

func TestFetch_NoSymrefFallsBack(t *testing.T) {
	log := filepath.Join(t.TempDir(), "log")
	// HEAD is unborn (rev-parse fails), ls-remote --symref prints no ref:
	// line, and the mirror has branches develop and master.
	git := fakeGit(t, `echo "$*" >> `+log+`
case "$1" in
ls-remote) [ "$2" = --get-url ] && echo https://example.com/r.git ;;
rev-parse) case "$*" in *HEAD*) exit 128 ;; *) echo 1111111111111111111111111111111111111111 ;; esac ;;
for-each-ref) printf 'develop\nmaster\n' ;;
esac
exit 0`)
	m := New(Options{GitPath: git, Resolve: staticResolver("93.184.216.34")})
	if err := m.Fetch(context.Background(), t.TempDir(), ""); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	out, _ := os.ReadFile(log)
	if !strings.Contains(string(out), "symbolic-ref HEAD refs/heads/master") {
		t.Errorf("want HEAD pointed at master; log:\n%s", out)
	}
}

func TestFetch_ClassifiesErrors(t *testing.T) {
	tests := []struct {
		name, stderr string
		want         error
	}{
		{"github not found", "remote: Repository not found.", vcs.ErrNotFound},
		{"http 404", "fatal: unable to access 'https://x/': The requested URL returned error: 404", vcs.ErrNotFound},
		{"dumb http not found", "fatal: repository 'http://x/r/' not found", vcs.ErrNotFound},
		{"auth failed", "fatal: Authentication failed for 'https://x/'", vcs.ErrAuth},
		{"no username", "fatal: could not read Username for 'https://x': terminal prompts disabled", vcs.ErrAuth},
		{"http 403", "The requested URL returned error: 403", vcs.ErrAuth},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			git := fakeGit(t, `case "$1" in
ls-remote) echo https://example.com/r.git ;;
fetch) echo "`+tt.stderr+`" >&2; exit 128 ;;
esac`)
			m := New(Options{GitPath: git, Resolve: staticResolver("93.184.216.34")})
			err := m.Fetch(context.Background(), t.TempDir(), "")
			if !errors.Is(err, tt.want) {
				t.Errorf("Fetch error = %v, want %v", err, tt.want)
			}
		})
	}
	t.Run("other", func(t *testing.T) {
		git := fakeGit(t, `case "$1" in
ls-remote) echo https://example.com/r.git ;;
fetch) echo "fatal: early EOF" >&2; exit 128 ;;
esac`)
		m := New(Options{GitPath: git, Resolve: staticResolver("93.184.216.34")})
		err := m.Fetch(context.Background(), t.TempDir(), "")
		if err == nil || errors.Is(err, vcs.ErrNotFound) || errors.Is(err, vcs.ErrAuth) || errors.Is(err, ErrTimeout) {
			t.Errorf("Fetch error = %v, want an unclassified error", err)
		}
	})
}

// The Serena service reads the mirrors as another user (uid 10001) through a
// read-only mount. os.MkdirTemp makes a directory 0700, and a rename keeps
// that, so the mirror's top directory must be opened up to be traversable.
func TestEnsure_MirrorCanBeReadByAnotherUser(t *testing.T) {
	ctx := context.Background()
	up := newUpstream(t)
	dir := mirrorDir(t)
	m := testMirror()
	if err := m.Ensure(ctx, dir, fileURL(up)); err != nil {
		t.Fatal(err)
	}
	if err := m.Fetch(ctx, dir, ""); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := fi.Mode().Perm(); got != 0o755 {
		t.Errorf("mirror mode = %o, want 755", got)
	}
	// Everything under it that git wrote follows the process umask; with the
	// usual 022 another user can read all of it.
	err = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		want := os.FileMode(0o004)
		if d.IsDir() {
			want = 0o005
		}
		if info.Mode().Perm()&want != want {
			t.Errorf("%s has mode %o, another user cannot read it", p, info.Mode().Perm())
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Mirrors made before the mode was fixed are 0700: the next Fetch opens them.
func TestFetch_OpensAnOlderMirrorToOtherUsers(t *testing.T) {
	ctx := context.Background()
	up := newUpstream(t)
	dir := mirrorDir(t)
	m := testMirror()
	if err := m.Ensure(ctx, dir, fileURL(up)); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := m.Fetch(ctx, dir, ""); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := fi.Mode().Perm(); got != 0o755 {
		t.Errorf("mirror mode after Fetch = %o, want 755", got)
	}
}
