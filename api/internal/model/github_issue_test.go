package model

import (
	"testing"
	"time"
)

func TestDeriveIssueSyncStatus(t *testing.T) {
	t1 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Minute)
	tests := []struct {
		name string
		row  IssueSyncRow
		want string
	}{
		{"no row", IssueSyncRow{}, IssueSyncPending},
		{"no row wins over an active lease", IssueSyncRow{LeaseActive: true, RowStatus: "ok"}, IssueSyncPending},
		{"lease active", IssueSyncRow{HasRow: true, LeaseActive: true, RowStatus: "error"}, IssueSyncSyncing},
		{"never attempted", IssueSyncRow{HasRow: true, RowStatus: "ok"}, IssueSyncPending},
		{"requested after attempt", IssueSyncRow{HasRow: true, RowStatus: "ok", SyncRequestedAt: &t2, LastAttemptAt: &t1}, IssueSyncPending},
		{"request older than attempt", IssueSyncRow{HasRow: true, RowStatus: "ok", SyncRequestedAt: &t1, LastAttemptAt: &t2}, IssueSyncOK},
		{"empty row status", IssueSyncRow{HasRow: true, LastAttemptAt: &t1}, IssueSyncPending},
		{"ok", IssueSyncRow{HasRow: true, RowStatus: "ok", LastAttemptAt: &t1}, IssueSyncOK},
		{"error", IssueSyncRow{HasRow: true, RowStatus: "error", LastAttemptAt: &t1}, IssueSyncError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := DeriveIssueSyncStatus(tt.row); got != tt.want {
				t.Errorf("DeriveIssueSyncStatus() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestValidGitHubIssueWork(t *testing.T) {
	for v, want := range map[string]bool{
		GitHubIssueWorkNone: true, GitHubIssueWorkTodo: true, GitHubIssueWorkInProgress: true,
		GitHubIssueWorkDone: true, "": false, "cancelled": false, "Done": false,
	} {
		if got := ValidGitHubIssueWork(v); got != want {
			t.Errorf("ValidGitHubIssueWork(%q) = %v, want %v", v, got, want)
		}
	}
}
