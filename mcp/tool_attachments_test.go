package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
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

// URL-safe base64 and base64 without padding decode to the same bytes as the
// standard form.
func TestAddAttachments_DecodesURLSafeAndUnpaddedBase64(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("acme/TF")
	got := onUpload(t, api)
	raw := []byte{0xfb, 0xff, 0xfe, 0x01} // "+//+AQ==" in the standard alphabet: both special characters, and padding
	forms := []string{
		base64.StdEncoding.EncodeToString(raw), base64.URLEncoding.EncodeToString(raw),
		base64.RawStdEncoding.EncodeToString(raw), base64.RawURLEncoding.EncodeToString(raw),
	}
	entries := make([]any, len(forms))
	for i, f := range forms {
		entries[i] = map[string]any{"item": "acme/TF-7", "filename": fmt.Sprintf("f%d.bin", i), "content_base64": f}
	}
	text, isErr := runTool(t, handleAddAttachments, map[string]any{"attachments": entries})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	if len(*got) != len(forms) {
		t.Fatalf("%d uploads, want %d:\n%s", len(*got), len(forms), text)
	}
	for i, u := range *got {
		if string(u.body) != string(raw) {
			t.Errorf("%q: sent %v, want %v", forms[i], u.body, raw)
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
		{"content type with a line break", []any{entry(map[string]any{"content": "x", "content_type": "text/plain\r\nX-Evil: 1"})}, []string{"attachments[0]", "content_type"}},
		{"content type that is no media type", []any{entry(map[string]any{"content": "x", "content_type": "markdown"})}, []string{"attachments[0]", "content_type"}},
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

// fakeAttachment is one attachment of the fake item: listed with size, and
// served with body when served is set.
type fakeAttachment struct {
	id, filename, contentType string
	size                      int
	body                      []byte
	served                    bool
}

// textAttachment is a served attachment whose listed size is its body's.
func textAttachment(id, filename, body string) fakeAttachment {
	return fakeAttachment{id: id, filename: filename, contentType: "application/octet-stream", size: len(body), body: []byte(body), served: true}
}

// serveAttachments registers the item's attachment listing and the download
// of each served attachment; any other download fails the test.
func serveAttachments(api *fakeAPI, files ...fakeAttachment) {
	list := make([]map[string]any, len(files))
	for i, f := range files {
		list[i] = map[string]any{"id": f.id, "filename": f.filename, "content_type": f.contentType, "size_bytes": f.size}
		if f.served {
			body := f.body
			api.on("GET "+attachmentsRoute+"/"+f.id, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) })
		}
	}
	api.data("GET "+attachmentsRoute, list)
}

func readArgs(entries ...map[string]any) map[string]any {
	list := make([]any, len(entries))
	for i, e := range entries {
		list[i] = e
	}
	return map[string]any{"item": "acme/TF-7", "attachments": list}
}

func TestReadAttachments_ReturnsTextWithLineNumbers(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("acme/TF")
	// Stored as application/octet-stream, as upload_attachment stores every file.
	serveAttachments(api, textAttachment("att1", "spec.md", "# Spec\nline two\n"))

	text, isErr := runTool(t, handleReadAttachments, readArgs(map[string]any{"attachment_id": "att1"}))
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	for _, w := range []string{"## spec.md · att1", "Lines 1-2 of 2", "     1\t# Spec", "     2\tline two"} {
		if !strings.Contains(text, w) {
			t.Errorf("result lacks %q:\n%s", w, text)
		}
	}
}

var continueAt = regexp.MustCompile(`Continue with start_line=(\d+)`)

func TestReadAttachments_PagesALongFile(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("acme/TF")
	var body strings.Builder
	for i := 1; i <= 5000; i++ {
		fmt.Fprintf(&body, "line %04d %s\n", i, strings.Repeat("x", 30))
	}
	serveAttachments(api, textAttachment("att1", "plan.md", body.String()))

	text, _ := runTool(t, handleReadAttachments, readArgs(map[string]any{"attachment_id": "att1"}))
	if len(text) > maxResultChars {
		t.Fatalf("result is %d characters, over %d", len(text), maxResultChars)
	}
	m := continueAt.FindStringSubmatch(text)
	if m == nil {
		t.Fatalf("a cut file names no start_line:\n%.500s", text[max(0, len(text)-500):])
	}
	n, _ := strconv.Atoi(m[1])
	call := fmt.Sprintf(`read_attachments {"item":"acme/TF-7","attachments":[{"attachment_id":"att1","start_line":%d}]}`, n)
	if !strings.Contains(text, call) {
		t.Errorf("result lacks the call that reads the rest, %s:\n%s", call, text[max(0, len(text)-500):])
	}

	next, isErr := runTool(t, handleReadAttachments, readArgs(map[string]any{"attachment_id": "att1", "start_line": n}))
	if isErr {
		t.Fatalf("error result: %.300s", next)
	}
	if want := fmt.Sprintf("%6d\tline %04d", n, n); !strings.Contains(next, want) {
		t.Errorf("the next page lacks %q:\n%.300s", want, next)
	}
	if strings.Contains(next, fmt.Sprintf("%6d\t", n-1)) {
		t.Errorf("the next page repeats line %d", n-1)
	}
}

func TestReadAttachments_ManyFilesStayUnderTheLimitAndNameWhatIsLeftOut(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("acme/TF")
	big := strings.Repeat(strings.Repeat("y", 99)+"\n", 3000)
	serveAttachments(api, textAttachment("att1", "a.md", big), textAttachment("att2", "b.md", big))

	text, _ := runTool(t, handleReadAttachments, readArgs(map[string]any{"attachment_id": "att1"}, map[string]any{"attachment_id": "att2"}))
	if len(text) > maxResultChars {
		t.Fatalf("result is %d characters, over %d", len(text), maxResultChars)
	}
	tail := text[strings.LastIndex(text, "Left out"):]
	for _, w := range []string{"not reached", "b.md (att2)", `{"attachment_id":"att2"}`} {
		if !strings.Contains(tail, w) {
			t.Errorf("the trailer lacks %q:\n%s", w, tail)
		}
	}
}

func TestReadAttachments_BinaryAndOverLimitAreDescribed(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("acme/TF")
	serveAttachments(api,
		fakeAttachment{id: "bin", filename: "shot.png", contentType: "image/png", size: 4, body: []byte{0x89, 'P', 0, 'G'}, served: true},
		fakeAttachment{id: "huge", filename: "dump.log", contentType: "text/plain", size: 2 << 20},
	)

	text, isErr := runTool(t, handleReadAttachments, readArgs(map[string]any{"attachment_id": "bin"}, map[string]any{"attachment_id": "huge"}))
	if isErr {
		t.Fatalf("a described file is an answer, not an error:\n%s", text)
	}
	for _, w := range []string{"shot.png", "image/png", "not text", "dump.log", "over the 1 MiB", "TF-7"} {
		if !strings.Contains(text, w) {
			t.Errorf("result lacks %q:\n%s", w, text)
		}
	}
}

func TestReadAttachments_EmptyFile(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("acme/TF")
	serveAttachments(api, textAttachment("att1", "empty.md", ""))

	text, isErr := runTool(t, handleReadAttachments, readArgs(map[string]any{"attachment_id": "att1"}))
	if isErr || !strings.Contains(text, "The file is empty.") {
		t.Fatalf("want the empty-file answer, got (error %v):\n%s", isErr, text)
	}
}

func TestReadAttachments_OneLongLineIsCut(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("acme/TF")
	serveAttachments(api, textAttachment("att1", "min.json", strings.Repeat("z", 100000)))

	text, _ := runTool(t, handleReadAttachments, readArgs(map[string]any{"attachment_id": "att1"}))
	if len(text) > maxResultChars {
		t.Fatalf("result is %d characters, over %d", len(text), maxResultChars)
	}
	if !strings.Contains(text, "is cut:") || !strings.Contains(text, "     1\tzzz") {
		t.Errorf("a line longer than the room shows its start and says it is cut:\n%.300s", text[max(0, len(text)-300):])
	}
}

func TestReadAttachments_StartLinePastTheEnd(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("acme/TF")
	serveAttachments(api, textAttachment("att1", "spec.md", "a\nb\n"))

	text, _ := runTool(t, handleReadAttachments, readArgs(map[string]any{"attachment_id": "att1", "start_line": 9}))
	if !strings.Contains(text, "No lines in that range; the file has 2 lines.") {
		t.Errorf("result:\n%s", text)
	}
}

func TestReadAttachments_UnknownIDFails(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("acme/TF")
	serveAttachments(api, textAttachment("att1", "spec.md", "a\n"))

	text, isErr := runTool(t, handleReadAttachments, readArgs(map[string]any{"attachment_id": "nope"}))
	if !isErr || !strings.Contains(text, "has no attachment nope") {
		t.Errorf("want an error naming the missing attachment, got (error %v):\n%s", isErr, text)
	}
}

func TestReadAttachments_DownloadOverTheLimitFails(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("acme/TF")
	// The listing says 10 bytes; the body is over the limit.
	serveAttachments(api, fakeAttachment{id: "att1", filename: "liar.md", contentType: "text/plain", size: 10,
		body: []byte(strings.Repeat("a", maxInlineAttachmentBytes+1)), served: true})

	text, isErr := runTool(t, handleReadAttachments, readArgs(map[string]any{"attachment_id": "att1"}))
	if !isErr || !strings.Contains(text, "FAILED") || !strings.Contains(text, "larger than") {
		t.Errorf("want the download refused at the limit, got (error %v):\n%.500s", isErr, text)
	}
}

func TestReadAttachments_RefusesBadArgsBeforeAnyRequest(t *testing.T) {
	cases := []struct {
		name string
		args map[string]any
	}{
		{"no item", map[string]any{"attachments": []any{map[string]any{"attachment_id": "att1"}}}},
		{"no attachments", map[string]any{"item": "acme/TF-7", "attachments": []any{}}},
		{"empty id", readArgs(map[string]any{"attachment_id": " "})},
		{"negative start", readArgs(map[string]any{"attachment_id": "att1", "start_line": -1})},
		{"end before start", readArgs(map[string]any{"attachment_id": "att1", "start_line": 5, "end_line": 2})},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api := newFakeAPI(t)
			if text, isErr := runTool(t, handleReadAttachments, tc.args); !isErr {
				t.Errorf("want an error result, got:\n%s", text)
			}
			if reqs := api.requests(); len(reqs) != 0 {
				t.Errorf("sent %v before refusing", reqs)
			}
		})
	}
}

func TestReadAttachments_Definition(t *testing.T) {
	tool := readAttachmentsTool(setFull)
	if tool.Name != "read_attachments" {
		t.Errorf("defined as %q", tool.Name)
	}
	if !json.Valid(tool.RawInputSchema) {
		t.Fatalf("schema is not valid JSON: %s", tool.RawInputSchema)
	}
	for _, w := range []string{"1 MiB", "start_line"} {
		if !strings.Contains(tool.Description, w) {
			t.Errorf("description lacks %q: %s", w, tool.Description)
		}
	}
	if strings.Contains(string(tool.RawInputSchema), "file_path") {
		t.Error("an inline tool must not take a file_path")
	}
}

// A text file reads the same whatever its line endings: the lines are split on
// the line break, a CR is never shown as part of a line, and one line after the
// numbered lines says what the file does differently.
func TestReadAttachments_LineEndings(t *testing.T) {
	notes := []string{"(CRLF line endings)", "(mixed line endings)", "(no newline at end of file)"}
	cases := []struct {
		name, body string
		wantLines  string   // the numbered lines, whole
		wantNotes  []string // the notes printed after them, in order
	}{
		{"LF with a final newline", "a\nb\n", "     1\ta\n     2\tb\n", nil},
		{"CRLF", "a\r\nb\r\n", "     1\ta\n     2\tb\n", []string{"(CRLF line endings)"}},
		{"mixed", "a\r\nb\nc\r\n", "     1\ta\n     2\tb\n     3\tc\n", []string{"(mixed line endings)"}},
		{"LF without a final newline", "a\nb", "     1\ta\n     2\tb\n", []string{"(no newline at end of file)"}},
		{"CRLF without a final newline", "a\r\nb", "     1\ta\n     2\tb\n", []string{"(CRLF line endings)", "(no newline at end of file)"}},
		{"one line with no newline", "a", "     1\ta\n", []string{"(no newline at end of file)"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			api := newFakeAPI(t)
			api.projects("acme/TF")
			serveAttachments(api, textAttachment("att1", "f.txt", c.body))

			text, isErr := runTool(t, handleReadAttachments, readArgs(map[string]any{"attachment_id": "att1"}))
			if isErr {
				t.Fatalf("error result: %s", text)
			}
			if strings.Contains(text, "\r") {
				t.Errorf("a CR reaches the result: %q", text)
			}
			want := c.wantLines
			for _, n := range c.wantNotes {
				want += n + "\n"
			}
			if !strings.Contains(text, "\n"+want+"\n") {
				t.Errorf("result lacks the lines and notes %q:\n%q", want, text)
			}
			for _, n := range notes {
				if has := strings.Contains(text, n); has != slices.Contains(c.wantNotes, n) {
					t.Errorf("note %q present = %v, want %v:\n%s", n, has, !has, text)
				}
			}
		})
	}
}

// A CRLF file too long for one result is read in pages. The line-ending notes
// describe the whole file, so they follow the numbered lines of the last page
// only; a page cut by the size limit ends with its cut notice.
func TestReadAttachments_CRLFFileCutBySizeNotesOnlyTheLastPage(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("acme/TF")
	var body strings.Builder
	for i := 1; i <= 3000; i++ {
		fmt.Fprintf(&body, "line %04d %s\r\n", i, strings.Repeat("x", 30))
	}
	content := strings.TrimSuffix(body.String(), "\r\n")
	serveAttachments(api, textAttachment("att1", "plan.txt", content))

	start, pages := 1, 0
	for {
		pages++
		if pages > 10 {
			t.Fatal("the file did not end within 10 pages")
		}
		text, isErr := runTool(t, handleReadAttachments, readArgs(map[string]any{"attachment_id": "att1", "start_line": start}))
		if isErr {
			t.Fatalf("page %d: error result: %.300s", pages, text)
		}
		if strings.Contains(text, "\r") {
			t.Errorf("page %d: a CR reaches the result", pages)
		}
		m := continueAt.FindStringSubmatch(text)
		if m == nil {
			if pages == 1 {
				t.Fatal("the file fit in one page; the test needs it cut")
			}
			if !strings.Contains(text, "  3000\tline 3000 "+strings.Repeat("x", 30)+"\n(CRLF line endings)\n(no newline at end of file)\n") {
				t.Errorf("the last page lacks its last line followed by both notes:\n%s", text[max(0, len(text)-500):])
			}
			return
		}
		if strings.Contains(text, "line endings)") || strings.Contains(text, "no newline at end of file") {
			t.Errorf("page %d, cut at line %s, carries a line-ending note:\n%s", pages, m[1], text[max(0, len(text)-500):])
		}
		start, _ = strconv.Atoi(m[1])
	}
}

// A range that stops before the file's last line says nothing of the file's
// final newline, which it does not show.
func TestReadAttachments_RangeBeforeTheEndNotesNoMissingNewline(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("acme/TF")
	serveAttachments(api, textAttachment("att1", "f.txt", "a\r\nb\r\nc"))

	text, isErr := runTool(t, handleReadAttachments, readArgs(map[string]any{"attachment_id": "att1", "end_line": 2}))
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	if !strings.Contains(text, "(CRLF line endings)") || strings.Contains(text, "no newline at end of file") {
		t.Errorf("want the CRLF note and no missing-newline note:\n%s", text)
	}
}
