package repository

import (
	"regexp"
	"strings"
	"testing"
)

// TestUpdateLoomSessionStateQuery_Shape pins what no database is needed to see: the statement
// leaves an ended row alone, keeps both wait columns in CASE expressions, and casts every bare
// parameter inside them. Without a cast Postgres cannot infer the type of `$7` or `$6` in a
// CASE, and the statement fails at run time on every state store, not at compile time.
func TestUpdateLoomSessionStateQuery_Shape(t *testing.T) {
	q := updateLoomSessionStateQuery
	for _, want := range []string{
		"WHERE id = $1 AND ended_at IS NULL",
		"wait_since = CASE",
		"wait_notified_at = CASE",
		"$7::timestamptz",
		"$6::timestamptz",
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
	bare := regexp.MustCompile(`\$[67]\b`)
	cast := regexp.MustCompile(`\$[67]::timestamptz`)
	body := q[start:end]
	if all, casts := len(bare.FindAllString(body, -1)), len(cast.FindAllString(body, -1)); all != casts {
		t.Errorf("%d uses of $6/$7 inside the CASE expressions, %d cast to timestamptz:\n%s", all, casts, body)
	}
}
