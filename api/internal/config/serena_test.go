package config

import (
	"strings"
	"testing"
)

func TestLoadSerena(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		want    *Serena
		wantErr string
	}{
		{name: "neither set", env: nil, want: nil},
		{
			name: "both set",
			env:  map[string]string{"SERENA_URL": "http://serena:9140", "SERENA_TOKEN": "t"},
			want: &Serena{URL: "http://serena:9140", Token: "t"},
		},
		{
			name: "trailing slash and spaces trimmed",
			env:  map[string]string{"SERENA_URL": " http://serena:9140/ ", "SERENA_TOKEN": " t "},
			want: &Serena{URL: "http://serena:9140", Token: "t"},
		},
		{
			name:    "url without token",
			env:     map[string]string{"SERENA_URL": "http://serena:9140"},
			wantErr: "SERENA_TOKEN",
		},
		{
			name:    "token without url",
			env:     map[string]string{"SERENA_TOKEN": "t"},
			wantErr: "SERENA_URL",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := LoadSerena(envOf(tt.env))
			if tt.wantErr != "" {
				if err == nil || got != nil {
					t.Fatalf("got %+v, %v; want an error naming %s", got, err, tt.wantErr)
				}
				if !contains(err.Error(), tt.wantErr) {
					t.Fatalf("error %q does not name %s", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if (got == nil) != (tt.want == nil) || (got != nil && *got != *tt.want) {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func contains(s, sub string) bool { return strings.Contains(s, sub) }
