package config

import (
	"errors"
	"testing"
)

func TestLoadAssistant(t *testing.T) {
	files := map[string]string{"/run/tok": " file-token \n", "/run/empty": "  \n"}
	readFile := func(p string) ([]byte, error) {
		if v, ok := files[p]; ok {
			return []byte(v), nil
		}
		return nil, errors.New("no such file")
	}
	cases := []struct {
		name    string
		env     map[string]string
		want    *Assistant
		wantErr bool
	}{
		{name: "unset", env: map[string]string{}, want: nil},
		{name: "full", env: map[string]string{"ASSISTANT_URL": "http://assistant:7431/", "ASSISTANT_TOKEN": " tok "},
			want: &Assistant{URL: "http://assistant:7431", Token: "tok"}},
		{name: "token file", env: map[string]string{"ASSISTANT_URL": "http://a", "ASSISTANT_TOKEN_FILE": "/run/tok"},
			want: &Assistant{URL: "http://a", Token: "file-token"}},
		{name: "token without url", env: map[string]string{"ASSISTANT_TOKEN": "tok"}, wantErr: true},
		{name: "token file without url", env: map[string]string{"ASSISTANT_TOKEN_FILE": "/run/tok"}, wantErr: true},
		{name: "url without token", env: map[string]string{"ASSISTANT_URL": "http://a"}, wantErr: true},
		{name: "both tokens", env: map[string]string{"ASSISTANT_URL": "http://a", "ASSISTANT_TOKEN": "t", "ASSISTANT_TOKEN_FILE": "/run/tok"}, wantErr: true},
		{name: "unreadable file", env: map[string]string{"ASSISTANT_URL": "http://a", "ASSISTANT_TOKEN_FILE": "/nope"}, wantErr: true},
		{name: "empty file", env: map[string]string{"ASSISTANT_URL": "http://a", "ASSISTANT_TOKEN_FILE": "/run/empty"}, wantErr: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := LoadAssistant(func(k string) string { return c.env[k] }, readFile)
			if c.wantErr {
				if err == nil {
					t.Fatalf("want error, got %+v", got)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if (got == nil) != (c.want == nil) || (got != nil && *got != *c.want) {
				t.Fatalf("got %+v, want %+v", got, c.want)
			}
		})
	}
}
