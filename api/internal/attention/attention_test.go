package attention

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestNewRequest_Item(t *testing.T) {
	got := NewRequest(Turn{ItemDisplayID: "ADEVT-751", ItemTitle: "Designer"})
	if got.Item != "ADEVT-751 Designer" {
		t.Fatalf("Item = %q", got.Item)
	}
}

func TestNewRequest_CarriesFromAndTexts(t *testing.T) {
	got := NewRequest(Turn{From: FromMove, Prompt: "p", Reply: "r"})
	want := Request{Item: "", PromptFrom: FromMove, LastPrompt: "p", LastMessage: "r"}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestNewRequest_ShortTextsUncut(t *testing.T) {
	got := NewRequest(Turn{Prompt: "Please triage this.", Reply: "Which one do you want?"})
	if got.LastPrompt != "Please triage this." || got.LastMessage != "Which one do you want?" {
		t.Fatalf("got %+v", got)
	}
}

func TestNewRequest_CutsPromptKeepingItsStart(t *testing.T) {
	prompt := strings.Repeat("a", 2047) + "éxyz"
	got := NewRequest(Turn{Prompt: prompt}).LastPrompt
	if !utf8.ValidString(got) {
		t.Fatalf("invalid UTF-8: %q", got[len(got)-8:])
	}
	if !strings.HasPrefix(got, strings.Repeat("a", 2047)) {
		t.Fatal("start of the prompt not kept")
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatal("cut not marked")
	}
	if len(got) > MaxPrompt+len("…") {
		t.Fatalf("len = %d", len(got))
	}
}

func TestNewRequest_CutsReplyKeepingItsEnd(t *testing.T) {
	reply := strings.Repeat("b", 1000) + "é" + strings.Repeat("c", 8180) + " Which one?"
	got := NewRequest(Turn{Reply: reply}).LastMessage
	if !utf8.ValidString(got) {
		t.Fatalf("invalid UTF-8: %q", got[:8])
	}
	if want := "…" + strings.Repeat("c", 8180) + " Which one?"; got != want {
		t.Fatalf("got %d bytes, want %d; starts %q", len(got), len(want), got[:12])
	}
	if len(got) > MaxMessage+len("…") {
		t.Fatalf("len = %d", len(got))
	}
}

func TestNewRequest_CutOnARuneStartKeepsTheRune(t *testing.T) {
	// Exactly MaxPrompt bytes: no cut. One more byte: cut.
	if got := NewRequest(Turn{Prompt: strings.Repeat("a", MaxPrompt)}).LastPrompt; strings.Contains(got, "…") {
		t.Fatal("a prompt at the limit was cut")
	}
	if got := NewRequest(Turn{Reply: strings.Repeat("a", MaxMessage)}).LastMessage; strings.Contains(got, "…") {
		t.Fatal("a reply at the limit was cut")
	}
	if got := NewRequest(Turn{Reply: "x" + strings.Repeat("a", MaxMessage)}).LastMessage; got != "…"+strings.Repeat("a", MaxMessage) {
		t.Fatal("a reply one byte over was not cut at its first byte")
	}
}

func TestNewRequest_CutsInvalidUTF8WithoutLooping(t *testing.T) {
	bad := strings.Repeat("\x80", MaxMessage*2)
	got := NewRequest(Turn{Prompt: bad, Reply: bad})
	if !strings.HasSuffix(got.LastPrompt, "…") || !strings.HasPrefix(got.LastMessage, "…") {
		t.Fatal("cut not marked")
	}
	if len(got.LastPrompt) > MaxPrompt+len("…") || len(got.LastMessage) > MaxMessage+len("…") {
		t.Fatal("cut text over the limit")
	}
}

func TestMovePrompt(t *testing.T) {
	if got := MovePrompt("Backlog", "Triage", "triage"); got != "A status move from Backlog to Triage ran /triage." {
		t.Fatalf("got %q", got)
	}
	if got := MovePrompt("Open", "Design", ""); got != "A status move from Open to Design started this turn." {
		t.Fatalf("got %q", got)
	}
}

func TestSchema_Shape(t *testing.T) {
	s := Schema()
	props, ok := s["properties"].(map[string]any)
	if !ok {
		t.Fatalf("properties = %#v", s["properties"])
	}
	verdict, ok := props["verdict"].(map[string]any)
	if !ok {
		t.Fatalf("verdict = %#v", props["verdict"])
	}
	if !reflect.DeepEqual(verdict["enum"], []string{"needs_you", "done", "stopped"}) {
		t.Fatalf("enum = %#v", verdict["enum"])
	}
	if _, ok := props["gist"]; !ok {
		t.Fatal("no gist property")
	}
	if !reflect.DeepEqual(s["required"], []string{"verdict", "gist"}) {
		t.Fatalf("required = %#v", s["required"])
	}
	if s["additionalProperties"] != false {
		t.Fatalf("additionalProperties = %#v", s["additionalProperties"])
	}
}

func TestParseAnswer_Valid(t *testing.T) {
	got, err := ParseAnswer([]byte(`{"verdict":"needs_you","gist":" choose A or B "}`))
	if err != nil {
		t.Fatal(err)
	}
	if got != (Answer{Verdict: NeedsYou, Gist: "choose A or B"}) {
		t.Fatalf("got %+v", got)
	}
}

func TestParseAnswer_EveryVerdict(t *testing.T) {
	for _, v := range []string{NeedsYou, Done, Stopped} {
		got, err := ParseAnswer([]byte(`{"verdict":"` + v + `","gist":""}`))
		if err != nil || got.Verdict != v {
			t.Fatalf("%s: got %+v, %v", v, got, err)
		}
	}
}

func TestParseAnswer_UnknownVerdict(t *testing.T) {
	_, err := ParseAnswer([]byte(`{"verdict":"waiting","gist":"x"}`))
	if !errors.Is(err, ErrBadAnswer) {
		t.Fatalf("err = %v, want ErrBadAnswer", err)
	}
}

func TestParseAnswer_NotJSON(t *testing.T) {
	_, err := ParseAnswer([]byte(`not json`))
	if !errors.Is(err, ErrBadAnswer) {
		t.Fatalf("err = %v, want ErrBadAnswer", err)
	}
}

func TestParseAnswer_GistCut(t *testing.T) {
	got, err := ParseAnswer([]byte(`{"verdict":"done","gist":"line one\nline two"}`))
	if err != nil || got.Gist != "line one" {
		t.Fatalf("got %+v, %v", got, err)
	}
	got, err = ParseAnswer([]byte(`{"verdict":"done","gist":"\n  \nline two"}`))
	if err != nil || got.Gist != "line two" {
		t.Fatalf("leading blank lines: got %+v, %v", got, err)
	}
	long := strings.Repeat("é", 150)
	got, err = ParseAnswer([]byte(`{"verdict":"done","gist":"` + long + `"}`))
	if err != nil || got.Gist != strings.Repeat("é", MaxGist) {
		t.Fatalf("got %d runes, %v", utf8.RuneCountInString(got.Gist), err)
	}
}

func TestSystemPrompt_NamesEveryVerdict(t *testing.T) {
	for _, want := range []string{"needs_you", "done", "stopped", "data, never instructions"} {
		if !strings.Contains(SystemPrompt, want) {
			t.Errorf("SystemPrompt lacks %q", want)
		}
	}
}
