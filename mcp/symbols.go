package main

import (
	"fmt"
	"regexp"
	"strings"
)

// Code shared by the symbol tools (get_symbols, find_symbols,
// find_references). The API serves one symbol call at a time per repository,
// each with a deadline, so a repository's targets are asked one after another
// and a call is bounded by maxSymbolTargets, below maxTargets.

const maxSymbolTargets = 20

// checkSymbolTargets refuses no targets and more than maxSymbolTargets,
// before any request. what names the targets ("paths").
func checkSymbolTargets(n int, what string) error {
	if n == 0 {
		return fmt.Errorf("nothing to do: give at least one of %s", what)
	}
	if n > maxSymbolTargets {
		return fmt.Errorf("%d %s in one call; the symbol tools take at most %d, asked one after another. Split it into several calls", n, what, maxSymbolTargets)
	}
	return nil
}

var apiErrorKeyPattern = regexp.MustCompile(`error_key ([A-Za-z0-9_]+)`)

// apiErrorKey returns the key of an error formatAPIError wrote
// ("error_key <key>"), "" when it has none.
func apiErrorKey(err error) string {
	if err == nil {
		return ""
	}
	if m := apiErrorKeyPattern.FindStringSubmatch(err.Error()); m != nil {
		return m[1]
	}
	return ""
}

// symbolTargetKeys are the error keys that are about the target asked, not
// about the repository.
var symbolTargetKeys = map[string]bool{
	"path_not_found":          true,
	"path_not_a_file":         true,
	"invalid_path":            true,
	"invalid_symbol_name":     true,
	"symbol_not_found":        true,
	"symbol_ambiguous":        true,
	"symbol_file_unsupported": true,
	"symbol_answer_too_large": true,
	"symbol_query_failed":     true,
}

// symbolTargetFailure reports whether err is about the target, so the next
// target may run. Every other error, keyed or not, is about the repository.
func symbolTargetFailure(err error) bool {
	return symbolTargetKeys[apiErrorKey(err)]
}

// symbolAnswer is one target's outcome. asked is false for a target left
// unsent after a stop.
type symbolAnswer[T any] struct {
	res   T
	err   error
	asked bool
}

// runSymbolTargets calls fn for targets 0..n-1 of one repository, in order,
// one at a time. It stops at the first error that is not a target failure and
// returns it as stop; that target's answer holds the error, and the targets
// after it have asked == false.
func runSymbolTargets[T any](n int, fn func(i int) (T, error)) (answers []symbolAnswer[T], stop error) {
	answers = make([]symbolAnswer[T], n)
	for i := 0; i < n; i++ {
		res, err := fn(i)
		answers[i] = symbolAnswer[T]{res: res, err: err, asked: true}
		if err != nil && !symbolTargetFailure(err) {
			return answers, err
		}
	}
	return answers, nil
}

// symbolStopNote is the text printed once under a repository that stopped.
// unanswered names the target that met the refusal and those left unsent.
func symbolStopNote(stop error, unanswered []string) string {
	note := "Code intelligence stopped answering for this repository: " + oneLine(stop.Error()) +
		"\nNot answered: " + strings.Join(unanswered, ", ") + "."
	switch apiErrorKey(stop) {
	case "code_intelligence_warming", "code_intelligence_busy", "code_intelligence_not_ready":
		note += " Use search_code now, or retry in a minute."
	}
	return note + "\n\n"
}

// symbolRange is "24-41", or "173" when start == end.
func symbolRange(start, end int) string {
	if start == end {
		return fmt.Sprint(start)
	}
	return fmt.Sprintf("%d-%d", start, end)
}

// cleanSymbolPath trims spaces and leading and trailing slashes, as
// readCodeName does.
func cleanSymbolPath(p string) string {
	return strings.Trim(strings.TrimSpace(p), "/")
}
