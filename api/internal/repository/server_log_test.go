package repository

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

func TestServerLogWriteQuery_Shape(t *testing.T) {
	for _, want := range []string{
		"jsonb_to_recordset($1::jsonb)",
		"ON CONFLICT (id) DO NOTHING",
		`"time" timestamptz`,
	} {
		if !strings.Contains(serverLogWriteQuery, want) {
			t.Errorf("serverLogWriteQuery lacks %q", want)
		}
	}
}

func TestServerLogDeleteOlderThanQuery_Shape(t *testing.T) {
	for _, want := range []string{"ORDER BY id LIMIT $2", "o.logged_at < $1"} {
		if !strings.Contains(serverLogDeleteOlderThanQuery, want) {
			t.Errorf("serverLogDeleteOlderThanQuery lacks %q", want)
		}
	}
}

func TestServerLogDeleteOldestQuery_Shape(t *testing.T) {
	for _, want := range []string{"ORDER BY id LIMIT $1", "before < $2", "RETURNING size_bytes"} {
		if !strings.Contains(serverLogDeleteOldestQuery, want) {
			t.Errorf("serverLogDeleteOldestQuery lacks %q", want)
		}
	}
}

// fullServerLogFilter sets every field of the filter.
func fullServerLogFilter() model.ServerLogFilter {
	id, from, to := uuid.New(), time.Now(), time.Now()
	return model.ServerLogFilter{
		From: &from, To: &to, Kinds: []string{"api"}, ActorTypes: []string{"user"}, UserID: &id, KeyID: &id,
		Method: "GET", StatusClasses: []int{4, 5}, Q: `x'; DROP TABLE server_logs; --`, RequestID: "req-1",
		Item: "ACME-1", SessionID: &id, Outcome: "error", NamespaceID: &id, Cursor: &id, Limit: 25,
	}
}

func TestBuildServerLogListQuery_NoFilter(t *testing.T) {
	q, args := buildServerLogListQuery(model.ServerLogFilter{})
	if strings.Contains(q, "WHERE") || !strings.Contains(q, "ORDER BY id DESC LIMIT $1") {
		t.Errorf("query = %s", q)
	}
	if len(args) != 1 || args[0] != model.DefaultServerLogPageLimit+1 {
		t.Errorf("args = %v, want only the default limit plus one", args)
	}
}

// Every user-supplied value is a bound parameter: none appears in the text,
// and every placeholder has an argument.
func TestBuildServerLogListQuery_BindsEveryValue(t *testing.T) {
	f := fullServerLogFilter()
	q, args := buildServerLogListQuery(f)
	for _, want := range []string{
		"logged_at >= $", "logged_at <= $", "kind = ANY($", "actor_type = ANY($", "user_id = $", "key_id = $",
		"method = $", "status / 100 = ANY($", "name ILIKE $", "path ILIKE $", "ESCAPE", "request_id = $",
		"item_display_id = $", "(session_id = $", "conversation_id = $", "outcome = $", "namespace_id = $",
		"id < $", "ORDER BY id DESC LIMIT $",
	} {
		if !strings.Contains(q, want) {
			t.Errorf("query lacks %q:\n%s", want, q)
		}
	}
	for _, leaked := range []string{"DROP", "req-1", "ACME-1", "GET"} {
		if strings.Contains(q, leaked) {
			t.Errorf("query text holds the value %q:\n%s", leaked, q)
		}
	}
	for i := 1; i <= len(args); i++ {
		if !strings.Contains(q, "$"+strconv.Itoa(i)) {
			t.Errorf("parameter $%d is never used:\n%s", i, q)
		}
	}
	if strings.Contains(q, "$"+strconv.Itoa(len(args)+1)) {
		t.Errorf("query uses a parameter past its %d arguments:\n%s", len(args), q)
	}
	if args[len(args)-1] != 26 {
		t.Errorf("last argument = %v, want limit+1 = 26", args[len(args)-1])
	}
}

// The time range is also an ID range, which the primary key serves: without
// it a sparse list reads every row, since logged_at has no index.
func TestBuildServerLogListQuery_TimeRangeBoundsTheIDs(t *testing.T) {
	from := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	to := from.Add(time.Hour)
	q, args := buildServerLogListQuery(model.ServerLogFilter{From: &from, To: &to})
	for _, want := range []string{"logged_at >= $", "logged_at <= $", "id >= $", "id < $"} {
		if !strings.Contains(q, want) {
			t.Errorf("query lacks %q:\n%s", want, q)
		}
	}
	var gotLow, gotHigh any
	for _, a := range args {
		if id, ok := a.(uuid.UUID); ok {
			if gotLow == nil {
				gotLow = id
			} else {
				gotHigh = id
			}
		}
	}
	if gotLow != model.ServerLogIDFloor(from.Add(-time.Second)) || gotHigh != model.ServerLogIDFloor(to.Add(time.Second)) {
		t.Errorf("id bounds = %v, %v; want the floors of from-1s and to+1s", gotLow, gotHigh)
	}

	q, _ = buildServerLogListQuery(model.ServerLogFilter{From: &from})
	if !strings.Contains(q, "id >= $") || strings.Contains(q, "id < $") {
		t.Errorf("from alone should bound the IDs from below only:\n%s", q)
	}
	q, _ = buildServerLogListQuery(model.ServerLogFilter{To: &to})
	if strings.Contains(q, "id >= $") || !strings.Contains(q, "id < $") {
		t.Errorf("to alone should bound the IDs from above only:\n%s", q)
	}
}

func TestBuildServerLogListQuery_NoNamespaceAndLikeEscaping(t *testing.T) {
	q, _ := buildServerLogListQuery(model.ServerLogFilter{NoNamespace: true})
	if !strings.Contains(q, "namespace_id IS NULL") || strings.Contains(q, "namespace_id = ") {
		t.Errorf("query = %s", q)
	}
	_, args := buildServerLogListQuery(model.ServerLogFilter{Q: `100%_\`})
	if args[0] != `%100\%\_\\%` {
		t.Errorf("pattern = %v, want %%100\\%%\\_\\\\%%", args[0])
	}
}

func TestBuildServerLogListQuery_LimitBounds(t *testing.T) {
	for _, c := range []struct{ in, want int }{
		{0, 51}, {-1, 51}, {10, 11}, {200, 201}, {5000, 201},
	} {
		_, args := buildServerLogListQuery(model.ServerLogFilter{Limit: c.in})
		if args[len(args)-1] != c.want {
			t.Errorf("limit %d: query limit = %v, want %d", c.in, args[len(args)-1], c.want)
		}
	}
}
