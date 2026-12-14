package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

const attachmentsRoute = "/api/v1/acme/projects/TF/items/7/attachments"

// uploaded is one file part the fake API received.
type uploaded struct {
	filename, contentType, comment string
	body                           []byte
}

// onUpload answers the item's upload route, recording each part, and gives
// each upload the ID att<n>.
func onUpload(t *testing.T, api *fakeAPI) *[]uploaded {
	t.Helper()
	var got []uploaded
	api.on("POST "+attachmentsRoute, func(w http.ResponseWriter, r *http.Request) {
		file, header, err := r.FormFile("file")
		if err != nil {
			t.Errorf("no file part: %v", err)
			writeAPIError(w, http.StatusBadRequest, "no file")
			return
		}
		body, _ := io.ReadAll(file)
		got = append(got, uploaded{header.Filename, header.Header.Get("Content-Type"), r.FormValue("comment"), body})
		writeAPIData(w, map[string]any{
			"id": fmt.Sprintf("att%d", len(got)), "filename": header.Filename,
			"content_type": header.Header.Get("Content-Type"), "size_bytes": len(body),
		}, nil)
	})
	return &got
}

func TestAddAttachments_UploadsTextAsGiven(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("acme/TF")
	got := onUpload(t, api)
	content := "# Spec\n\nno trailing newline"

	text, isErr := runTool(t, handleAddAttachments, map[string]any{"attachments": []any{
		map[string]any{"item": "acme/TF-7", "filename": "spec.md", "content": content, "comment": "Design"},
	}})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	if len(*got) != 1 {
		t.Fatalf("%d uploads, want 1", len(*got))
	}
	u := (*got)[0]
	if string(u.body) != content {
		t.Errorf("uploaded %q, want %q", u.body, content)
	}
	if u.filename != "spec.md" || u.contentType != "text/markdown; charset=utf-8" || u.comment != "Design" {
		t.Errorf("uploaded as %q, type %q, comment %q", u.filename, u.contentType, u.comment)
	}
	for _, w := range []string{"Done: 1 of 1.", "TF-7: added spec.md", "ID att1"} {
		if !strings.Contains(text, w) {
			t.Errorf("result lacks %q:\n%s", w, text)
		}
	}
}

func TestAddAttachments_DecodesBase64(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("acme/TF")
	got := onUpload(t, api)
	raw := []byte{0x89, 'P', 'N', 'G', 0, 1}
	enc := base64.StdEncoding.EncodeToString(raw)
	var wrapped strings.Builder
	for i := 0; i < len(enc); i += 4 {
		wrapped.WriteString(enc[i:min(i+4, len(enc))] + "\n")
	}

	text, isErr := runTool(t, handleAddAttachments, map[string]any{"attachments": []any{
		map[string]any{"item": "acme/TF-7", "filename": "shot.png", "content_base64": wrapped.String()},
		map[string]any{"item": "acme/TF-7", "filename": "shot.bin", "content_base64": enc, "content_type": "image/x-test"},
	}})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	if len(*got) != 2 {
		t.Fatalf("%d uploads, want 2:\n%s", len(*got), text)
	}
	for i, wantType := range []string{"image/png", "image/x-test"} {
		u := (*got)[i]
		if string(u.body) != string(raw) {
			t.Errorf("upload %d: sent %v, want %v", i, u.body, raw)
		}
		if u.contentType != wantType {
			t.Errorf("upload %d: type %q, want %q", i, u.contentType, wantType)
		}
	}
}

func TestAddAttachments_FilenameReachesTheAPIUnchanged(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("acme/TF")
	got := onUpload(t, api)
	names := []string{`spec "v2".md`, "план.md"}
	var entries []any
	for _, n := range names {
		entries = append(entries, map[string]any{"item": "acme/TF-7", "filename": n, "content": "x"})
	}

	if text, isErr := runTool(t, handleAddAttachments, map[string]any{"attachments": entries}); isErr {
		t.Fatalf("error result: %s", text)
	}
	if len(*got) != len(names) {
		t.Fatalf("%d uploads, want %d", len(*got), len(names))
	}
	for i, n := range names {
		if (*got)[i].filename != n {
			t.Errorf("filename %q reached the API as %q", n, (*got)[i].filename)
		}
	}
}

func TestAddAttachments_RefusesBadBatchesBeforeAnyRequest(t *testing.T) {
	entry := func(fields map[string]any) map[string]any {
		e := map[string]any{"item": "acme/TF-7", "filename": "spec.md"}
		for k, v := range fields {
			if v == nil {
				delete(e, k)
			} else {
				e[k] = v
			}
		}
		return e
	}
	tooMany := make([]any, maxTargets+1)
	for i := range tooMany {
		tooMany[i] = entry(map[string]any{"content": "x"})
	}
	cases := []struct {
		name    string
		entries []any
		want    []string
	}{
		{"no entries", []any{}, []string{"nothing to do"}},
		{"too many", tooMany, []string{"the limit is 200"}},
		{"both contents", []any{entry(map[string]any{"content": "x", "content_base64": "eA=="})}, []string{"attachments[0]"}},
		{"neither content", []any{entry(nil)}, []string{"attachments[0]"}},
		{"no item", []any{entry(map[string]any{"item": "", "content": "x"})}, []string{"attachments[0]"}},
		{"no filename", []any{entry(map[string]any{"filename": nil, "content": "x"})}, []string{"attachments[0]"}},
		{"bad base64", []any{entry(map[string]any{"content_base64": "@@@"})}, []string{"attachments[0]", "base64"}},
		{"over the limit", []any{entry(map[string]any{"content": strings.Repeat("x", maxInlineAttachmentBytes+1)})}, []string{"attachments[0]", "1 MiB"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api := newFakeAPI(t)
			text, isErr := runTool(t, handleAddAttachments, map[string]any{"attachments": tc.entries})
			if !isErr {
				t.Fatalf("want an error result, got:\n%.300s", text)
			}
			for _, w := range tc.want {
				if !strings.Contains(text, w) {
					t.Errorf("error lacks %q: %.300s", w, text)
				}
			}
			if reqs := api.requests(); len(reqs) != 0 {
				t.Errorf("sent %v before refusing", reqs)
			}
		})
	}
}

func TestAddAttachments_OneFailureDoesNotStopTheRest(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("acme/TF")
	api.fails("POST /api/v1/acme/projects/TF/items/6/attachments", http.StatusNotFound, "work item not found")
	onUpload(t, api)

	text, isErr := runTool(t, handleAddAttachments, map[string]any{"attachments": []any{
		map[string]any{"item": "acme/TF-6", "filename": "a.md", "content": "a"},
		map[string]any{"item": "acme/TF-7", "filename": "b.md", "content": "b"},
	}})
	if isErr {
		t.Fatalf("one upload succeeded, so the result is not an error:\n%s", text)
	}
	for _, w := range []string{"Done: 1 of 2; 1 failed", "FAILED acme/TF-6 a.md", "TF-7: added b.md"} {
		if !strings.Contains(text, w) {
			t.Errorf("result lacks %q:\n%s", w, text)
		}
	}
}

func TestAddAttachments_Definition(t *testing.T) {
	tool := addAttachmentsTool(setFull)
	if tool.Name != "add_attachments" {
		t.Errorf("defined as %q", tool.Name)
	}
	if !json.Valid(tool.RawInputSchema) {
		t.Fatalf("schema is not valid JSON: %s", tool.RawInputSchema)
	}
	for _, w := range []string{"1 MiB", "nothing is rolled back"} {
		if !strings.Contains(tool.Description, w) {
			t.Errorf("description lacks %q: %s", w, tool.Description)
		}
	}
	if strings.Contains(string(tool.RawInputSchema), "file_path") {
		t.Error("an inline tool must not take a file_path")
	}
}
