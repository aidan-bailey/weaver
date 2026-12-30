package codegraph

import (
	"encoding/json"
	"os"
	"regexp"
	"testing"
)

func TestExtractorVersion_IsTheLockedOne(t *testing.T) {
	lock, err := os.ReadFile("../../graphify/uv.lock")
	if err != nil {
		t.Fatalf("reading the lock file: %v", err)
	}
	locked := regexp.MustCompile(`(?m)^name = "graphifyy"\nversion = "([^"]+)"$`).FindSubmatch(lock)
	if locked == nil {
		t.Fatal("uv.lock holds no package graphifyy")
	}
	if got := string(locked[1]); got != ExtractorVersion {
		t.Errorf("uv.lock holds graphifyy %s, ExtractorVersion is %s", got, ExtractorVersion)
	}

	project, err := os.ReadFile("../../graphify/pyproject.toml")
	if err != nil {
		t.Fatalf("reading the project file: %v", err)
	}
	required := regexp.MustCompile(`"graphifyy\[sql\]==([^"]+)"`).FindSubmatch(project)
	if required == nil {
		t.Fatal("pyproject.toml requires no graphifyy[sql]==")
	}
	if got := string(required[1]); got != ExtractorVersion {
		t.Errorf("pyproject.toml requires graphifyy %s, ExtractorVersion is %s", got, ExtractorVersion)
	}
}

func TestSample_WasRecordedByThatVersion(t *testing.T) {
	recorded, err := os.ReadFile("testdata/sample.graph.json")
	if err != nil {
		t.Fatalf("reading the recorded sample: %v", err)
	}
	var sample struct {
		Graph struct {
			Version string `json:"graphify_version"`
		} `json:"graph"`
		Nodes []json.RawMessage `json:"nodes"`
		Links []json.RawMessage `json:"links"`
	}
	if err := json.Unmarshal(recorded, &sample); err != nil {
		t.Fatalf("parsing the recorded sample: %v", err)
	}
	if sample.Graph.Version != ExtractorVersion {
		t.Errorf("the sample was recorded by graphify %q, ExtractorVersion is %s; run scripts/record-code-graph-sample.sh",
			sample.Graph.Version, ExtractorVersion)
	}
	if len(sample.Nodes) != 51 || len(sample.Links) != 97 {
		t.Errorf("the sample has %d nodes and %d links, want 51 and 97", len(sample.Nodes), len(sample.Links))
	}
}
