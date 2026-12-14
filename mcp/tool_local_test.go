package main

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
)

// handleLogin's success path runs BrowserLogin, which opens the user's
// browser and waits for its callback; it is left untested here for that
// reason. The failure that needs no browser (no WEAVER_URL) is tested.

func TestAdminAndLocalTools_Definitions(t *testing.T) {
	defs := map[string]func(string) mcp.Tool{
		"update_project":          updateProjectTool,
		"save_transition_actions": saveTransitionActionsTool,
		"delete":                  deleteTool,
		"login":                   loginTool,
		"logout":                  logoutTool,
		"upload_attachment":       uploadAttachmentTool,
		"download_attachment":     downloadAttachmentTool,
	}
	for name, define := range defs {
		tool := define(setFull)
		if tool.Name != name {
			t.Errorf("%s: defined as %q", name, tool.Name)
		}
		if !json.Valid(tool.RawInputSchema) {
			t.Errorf("%s: schema is not valid JSON: %s", name, tool.RawInputSchema)
		}
		isBatch := name == "update_project" || name == "save_transition_actions" || name == "delete"
		if isBatch && !strings.Contains(tool.Description, "nothing is rolled back") {
			t.Errorf("%s: a batch tool's description must say nothing is rolled back", name)
		}
	}
	if d := deleteTool(setFull).Description; !strings.Contains(d, "cannot be undone") || !strings.Contains(d, "deletes all its work items") {
		t.Errorf("delete must say deleting an item or project is permanent: %s", d)
	}
}

func TestUploadAttachment_ResolvesAQualifiedItem(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("acme/TF", "default/TF")
	path := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(path, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	api.on("POST /api/v1/acme/projects/TF/items/7/attachments", func(w http.ResponseWriter, r *http.Request) {
		file, header, err := r.FormFile("file")
		if err != nil {
			t.Errorf("no file part: %v", err)
		} else {
			body, _ := io.ReadAll(file)
			if string(body) != "hello" || header.Filename != "notes.txt" {
				t.Errorf("uploaded %q as %q", body, header.Filename)
			}
			// The file-path tool sends what multipart.CreateFormFile always sent.
			if ct := header.Header.Get("Content-Type"); ct != "application/octet-stream" {
				t.Errorf("part Content-Type = %q, want application/octet-stream", ct)
			}
		}
		if c := r.FormValue("comment"); c != "Meeting notes" {
			t.Errorf("comment = %q", c)
		}
		writeAPIData(w, map[string]any{"id": "att1", "filename": "notes.txt", "content_type": "text/plain", "size_bytes": 5, "download_url": "/dl/att1"}, nil)
	})

	text, isErr := runTool(t, handleUploadAttachment, map[string]any{"item": "acme/TF-7", "file_path": path, "comment": "Meeting notes"})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	for _, w := range []string{"Uploaded notes.txt to acme/TF-7 (text/plain, 5 bytes)", "ID: att1", "Download: /dl/att1"} {
		if !strings.Contains(text, w) {
			t.Errorf("result lacks %q:\n%s", w, text)
		}
	}
}

func TestUploadAttachment_RefusesBeforeAnyRequest(t *testing.T) {
	api := newFakeAPI(t)
	for name, args := range map[string]map[string]any{
		"missing file": {"item": "TF-7", "file_path": filepath.Join(t.TempDir(), "absent.txt")},
		"no item":      {"file_path": "/tmp/x"},
		"no path":      {"item": "TF-7"},
	} {
		if text, isErr := runTool(t, handleUploadAttachment, args); !isErr {
			t.Errorf("%s: want a refusal, got %s", name, text)
		}
	}
	if got := api.requests(); len(got) != 0 {
		t.Errorf("made requests: %v", got)
	}
}

func TestUploadAttachment_APIError(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("default/TF")
	path := filepath.Join(t.TempDir(), "big.bin")
	_ = os.WriteFile(path, []byte("x"), 0o600)
	api.fails("POST /api/v1/default/projects/TF/items/7/attachments", http.StatusRequestEntityTooLarge, "file too large")
	text, isErr := runTool(t, handleUploadAttachment, map[string]any{"item": "TF-7", "file_path": path})
	if !isErr || !strings.Contains(text, "file too large") {
		t.Errorf("want the API's message, got %v: %s", isErr, text)
	}
}

func TestDownloadAttachment_ResolvesAQualifiedItem(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("acme/TF", "default/TF")
	api.on("GET /api/v1/acme/projects/TF/items/7/attachments/att1", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("file bytes"))
	})
	dest := filepath.Join(t.TempDir(), "out.bin")

	text, isErr := runTool(t, handleDownloadAttachment, map[string]any{"item": "acme/TF-7", "attachment_id": "att1", "file_path": dest})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	if got, err := os.ReadFile(dest); err != nil || string(got) != "file bytes" {
		t.Errorf("file = %q, %v", got, err)
	}
	if !strings.Contains(text, "Downloaded attachment att1 from acme/TF-7 to "+dest+" (10 bytes)") {
		t.Errorf("result: %s", text)
	}

	if text, isErr := runTool(t, handleDownloadAttachment, map[string]any{"item": "acme/TF-7", "file_path": dest}); !isErr {
		t.Errorf("no attachment_id: want a refusal, got %s", text)
	}
	api.fails("GET /api/v1/acme/projects/TF/items/7/attachments/gone", http.StatusNotFound, "attachment not found")
	if text, isErr := runTool(t, handleDownloadAttachment, map[string]any{"item": "acme/TF-7", "attachment_id": "gone", "file_path": dest}); !isErr || !strings.Contains(text, "attachment not found") {
		t.Errorf("missing attachment: want the API's message, got %v: %s", isErr, text)
	}
}

func TestLogin_NeedsWeaverURL(t *testing.T) {
	t.Setenv("WEAVER_URL", "")
	t.Setenv("WEAVER_API_KEY", "")
	t.Setenv("WEAVER_CONFIG_DIR", t.TempDir())
	text, isErr := runTool(t, handleLogin, map[string]any{})
	if !isErr || !strings.Contains(text, "WEAVER_URL") {
		t.Errorf("want an error naming WEAVER_URL, got %v: %s", isErr, text)
	}
}

func TestLogout_RemovesSavedCredentials(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("WEAVER_CONFIG_DIR", dir)
	if err := SaveCredentials(&Credentials{URL: "http://weaver.test", APIKey: "wvk_x"}); err != nil {
		t.Fatal(err)
	}
	text, isErr := runTool(t, handleLogout, map[string]any{})
	if isErr || text != "Logged out. Credentials removed." {
		t.Errorf("got %v: %s", isErr, text)
	}
	if _, err := os.Stat(filepath.Join(dir, "credentials.json")); !os.IsNotExist(err) {
		t.Errorf("credentials file still there: %v", err)
	}
}
