package config

import (
	"testing"
	"time"
)

func TestLoadGraphiti_Unset(t *testing.T) {
	g, err := LoadGraphiti(envOf(nil))
	if g != nil || err != nil {
		t.Fatalf("got %+v, %v; want nil, nil", g, err)
	}
}

func TestLoadGraphiti_Defaults(t *testing.T) {
	g, err := LoadGraphiti(envOf(map[string]string{"GRAPHITI_URL": "http://graphiti:8000/", "GRAPHITI_TOKEN": "t"}))
	if err != nil {
		t.Fatal(err)
	}
	want := Graphiti{
		URL: "http://graphiti:8000", Token: "t",
		IngestInterval: 10 * time.Second, CurateInterval: 60 * time.Second, CurationDebounce: 2 * time.Minute,
	}
	if *g != want {
		t.Fatalf("got %+v, want %+v", *g, want)
	}
}

func TestLoadGraphiti_Overrides(t *testing.T) {
	g, err := LoadGraphiti(envOf(map[string]string{
		"GRAPHITI_URL": "http://graphiti:8000", "GRAPHITI_TOKEN": "t",
		"GRAPHITI_INGEST_INTERVAL": "3s", "GRAPHITI_CURATE_INTERVAL": "5m", "GRAPHITI_CURATION_DEBOUNCE": "30s",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if g.IngestInterval != 3*time.Second || g.CurateInterval != 5*time.Minute || g.CurationDebounce != 30*time.Second {
		t.Fatalf("got %+v", *g)
	}
}

func TestLoadGraphiti_PartialSet(t *testing.T) {
	for name, env := range map[string]map[string]string{
		"url without token": {"GRAPHITI_URL": "http://graphiti:8000"},
		"token without url": {"GRAPHITI_TOKEN": "t"},
	} {
		if g, err := LoadGraphiti(envOf(env)); err == nil || g != nil {
			t.Errorf("%s: got %+v, %v; want an error", name, g, err)
		}
	}
}

func TestLoadGraphiti_BadDuration(t *testing.T) {
	for _, k := range []string{"GRAPHITI_INGEST_INTERVAL", "GRAPHITI_CURATE_INTERVAL", "GRAPHITI_CURATION_DEBOUNCE"} {
		env := map[string]string{"GRAPHITI_URL": "http://graphiti:8000", "GRAPHITI_TOKEN": "t", k: "soon"}
		if g, err := LoadGraphiti(envOf(env)); err == nil || g != nil {
			t.Errorf("%s=soon: got %+v, %v; want an error", k, g, err)
		}
	}
}

func TestLoadGraphiti_NonPositiveDuration(t *testing.T) {
	env := map[string]string{"GRAPHITI_URL": "http://graphiti:8000", "GRAPHITI_TOKEN": "t", "GRAPHITI_CURATE_INTERVAL": "0s"}
	if g, err := LoadGraphiti(envOf(env)); err == nil || g != nil {
		t.Fatalf("got %+v, %v; want an error", g, err)
	}
}
