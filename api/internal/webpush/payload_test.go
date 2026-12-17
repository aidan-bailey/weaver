package webpush

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestPayload_DeclarativeShape(t *testing.T) {
	body, err := Payload(Notification{Title: "T", Body: "B", Navigate: "https://w/x", Tag: "t"})
	if err != nil {
		t.Fatalf("Payload: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("payload is not JSON: %v", err)
	}
	want := map[string]any{
		"web_push": float64(8030),
		"notification": map[string]any{
			"title": "T", "body": "B", "navigate": "https://w/x", "tag": "t",
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("payload = %s, want %v", body, want)
	}
}
