package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// toolset.json is the one list of the server's tools: each tool's name, its
// kind and the tool sets it belongs to. The assistant's permission lists
// (api/internal/assistant), the prompts that name tools and the web app's
// read/write rule are tested against the same file.
//
//go:embed toolset.json
var toolsetJSON []byte

// A tool's kind decides its annotations and, for the assistant, whether a
// call asks for approval.
const (
	kindRead   = "read"   // changes nothing
	kindWrite  = "write"  // creates or changes; destroys no content
	kindDelete = "delete" // destroys content
	kindLocal  = "local"  // touches the machine the server runs on (credentials, files)
)

// The tool sets WEAVER_TOOLSET selects.
const (
	setFull      = "full"      // Claude Code sessions and the Desktop bundle
	setAssistant = "assistant" // Weaver's in-app assistant
	setAgent     = "agent"     // loom agent sessions Weaver starts
	setReader    = "reader"    // read-only agents of Weaver's assistant runner
	setAuthor    = "author"    // writing agents of Weaver's assistant runner: the reader's tools, comments and attachments
)

var toolSets = []string{setFull, setAssistant, setAgent, setReader, setAuthor}

// runnerSets are the sets Weaver's assistant runner starts
// (api/internal/assistant/toolsets.go). find_items gets its query parameter in
// them. TestToolSets_AreTheMCPRunnerSets in the API module reads this line, so
// it stays one line in exactly this form.
var runnerSets = []string{setAssistant, setReader, setAuthor}

// readPrefixes are the name prefixes of read tools; no other tool may use one.
var readPrefixes = []string{"get_", "find_", "read_", "search_"}

// toolSpec is one entry of toolset.json.
type toolSpec struct {
	Name string   `json:"name"`
	Kind string   `json:"kind"`
	Sets []string `json:"sets"`
	// NoAsk marks a write tool the assistant runner sets run without asking
	// (ExtraNoAsk in api/internal/assistant/toolsets.go). Only a write tool
	// carries it.
	NoAsk bool `json:"no_ask,omitempty"`
}

// toolImpl is a tool's definition and handler. define takes the tool set
// because one parameter (find_items' query) exists in the runner sets only.
type toolImpl struct {
	define func(set string) mcp.Tool
	handle server.ToolHandlerFunc
}

// loadToolSpecs parses toolset.json.
func loadToolSpecs() ([]toolSpec, error) {
	var file struct {
		Tools []toolSpec `json:"tools"`
	}
	if err := json.Unmarshal(toolsetJSON, &file); err != nil {
		return nil, fmt.Errorf("parsing toolset.json: %w", err)
	}
	return file.Tools, nil
}

// resolveToolSet returns the tool set WEAVER_TOOLSET names, full when unset.
func resolveToolSet(getenv func(string) string) (string, error) {
	set := strings.TrimSpace(getenv("WEAVER_TOOLSET"))
	if set == "" {
		return setFull, nil
	}
	if !slices.Contains(toolSets, set) {
		return "", fmt.Errorf("WEAVER_TOOLSET %q is not a tool set; use one of %s", set, strings.Join(toolSets, ", "))
	}
	return set, nil
}

// annotate sets a tool's annotations from its kind, so no definition carries
// its own.
func annotate(tool mcp.Tool, kind string) mcp.Tool {
	yes, no := true, false
	a := mcp.ToolAnnotation{ReadOnlyHint: &no, DestructiveHint: &no, IdempotentHint: &no, OpenWorldHint: &no}
	switch kind {
	case kindRead:
		a.ReadOnlyHint, a.IdempotentHint = &yes, &yes
	case kindDelete:
		a.DestructiveHint = &yes
	}
	tool.Annotations = a
	return tool
}

// rawTool builds a tool from a JSON Schema written out in full, which nested
// lists of objects need.
func rawTool(name, description, schema string) mcp.Tool {
	return mcp.NewToolWithRawSchema(name, description, json.RawMessage(schema))
}

// registerToolSet adds to s every tool of toolset.json that belongs to set.
func registerToolSet(s *server.MCPServer, set string, impls map[string]toolImpl) error {
	specs, err := loadToolSpecs()
	if err != nil {
		return err
	}
	for _, spec := range specs {
		if !slices.Contains(spec.Sets, set) {
			continue
		}
		impl, ok := impls[spec.Name]
		if !ok {
			return fmt.Errorf("toolset.json lists %q, which has no implementation", spec.Name)
		}
		s.AddTool(annotate(impl.define(set), spec.Kind), impl.handle)
	}
	return nil
}
