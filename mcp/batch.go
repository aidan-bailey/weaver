package main

import (
	"fmt"
	"strings"
	"sync"

	"github.com/mark3labs/mcp-go/mcp"
)

// Batches. Every tool that takes one thing takes a list. A call acts on at
// most maxTargets targets, counted across nested lists; reads run in parallel
// and writes in order, one API request per element, with no rollback.

const (
	maxTargets      = 200
	readConcurrency = 8
	maxLineChars    = 400
)

// checkTargets refuses an empty batch and one over maxTargets, before
// anything runs. what names the targets ("items", "comments").
func checkTargets(n int, what string) error {
	if n == 0 {
		return fmt.Errorf("nothing to do: give at least one of %s", what)
	}
	if n > maxTargets {
		return fmt.Errorf("%d %s in one call; the limit is %d. Split it into several calls", n, what, maxTargets)
	}
	return nil
}

// parallelMap runs fn for 0..n-1 with at most readConcurrency at once and
// returns the results in order. Only reads use it.
func parallelMap[T any](n int, fn func(i int) T) []T {
	out := make([]T, n)
	sem := make(chan struct{}, readConcurrency)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			out[i] = fn(i)
		}()
	}
	wg.Wait()
	return out
}

// report collects one line per element of a write batch.
type report struct {
	lines             []string
	done, failed, cut int
}

func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > maxLineChars {
		s = s[:maxLineChars] + "…"
	}
	return s
}

// ok records an element that succeeded.
func (r *report) ok(format string, args ...any) {
	r.done++
	r.lines = append(r.lines, "- "+oneLine(fmt.Sprintf(format, args...)))
}

// fail records an element that failed; what names it and err says why.
func (r *report) fail(what string, err error) {
	r.failed++
	r.lines = append(r.lines, "- FAILED "+oneLine(what+": "+err.Error()))
}

// skip records an element left undone because one it depends on failed.
func (r *report) skip(what, why string) {
	r.failed++
	r.lines = append(r.lines, "- SKIPPED "+oneLine(what+": "+why))
}

// note adds a line that is neither a success nor a failure (a warning the API
// returned with a success).
func (r *report) note(format string, args ...any) {
	r.lines = append(r.lines, "  "+oneLine(fmt.Sprintf(format, args...)))
}

// result renders the report. The call is an MCP error only when no element
// succeeded.
func (r *report) result() *mcp.CallToolResult {
	var sb strings.Builder
	total := r.done + r.failed
	if r.failed == 0 {
		fmt.Fprintf(&sb, "Done: %d of %d.\n", r.done, total)
	} else {
		fmt.Fprintf(&sb, "Done: %d of %d; %d failed or skipped. Nothing was rolled back.\n", r.done, total, r.failed)
	}
	body := strings.Join(r.lines, "\n")
	if kept, cut := cutToLines(body, maxResultChars-sb.Len()-200); cut {
		body = kept + "\n(more lines left out)"
	}
	sb.WriteString(body)
	if r.done == 0 {
		return mcp.NewToolResultError(sb.String())
	}
	return mcp.NewToolResultText(sb.String())
}
