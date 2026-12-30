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
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
)

// Errors the Reader returns, wrapped with detail. The service maps each to a
// client-facing error key.
var (
	ErrRefNotFound   = errors.New("ref not found")
	ErrPathNotFound  = errors.New("path not found")
	ErrInvalidRef    = errors.New("invalid ref")
	ErrInvalidPath   = errors.New("invalid path")
	ErrInvalidQuery  = errors.New("invalid query")
	ErrFileTooLarge  = errors.New("file too large")
	ErrBusy          = errors.New("mirror reader busy")
	ErrMirrorMissing = errors.New("mirror missing on disk")
)

// invalidQueryError is ErrInvalidQuery with the reason git gave for it.
type invalidQueryError struct{ reason string }

func (e *invalidQueryError) Error() string { return ErrInvalidQuery.Error() + ": " + e.reason }
func (e *invalidQueryError) Unwrap() error { return ErrInvalidQuery }

// maxQueryReason bounds the reason kept from git, which ends up in a response.
const maxQueryReason = 200

// NewInvalidQueryError returns an error for which errors.Is(err,
// ErrInvalidQuery) holds and QueryReason returns reason, cut to its first line
// and a bounded length.
func NewInvalidQueryError(reason string) error {
	reason, _, _ = strings.Cut(strings.TrimSpace(reason), "\n")
	return &invalidQueryError{reason: cutText(strings.TrimSpace(reason), maxQueryReason)}
}

// QueryReason returns the reason an ErrInvalidQuery error carries, or "".
func QueryReason(err error) string {
	var qe *invalidQueryError
	if errors.As(err, &qe) {
		return qe.reason
	}
	return ""
}

// readAllowed is every git subcommand the reader will start. All of them only
// read the object database and refs; none touches the network or writes. It is
// separate from the fetcher's allowedSubcommands on purpose: widening one must
// not widen the other.
var readAllowed = map[string]bool{
	"for-each-ref": true,
	"rev-parse":    true,
	"symbolic-ref": true,
	"ls-tree":      true,
	"cat-file":     true,
	"grep":         true,
	// rev-list reads the object database's history: no pager, and no network
	// (GIT_NO_LAZY_FETCH=1 keeps a partial mirror from fetching a missing
	// object). Its --output option writes a file, so readRunner.run refuses it
	// among rev-list's options (readRefusedOptions).
	"rev-list": true,
	// diff compares two commits' trees and blobs. Its --output option writes
	// a file, and --no-index and -O<file> read files outside the mirror, so
	// readRunner.run refuses all three among diff's options. External diff drivers
	// and textconv filters come only from config, which the reader's
	// environment and the mirror's own config never set; Diff turns both off
	// all the same.
	"diff": true,
	// merge-base finds the common ancestor of commits. It has no option that
	// writes or reaches the network.
	"merge-base": true,
}

// readRefusedOptions lists, for each allowed subcommand that has any, the
// options readRunner.run refuses because they would write a file or read
// outside the mirror. An option matches when an argument before "--" starts
// with it, so "--output=x", "--output x", "-Ox" and "-O x" all match; git
// takes no abbreviation of either subcommand's long options. --end-of-options
// does not end the check: git diff looks for --no-index across its arguments
// before it parses any.
var readRefusedOptions = map[string][]string{
	"rev-list": {"--output"},
	"diff":     {"--output", "--no-index", "-O"},
}

// maxStderr bounds the stderr the reader keeps for an error message.
const maxStderr = 4096

// Reader reads code from the bare mirrors the fetcher keeps under Root. It
// never writes to a mirror, and is safe for concurrent use.
type Reader struct {
	root   string
	runner *readRunner

	// Limits, set by NewReader; tests lower them.
	maxEntries   int // tree entries returned
	maxContent   int // file bytes returned, cut at a line boundary
	maxBlob      int64
	maxMatches   int // search matches returned
	maxPerFile   int // search matches taken from one file
	maxTreeOut   int // bytes of ls-tree output read
	maxRefsOut   int // bytes of for-each-ref output read, for each of the branch and tag lists
	maxSearchOut int // bytes of grep output read
	maxLogOut    int // bytes of rev-list output read
	maxCommits   int // commits a range returns

	maxExportList int // bytes of ls-tree output an export reads

	// A diff's limits, loom's: kept lines in all, hunk lines a file and bytes
	// a line; then the files listed and the bytes read of each diff call.
	maxDiffBytes     int
	maxDiffFileLines int
	maxDiffLineBytes int
	maxDiffFiles     int
	maxDiffOut       int
	maxDiffIndexOut  int
}

// ReaderOptions configures a Reader. Zero values take the defaults.
type ReaderOptions struct {
	Root          string        // directory holding <repo id>.git
	GitPath       string        // default "git"
	MaxConcurrent int           // git processes at once, default 8
	Timeout       time.Duration // per git call, slot wait included, default 10 s; not for Export's contents
}

// NewReader returns a Reader over the mirrors in opts.Root.
func NewReader(opts ReaderOptions) *Reader {
	if opts.GitPath == "" {
		opts.GitPath = "git"
	}
	if opts.MaxConcurrent <= 0 {
		opts.MaxConcurrent = 8
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 10 * time.Second
	}
	// Absolute, so GIT_DIR and the working directory mean the same thing.
	if abs, err := filepath.Abs(opts.Root); err == nil {
		opts.Root = abs
	}
	return &Reader{
		maxEntries:   10_000,
		maxContent:   512 << 10,
		maxBlob:      10 << 20,
		maxMatches:   200,
		maxPerFile:   20,
		maxTreeOut:   4 << 20,
		maxRefsOut:   4 << 20,
		maxSearchOut: 1 << 20,
		maxLogOut:    1 << 20,
		maxCommits:   250,

		maxExportList: 64 << 20,

		maxDiffBytes:     1 << 20,
		maxDiffFileLines: 5000,
		maxDiffLineBytes: 2000,
		maxDiffFiles:     3000,
		maxDiffOut:       8 << 20,
		maxDiffIndexOut:  4 << 20,

		root: opts.Root,
		runner: &readRunner{
			gitPath: opts.GitPath,
			timeout: opts.Timeout,
			slots:   make(chan struct{}, opts.MaxConcurrent),
		},
	}
}

func (r *Reader) dir(repoID uuid.UUID) string {
	return filepath.Join(r.root, repoID.String()+".git")
}

// Exists reports whether the repository's mirror directory is on disk.
func (r *Reader) Exists(repoID uuid.UUID) bool {
	fi, err := os.Stat(r.dir(repoID))
	return err == nil && fi.IsDir()
}

// Refs returns the mirror's branches and tags by name, and its default branch
// (HEAD's target, which is set even when the mirror has no commits yet). A
// tag's commit is the one it peels to. Truncated is set when either list hit
// the output cap.
func (r *Reader) Refs(ctx context.Context, repoID uuid.UUID) (model.CodeRefList, error) {
	dir, err := r.mirrorDir(repoID)
	if err != nil {
		return model.CodeRefList{}, err
	}
	// refname:lstrip=2 drops "refs/heads/" and "refs/tags/" without the
	// shortening that refname:short applies when a branch and a tag share a name.
	branches, branchesCut, err := r.listRefs(ctx, dir, "refs/heads", "--format=%(refname:lstrip=2)%00%(objectname)")
	if err != nil {
		return model.CodeRefList{}, fmt.Errorf("listing branches: %w", err)
	}
	tags, tagsCut, err := r.listRefs(ctx, dir, "refs/tags", "--format=%(refname:lstrip=2)%00%(objectname)%00%(*objectname)")
	if err != nil {
		return model.CodeRefList{}, fmt.Errorf("listing tags: %w", err)
	}
	def, err := r.defaultBranch(ctx, dir)
	if err != nil {
		return model.CodeRefList{}, err
	}
	return model.CodeRefList{DefaultBranch: def, Branches: branches, Tags: tags, Truncated: branchesCut || tagsCut}, nil
}

// listRefs lists the refs under prefix, sorted by name. format is a
// for-each-ref format of NUL-separated fields: the name, the object name and
// optionally the peeled object name, which wins when it is non-empty. It
// reports whether the output was cut at the cap.
func (r *Reader) listRefs(ctx context.Context, dir, prefix, format string) ([]model.CodeBranch, bool, error) {
	out, truncated, code, err := r.runner.run(ctx, dir, r.maxRefsOut, "for-each-ref", format, prefix)
	if err != nil {
		return nil, false, fmt.Errorf("exit %d: %w", code, err)
	}
	if truncated {
		// Drop the line the cut left half-written.
		if i := bytes.LastIndexByte(out, '\n'); i >= 0 {
			out = out[:i+1]
		} else {
			out = nil
		}
	}
	refs := []model.CodeBranch{}
	for _, line := range strings.Split(string(out), "\n") {
		if line == "" {
			continue
		}
		fields := strings.Split(line, "\x00")
		commit := fields[len(fields)-1]
		if len(fields) < 2 || len(fields) > 3 {
			return nil, false, fmt.Errorf("unexpected line %q", line)
		}
		if commit == "" {
			commit = fields[1]
		}
		if !validCommit(commit) {
			return nil, false, fmt.Errorf("unexpected line %q", line)
		}
		refs = append(refs, model.CodeBranch{Name: fields[0], Commit: commit})
	}
	sort.Slice(refs, func(i, j int) bool { return refs[i].Name < refs[j].Name })
	return refs, truncated, nil
}

// MergeCommits lists the merge commits on ref's first-parent line committed at
// or after since's second, newest first. ref "" is the default branch. It
// reports whether the output was cut at the cap, which leaves the oldest
// merges out. The error wraps ErrMirrorMissing, ErrInvalidRef or
// ErrRefNotFound where one applies.
//
// The walk filters by date (--since-as-filter) instead of stopping at the
// first old commit (--max-age), because a fast-forwarded commit that keeps an
// old date would end the walk and hide the merge behind it. A since before
// minEpochFilter (the zero time among them) gets no filter, so every merge is
// listed: git would misread so small a number.
//
// A record that does not parse is skipped, and the call logs one warning with
// how many it skipped.
func (r *Reader) MergeCommits(ctx context.Context, repoID uuid.UUID, ref string, since time.Time) (model.MergeCommitList, error) {
	resolved, err := r.Resolve(ctx, repoID, ref)
	if err != nil {
		return model.MergeCommitList{}, err
	}
	args := []string{"rev-list", "--first-parent", "--merges"}
	if since.Unix() >= minEpochFilter {
		args = append(args, fmt.Sprintf("--since-as-filter=%d", since.Unix()))
	}
	args = append(args, "--format=%H%x00%ct%x00%s", "--end-of-options", resolved.Commit)
	out, truncated, code, err := r.runner.run(ctx, r.dir(repoID), r.maxLogOut, args...)
	if err != nil {
		return model.MergeCommitList{}, fmt.Errorf("listing merges (exit %d): %w", code, err)
	}
	if truncated {
		// Drop the line the cut left half-written.
		if i := bytes.LastIndexByte(out, '\n'); i >= 0 {
			out = out[:i+1]
		} else {
			out = nil
		}
	}
	list := model.MergeCommitList{Commits: []model.MergeCommit{}, Truncated: truncated}
	malformed := 0
	for _, line := range strings.Split(string(out), "\n") {
		// rev-list prints a "commit <hash>" header before each formatted line.
		if line == "" || isCommitHeader(line) {
			continue
		}
		fields := strings.Split(line, "\x00")
		if len(fields) != 3 || !validCommit(fields[0]) {
			malformed++
			continue
		}
		ct, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil {
			malformed++
			continue
		}
		list.Commits = append(list.Commits, model.MergeCommit{Hash: fields[0], CommittedAt: time.Unix(ct, 0).UTC(), Subject: fields[2]})
	}
	if malformed > 0 {
		log.Ctx(ctx).Warn().Int("skipped", malformed).Str("commit", resolved.Commit).
			Msg("listing merges: skipped rev-list records that did not parse")
	}
	return list, nil
}

// minEpochFilter is the smallest number git's date parser reads as seconds
// since the epoch (100000000, March 1973); it reads a shorter number as parts
// of a date, so a filter on one would match the wrong commits.
const minEpochFilter = 100_000_000

// isCommitHeader reports whether line is the "commit <hash>" line rev-list
// prints before each formatted record.
func isCommitHeader(line string) bool {
	hash, ok := strings.CutPrefix(line, "commit ")
	return ok && validCommit(hash)
}

// Resolve resolves ref, a branch or tag name, to its commit. "" means the
// default branch. A branch wins over a tag of the same name. The error wraps
// ErrInvalidRef or ErrRefNotFound where one applies.
func (r *Reader) Resolve(ctx context.Context, repoID uuid.UUID, ref string) (model.CodeRef, error) {
	dir, err := r.mirrorDir(repoID)
	if err != nil {
		return model.CodeRef{}, err
	}
	candidates := []string{"refs/heads/", "refs/tags/"}
	if ref == "" {
		if ref, err = r.defaultBranch(ctx, dir); err != nil {
			return model.CodeRef{}, err
		}
		candidates = candidates[:1]
	}
	if err := ValidateRef(ref); err != nil {
		return model.CodeRef{}, err
	}
	for _, prefix := range candidates {
		commit, err := r.revParseCommit(ctx, dir, prefix+ref)
		if err != nil {
			return model.CodeRef{}, err
		}
		if commit != "" {
			return model.CodeRef{Name: ref, Commit: commit}, nil
		}
	}
	return model.CodeRef{}, fmt.Errorf("%w: %q", ErrRefNotFound, ref)
}

// mirrorDir returns the mirror's directory, or ErrMirrorMissing.
func (r *Reader) mirrorDir(repoID uuid.UUID) (string, error) {
	if !r.Exists(repoID) {
		return "", ErrMirrorMissing
	}
	return r.dir(repoID), nil
}

// defaultBranch returns the branch HEAD points at, which need not exist yet.
func (r *Reader) defaultBranch(ctx context.Context, dir string) (string, error) {
	out, _, code, err := r.runner.run(ctx, dir, 4096, "symbolic-ref", "HEAD")
	if err != nil {
		return "", fmt.Errorf("reading the default branch (exit %d): %w", code, err)
	}
	name, ok := strings.CutPrefix(strings.TrimSpace(string(out)), "refs/heads/")
	if !ok || name == "" {
		return "", fmt.Errorf("reading the default branch: HEAD is %q", strings.TrimSpace(string(out)))
	}
	return name, nil
}

// revParseCommit returns the commit fullRef (a full ref name) peels to, or ""
// when there is no such ref or it does not lead to a commit.
func (r *Reader) revParseCommit(ctx context.Context, dir, fullRef string) (string, error) {
	out, _, code, err := r.runner.run(ctx, dir, 4096, "rev-parse", "--verify", "--quiet", "--end-of-options", fullRef+"^{commit}")
	if err != nil {
		if code == 1 && len(bytes.TrimSpace(out)) == 0 {
			return "", nil
		}
		return "", fmt.Errorf("resolving %s (exit %d): %w", fullRef, code, err)
	}
	commit := strings.TrimSpace(string(out))
	if !validCommit(commit) {
		return "", fmt.Errorf("resolving %s: unexpected output %q", fullRef, commit)
	}
	return commit, nil
}

// maxMatchText is the longest match text returned, in characters.
const maxMatchText = 500

// maxQueryLen is the longest search query, in bytes.
const maxQueryLen = 500

// binarySniff is how much of a file is checked for a NUL byte, as git does.
const binarySniff = 8000

// readTarget validates the arguments every content read shares and returns the
// mirror's directory and the cleaned path. commit must be a full object ID, as
// Resolve returns, so that git can only read it as a commit and never as an
// option or a revision expression.
func (r *Reader) readTarget(repoID uuid.UUID, commit, path string) (dir, clean string, err error) {
	if !validCommit(commit) {
		return "", "", fmt.Errorf("%w: commit must be a full object ID", ErrInvalidRef)
	}
	if clean, err = CleanPath(path); err != nil {
		return "", "", err
	}
	if dir, err = r.mirrorDir(repoID); err != nil {
		return "", "", err
	}
	return dir, clean, nil
}

// gitNotFound reports whether err is git saying the commit it was given is not
// an object it can read as a tree (unknown, or not a commit), as opposed to any
// other failure.
func gitNotFound(code int, err error) bool {
	if code != 128 || err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "Not a valid object name") || strings.Contains(msg, "not a tree object")
}

// treeRecord is one parsed `ls-tree --long -z` record.
type treeRecord struct {
	mode, typ, object, name string
	size                    int64 // -1 for anything but a blob
}

// parseTreeRecord parses "<mode> <type> <object> <size>\t<name>".
func parseTreeRecord(rec string) (treeRecord, error) {
	meta, name, ok := strings.Cut(rec, "\t")
	fields := strings.Fields(meta)
	if !ok || len(fields) != 4 {
		return treeRecord{}, fmt.Errorf("listing a tree: unexpected record %q", rec)
	}
	tr := treeRecord{mode: fields[0], typ: fields[1], object: fields[2], name: name, size: -1}
	if fields[3] != "-" {
		size, err := strconv.ParseInt(fields[3], 10, 64)
		if err != nil {
			return treeRecord{}, fmt.Errorf("listing a tree: bad size in %q", rec)
		}
		tr.size = size
	}
	return tr, nil
}

// lookup returns the entry for path (not the root) in commit, from its parent
// tree's listing. The type comes from the listing rather than from asking git
// about the object, because a submodule's commit is normally not in the mirror
// and git cannot describe it. A path that names nothing gives ErrPathNotFound,
// and a commit git does not know gives ErrRefNotFound.
func (r *Reader) lookup(ctx context.Context, dir, commit, path string) (treeRecord, error) {
	out, _, code, err := r.runner.run(ctx, dir, maxPathLen+256, "ls-tree", "--long", "-z", commit, "--", path)
	if err != nil {
		if gitNotFound(code, err) {
			return treeRecord{}, fmt.Errorf("%w: commit %s", ErrRefNotFound, commit)
		}
		return treeRecord{}, fmt.Errorf("looking up a path (exit %d): %w", code, err)
	}
	// A literal pathspec matches the one entry, so there is at most one record.
	rec, _, _ := strings.Cut(string(out), "\x00")
	if rec == "" {
		return treeRecord{}, fmt.Errorf("%w: %q", ErrPathNotFound, path)
	}
	return parseTreeRecord(rec)
}

// Tree lists the directory at path in commit. Entry paths are from the
// repository root. A path that is a file (or submodule) returns just its own
// entry. recursive lists every file beneath a directory and no directories.
func (r *Reader) Tree(ctx context.Context, repoID uuid.UUID, commit, path string, recursive bool) (model.CodeTree, error) {
	dir, path, err := r.readTarget(repoID, commit, path)
	if err != nil {
		return model.CodeTree{}, err
	}
	args := []string{"ls-tree", "--long", "-z"}
	prefix := ""
	switch {
	case path == "":
		if recursive {
			args = append(args, "-r")
		}
		args = append(args, commit+"^{tree}")
	default:
		rec, err := r.lookup(ctx, dir, commit, path)
		if err != nil {
			return model.CodeTree{}, err
		}
		if rec.typ == "tree" {
			if recursive {
				args = append(args, "-r")
			}
			args = append(args, commit+":"+path)
			prefix = path + "/"
		} else {
			// A blob or a submodule: its own entry. GIT_LITERAL_PATHSPECS keeps
			// the name literal.
			args = append(args, commit, "--", path)
		}
	}
	out, cut, code, err := r.runner.run(ctx, dir, r.maxTreeOut, args...)
	if err != nil {
		if path == "" && gitNotFound(code, err) {
			return model.CodeTree{}, fmt.Errorf("%w: commit %s", ErrRefNotFound, commit)
		}
		return model.CodeTree{}, fmt.Errorf("listing a tree (exit %d): %w", code, err)
	}
	if cut {
		// Drop the record the cut left half-written.
		out = out[:bytes.LastIndexByte(out, 0)+1]
	}
	tree := model.CodeTree{Path: path, Entries: []model.CodeTreeEntry{}, Truncated: cut}
	for _, rec := range bytes.Split(out, []byte{0}) {
		if len(rec) == 0 {
			continue
		}
		if len(tree.Entries) >= r.maxEntries {
			tree.Truncated = true
			break
		}
		entry, err := parseTreeEntry(string(rec), prefix)
		if err != nil {
			return model.CodeTree{}, err
		}
		tree.Entries = append(tree.Entries, entry)
	}
	return tree, nil
}

// parseTreeEntry parses one `ls-tree --long -z` record and prefixes its name.
func parseTreeEntry(rec, prefix string) (model.CodeTreeEntry, error) {
	tr, err := parseTreeRecord(rec)
	if err != nil {
		return model.CodeTreeEntry{}, err
	}
	entry := model.CodeTreeEntry{Path: prefix + tr.name}
	switch tr.mode {
	case "040000":
		entry.Type = model.CodeEntryDir
	case "120000":
		entry.Type = model.CodeEntrySymlink
	case "160000":
		entry.Type = model.CodeEntrySubmodule
	default:
		entry.Type = model.CodeEntryFile
		if tr.size >= 0 {
			entry.Size = &tr.size
		}
	}
	return entry, nil
}

// File reads the file at path in commit, or the lines rng selects (1-based,
// inclusive, 0 meaning unset). A binary file returns its size only. Content is
// cut after the last whole line within the content limit, with Truncated set
// and EndLine the last line returned; a first line longer than the limit is
// cut on a character boundary instead, so a read always makes progress. A
// range past the end is empty with EndLine one before StartLine.
func (r *Reader) File(ctx context.Context, repoID uuid.UUID, commit, path string, rng model.CodeFileRange) (model.CodeFile, error) {
	dir, path, err := r.readTarget(repoID, commit, path)
	if err != nil {
		return model.CodeFile{}, err
	}
	if path == "" {
		return model.CodeFile{}, fmt.Errorf("%w: the repository root is not a file", ErrPathNotFound)
	}
	rec, err := r.lookup(ctx, dir, commit, path)
	if err != nil {
		return model.CodeFile{}, err
	}
	if rec.typ != "blob" {
		// A directory or a submodule.
		return model.CodeFile{}, fmt.Errorf("%w: %q is not a file", ErrPathNotFound, path)
	}
	size := rec.size
	spec := commit + ":" + path
	if size > r.maxBlob {
		return model.CodeFile{}, fmt.Errorf("%w: %d bytes, limit %d", ErrFileTooLarge, size, r.maxBlob)
	}
	data, cut, code, err := r.runner.run(ctx, dir, int(size), "cat-file", "blob", spec)
	if err != nil {
		return model.CodeFile{}, fmt.Errorf("reading a file (exit %d): %w", code, err)
	}
	if cut || int64(len(data)) != size {
		return model.CodeFile{}, fmt.Errorf("reading a file: got %d of %d bytes", len(data), size)
	}
	file := model.CodeFile{Size: size}
	if bytes.IndexByte(data[:min(len(data), binarySniff)], 0) >= 0 {
		file.Binary = true
		return file, nil
	}
	r.sliceLines(&file, data, rng)
	return file, nil
}

// sliceLines fills file's content and line numbers from data and rng.
func (r *Reader) sliceLines(file *model.CodeFile, data []byte, rng model.CodeFileRange) {
	file.TotalLines = bytes.Count(data, []byte{'\n'})
	if len(data) > 0 && data[len(data)-1] != '\n' {
		file.TotalLines++
	}
	start := max(rng.StartLine, 1)
	end := rng.EndLine
	if end <= 0 || end > file.TotalLines {
		end = file.TotalLines
	}
	file.StartLine = start

	// Walk to the start of line `start`; past the end it stops at len(data).
	from := 0
	for line := 1; line < start && from < len(data); line++ {
		i := bytes.IndexByte(data[from:], '\n')
		if i < 0 {
			from = len(data)
			break
		}
		from += i + 1
	}
	to := from
	line := start
	for ; line <= end && to < len(data); line++ {
		next := len(data)
		if i := bytes.IndexByte(data[to:], '\n'); i >= 0 {
			next = to + i + 1
		}
		if next-from > r.maxContent {
			file.Truncated = true
			break
		}
		to = next
	}
	file.EndLine = line - 1
	if file.Truncated && to == from {
		// The first line alone is over the limit.
		to = from + r.maxContent
		for to > from && !utf8.RuneStart(data[to]) {
			to--
		}
		file.EndLine = start
	}
	file.Content = string(data[from:to])
}

// Search finds lines matching query in the files of commit, optionally only
// under opts.Path. The query is a fixed string unless opts.Regex (POSIX
// extended). Binary files are skipped. Each file yields at most the per-file
// limit of matches and the result at most the total limit, with Truncated set
// when either, or the output limit, cut it short. opts.Context > 0 gives each
// match the lines around it (see searchWithContext).
//
// The output limit (maxSearchOut) caps the bytes read from git whatever the
// context, so it keeps bounding a search's memory: context lines spend the
// same budget as matches, and a search with context can stop at fewer matches,
// reported through Truncated. The match and per-file limits count matches
// only, never context lines.
func (r *Reader) Search(ctx context.Context, repoID uuid.UUID, commit, query string, opts model.CodeSearchOptions) (model.CodeSearchResult, error) {
	dir, path, err := r.readTarget(repoID, commit, opts.Path)
	if err != nil {
		return model.CodeSearchResult{}, err
	}
	if query == "" || len(query) > maxQueryLen || strings.IndexByte(query, 0) >= 0 {
		return model.CodeSearchResult{}, NewInvalidQueryError(fmt.Sprintf("length must be 1 to %d bytes, without NUL", maxQueryLen))
	}
	if opts.Context < 0 || opts.Context > model.MaxCodeSearchContext {
		return model.CodeSearchResult{}, NewInvalidQueryError(fmt.Sprintf("context must be 0 to %d lines", model.MaxCodeSearchContext))
	}
	if path != "" {
		// Without this a path that names nothing is a search with no matches.
		if _, err := r.lookup(ctx, dir, commit, path); err != nil {
			return model.CodeSearchResult{}, err
		}
	}
	mode := "-F"
	if opts.Regex {
		mode = "-E"
	}
	// --null keeps a path verbatim, but it also writes NUL for the ':' or '-'
	// that tells a match from a context line, so a search with context uses
	// --heading instead (see searchWithContext).
	format := []string{"--null"}
	if opts.Context > 0 {
		format = []string{"--heading", "--context=" + strconv.Itoa(opts.Context)}
	}
	// One more than the per-file limit, so a file with more matches than that
	// shows as cut. After that many matches git still writes the last one's
	// trailing context, showing any further match in it as a context line.
	args := append(append([]string{"grep", "-n", "-I", "--no-color"}, format...), "--max-count="+strconv.Itoa(r.maxPerFile+1), mode)
	// One thread: git grep otherwise starts one per core, and a search must
	// not take every core from the API on a repository's say-so.
	args = slices.Insert(args, 1, "--threads=1")
	if opts.IgnoreCase {
		args = append(args, "-i")
	}
	// -e keeps a query starting with "-" from being read as an option.
	args = append(args, "-e", query, commit)
	if path != "" {
		args = append(args, "--", path)
	}
	out, cut, code, err := r.runner.run(ctx, dir, r.maxSearchOut, args...)
	if err != nil {
		if code == 1 {
			return model.CodeSearchResult{Matches: []model.CodeMatch{}}, nil
		}
		// git reports a pattern it cannot compile as "fatal: -e option, '<pattern>': <why>".
		if _, why, ok := strings.Cut(err.Error(), "fatal: -e option, "); opts.Regex && code == 128 && ok {
			return model.CodeSearchResult{}, NewInvalidQueryError(why)
		}
		return model.CodeSearchResult{}, fmt.Errorf("searching (exit %d): %w", code, err)
	}
	if cut {
		// Drop the line the cut left half-written.
		out = out[:bytes.LastIndexByte(out, '\n')+1]
	}
	if opts.Context > 0 {
		return r.searchWithContext(out, commit, opts.Context, cut), nil
	}
	res := model.CodeSearchResult{Matches: []model.CodeMatch{}, Truncated: cut}
	perFile := map[string]int{}
	for _, rec := range bytes.Split(out, []byte{'\n'}) {
		if len(rec) == 0 {
			continue
		}
		// git writes a path raw, so a file name containing a newline breaks its
		// record across lines. Those fragments do not parse and are skipped:
		// one oddly named file in a repository must not fail every search.
		parts := bytes.SplitN(rec, []byte{0}, 3)
		if len(parts) != 3 {
			continue
		}
		file, ok := strings.CutPrefix(string(parts[0]), commit+":")
		lineNo, convErr := strconv.Atoi(string(parts[1]))
		if !ok || convErr != nil {
			continue
		}
		if perFile[file]++; perFile[file] > r.maxPerFile {
			res.Truncated = true
			continue
		}
		if len(res.Matches) >= r.maxMatches {
			res.Truncated = true
			break
		}
		res.Matches = append(res.Matches, model.CodeMatch{Path: file, Line: lineNo, Text: cutText(string(parts[2]), maxMatchText)})
	}
	return res, nil
}

// grepLine is one line of a file in `git grep --heading -n` output.
type grepLine struct {
	no    int
	text  string
	match bool
}

// searchWithContext parses the output of `git grep --heading -n --context=n`,
// which out holds cut after its last whole line, into matches that carry up
// to n lines on each side. The output is
//
//	<commit>:<path>   before each file's lines; the path C-quoted if it has
//	                  a special character
//	<line>:<text>     a match
//	<line>-<text>     a context line
//	--                between hunks that do not touch
//
// No line is ambiguous: a line number is digits ended by ':' or '-', a heading
// starts with the full commit and a colon (no line number is 40 digits long),
// and the quoting keeps every path on its own line. When matches are closer
// than 2n lines git writes their context once, in one hunk; each match takes
// its own lines from the file's lines, so one line can serve two matches, and
// a match line can be another match's context.
//
// A file whose path holds a newline is skipped, as the --null parse of a
// search without context must skip it, so context never changes which matches
// a search returns.
func (r *Reader) searchWithContext(out []byte, commit string, n int, cut bool) model.CodeSearchResult {
	res := model.CodeSearchResult{Matches: []model.CodeMatch{}, Truncated: cut}
	file := "" // "" while the current file is skipped, or before the first heading
	var lines []grepLine
	for _, rec := range strings.Split(string(out), "\n") {
		if name, ok := strings.CutPrefix(rec, commit+":"); ok {
			r.takeMatches(&res, file, lines, n, true)
			file, lines = headingPath(name), lines[:0]
			continue
		}
		digits := 0
		for digits < len(rec) && rec[digits] >= '0' && rec[digits] <= '9' {
			digits++
		}
		// "--", and anything else that is no line record, is passed over.
		if file == "" || digits == 0 || digits == len(rec) || (rec[digits] != ':' && rec[digits] != '-') {
			continue
		}
		no, err := strconv.Atoi(rec[:digits])
		if err != nil {
			continue
		}
		lines = append(lines, grepLine{no: no, text: rec[digits+1:], match: rec[digits] == ':'})
	}
	// When the output was cut, the last file's lines may stop mid-hunk.
	r.takeMatches(&res, file, lines, n, !cut)
	return res
}

// headingPath returns the path a `git grep --heading` heading names, after the
// commit and colon, or "" for one to skip: a path git quoted in a way that
// does not parse, or one with a newline (see searchWithContext).
func headingPath(name string) string {
	// git quotes a path holding '"', so an unquoted one never starts with it.
	if strings.HasPrefix(name, `"`) {
		unquoted, err := strconv.Unquote(name)
		if err != nil {
			return ""
		}
		name = unquoted
	}
	if strings.Contains(name, "\n") {
		return ""
	}
	return name
}

// takeMatches adds the matches among one file's lines, in order, to res, each
// with the lines around it, under the per-file and total limits. complete is
// false for the file the output limit cut off: a match there whose trailing
// context could run past the last line read is dropped with the rest of the
// cut (res is already Truncated), so no match comes back with a short tail
// that would read as the end of the file.
func (r *Reader) takeMatches(res *model.CodeSearchResult, file string, lines []grepLine, n int, complete bool) {
	if file == "" || len(lines) == 0 {
		return
	}
	text := make(map[int]string, len(lines))
	for _, l := range lines {
		text[l.no] = l.text
	}
	last := lines[len(lines)-1].no
	taken := 0
	for _, l := range lines {
		if !l.match {
			continue
		}
		if taken++; taken > r.maxPerFile {
			res.Truncated = true
			return
		}
		if len(res.Matches) >= r.maxMatches {
			res.Truncated = true
			return
		}
		if !complete && l.no+n > last {
			return
		}
		// Walk outwards only while the lines are there, so a gap could never
		// shift a line into the wrong place.
		before := make([]string, 0, n)
		for k := l.no - 1; k >= l.no-n; k-- {
			t, ok := text[k]
			if !ok {
				break
			}
			before = append(before, cutText(t, maxMatchText))
		}
		slices.Reverse(before)
		after := make([]string, 0, n)
		for k := l.no + 1; k <= l.no+n; k++ {
			t, ok := text[k]
			if !ok {
				break
			}
			after = append(after, cutText(t, maxMatchText))
		}
		res.Matches = append(res.Matches, model.CodeMatch{
			Path: file, Line: l.no, Text: cutText(l.text, maxMatchText),
			Before: before, After: after,
		})
	}
}

// cutText returns s cut to at most n characters, as valid UTF-8.
func cutText(s string, n int) string {
	i, count := 0, 0
	for i < len(s) && count < n {
		_, w := utf8.DecodeRuneInString(s[i:])
		i += w
		count++
	}
	return strings.ToValidUTF8(s[:i], "\uFFFD")
}

// readRunner starts the reader's git processes: allowlisted subcommands only,
// a bounded number at once. run puts each under a deadline and an output cap;
// stream leaves both to its caller.
type readRunner struct {
	gitPath string
	timeout time.Duration
	slots   chan struct{}
}

// run starts git with args in dir and returns its stdout, capped at maxOut
// bytes. When git writes more, truncated is set and git is killed. A non-zero
// exit returns the code and an error carrying git's stderr. The error wraps
// ErrSubcommandNotAllowed, ErrBusy (no slot before the reader's deadline),
// ErrTimeout (git still running at the reader's deadline) or, when the
// caller's own context ended first, that context's error.
func (r *readRunner) run(ctx context.Context, dir string, maxOut int, args ...string) (out []byte, truncated bool, exitCode int, err error) {
	if err := checkReadArgs(args); err != nil {
		return nil, false, -1, err
	}
	// The caller's context is told apart from the reader's own deadline: only
	// the second one means "busy" or "timed out".
	caller := ctx
	ctx, cancelTimeout := context.WithTimeout(caller, r.timeout)
	defer cancelTimeout()
	select {
	case r.slots <- struct{}{}:
		defer func() { <-r.slots }()
	case <-ctx.Done():
		if caller.Err() != nil {
			return nil, false, -1, fmt.Errorf("git %s: %w", args[0], caller.Err())
		}
		return nil, false, -1, fmt.Errorf("git %s: %w", args[0], ErrBusy)
	}

	// Cancelling cmdCtx kills git's whole process group; the output writer
	// does that once the cap is hit.
	cmdCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(cmdCtx, "/bin/sh", append([]string{"-c", oomWrapper, r.gitPath}, args...)...)
	cmd.Dir = dir
	cmd.Env = r.env(dir)
	killGroupOnCancel(cmd)
	cmd.WaitDelay = waitDelay
	stdout := &capWriter{max: maxOut, onFull: cancel}
	var stderr capWriter
	stderr.max = maxStderr
	cmd.Stdout = stdout
	cmd.Stderr = &stderr
	runErr := cmd.Run()
	if stdout.truncated {
		return stdout.buf.Bytes(), true, 0, nil
	}
	if runErr == nil {
		return stdout.buf.Bytes(), false, 0, nil
	}
	if caller.Err() != nil {
		return nil, false, -1, fmt.Errorf("git %s: %w", args[0], caller.Err())
	}
	if ctx.Err() != nil {
		return nil, false, -1, fmt.Errorf("git %s: %w", args[0], ErrTimeout)
	}
	msg := strings.TrimSpace(stderr.buf.String())
	var exitErr *exec.ExitError
	if errors.As(runErr, &exitErr) {
		return stdout.buf.Bytes(), false, exitErr.ExitCode(), fmt.Errorf("git %s: exit status %d: %s", args[0], exitErr.ExitCode(), msg)
	}
	return nil, false, -1, fmt.Errorf("git %s: %v: %s", args[0], runErr, msg)
}

// checkReadArgs returns ErrSubcommandNotAllowed for arguments the reader
// does not start git with.
func checkReadArgs(args []string) error {
	if len(args) == 0 || !readAllowed[args[0]] {
		sub := ""
		if len(args) > 0 {
			sub = args[0]
		}
		return fmt.Errorf("%w: %q", ErrSubcommandNotAllowed, sub)
	}
	// Only the subcommands that have refused options are checked, and only
	// their arguments before "--", which are options or the revisions the
	// reader validated; other subcommands take user data (a grep query, a
	// path) as arguments.
	if refused := readRefusedOptions[args[0]]; len(refused) > 0 {
		for _, a := range args[1:] {
			if a == "--" {
				break
			}
			for _, opt := range refused {
				if strings.HasPrefix(a, opt) {
					return fmt.Errorf("%w: git %s %q", ErrSubcommandNotAllowed, args[0], a)
				}
			}
		}
	}
	return nil
}

// stream starts git with args in dir, feeds it stdin and hands its stdout to
// read as it comes, so that neither side waits on a full pipe. It has no
// deadline or output cap of its own: ctx bounds the wait for a slot and git,
// and read bounds what it takes. read must not call run or stream, which can
// wait for the slot this call holds.
//
// When read returns before git has ended its output, git's process group is
// killed and read's error is returned. A failure of git's own is reported with
// the end of its stderr: alone when read was content, and beside read's error,
// which stays the one wrapped, when read failed. The error wraps
// ErrSubcommandNotAllowed or, when ctx ended, the context's error.
func (r *readRunner) stream(ctx context.Context, dir string, stdin io.Reader, read func(io.Reader) error, args ...string) error {
	if err := checkReadArgs(args); err != nil {
		return err
	}
	select {
	case r.slots <- struct{}{}:
		defer func() { <-r.slots }()
	case <-ctx.Done():
		return fmt.Errorf("git %s: %w", args[0], ctx.Err())
	}

	cmdCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(cmdCtx, "/bin/sh", append([]string{"-c", oomWrapper, r.gitPath}, args...)...)
	cmd.Dir = dir
	cmd.Env = r.env(dir)
	killGroupOnCancel(cmd)
	cmd.WaitDelay = waitDelay
	cmd.Stdin = stdin
	stderr := &tailWriter{max: maxStderr}
	cmd.Stderr = stderr
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("git %s: %w", args[0], err)
	}
	if err := cmd.Start(); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("git %s: %w", args[0], ctx.Err())
		}
		return fmt.Errorf("git %s: %w", args[0], err)
	}
	stdout := &eofReader{r: pipe}
	readErr := read(stdout)
	// git has ended its output only if read saw the end of it.
	if readErr != nil || !stdout.eof {
		cancel()
	}
	waitErr := cmd.Wait()

	if ctx.Err() != nil && (readErr != nil || waitErr != nil) {
		return fmt.Errorf("git %s: %w", args[0], ctx.Err())
	}
	// The failure is git's own when git had ended its output, which a kill
	// after that cannot change, or when it exited with a code, which a killed
	// process has not.
	var exitErr *exec.ExitError
	own := errors.As(waitErr, &exitErr) && (stdout.eof || exitErr.ExitCode() > 0)
	// Without a kill, anything Wait says counts.
	if !own && (waitErr == nil || readErr != nil || !stdout.eof) {
		return readErr
	}
	gitErr := fmt.Errorf("git %s: %v: %s", args[0], waitErr, strings.TrimSpace(string(stderr.buf)))
	if readErr != nil {
		return fmt.Errorf("%w (%v)", readErr, gitErr)
	}
	return gitErr
}

// eofReader records that r reached its end.
type eofReader struct {
	r   io.Reader
	eof bool
}

func (e *eofReader) Read(p []byte) (int, error) {
	n, err := e.r.Read(p)
	if err == io.EOF {
		e.eof = true
	}
	return n, err
}

// tailWriter keeps the last max bytes written to it: git says what stopped it
// after whatever it warned about.
type tailWriter struct {
	buf []byte
	max int
}

func (w *tailWriter) Write(p []byte) (int, error) {
	w.buf = append(w.buf, p...)
	if over := len(w.buf) - w.max; over > 0 {
		w.buf = append(w.buf[:0], w.buf[over:]...)
	}
	return len(p), nil
}

// env builds git's environment from scratch: nothing from the API's own
// environment reaches git (no tokens), and there is no credential or network
// configuration, since the reader never talks to a remote. GIT_DIR names the
// mirror itself, so a mirror directory that is not a repository fails instead
// of git searching the parent directories and reading whatever repository
// encloses it. The mirror directories belong to the worker's user, so
// safe.directory=* keeps git from refusing them.
func (r *readRunner) env(gitDir string) []string {
	return []string{
		"GIT_DIR=" + gitDir,
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + os.TempDir(),
		"LC_ALL=C",
		"GIT_CONFIG_GLOBAL=/dev/null",
		// /etc/gitconfig could otherwise change the output formats parsed here.
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0",
		// Paths from clients are literal names, never glob or magic pathspecs.
		"GIT_LITERAL_PATHSPECS=1",
		// A partial clone must not turn a read into a network fetch.
		"GIT_NO_LAZY_FETCH=1",
		"GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=safe.directory",
		"GIT_CONFIG_VALUE_0=*",
	}
}

// capWriter stores up to max bytes, drops the rest and calls onFull the first
// time it drops any. Write always reports success, so git is not handed an
// error to react to before onFull kills it.
type capWriter struct {
	buf       bytes.Buffer
	max       int
	truncated bool
	onFull    func()
}

func (w *capWriter) Write(p []byte) (int, error) {
	room := w.max - w.buf.Len()
	if len(p) <= room {
		w.buf.Write(p)
		return len(p), nil
	}
	if room > 0 {
		w.buf.Write(p[:room])
	}
	if !w.truncated {
		w.truncated = true
		if w.onFull != nil {
			w.onFull()
		}
	}
	return len(p), nil
}
