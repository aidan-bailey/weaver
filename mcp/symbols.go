package main

import (
	"errors"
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
// before any request. what names the targets ("paths"). The graph tools, which
// ask one after another too, use it.
func checkSymbolTargets(n int, what string) error {
	if n == 0 {
		return fmt.Errorf("nothing to do: give at least one of %s", what)
	}
	if n > maxSymbolTargets {
		return fmt.Errorf("%d %s in one call; this tool takes at most %d, asked one after another. Split it into several calls", n, what, maxSymbolTargets)
	}
	return nil
}

// apiErrorKeyPattern is the suffix formatAPIError writes after a keyed
// error's message, "(HTTP 409, error_key symbol_ambiguous, ...)", for an error
// that is only its text. It is anchored to that suffix, so a message that
// mentions "error_key" is not read.
var apiErrorKeyPattern = regexp.MustCompile(`\(HTTP \d+, error_key ([A-Za-z0-9_]+)`)

// apiErrorKey returns the key of an API error, "" when it has none. An
// APIError says it itself, so nothing its message quotes can pose as one.
func apiErrorKey(err error) string {
	if err == nil {
		return ""
	}
	var api *APIError
	if errors.As(err, &api) {
		return api.Key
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

// runSymbolTargets calls fn for targets 0..n-1 of one repository, stopping at
// the first error that is not a symbol target's failure.
func runSymbolTargets[T any](n int, fn func(i int) (T, error)) (answers []symbolAnswer[T], stop error) {
	return runTargets(n, symbolTargetFailure, fn)
}

// runTargets calls fn for targets 0..n-1 of one repository, in order, one at a
// time. It stops at the first error that aboutTarget does not take as the
// target's own and returns it as stop; that target's answer holds the error,
// and the targets after it have asked == false.
func runTargets[T any](n int, aboutTarget func(error) bool, fn func(i int) (T, error)) (answers []symbolAnswer[T], stop error) {
	answers = make([]symbolAnswer[T], n)
	for i := 0; i < n; i++ {
		res, err := fn(i)
		answers[i] = symbolAnswer[T]{res: res, err: err, asked: true}
		if err != nil && !aboutTarget(err) {
			return answers, err
		}
	}
	return answers, nil
}

// symbolRoutesMissing reports whether err says the server has no symbol
// routes. The API's own errors are JSON and read "<message> (HTTP 404...)";
// doRequest formats a body that is not JSON as "HTTP <status>: <body>", which
// is what a server older than the routes answers for them.
func symbolRoutesMissing(err error) bool {
	return err != nil && strings.HasPrefix(err.Error(), "HTTP 404:")
}

// symbolStopHead says why a repository stopped. The error's own text is
// printed whole (through oneLine), except for a server without the routes.
func symbolStopHead(stop error) string {
	if symbolRoutesMissing(stop) {
		return "This Weaver server has no symbol routes (it is older than the symbol tools). Use search_code."
	}
	return "Code intelligence stopped answering for this repository: " + oneLine(stop.Error())
}

// symbolStopAdvice is what to do after a stop that is worth retrying.
func symbolStopAdvice(stop error) string {
	switch apiErrorKey(stop) {
	case "code_intelligence_warming", "code_intelligence_busy", "code_intelligence_not_ready":
		return "Use search_code now, or retry in a minute."
	}
	return ""
}

// symbolStopPermanent reports whether a repository's stop will not clear on
// a retry: code intelligence switched off, no language in the repository that
// a server reads, or a server without the routes. A warming, busy or
// not-ready repository is worth asking again.
func symbolStopPermanent(stop error) bool {
	switch apiErrorKey(stop) {
	case "code_intelligence_off", "code_intelligence_unsupported":
		return true
	}
	return symbolRoutesMissing(stop)
}

const (
	// restCallMax is the longest call to the rest a trailer prints.
	restCallMax = 1200
	// trailerNotesRoom is what the trailer's notes may take of trailerReserve:
	// the rest is its heading, the line separators and the short advice lines.
	trailerNotesRoom = trailerReserve - 400
	// restCallFixedText is what the two lines of a list of targets not reached
	// ("... not reached: " and "call ... again with the ... in the order named
	// above") take apart from the list, with their separators.
	restCallFixedText = 120
)

// restCallRoom is how many bytes find_symbols' trailer can give the call
// that returns the rest beside the stop notes it holds (symbolStopLeft), at
// most restCallMax; the notes after the call keep the rest. A stop's note
// says what to do, so the call gives way to it.
func restCallRoom(stopNotes ...string) int {
	room := trailerNotesRoom
	for _, n := range stopNotes {
		room -= len(n) + len("\n- ")
	}
	return min(restCallMax, max(room, 300))
}

// trailerNotesHold is how many bytes a trailer's notes always have, joined
// by their separators, before text cuts it: a result's body takes at most
// maxResultChars - trailerReserve, and the trailer's heading and its spare
// take the rest.
const trailerNotesHold = trailerReserve - trailerSpare - len(trailerHead)

// restCallLines are the trailer's lines that return the targets a get_symbols
// or find_references result left out, sized to what the trailer holds after
// the stop notes ahead of them. They are the whole call when it fits; else the
// call over the longest prefix of the targets that fits beside a line saying
// how many more were left out of it; else, when not even one target fits, the
// targets listed and a line asking to call again. prefix starts the call's
// line, call renders the call over the first k targets, labels name the
// targets and noun is their plural.
func restCallLines(tool, prefix, noun string, labels []string, call func(k int) string, stopNotes ...string) []string {
	room := trailerNotesHold
	for _, n := range stopNotes {
		room -= len(n) + len("\n- ")
	}
	n := len(labels)
	if line := prefix + call(n); len(line) <= room {
		return []string{line}
	}
	for k := n - 1; k > 0; k-- {
		line := prefix + call(k)
		head := fmt.Sprintf("%d more %s were left out of that call: ", n-k, noun)
		const tail = "; ask for them next"
		// capList passes its limit by at most " and NN more".
		limit := room - len(line) - len("\n- ") - len(head) - len(tail) - len(" and 20 more")
		if limit <= 0 {
			continue
		}
		more := head + capList(labels[k:], limit) + tail
		if len(line)+len("\n- ")+len(more) <= room {
			return []string{line, more}
		}
	}
	return []string{
		noun + " not reached: " + capList(labels, max(room-restCallFixedText, 200)),
		"call " + tool + " again with the " + noun + " not reached, in the order named above",
	}
}

// symbolStopNote is the text printed once under a repository that stopped.
// unanswered names the target that met the refusal and those left unsent.
func symbolStopNote(stop error, unanswered []string) string {
	note := symbolStopHead(stop) + "\nNot answered: " + strings.Join(unanswered, ", ") + "."
	if advice := symbolStopAdvice(stop); advice != "" {
		note += " " + advice
	}
	return note + "\n\n"
}

// capList joins items with ", ", ending the list with " and N more" when it
// would pass limit bytes. The first item is always kept.
func capList(items []string, limit int) string {
	var sb strings.Builder
	for i, it := range items {
		it = strings.Join(strings.Fields(it), " ")
		if i > 0 && sb.Len()+len(", ")+len(it) > limit {
			fmt.Fprintf(&sb, " and %d more", len(items)-i)
			break
		}
		if i > 0 {
			sb.WriteString(", ")
		}
		sb.WriteString(it)
	}
	return sb.String()
}

// symbolStopLeft is a stop's note for the trailer of a result that had no
// room for it: one line, the error and the advice first and the targets that
// were not answered last, so a cut cannot lose the way out. label, when not
// empty, names the repository the stop is about.
func symbolStopLeft(label string, stop error, unanswered []string) string {
	line := symbolStopHead(stop)
	if !strings.HasSuffix(line, ".") {
		line += "."
	}
	if advice := symbolStopAdvice(stop); advice != "" {
		line += " " + advice
	}
	line += " Not answered: " + capList(unanswered, 600) + "."
	if label != "" {
		line = label + ": " + line
	}
	return line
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
