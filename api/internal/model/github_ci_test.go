package model

import "testing"

func strp(s string) *string { return &s }

func TestCIState(t *testing.T) {
	tests := []struct {
		status     string
		conclusion *string
		want       string
	}{
		{"queued", nil, CIStateRunning},
		{"in_progress", nil, CIStateRunning},
		{"waiting", nil, CIStateRunning},
		{"in_progress", strp("success"), CIStateRunning},
		{"completed", strp("success"), CIStateSucceeded},
		{"completed", strp("failure"), CIStateFailed},
		{"completed", strp("timed_out"), CIStateFailed},
		{"completed", strp("startup_failure"), CIStateFailed},
		{"completed", strp("cancelled"), CIStateCancelled},
		{"completed", strp("skipped"), CIStateOther},
		{"completed", strp("neutral"), CIStateOther},
		{"completed", strp("action_required"), CIStateOther},
		{"completed", strp("stale"), CIStateOther},
		{"completed", nil, CIStateOther},
	}
	for _, tc := range tests {
		name := tc.status
		if tc.conclusion != nil {
			name += "/" + *tc.conclusion
		}
		t.Run(name, func(t *testing.T) {
			if got := CIState(tc.status, tc.conclusion); got != tc.want {
				t.Errorf("CIState(%q, %v) = %q, want %q", tc.status, tc.conclusion, got, tc.want)
			}
		})
	}
}

func TestCILogWanted(t *testing.T) {
	tests := []struct {
		name       string
		conclusion *string
		want       bool
	}{
		{"failure", strp("failure"), true},
		{"timed_out", strp("timed_out"), true},
		{"nil", nil, false},
		{"cancelled", strp("cancelled"), false},
		{"success", strp("success"), false},
		{"startup_failure", strp("startup_failure"), false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := CILogWanted(tc.conclusion); got != tc.want {
				t.Errorf("CILogWanted(%v) = %v, want %v", tc.conclusion, got, tc.want)
			}
		})
	}
}
