package repository

import (
	"strings"
	"testing"
)

// TestAdminStatsQuery_CountsPeople pins that the admin's user count leaves
// agent users out.
func TestAdminStatsQuery_CountsPeople(t *testing.T) {
	const want = "(SELECT COUNT(*) FROM users WHERE kind = 'person')"
	if !strings.Contains(adminStatsQuery, want) {
		t.Errorf("admin stats query lacks %q: %s", want, adminStatsQuery)
	}
}
