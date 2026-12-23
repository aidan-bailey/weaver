package handler

import (
	"net/http"
	"testing"
)

// A comment is edited only through its own item's URL. Through another's, the
// membership checked and the item given the event would be the wrong ones.
func TestUpdateComment_ThroughAnotherProject(t *testing.T) {
	e := newWallEnv(t)
	e.joinAgent()
	id, own := e.commentInOtherProject()
	before := e.eventCount()

	for who, token := range map[string]string{"its author": e.agentKey, "the owner of the project in the URL": e.personKey} {
		if w := e.do(http.MethodPatch, e.itemPath("/comments/"+id), token, `{"body":"rewritten"}`); w.Code != http.StatusNotFound {
			t.Errorf("%s: status %d: %s, want 404", who, w.Code, w.Body.String())
		}
	}
	if got := e.stored(id).Body; got != "elsewhere" {
		t.Errorf("body = %q, want it unchanged", got)
	}
	if n := e.eventCount() - before; n != 0 {
		t.Errorf("the refused edits recorded %d events", n)
	}

	if d := e.data(e.do(http.MethodPatch, own, e.agentKey, `{"body":"edited"}`), http.StatusOK); d["body"] != "edited" {
		t.Errorf("through its own item: body = %v, want the edit", d["body"])
	}
}
