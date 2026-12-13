package repository

import (
	"strings"
	"testing"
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
