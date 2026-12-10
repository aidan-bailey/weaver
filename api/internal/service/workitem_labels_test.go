package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// itemLabelChange is one ChangeItemLabels call.
type itemLabelChange struct {
	Item        uuid.UUID
	Add, Remove []uuid.UUID
	By          *uuid.UUID
}

// itemLabelFake is an ItemLabelStore over a fixed list of the labels that
// reach the project, remembering what each item carries. Its reads order
// labels as the item queries do.
type itemLabelFake struct {
	reach              []model.Label
	attached           map[uuid.UUID][]uuid.UUID
	changes            []itemLabelChange
	listErr, changeErr error

	// UnlinkRepo removes the link from links when set, then returns stripped,
	// or unlinkErr.
	links     *srFakeLinks
	stripped  []model.StrippedLabel
	unlinkErr error
}

var _ WorkItemLabelStore = (*itemLabelFake)(nil)

func (f *itemLabelFake) UnlinkRepo(ctx context.Context, itemID, repoID uuid.UUID) ([]model.StrippedLabel, error) {
	if f.unlinkErr != nil {
		return nil, f.unlinkErr
	}
	if f.links != nil {
		if err := f.links.Unlink(ctx, itemID, repoID); err != nil {
			return nil, err
		}
	}
	return f.stripped, nil
}

func (f *itemLabelFake) ListReachingProject(context.Context, uuid.UUID) ([]model.Label, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return append([]model.Label(nil), f.reach...), nil
}

func (f *itemLabelFake) ChangeItemLabels(_ context.Context, itemID uuid.UUID, add, remove []uuid.UUID, by *uuid.UUID) error {
	if f.changeErr != nil {
		return f.changeErr
	}
	kept := []uuid.UUID{}
	for _, id := range f.attached[itemID] {
		if !slices.Contains(remove, id) {
			kept = append(kept, id)
		}
	}
	for _, id := range add {
		if !slices.Contains(kept, id) {
			kept = append(kept, id)
		}
	}
	f.attached[itemID] = kept
	f.changes = append(f.changes, itemLabelChange{itemID, add, remove, by})
	return nil
}

func (f *itemLabelFake) itemLabels(itemID uuid.UUID) []model.ItemLabel {
	out := []model.ItemLabel{}
	for _, id := range f.attached[itemID] {
		for _, l := range f.reach {
			if l.ID == id {
				out = append(out, l.ItemLabel())
			}
		}
	}
	sortItemLabels(out)
	return out
}

// withLabels gives the service the labels, each given an id, as the labels
// that reach its project, and makes the item repository report what items carry.
func (s *testWorkItemSetup) withLabels(labels ...model.Label) *itemLabelFake {
	f := &itemLabelFake{attached: map[uuid.UUID][]uuid.UUID{}}
	for _, l := range labels {
		l.ID = uuid.New()
		f.reach = append(f.reach, l)
	}
	if links, ok := s.svc.repoLinks.(*srFakeLinks); ok {
		f.links = links // an unlink through the labels removes the link, as the real one does
	}
	WithLabels(f)(s.svc)
	s.itemRepo.labels = f
	return f
}

// itemLabelEnv is a project TEST owned by the user, with a project label per name.
type itemLabelEnv struct {
	*testWorkItemSetup
	fake    *itemLabelFake
	project *model.Project
	owner   *model.AuthInfo
}

func newItemLabelEnv(t *testing.T, names ...string) *itemLabelEnv {
	t.Helper()
	s := newTestWorkItemSetup()
	e := &itemLabelEnv{testWorkItemSetup: s, owner: userAuthInfo()}
	e.project = setupProjectWithMember(t, s.projectRepo, s.memberRepo, e.owner, model.ProjectRoleOwner)
	var labels []model.Label
	for _, n := range names {
		labels = append(labels, model.Label{Scope: model.LabelScopeProject, ProjectID: &e.project.ID, Name: n, Color: "#dc2626"})
	}
	e.fake = s.withLabels(labels...)
	return e
}

func (e *itemLabelEnv) item(t *testing.T, labels ...string) *model.WorkItem {
	t.Helper()
	in := validCreateInput()
	in.Labels = labels
	item, err := e.svc.Create(context.Background(), e.owner, "TEST", in)
	if err != nil {
		t.Fatalf("creating item: %v", err)
	}
	return item
}

func (e *itemLabelEnv) id(name string) uuid.UUID {
	for _, l := range e.fake.reach {
		if l.Name == name {
			return l.ID
		}
	}
	panic("no label " + name)
}

func requireKey(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("no error, want %s", want)
	}
	if key, _ := model.ErrorKey(err); key != want {
		t.Fatalf("error %v has key %q, want %q", err, key, want)
	}
}

func TestCreateWorkItem_Labels(t *testing.T) {
	e := newItemLabelEnv(t, "bug", "Blocked")
	item := e.item(t, "BUG", e.id("Blocked").String(), "  ", "bug")

	if want := []string{"Blocked", "bug"}; !slices.Equal(item.Labels, want) {
		t.Errorf("labels = %v, want %v", item.Labels, want)
	}
	if len(e.fake.changes) != 1 || e.fake.changes[0].By == nil || *e.fake.changes[0].By != e.owner.UserID || len(e.fake.changes[0].Add) != 2 {
		t.Errorf("changes = %+v", e.fake.changes)
	}
	if n := countEvents(e.eventRepo.events[item.ID], model.WorkItemEventLabeled); n != 0 {
		t.Errorf("%d labeled events on create, want none", n)
	}

	e.item(t)
	if len(e.fake.changes) != 1 {
		t.Errorf("an item without labels wrote %d label changes", len(e.fake.changes)-1)
	}
}

func TestCreateWorkItem_Labels_Failures(t *testing.T) {
	e := newItemLabelEnv(t, "bug")
	in := validCreateInput()

	in.Labels = []string{"ghost"}
	_, err := e.svc.Create(context.Background(), e.owner, "TEST", in)
	requireKey(t, err, "label_not_found")
	if len(e.itemRepo.items) != 0 {
		t.Errorf("a refused create left %d items", len(e.itemRepo.items))
	}

	e.fake.listErr = errors.New("db down")
	in.Labels = []string{"bug"}
	if _, err = e.svc.Create(context.Background(), e.owner, "TEST", in); !errors.Is(err, e.fake.listErr) {
		t.Errorf("reach failure: %v", err)
	}

	// The item exists once inserted, so a failed attach is logged and the
	// item comes back without its labels.
	e.fake.listErr, e.fake.changeErr = nil, errors.New("attach failed")
	item, err := e.svc.Create(context.Background(), e.owner, "TEST", in)
	if err != nil || item == nil || len(item.Labels) != 0 {
		t.Errorf("attach failure: item %v, err %v; want the item without labels", item, err)
	}
}

func TestCreateWorkItem_Labels_Limit(t *testing.T) {
	names := make([]string, model.MaxWorkItemLabels+1)
	for i := range names {
		names[i] = fmt.Sprintf("l%02d", i)
	}
	e := newItemLabelEnv(t, names...)
	in := validCreateInput()

	in.Labels = names
	_, err := e.svc.Create(context.Background(), e.owner, "TEST", in)
	requireKey(t, err, "label_limit_exceeded")
	if !errors.Is(err, model.ErrValidation) {
		t.Errorf("limit error %v is not a validation error", err)
	}
	if _, params := model.ErrorKey(err); params["max"] != "50" {
		t.Errorf("params = %v", params)
	}

	in.Labels = names[:50]
	item, err := e.svc.Create(context.Background(), e.owner, "TEST", in)
	if err != nil || len(item.Labels) != 50 {
		t.Fatalf("fifty labels: %v, %v", item, err)
	}
}

func TestUpdateWorkItem_Labels_DiffsEventsAndNotifies(t *testing.T) {
	e := newItemLabelEnv(t, "bug", "Blocked", "security")
	pub := &mockPublisher{}
	e.svc.SetPublisher(pub)
	item := e.item(t, "bug", "Blocked")

	set := []string{"security", "bug"}
	updated, err := e.svc.Update(context.Background(), e.owner, "TEST", item.ItemNumber, UpdateWorkItemInput{Labels: &set})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"bug", "security"}; !slices.Equal(updated.Labels, want) {
		t.Errorf("labels = %v, want %v", updated.Labels, want)
	}
	events := e.eventRepo.events[item.ID]
	if countEvents(events, model.WorkItemEventLabeled) != 1 || countEvents(events, model.WorkItemEventUnlabeled) != 1 || countEvents(events, "labels_updated") != 0 {
		t.Errorf("events = %+v", events)
	}
	var change *model.WatcherEvent
	for _, p := range pub.events {
		if w, ok := p.payload.(model.WatcherEvent); ok && w.FieldName == "labels" {
			change = &w
		}
	}
	if change == nil || change.OldValue != "Blocked, bug" || change.NewValue != "bug, security" {
		t.Errorf("watcher change = %+v", change)
	}

	// The same set again, however spelled, changes nothing.
	before := len(e.fake.changes)
	again := []string{"SECURITY", e.id("bug").String()}
	if _, err = e.svc.Update(context.Background(), e.owner, "TEST", item.ItemNumber, UpdateWorkItemInput{Labels: &again}); err != nil {
		t.Fatal(err)
	}
	if len(e.fake.changes) != before {
		t.Errorf("an unchanged set was written")
	}

	empty := []string{}
	cleared, err := e.svc.Update(context.Background(), e.owner, "TEST", item.ItemNumber, UpdateWorkItemInput{Labels: &empty})
	if err != nil || len(cleared.Labels) != 0 {
		t.Fatalf("clearing: %v, %v", cleared, err)
	}
	if n := countEvents(e.eventRepo.events[item.ID], model.WorkItemEventUnlabeled); n != 3 {
		t.Errorf("%d unlabeled events, want 3", n)
	}
}

func TestUpdateWorkItem_Labels_Failures(t *testing.T) {
	e := newItemLabelEnv(t, "bug", "security")
	item := e.item(t, "bug")

	ghost := []string{"bug", "ghost"}
	title := "Renamed"
	_, err := e.svc.Update(context.Background(), e.owner, "TEST", item.ItemNumber, UpdateWorkItemInput{Title: &title, Labels: &ghost})
	requireKey(t, err, "label_not_found")
	if got := e.itemRepo.items[item.ID].Title; got == title {
		t.Errorf("a refused update changed the title")
	}
	if n := len(e.eventRepo.events[item.ID]); n != 1 {
		t.Errorf("a refused update recorded events: %+v", e.eventRepo.events[item.ID])
	}

	e.fake.listErr = errors.New("db down")
	good := []string{"security"}
	if _, err = e.svc.Update(context.Background(), e.owner, "TEST", item.ItemNumber, UpdateWorkItemInput{Labels: &good}); !errors.Is(err, e.fake.listErr) {
		t.Errorf("reach failure: %v", err)
	}
	e.fake.listErr, e.fake.changeErr = nil, errors.New("attach failed")
	if _, err = e.svc.Update(context.Background(), e.owner, "TEST", item.ItemNumber, UpdateWorkItemInput{Labels: &good}); !errors.Is(err, e.fake.changeErr) {
		t.Errorf("write failure: %v", err)
	}
}

func TestUpdateWorkItem_Labels_Limit(t *testing.T) {
	names := make([]string, model.MaxWorkItemLabels+1)
	for i := range names {
		names[i] = fmt.Sprintf("l%02d", i)
	}
	e := newItemLabelEnv(t, names...)
	item := e.item(t)
	_, err := e.svc.Update(context.Background(), e.owner, "TEST", item.ItemNumber, UpdateWorkItemInput{Labels: &names})
	requireKey(t, err, "label_limit_exceeded")
}

func TestChangeLabels(t *testing.T) {
	e := newItemLabelEnv(t, "bug", "security", "Blocked")
	pub := &mockPublisher{}
	e.svc.SetPublisher(pub)
	item := e.item(t, "bug", "Blocked")

	got, err := e.svc.ChangeLabels(context.Background(), e.owner, "TEST", item.ItemNumber, []string{"security", "bug"}, []string{"blocked", "bug"})
	if err != nil {
		t.Fatal(err)
	}
	// bug is both removed and added: the add wins, so it stays.
	if want := []string{"bug", "security"}; !slices.Equal(got.Labels, want) {
		t.Errorf("labels = %v, want %v", got.Labels, want)
	}
	events := e.eventRepo.events[item.ID]
	if countEvents(events, model.WorkItemEventLabeled) != 1 || countEvents(events, model.WorkItemEventUnlabeled) != 1 {
		t.Errorf("events = %+v", events)
	}
	notified := 0
	for _, p := range pub.events {
		if w, ok := p.payload.(model.WatcherEvent); ok && w.FieldName == "labels" && w.OldValue == "Blocked, bug" && w.NewValue == "bug, security" {
			notified++
		}
	}
	if notified != 1 {
		t.Errorf("%d watcher notifications, want 1", notified)
	}

	// Nothing to change: no write, no event, no notification.
	changes := len(e.fake.changes)
	published := len(pub.events)
	if _, err = e.svc.ChangeLabels(context.Background(), e.owner, "TEST", item.ItemNumber, []string{"bug"}, []string{"Blocked"}); err != nil {
		t.Fatal(err)
	}
	if len(e.fake.changes) != changes || len(pub.events) != published {
		t.Errorf("a no-op wrote %d changes and published %d messages", len(e.fake.changes)-changes, len(pub.events)-published)
	}
}

func TestChangeLabels_Failures(t *testing.T) {
	names := make([]string, model.MaxWorkItemLabels+1)
	for i := range names {
		names[i] = fmt.Sprintf("l%02d", i)
	}
	e := newItemLabelEnv(t, names...)
	item := e.item(t, names[:50]...)
	ctx := context.Background()

	_, err := e.svc.ChangeLabels(ctx, e.owner, "TEST", item.ItemNumber, []string{names[50]}, nil)
	requireKey(t, err, "label_limit_exceeded")
	if got, err := e.svc.ChangeLabels(ctx, e.owner, "TEST", item.ItemNumber, []string{names[50]}, []string{names[0]}); err != nil || len(got.Labels) != 50 {
		t.Errorf("swap at the limit: %v, %v", got, err)
	}

	_, err = e.svc.ChangeLabels(ctx, e.owner, "TEST", item.ItemNumber, []string{"ghost"}, nil)
	requireKey(t, err, "label_not_found")
	_, err = e.svc.ChangeLabels(ctx, e.owner, "TEST", item.ItemNumber, nil, []string{"ghost"})
	requireKey(t, err, "label_not_found")

	e.fake.changeErr = errors.New("attach failed")
	if _, err = e.svc.ChangeLabels(ctx, e.owner, "TEST", item.ItemNumber, []string{names[0]}, []string{names[1]}); !errors.Is(err, e.fake.changeErr) {
		t.Errorf("write failure: %v", err)
	}
	e.fake.changeErr, e.fake.listErr = nil, errors.New("db down")
	if _, err = e.svc.ChangeLabels(ctx, e.owner, "TEST", item.ItemNumber, nil, nil); !errors.Is(err, e.fake.listErr) {
		t.Errorf("reach failure: %v", err)
	}
	e.fake.listErr = nil

	if _, err = e.svc.ChangeLabels(ctx, e.owner, "NOPE", 1, nil, nil); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("unknown project: %v", err)
	}
	if _, err = e.svc.ChangeLabels(ctx, e.owner, "TEST", 999, nil, nil); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("unknown item: %v", err)
	}
	viewer := userAuthInfo()
	e.memberRepo.Add(ctx, &model.ProjectMember{ID: uuid.New(), ProjectID: e.project.ID, UserID: viewer.UserID, Role: model.ProjectRoleViewer})
	if _, err = e.svc.ChangeLabels(ctx, viewer, "TEST", item.ItemNumber, nil, nil); !errors.Is(err, model.ErrForbidden) {
		t.Errorf("viewer: %v", err)
	}
	if _, err = e.svc.ChangeLabels(ctx, userAuthInfo(), "TEST", item.ItemNumber, nil, nil); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("outsider: %v", err)
	}
}

func TestChangeLabels_SystemKeyAttachesForNobody(t *testing.T) {
	e := newItemLabelEnv(t, "bug")
	item := e.item(t)
	key := &model.AuthInfo{KeyType: model.KeyTypeSystem, KeyID: uuid.New(), KeyName: "ci"}

	if _, err := e.svc.ChangeLabels(context.Background(), key, "TEST", item.ItemNumber, []string{"bug"}, nil); err != nil {
		t.Fatal(err)
	}
	last := e.fake.changes[len(e.fake.changes)-1]
	if last.By != nil {
		t.Errorf("attached by %v, want nobody", last.By)
	}
	evs := e.eventRepo.events[item.ID]
	if ev := evs[len(evs)-1]; ev.EventType != model.WorkItemEventLabeled || ev.ActorID != nil || ev.ActorType != model.ActorTypeSystemKey {
		t.Errorf("event = %+v", ev)
	}
}

func TestChangeLabels_RepositoryLabelsNeedTheLink(t *testing.T) {
	e := newSRItemEnv(t)
	repoID := e.repo.ID
	e.s.withLabels(
		model.Label{Scope: model.LabelScopeRepository, RepositoryID: &repoID, RepositoryName: "acme", Name: "api", Color: "#9333ea"},
	)
	item, err := e.s.svc.Create(context.Background(), e.owner, "TEST", validCreateInput())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	_, err = e.s.svc.ChangeLabels(ctx, e.owner, "TEST", item.ItemNumber, []string{"acme/api"}, nil)
	requireKey(t, err, "label_not_found")

	if _, _, err = e.s.svc.LinkItemRepo(ctx, e.owner, "TEST", item.ItemNumber, repoID); err != nil {
		t.Fatal(err)
	}
	got, err := e.s.svc.ChangeLabels(ctx, e.owner, "TEST", item.ItemNumber, []string{"acme/api"}, nil)
	if err != nil || !slices.Equal(got.Labels, []string{"acme/api"}) {
		t.Fatalf("linked: %v, %v", got, err)
	}
	evs := e.s.eventRepo.events[item.ID]
	var labeled model.WorkItemEvent
	for _, ev := range evs {
		if ev.EventType == model.WorkItemEventLabeled {
			labeled = ev
		}
	}
	if labeled.Metadata["repository_id"] != repoID.String() || labeled.Metadata["repository_name"] != "acme" {
		t.Errorf("labeled metadata = %v", labeled.Metadata)
	}

	e.links.listErr = errors.New("links down")
	_, err = e.s.svc.ChangeLabels(ctx, e.owner, "TEST", item.ItemNumber, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "links down") {
		t.Errorf("link listing failure: %v", err)
	}
}

func TestChangeLabels_WithoutLabelStore(t *testing.T) {
	s := newTestWorkItemSetup()
	owner := userAuthInfo()
	setupProjectWithMember(t, s.projectRepo, s.memberRepo, owner, model.ProjectRoleOwner)
	item, err := s.svc.Create(context.Background(), owner, "TEST", validCreateInput())
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.svc.ChangeLabels(context.Background(), owner, "TEST", item.ItemNumber, nil, []string{""}); err != nil || len(got.Labels) != 0 {
		t.Errorf("nothing to change: %v, %v", got, err)
	}
	_, err = s.svc.ChangeLabels(context.Background(), owner, "TEST", item.ItemNumber, []string{"bug"}, nil)
	requireKey(t, err, "label_not_found")

	// A label the item carries is always removable, so a removal reaches the
	// write, which needs the store: an error, not a panic.
	s.itemRepo.items[item.ID].LabelDetails = []model.ItemLabel{{ID: uuid.New(), Name: "bug", Scope: model.LabelScopeProject}}
	s.itemRepo.items[item.ID].Labels = []string{"bug"}
	if _, err := s.svc.ChangeLabels(context.Background(), owner, "TEST", item.ItemNumber, nil, []string{"bug"}); err == nil {
		t.Error("removing a label without a label store succeeded, want an error")
	}
}

func TestRecordLabelsStripped(t *testing.T) {
	e := newItemLabelEnv(t)
	flags := &mockFlagSettings{settings: map[string]*model.SystemSetting{
		"semantic_search": {Key: "semantic_search", Value: []byte("true")},
	}}
	pub := &mockPublisher{}
	e.svc.SetPublisher(pub)
	e.svc.SetEmbedCache(NewFeatureFlagCache("semantic_search", time.Hour, flags))
	a, b := e.item(t), e.item(t)
	repo := uuid.New()
	l1 := model.ItemLabel{ID: uuid.New(), Name: "api", Color: "#9333ea", Scope: model.LabelScopeRepository, RepositoryID: &repo, RepositoryName: "weaver"}
	l2 := model.ItemLabel{ID: uuid.New(), Name: "bug", Color: "#dc2626", Scope: model.LabelScopeProject}
	published := len(pub.events)

	e.svc.RecordLabelsStripped(context.Background(), e.owner, []model.StrippedLabel{
		{WorkItemID: a.ID, ProjectID: e.project.ID, Label: l1},
		{WorkItemID: a.ID, ProjectID: e.project.ID, Label: l2},
		{WorkItemID: b.ID, ProjectID: e.project.ID, Label: l1},
	})

	if n := countEvents(e.eventRepo.events[a.ID], model.WorkItemEventUnlabeled); n != 2 {
		t.Errorf("%d events on the first item, want 2", n)
	}
	md := e.eventRepo.events[a.ID][len(e.eventRepo.events[a.ID])-2].Metadata
	if md["label_id"] != l1.ID.String() || md["repository_id"] != repo.String() || md["repository_name"] != "weaver" || md["label_scope"] != model.LabelScopeRepository {
		t.Errorf("metadata = %v", md)
	}
	if n := countEvents(e.eventRepo.events[b.ID], model.WorkItemEventUnlabeled); n != 1 {
		t.Errorf("%d events on the second item, want 1", n)
	}
	if got := len(pub.events) - published; got != 2 {
		t.Errorf("%d re-indexes, want one per item (2)", got)
	}
}
