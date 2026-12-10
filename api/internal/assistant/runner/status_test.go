package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// fakeStatus makes the TestMain fake claude answer --version and
// auth status from the given fixture.
func fakeStatus(t *testing.T, fixture string) {
	t.Helper()
	t.Setenv("GO_WANT_FAKE_CLAUDE", "1")
	abs, err := filepath.Abs(filepath.Join("testdata", fixture))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_AUTH_FILE", abs)
}

func TestProbeStatus_SignedIn(t *testing.T) {
	fakeStatus(t, "auth_status.json")
	st := ProbeStatus(context.Background(), os.Args[0], os.Environ())
	if !st.SignedIn || st.Version != "2.1.334" || st.Error != "" {
		t.Fatalf("status %+v", st)
	}
}

func TestProbeStatus_SignedOut(t *testing.T) {
	fakeStatus(t, "auth_status_signed_out.json")
	st := ProbeStatus(context.Background(), os.Args[0], os.Environ())
	if st.SignedIn || st.Version != "2.1.334" {
		t.Fatalf("status %+v", st)
	}
}

func TestProbeStatus_MissingBinary(t *testing.T) {
	st := ProbeStatus(context.Background(), filepath.Join(t.TempDir(), "no-claude"), os.Environ())
	if st.SignedIn || st.Error == "" {
		t.Fatalf("status %+v", st)
	}
}

// With a key in the environment, claude auth status reads as signed in for any
// key; the probe strips it, so signed_in describes the subscription alone.
func TestProbeStatus_IgnoresAPIKey(t *testing.T) {
	fakeStatus(t, "auth_status_signed_out.json")
	st := ProbeStatus(context.Background(), os.Args[0], SubscriptionEnv(append(os.Environ(), "ANTHROPIC_API_KEY=sk-x")))
	if st.SignedIn || st.Version != "2.1.334" {
		t.Fatalf("status %+v", st)
	}
}
