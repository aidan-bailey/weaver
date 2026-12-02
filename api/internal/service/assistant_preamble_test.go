package service

import (
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

func TestBuildPreamble(t *testing.T) {
	const base = "https://weaver.example"
	ms := uuid.MustParse("0190a0a0-0000-7000-8000-000000000001")
	cases := []struct {
		name string
		pc   *model.AssistantPageContext
		refs PreambleRefs
		want string
	}{
		{name: "nil", pc: nil, want: ""},
		{name: "empty", pc: &model.AssistantPageContext{}, want: ""},
		{
			name: "item page",
			pc:   &model.AssistantPageContext{Namespace: "acme", ProjectKey: "TF", Page: "item", ItemNumber: 141},
			want: "[Weaver page context: what the user is looking at]\n" +
				"Namespace: acme\n" +
				"Project: TF\n" +
				"Page: work item TF-141 (https://weaver.example/acme/projects/TF/items/141)\n" +
				"[End page context]",
		},
		{
			name: "board with filters and saved search",
			pc: &model.AssistantPageContext{Namespace: "acme", ProjectKey: "TF", Page: "board",
				Filters: map[string][]string{"view": {"board"}, "assignee": {"me"}}},
			refs: PreambleRefs{SavedSearch: &model.SavedSearch{Name: "My open bugs",
				Filters: model.SavedSearchFilters{Status: []string{"open", "in_progress"}, Type: []string{"bug"}}}},
			want: "[Weaver page context: what the user is looking at]\n" +
				"Namespace: acme\n" +
				"Project: TF\n" +
				"Page: board\n" +
				"Saved search: \"My open bugs\" (status=open,in_progress; type=bug)\n" +
				"Filters: assignee=me; view=board\n" +
				"[End page context]",
		},
		{
			name: "list page in the default namespace",
			pc:   &model.AssistantPageContext{Namespace: "default", ProjectKey: "TF", Page: "items"},
			want: "[Weaver page context: what the user is looking at]\nNamespace: default\nProject: TF\nPage: work item list\n[End page context]",
		},
		{
			name: "milestone",
			pc:   &model.AssistantPageContext{Namespace: "default", ProjectKey: "TF", Page: "milestone", MilestoneID: ms.String()},
			want: "[Weaver page context: what the user is looking at]\nNamespace: default\nProject: TF\n" +
				"Page: milestone " + ms.String() + " (https://weaver.example/d/projects/TF/milestones/" + ms.String() + ")\n[End page context]",
		},
		{
			name: "queue",
			pc:   &model.AssistantPageContext{ProjectKey: "TF", Page: "queue", QueueID: ms.String()},
			want: "[Weaver page context: what the user is looking at]\nProject: TF\n" +
				"Page: queue " + ms.String() + " (https://weaver.example/d/projects/TF/queues/" + ms.String() + "/items)\n[End page context]",
		},
		{
			name: "settings",
			pc:   &model.AssistantPageContext{Namespace: "acme", ProjectKey: "TF", Page: "settings"},
			want: "[Weaver page context: what the user is looking at]\nNamespace: acme\nProject: TF\nPage: project settings\n[End page context]",
		},
		{
			name: "overview",
			pc:   &model.AssistantPageContext{Namespace: "acme", ProjectKey: "TF", Page: "overview"},
			want: "[Weaver page context: what the user is looking at]\nNamespace: acme\nProject: TF\nPage: project overview\n[End page context]",
		},
		{
			name: "other path",
			pc:   &model.AssistantPageContext{Page: "other", Path: "/preferences/appearance"},
			want: "[Weaver page context: what the user is looking at]\nPage: /preferences/appearance\n[End page context]",
		},
		{
			name: "item page without a number names no page",
			pc:   &model.AssistantPageContext{Namespace: "acme", ProjectKey: "TF", Page: "item"},
			want: "[Weaver page context: what the user is looking at]\nNamespace: acme\nProject: TF\n[End page context]",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.refs.BaseURL = base
			if got := BuildPreamble(c.pc, c.refs); got != c.want {
				t.Fatalf("got:\n%s\nwant:\n%s", got, c.want)
			}
		})
	}
}
