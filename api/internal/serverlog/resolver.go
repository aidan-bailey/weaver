package serverlog

import (
	"context"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
)

// KeyOwner is what an API key was minted for. A key of an agent session has a
// SessionID and the session's work item; a key of an assistant conversation
// has a ConversationID and, for a chat about an item, that item.
type KeyOwner struct{ SessionID, ConversationID, WorkItemID *uuid.UUID }

// ItemRef is a work item with its project and the project's namespace. A
// project in no namespace has a nil NamespaceID and an empty NamespaceSlug.
type ItemRef struct {
	ProjectID     uuid.UUID
	DisplayID     string
	NamespaceID   *uuid.UUID
	NamespaceSlug string
}

// NamespaceRef is a namespace by ID and slug.
type NamespaceRef struct {
	ID   uuid.UUID
	Slug string
}

// Lookups are the resolver's batched reads. A key or ID with no match is
// absent from the returned map.
type Lookups interface {
	KeyOwners(ctx context.Context, keyIDs []uuid.UUID) (map[uuid.UUID]KeyOwner, error)
	Items(ctx context.Context, itemIDs []uuid.UUID) (map[uuid.UUID]ItemRef, error)
	ProjectNamespaces(ctx context.Context, projectIDs []uuid.UUID) (map[uuid.UUID]NamespaceRef, error)
	NamespacesBySlug(ctx context.Context, slugs []string) (map[string]NamespaceRef, error)
	UserEmails(ctx context.Context, userIDs []uuid.UUID) (map[uuid.UUID]string, error)
}

const (
	// keyOwnerCacheCap bounds the keys whose owner is remembered for the
	// process's life; the oldest is dropped first.
	keyOwnerCacheCap = 10_000
	// missedKeyTTL is how long a key with no owner stays unasked: an agent's
	// session row can appear just after its first request.
	missedKeyTTL = 30 * time.Second
	// lookupTTL is how long any other answer, found or not, is reused.
	lookupTTL = 60 * time.Second
	// lookupCacheCap bounds one TTL cache; a full one is emptied, because
	// nothing in it is worth more than a lookup.
	lookupCacheCap = 10_000
)

// Resolver fills in what capture sites leave out of an entry: the agent
// session or assistant conversation behind an API key, the namespace, the
// item's display ID and the user's email. It fails closed: a namespace it
// cannot establish leaves both NamespaceID and NamespaceSlug empty, so a
// namespace admin never sees another namespace's entry.
//
// It is safe for concurrent use.
type Resolver struct {
	lookups Lookups
	now     func() time.Time
	logger  zerolog.Logger

	mu         sync.Mutex
	owners     *keyOwnerCache
	items      *ttlCache[uuid.UUID, ItemRef]
	projects   *ttlCache[uuid.UUID, NamespaceRef]
	namespaces *ttlCache[string, NamespaceRef]
	emails     *ttlCache[uuid.UUID, string]
}

// NewResolver returns a Resolver over l. now reads the clock the caches expire by.
func NewResolver(l Lookups, now func() time.Time, logger zerolog.Logger) *Resolver {
	return &Resolver{
		lookups:    l,
		now:        now,
		logger:     logger,
		owners:     newKeyOwnerCache(),
		items:      newTTLCache[uuid.UUID, ItemRef](lookupTTL),
		projects:   newTTLCache[uuid.UUID, NamespaceRef](lookupTTL),
		namespaces: newTTLCache[string, NamespaceRef](lookupTTL),
		emails:     newTTLCache[uuid.UUID, string](lookupTTL),
	}
}

var _ EntryResolver = (*Resolver)(nil)

// Resolve updates entries in place. Each kind of lookup runs once for the
// batch, over the distinct IDs the caches do not hold; a lookup that fails
// is logged and skipped.
func (r *Resolver) Resolve(ctx context.Context, entries []model.ServerLogEntry) {
	// Last, and even if a step panics: an entry never keeps a slug without
	// the namespace ID it belongs to.
	defer func() {
		for i := range entries {
			if entries[i].NamespaceID == nil {
				entries[i].NamespaceSlug = ""
			}
		}
	}()

	r.resolveKeyOwners(ctx, entries)
	// An entry whose URL named a namespace takes no other: when the slug does
	// not resolve, the entry stays without one rather than borrow its item's.
	urlNamed := r.resolveSlugs(ctx, entries)
	itemFound := r.resolveItems(ctx, entries, urlNamed)
	r.resolveProjects(ctx, entries, urlNamed, itemFound)
	r.resolveEmails(ctx, entries)
}

// Step 1: the session or conversation behind a user API key.
func (r *Resolver) resolveKeyOwners(ctx context.Context, entries []model.ServerLogEntry) {
	want := map[uuid.UUID]struct{}{}
	for i := range entries {
		if e := &entries[i]; e.KeyID != nil && e.KeyType == model.KeyTypeUser && e.SessionID == nil && e.ConversationID == nil {
			want[*e.KeyID] = struct{}{}
		}
	}
	owners := fetch(ctx, r, r.owners, "key_owners", want, r.lookups.KeyOwners)
	for i := range entries {
		e := &entries[i]
		if e.KeyID == nil || e.KeyType != model.KeyTypeUser || e.SessionID != nil || e.ConversationID != nil {
			continue
		}
		o, ok := owners[*e.KeyID]
		switch {
		case !ok:
			continue
		case o.SessionID != nil:
			e.SessionID, e.ActorType = copyID(o.SessionID), model.ServerLogActorAgentSession
		case o.ConversationID != nil:
			e.ConversationID, e.ActorType = copyID(o.ConversationID), model.ServerLogActorAssistant
		default:
			continue
		}
		if e.WorkItemID == nil {
			e.WorkItemID = copyID(o.WorkItemID)
		}
	}
}

// Step 2: the namespace a slug names. It returns, per entry, whether the entry
// named a namespace by slug without an ID.
func (r *Resolver) resolveSlugs(ctx context.Context, entries []model.ServerLogEntry) []bool {
	urlNamed := make([]bool, len(entries))
	want := map[string]struct{}{}
	for i := range entries {
		if e := &entries[i]; e.NamespaceSlug != "" && e.NamespaceID == nil {
			urlNamed[i] = true
			want[e.NamespaceSlug] = struct{}{}
		}
	}
	found := fetch(ctx, r, r.namespaces, "namespaces_by_slug", want, r.lookups.NamespacesBySlug)
	for i := range entries {
		if !urlNamed[i] {
			continue
		}
		e := &entries[i]
		ref, ok := found[e.NamespaceSlug]
		e.NamespaceSlug = ""
		if ok {
			setNamespace(e, ref.ID, ref.Slug)
		}
	}
	return urlNamed
}

// Step 3: the work item's project and display ID, and its namespace for an
// entry that has none. It returns, per entry, whether the item was found.
func (r *Resolver) resolveItems(ctx context.Context, entries []model.ServerLogEntry, urlNamed []bool) []bool {
	itemFound := make([]bool, len(entries))
	want := map[uuid.UUID]struct{}{}
	for i := range entries {
		if entries[i].WorkItemID != nil {
			want[*entries[i].WorkItemID] = struct{}{}
		}
	}
	items := fetch(ctx, r, r.items, "items", want, r.lookups.Items)
	for i := range entries {
		e := &entries[i]
		if e.WorkItemID == nil {
			continue
		}
		ref, ok := items[*e.WorkItemID]
		if !ok {
			continue
		}
		itemFound[i] = true
		if e.ProjectID == nil {
			e.ProjectID = copyID(&ref.ProjectID)
		}
		if e.ItemDisplayID == "" {
			e.ItemDisplayID = ref.DisplayID
		}
		if e.NamespaceID == nil && !urlNamed[i] && ref.NamespaceID != nil {
			setNamespace(e, *ref.NamespaceID, ref.NamespaceSlug)
		}
	}
	return itemFound
}

// Step 4: the namespace of a project, for an entry with no item to say.
func (r *Resolver) resolveProjects(ctx context.Context, entries []model.ServerLogEntry, urlNamed, itemFound []bool) {
	needs := func(i int) bool {
		e := &entries[i]
		return e.NamespaceID == nil && e.ProjectID != nil && !urlNamed[i] && !itemFound[i]
	}
	want := map[uuid.UUID]struct{}{}
	for i := range entries {
		if needs(i) {
			want[*entries[i].ProjectID] = struct{}{}
		}
	}
	projects := fetch(ctx, r, r.projects, "project_namespaces", want, r.lookups.ProjectNamespaces)
	for i := range entries {
		if !needs(i) {
			continue
		}
		if ref, ok := projects[*entries[i].ProjectID]; ok {
			setNamespace(&entries[i], ref.ID, ref.Slug)
		}
	}
}

// Step 5: the email of the entry's user.
func (r *Resolver) resolveEmails(ctx context.Context, entries []model.ServerLogEntry) {
	want := map[uuid.UUID]struct{}{}
	for i := range entries {
		if e := &entries[i]; e.UserID != nil && e.UserEmail == "" {
			want[*e.UserID] = struct{}{}
		}
	}
	emails := fetch(ctx, r, r.emails, "user_emails", want, r.lookups.UserEmails)
	for i := range entries {
		if e := &entries[i]; e.UserID != nil && e.UserEmail == "" {
			e.UserEmail = emails[*e.UserID]
		}
	}
}

// setNamespace sets both namespace fields or neither: a namespace with no
// slug is not one an entry can carry.
func setNamespace(e *model.ServerLogEntry, id uuid.UUID, slug string) {
	if slug == "" {
		return
	}
	e.NamespaceID, e.NamespaceSlug = &id, slug
}

func copyID(id *uuid.UUID) *uuid.UUID {
	if id == nil {
		return nil
	}
	c := *id
	return &c
}

// fetch returns the values for the wanted keys that exist, asking call once
// for the keys the cache does not know and remembering each answer, a miss
// included. A failed call is logged at warn and its keys are left unasked, so
// the next batch tries again.
func fetch[K comparable, V any](ctx context.Context, r *Resolver, c lookupStore[K, V], what string, want map[K]struct{},
	call func(context.Context, []K) (map[K]V, error)) map[K]V {
	out := make(map[K]V, len(want))
	if len(want) == 0 {
		return out
	}
	var missing []K
	r.mu.Lock()
	now := r.now()
	for k := range want {
		v, found, hit := c.get(k, now)
		switch {
		case !hit:
			missing = append(missing, k)
		case found:
			out[k] = v
		}
	}
	r.mu.Unlock()
	if len(missing) == 0 || ctx.Err() != nil {
		return out
	}
	got, err := call(ctx, missing)
	if err != nil {
		r.logger.Warn().Err(err).Str("lookup", what).Msg("server log lookup failed; entries keep what capture gave them")
		return out
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	now = r.now()
	for _, k := range missing {
		v, ok := got[k]
		c.put(k, v, ok, now)
		if ok {
			out[k] = v
		}
	}
	return out
}

// lookupStore is a cache of lookup answers. Callers hold the Resolver's mutex.
type lookupStore[K comparable, V any] interface {
	// get reports the remembered answer: found says whether the key exists,
	// hit whether anything is remembered about it.
	get(k K, now time.Time) (v V, found, hit bool)
	put(k K, v V, found bool, now time.Time)
}

type ttlEntry[V any] struct {
	v       V
	found   bool
	expires time.Time
}

// ttlCache remembers answers, and misses, for a fixed time.
type ttlCache[K comparable, V any] struct {
	ttl time.Duration
	m   map[K]ttlEntry[V]
}

func newTTLCache[K comparable, V any](ttl time.Duration) *ttlCache[K, V] {
	return &ttlCache[K, V]{ttl: ttl, m: map[K]ttlEntry[V]{}}
}

func (c *ttlCache[K, V]) get(k K, now time.Time) (V, bool, bool) {
	e, ok := c.m[k]
	if !ok || !now.Before(e.expires) {
		var zero V
		return zero, false, false
	}
	return e.v, e.found, true
}

func (c *ttlCache[K, V]) put(k K, v V, found bool, now time.Time) {
	// A full cache is emptied without a scan for expired entries: the scan
	// would run on every insert while the cache stays near its cap, and
	// nothing in it is worth more than a lookup.
	if _, ok := c.m[k]; !ok && len(c.m) >= lookupCacheCap {
		clear(c.m)
	}
	c.m[k] = ttlEntry[V]{v: v, found: found, expires: now.Add(c.ttl)}
}

// keyOwnerCache keeps an owner it found for good, up to keyOwnerCacheCap keys,
// and a key with no owner for missedKeyTTL.
type keyOwnerCache struct {
	found  map[uuid.UUID]KeyOwner
	order  []uuid.UUID // oldest first
	missed *ttlCache[uuid.UUID, struct{}]
}

func newKeyOwnerCache() *keyOwnerCache {
	return &keyOwnerCache{found: map[uuid.UUID]KeyOwner{}, missed: newTTLCache[uuid.UUID, struct{}](missedKeyTTL)}
}

func (c *keyOwnerCache) get(k uuid.UUID, now time.Time) (KeyOwner, bool, bool) {
	if o, ok := c.found[k]; ok {
		return o, true, true
	}
	_, _, hit := c.missed.get(k, now)
	return KeyOwner{}, false, hit
}

func (c *keyOwnerCache) put(k uuid.UUID, o KeyOwner, found bool, now time.Time) {
	if !found {
		c.missed.put(k, struct{}{}, false, now)
		return
	}
	if _, ok := c.found[k]; !ok {
		if len(c.order) >= keyOwnerCacheCap {
			delete(c.found, c.order[0])
			c.order = c.order[1:]
		}
		c.order = append(c.order, k)
	}
	c.found[k] = o
}
