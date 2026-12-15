package assistant

import "testing"

func TestRunItem_Matches(t *testing.T) {
	item := RunItem{Namespace: "acme", ProjectKey: "ADEVT", Number: 877}
	def := RunItem{Namespace: "default", ProjectKey: "ADEVT", Number: 877}
	tests := []struct {
		name string
		item RunItem
		ref  string
		want bool
	}{
		{"key and number", item, "ADEVT-877", true},
		{"lower case key", item, "adevt-877", true},
		{"padded", item, " ADEVT-877 ", true},
		{"namespace", item, "acme/ADEVT-877", true},
		{"padded namespace", item, "acme / ADEVT-877", true},
		{"default namespace spelled out", def, "default/ADEVT-877", true},
		{"default namespace abbreviated", def, "d/ADEVT-877", true},
		{"default namespace empty", def, "/ADEVT-877", true},
		{"other number", item, "ADEVT-878", false},
		{"zero number", item, "ADEVT-0", false},
		{"empty number", item, "ADEVT-", false},
		{"empty key", item, "-877", false},
		{"no dash", item, "ADEVT877", false},
		{"other namespace", item, "other/ADEVT-877", false},
		{"slug compares exactly", item, "ACME/ADEVT-877", false},
		{"other key", item, "FOO-877", false},
		{"trailing text", item, "ADEVT-877x", false},
		{"empty ref", item, "", false},
		{"named namespace against default item", def, "acme/ADEVT-877", false},
		{"zero item, zero number", RunItem{}, "-0", false},
		{"zero item, empty ref", RunItem{}, "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.item.Matches(tc.ref); got != tc.want {
				t.Errorf("%+v.Matches(%q) = %v, want %v", tc.item, tc.ref, got, tc.want)
			}
		})
	}
}

func TestRunItem_DisplayID(t *testing.T) {
	if got := (RunItem{Namespace: "acme", ProjectKey: "ADEVT", Number: 877}).DisplayID(); got != "ADEVT-877" {
		t.Errorf("DisplayID() = %q, want ADEVT-877", got)
	}
}
