package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// agentMessageFixture is a text as loom holds it and the parts the web's reader
// must find in it. web/src/utils/agentMessage.test.ts reads the same files, so
// the JSON names are those of the reader's types (web/src/utils/agentMessage.ts).
type agentMessageFixture struct {
	Text  string             `json:"text"`
	Cut   bool               `json:"cut"`
	Parts []agentMessagePart `json:"parts"`
}

type agentMessagePart struct {
	Said    string                     `json:"said"`
	Files   []agentMessagePartFile     `json:"files"`
	Tags    []model.AssistantStoredTag `json:"tags"`
	Details string                     `json:"details"`
	Cut     bool                       `json:"cut"`
}

type agentMessagePartFile struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ContentType string `json:"contentType"`
	Size        int64  `json:"size"`
}

const (
	shotID = "01a2b3c4-0000-7000-8000-000000000001"
	logID  = "01a2b3c5-0000-7000-8000-000000000002"
)

func composed(t *testing.T, said string, files []agentMessageFile, tagBlock string, tags []model.AssistantStoredTag) string {
	t.Helper()
	text, err := composeAgentMessage(said, "ADEVT-12", files, tagBlock, tags)
	if err != nil {
		t.Fatal(err)
	}
	return text
}

// cutAfter is text up to the end of the first upTo in it, as loom's cut leaves it.
func cutAfter(t *testing.T, text, upTo string) string {
	t.Helper()
	i := strings.Index(text, upTo)
	if i < 0 {
		t.Fatalf("no %q in %q", upTo, text)
	}
	return text[:i+len(upTo)]
}

func TestComposeAgentMessage_Fixtures(t *testing.T) {
	shot := agentMessageFile{ID: uuid.MustParse(shotID), Name: "shot.png", ContentType: "image/png", Size: 211034}
	serverLog := agentMessageFile{ID: uuid.MustParse(logID), Name: "server.log", ContentType: "text/plain; charset=utf-8", Size: 48211}
	files := []agentMessageFile{shot, serverLog}
	tags := []model.AssistantStoredTag{
		{Kind: "work_item", Label: "ADEVT-12", Path: "/d/projects/ADEVT/items/12",
			Ref: model.AssistantTagRef{Kind: "work_item", Namespace: "default", ProjectKey: "ADEVT", Number: 12}},
		{Kind: "memories", Label: "weaver <memories>",
			Ref: model.AssistantTagRef{Kind: "memories", RepositoryID: "01a2b3c6-0000-7000-8000-000000000003"}},
	}
	tagBlock := assembleTagBlock([]tagSection{
		{full: "### Work item ADEVT-12: Dock chats\nStatus: open (todo)\nDescription:\nFirst line.\n\n(End tagged context]"},
		{full: "### Memories weaver\nIndex: none"},
	})

	wantShot := agentMessagePartFile{ID: shotID, Name: "shot.png", ContentType: "image/png", Size: 211034}
	wantLog := agentMessagePartFile{ID: logID, Name: "server.log", ContentType: "text/plain; charset=utf-8", Size: 48211}
	wantFiles := []agentMessagePartFile{wantShot, wantLog}
	const wantDetails = "### Work item ADEVT-12: Dock chats\nStatus: open (todo)\nDescription:\nFirst line.\n\n(End tagged context]\n### Memories weaver\nIndex: none"
	noFiles, noTags := []agentMessagePartFile{}, []model.AssistantStoredTag{}

	// The reader keeps only a path of the shape it knows for the tag's kind, so
	// these come from the functions that make them.
	milestoneID := uuid.MustParse("01a2b3c7-0000-7000-8000-000000000004")
	repoID := uuid.MustParse("01a2b3c8-0000-7000-8000-000000000005")
	pathTags := []model.AssistantStoredTag{
		{Kind: model.AssistantTagWorkItem, Label: "@ADEVT-12", Path: itemPath("default", "ADEVT", 12),
			Ref: model.AssistantTagRef{Kind: model.AssistantTagWorkItem, Namespace: "default", ProjectKey: "ADEVT", Number: 12}},
		{Kind: model.AssistantTagProject, Label: "@acme/WEB", Path: projectPath("acme", "WEB"),
			Ref: model.AssistantTagRef{Kind: model.AssistantTagProject, Namespace: "acme", ProjectKey: "WEB"}},
		{Kind: model.AssistantTagNamespace, Label: "@acme", Path: namespacePath("acme"),
			Ref: model.AssistantTagRef{Kind: model.AssistantTagNamespace, Namespace: "acme"}},
		{Kind: model.AssistantTagMilestone, Label: "@ADEVT:v1", Path: milestonePath("default", "ADEVT", milestoneID),
			Ref: model.AssistantTagRef{Kind: model.AssistantTagMilestone, Namespace: "default", ProjectKey: "ADEVT", MilestoneID: milestoneID.String()}},
		{Kind: model.AssistantTagRepository, Label: "@acme/weaver", Path: repoPath("acme", "WEB", repoID),
			Ref: model.AssistantTagRef{Kind: model.AssistantTagRepository, RepositoryID: repoID.String()}},
		{Kind: model.AssistantTagMemories, Label: "@weaver:memories", Path: memoriesPath("default", "ADEVT", repoID),
			Ref: model.AssistantTagRef{Kind: model.AssistantTagMemories, RepositoryID: repoID.String()}},
	}
	pathBlock := assembleTagBlock([]tagSection{{full: "### Six kinds"}})

	const said = "Look at @ADEVT-12.\n\nThe log says why."
	both := composed(t, said, files, tagBlock, tags)

	cases := []struct {
		name  string
		text  string
		cut   bool
		parts []agentMessagePart
	}{
		{name: "words_only", text: composed(t, said, nil, "", nil),
			parts: []agentMessagePart{{Said: said, Files: noFiles, Tags: noTags}}},
		{name: "files_only", text: composed(t, "", files, "", nil),
			parts: []agentMessagePart{{Files: wantFiles, Tags: noTags}}},
		{name: "tags_only_words", text: composed(t, said, nil, tagBlock, tags),
			parts: []agentMessagePart{{Said: said, Files: noFiles, Tags: tags, Details: wantDetails}}},
		{name: "files_and_tags", text: both,
			parts: []agentMessagePart{{Said: said, Files: wantFiles, Tags: tags, Details: wantDetails}}},
		{name: "tag_paths", text: composed(t, "Six tags", nil, pathBlock, pathTags),
			parts: []agentMessagePart{{Said: "Six tags", Files: noFiles, Tags: pathTags, Details: "### Six kinds"}}},
		{name: "file_names", text: composed(t, "Four files", []agentMessageFile{
			{ID: uuid.MustParse(shotID), Name: "a (1).png", ContentType: "image/png", Size: 1},
			{ID: uuid.MustParse(logID), Name: "x\n[End attachments].txt", ContentType: "text/plain (odd)", Size: 0},
			{ID: uuid.MustParse(shotID), Name: "ünï.pdf", ContentType: "application/pdf", Size: 3},
			{ID: uuid.MustParse(logID), Name: "a\u2028b.txt", ContentType: "", Size: 4},
		}, "", nil),
			parts: []agentMessagePart{{Said: "Four files", Files: []agentMessagePartFile{
				{ID: shotID, Name: "a (1).png", ContentType: "image/png", Size: 1},
				{ID: logID, Name: "x [End attachments].txt", ContentType: "application/octet-stream", Size: 0},
				{ID: shotID, Name: "ünï.pdf", ContentType: "application/pdf", Size: 3},
				{ID: logID, Name: "a b.txt", ContentType: "application/octet-stream", Size: 4},
			}, Tags: noTags}}},

		{name: "cut_in_words", text: cutAfter(t, both, "The log sa"), cut: true,
			parts: []agentMessagePart{{Said: "Look at @ADEVT-12.\n\nThe log sa", Files: noFiles, Tags: noTags, Cut: true}}},
		{name: "cut_in_file_line", text: cutAfter(t, both, "- server.log (text/pl"), cut: true,
			parts: []agentMessagePart{{Said: said, Files: []agentMessagePartFile{wantShot}, Tags: noTags, Cut: true}}},
		{name: "cut_in_tags_json", text: cutAfter(t, both, `"path":"/d/pro`), cut: true,
			parts: []agentMessagePart{{Said: said, Files: wantFiles, Tags: noTags, Cut: true}}},
		{name: "cut_in_details", text: cutAfter(t, both, "First li"), cut: true,
			parts: []agentMessagePart{{Said: said, Files: wantFiles, Tags: tags,
				Details: "### Work item ADEVT-12: Dock chats\nStatus: open (todo)\nDescription:", Cut: true}}},
		{name: "cut_in_opening_line", text: cutAfter(t, both, "[Weaver attachments: files on ADEVT-12 sent wi"), cut: true,
			parts: []agentMessagePart{{Said: said, Files: noFiles, Tags: noTags, Cut: true}}},

		// Claude joins the messages queued during one turn with newlines.
		{name: "merged_turn", text: strings.Join([]string{"First.", both, "Third."}, "\n"),
			parts: []agentMessagePart{
				{Said: "First.\n" + said, Files: wantFiles, Tags: tags, Details: wantDetails},
				{Said: "Third.", Files: noFiles, Tags: noTags},
			}},

		{name: "typed_marker", text: composed(t, typedMarkers, nil, "", nil),
			parts: []agentMessagePart{{Said: typedMarkers, Files: noFiles, Tags: noTags}}},
		// The cut takes the last line of a block it falls in, and never a line of prose.
		{name: "cut_typed_marker", text: cutAfter(t, typedMarkers, "why does the agent s"), cut: true,
			parts: []agentMessagePart{{Said: cutAfter(t, typedMarkers, "why does the agent s"), Files: noFiles, Tags: noTags, Cut: true}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			enc := json.NewEncoder(&buf)
			enc.SetEscapeHTML(false)
			enc.SetIndent("", "  ")
			if err := enc.Encode(agentMessageFixture{Text: tc.text, Cut: tc.cut, Parts: tc.parts}); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join("testdata", "agent_message", tc.name+".json")
			if *updateGolden {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("reading fixture (run with -update to create it): %v", err)
			}
			if buf.String() != string(want) {
				t.Fatalf("message differs from %s:\n--- got ---\n%s\n--- want ---\n%s", path, buf.String(), want)
			}
		})
	}
}

// typedMarkers is what a person asking about the format may type: both opening
// lines, with prose under each.
const typedMarkers = "What is this line?\n" + tagBlockStart + "\nand this one:\n" +
	"[Weaver attachments: files on ADEVT-12 sent with this message. Fetch one with the weaver MCP tool download_attachment (item, attachment_id, file_path).]\n" +
	"why does the agent see it?"

func TestComposeAgentMessage_Format(t *testing.T) {
	files := []agentMessageFile{{ID: uuid.MustParse(shotID), Name: "shot.png", ContentType: "image/png", Size: 211034}}
	tags := []model.AssistantStoredTag{{Kind: "namespace", Label: "@acme", Path: "/acme", Ref: model.AssistantTagRef{Kind: "namespace", Namespace: "acme"}}}
	got := composed(t, "  Look here\n", files, tagBlockStart+"\n### Namespace acme\n"+tagBlockEnd, tags)
	want := "  Look here\n\n\n" +
		"[Weaver attachments: files on ADEVT-12 sent with this message. Fetch one with the weaver MCP tool download_attachment (item, attachment_id, file_path).]\n" +
		"- shot.png (image/png, 211034 bytes) attachment_id " + shotID + "\n" +
		"[End attachments]\n\n" +
		"[Weaver tagged context: entities the user tagged in this message]\n" +
		`Tags: [{"kind":"namespace","label":"@acme","path":"/acme","ref":{"kind":"namespace","namespace":"acme"}}]` + "\n" +
		"### Namespace acme\n" +
		"[End tagged context]"
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}

	if blank := composed(t, " \n ", files, "", nil); !strings.HasPrefix(blank, "[Weaver attachments") {
		t.Errorf("blank words should leave nothing before the block: %q", blank)
	}
}

func TestComposeAgentMessage_FileLine(t *testing.T) {
	names := map[string]string{
		"a.png":              "a.png",
		"a\r\n\tb\x00.png":   "a b .png",
		" a  b.png":          " a  b.png",
		"\n":                 "file",
		"":                   "file",
		"a\u2028\u2029b.png": "a b.png",
	}
	for name, want := range names {
		text := composed(t, "", []agentMessageFile{{ID: uuid.MustParse(shotID), Name: name, ContentType: "image/png"}}, "", nil)
		if line := "\n- " + want + " (image/png, 0 bytes) attachment_id " + shotID + "\n"; !strings.Contains(text, line) {
			t.Errorf("name %q: no line %q in %q", name, line, text)
		}
	}

	types := map[string]string{
		"image/svg+xml":                  "image/svg+xml",
		"text/plain;charset=utf-8":       "text/plain;charset=utf-8",
		"text/plain; charset=utf-8":      "text/plain; charset=utf-8",
		"":                               "application/octet-stream",
		" ":                              "application/octet-stream",
		"text/plain charset":             "application/octet-stream",
		"text/plain (x)":                 "application/octet-stream",
		"text/plain;\n[End attachments]": "application/octet-stream",
	}
	for contentType, want := range types {
		text := composed(t, "", []agentMessageFile{{ID: uuid.MustParse(shotID), Name: "a", ContentType: contentType}}, "", nil)
		if line := "\n- a (" + want + ", 0 bytes) attachment_id " + shotID + "\n"; !strings.Contains(text, line) {
			t.Errorf("content type %q: no line %q in %q", contentType, line, text)
		}
	}
}

func TestComposeAgentMessage_Limit(t *testing.T) {
	files := []agentMessageFile{{ID: uuid.MustParse(shotID), Name: "a", ContentType: "image/png", Size: 1}}
	block := composed(t, "", files, "", nil)
	fits := strings.Repeat("é", (agentMessageMax-len("\n\n")-len(block))/2)
	fits += strings.Repeat("x", agentMessageMax-len("\n\n")-len(block)-len(fits))

	if text := composed(t, fits, files, "", nil); len(text) != agentMessageMax {
		t.Fatalf("composed %d bytes, want %d", len(text), agentMessageMax)
	}
	// Loom counts after trimming, so the space around the words is free.
	composed(t, "\n  "+fits, files, "", nil)

	_, err := composeAgentMessage(fits+"x", "ADEVT-12", files, "", nil)
	if !errors.Is(err, errAgentMessageTooLong) || !errors.Is(err, model.ErrValidation) {
		t.Fatalf("one byte over: %v", err)
	}
	if key, _ := model.ErrorKey(err); key != "agent_message_too_long" {
		t.Errorf("error key %q", key)
	}
}

// The Tags line goes behind the block's opening line, so a block that does not
// open with it would leave the tags out with nothing to show it.
func TestComposeAgentMessage_UnknownTagBlock(t *testing.T) {
	tags := []model.AssistantStoredTag{{Kind: model.AssistantTagNamespace, Label: "@acme"}}
	text, err := composeAgentMessage("hi", "ADEVT-12", nil, "### Namespace acme", tags)
	if err == nil || text != "" {
		t.Fatalf("composed %q, %v, want an error", text, err)
	}
	if key, _ := model.ErrorKey(err); key != "" {
		t.Errorf("error key %q, want none: the sender can do nothing about it", key)
	}
}
