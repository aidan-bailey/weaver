package serverlog

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
)

// fakeLookups answers from maps and counts the calls and the IDs each call
// asked for.
type fakeLookups struct {
	mu sync.Mutex

	owners     map[uuid.UUID]KeyOwner
	items      map[uuid.UUID]ItemRef
	projects   map[uuid.UUID]NamespaceRef
	namespaces map[string]NamespaceRef
	emails     map[uuid.UUID]string

	errNamespaces error

	calls map[string]int
	asked map[string][]string
}

func newFakeLookups() *fakeLookups {
	return &fakeLookups{
		owners:     map[uuid.UUID]KeyOwner{},
		items:      map[uuid.UUID]ItemRef{},
		projects:   map[uuid.UUID]NamespaceRef{},
		namespaces: map[string]NamespaceRef{},
		emails:     map[uuid.UUID]string{},
		calls:      map[string]int{},
		asked:      map[string][]string{},
	}
}

func (f *fakeLookups) record(name string, keys ...string) {
	f.calls[name]++
	f.asked[name] = append(f.asked[name], keys...)
}

func uuidStrings(ids []uuid.UUID) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = id.String()
	}
	return out
}

// askedFor is every key the named lookup was asked for, over all its calls.
func (f *fakeLookups) askedFor(name string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.asked[name]...)
}

func (f *fakeLookups) callCount(name string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[name]
}

func (f *fakeLookups) KeyOwners(_ context.Context, ids []uuid.UUID) (map[uuid.UUID]KeyOwner, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("KeyOwners", uuidStrings(ids)...)
	out := map[uuid.UUID]KeyOwner{}
	for _, id := range ids {
		if o, ok := f.owners[id]; ok {
			out[id] = o
		}
	}
	return out, nil
}

func (f *fakeLookups) Items(_ context.Context, ids []uuid.UUID) (map[uuid.UUID]ItemRef, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("Items", uuidStrings(ids)...)
	out := map[uuid.UUID]ItemRef{}
	for _, id := range ids {
		if v, ok := f.items[id]; ok {
			out[id] = v
		}
	}
	return out, nil
}

func (f *fakeLookups) ProjectNamespaces(_ context.Context, ids []uuid.UUID) (map[uuid.UUID]NamespaceRef, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("ProjectNamespaces", uuidStrings(ids)...)
	out := map[uuid.UUID]NamespaceRef{}
	for _, id := range ids {
		if v, ok := f.projects[id]; ok {
			out[id] = v
		}
	}
	return out, nil
}

func (f *fakeLookups) NamespacesBySlug(_ context.Context, slugs []string) (map[string]NamespaceRef, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("NamespacesBySlug", slugs...)
	if f.errNamespaces != nil {
		return nil, f.errNamespaces
	}
	out := map[string]NamespaceRef{}
	for _, s := range slugs {
		if v, ok := f.namespaces[s]; ok {
			out[s] = v
		}
	}
	return out, nil
}

func (f *fakeLookups) UserEmails(_ context.Context, ids []uuid.UUID) (map[uuid.UUID]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("UserEmails", uuidStrings(ids)...)
	out := map[uuid.UUID]string{}
	for _, id := range ids {
		if v, ok := f.emails[id]; ok {
			out[id] = v
		}
	}
	return out, nil
}

// fakeClock is a settable clock.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func newTestResolver(f *fakeLookups) (*Resolver, *fakeClock) {
	clock := &fakeClock{t: time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)}
	return NewResolver(f, clock.now, zerolog.Nop()), clock
}

func ptr(id uuid.UUID) *uuid.UUID { return &id }

func apiEntry() model.ServerLogEntry {
	return model.ServerLogEntry{
		ID: uuid.Must(uuid.NewV7()), Kind: model.ServerLogKindAPI, Source: model.ServerLogSourceAPI,
		Name: "GET /x", Outcome: model.ServerLogOutcomeOK, ActorType: model.ServerLogActorAPIKey,
	}
}

func keyEntry(key uuid.UUID) model.ServerLogEntry {
	e := apiEntry()
	e.KeyID, e.KeyType = ptr(key), model.KeyTypeUser
	return e
}

// checkInvariant fails when an entry has a slug without an ID or the reverse.
func checkInvariant(t *testing.T, e model.ServerLogEntry) {
	t.Helper()
	if (e.NamespaceID == nil) != (e.NamespaceSlug == "") {
		t.Errorf("namespace ID %v and slug %q must be set together", e.NamespaceID, e.NamespaceSlug)
	}
}

// An api entry, KeyID k, no URL namespace: SessionID, ActorType agent_session,
// WorkItemID, ItemDisplayID "ADEVT-940", NamespaceID and slug of the item.
func TestResolver_AgentKeyTakesSessionItemAndNamespace(t *testing.T) {
	f := newFakeLookups()
	key, session, item, project, ns := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	f.owners[key] = KeyOwner{SessionID: &session, WorkItemID: &item}
	f.items[item] = ItemRef{ProjectID: project, DisplayID: "ADEVT-940", NamespaceID: &ns, NamespaceSlug: "acme"}
	r, _ := newTestResolver(f)

	entries := []model.ServerLogEntry{keyEntry(key)}
	r.Resolve(context.Background(), entries)

	e := entries[0]
	if e.SessionID == nil || *e.SessionID != session {
		t.Errorf("SessionID = %v, want %s", e.SessionID, session)
	}
	if e.ActorType != model.ServerLogActorAgentSession {
		t.Errorf("ActorType = %q, want agent_session", e.ActorType)
	}
	if e.WorkItemID == nil || *e.WorkItemID != item {
		t.Errorf("WorkItemID = %v, want %s", e.WorkItemID, item)
	}
	if e.ItemDisplayID != "ADEVT-940" {
		t.Errorf("ItemDisplayID = %q", e.ItemDisplayID)
	}
	if e.ProjectID == nil || *e.ProjectID != project {
		t.Errorf("ProjectID = %v, want %s", e.ProjectID, project)
	}
	if e.NamespaceID == nil || *e.NamespaceID != ns || e.NamespaceSlug != "acme" {
		t.Errorf("namespace = %v %q, want %s acme", e.NamespaceID, e.NamespaceSlug, ns)
	}
}

// ConversationID set, ActorType assistant, no namespace.
func TestResolver_AssistantKeyWithoutItem(t *testing.T) {
	f := newFakeLookups()
	key, conv := uuid.New(), uuid.New()
	f.owners[key] = KeyOwner{ConversationID: &conv}
	r, _ := newTestResolver(f)

	entries := []model.ServerLogEntry{keyEntry(key)}
	r.Resolve(context.Background(), entries)

	e := entries[0]
	if e.ConversationID == nil || *e.ConversationID != conv {
		t.Errorf("ConversationID = %v, want %s", e.ConversationID, conv)
	}
	if e.ActorType != model.ServerLogActorAssistant {
		t.Errorf("ActorType = %q, want assistant", e.ActorType)
	}
	if e.SessionID != nil || e.WorkItemID != nil || e.NamespaceID != nil {
		t.Errorf("session, item and namespace must stay empty, got %v %v %v", e.SessionID, e.WorkItemID, e.NamespaceID)
	}
	if got := f.callCount("Items"); got != 0 {
		t.Errorf("Items called %d times with no work item, want 0", got)
	}
	checkInvariant(t, e)
}

// An assistant conversation on a work item takes the item and its namespace,
// and a work item the entry already names is kept.
func TestResolver_AssistantKeyTakesItsItemUnlessEntryHasOne(t *testing.T) {
	f := newFakeLookups()
	key, conv, convItem, own, project, ns := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	f.owners[key] = KeyOwner{ConversationID: &conv, WorkItemID: &convItem}
	f.items[convItem] = ItemRef{ProjectID: project, DisplayID: "A-1", NamespaceID: &ns, NamespaceSlug: "acme"}
	f.items[own] = ItemRef{ProjectID: project, DisplayID: "A-2", NamespaceID: &ns, NamespaceSlug: "acme"}
	r, _ := newTestResolver(f)

	withItem := keyEntry(key)
	withItem.WorkItemID = ptr(own)
	entries := []model.ServerLogEntry{keyEntry(key), withItem}
	r.Resolve(context.Background(), entries)

	if entries[0].WorkItemID == nil || *entries[0].WorkItemID != convItem || entries[0].ItemDisplayID != "A-1" {
		t.Errorf("first entry item = %v %q, want %s A-1", entries[0].WorkItemID, entries[0].ItemDisplayID, convItem)
	}
	if *entries[1].WorkItemID != own || entries[1].ItemDisplayID != "A-2" {
		t.Errorf("second entry item = %v %q, want %s A-2", entries[1].WorkItemID, entries[1].ItemDisplayID, own)
	}
}

// Slug "acme" in the entry, key's item in "other": namespace stays acme.
func TestResolver_URLNamespaceWinsOverItemNamespace(t *testing.T) {
	f := newFakeLookups()
	key, session, item, project := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	acme, other := uuid.New(), uuid.New()
	f.owners[key] = KeyOwner{SessionID: &session, WorkItemID: &item}
	f.items[item] = ItemRef{ProjectID: project, DisplayID: "X-1", NamespaceID: &other, NamespaceSlug: "other"}
	f.namespaces["acme"] = NamespaceRef{ID: acme, Slug: "acme"}
	r, _ := newTestResolver(f)

	e := keyEntry(key)
	e.NamespaceSlug = "acme"
	entries := []model.ServerLogEntry{e}
	r.Resolve(context.Background(), entries)

	got := entries[0]
	if got.NamespaceID == nil || *got.NamespaceID != acme || got.NamespaceSlug != "acme" {
		t.Errorf("namespace = %v %q, want %s acme", got.NamespaceID, got.NamespaceSlug, acme)
	}
	if got.ItemDisplayID != "X-1" {
		t.Errorf("ItemDisplayID = %q, want X-1: the item is still filled in", got.ItemDisplayID)
	}
}

// "default" resolves to the is_default namespace, and the entry carries that
// namespace's real slug.
func TestResolver_DefaultSlugResolves(t *testing.T) {
	f := newFakeLookups()
	id := uuid.New()
	f.namespaces[model.DefaultNamespaceSlug] = NamespaceRef{ID: id, Slug: "main-space"}
	r, _ := newTestResolver(f)

	e := apiEntry()
	e.NamespaceSlug = model.DefaultNamespaceSlug
	entries := []model.ServerLogEntry{e}
	r.Resolve(context.Background(), entries)

	if entries[0].NamespaceID == nil || *entries[0].NamespaceID != id || entries[0].NamespaceSlug != "main-space" {
		t.Errorf("namespace = %v %q, want %s main-space", entries[0].NamespaceID, entries[0].NamespaceSlug, id)
	}
}

// Slug "ghost": NamespaceSlug "" and NamespaceID nil, even when the entry's
// item or project belongs to a namespace.
func TestResolver_UnknownSlugLeavesNoNamespace(t *testing.T) {
	f := newFakeLookups()
	item, project, ns := uuid.New(), uuid.New(), uuid.New()
	f.items[item] = ItemRef{ProjectID: project, DisplayID: "X-1", NamespaceID: &ns, NamespaceSlug: "other"}
	f.projects[project] = NamespaceRef{ID: ns, Slug: "other"}
	r, _ := newTestResolver(f)

	plain := apiEntry()
	plain.NamespaceSlug = "ghost"
	withItem := apiEntry()
	withItem.NamespaceSlug = "ghost"
	withItem.WorkItemID = ptr(item)
	withProject := apiEntry()
	withProject.NamespaceSlug = "ghost"
	withProject.ProjectID = ptr(project)
	entries := []model.ServerLogEntry{plain, withItem, withProject}
	r.Resolve(context.Background(), entries)

	for i, e := range entries {
		if e.NamespaceSlug != "" || e.NamespaceID != nil {
			t.Errorf("entry %d namespace = %v %q, want none", i, e.NamespaceID, e.NamespaceSlug)
		}
	}
	if entries[1].ItemDisplayID != "X-1" {
		t.Errorf("the item's display ID should still be filled in, got %q", entries[1].ItemDisplayID)
	}
}

// A task entry with ProjectID only.
func TestResolver_ProjectOnlyEntryGetsNamespace(t *testing.T) {
	f := newFakeLookups()
	project, ns := uuid.New(), uuid.New()
	f.projects[project] = NamespaceRef{ID: ns, Slug: "acme"}
	r, _ := newTestResolver(f)

	e := model.ServerLogEntry{ID: uuid.Must(uuid.NewV7()), Kind: model.ServerLogKindTask, ProjectID: ptr(project)}
	entries := []model.ServerLogEntry{e}
	r.Resolve(context.Background(), entries)

	if entries[0].NamespaceID == nil || *entries[0].NamespaceID != ns || entries[0].NamespaceSlug != "acme" {
		t.Errorf("namespace = %v %q, want %s acme", entries[0].NamespaceID, entries[0].NamespaceSlug, ns)
	}
}

// An entry whose item is not found takes its namespace from its project; an
// entry whose item is found has its namespace from the item, or none, and its
// project is not asked.
func TestResolver_ProjectFillsNamespaceWhenItemNotFound(t *testing.T) {
	f := newFakeLookups()
	gone, found, goneProject, foundProject, ns := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	f.items[found] = ItemRef{ProjectID: foundProject, DisplayID: "X-1"} // in no namespace
	f.projects[goneProject] = NamespaceRef{ID: ns, Slug: "acme"}
	f.projects[foundProject] = NamespaceRef{ID: uuid.New(), Slug: "other"}
	r, _ := newTestResolver(f)

	itemGone := apiEntry()
	itemGone.WorkItemID, itemGone.ProjectID = ptr(gone), ptr(goneProject)
	itemFound := apiEntry()
	itemFound.WorkItemID, itemFound.ProjectID = ptr(found), ptr(foundProject)
	entries := []model.ServerLogEntry{itemGone, itemFound}
	r.Resolve(context.Background(), entries)

	if e := entries[0]; e.NamespaceID == nil || *e.NamespaceID != ns || e.NamespaceSlug != "acme" {
		t.Errorf("item not found: namespace = %v %q, want %s acme from its project", e.NamespaceID, e.NamespaceSlug, ns)
	}
	if e := entries[1]; e.NamespaceID != nil || e.NamespaceSlug != "" {
		t.Errorf("item found in no namespace: namespace = %v %q, want none", e.NamespaceID, e.NamespaceSlug)
	}
	if got := f.askedFor("ProjectNamespaces"); len(got) != 1 || got[0] != goneProject.String() {
		t.Errorf("ProjectNamespaces asked for %v, want only [%s]", got, goneProject)
	}
	checkInvariant(t, entries[0])
	checkInvariant(t, entries[1])
}

func TestResolver_FillsEmail(t *testing.T) {
	f := newFakeLookups()
	user, known := uuid.New(), uuid.New()
	f.emails[user] = "a@example.com"
	r, _ := newTestResolver(f)

	e := apiEntry()
	e.UserID = ptr(user)
	kept := apiEntry()
	kept.UserID, kept.UserEmail = ptr(known), "kept@example.com"
	entries := []model.ServerLogEntry{e, kept}
	r.Resolve(context.Background(), entries)

	if entries[0].UserEmail != "a@example.com" {
		t.Errorf("UserEmail = %q, want a@example.com", entries[0].UserEmail)
	}
	if entries[1].UserEmail != "kept@example.com" {
		t.Errorf("an email already on the entry changed to %q", entries[1].UserEmail)
	}
}

// NamespacesBySlug errors: slug cleared, no panic, other entries resolved.
func TestResolver_LookupErrorLeavesEntryWithoutNamespace(t *testing.T) {
	f := newFakeLookups()
	f.errNamespaces = errors.New("db down")
	user, project, ns := uuid.New(), uuid.New(), uuid.New()
	f.emails[user] = "a@example.com"
	f.projects[project] = NamespaceRef{ID: ns, Slug: "acme"}
	r, _ := newTestResolver(f)

	slugged := apiEntry()
	slugged.NamespaceSlug = "acme"
	slugged.ProjectID = ptr(project)
	other := apiEntry()
	other.UserID = ptr(user)
	entries := []model.ServerLogEntry{slugged, other}
	r.Resolve(context.Background(), entries)

	if entries[0].NamespaceSlug != "" || entries[0].NamespaceID != nil {
		t.Errorf("namespace = %v %q, want none after a failed lookup", entries[0].NamespaceID, entries[0].NamespaceSlug)
	}
	if entries[1].UserEmail != "a@example.com" {
		t.Errorf("the other entry's email = %q, want it resolved", entries[1].UserEmail)
	}
}

// A cancelled context never leaves a slug without an ID.
func TestResolver_CancelledContextKeepsInvariant(t *testing.T) {
	f := newFakeLookups()
	f.namespaces["acme"] = NamespaceRef{ID: uuid.New(), Slug: "acme"}
	r, _ := newTestResolver(f)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	e := apiEntry()
	e.NamespaceSlug = "acme"
	entries := []model.ServerLogEntry{e}
	r.Resolve(ctx, entries)

	checkInvariant(t, entries[0])
}

// Two batches with the same key: KeyOwners called once.
func TestResolver_CachesKeyOwners(t *testing.T) {
	f := newFakeLookups()
	key, session := uuid.New(), uuid.New()
	f.owners[key] = KeyOwner{SessionID: &session}
	r, clock := newTestResolver(f)

	// A key's owner never changes, so a found one is kept past every lookup
	// TTL: the second and third reads are an hour and more apart.
	for range 3 {
		entries := []model.ServerLogEntry{keyEntry(key)}
		r.Resolve(context.Background(), entries)
		if entries[0].SessionID == nil || *entries[0].SessionID != session {
			t.Fatalf("SessionID = %v, want %s", entries[0].SessionID, session)
		}
		clock.advance(61 * time.Minute)
	}
	if got := f.callCount("KeyOwners"); got != 1 {
		t.Errorf("KeyOwners called %d times, want 1", got)
	}
}

// Advance the fake clock 31 s: KeyOwners called again, and an owner that has
// appeared in the meantime is found.
func TestResolver_MissedKeyIsRetriedAfter30s(t *testing.T) {
	f := newFakeLookups()
	key, session := uuid.New(), uuid.New()
	r, clock := newTestResolver(f)

	entries := []model.ServerLogEntry{keyEntry(key)}
	r.Resolve(context.Background(), entries)
	clock.advance(29 * time.Second)
	entries = append(entries, keyEntry(key))
	r.Resolve(context.Background(), entries[1:])
	if got := f.callCount("KeyOwners"); got != 1 {
		t.Fatalf("KeyOwners called %d times within 30 s, want 1", got)
	}

	f.mu.Lock()
	f.owners[key] = KeyOwner{SessionID: &session}
	f.mu.Unlock()
	clock.advance(2 * time.Second)
	again := []model.ServerLogEntry{keyEntry(key)}
	r.Resolve(context.Background(), again)
	if got := f.callCount("KeyOwners"); got != 2 {
		t.Errorf("KeyOwners called %d times after 31 s, want 2", got)
	}
	if again[0].SessionID == nil || again[0].ActorType != model.ServerLogActorAgentSession {
		t.Errorf("the key's owner was not picked up: %v %q", again[0].SessionID, again[0].ActorType)
	}
}

// No owner: ActorType unchanged.
func TestResolver_PlainUserKeyStaysAPIKey(t *testing.T) {
	f := newFakeLookups()
	r, _ := newTestResolver(f)

	entries := []model.ServerLogEntry{keyEntry(uuid.New())}
	r.Resolve(context.Background(), entries)

	if entries[0].ActorType != model.ServerLogActorAPIKey {
		t.Errorf("ActorType = %q, want api_key", entries[0].ActorType)
	}
	if entries[0].SessionID != nil || entries[0].ConversationID != nil {
		t.Errorf("session or conversation set for a plain key")
	}
}

// Only a user key can belong to a session; a key that is not, or an entry that
// already names a session or conversation, makes no lookup.
func TestResolver_SkipsKeysItMustNotLookUp(t *testing.T) {
	f := newFakeLookups()
	r, _ := newTestResolver(f)

	system := apiEntry()
	system.KeyID, system.KeyType = ptr(uuid.New()), "system"
	named := keyEntry(uuid.New())
	named.SessionID = ptr(uuid.New())
	chat := keyEntry(uuid.New())
	chat.ConversationID = ptr(uuid.New())
	noKey := apiEntry()
	entries := []model.ServerLogEntry{system, named, chat, noKey}
	r.Resolve(context.Background(), entries)

	if got := f.callCount("KeyOwners"); got != 0 {
		t.Errorf("KeyOwners called %d times, want 0", got)
	}
}

// One lookup per kind for a batch, with each distinct ID asked for once, and a
// repeat batch served from the cache.
func TestResolver_BatchesDistinctIDs(t *testing.T) {
	f := newFakeLookups()
	user, ns, key, item, project := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	f.emails[user] = "a@example.com"
	f.namespaces["acme"] = NamespaceRef{ID: ns, Slug: "acme"}
	r, _ := newTestResolver(f)

	// Five request entries share a user, a slug, a key and an item; five task
	// entries share a project, which only an entry with no namespace and no
	// item asks for.
	var entries []model.ServerLogEntry
	for range 5 {
		e := keyEntry(key)
		e.UserID, e.NamespaceSlug, e.WorkItemID = ptr(user), "acme", ptr(item)
		entries = append(entries, e)
	}
	for range 5 {
		entries = append(entries, model.ServerLogEntry{ID: uuid.Must(uuid.NewV7()), Kind: model.ServerLogKindTask, ProjectID: ptr(project)})
	}
	r.Resolve(context.Background(), entries)
	for name, want := range map[string]string{
		"UserEmails": user.String(), "NamespacesBySlug": "acme", "KeyOwners": key.String(),
		"Items": item.String(), "ProjectNamespaces": project.String(),
	} {
		if got := f.callCount(name); got != 1 {
			t.Errorf("%s called %d times, want 1", name, got)
		}
		if got := f.askedFor(name); len(got) != 1 || got[0] != want {
			t.Errorf("%s asked for %v, want [%s] once", name, got, want)
		}
	}

	r.Resolve(context.Background(), []model.ServerLogEntry{entries[0], entries[5]})
	for _, name := range []string{"UserEmails", "NamespacesBySlug", "KeyOwners", "Items", "ProjectNamespaces"} {
		if got := f.callCount(name); got != 1 {
			t.Errorf("a repeat batch called %s again: %d calls", name, got)
		}
	}
}

// A full lookup cache is emptied for the next new key, without a scan for
// what has expired: afterwards it holds that key alone, though half of what
// it held was still live.
func TestTTLCache_FullCacheIsEmptiedForANewKey(t *testing.T) {
	c := newTTLCache[int, string](time.Minute)
	t0 := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	for i := range lookupCacheCap {
		at := t0
		if i%2 == 1 {
			at = t0.Add(30 * time.Second)
		}
		c.put(i, "v", true, at)
	}
	// Past the first half's expiry, inside the second half's.
	now := t0.Add(time.Minute + time.Second)
	c.put(lookupCacheCap, "new", true, now)
	if len(c.m) != 1 {
		t.Fatalf("cache holds %d entries after a put at the cap, want 1", len(c.m))
	}
	if v, found, hit := c.get(lookupCacheCap, now); !hit || !found || v != "new" {
		t.Errorf("the new key reads %q found=%v hit=%v, want it held", v, found, hit)
	}
	// A key already held is updated in place, at the cap too.
	full := newTTLCache[int, string](time.Minute)
	for i := range lookupCacheCap {
		full.put(i, "v", true, t0)
	}
	full.put(0, "again", true, t0)
	if len(full.m) != lookupCacheCap {
		t.Errorf("updating a held key at the cap left %d entries, want %d", len(full.m), lookupCacheCap)
	}
}

// Lookups other than key owners are cached for 60 s.
func TestResolver_OtherLookupsCachedFor60s(t *testing.T) {
	f := newFakeLookups()
	user := uuid.New()
	f.emails[user] = "a@example.com"
	r, clock := newTestResolver(f)

	resolve := func() {
		e := apiEntry()
		e.UserID = ptr(user)
		r.Resolve(context.Background(), []model.ServerLogEntry{e})
	}
	resolve()
	clock.advance(59 * time.Second)
	resolve()
	if got := f.callCount("UserEmails"); got != 1 {
		t.Fatalf("UserEmails called %d times within 60 s, want 1", got)
	}
	clock.advance(2 * time.Second)
	resolve()
	if got := f.callCount("UserEmails"); got != 2 {
		t.Errorf("UserEmails called %d times after 61 s, want 2", got)
	}
}

// A found key owner is kept past the cap by dropping the oldest, never more
// than the cap.
func TestResolver_KeyOwnerCacheDropsOldestAtCap(t *testing.T) {
	f := newFakeLookups()
	r, _ := newTestResolver(f)
	first := uuid.New()
	session := uuid.New()
	f.owners[first] = KeyOwner{SessionID: &session}
	r.Resolve(context.Background(), []model.ServerLogEntry{keyEntry(first)})

	for range keyOwnerCacheCap {
		k := uuid.New()
		f.owners[k] = KeyOwner{SessionID: &session}
		r.Resolve(context.Background(), []model.ServerLogEntry{keyEntry(k)})
	}
	if n := r.foundKeyOwners(); n != keyOwnerCacheCap {
		t.Errorf("cache holds %d owners, want the cap %d", n, keyOwnerCacheCap)
	}
	before := f.callCount("KeyOwners")
	r.Resolve(context.Background(), []model.ServerLogEntry{keyEntry(first)})
	if f.callCount("KeyOwners") != before+1 {
		t.Errorf("the oldest key was not dropped from the cache")
	}
}

// Resolve is safe to call from several goroutines.
func TestResolver_ConcurrentUse(t *testing.T) {
	f := newFakeLookups()
	key, session, ns := uuid.New(), uuid.New(), uuid.New()
	f.owners[key] = KeyOwner{SessionID: &session}
	f.namespaces["acme"] = NamespaceRef{ID: ns, Slug: "acme"}
	r, _ := newTestResolver(f)

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 50 {
				e := keyEntry(key)
				e.NamespaceSlug = "acme"
				entries := []model.ServerLogEntry{e}
				r.Resolve(context.Background(), entries)
				checkInvariant(t, entries[0])
			}
		}()
	}
	wg.Wait()
}

// foundKeyOwners is how many key owners the resolver remembers for good.
func (r *Resolver) foundKeyOwners() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.owners.found)
}
