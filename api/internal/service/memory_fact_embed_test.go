package service

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

type fakeFactEmbedStore struct {
	facts      []model.MemoryFactText
	listErr    error
	setErr     error
	setResult  map[uuid.UUID]bool // absent: true
	gotModel   string
	gotLimit   int
	writes     []factEmbedWrite
	listCalled bool
}

type factEmbedWrite struct {
	id    uuid.UUID
	fact  string
	vec   []float32
	model string
}

func (f *fakeFactEmbedStore) FactsToEmbed(_ context.Context, embedModel string, limit int) ([]model.MemoryFactText, error) {
	f.listCalled = true
	f.gotModel, f.gotLimit = embedModel, limit
	return f.facts, f.listErr
}

func (f *fakeFactEmbedStore) SetFactEmbedding(_ context.Context, id uuid.UUID, fact string, vec []float32, embedModel string) (bool, error) {
	if f.setErr != nil {
		return false, f.setErr
	}
	f.writes = append(f.writes, factEmbedWrite{id, fact, vec, embedModel})
	if ok, found := f.setResult[id]; found {
		return ok, nil
	}
	return true, nil
}

type fakeBatchEmbedder struct {
	vecs  [][]float32
	err   error
	calls [][]string
}

func (f *fakeBatchEmbedder) EmbedBatch(_ context.Context, texts []string) ([][]float32, error) {
	f.calls = append(f.calls, texts)
	return f.vecs, f.err
}

func vecOf(n int, v float32) []float32 {
	out := make([]float32, n)
	for i := range out {
		out[i] = v
	}
	return out
}

func embedFixture() (*fakeFactEmbedStore, *fakeBatchEmbedder, *MemoryFactEmbedService, [2]model.MemoryFactText) {
	f1 := model.MemoryFactText{ID: uuid.New(), Fact: "alice owns billing"}
	f2 := model.MemoryFactText{ID: uuid.New(), Fact: "bob reviews releases"}
	store := &fakeFactEmbedStore{facts: []model.MemoryFactText{f1, f2}}
	emb := &fakeBatchEmbedder{vecs: [][]float32{vecOf(model.MemoryEmbeddingDim, 1), vecOf(model.MemoryEmbeddingDim, 2)}}
	svc := NewMemoryFactEmbedService(MemoryFactEmbedDeps{Store: store, Embedder: emb, Model: "nomic-embed-text"})
	return store, emb, svc, [2]model.MemoryFactText{f1, f2}
}

func TestMemoryFactEmbed_WritesEachVector(t *testing.T) {
	store, emb, svc, f := embedFixture()
	if err := svc.Embed(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(emb.calls) != 1 || len(emb.calls[0]) != 2 || emb.calls[0][0] != f[0].Fact || emb.calls[0][1] != f[1].Fact {
		t.Fatalf("EmbedBatch calls = %v", emb.calls)
	}
	if len(store.writes) != 2 {
		t.Fatalf("writes = %d, want 2", len(store.writes))
	}
	for i, w := range store.writes {
		if w.id != f[i].ID || w.fact != f[i].Fact || w.model != "nomic-embed-text" || &w.vec[0] != &emb.vecs[i][0] {
			t.Errorf("write %d = %+v", i, w)
		}
	}
}

func TestMemoryFactEmbed_AsksForModelAndDefaultBatch(t *testing.T) {
	store, _, svc, _ := embedFixture()
	if err := svc.Embed(context.Background()); err != nil {
		t.Fatal(err)
	}
	if store.gotModel != "nomic-embed-text" || store.gotLimit != 64 {
		t.Fatalf("FactsToEmbed got (%q, %d)", store.gotModel, store.gotLimit)
	}
}

func TestMemoryFactEmbed_NothingToDo(t *testing.T) {
	store, emb, svc, _ := embedFixture()
	store.facts = nil
	if err := svc.Embed(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(emb.calls) != 0 || len(store.writes) != 0 {
		t.Fatalf("embedded %d times, wrote %d", len(emb.calls), len(store.writes))
	}
}

func TestMemoryFactEmbed_OllamaErrorWritesNothing(t *testing.T) {
	store, emb, svc, _ := embedFixture()
	emb.err = errors.New("ollama down")
	if err := svc.Embed(context.Background()); err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
	if len(store.writes) != 0 {
		t.Fatalf("writes = %d", len(store.writes))
	}
}

func TestMemoryFactEmbed_WrongDimensionWritesNothing(t *testing.T) {
	store, emb, svc, _ := embedFixture()
	emb.vecs[1] = vecOf(1024, 2)
	if err := svc.Embed(context.Background()); err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
	if len(store.writes) != 0 {
		t.Fatalf("writes = %d", len(store.writes))
	}
}

func TestMemoryFactEmbed_CountMismatchWritesNothing(t *testing.T) {
	store, emb, svc, _ := embedFixture()
	emb.vecs = emb.vecs[:1]
	if err := svc.Embed(context.Background()); err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
	if len(store.writes) != 0 {
		t.Fatalf("writes = %d", len(store.writes))
	}
}

func TestMemoryFactEmbed_SkipsChangedText(t *testing.T) {
	store, _, svc, f := embedFixture()
	store.setResult = map[uuid.UUID]bool{f[0].ID: false}
	if err := svc.Embed(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(store.writes) != 2 || store.writes[1].id != f[1].ID {
		t.Fatalf("writes = %+v", store.writes)
	}
}

func TestMemoryFactEmbed_StoreErrorsWrapped(t *testing.T) {
	boom := errors.New("boom")

	store, _, svc, _ := embedFixture()
	store.listErr = boom
	if err := svc.Embed(context.Background()); !errors.Is(err, boom) || err == boom {
		t.Errorf("FactsToEmbed error = %v", err)
	}

	store, _, svc, _ = embedFixture()
	store.setErr = boom
	if err := svc.Embed(context.Background()); !errors.Is(err, boom) || err == boom {
		t.Errorf("SetFactEmbedding error = %v", err)
	}
}
