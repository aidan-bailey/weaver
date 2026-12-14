package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

func TestItemFindingsReader_OffReadsNothing(t *testing.T) {
	store := &fakeItemFindingStore{findings: []model.ItemFinding{testFinding("P", 2)}}
	cases := map[string]*ItemFindingsReader{
		"nil store": NewItemFindingsReader(nil, itemChecksFlag(true)),
		"nil flag":  NewItemFindingsReader(store, nil),
		"flag off":  NewItemFindingsReader(store, itemChecksFlag(false)),
	}
	for name, r := range cases {
		got, err := r.OpenFindings(context.Background(), uuid.New())
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got == nil || len(got) != 0 {
			t.Errorf("%s: want an empty non-nil slice, got %#v", name, got)
		}
	}
	if store.listCalls != 0 {
		t.Errorf("store was queried %d times while off", store.listCalls)
	}
}

func TestItemFindingsReader_OnListsOpen(t *testing.T) {
	store := &fakeItemFindingStore{findings: []model.ItemFinding{testFinding("P", 2)}}
	r := NewItemFindingsReader(store, itemChecksFlag(true))
	got, err := r.OpenFindings(context.Background(), uuid.New())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != store.findings[0].ID {
		t.Errorf("got %v", got)
	}
	if store.listCalls != 1 || store.listedIncludeDismissed {
		t.Errorf("calls = %d, includeDismissed = %v", store.listCalls, store.listedIncludeDismissed)
	}

	boom := errors.New("db down")
	r = NewItemFindingsReader(&fakeItemFindingStore{listErr: boom}, itemChecksFlag(true))
	_, err = r.OpenFindings(context.Background(), uuid.New())
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), "listing open findings") {
		t.Errorf("want a wrapped store error, got %v", err)
	}
}
