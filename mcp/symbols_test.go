package main

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestAPIErrorKey(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"nil", nil, ""},
		{"keyed", errors.New("path not found (HTTP 404, error_key path_not_found)"), "path_not_found"},
		{"keyed with params", errors.New("ambiguous (HTTP 409, error_key symbol_ambiguous, a=1, b=2)"), "symbol_ambiguous"},
		{"unkeyed API error", errors.New("boom (HTTP 500)"), ""},
		{"a non-JSON body", errors.New("HTTP 502: bad gateway"), ""},
		{"a transport error", errors.New("request failed: connection refused"), ""},
		{"a message that mentions a key", errors.New("saw error_key path_not_found in the text (HTTP 500)"), ""},
		{"a message that mentions a key before the real one", errors.New("saw error_key path_not_found (HTTP 503, error_key code_intelligence_warming)"), "code_intelligence_warming"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := apiErrorKey(tc.err); got != tc.want {
				t.Errorf("apiErrorKey = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSymbolTargetFailure(t *testing.T) {
	for key := range symbolTargetKeys {
		err := fmt.Errorf("about the target (HTTP 404, error_key %s)", key)
		if !symbolTargetFailure(err) {
			t.Errorf("%s is about the target, so the next target runs", key)
		}
	}
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"off", errors.New("off (HTTP 409, error_key code_intelligence_off)")},
		{"warming", errors.New("warming (HTTP 503, error_key code_intelligence_warming)")},
		{"an unknown key", errors.New("new (HTTP 400, error_key a_key_added_later)")},
		{"an unkeyed 500", errors.New("boom (HTTP 500)")},
		{"a missing route", errors.New("HTTP 404: 404 page not found")},
		{"a message that names a target key", errors.New("saw error_key path_not_found (HTTP 500)")},
		{"a transport error", errors.New("request failed: connection refused")},
	} {
		t.Run("stops on "+tc.name, func(t *testing.T) {
			if symbolTargetFailure(tc.err) {
				t.Errorf("%v must stop the repository", tc.err)
			}
		})
	}
}

func TestSymbolRoutesMissing(t *testing.T) {
	if !symbolRoutesMissing(errors.New("HTTP 404: 404 page not found")) {
		t.Errorf("a non-JSON 404 is a missing route")
	}
	for _, err := range []error{
		nil,
		errors.New("path not found (HTTP 404, error_key path_not_found)"),
		errors.New("not found (HTTP 404)"),
		errors.New("HTTP 502: bad gateway"),
	} {
		if symbolRoutesMissing(err) {
			t.Errorf("%v is not a missing route", err)
		}
	}
}

func TestSymbolStopLeft(t *testing.T) {
	stop := errors.New("code intelligence is busy (HTTP 503, error_key code_intelligence_busy)")
	var unanswered []string
	for i := 0; i < 15; i++ {
		unanswered = append(unanswered, fmt.Sprintf("SymbolNumber%02d (pkg/some/deeper/dir/file%02d.go)", i, i))
	}
	line := symbolStopLeft("acme/weaver", stop, unanswered)
	if strings.Contains(line, "\n") {
		t.Errorf("the note must be one line: %q", line)
	}
	advice, list := strings.Index(line, "Use search_code now, or retry in a minute."), strings.Index(line, "Not answered: ")
	if advice < 0 || list < 0 || advice > list {
		t.Errorf("the advice must come before the list: %q", line)
	}
	if !strings.HasPrefix(line, "acme/weaver: Code intelligence stopped answering for this repository: code intelligence is busy") {
		t.Errorf("the note must start with the label and the error: %q", line)
	}
	if len(line) > 1100 {
		t.Errorf("the note is %d bytes, too long for a trailer of %d", len(line), trailerReserve)
	}
	if !strings.Contains(line, " and ") || !strings.HasSuffix(line, " more.") {
		t.Errorf("a list too long to print ends with a count: %q", line)
	}

	t.Run("a server without the routes", func(t *testing.T) {
		line := symbolStopLeft("", errors.New("HTTP 404: 404 page not found"), []string{"a.go", "b.go"})
		want := "This Weaver server has no symbol routes (it is older than the symbol tools). Use search_code. Not answered: a.go, b.go."
		if line != want {
			t.Errorf("got %q, want %q", line, want)
		}
	})
	t.Run("an error with no advice", func(t *testing.T) {
		line := symbolStopLeft("", errors.New("code intelligence is off (HTTP 409, error_key code_intelligence_off)"), []string{"a.go"})
		want := "Code intelligence stopped answering for this repository: code intelligence is off (HTTP 409, error_key code_intelligence_off). Not answered: a.go."
		if line != want {
			t.Errorf("got %q, want %q", line, want)
		}
	})
}
