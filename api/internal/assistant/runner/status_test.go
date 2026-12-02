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
	st := ProbeStatus(context.Background(), os.Args[0])
	if !st.SignedIn || st.Version != "2.1.334" || st.Error != "" {
		t.Fatalf("status %+v", st)
	}
}

func TestProbeStatus_SignedOut(t *testing.T) {
	fakeStatus(t, "auth_status_signed_out.json")
	st := ProbeStatus(context.Background(), os.Args[0])
	if st.SignedIn || st.Version != "2.1.334" {
		t.Fatalf("status %+v", st)
	}
}

func TestProbeStatus_MissingBinary(t *testing.T) {
	st := ProbeStatus(context.Background(), filepath.Join(t.TempDir(), "no-claude"))
	if st.SignedIn || st.Error == "" {
		t.Fatalf("status %+v", st)
	}
}
