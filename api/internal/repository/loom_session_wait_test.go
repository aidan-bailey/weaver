package repository

import (
	"regexp"
	"strings"
	"testing"
	"time"
)

// TestUpdateLoomSessionStateQuery_Shape pins what no database is needed to see: the statement
// leaves an ended row alone, stores loom's since as text (`$6`) beside the read time (`$7`),
// keeps both wait columns in CASE expressions, and casts every bare parameter inside them.
// Without a cast Postgres cannot infer the type of `$7` or `$8` in a CASE, and the statement
// fails at run time on every state store, not at compile time.
func TestUpdateLoomSessionStateQuery_Shape(t *testing.T) {
	q := updateLoomSessionStateQuery
	for _, want := range []string{
		"WHERE id = $1 AND ended_at IS NULL",
		"status_since = NULLIF($6, '')",
		"synced_at = $7",
		"wait_since = CASE",
		"wait_notified_at = CASE",
		"$7::timestamptz",
		"$8::timestamptz",
	} {
		if !strings.Contains(q, want) {
			t.Errorf("the statement lacks %q:\n%s", want, q)
		}
	}

	if strings.Contains(q, "LEAST(") {
		t.Errorf("the wait start must not be capped at now (a since ahead of the clock must compare equal to itself):\n%s", q)
	}

	// Everything from the first CASE to the WHERE is a wait expression.
	start := strings.Index(q, "wait_since = CASE")
	end := strings.Index(q, "WHERE id = $1")
	if start < 0 || end < start {
		t.Fatalf("cannot find the CASE expressions in:\n%s", q)
	}
	bare := regexp.MustCompile(`\$[78]\b`)
	cast := regexp.MustCompile(`\$[78]::timestamptz`)
	body := q[start:end]
	if all, casts := len(bare.FindAllString(body, -1)), len(cast.FindAllString(body, -1)); all != casts {
		t.Errorf("%d uses of $7/$8 inside the CASE expressions, %d cast to timestamptz:\n%s", all, casts, body)
	}
	if strings.Contains(body, "$6") {
		t.Errorf("the wait expressions read $6, loom's since as text; they compare the parsed $8:\n%s", body)
	}
}

// TestParseLoomSince pins how loom's since becomes the wait's `$8`: RFC 3339 with fractional
// seconds and an offset reads as the same instant in UTC; blank or unparseable is nil (NULL).
func TestParseLoomSince(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   string
		want *time.Time
	}{
		{"offset with fractional seconds", "2026-12-03T12:00:05.5+02:00", func() *time.Time {
			v := time.Date(2026, 12, 3, 10, 0, 5, 500_000_000, time.UTC)
			return &v
		}()},
		{"blank", "", nil},
		{"unparseable", "yesterday", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := parseLoomSince(tc.in)
			switch {
			case tc.want == nil && got != nil:
				t.Fatalf("parseLoomSince(%q) = %v, want nil", tc.in, got)
			case tc.want != nil && (got == nil || !got.Equal(*tc.want) || got.Location() != time.UTC):
				t.Fatalf("parseLoomSince(%q) = %v, want %v in UTC", tc.in, got, tc.want)
			}
		})
	}
}

// TestSessionWaitsPredicate_SharedByFeedAndClaim pins that the Feed's query and the check's
// claim hold one waits predicate, and that the claim keeps the Feed's other conditions: a
// session being closed, an inactive assignee, and a wait already told are all left out.
func TestSessionWaitsPredicate_SharedByFeedAndClaim(t *testing.T) {
	for name, q := range map[string]string{"needsYouForUserQuery": needsYouForUserQuery, "claimDueWaitsQuery": claimDueWaitsQuery} {
		if !strings.Contains(q, loomSessionWaitsSQL) {
			t.Errorf("%s lacks loomSessionWaitsSQL %q", name, loomSessionWaitsSQL)
		}
	}
	for _, want := range []string{
		"ls.close_requested_at IS NULL", "u.is_active", "ls.wait_notified_at IS NULL", "RETURNING",
	} {
		if !strings.Contains(claimDueWaitsQuery, want) {
			t.Errorf("claimDueWaitsQuery lacks %q", want)
		}
	}
}

// TestNeedsYouForUserQuery_TextUnchanged pins the Feed's statement byte for byte, so that
// building it from loomSessionWaitsSQL changes nothing the database sees. Its second branch is
// the one closing session the Feed lists, a close that waits on a question; the claim
// (claimDueWaitsQuery) has no such branch and tells no closing session.
func TestNeedsYouForUserQuery_TextUnchanged(t *testing.T) {
	const tail = `
	  AND (
	    (ls.close_requested_at IS NULL AND (ls.session_group = 'needs_you' OR (ls.session_group = 'your_turn' AND ls.verdict = 'done')))
	    OR (ls.close_requested_at IS NOT NULL AND ls.close_step = 'wrapping_up' AND NOT ls.close_skip_wrap_up
	        AND ls.close_wrap_up_sent_at >= ls.close_requested_at AND ls.status = 'Prompting')
	  )
	ORDER BY (ls.session_group = 'needs_you' OR ls.close_requested_at IS NOT NULL) DESC, ls.created_at DESC`
	if want := assignedActiveSessionsSelect + tail; needsYouForUserQuery != want {
		t.Errorf("needsYouForUserQuery changed:\n got: %q\nwant: %q", needsYouForUserQuery, want)
	}
}
