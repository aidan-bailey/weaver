package model

import (
	"testing"

	"github.com/google/uuid"
)

func TestProjectScope_Accessors(t *testing.T) {
	nsX, nsY := uuid.New(), uuid.New()
	a := ScopedProject{ProjectID: uuid.New(), ProjectKey: "A", NamespaceID: nsX}
	b := ScopedProject{ProjectID: uuid.New(), ProjectKey: "B", NamespaceID: nsX}
	c := ScopedProject{ProjectID: uuid.New(), ProjectKey: "C", NamespaceID: nsY}
	scope := &ProjectScope{Projects: []ScopedProject{a, b, c}}

	ids := scope.IDs()
	if len(ids) != 3 || ids[0] != a.ProjectID || ids[2] != c.ProjectID {
		t.Errorf("IDs = %v", ids)
	}
	if got := scope.ByID()[b.ProjectID]; got.ProjectKey != "B" {
		t.Errorf("ByID[b] = %+v", got)
	}
	nsIDs := scope.NamespaceIDs()
	if len(nsIDs) != 2 || nsIDs[0] != nsX || nsIDs[1] != nsY {
		t.Errorf("NamespaceIDs = %v, want 2 distinct", nsIDs)
	}
}
