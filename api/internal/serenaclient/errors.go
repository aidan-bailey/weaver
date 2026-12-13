// Package serenaclient reads code-symbol answers from a Serena instance, over
// MCP, and turns Serena's text into model types.
package serenaclient

import (
	"errors"
	"strings"
)

// The errors a query can end in. The handler maps each to a status and an
// error key.
var (
	ErrUnavailable     = errors.New("code intelligence is not available")
	ErrBusy            = errors.New("code intelligence is busy")
	ErrWarming         = errors.New("code intelligence is still working on an earlier query")
	ErrNotReady        = errors.New("code intelligence is not ready")
	ErrUnsupported     = errors.New("no supported language in this repository")
	ErrPathNotFound    = errors.New("path not found")
	ErrSymbolNotFound  = errors.New("symbol not found")
	ErrAmbiguous       = errors.New("several symbols match")
	ErrFileUnsupported = errors.New("no language server reads this file")
	ErrTooLarge        = errors.New("answer too large")
	ErrQuery           = errors.New("query failed")
	ErrBadAnswer       = errors.New("unrecognised answer from serena")
)

// NotReadyError says the repository's instance is not ready, and in which
// state it is.
type NotReadyError struct{ State string }

func (e *NotReadyError) Error() string {
	if e.State == "" {
		return ErrNotReady.Error()
	}
	return ErrNotReady.Error() + " (" + e.State + ")"
}

func (e *NotReadyError) Is(target error) bool { return target == ErrNotReady }

// AmbiguousError says a name matched several symbols. Candidates are their name
// paths, in Serena's order.
type AmbiguousError struct{ Candidates []string }

func (e *AmbiguousError) Error() string {
	if len(e.Candidates) == 0 {
		return ErrAmbiguous.Error()
	}
	return ErrAmbiguous.Error() + ": " + strings.Join(e.Candidates, ", ")
}

func (e *AmbiguousError) Is(target error) bool { return target == ErrAmbiguous }

// QueryError is a tool error Serena gave that no other error names. Text is
// Serena's text with the "Error executing tool" prefix and the checkout's
// path removed.
type QueryError struct{ Text string }

func (e *QueryError) Error() string { return ErrQuery.Error() + ": " + e.Text }

func (e *QueryError) Is(target error) bool { return target == ErrQuery }
