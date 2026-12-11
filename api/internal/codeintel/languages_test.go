package codeintel

import (
	"fmt"
	"reflect"
	"testing"
)

func numbered(n int, format string) []string {
	files := make([]string, n)
	for i := range files {
		files[i] = fmt.Sprintf(format, i)
	}
	return files
}

func TestDetectLanguages(t *testing.T) {
	tests := []struct {
		name  string
		files []string
		want  []string
	}{
		{
			name: "descending file count, below the floor dropped",
			files: append(append(append(
				numbered(10, "cmd/f%d.go"),
				numbered(3, "web/a%d.ts")...),
				numbered(3, "web/b%d.tsx")...),
				numbered(4, "tools/t%d.py")...),
			want: []string{"go", "typescript"},
		},
		{
			name:  "the floor is five files",
			files: numbered(5, "a%d.py"),
			want:  []string{"python"},
		},
		{
			name:  "four files do not count",
			files: numbered(4, "a%d.py"),
			want:  []string{},
		},
		{
			name:  "a tie orders by name",
			files: append(numbered(6, "a%d.py"), append(numbered(6, "b%d.go"), numbered(6, "c%d.ts")...)...),
			want:  []string{"go", "python", "typescript"},
		},
		{
			name:  "more files first even against the name order",
			files: append(numbered(5, "a%d.go"), numbered(7, "b%d.py")...),
			want:  []string{"python", "go"},
		},
		{
			name:  "no supported file",
			files: append(numbered(9, "a%d.md"), numbered(9, "Makefile%d")...),
			want:  []string{},
		},
		{
			name:  "nil input",
			files: nil,
			want:  []string{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := DetectLanguages(tt.files)
			if got == nil || !reflect.DeepEqual(got, tt.want) {
				t.Errorf("DetectLanguages() = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestProbeFiles(t *testing.T) {
	files := []string{
		"vendor/x/v.go", "node_modules/p/i.ts", ".hidden/h.go", "web/node_modules/q/j.ts",
		"cmd/serve/main.go", "cmd/b.go", "cmd/a.go", "main.go", "web/src/app.tsx", "web/index.ts", "tools/gen.py",
	}
	for lang, want := range map[string][]string{
		"go":         {"main.go", "cmd/a.go", "cmd/b.go"},
		"typescript": {"web/index.ts", "web/src/app.tsx"},
		"python":     {"tools/gen.py"},
		"rust":       nil,
	} {
		if got := ProbeFiles(files, lang, nil); !reflect.DeepEqual(got, want) {
			t.Errorf("ProbeFiles(%q) = %q, want %q", lang, got, want)
		}
	}
	if got := ProbeFiles([]string{"vendor/a.go", "z/long_name.go", "z/a.go", "z/b.go"}, "go", nil); !reflect.DeepEqual(got, []string{"z/a.go", "z/b.go", "z/long_name.go"}) {
		t.Errorf("ProbeFiles with a tie = %q, want z/a.go first", got)
	}
	if got := ProbeFiles(nil, "go", nil); len(got) != 0 {
		t.Errorf("ProbeFiles of no files = %q", got)
	}

	t.Run("tracked but ignored files are never candidates", func(t *testing.T) {
		got := ProbeFiles(files, "go", []string{"main.go", "cmd/a.go"})
		if want := []string{"cmd/b.go", "cmd/serve/main.go"}; !reflect.DeepEqual(got, want) {
			t.Errorf("ProbeFiles = %q, want %q", got, want)
		}
		if got := ProbeFiles(files, "go", []string{"main.go", "cmd/a.go", "cmd/b.go", "cmd/serve/main.go"}); len(got) != 0 {
			t.Errorf("ProbeFiles with every file ignored = %q", got)
		}
	})
}
