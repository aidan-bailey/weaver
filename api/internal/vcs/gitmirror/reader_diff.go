package gitmirror

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
)

// diffOptions are the options both of Diff's calls take, so neither config nor
// attributes can change what is parsed: no colour, no external diff driver or
// textconv filter, rename detection and three lines of context.
var diffOptions = []string{"--no-color", "--no-ext-diff", "--no-textconv", "-M", "--unified=3"}

// Diff returns the diff from commit from to commit to, file by file in git's
// order and in loom's shape and limits (session/git/patch.go in loom): each
// file's counts are exact, a file of more than maxDiffFileLines hunk lines
// keeps only its counts (Omitted "lines"), a line is cut at maxDiffLineBytes,
// and once the kept lines reach maxDiffBytes every later file keeps only its
// counts (Omitted "budget"). Both commits must be full object IDs.
//
// The patch is read under an output cap. When it hits the cap, a second call
// lists every file with its status, paths and counts (`--raw --numstat -z`),
// and the files the patch did not read whole come from that list with Omitted
// "budget". Truncated is set when the files are more than maxDiffFiles, or the
// list itself was cut. A timeout or a busy reader on that second call leaves
// the patch's files alone, with Truncated set. The error wraps ErrInvalidRef, ErrRefNotFound or
// ErrMirrorMissing where one applies.
func (r *Reader) Diff(ctx context.Context, repoID uuid.UUID, from, to string) (model.CodeDiff, error) {
	dir, err := r.commitsTarget(repoID, from, to)
	if err != nil {
		return model.CodeDiff{}, err
	}
	out, cut, err := r.runDiff(ctx, dir, r.maxDiffOut, from, to, "--src-prefix=a/", "--dst-prefix=b/")
	if err != nil {
		return model.CodeDiff{}, err
	}
	diff := model.CodeDiff{Files: r.splitPatch(out, cut)}
	if cut {
		index, indexCut, err := r.runDiff(ctx, dir, r.maxDiffIndexOut, from, to, "--raw", "--numstat", "-z")
		switch {
		case errors.Is(err, ErrTimeout) || errors.Is(err, ErrBusy):
			// The files the patch read whole are still a true answer, and a
			// compare that fails for a slow second call hides them all.
			log.Ctx(ctx).Warn().Err(err).Msg("listing the rest of a cut diff failed; answering with the files the patch read")
			diff.Truncated = true
		case err != nil:
			return model.CodeDiff{}, err
		default:
			entries, err := parseDiffIndex(index, indexCut)
			if err != nil {
				return model.CodeDiff{}, fmt.Errorf("reading the diff's file list: %w", err)
			}
			var short bool
			diff.Files, short = alignIndex(diff.Files, entries)
			diff.Truncated = indexCut || short
		}
	}
	if len(diff.Files) > r.maxDiffFiles {
		diff.Files, diff.Truncated = diff.Files[:r.maxDiffFiles], true
	}
	return diff, nil
}

// runDiff runs git diff from from to to with diffOptions and then opts, its
// output capped at maxOut bytes.
func (r *Reader) runDiff(ctx context.Context, dir string, maxOut int, from, to string, opts ...string) ([]byte, bool, error) {
	args := slices.Concat([]string{"diff"}, diffOptions, opts, []string{"--end-of-options", from, to})
	out, cut, code, err := r.runner.run(ctx, dir, maxOut, args...)
	if err != nil {
		if gitUnknownCommit(code, err) {
			return nil, false, fmt.Errorf("%w: %v", ErrRefNotFound, err)
		}
		return nil, false, fmt.Errorf("reading a diff (exit %d): %w", code, err)
	}
	return out, cut, nil
}

// splitPatch splits a patch into its files, in git's order, as loom's
// SplitPatch does, under the reader's limits, and stops after maxDiffFiles+1
// files. cut says the patch was cut at its output cap: its last file, which may
// have lost lines, is left out with the half-written line. Each file is read
// twice: once to count it, and again to keep its lines only when the limits
// let it keep them, so a file that keeps only its counts costs no more.
func (r *Reader) splitPatch(patch []byte, cut bool) []model.CodeDiffFile {
	if cut {
		// Only a file header starts with "diff --git ": a hunk's lines start
		// with their prefix.
		if i := bytes.LastIndex(patch, []byte("\ndiff --git ")); i >= 0 {
			patch = patch[:i+1]
		} else {
			patch = nil
		}
	}
	files := []model.CodeDiffFile{}
	used, spent := 0, false
	p := newPatchLines(patch)
	for p.ok && len(files) <= r.maxDiffFiles {
		if !p.has("diff --git ") {
			p.next()
			continue
		}
		f, hunks := r.splitFile(p)
		_, st := r.walkHunks(p, false)
		f.Added, f.Removed = st.added, st.removed
		switch {
		case st.hunks == 0:
		case st.lines > r.maxDiffFileLines:
			f.Omitted = model.CodeDiffOmittedLines
		case spent || used+st.size > r.maxDiffBytes:
			f.Omitted, spent = model.CodeDiffOmittedBudget, true
		default:
			used += st.size
			f.Hunks, _ = r.walkHunks(&hunks, true)
		}
		files = append(files, f)
	}
	return files
}

// patchLines walks a patch line by line without splitting it.
type patchLines struct {
	rest []byte // the patch from the current line on
	line []byte // the current line, without its newline
	ok   bool   // whether there is a current line
}

func newPatchLines(patch []byte) *patchLines {
	p := &patchLines{rest: patch}
	p.load()
	return p
}

func (p *patchLines) load() {
	p.ok, p.line = len(p.rest) > 0, p.rest
	if i := bytes.IndexByte(p.rest, '\n'); i >= 0 {
		p.line = p.rest[:i]
	}
}

// next moves to the line after the current one.
func (p *patchLines) next() {
	p.rest = p.rest[min(len(p.line)+1, len(p.rest)):]
	p.load()
}

func (p *patchLines) has(prefix string) bool {
	return p.ok && bytes.HasPrefix(p.line, []byte(prefix))
}

// splitFile reads the header lines of the file whose "diff --git" line is p's,
// leaving p on its first hunk header or after the header lines. It returns the
// file, without counts or hunks, and a copy of p at its hunks.
func (r *Reader) splitFile(p *patchLines) (model.CodeDiffFile, patchLines) {
	f := model.CodeDiffFile{Status: model.CodeDiffModified}
	header := string(p.line)
	var oldName, newName string
	named := false
	for p.next(); p.ok && !p.has("@@ ") && !p.has("diff --git "); p.next() {
		l := string(p.line)
		switch {
		case strings.HasPrefix(l, "new file mode "):
			f.Status = model.CodeDiffAdded
		case strings.HasPrefix(l, "deleted file mode "):
			f.Status = model.CodeDiffDeleted
		case strings.HasPrefix(l, "rename from "):
			f.Status, oldName, named = model.CodeDiffRenamed, unquotePath(strings.TrimPrefix(l, "rename from ")), true
		case strings.HasPrefix(l, "rename to "):
			f.Status, newName, named = model.CodeDiffRenamed, unquotePath(strings.TrimPrefix(l, "rename to ")), true
		case strings.HasPrefix(l, "copy from "):
			f.Status, oldName, named = model.CodeDiffCopied, unquotePath(strings.TrimPrefix(l, "copy from ")), true
		case strings.HasPrefix(l, "copy to "):
			f.Status, newName, named = model.CodeDiffCopied, unquotePath(strings.TrimPrefix(l, "copy to ")), true
		case strings.HasPrefix(l, "--- "):
			if name := patchSide(l[4:], "a/"); name != "" {
				oldName, named = name, true
			}
		case strings.HasPrefix(l, "+++ "):
			if name := patchSide(l[4:], "b/"); name != "" {
				newName, named = name, true
			}
		case strings.HasPrefix(l, "Binary files ") && strings.HasSuffix(l, " differ"):
			f.Binary = true
		}
	}
	if !named {
		oldName, newName = headerNames(header)
	}
	switch {
	case f.Status == model.CodeDiffDeleted:
		f.Path = oldName
	case f.Status == model.CodeDiffRenamed || f.Status == model.CodeDiffCopied:
		f.Path, f.OldPath = newName, oldName
	case newName != "":
		f.Path = newName
	default:
		f.Path = oldName
	}
	return f, *p
}

// hunkStats is what walkHunks counts of a file's hunks: the hunks, their lines
// and the changed ones among them, and the bytes the lines would keep (the
// headers, and each line cut at maxDiffLineBytes).
type hunkStats struct {
	hunks, lines, added, removed, size int
}

// walkHunks reads the hunks at p and leaves p after them, counting them, and
// returns them too when keep is set. A header git did not write as one ends
// the file's hunks, and is skipped.
func (r *Reader) walkHunks(p *patchLines, keep bool) ([]model.CodeDiffHunk, hunkStats) {
	var hunks []model.CodeDiffHunk
	var st hunkStats
	for p.has("@@ ") {
		h, ok := r.walkHunk(p, &st, keep)
		if !ok {
			p.next()
			break
		}
		if keep {
			hunks = append(hunks, h)
		}
	}
	return hunks, st
}

// walkHunk reads the hunk whose header is p's line into st, and leaves p after
// it. Its lines are counted by the header's ranges, so an added line that reads
// "+++ x" stays a line. It returns the hunk when keep is set, and false for a
// header it cannot read, leaving p on it.
func (r *Reader) walkHunk(p *patchLines, st *hunkStats, keep bool) (model.CodeDiffHunk, bool) {
	oldLeft, newLeft, ok := hunkCounts(p.line)
	if !ok {
		return model.CodeDiffHunk{}, false
	}
	var h model.CodeDiffHunk
	if keep {
		h.Header = string(p.line)
	}
	st.hunks++
	st.size += len(p.line)
	for p.next(); p.ok; p.next() {
		l := p.line
		switch {
		case len(l) > 0 && l[0] == '\\':
		case oldLeft <= 0 && newLeft <= 0:
			return h, true
		case len(l) == 0 || l[0] == ' ':
			oldLeft, newLeft = oldLeft-1, newLeft-1
		case l[0] == '-':
			oldLeft--
			st.removed++
		case l[0] == '+':
			newLeft--
			st.added++
		default:
			return h, true
		}
		kept, cut := capLine(l, r.maxDiffLineBytes)
		st.lines++
		st.size += len(kept)
		if keep {
			if cut {
				h.Cut = append(h.Cut, len(h.Lines))
			}
			h.Lines = append(h.Lines, string(kept))
		}
	}
	return h, true
}

// hunkCounts reads a hunk header's line counts, "@@ -a[,b] +c[,d] @@" and
// then anything: b and d, or 1 where git leaves one out. It allocates nothing,
// as a regexp match would on every hunk.
func hunkCounts(header []byte) (oldN, newN int, ok bool) {
	rest, ok := bytes.CutPrefix(header, []byte("@@ -"))
	if ok {
		oldN, rest, ok = hunkRangeCount(rest)
	}
	if ok {
		rest, ok = bytes.CutPrefix(rest, []byte(" +"))
	}
	if ok {
		newN, rest, ok = hunkRangeCount(rest)
	}
	if !ok || !bytes.HasPrefix(rest, []byte(" @@")) {
		return 0, 0, false
	}
	return oldN, newN, true
}

// hunkRangeCount reads one range, "start[,count]", from the front of s: its
// count, or 1 without one, and what follows it.
func hunkRangeCount(s []byte) (int, []byte, bool) {
	_, s, ok := leadingNumber(s)
	if !ok {
		return 0, nil, false
	}
	if after, found := bytes.CutPrefix(s, []byte(",")); found {
		return leadingNumber(after)
	}
	return 1, s, true
}

// leadingNumber reads the decimal number at the front of s, of at most 18
// digits so it cannot overflow, and what follows it.
func leadingNumber(s []byte) (int, []byte, bool) {
	n, i := 0, 0
	for ; i < len(s) && '0' <= s[i] && s[i] <= '9'; i++ {
		if i == 18 {
			return 0, nil, false
		}
		n = n*10 + int(s[i]-'0')
	}
	return n, s[i:], i > 0
}

// capLine cuts a line at n bytes, back to a rune boundary. It backs up over
// the three bytes a rune's tail can take at most, and never past byte 1, so a
// line of invalid UTF-8 is cut at n and keeps its leading +, - or space.
func capLine(l []byte, n int) ([]byte, bool) {
	if len(l) <= n {
		return l, false
	}
	cut := n
	for cut > 1 && n-cut < utf8.UTFMax-1 && !utf8.RuneStart(l[cut]) {
		cut--
	}
	if !utf8.RuneStart(l[cut]) {
		cut = n // no rune starts within reach: the bytes are not UTF-8
	}
	return l[:cut], true
}

// patchSide is the path a ---/+++ line names, without its a/ or b/ prefix, or
// "" for /dev/null. Git ends the line with a tab when the path holds a space.
func patchSide(p, prefix string) string {
	p = strings.TrimSuffix(p, "\t")
	if p == "/dev/null" {
		return ""
	}
	return strings.TrimPrefix(unquotePath(p), prefix)
}

// unquotePath undoes git's C-style quoting of a path it quoted.
func unquotePath(p string) string {
	if !strings.HasPrefix(p, `"`) {
		return p
	}
	if s, err := strconv.Unquote(p); err == nil {
		return s
	}
	return p
}

// headerNames reads the two paths of a "diff --git a/<p> b/<q>" line, for a
// file with no ---/+++, rename or copy line (binary, mode-only, empty). Its two
// paths are then the same, which is how an unquoted line whose path holds a
// space splits.
func headerNames(header string) (string, string) {
	rest := strings.TrimPrefix(header, "diff --git ")
	if strings.HasPrefix(rest, `"`) {
		a, after, ok := cutQuoted(rest)
		if !ok {
			return "", ""
		}
		b := strings.TrimPrefix(after, " ")
		if strings.HasPrefix(b, `"`) {
			b, _, _ = cutQuoted(b)
		}
		return strings.TrimPrefix(a, "a/"), strings.TrimPrefix(b, "b/")
	}
	if n := len(rest); n >= 5 && n%2 == 1 {
		half := n / 2
		a, b := rest[:half], rest[half+1:]
		if rest[half] == ' ' && strings.HasPrefix(a, "a/") && strings.HasPrefix(b, "b/") && a[2:] == b[2:] {
			return a[2:], b[2:]
		}
	}
	if i := strings.LastIndex(rest, " b/"); i >= 0 {
		return strings.TrimPrefix(rest[:i], "a/"), rest[i+3:]
	}
	return rest, rest
}

// cutQuoted splits s, which starts with a quoted path, after that path.
func cutQuoted(s string) (string, string, bool) {
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '"':
			name, err := strconv.Unquote(s[:i+1])
			return name, s[i+1:], err == nil
		}
	}
	return "", "", false
}

// indexEntry is one file of `git diff --raw --numstat -z`: its status letter,
// its paths (oldPath only for a rename or copy) and, when its numstat record
// was read, its counts.
type indexEntry struct {
	status         byte
	path, oldPath  string
	counted        bool
	binary         bool
	added, removed int
}

// parseDiffIndex parses `git diff --raw --numstat -z` output: every raw
// record (":<modes> <objects> <status>", then one path, or two for a rename or
// copy), then a numstat record for each, in the same order ("<added>\t
// <removed>\t<path>", or "<added>\t<removed>\t" and the two paths; "-" for a
// binary file's counts). Every field ends with NUL. cut says the output was cut
// at its cap: the half-written field is dropped, and the entries whose numstat
// record was lost are returned uncounted. A record that does not parse, or a
// numstat record naming another file than its raw record, is an error.
func parseDiffIndex(out []byte, cut bool) ([]indexEntry, error) {
	fields := bytes.Split(out, []byte{0})
	// The output ends with NUL, so the last field is empty unless the cut left
	// it half-written; either way it is no field.
	fields = fields[:len(fields)-1]
	next := func() (string, bool) {
		if len(fields) == 0 {
			return "", false
		}
		f := string(fields[0])
		fields = fields[1:]
		return f, true
	}
	var entries []indexEntry
	for len(fields) > 0 && bytes.HasPrefix(fields[0], []byte{':'}) {
		rec, _ := next()
		meta := strings.Fields(rec[1:])
		if len(meta) != 5 || meta[4] == "" {
			return nil, fmt.Errorf("unexpected raw record %q", rec)
		}
		e := indexEntry{status: meta[4][0]}
		var ok bool
		if e.status == 'R' || e.status == 'C' {
			if e.oldPath, ok = next(); ok {
				e.path, ok = next()
			}
		} else {
			e.path, ok = next()
		}
		if !ok {
			if cut {
				break
			}
			return nil, fmt.Errorf("raw record %q lacks its path", rec)
		}
		entries = append(entries, e)
	}
	for k := range entries {
		e := &entries[k]
		rec, ok := next()
		if !ok {
			break
		}
		parts := strings.SplitN(rec, "\t", 3)
		if len(parts) != 3 {
			return nil, fmt.Errorf("unexpected numstat record %q", rec)
		}
		oldPath, path := "", parts[2]
		if path == "" {
			// A rename or copy: its two paths follow.
			if oldPath, ok = next(); ok {
				path, ok = next()
			}
			if !ok {
				break
			}
		}
		if path != e.path || oldPath != e.oldPath {
			return nil, fmt.Errorf("numstat record for %q follows the raw record for %q", path, e.path)
		}
		if parts[0] == "-" && parts[1] == "-" {
			e.binary = true
		} else {
			added, aErr := strconv.Atoi(parts[0])
			removed, rErr := strconv.Atoi(parts[1])
			if aErr != nil || rErr != nil {
				return nil, fmt.Errorf("unexpected numstat record %q", rec)
			}
			e.added, e.removed = added, removed
		}
		e.counted = true
	}
	return entries, nil
}

// alignIndex returns the files a cut patch read whole, as far as the index
// confirms them in order, then every later index entry as a file with its
// counts and Omitted "budget". A typechange is one entry and two patch files (a
// delete, then an add of its path), and the first patch file that does not
// match its entry ends the patch's part. short is set when an entry whose
// counts the index lost ends the list.
func alignIndex(patch []model.CodeDiffFile, index []indexEntry) (files []model.CodeDiffFile, short bool) {
	j, i := 0, 0
	for ; i < len(index); i++ {
		e := index[i]
		need := 1
		if e.status == 'T' {
			need = 2
		}
		if j+need > len(patch) || !patchMatches(patch[j:j+need], e) {
			break
		}
		j += need
	}
	files = append([]model.CodeDiffFile{}, patch[:j]...)
	for _, e := range index[i:] {
		if !e.counted {
			return files, true
		}
		files = append(files, model.CodeDiffFile{
			Path: e.path, OldPath: e.oldPath, Status: indexStatus(e.status),
			Binary: e.binary, Added: e.added, Removed: e.removed,
			Omitted: model.CodeDiffOmittedBudget,
		})
	}
	return files, false
}

// patchMatches reports whether the patch files are the ones index entry e
// lists.
func patchMatches(files []model.CodeDiffFile, e indexEntry) bool {
	for _, f := range files {
		if f.Path != e.path || f.OldPath != e.oldPath {
			return false
		}
	}
	return true
}

// indexStatus maps a raw status letter to loom's: a typechange, and any letter
// loom does not use, is a modification.
func indexStatus(s byte) string {
	switch st := string(s); st {
	case model.CodeDiffAdded, model.CodeDiffDeleted, model.CodeDiffRenamed, model.CodeDiffCopied:
		return st
	}
	return model.CodeDiffModified
}
