package main

import (
	"strings"
	"unicode/utf8"

	"github.com/mark3labs/mcp-go/mcp"
)

// Result size. Claude Code saves a tool result over 50,000 characters to a
// file and gives the model the path; Weaver's assistant has no file tools, so
// such a result is lost to it. Every result therefore stays under
// maxResultChars and ends with what it left out and the call that returns it.

const (
	maxResultChars = 40000
	// trailerReserve is kept free for the "left out" trailer.
	trailerReserve = 2000
	// trailerHead starts the trailer and its first note.
	trailerHead = "\n---\nLeft out to keep this result readable:\n- "
	// trailerSpare is what text keeps free past a cut trailer for the line
	// that says more was left out.
	trailerSpare = 40
)

// cutToLines returns the longest prefix of s that ends on a line boundary and
// is at most limit bytes, and whether anything was cut. A first line longer
// than limit is cut mid-line.
func cutToLines(s string, limit int) (string, bool) {
	if len(s) <= limit {
		return s, false
	}
	if limit <= 0 {
		return "", true
	}
	if i := strings.LastIndex(s[:limit], "\n"); i > 0 {
		return s[:i], true
	}
	// Don't split a multi-byte character: cut where a character starts.
	end := limit
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end], true
}

// output builds a read tool's result within the size limit.
type output struct {
	sb      strings.Builder
	leftOut []string
}

// room is how many more bytes of content fit.
func (o *output) room() int {
	return maxResultChars - trailerReserve - o.sb.Len()
}

// add appends block whole when it fits and reports whether it did.
func (o *output) add(block string) bool {
	if len(block) > o.room() {
		return false
	}
	o.sb.WriteString(block)
	return true
}

// addCut appends as much of block as fits, on a line boundary, and reports
// how many bytes it kept and whether it cut any.
func (o *output) addCut(block string) (kept int, cut bool) {
	part, cut := cutToLines(block, o.room())
	o.sb.WriteString(part)
	if cut && part != "" && !strings.HasSuffix(part, "\n") {
		o.sb.WriteString("\n")
	}
	return len(part), cut
}

// left records something the result leaves out, with the call that returns
// it. Keep each note short; the trailer has trailerReserve bytes.
func (o *output) left(note string) {
	o.leftOut = append(o.leftOut, note)
}

// text renders the result with its trailer.
func (o *output) text() string {
	s := o.sb.String()
	if len(o.leftOut) == 0 {
		return s
	}
	trailer := trailerHead + strings.Join(o.leftOut, "\n- ")
	if kept, cut := cutToLines(trailer, maxResultChars-len(s)-trailerSpare); cut {
		trailer = kept + "\n- (more was left out)"
	}
	return s + trailer
}

func (o *output) result() *mcp.CallToolResult {
	return mcp.NewToolResultText(o.text())
}
