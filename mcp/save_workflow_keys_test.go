package main

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// webSaveKeysFile is the approval card's parser, which holds the keys it
// accepts from save_workflow. The path is relative to this package, so the test
// needs the whole repository checked out, as `make test-mcp` and CI have.
var webSaveKeysFile = filepath.Join("..", "web", "src", "utils", "workflowApproval.ts")

var (
	saveKeysDecl   = regexp.MustCompile(`(?s)export const SAVE_KEYS\s*(?::[^=]*)?=\s*\[(.*?)\]`)
	quotedStringRe = regexp.MustCompile(`'([^']*)'|"([^"]*)"`)
)

// parseSaveKeys returns the strings of the SAVE_KEYS array in a TypeScript
// source, and whether the declaration was found.
func parseSaveKeys(src string) ([]string, bool) {
	m := saveKeysDecl.FindStringSubmatch(src)
	if m == nil {
		return nil, false
	}
	keys := []string{}
	for _, q := range quotedStringRe.FindAllStringSubmatch(m[1], -1) {
		keys = append(keys, q[1]+q[2])
	}
	return keys, true
}

// diffKeys names what each list has that the other lacks.
func diffKeys(goKeys, webKeys []string) string {
	var onlyGo, onlyWeb []string
	for _, k := range goKeys {
		if !slices.Contains(webKeys, k) {
			onlyGo = append(onlyGo, k)
		}
	}
	for _, k := range webKeys {
		if !slices.Contains(goKeys, k) {
			onlyWeb = append(onlyWeb, k)
		}
	}
	var parts []string
	if len(onlyGo) > 0 {
		parts = append(parts, "only in saveWorkflowKeys: "+strings.Join(onlyGo, ", "))
	}
	if len(onlyWeb) > 0 {
		parts = append(parts, "only in SAVE_KEYS: "+strings.Join(onlyWeb, ", "))
	}
	return strings.Join(parts, "; ")
}

// The tool refuses a key outside saveWorkflowKeys, and the approval card
// (web/src/utils/workflowApproval.ts) shows no call whose keys are outside
// SAVE_KEYS, so a key one list lacks is refused or hidden. The two lists share
// no compiler; this test is what ties them.
func TestSaveWorkflowKeys_MatchTheApprovalCardsSaveKeys(t *testing.T) {
	src, err := os.ReadFile(webSaveKeysFile)
	if err != nil {
		t.Fatalf("cannot read the approval card's parser, which holds SAVE_KEYS: %v", err)
	}
	webKeys, ok := parseSaveKeys(string(src))
	if !ok {
		t.Fatalf("%s has no `export const SAVE_KEYS = [...]` declaration: if it moved or changed shape, update this test with it", webSaveKeysFile)
	}
	if len(webKeys) == 0 {
		t.Fatalf("%s: SAVE_KEYS parsed as empty", webSaveKeysFile)
	}
	if diff := diffKeys(saveWorkflowKeys, webKeys); diff != "" {
		t.Errorf("saveWorkflowKeys (mcp/tool_save_workflow.go) and SAVE_KEYS (%s) differ: %s", webSaveKeysFile, diff)
	} else if len(webKeys) != len(saveWorkflowKeys) {
		t.Errorf("saveWorkflowKeys has %d keys and SAVE_KEYS %d: a key is listed twice", len(saveWorkflowKeys), len(webKeys))
	}
}

func TestParseSaveKeys(t *testing.T) {
	got, ok := parseSaveKeys("// c\nexport const SAVE_KEYS = ['a', \"b\",\n  'c_d',\n]\nconst X = ['z']\n")
	if !ok || strings.Join(got, ",") != "a,b,c_d" {
		t.Errorf("parseSaveKeys = %v, %v, want a, b, c_d", got, ok)
	}
	if _, ok := parseSaveKeys("export const OTHER = ['a']"); ok {
		t.Error("parseSaveKeys found a SAVE_KEYS in a file without one")
	}
	if got := diffKeys([]string{"a", "b"}, []string{"b", "c"}); got != "only in saveWorkflowKeys: a; only in SAVE_KEYS: c" {
		t.Errorf("diffKeys = %q", got)
	}
}
