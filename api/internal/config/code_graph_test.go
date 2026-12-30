package config

import (
	"testing"
	"time"
)

func TestLoadCodeGraph_Defaults(t *testing.T) {
	got := LoadCodeGraph(envMap(nil))
	want := CodeGraph{PollInterval: time.Minute, Timeout: 5 * time.Minute, Bin: "graphify", Root: ""}
	if got != want {
		t.Errorf("LoadCodeGraph() = %+v, want %+v", got, want)
	}
}

func TestLoadCodeGraph_Overrides(t *testing.T) {
	got := LoadCodeGraph(envMap(map[string]string{
		"CODE_GRAPH_POLL_INTERVAL": "10s",
		"CODE_GRAPH_TIMEOUT":       "20m",
		"GRAPHIFY_BIN":             " /opt/uv/bin/graphify ",
		"GRAPHIFY_ROOT":            " /opt/graphify ",
	}))
	want := CodeGraph{PollInterval: 10 * time.Second, Timeout: 20 * time.Minute, Bin: "/opt/uv/bin/graphify", Root: "/opt/graphify"}
	if got != want {
		t.Errorf("LoadCodeGraph() = %+v, want %+v", got, want)
	}
}

func TestLoadCodeGraph_InvalidKeepsDefaults(t *testing.T) {
	want := CodeGraph{PollInterval: time.Minute, Timeout: 5 * time.Minute, Bin: "graphify", Root: ""}
	for name, values := range map[string][2]string{
		"no durations":     {"soon", "often"},
		"not positive":     {"0s", "-1m"},
		"only spaces":      {"  ", "  "},
		"numbers, no unit": {"60", "300"},
	} {
		got := LoadCodeGraph(envMap(map[string]string{
			"CODE_GRAPH_POLL_INTERVAL": values[0],
			"CODE_GRAPH_TIMEOUT":       values[1],
			"GRAPHIFY_BIN":             "  ",
			"GRAPHIFY_ROOT":            "  ",
		}))
		if got != want {
			t.Errorf("%s: LoadCodeGraph() = %+v, want %+v", name, got, want)
		}
	}
}
