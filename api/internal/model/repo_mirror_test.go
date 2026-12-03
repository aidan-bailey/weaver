package model

import (
	"testing"
	"time"
)

func TestDeriveMirrorStatus(t *testing.T) {
	t1 := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Minute)
	tests := []struct {
		name  string
		state MirrorState
		want  string
	}{
		{"not wanted wins", MirrorState{Wanted: false, HasRow: true, LeaseActive: true, RowStatus: "ok"}, MirrorStatusNone},
		{"no row yet", MirrorState{Wanted: true}, MirrorStatusPending},
		{"lease active", MirrorState{Wanted: true, HasRow: true, LeaseActive: true, RowStatus: "error"}, MirrorStatusSyncing},
		{"requested after attempt", MirrorState{Wanted: true, HasRow: true, RowStatus: "ok", SyncRequestedAt: &t2, LastAttemptAt: &t1}, MirrorStatusPending},
		{"request older than attempt", MirrorState{Wanted: true, HasRow: true, RowStatus: "ok", SyncRequestedAt: &t1, LastAttemptAt: &t2}, MirrorStatusOK},
		{"never attempted", MirrorState{Wanted: true, HasRow: true, RowStatus: "pending"}, MirrorStatusPending},
		{"requested, never attempted", MirrorState{Wanted: true, HasRow: true, RowStatus: "pending", SyncRequestedAt: &t1}, MirrorStatusPending},
		{"error", MirrorState{Wanted: true, HasRow: true, RowStatus: "error", LastAttemptAt: &t1}, MirrorStatusError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := DeriveMirrorStatus(tt.state); got != tt.want {
				t.Errorf("DeriveMirrorStatus() = %q, want %q", got, tt.want)
			}
		})
	}
}
