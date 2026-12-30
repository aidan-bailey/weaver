package codegraph

import (
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strings"
)

const (
	maxCommentLen = 400 // characters
	// maxCommentLines is how many lines of a comment are kept, the nearest ones.
	maxCommentLines = 14
	// maxWalk bounds the lines looked at above one definition. Skipped lines don't count as
	// comment lines, so without it a file of decorators would be walked once for each of them.
	maxWalk = 100
)

var openingMark = regexp.MustCompile(`^(/\*\*?|\*/|\*|//+|#+!?|--)\s?`)

// addComments gives each definition that has no comment the one above it, reading each file
// once. A line past the end of its file is no line. A graph whose text, with its comments, would
// take more than limit bytes when it is stored is ErrTooLarge.
func addComments(g *Graph, code fs.FS, limit int) error {
	size := g.leastStored()
	tooLarge := func() error {
		if size > limit {
			return fmt.Errorf("%w: storing it would take more than %d bytes", ErrTooLarge, limit)
		}
		return nil
	}
	if err := tooLarge(); err != nil {
		return err
	}
	inFile := make(map[string][]int)
	for i, n := range g.Nodes {
		if n.Line > 0 {
			inFile[n.Path] = append(inFile[n.Path], i)
		}
	}
	for file, nodes := range inFile {
		data, err := fs.ReadFile(code, file)
		if errors.Is(err, fs.ErrNotExist) {
			continue // the graph stands without this file's comments
		}
		if err != nil {
			return fmt.Errorf("reading the code for its comments: %w", err)
		}
		lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
		above := make(map[int]string) // by line, as many nodes can share one
		for _, i := range nodes {
			n := &g.Nodes[i]
			if n.Line > len(lines) {
				n.Line = 0
				continue
			}
			if n.Comment != "" {
				continue
			}
			comment, seen := above[n.Line]
			if !seen {
				comment = commentAbove(lines, n.Line)
				above[n.Line] = comment
			}
			n.Comment = comment
			size += len(comment)
			if err := tooLarge(); err != nil {
				return err
			}
		}
	}
	return nil
}

// commentAbove is the comment directly above the definition on a line (1-based, at most
// len(lines)), without its marks and joined into one line.
func commentAbove(lines []string, line int) string {
	var found []string
	for i := line - 2; i >= 0 && i >= line-1-maxWalk && len(found) < maxCommentLines; i-- {
		text := strings.TrimSpace(lines[i])
		if isSkipped(text) {
			continue
		}
		// Any other "export default" line is a definition, even one that ends as a comment does.
		if strings.HasPrefix(text, "export default") || !isCommentLine(text) {
			break
		}
		// Slices of the line, cut before they are joined: every definition under a long line
		// reads it, and none of them may copy it.
		text = strings.TrimSuffix(text[len(openingMark.FindString(text)):], "*/")
		found = append(found, cut(strings.TrimSpace(text), maxCommentLen))
	}
	slices.Reverse(found)
	comment := strings.TrimSpace(strings.Join(found, " "))
	comment = strings.ToValidUTF8(strings.ReplaceAll(comment, "\r", " "), "\uFFFD")
	// A clone, because a comment of one line would otherwise keep its whole file in memory.
	return strings.Clone(cut(comment, maxCommentLen))
}

// isSkipped reports whether a line belongs to the definition under it, so that the comment may
// be above the line: a decorator, a Rust attribute, or an "export default" that the next line
// completes.
func isSkipped(text string) bool {
	if strings.HasPrefix(text, "export default") {
		return text == "export default" || strings.HasSuffix(text, "(")
	}
	return strings.HasPrefix(text, "@") || strings.HasPrefix(text, "#[") || strings.HasPrefix(text, "#![")
}

func isCommentLine(text string) bool {
	for _, mark := range []string{"//", "#", "*", "/*", "--"} {
		if strings.HasPrefix(text, mark) {
			return true
		}
	}
	return strings.HasSuffix(text, "*/")
}

// cut returns the first n characters of s, in memory of their own when that is not all of it.
func cut(s string, n int) string {
	for i := range s {
		if n == 0 {
			return strings.Clone(s[:i])
		}
		n--
	}
	return s
}
