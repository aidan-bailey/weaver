package workers

import (
	"testing"

	"github.com/google/uuid"
)

func TestPayloadRefs(t *testing.T) {
	project, item := uuid.New(), uuid.New()
	tests := []struct {
		name         string
		payload      string
		wantProject  *uuid.UUID
		wantWorkItem *uuid.UUID
	}{
		{"both", `{"project_id":"` + project.String() + `","work_item_id":"` + item.String() + `"}`, &project, &item},
		{"only the project", `{"project_id":"` + project.String() + `"}`, &project, nil},
		{"not a UUID", `{"project_id":"abc","work_item_id":"also not"}`, nil, nil},
		{"not strings", `{"project_id":7,"work_item_id":null}`, nil, nil},
		{"the nil UUID", `{"project_id":"00000000-0000-0000-0000-000000000000"}`, nil, nil},
		{"nested only", `{"data":{"project_id":"` + project.String() + `"}}`, nil, nil},
		{"an array", `[1,2]`, nil, nil},
		{"not JSON", `hello`, nil, nil},
		{"empty", ``, nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, w := payloadRefs([]byte(tt.payload))
			if !sameID(p, tt.wantProject) || !sameID(w, tt.wantWorkItem) {
				t.Errorf("payloadRefs(%s) = %v %v, want %v %v", tt.payload, p, w, tt.wantProject, tt.wantWorkItem)
			}
		})
	}
}

func sameID(a, b *uuid.UUID) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
