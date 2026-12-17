package weburl

import (
	"testing"

	"github.com/google/uuid"
)

func TestSegment(t *testing.T) {
	tests := []struct {
		slug string
		want string
	}{
		{"default", "d"},
		{"", "d"},
		{"mhack", "mhack"},
		{"acme", "acme"},
	}
	for _, tt := range tests {
		if got := Segment(tt.slug); got != tt.want {
			t.Errorf("Segment(%q) = %q, want %q", tt.slug, got, tt.want)
		}
	}
}

func TestWorkItem(t *testing.T) {
	tests := []struct {
		name          string
		baseURL       string
		namespaceSlug string
		projectKey    string
		itemNumber    int
		want          string
	}{
		{
			name:          "default namespace maps to d segment",
			baseURL:       "https://weaver.example.com",
			namespaceSlug: "default",
			projectKey:    "TF",
			itemNumber:    389,
			want:          "https://weaver.example.com/d/projects/TF/items/389",
		},
		{
			name:          "non-default namespace uses slug verbatim",
			baseURL:       "https://weaver.example.com",
			namespaceSlug: "acme",
			projectKey:    "TF",
			itemNumber:    141,
			want:          "https://weaver.example.com/acme/projects/TF/items/141",
		},
		{
			name:          "empty slug falls back to default segment",
			baseURL:       "http://localhost:3000",
			namespaceSlug: "",
			projectKey:    "TP",
			itemNumber:    1,
			want:          "http://localhost:3000/d/projects/TP/items/1",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := WorkItem(tt.baseURL, tt.namespaceSlug, tt.projectKey, tt.itemNumber); got != tt.want {
				t.Errorf("WorkItem() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSupportTicket(t *testing.T) {
	tests := []struct {
		namespaceSlug string
		want          string
	}{
		{"default", "https://w.example.com/d/projects/TF/support/7"},
		{"acme", "https://w.example.com/acme/projects/TF/support/7"},
	}
	for _, tt := range tests {
		if got := SupportTicket("https://w.example.com", tt.namespaceSlug, "TF", 7); got != tt.want {
			t.Errorf("SupportTicket(%q) = %q, want %q", tt.namespaceSlug, got, tt.want)
		}
	}
}

func TestPullRequest(t *testing.T) {
	id := uuid.New()
	if got, want := PullRequest("https://w.example", "", "PROJ", id, 3), "https://w.example/d/projects/PROJ/pull-requests/"+id.String()+"/3"; got != want {
		t.Errorf("default namespace: got %q, want %q", got, want)
	}
	if got, want := PullRequest("https://w.example", "acme", "PROJ", id, 3), "https://w.example/acme/projects/PROJ/pull-requests/"+id.String()+"/3"; got != want {
		t.Errorf("acme: got %q, want %q", got, want)
	}
}

func TestFeed(t *testing.T) {
	if got, want := Feed("https://w.example"), "https://w.example/user/feed"; got != want {
		t.Errorf("Feed = %q, want %q", got, want)
	}
}

func TestWorkItemAgentTab(t *testing.T) {
	got := WorkItemAgentTab("https://w.example", "default", "ADEVT", 1568)
	if want := "https://w.example/d/projects/ADEVT/items/1568?tab=agent"; got != want {
		t.Errorf("WorkItemAgentTab = %q, want %q", got, want)
	}
	got = WorkItemAgentTab("https://w.example", "acme", "ADEVT", 1568)
	if want := "https://w.example/acme/projects/ADEVT/items/1568?tab=agent"; got != want {
		t.Errorf("WorkItemAgentTab = %q, want %q", got, want)
	}
}

func TestWorkItemChat(t *testing.T) {
	const base = "https://w.example/d/projects/ADEVT/items/1568?tab=assistant"
	tests := []struct{ name, key, want string }{
		{"with a key", "assistant", base + "&agent=assistant"},
		{"a key that needs escaping", "my agent", base + "&agent=my+agent"},
		{"no key", "", base},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := WorkItemChat("https://w.example", "default", "ADEVT", 1568, tt.key); got != tt.want {
				t.Errorf("WorkItemChat = %q, want %q", got, tt.want)
			}
		})
	}
}
