package assistant

import "testing"

func TestValidAuth(t *testing.T) {
	for _, ok := range []string{"subscription", "api_key"} {
		if !ValidAuth(ok) {
			t.Errorf("%q rejected", ok)
		}
	}
	for _, bad := range []string{"", "API_KEY", "key", " api_key", "subscription "} {
		if ValidAuth(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
	if AuthSubscription != "subscription" || AuthAPIKey != "api_key" {
		t.Fatalf("constants %q %q", AuthSubscription, AuthAPIKey)
	}
}
