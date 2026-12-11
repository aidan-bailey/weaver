package codeintel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/codeintel/manifest"
)

// The states of a repository, as /status reports them.
const (
	statePreparing   = "preparing"
	stateStarting    = "starting"
	stateReady       = "ready"
	stateError       = "error"
	stateUnsupported = "unsupported"
)

const (
	// defaultPollInterval is the time between two passes when Config has none.
	defaultPollInterval = 30 * time.Second
	// backoffBase is the wait after a repository's first failure; it doubles
	// with each further one up to backoffMax. A successful start or a new
	// head commit resets it.
	backoffBase = 10 * time.Second
	backoffMax  = 5 * time.Minute
	// rssLogInterval is how often a ready instance's memory is logged.
	rssLogInterval = 10 * time.Minute
	// maxReason bounds the failure reason /status carries; the log has the rest.
	maxReason = 300
	// stateFile is the instance directory's record of what its checkout holds.
	stateFile = "state.json"
)

// Config is the supervisor's settings.
type Config struct {
	// MirrorDir holds the bare mirrors (<uuid>.git) and the list of
	// repositories (manifest.FileName), read only.
	MirrorDir string
	// DataDir holds checkouts/<id>, instances/<id>, cache/ and home/.
	DataDir string
	// Token is the bearer token the HTTP API requires.
	Token string
	// SerenaBin is the serena executable.
	SerenaBin string
	// PathEnv is the PATH children get; nothing else of the supervisor's own
	// environment reaches them.
	PathEnv string
	// LanguageServersDir, when set, is the directory of language servers
	// fetched ahead of time that every instance's home links to (see
	// InstanceSpec.LanguageServersDir).
	LanguageServersDir string
	// PollInterval is the time between passes of Run (30s when zero).
	PollInterval time.Duration
}

// RepoStatus is what /status reports for one listed repository.
type RepoStatus struct {
	ID               uuid.UUID `json:"id"`
	Name             string    `json:"name"`
	State            string    `json:"state"`
	Branch           string    `json:"branch"`
	Commit           string    `json:"commit"`
	Languages        []string  `json:"languages"`
	LanguagesDropped []string  `json:"languages_dropped"`
	Dependencies     DepResult `json:"dependencies"`
	RSSBytes         int64     `json:"rss_bytes"`
	Since            time.Time `json:"since"`
	Error            string    `json:"error"`
}

// repoState is the supervisor's record of one repository. Only the loop
// goroutine writes it, and always with Supervisor.mu held; the handlers read
// it under the same mutex. The loop goroutine itself reads it without.
type repoState struct {
	id        uuid.UUID
	name      string
	state     string
	branch    string
	commit    string
	languages []string
	dropped   []string
	deps      DepResult
	since     time.Time
	reason    string

	inst *Instance // set while state is ready

	failures   int       // consecutive failures of the commit
	retryAt    time.Time // the earliest next attempt after a failure
	lastRSSLog time.Time
}

// savedState is instances/<id>/state.json: the commit the checkout and its
// installed dependencies were last prepared for.
type savedState struct {
	Commit       string    `json:"commit"`
	Dependencies DepResult `json:"dependencies"`
}

// Supervisor keeps one verified Serena instance per listed repository, ready
// at its mirror's head, and serves them over HTTP.
type Supervisor struct {
	cfg       Config
	logger    zerolog.Logger
	git       *Git
	installer *Installer
	now       func() time.Time
	rssEvery  time.Duration

	mu     sync.Mutex
	repos  map[uuid.UUID]*repoState
	passed bool // a pass has completed
}

// New returns a Supervisor. Nothing runs until Run or Reconcile.
func New(cfg Config, logger zerolog.Logger) *Supervisor {
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = defaultPollInterval
	}
	s := &Supervisor{
		cfg:      cfg,
		logger:   logger,
		git:      NewGit(cfg.PathEnv),
		now:      time.Now,
		rssEvery: rssLogInterval,
		repos:    map[uuid.UUID]*repoState{},
	}
	s.installer = NewInstaller(cfg.PathEnv, s.homeDir(), s.cacheDir(), logger)
	return s
}

func (s *Supervisor) homeDir() string  { return filepath.Join(s.cfg.DataDir, "home") }
func (s *Supervisor) cacheDir() string { return filepath.Join(s.cfg.DataDir, "cache") }

func (s *Supervisor) checkoutDir(id uuid.UUID) string {
	return filepath.Join(s.cfg.DataDir, "checkouts", id.String())
}

func (s *Supervisor) instanceDir(id uuid.UUID) string {
	return filepath.Join(s.cfg.DataDir, "instances", id.String())
}

func (s *Supervisor) mirrorDir(id uuid.UUID) string {
	return filepath.Join(s.cfg.MirrorDir, id.String()+".git")
}

// Run reconciles at once and then every PollInterval until ctx ends, then
// stops every instance. It returns an error only when it cannot start.
func (s *Supervisor) Run(ctx context.Context) error {
	if err := s.ensureDirs(); err != nil {
		return err
	}
	defer s.stopAll()
	tick := time.NewTicker(s.cfg.PollInterval)
	defer tick.Stop()
	for {
		s.Reconcile(ctx)
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}

func (s *Supervisor) ensureDirs() error {
	for _, d := range []string{s.homeDir(), s.cacheDir(), filepath.Join(s.cfg.DataDir, "checkouts"), filepath.Join(s.cfg.DataDir, "instances")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return fmt.Errorf("creating %s: %w", d, err)
		}
	}
	return nil
}

// stopAll stops every instance, in parallel, and forgets them.
func (s *Supervisor) stopAll() {
	s.mu.Lock()
	var insts []*Instance
	for _, st := range s.repos {
		if st.inst != nil {
			insts = append(insts, st.inst)
			st.inst = nil
			st.state, st.reason = stateError, "the supervisor stopped"
		}
	}
	s.mu.Unlock()
	var wg sync.WaitGroup
	for _, inst := range insts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			inst.Stop()
		}()
	}
	wg.Wait()
}

// Reconcile is one pass: it reads the list, removes what is no longer listed,
// and moves each listed repository one step toward a ready instance at its
// mirror's head. Passes must not overlap (Run's loop is the only caller).
// Nothing here holds the mutex across git, an install, a start or a stop.
func (s *Supervisor) Reconcile(ctx context.Context) {
	defer func() {
		s.mu.Lock()
		s.passed = true
		s.mu.Unlock()
	}()
	list, err := manifest.Read(s.cfg.MirrorDir)
	if err != nil {
		// An unreadable list says nothing about what is listed: change nothing.
		s.logger.Error().Err(err).Msg("reading the repository list; leaving everything as it is")
		return
	}
	if err := s.ensureDirs(); err != nil {
		s.logger.Error().Err(err).Msg("preparing the data directory")
		return
	}
	active := map[uuid.UUID]manifest.Repository{}
	for _, r := range list.Repositories {
		if mirrorExists(s.mirrorDir(r.ID)) {
			active[r.ID] = r
		}
	}
	s.removeInactive(active)

	ids := make([]uuid.UUID, 0, len(active))
	for id := range active {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		s.reconcileRepo(ctx, active[id])
	}
}

// mirrorExists reports whether the mirror directory is there. A mirror that
// cannot be checked counts as there, so a permission error never deletes a
// checkout.
func mirrorExists(dir string) bool {
	fi, err := os.Stat(dir)
	if err != nil {
		return !errors.Is(err, os.ErrNotExist)
	}
	return fi.IsDir()
}

// removeInactive stops and deletes every repository that is not active: the
// ones in memory, and the checkouts and instance directories left on disk by
// an earlier run.
func (s *Supervisor) removeInactive(active map[uuid.UUID]manifest.Repository) {
	known := map[uuid.UUID]bool{}
	s.mu.Lock()
	for id := range s.repos {
		known[id] = true
	}
	s.mu.Unlock()
	for _, sub := range []string{"checkouts", "instances"} {
		entries, _ := os.ReadDir(filepath.Join(s.cfg.DataDir, sub))
		for _, e := range entries {
			if id, err := uuid.Parse(e.Name()); err == nil && id.String() == e.Name() {
				known[id] = true
			}
		}
	}
	for id := range known {
		if _, ok := active[id]; !ok {
			s.remove(id)
		}
	}
}

// remove stops a repository's instance and deletes its checkout and instance
// directory.
func (s *Supervisor) remove(id uuid.UUID) {
	log := s.logger.With().Str("repository", id.String()).Logger()
	s.mu.Lock()
	st := s.repos[id]
	delete(s.repos, id)
	var inst *Instance
	if st != nil {
		inst, st.inst = st.inst, nil
	}
	s.mu.Unlock()
	if inst != nil {
		inst.Stop()
	}
	for _, dir := range []string{s.checkoutDir(id), s.instanceDir(id)} {
		if err := os.RemoveAll(dir); err != nil {
			log.Error().Err(err).Str("dir", dir).Msg("removing an unlisted repository's files")
		}
	}
	log.Info().Msg("repository removed")
}

// update changes a repository's record under the mutex.
func (s *Supervisor) update(st *repoState, f func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f()
}

// setState moves a repository to a new state, which starts its Since.
func (s *Supervisor) setState(st *repoState, state, reason string) {
	now := s.now().UTC()
	s.update(st, func() {
		st.state, st.reason, st.since = state, reason, now
	})
}

// stateFor returns the repository's record, creating it as preparing.
func (s *Supervisor) stateFor(r manifest.Repository) *repoState {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.repos[r.ID]
	if st == nil {
		st = &repoState{id: r.ID, state: statePreparing, since: s.now().UTC(), deps: DepResult{}}
		s.repos[r.ID] = st
	}
	st.name = r.Name
	return st
}

// backoff is the wait after the n-th consecutive failure.
func backoff(n int) time.Duration {
	d := backoffBase
	for i := 1; i < n && d < backoffMax; i++ {
		d *= 2
	}
	return min(d, backoffMax)
}

func (s *Supervisor) repoLogger(id uuid.UUID) zerolog.Logger {
	return s.logger.With().Str("repository", id.String()).Logger()
}

// reconcileRepo handles one transition of one repository.
func (s *Supervisor) reconcileRepo(ctx context.Context, r manifest.Repository) {
	log := s.repoLogger(r.ID)
	st := s.stateFor(r)

	// An instance that exited by itself is a failure of the commit it served.
	if st.inst != nil {
		select {
		case <-st.inst.Done():
			inst := st.inst
			now := s.now().UTC()
			s.update(st, func() {
				st.inst = nil
				st.state, st.reason, st.since = stateError, "serena exited unexpectedly", now
			})
			inst.Stop() // sweeps what it left behind
			s.fail(ctx, st, errors.New("serena exited unexpectedly"), "serena exited")
		default:
		}
	}

	head, ok, err := s.git.MirrorHead(ctx, s.mirrorDir(r.ID))
	if err != nil {
		if ctx.Err() == nil {
			log.Warn().Err(err).Msg("reading the mirror's head")
			if st.inst == nil {
				s.setState(st, stateError, reason(err))
			}
		}
		return
	}
	if !ok {
		return // nothing to check out yet
	}

	switch {
	case head.Commit != st.commit:
		s.update(st, func() { st.failures, st.retryAt = 0, time.Time{} })
		s.stopInstance(st)
	case st.state == stateReady:
		s.maybeLogRSS(st)
		return
	case st.state == stateUnsupported:
		return
	case st.state == stateError && s.now().Before(st.retryAt):
		return
	}
	s.prepare(ctx, st, head)
}

// stopInstance stops the repository's instance, if it has one. The state
// leaves ready in the same step that drops the instance: a repository is ready
// only while its instance is recorded, so nothing is told "ready" about a
// process that is being stopped.
func (s *Supervisor) stopInstance(st *repoState) {
	var inst *Instance
	now := s.now().UTC()
	s.update(st, func() {
		if inst, st.inst = st.inst, nil; inst != nil {
			st.state, st.reason, st.since = statePreparing, "", now
		}
	})
	if inst != nil {
		inst.Stop()
	}
}

// fail records a failed attempt on the commit: the state is error, and the
// next attempt waits for the backoff. A failure caused by ctx ending is not
// recorded.
func (s *Supervisor) fail(ctx context.Context, st *repoState, err error, what string) {
	if ctx.Err() != nil {
		return
	}
	log := s.repoLogger(st.id)
	log.Warn().Err(err).Str("commit", st.commit).Msgf("%s", what)
	now := s.now().UTC()
	s.update(st, func() {
		st.failures++
		st.retryAt = now.Add(backoff(st.failures))
		st.state, st.reason, st.since = stateError, reason(err), now
		st.inst = nil
	})
}

// reason is the short form of an error that /status carries: its first line.
func reason(err error) string {
	first, _, _ := strings.Cut(err.Error(), "\n")
	first = strings.TrimSpace(first)
	if len(first) > maxReason {
		first = strings.ToValidUTF8(first[:maxReason], "") + "..."
	}
	return first
}

// prepare takes a repository to a started instance at head: the checkout, its
// dependencies and the instance. A checkout that already holds head with its
// dependencies (state.json) needs only the start.
func (s *Supervisor) prepare(ctx context.Context, st *repoState, head Head) {
	id := st.id
	log := s.repoLogger(id).With().Str("commit", head.Commit).Logger()
	checkout := s.checkoutDir(id)
	instDir := s.instanceDir(id)
	now := s.now().UTC()
	s.update(st, func() {
		st.state, st.reason, st.since = statePreparing, "", now
		st.branch, st.commit = head.Branch, head.Commit
		st.languages, st.dropped, st.deps = []string{}, []string{}, DepResult{}
	})

	if err := os.MkdirAll(instDir, 0o700); err != nil {
		s.fail(ctx, st, fmt.Errorf("creating the instance directory: %w", err), "preparing")
		return
	}
	saved := readSavedState(instDir)
	have, err := s.git.CheckoutCommit(ctx, checkout)
	if err != nil {
		s.fail(ctx, st, err, "reading the checkout")
		return
	}
	reuse := have == head.Commit && saved.Commit == head.Commit && saved.Dependencies != nil

	fresh := false
	if !reuse {
		var err error
		if fresh, err = s.git.SyncFresh(ctx, s.mirrorDir(id), checkout, head.Commit); err != nil {
			s.fail(ctx, st, fmt.Errorf("syncing the checkout: %w", err), "syncing the checkout")
			return
		}
	}
	files, err := s.git.TrackedFiles(ctx, checkout)
	if err != nil {
		s.fail(ctx, st, err, "listing the checkout's files")
		return
	}
	langs := DetectLanguages(files)
	deps := saved.Dependencies
	if !reuse {
		if len(langs) == 0 {
			// Nothing would use what an installer fetches, and a repository
			// of no supported language is no reason to run its manifests.
			deps = DepResult{}
		} else {
			// The saved result describes the checkout of saved.Commit; only
			// that one can be carried forward, only when the diff is known,
			// and not when the checkout was made again (it holds no
			// node_modules or .venv).
			var last DepResult
			var changed []string
			if !fresh && have != "" && have == saved.Commit && saved.Dependencies != nil {
				last = saved.Dependencies
				if changed, err = s.git.ChangedFiles(ctx, checkout, have, head.Commit); err != nil {
					log.Warn().Err(err).Msg("listing the changed files; installing everything")
					last, changed = nil, nil
				}
			}
			deps = s.installer.Run(ctx, checkout, PlanSteps(files), changed, last)
			if ctx.Err() != nil {
				return
			}
		}
		if err := writeSavedState(instDir, savedState{Commit: head.Commit, Dependencies: deps}); err != nil {
			log.Warn().Err(err).Msg("recording the checkout's state")
		}
	}
	if deps == nil {
		deps = DepResult{}
	}

	if len(langs) == 0 {
		s.update(st, func() { st.deps = deps })
		s.setState(st, stateUnsupported, "")
		log.Info().Msg("no supported language")
		return
	}

	s.update(st, func() { st.deps, st.languages = deps, langs })
	// Tracked files that .gitignore matches are files Serena refuses.
	ignored, err := s.git.IgnoredTracked(ctx, checkout)
	if err != nil {
		log.Warn().Err(err).Msg("listing the ignored tracked files; probing without excluding them")
	}
	// Written on every preparation, a reused checkout's included: the file is
	// the supervisor's and is never taken from an earlier run.
	if err := WritePyrightConfig(checkout, files, slices.Contains(langs, "python")); err != nil {
		s.fail(ctx, st, err, "writing the pyright config")
		return
	}
	s.setState(st, stateStarting, "")
	spec := InstanceSpec{ID: id, Checkout: checkout, Home: instDir, Languages: langs, LanguageServersDir: s.cfg.LanguageServersDir, ProbeFiles: ProbeFiles(files, langs[0], ignored)}
	inst, err := StartInstance(ctx, s.cfg.SerenaBin, spec, childEnv(s.cfg.PathEnv, s.homeDir(), s.cacheDir()), s.logger)
	if err != nil {
		s.fail(ctx, st, err, "starting serena")
		return
	}
	now = s.now().UTC()
	s.update(st, func() {
		st.inst = inst
		st.languages, st.dropped = inst.Languages(), inst.Dropped()
		st.failures, st.retryAt = 0, time.Time{}
		st.state, st.reason, st.since = stateReady, "", now
	})
	log.Info().Strs("languages", inst.Languages()).Strs("dropped", inst.Dropped()).Msg("serena is ready")
	s.logRSS(st, inst)
}

func (s *Supervisor) maybeLogRSS(st *repoState) {
	if st.inst != nil && s.now().Sub(st.lastRSSLog) >= s.rssEvery {
		s.logRSS(st, st.inst)
	}
}

func (s *Supervisor) logRSS(st *repoState, inst *Instance) {
	s.update(st, func() { st.lastRSSLog = s.now() })
	log := s.repoLogger(st.id)
	log.Info().Str("name", st.name).Int64("rss_bytes", inst.RSS()).Msg("serena memory")
}

func readSavedState(instDir string) savedState {
	var saved savedState
	b, err := os.ReadFile(filepath.Join(instDir, stateFile))
	if err != nil || json.Unmarshal(b, &saved) != nil {
		return savedState{}
	}
	return saved
}

// writeSavedState writes state.json to a temporary file and renames it over.
func writeSavedState(instDir string, saved savedState) error {
	b, err := json.Marshal(saved)
	if err != nil {
		return err
	}
	tmp := filepath.Join(instDir, stateFile+".tmp")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(instDir, stateFile)); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// Status returns every listed repository's status, sorted by id.
func (s *Supervisor) Status() []RepoStatus {
	s.mu.Lock()
	type row struct {
		status RepoStatus
		inst   *Instance
	}
	rows := make([]row, 0, len(s.repos))
	for _, st := range s.repos {
		state, reason := st.state, st.reason
		if st.inst != nil {
			select {
			case <-st.inst.Done():
				// Exited, and the next pass has not noticed yet.
				state, reason = stateError, "serena exited unexpectedly"
			default:
			}
		}
		rows = append(rows, row{inst: st.inst, status: RepoStatus{
			ID: st.id, Name: st.name, State: state, Branch: st.branch, Commit: st.commit,
			Languages:        append([]string{}, st.languages...),
			LanguagesDropped: append([]string{}, st.dropped...),
			Dependencies:     cloneDeps(st.deps),
			Since:            st.since, Error: reason,
		}})
	}
	s.mu.Unlock()
	slices.SortFunc(rows, func(a, b row) int { return bytes.Compare(a.status.ID[:], b.status.ID[:]) })
	out := make([]RepoStatus, len(rows))
	for i, r := range rows {
		if r.inst != nil && r.status.State == stateReady {
			r.status.RSSBytes = r.inst.RSS()
		}
		out[i] = r.status
	}
	return out
}

func cloneDeps(d DepResult) DepResult {
	out := make(DepResult, len(d))
	for k, v := range d {
		out[k] = v
	}
	return out
}

// upstream is what the proxy needs of one repository: its state, and where
// and at which commit a ready instance serves.
type upstream struct {
	found  bool
	state  string
	port   int
	commit string
}

// lookup returns the repository's upstream. An instance that has exited
// counts as an error, whatever the loop has noticed yet: its port may by now
// be another instance's.
func (s *Supervisor) lookup(id uuid.UUID) upstream {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.repos[id]
	if st == nil {
		return upstream{}
	}
	u := upstream{found: true, state: st.state, commit: st.commit}
	if st.state == stateReady {
		u.state = stateError // unless a live instance is recorded
		if st.inst != nil {
			select {
			case <-st.inst.Done():
			default:
				u.state, u.port = stateReady, st.inst.Port()
			}
		}
	}
	return u
}
