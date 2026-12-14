package model

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
)

// itemCheckLo and itemCheckHi are two UUIDs with itemCheckLo < itemCheckHi by
// bytes.Compare, so FindingKey's ordering is checked against a known pair.
var (
	itemCheckLo = uuid.UUID{0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x01}
	itemCheckHi = uuid.UUID{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xfe}
)

func TestFindingKindBothWays(t *testing.T) {
	for _, kind := range []string{FindingDuplicate, FindingOverlap, FindingConflict} {
		if !FindingKindBothWays(kind) {
			t.Errorf("FindingKindBothWays(%q) = false, want true", kind)
		}
	}
	for _, kind := range []string{FindingStale, FindingSelfStale, "", "other"} {
		if FindingKindBothWays(kind) {
			t.Errorf("FindingKindBothWays(%q) = true, want false", kind)
		}
	}
}

func TestValidFindingKind(t *testing.T) {
	for _, kind := range []string{FindingDuplicate, FindingOverlap, FindingConflict, FindingStale, FindingSelfStale} {
		if !ValidFindingKind(kind) {
			t.Errorf("ValidFindingKind(%q) = false, want true", kind)
		}
	}
	for _, kind := range []string{"", "low"} {
		if ValidFindingKind(kind) {
			t.Errorf("ValidFindingKind(%q) = true, want false", kind)
		}
	}
}

func TestFindingKey(t *testing.T) {
	tests := []struct {
		name      string
		kind      string
		subject   uuid.UUID
		other     uuid.UUID
		wantA     uuid.UUID
		wantB     uuid.UUID
		wantSubjA bool
	}{
		{"duplicate, subject is the lower ID", FindingDuplicate, itemCheckLo, itemCheckHi, itemCheckLo, itemCheckHi, true},
		{"duplicate, subject is the higher ID", FindingDuplicate, itemCheckHi, itemCheckLo, itemCheckLo, itemCheckHi, false},
		{"conflict, subject is the higher ID", FindingConflict, itemCheckHi, itemCheckLo, itemCheckLo, itemCheckHi, false},
		{"stale keeps subject first", FindingStale, itemCheckHi, itemCheckLo, itemCheckHi, itemCheckLo, true},
		{"self_stale stores the subject twice", FindingSelfStale, itemCheckLo, itemCheckLo, itemCheckLo, itemCheckLo, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a, b, subjectIsA := FindingKey(tt.kind, tt.subject, tt.other)
			if a != tt.wantA || b != tt.wantB || subjectIsA != tt.wantSubjA {
				t.Errorf("FindingKey(%q, %v, %v) = (%v, %v, %v), want (%v, %v, %v)",
					tt.kind, tt.subject, tt.other, a, b, subjectIsA, tt.wantA, tt.wantB, tt.wantSubjA)
			}
			if FindingKindBothWays(tt.kind) && bytes.Compare(a[:], b[:]) >= 0 {
				t.Errorf("FindingKey(%q) returned a >= b for a both-ways kind", tt.kind)
			}
		})
	}
}

func TestItemCheckItem_Open(t *testing.T) {
	tests := []struct {
		category string
		want     bool
	}{
		{"todo", true},
		{"in_progress", true},
		{"done", false},
		{"cancelled", false},
		{"", false},
	}
	for _, tt := range tests {
		item := ItemCheckItem{Category: tt.category}
		if got := item.Open(); got != tt.want {
			t.Errorf("ItemCheckItem{Category: %q}.Open() = %v, want %v", tt.category, got, tt.want)
		}
	}
}

func TestItemChecksPause_JSONShape(t *testing.T) {
	since := time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)
	retry := since.Add(2 * time.Minute)
	raw, err := json.Marshal(ItemChecksPause{Reason: "rate_limited", Message: "slow down", Since: since, RetryAt: retry})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	var keys map[string]any
	if err := json.Unmarshal(raw, &keys); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	for _, key := range []string{"reason", "message", "since", "retry_at"} {
		if _, ok := keys[key]; !ok {
			t.Errorf("ItemChecksPause JSON %s has no %q key", raw, key)
		}
	}
	if len(keys) != 4 {
		t.Errorf("ItemChecksPause JSON %s has %d keys, want 4", raw, len(keys))
	}
}
