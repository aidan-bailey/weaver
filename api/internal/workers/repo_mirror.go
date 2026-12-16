package workers

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/codeintel/manifest"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs"
	"github.com/aidan-bailey/weaver/internal/vcs/gitmirror"
)

// mirrorStore is the persistence MirrorTask needs (repository.RepoMirrorRepository).
type mirrorStore interface {
	ClaimDue(ctx context.Context, staleBefore time.Time, lease time.Duration) (*model.MirrorClaim, error)
	RecordResult(ctx context.Context, id, token uuid.UUID, res model.MirrorSyncResult) error
	ListPrunable(ctx context.Context) ([]uuid.UUID, error)
	Delete(ctx context.Context, id uuid.UUID) error
	ListIDs(ctx context.Context) (map[uuid.UUID]bool, error)
	ListCodeIntelligence(ctx context.Context) ([]model.CodeIntelligenceRepo, error)
}

// mirrorGit keeps the bare mirrors on disk (*gitmirror.Mirror).
type mirrorGit interface {
	Ensure(ctx context.Context, dir, url string) error
	Fetch(ctx context.Context, dir, token string) error
	Inspect(ctx context.Context, dir string) (model.MirrorInfo, error)
	HasOwnWork(ctx context.Context, dir string) (bool, error)
}

// credentialResolver picks a repository's token (*RepoCredentials).
type credentialResolver interface {
	Resolve(ctx context.Context, repo *model.SourceRepo) (string, error)
}

// MirrorConfig configures MirrorTask.
type MirrorConfig struct {
	Dir          string
	SyncInterval time.Duration
	FetchTimeout time.Duration
	Concurrency  int
}

// MirrorTask is the repository.mirror periodic task: it keeps a copy Weaver
// hosts of every repository linked to a project, following its upstream. Its
// cleanup never deletes a copy that holds commits upstream lacks (see
// holdsOwnWork). Run never waits on a fetch, because the scheduler runs it
// synchronously: syncs run in a pool of Concurrency goroutines, each under a
// database lease so that other worker replicas skip the repository.
type MirrorTask struct {
	store  mirrorStore
	git    mirrorGit
	creds  credentialResolver
	cfg    MirrorConfig
	logger zerolog.Logger
	now    func() time.Time

	slots    chan struct{}
	mu       sync.Mutex
	inFlight map[uuid.UUID]bool
	// keptLogged holds the IDs whose "mirror kept" line this process has
	// logged, so a copy kept for good is logged once, not on every prune. An
	// ID leaves it when its mirror is removed or is no longer kept.
	keptLogged map[uuid.UUID]bool
	wg         sync.WaitGroup
	baseCtx    context.Context
	cancel     context.CancelFunc
}

// NewMirrorTask creates a MirrorTask. Call Shutdown when the worker stops.
func NewMirrorTask(store mirrorStore, git mirrorGit, creds credentialResolver, cfg MirrorConfig, logger zerolog.Logger) *MirrorTask {
	if cfg.Concurrency < 1 {
		cfg.Concurrency = 1
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &MirrorTask{
		store: store, git: git, creds: creds, cfg: cfg, logger: logger, now: time.Now,
		slots: make(chan struct{}, cfg.Concurrency), inFlight: map[uuid.UUID]bool{}, keptLogged: map[uuid.UUID]bool{},
		baseCtx: ctx, cancel: cancel,
	}
}

// Run writes the code intelligence list, prunes mirrors no project links any
// more, then claims due mirrors for
// every free pool slot and starts their syncs. It returns without waiting
// for them; each pool goroutine goes on claiming due mirrors (see start).
func (t *MirrorTask) Run(ctx context.Context) error {
	if t.baseCtx.Err() != nil {
		return nil // shut down
	}
	var errs []error
	if err := t.writeList(ctx); err != nil {
		errs = append(errs, err)
	}
	if err := t.prune(ctx); err != nil {
		errs = append(errs, err)
	}
	for ctx.Err() == nil && t.baseCtx.Err() == nil {
		select {
		case t.slots <- struct{}{}:
		default:
			return errors.Join(errs...) // pool full
		}
		claim, err := t.claim(ctx)
		if err != nil || claim == nil {
			<-t.slots
			if err != nil {
				errs = append(errs, fmt.Errorf("claiming due mirror: %w", err))
			}
			break
		}
		t.start(claim)
	}
	return errors.Join(errs...)
}

// Shutdown cancels in-flight syncs and waits for them. A cancelled sync
// records nothing; its lease expires and a later run retries it.
func (t *MirrorTask) Shutdown() {
	t.cancel()
	t.wait()
}

func (t *MirrorTask) wait() { t.wg.Wait() }

func (t *MirrorTask) claim(ctx context.Context) (*model.MirrorClaim, error) {
	return t.store.ClaimDue(ctx, t.now().UTC().Add(-t.cfg.SyncInterval), t.cfg.FetchTimeout+time.Minute)
}

// start runs claim's sync in a pool goroutine that holds one slot. When the
// sync finishes, the goroutine claims the next due mirror itself and keeps
// the slot until nothing is due, so a backlog drains at pool speed instead
// of one claim per slot per tick.
func (t *MirrorTask) start(claim *model.MirrorClaim) {
	t.setInFlight(claim.Repo.ID, true)
	t.wg.Add(1)
	go func() {
		defer func() {
			<-t.slots
			t.wg.Done()
		}()
		for claim != nil {
			t.sync(claim)
			t.setInFlight(claim.Repo.ID, false)
			claim = t.claimNext()
		}
	}()
}

// claimNext claims another due mirror for the slot a sync just freed, or
// returns nil when nothing is due or the task is shutting down.
func (t *MirrorTask) claimNext() *model.MirrorClaim {
	if t.baseCtx.Err() != nil {
		return nil
	}
	claim, err := t.claim(t.baseCtx)
	if err != nil {
		if t.baseCtx.Err() == nil {
			t.logger.Error().Err(err).Msg("claiming next due mirror failed")
		}
		return nil
	}
	if claim != nil {
		t.setInFlight(claim.Repo.ID, true)
	}
	return claim
}

func (t *MirrorTask) setInFlight(id uuid.UUID, on bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if on {
		t.inFlight[id] = true
	} else {
		delete(t.inFlight, id)
	}
}

func (t *MirrorTask) isInFlight(id uuid.UUID) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.inFlight[id]
}

func (t *MirrorTask) dir(id uuid.UUID) string {
	return filepath.Join(t.cfg.Dir, id.String()+".git")
}

func (t *MirrorTask) sync(claim *model.MirrorClaim) {
	repo := &claim.Repo
	log := t.logger.With().Str("repository_id", repo.ID.String()).Logger()
	ctx, cancel := context.WithTimeout(t.baseCtx, t.cfg.FetchTimeout)
	defer cancel()

	res := t.syncOne(ctx, repo, log)
	if t.baseCtx.Err() != nil {
		log.Info().Msg("mirror sync cancelled by shutdown; its lease will expire")
		return
	}
	err := t.store.RecordResult(t.baseCtx, repo.ID, claim.Token, res)
	switch {
	case errors.Is(err, model.ErrNotFound):
		log.Info().Msg("mirror sync result dropped: the lease was lost or the mirror was removed")
	case err != nil:
		log.Error().Err(err).Msg("recording mirror sync result failed")
	}
}

func (t *MirrorTask) syncOne(ctx context.Context, repo *model.SourceRepo, log zerolog.Logger) model.MirrorSyncResult {
	dir := t.dir(repo.ID)
	token, err := t.creds.Resolve(ctx, repo)
	if err == nil {
		err = t.git.Ensure(ctx, dir, repo.URL)
	}
	if err == nil {
		err = t.git.Fetch(ctx, dir, token)
	}
	var info model.MirrorInfo
	if err == nil {
		info, err = t.git.Inspect(ctx, dir)
	}
	if err != nil {
		key := mirrorErrorKey(err)
		log.Warn().Err(err).Str("error_key", key).Msg("mirror sync failed")
		return model.MirrorSyncResult{Status: model.MirrorStatusError, ErrorKey: &key}
	}
	return model.MirrorSyncResult{Status: model.MirrorStatusOK, Info: &info}
}

func mirrorErrorKey(err error) string {
	var ce *CredentialError
	switch {
	case errors.As(err, &ce):
		return ce.Key
	case errors.Is(err, gitmirror.ErrTimeout):
		return model.SourceRepoErrMirrorTimeout
	case errors.Is(err, gitmirror.ErrHostBlocked):
		return model.SourceRepoErrMirrorHostBlocked
	case errors.Is(err, vcs.ErrNotFound):
		return model.SourceRepoErrNotFound
	case errors.Is(err, vcs.ErrAuth):
		return model.SourceRepoErrAuthFailed
	default:
		return model.SourceRepoErrFetchFailed
	}
}

// writeList writes the repositories with code intelligence switched on to
// the mirrors directory, where the code intelligence supervisor reads it. The
// file is rewritten only when it changes. Its temporary name
// (manifest.FileName + ".new") is not a ".tmp-" entry, and prune ignores any
// name that is not "<uuid>.git", so prune leaves both alone.
func (t *MirrorTask) writeList(ctx context.Context) error {
	repos, err := t.store.ListCodeIntelligence(ctx)
	if err != nil {
		return fmt.Errorf("listing code intelligence repositories: %w", err)
	}
	list := make([]manifest.Repository, len(repos))
	for i, r := range repos {
		list[i] = manifest.Repository{ID: r.ID, Name: r.Name}
	}
	changed, err := manifest.Write(t.cfg.Dir, list)
	if err != nil {
		return fmt.Errorf("writing code intelligence list: %w", err)
	}
	if changed {
		t.logger.Info().Int("repositories", len(list)).Msg("code intelligence list written")
	}
	return nil
}

// holdsOwnWork reports whether the mirror at dir holds commits no upstream
// has, which only Weaver's copy keeps. A directory that does not exist, or a
// mirror still in the old layout (no refs/upstream/*, so every branch would
// look like own work, and it never took a push), holds none. A mirror whose
// layout version is unknown is an error, so the caller keeps it: a newer
// Weaver may have taken pushes into it.
func (t *MirrorTask) holdsOwnWork(ctx context.Context, dir string) (bool, error) {
	_, err := os.Stat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("checking %s: %w", dir, err)
	}
	converted, err := gitmirror.CheckLayout(dir)
	if err != nil {
		return false, fmt.Errorf("checking %s: %w", dir, err)
	}
	if !converted {
		return false, nil
	}
	return t.git.HasOwnWork(ctx, dir)
}

// prune removes mirrors no project links any more (skipping any with a live
// lease, or in flight here), mirror directories with no row (a repository
// hard-deleted with its namespace), and temp directories a crashed Ensure
// left behind. It keeps a mirror that holds commits upstream lacks, and one
// whose check fails, since deleting either could lose pushed work; a kept
// mirror's row stays too.
func (t *MirrorTask) prune(ctx context.Context) error {
	var errs []error
	kept := map[uuid.UUID]bool{}   // kept this pass: remembered in keptLogged
	unsure := map[uuid.UUID]bool{} // not looked at this pass: left as they are
	ids, err := t.store.ListPrunable(ctx)
	if err != nil {
		return fmt.Errorf("listing prunable mirrors: %w", err)
	}
	for _, id := range ids {
		if t.isInFlight(id) {
			unsure[id] = true
			continue
		}
		keep, err := t.holdsOwnWork(ctx, t.dir(id))
		if err != nil {
			unsure[id] = true
			errs = append(errs, fmt.Errorf("checking mirror %s for own work: %w", id, err))
			continue
		}
		if keep {
			t.noteKept(id, kept, "mirror kept: it holds commits its upstream lacks")
			continue
		}
		if err := os.RemoveAll(t.dir(id)); err != nil {
			errs = append(errs, fmt.Errorf("removing mirror %s: %w", id, err))
			continue
		}
		if err := t.store.Delete(ctx, id); err != nil {
			errs = append(errs, err)
		}
	}

	// Read the directory before the rows: a claim inserts its row before
	// Ensure creates the directory, so every directory listed here whose
	// repository is being mirrored has a row by the time ListIDs runs.
	entries, err := os.ReadDir(t.cfg.Dir)
	if err != nil {
		return errors.Join(append(errs, fmt.Errorf("reading mirror dir: %w", err))...)
	}
	known, err := t.store.ListIDs(ctx)
	if err != nil {
		return errors.Join(append(errs, fmt.Errorf("listing mirrors: %w", err))...)
	}
	for _, e := range entries {
		name := e.Name()
		path := filepath.Join(t.cfg.Dir, name)
		if strings.HasPrefix(name, ".tmp-") {
			// File times are wall-clock, so age them with time.Since, not t.now.
			if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > t.cfg.FetchTimeout {
				if err := os.RemoveAll(path); err != nil {
					errs = append(errs, fmt.Errorf("removing %s: %w", name, err))
				}
			}
			continue
		}
		id, err := uuid.Parse(strings.TrimSuffix(name, ".git"))
		if err != nil || !strings.HasSuffix(name, ".git") || known[id] {
			continue
		}
		if t.isInFlight(id) {
			unsure[id] = true
			continue
		}
		keep, err := t.holdsOwnWork(ctx, path)
		if err != nil {
			unsure[id] = true
			errs = append(errs, fmt.Errorf("checking orphan mirror %s for own work: %w", name, err))
			continue
		}
		if keep {
			t.noteKept(id, kept, "orphan mirror kept: it holds commits its upstream lacks")
			continue
		}
		if err := os.RemoveAll(path); err != nil {
			errs = append(errs, fmt.Errorf("removing orphan mirror %s: %w", name, err))
		}
	}
	t.forgetKept(kept, unsure)
	return errors.Join(errs...)
}

// noteKept records that the pass kept id's mirror and logs it, unless this
// process has already logged it.
func (t *MirrorTask) noteKept(id uuid.UUID, kept map[uuid.UUID]bool, msg string) {
	kept[id] = true
	t.mu.Lock()
	seen := t.keptLogged[id]
	t.keptLogged[id] = true
	t.mu.Unlock()
	if !seen {
		t.logger.Info().Str("repository_id", id.String()).Msg(msg)
	}
}

// forgetKept drops every remembered ID a finished pass neither kept nor left
// unexamined: its mirror was removed or is no longer kept, so keeping it later
// is news again, and the memory stays as small as the set of kept copies.
func (t *MirrorTask) forgetKept(kept, unsure map[uuid.UUID]bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for id := range t.keptLogged {
		if !kept[id] && !unsure[id] {
			delete(t.keptLogged, id)
		}
	}
}
