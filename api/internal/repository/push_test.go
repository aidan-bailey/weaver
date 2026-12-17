package repository

import (
	"strings"
	"testing"
)

// The push queries run only against Postgres, which no plain Go test here
// reaches (the TestDB_Push* tests do). This pins the clauses the feature
// depends on: one row per endpoint that a second owner takes over, a prune
// that keeps the most recently stored rows, a key pair that is written once,
// and a delete that only reaches the caller's own device.
func TestPushQueries(t *testing.T) {
	for name, c := range map[string]struct {
		query string
		wants []string
	}{
		"upsert": {upsertPushSubscriptionQuery, []string{
			"ON CONFLICT (endpoint) DO UPDATE SET user_id = EXCLUDED.user_id",
			"updated_at = now()",
		}},
		"prune": {prunePushSubscriptionsQuery, []string{
			"ORDER BY updated_at DESC, id DESC LIMIT $2",
		}},
		"ensure keys": {ensurePushKeysQuery, []string{
			"ON CONFLICT (singleton) DO NOTHING",
		}},
		"delete": {deletePushSubscriptionQuery, []string{
			"user_id = $1 AND endpoint = $2",
		}},
	} {
		t.Run(name, func(t *testing.T) {
			for _, want := range c.wants {
				if !strings.Contains(c.query, want) {
					t.Errorf("query lacks %q:\n%s", want, c.query)
				}
			}
		})
	}
}
