package model

import "testing"

func TestSourceRepoHasToken(t *testing.T) {
	empty := ""
	enc := "ciphertext"
	cases := []struct {
		name  string
		token *string
		want  bool
	}{
		{"nil", nil, false},
		{"empty", &empty, false},
		{"set", &enc, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := &SourceRepo{TokenEnc: tc.token}
			if got := r.HasToken(); got != tc.want {
				t.Fatalf("HasToken() = %v, want %v", got, tc.want)
			}
		})
	}
}
