package repository

import (
	"strings"
	"testing"
)

func TestCIScopeReposQuery_DoesNotSelectTheToken(t *testing.T) {
	if strings.Contains(ciScopeReposQuery, "token_enc") {
		t.Errorf("ciScopeReposQuery selects the access token, which the CI pages never use: %s", ciScopeReposQuery)
	}
	// scanSourceRepo reads positionally, so the NULL must keep the token's place.
	if got, want := strings.Count(ciScopeRepoColumns, ","), strings.Count(sourceRepoColumns, ","); got != want {
		t.Errorf("ciScopeRepoColumns has %d commas, sourceRepoColumns %d: a column was lost", got, want)
	}
	if !strings.Contains(ciScopeRepoColumns, "sr.provider, NULL::text,") {
		t.Errorf("ciScopeRepoColumns does not put NULL where the token column was: %s", ciScopeRepoColumns)
	}
}
