package serenaclient

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/mcp"
)

// TestRecordFixtures re-records the answers in testdata/serena-2.1.0 from a
// running Serena. It is not a gate: it skips unless SERENA_RECORD_URL is set.
// For each fixture whose name starts with SERENA_RECORD_PREFIX it calls the
// fixture's tool with the fixture's own arguments and rewrites the file with
// the new text and isError. testdata/serena-2.1.0/README.md says how to start
// Serena for it.
func TestRecordFixtures(t *testing.T) {
	url := os.Getenv("SERENA_RECORD_URL")
	if url == "" {
		t.Skip("SERENA_RECORD_URL is not set")
	}
	prefix := os.Getenv("SERENA_RECORD_PREFIX")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	c, err := client.NewStreamableHttpClient(url)
	noErr(t, err)
	defer func() { _ = c.Close() }()
	noErr(t, c.Start(ctx))
	_, err = c.Initialize(ctx, mcp.InitializeRequest{Params: mcp.InitializeParams{
		ProtocolVersion: mcp.LATEST_PROTOCOL_VERSION,
		ClientInfo:      mcp.Implementation{Name: "weaver-record-fixtures", Version: "1"},
	}})
	noErr(t, err)

	files, err := filepath.Glob(filepath.Join("testdata", "serena-2.1.0", "*.json"))
	noErr(t, err)
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".json")
		if !strings.HasPrefix(name, prefix) {
			continue
		}
		t.Run(name, func(t *testing.T) {
			raw, err := os.ReadFile(file)
			noErr(t, err)
			var f struct {
				Tool      string          `json:"tool"`
				Arguments json.RawMessage `json:"arguments"`
				IsError   bool            `json:"isError"`
				Text      string          `json:"text"`
			}
			noErr(t, json.Unmarshal(raw, &f))
			var args map[string]any
			noErr(t, json.Unmarshal(f.Arguments, &args))

			res, err := c.CallTool(ctx, mcp.CallToolRequest{Params: mcp.CallToolParams{
				Name: f.Tool, Arguments: args,
			}})
			noErr(t, err)
			length(t, res.Content, 1)
			text, ok := mcp.AsTextContent(res.Content[0])
			isTrue(t, ok, "the answer is not text")

			f.IsError, f.Text = res.IsError, text.Text
			out, err := json.MarshalIndent(f, "", " ")
			noErr(t, err)
			noErr(t, os.WriteFile(file, out, 0o644))
		})
	}
}
