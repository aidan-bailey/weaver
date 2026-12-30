package main

import (
	"context"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/nats-io/nats.go"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/assistant"
	"github.com/aidan-bailey/weaver/internal/codegraph/graphbuild"
	"github.com/aidan-bailey/weaver/internal/config"
	"github.com/aidan-bailey/weaver/internal/crypto"
	"github.com/aidan-bailey/weaver/internal/database"
	"github.com/aidan-bailey/weaver/internal/email"
	"github.com/aidan-bailey/weaver/internal/graphiti"
	applog "github.com/aidan-bailey/weaver/internal/log"
	"github.com/aidan-bailey/weaver/internal/loom"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/modelprovider"
	"github.com/aidan-bailey/weaver/internal/repository"
	"github.com/aidan-bailey/weaver/internal/serverlog"
	"github.com/aidan-bailey/weaver/internal/service"
	"github.com/aidan-bailey/weaver/internal/storage"
	"github.com/aidan-bailey/weaver/internal/vcs"
	vcsgithub "github.com/aidan-bailey/weaver/internal/vcs/github"
	ghapp "github.com/aidan-bailey/weaver/internal/vcs/github/app"
	"github.com/aidan-bailey/weaver/internal/vcs/gitmirror"
	"github.com/aidan-bailey/weaver/internal/webpush"
	"github.com/aidan-bailey/weaver/internal/workers"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatal().Err(err).Msg("failed to load configuration")
	}

	if cfg.NatsURL == "" {
		log.Fatal().Msg("NATS_URL environment variable is required")
	}

	applog.Setup(cfg.LogLevel, cfg.LogFormat, "worker")
	baseCtx := log.Logger.WithContext(context.Background())
	// Cancel ctx on SIGINT (Ctrl+C) / SIGTERM; baseCtx stays live for the
	// graceful-shutdown drain below.
	ctx, stop := signal.NotifyContext(baseCtx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	log.Info().Msg("starting weaver worker")

	// Connect to database with worker-specific pool size
	db, err := database.ConnectWithPool(ctx, cfg.DatabaseURL, cfg.WorkerDBPool, cfg.WorkerDBPool/2+1)
	if err != nil {
		log.Fatal().Err(err).Msg("failed to connect to database")
	}
	defer db.Close()
	log.Info().Int("max_open", cfg.WorkerDBPool).Msg("connected to database")

	// Run migrations (idempotent)
	if err := database.Migrate(ctx, db); err != nil {
		log.Fatal().Err(err).Msg("failed to run migrations")
	}

	// Initialize repositories
	statsRepo := repository.NewStatsRepository(db)
	userRepo := repository.NewUserRepository(db)
	projectRepo := repository.NewProjectRepository(db)
	userSettingRepo := repository.NewUserSettingRepository(db)
	systemSettingRepo := repository.NewSystemSettingRepository(db)

	workItemRepo := repository.NewWorkItemRepository(db)
	commentRepo := repository.NewCommentRepository(db)
	milestoneRepo := repository.NewMilestoneRepository(db)
	queueRepo := repository.NewQueueRepository(db)
	attachmentRepo := repository.NewAttachmentRepository(db)
	teamRepo := repository.NewTeamRepository(db)
	embeddingRepo := repository.NewEmbeddingRepository(db)
	escalationRepo := repository.NewEscalationRepository(db)
	slaNotificationRepo := repository.NewSLANotificationRepository(db)
	slaRepo := repository.NewSLARepository(db)
	workflowRepo := repository.NewWorkflowRepository(db)
	memberRepo := repository.NewProjectMemberRepository(db)
	sourceRepoRepo := repository.NewSourceRepoRepository(db)

	// Initialize embedding and indexer services
	embeddingService := service.NewEmbeddingService(cfg.OllamaURL, cfg.OllamaModel)
	indexerService := service.NewIndexerService(
		embeddingService, embeddingRepo,
		workItemRepo, commentRepo, projectRepo, milestoneRepo, queueRepo, attachmentRepo, teamRepo,
	)

	// Initialize encryption (same derivation as API server)
	var encKey []byte
	if v := os.Getenv("ENCRYPTION_KEY"); v != "" {
		encKey = []byte(v)
	} else {
		var err error
		encKey, err = crypto.DeriveKey(cfg.JWTSecret)
		if err != nil {
			log.Fatal().Err(err).Msg("failed to derive encryption key")
		}
	}
	encryptor, err := crypto.NewEncryptor(encKey)
	if err != nil {
		log.Fatal().Err(err).Msg("failed to create encryptor")
	}

	// Initialize email sender
	emailSender := email.NewSender(encryptor, systemSettingRepo)

	// Connect to NATS
	nc, err := nats.Connect(cfg.NatsURL,
		nats.RetryOnFailedConnect(true),
		nats.MaxReconnects(-1),
		nats.ReconnectWait(2*time.Second),
		nats.DisconnectErrHandler(func(_ *nats.Conn, err error) {
			if err != nil {
				log.Error().Err(err).Msg("nats disconnected")
			}
		}),
		nats.ReconnectHandler(func(_ *nats.Conn) {
			log.Info().Msg("nats reconnected")
		}),
	)
	if err != nil {
		log.Fatal().Err(err).Msg("failed to connect to NATS")
	}
	defer nc.Close()
	log.Info().Str("url", cfg.NatsURL).Msg("connected to NATS")

	// The activity log. The worker publishes its entries to the log stream like
	// the API server does, and also runs the consumer that writes the stream to
	// Postgres. The pipeline stops only through Shutdown, so Run gets baseCtx,
	// which a signal does not cancel.
	js, err := nc.JetStream(nats.PublishAsyncTimeout(10 * time.Second))
	if err != nil {
		log.Fatal().Err(err).Msg("failed to open JetStream")
	}
	serverLogCfg := config.LoadServerLog(os.Getenv)
	serverLogRepo := repository.NewServerLogRepository(db)
	serverLogResolver := serverlog.NewResolver(repository.NewServerLogLookupRepository(db), time.Now, log.Logger)
	logLimits := serverlog.StreamLimits{MaxBytes: serverLogCfg.QueueMaxBytes(), MaxAge: 24 * time.Hour}

	// The worker has no /metrics: drops are logged and reported as an entry.
	// The reporter records through activityLog, assigned just below and before
	// anything runs.
	var activityLog *serverlog.Pipeline
	drops := serverlog.NewDropReporter(func(ctx context.Context, e model.ServerLogEntry) {
		activityLog.Record(ctx, e)
	}, log.Logger)
	activityLog = serverlog.NewPipeline(serverlog.Options{
		Source:         model.ServerLogSourceWorker,
		Sink:           serverlog.NewNATSSink(js, logLimits, log.Logger).WithConnection(nc).WithOnDrop(drops.OnDrop),
		SinkDropReason: serverlog.DropPublishFailed,
		Resolver:       serverLogResolver,
		OnDrop:         drops.OnDrop,
		Logger:         log.Logger,
	})
	go activityLog.Run(baseCtx)
	go drops.Run(ctx, time.Minute)

	// The consumer is not a dispatcher task: it needs its own durable
	// consumer and a lifetime that outlasts the dispatcher's.
	logConsumer := serverlog.NewConsumer(js, serverLogRepo, logLimits, serverlog.ConsumerOptions{
		OnDrop: drops.OnDrop,
		Logger: log.Logger,
	})
	consumerCtx, stopConsumer := context.WithCancel(baseCtx)
	consumerDone := make(chan struct{})
	go func() {
		defer close(consumerDone)
		logConsumer.Run(consumerCtx)
	}()

	// Create worker pool
	pool := workers.NewPool(cfg.WorkerPoolSize)

	// Create dispatcher (NATS JetStream consumer)
	dispatcher, err := workers.NewDispatcher(nc, pool, log.Logger)
	if err != nil {
		log.Fatal().Err(err).Msg("failed to create dispatcher")
	}
	dispatcher.SetRecorder(activityLog)

	// Initialize watcher repository
	watcherRepo := repository.NewWatcherRepository(db)

	// URL builder: single source of truth for notification/email URLs.
	// Resolves the correct namespace segment per project so links point at the
	// right tenant (e.g. /mhack/projects/... rather than /d/projects/...).
	urlBuilder := workers.NewURLBuilder(cfg.BaseURL, projectRepo)

	// Register event-driven tasks
	notifyAssignment := workers.NewNotificationAssignmentTask(
		userRepo, projectRepo, userSettingRepo, emailSender, urlBuilder, log.Logger,
	)
	dispatcher.Register(notifyAssignment)

	notifyWatcher := workers.NewNotificationWatcherTask(
		watcherRepo, userRepo, userSettingRepo, emailSender, urlBuilder, log.Logger,
	)
	dispatcher.Register(notifyWatcher)

	notifyNewItem := workers.NewNotificationNewItemTask(
		memberRepo, userSettingRepo, emailSender, urlBuilder, log.Logger,
	)
	dispatcher.Register(notifyNewItem)

	notifyCommentAssigned := workers.NewNotificationCommentOnAssignedTask(
		userRepo, userSettingRepo, emailSender, urlBuilder, log.Logger,
	)
	dispatcher.Register(notifyCommentAssigned)

	notifyStatusChange := workers.NewNotificationStatusChangeTask(
		userRepo, userSettingRepo, emailSender, urlBuilder, log.Logger,
	)
	dispatcher.Register(notifyStatusChange)

	notifyBlockersResolved := workers.NewNotificationBlockersResolvedTask(
		userRepo, userSettingRepo, emailSender, urlBuilder, log.Logger,
	)
	dispatcher.Register(notifyBlockersResolved)

	notifyMemberAdded := workers.NewNotificationMemberAddedTask(
		userRepo, userSettingRepo, emailSender, urlBuilder, log.Logger,
	)
	dispatcher.Register(notifyMemberAdded)

	notifyInviteEmail := workers.NewNotificationInviteEmailTask(
		emailSender, urlBuilder, log.Logger,
	)
	dispatcher.Register(notifyInviteEmail)

	notifyNamespaceInviteEmail := workers.NewNotificationNamespaceInviteEmailTask(
		emailSender, urlBuilder, log.Logger,
	)
	dispatcher.Register(notifyNamespaceInviteEmail)

	// Register SLA breach notification task
	notifySLABreach := workers.NewNotificationSLABreachTask(
		escalationRepo, slaNotificationRepo, teamRepo, userSettingRepo, emailSender, urlBuilder, log.Logger,
	)
	dispatcher.Register(notifySLABreach)

	// Register on-call rotation notification task
	notifyOncallRotation := workers.NewNotificationOncallRotationTask(
		userRepo, emailSender, urlBuilder, log.Logger,
	)
	dispatcher.Register(notifyOncallRotation)

	// Register on-call override notification tasks
	notifyOncallOverrideCreated := workers.NewNotificationOncallOverrideCreatedTask(
		userRepo, emailSender, urlBuilder, log.Logger,
	)
	dispatcher.Register(notifyOncallOverrideCreated)

	notifyOncallOverrideCancelled := workers.NewNotificationOncallOverrideCancelledTask(
		userRepo, emailSender, urlBuilder, log.Logger,
	)
	dispatcher.Register(notifyOncallOverrideCancelled)

	// Register embedding tasks
	embedIndex := workers.NewEmbedIndexTask(indexerService, systemSettingRepo, log.Logger)
	dispatcher.Register(embedIndex)

	embedDelete := workers.NewEmbedDeleteTask(indexerService, systemSettingRepo, log.Logger)
	dispatcher.Register(embedDelete)

	// Item checks: relation and parent changes arrive as item_check.mark, and a
	// work item or comment that was just indexed or deleted is marked from the
	// embedding tasks, once its embedding is current. item_check.run (below)
	// runs the due checks.
	itemCheckRepo := repository.NewItemCheckRepository(db)
	itemChecks := service.NewItemCheckService(service.ItemCheckDeps{
		Store:    itemCheckRepo,
		Settings: systemSettingRepo,
		Model: func(ctx context.Context) (service.ItemCheckModel, string, error) {
			mpCfg, err := modelprovider.LoadConfig(ctx, systemSettingRepo, encryptor)
			if err != nil {
				return nil, "", err
			}
			return modelprovider.New(mpCfg, option.WithMaxRetries(1), option.WithHTTPClient(modelprovider.NoRedirectHTTPClient())), mpCfg.Model, nil
		},
		Delay: cfg.ItemCheckDelay,
	})
	embedIndex.SetItemChecks(itemChecks)
	embedDelete.SetItemChecks(itemChecks)
	dispatcher.Register(workers.NewItemCheckMarkTask(itemChecks, log.Logger))

	embedBackfill := workers.NewEmbedBackfillTask(indexerService, systemSettingRepo, log.Logger)
	embedBackfill.SetItemChecks(itemChecks)
	dispatcher.Register(embedBackfill)

	// Source repository metadata sync
	repoSyncer := workers.NewRepoSyncer(sourceRepoRepo, encryptor, map[string]vcs.Provider{
		model.SourceRepoProviderGitHub: vcsgithub.New(cfg.GitHubAPIURL, &http.Client{Timeout: 15 * time.Second}),
	}, log.Logger)

	// GitHub App (optional): installation tokens for repositories without
	// their own token, and installation reconciling on each refresh run.
	ghAppCfg, err := config.LoadGitHubApp(os.Getenv, os.ReadFile)
	if err != nil {
		log.Fatal().Err(err).Msg("invalid GitHub App configuration")
	}
	var ghAppService *service.GitHubAppService
	// The pull sync's sends read a repository's installation as the API's
	// Send to GitHub does: a nil interface, never a typed nil, without the App.
	var sendInstallations service.RepoSendInstallations
	if ghAppCfg != nil {
		installationRepo := repository.NewGitHubInstallationRepository(db)
		sendInstallations = installationRepo
		appClient := ghapp.New(cfg.GitHubAPIURL, ghAppCfg.ClientID, ghAppCfg.Key, &http.Client{Timeout: 15 * time.Second})
		repoSyncer.SetGitHubApp(installationRepo, appClient)
		ghAppService = service.NewGitHubAppService(service.GitHubAppDeps{
			Installations: installationRepo,
			Repos:         sourceRepoRepo,
			Namespaces:    repository.NewNamespaceRepository(db),
			NSMembers:     repository.NewNamespaceMemberRepository(db),
			Client:        appClient,
			Slug:          ghAppCfg.Slug,
		})
		log.Info().Str("slug", ghAppCfg.Slug).Msg("GitHub App configured")
	}
	dispatcher.Register(workers.NewRepoSyncTask(repoSyncer, log.Logger))

	// Start dispatcher. Task execution uses baseCtx, not the signal-cancellable
	// ctx, so in-flight work runs to completion during the Shutdown drain below
	// rather than being aborted the instant a signal arrives.
	if err := dispatcher.Start(baseCtx); err != nil {
		log.Fatal().Err(err).Msg("failed to start dispatcher")
	}

	// Create event publisher for SLA monitor (publishes back to NATS for the consumer)
	eventPublisher, err := workers.NewEventPublisher(nc, log.Logger)
	if err != nil {
		log.Fatal().Err(err).Msg("failed to create event publisher")
	}

	// Initialize SLA service for the monitor
	slaService := service.NewSLAService(slaRepo, projectRepo, memberRepo, workflowRepo)

	// Initialize token repos for cleanup. Both tables hold email addresses —
	// including of people who never completed signup — so expired rows are purged.
	emailVerifRepo := repository.NewEmailVerificationRepository(db)
	passwordResetRepo := repository.NewPasswordResetRepository(db)

	// Set up periodic scheduler
	scheduler := workers.NewScheduler(log.Logger)
	scheduler.SetRecorder(activityLog)

	statsSummarize := workers.NewStatsSummarizeTask(statsRepo, log.Logger)

	scheduler.Add(workers.PeriodicTask{
		Name:     "stats.summarize",
		Interval: 5 * time.Minute,
		Fn:       statsSummarize.Run,
	})

	// SLA monitor: periodic scan for SLA threshold crossings
	typeWorkflowRepo := repository.NewProjectTypeWorkflowRepository(db)
	slaMonitor := workers.NewSLAMonitorTask(
		projectRepo, slaService, escalationRepo, slaNotificationRepo,
		workItemRepo, workflowRepo, typeWorkflowRepo, eventPublisher, log.Logger,
	)
	scheduler.Add(workers.PeriodicTask{
		Name:     "sla.monitor",
		Interval: cfg.SLAMonitorInterval,
		Fn:       slaMonitor.Run,
	})

	// Item checks: run the due checks. Its own task, never folded into another's
	// Fn: a tick is time-budgeted and must not overlap itself. Advance returns at
	// once while the feature switch is off.
	scheduler.Add(workers.PeriodicTask{
		Name:     "item_check.run",
		Interval: cfg.ItemCheckInterval,
		Fn:       itemChecks.Advance,
	})

	// On-call rotation: periodic scan for due rotations
	oncallRepo := repository.NewOncallRotationRepository(db)
	oncallService := service.NewOncallService(oncallRepo, teamRepo, projectRepo, memberRepo, userRepo)
	oncallTask := workers.NewOncallRotationTask(
		oncallRepo, oncallService, teamRepo, projectRepo, eventPublisher, log.Logger,
	)
	scheduler.Add(workers.PeriodicTask{
		Name:     "oncall.rotation",
		Interval: 60 * time.Second,
		Fn:       oncallTask.Run,
	})

	// Token cleanup: purge expired email verification and password reset tokens
	tokenCleanup := workers.NewTokenCleanupTask(log.Logger,
		workers.TokenStore{Name: "email_verification", Repo: emailVerifRepo},
		workers.TokenStore{Name: "password_reset", Repo: passwordResetRepo},
	)
	scheduler.Add(workers.PeriodicTask{
		Name:     "token.cleanup",
		Interval: cfg.TokenCleanupInterval,
		Fn:       tokenCleanup.Run,
	})

	repoRefresh := workers.NewRepoRefreshTask(repoSyncer, log.Logger)
	if ghAppService != nil {
		repoRefresh.SetReconciler(ghAppService)
	}
	scheduler.Add(workers.PeriodicTask{
		Name:     "repository.refresh",
		Interval: cfg.RepoSyncInterval,
		Fn:       repoRefresh.Run,
	})

	// One WorkItemService for the worker, as the API's: it posts an agent's
	// reply to a transition action's prompt as a comment, and moves the items
	// of a pull request the pull sync records merged. Neither path runs a
	// transition's actions.
	embedCache := service.NewFeatureFlagCache(model.SettingFeatureSemanticSearch, 60*time.Second, systemSettingRepo)
	itemCheckCache := service.NewFeatureFlagCache(model.SettingFeatureItemChecks, 60*time.Second, systemSettingRepo)
	// A status move needs the SLA tracking (WithSLA, whose repository the move
	// writes unguarded) and the SLA notification clearing, as the API's does.
	workItemService := service.NewWorkItemService(
		service.WithWorkItemRepos(workItemRepo, repository.NewWorkItemEventRepository(db), commentRepo,
			repository.NewWorkItemRelationRepository(db), attachmentRepo, repository.NewTimeEntryRepository(db), watcherRepo),
		service.WithProjectContext(projectRepo, memberRepo, workflowRepo, typeWorkflowRepo, queueRepo, milestoneRepo, userRepo),
		service.WithSLA(slaRepo, slaService),
	)
	workItemService.SetPublisher(eventPublisher)
	workItemService.SetEmbedCache(embedCache)
	workItemService.SetItemCheckCache(itemCheckCache)
	workItemService.SetSLANotifications(slaNotificationRepo)
	// One resolver answers which workflow an item runs on, for the agent
	// sessions and for the pull request sync's merges.
	itemWorkflows := service.NewItemWorkflowResolver(typeWorkflowRepo, workflowRepo)

	// Weaver's copies of repositories (optional): keep a bare git repository of
	// every repository linked to a project, in MIRROR_DIR.
	var mirrorTask *workers.MirrorTask
	var codeGraphTask *workers.CodeGraphTask
	var sendTask *workers.SendTask
	var pullTask *workers.PullSyncTask
	mirrorCfg := config.LoadMirror(os.Getenv)
	if mirrorCfg.Enabled() {
		if err := os.MkdirAll(mirrorCfg.Dir, 0o750); err != nil {
			log.Fatal().Err(err).Str("dir", mirrorCfg.Dir).Msg("failed to create MIRROR_DIR")
		}
		mirrorTask = workers.NewMirrorTask(
			repository.NewRepoMirrorRepository(db), gitmirror.New(gitmirror.Options{}), repoSyncer.Credentials(),
			workers.MirrorConfig{
				Dir: mirrorCfg.Dir, SyncInterval: mirrorCfg.SyncInterval,
				FetchTimeout: mirrorCfg.FetchTimeout, Concurrency: mirrorCfg.Concurrency,
			}, log.Logger)
		scheduler.Add(workers.PeriodicTask{
			Name:     "repository.mirror",
			Interval: mirrorCfg.PollInterval,
			Fn:       mirrorTask.Run,
		})
		// Build the code graph of each switched-on repository from its copy, one at a time.
		// One builder for the process: with a root of its own it empties the root's work
		// directory, another builder's build with it.
		codeGraphCfg := config.LoadCodeGraph(os.Getenv)
		codeGraphTask = workers.NewCodeGraphTask(
			repository.NewCodeGraphRepository(db),
			// A reader of its own: listing a very large repository from a cold disk can take
			// longer than the default, which is made for the API.
			graphbuild.New(gitmirror.NewReader(gitmirror.ReaderOptions{Root: mirrorCfg.Dir, Timeout: time.Minute}),
				graphbuild.Options{Bin: codeGraphCfg.Bin, Root: codeGraphCfg.Root}),
			workers.CodeGraphConfig{Timeout: codeGraphCfg.Timeout}, log.Logger)
		scheduler.Add(workers.PeriodicTask{
			Name:     "repository.code_graph",
			Interval: codeGraphCfg.PollInterval,
			Fn:       codeGraphTask.Run,
		})
		// Push the sends that owners and admins requested (Send to GitHub), in a
		// pool apart from the sync's.
		sendTask = workers.NewSendTask(
			repository.NewRepoSendRepository(db), sourceRepoRepo, gitmirror.New(gitmirror.Options{}), repoSyncer.Credentials(),
			repository.NewRepoMirrorRepository(db),
			workers.SendConfig{Dir: mirrorCfg.Dir, Timeout: mirrorCfg.FetchTimeout, Concurrency: 2}, log.Logger)
		scheduler.Add(workers.PeriodicTask{
			Name:     "repository.sends",
			Interval: 15 * time.Second,
			Fn:       sendTask.Run,
		})
		// Follow each open pull request's branch in the mirrors.
		prHeads := service.NewPullRequestHeadsService(
			repository.NewPullRequestRepository(db), gitmirror.NewReader(gitmirror.ReaderOptions{Root: mirrorCfg.Dir}))
		scheduler.Add(workers.PeriodicTask{
			Name:     "pull_requests.heads",
			Interval: mirrorCfg.PollInterval,
			Fn:       prHeads.Advance,
		})
		// Get each open pull request of a GitHub repository onto GitHub, and
		// read GitHub's state back. PULL_SYNC_INTERVAL=0 turns it off: the task
		// is not scheduled at all, since a ticker of interval 0 panics.
		pullCfg := config.LoadPullSync(os.Getenv)
		if pullCfg.Interval > 0 {
			pullSyncRepo := repository.NewGitHubPullSyncRepository(db)
			mirrorReader := gitmirror.NewReader(gitmirror.ReaderOptions{Root: mirrorCfg.Dir})
			// The sync's sends are requested here, with the same dependencies as
			// the API's Send to GitHub; the repository.sends task above pushes them.
			pullSends := service.NewRepoSendService(service.RepoSendDeps{
				Repos:            sourceRepoRepo,
				NamespaceMembers: repository.NewNamespaceMemberRepository(db),
				ProjectAccess:    repository.NewProjectSourceRepoRepository(db),
				Mirrors:          repository.NewRepoMirrorRepository(db),
				Reader:           mirrorReader,
				Sends:            repository.NewRepoSendRepository(db),
				Installations:    sendInstallations,
			})
			pullSyncer := service.NewPullRequestGitHubService(service.PullRequestGitHubDeps{
				PullRequests:  repository.NewPullRequestRepository(db),
				Sends:         pullSends,
				Mirror:        mirrorReader,
				MirrorSync:    repository.NewRepoMirrorRepository(db),
				Items:         workItemRepo,
				Projects:      projectRepo,
				ItemMover:     workItemService,
				ItemWorkflows: itemWorkflows,
				Log:           activityLog,
			})
			pullTask = workers.NewPullSyncTask(
				pullSyncRepo,
				vcsgithub.NewPullsClient(cfg.GitHubAPIURL, &http.Client{Timeout: 35 * time.Second}),
				repoSyncer.Credentials(),
				pullSyncer,
				workers.PullSyncConfig{Interval: pullCfg.Interval, Timeout: pullCfg.Timeout, Concurrency: pullCfg.Concurrency},
				log.Logger)
			scheduler.Add(workers.PeriodicTask{
				Name:     "repository.pulls",
				Interval: pullCfg.PollInterval,
				Fn:       pullTask.Run,
			})
			// A finished send for a pull request and a new head ask for a sync at once.
			sendTask.SetPullSync(pullSyncRepo)
			prHeads.SetPullSync(pullSyncRepo)
			log.Info().Dur("interval", pullCfg.Interval).Msg("GitHub pull request sync enabled")
		} else {
			log.Info().Msg("GitHub pull request sync disabled: PULL_SYNC_INTERVAL is 0")
		}
		log.Info().Str("dir", mirrorCfg.Dir).Msg("repository mirroring enabled")
	} else {
		log.Info().Msg("repository mirroring disabled: MIRROR_DIR is unset")
	}

	// Read-only copy of GitHub issues: poll every wanted GitHub repository's
	// issues and comments into the database. The task is always scheduled; it
	// asks the settings before every claim, so an administrator switches sync on
	// or off, and changes its intervals, under Admin > Integrations without a
	// restart. The ISSUE_SYNC_* variables are the defaults until a setting is saved.
	issueCfg := config.LoadIssueSync(os.Getenv)
	issueEnabled, issueInterval, issueAnonInterval := issueCfg.Defaults()
	issueSettings := service.NewIssueSyncSettingsReader(systemSettingRepo, model.IssueSyncSettings{
		Enabled: issueEnabled, Interval: issueInterval, AnonInterval: issueAnonInterval,
	}, log.Logger)
	// Requests without a credential share GitHub's per-IP quota, so the tasks
	// that send them (issue sync and CI sync) share one gate that holds them back.
	anonGate := workers.NewAnonGate()
	issueTask := workers.NewIssueSyncTask(
		repository.NewGitHubIssueSyncRepository(db),
		vcsgithub.NewIssueClient(cfg.GitHubAPIURL, &http.Client{Timeout: 15 * time.Second}),
		repoSyncer.Credentials(),
		issueSettings,
		workers.IssueSyncConfig{Timeout: issueCfg.Timeout, Concurrency: issueCfg.Concurrency},
		anonGate,
		log.Logger)
	scheduler.Add(workers.PeriodicTask{
		Name:     "repository.issues",
		Interval: issueCfg.PollInterval,
		Fn:       issueTask.Run,
	})
	// Read-only copy of GitHub Actions: every wanted GitHub repository's runs,
	// their jobs and the excerpts of failed jobs' logs. Like issue sync it is
	// always scheduled and asks the settings (Admin > Integrations) before every
	// claim; the CI_SYNC_* variables are the defaults until a setting is saved.
	ciCfg := config.LoadCISync(os.Getenv)
	ciSettings := service.NewCISyncSettingsReader(systemSettingRepo, ciCfg.Defaults(), log.Logger)
	ciTask := workers.NewCISyncTask(
		repository.NewGitHubCISyncRepository(db),
		vcsgithub.NewActionsClient(cfg.GitHubAPIURL, &http.Client{Timeout: 15 * time.Second}, nil),
		repoSyncer.Credentials(),
		ciSettings,
		workers.CISyncConfig{Timeout: ciCfg.Timeout, Concurrency: ciCfg.Concurrency},
		anonGate,
		log.Logger)
	scheduler.Add(workers.PeriodicTask{
		Name:     "repository.ci",
		Interval: ciCfg.PollInterval,
		Fn:       ciTask.Run,
	})
	// Trim the server log to its retention (the saved setting, else the
	// SERVER_LOG_* variables), reading it on every run. It is its own task with
	// its own budget: a log far over a lowered limit takes several runs to
	// work off and never holds another task back. The scheduler records each run.
	logTrimmer := service.NewServerLogTrimmer(serverLogRepo,
		service.NewServerLogRetentionReader(systemSettingRepo, serverLogCfg.Retention(), log.Logger),
		time.Now, service.ServerLogTrimBudget)
	scheduler.Add(workers.PeriodicTask{
		Name:     "serverlog.retention",
		Interval: service.ServerLogTrimInterval,
		Fn:       logTrimmer.Trim,
	})

	// Buzz a user's devices for an entry that has waited on their Feed for a
	// minute. Its own task with a time budget (service.PushCheckBudget), outside
	// the loom block: it only reads the database. The scheduler records each run.
	pushService := service.NewPushService(service.PushDeps{
		Repo: repository.NewPushRepository(db), Cipher: encryptor, UserSettings: userSettingRepo, SystemSettings: systemSettingRepo,
		Sender: webpush.NewSender(webpush.Config{Subject: webpush.Subject(cfg.BaseURL)}), BaseURL: cfg.BaseURL,
	})
	feedPush := service.NewFeedPushService(service.FeedPushDeps{
		Sessions: repository.NewLoomSessionRepository(db), Chats: repository.NewAssistantRepository(db), Push: pushService,
		UserSettings: userSettingRepo, SystemSettings: systemSettingRepo, BaseURL: cfg.BaseURL,
	})
	scheduler.Add(workers.PeriodicTask{
		Name:     "push.feed",
		Interval: service.PushCheckInterval,
		Fn:       feedPush.Check,
	})
	if now, err := issueSettings.Effective(ctx); err != nil {
		log.Warn().Err(err).Msg("GitHub issue sync scheduled; could not read whether it is on")
	} else {
		log.Info().Bool("enabled", now.Enabled).Dur("interval", now.Interval).Dur("anon_interval", now.AnonInterval).
			Msg("GitHub issue sync scheduled; an administrator can change these under Admin > Integrations")
	}
	if now, err := ciSettings.Effective(ctx); err != nil {
		log.Warn().Err(err).Msg("GitHub CI sync scheduled; could not read whether it is on")
	} else {
		log.Info().Bool("enabled", now.Enabled).Dur("interval", now.Interval).Dur("active_interval", now.ActiveInterval).
			Dur("anon_interval", now.AnonInterval).
			Msg("GitHub CI sync scheduled; an administrator can change these under Admin > Integrations")
	}

	// Loom agent sessions (optional): refresh their state, end gone ones, revoke
	// their keys, and advance the closes.
	loomCfg, err := config.LoadLoom(os.Getenv, os.ReadFile)
	if err != nil {
		log.Fatal().Err(err).Msg("invalid loom configuration")
	}
	if loomCfg != nil {
		// Closing a session copies its chats into object storage.
		archiveStore, err := storage.NewMinIOStorage(
			cfg.StorageEndpoint, cfg.StorageAccessKey, cfg.StorageSecretKey,
			cfg.StorageBucket, cfg.StorageRegion, cfg.StorageUseSSL,
		)
		if err != nil {
			log.Fatal().Err(err).Msg("failed to initialize storage")
		}
		// The wrap-up files the Minors milestone as the system, and indexes
		// it for semantic search as the API does.
		milestoneService := service.NewMilestoneService(milestoneRepo, projectRepo, memberRepo)
		milestoneService.SetPublisher(eventPublisher)
		milestoneService.SetEmbedCache(embedCache)
		loomClient := loom.New(loomCfg.URL, loomCfg.Token)
		loomSessions := repository.NewLoomSessionRepository(db)
		namespaceRepo := repository.NewNamespaceRepository(db)
		namespaceMemberRepo := repository.NewNamespaceMemberRepository(db)
		apiKeyRepo := repository.NewAPIKeyRepository(db)
		// A queued start starts its session here, as the API's Start does: the
		// session gets the same repository pick, environment and agent key.
		// The key minter is the AuthService for its CreateAPIKey alone.
		agentEnv := service.NewAgentEnvService(service.AgentEnvDeps{
			Store:            repository.NewAgentEnvRepository(db),
			Cipher:           encryptor,
			Namespaces:       namespaceRepo,
			NamespaceMembers: namespaceMemberRepo,
			Projects:         projectRepo,
			ProjectMembers:   memberRepo,
			Repos:            sourceRepoRepo,
			AgentUserEmail:   loomCfg.AgentUser,
		})
		// An interface var, so the mirror off leaves it an untyped nil; loom.sync then requests no mirror syncs.
		var agentMirrors service.AgentMirrorSyncs
		// The same for the branch check of a queued start that continues the item's branch.
		var agentBranchMirror service.AgentBranchMirror
		if mirrorCfg.Enabled() {
			agentMirrors = repository.NewRepoMirrorRepository(db)
			agentBranchMirror = gitmirror.NewReader(gitmirror.ReaderOptions{Root: mirrorCfg.Dir})
		}
		// A queued start that names a session agent resolves it when it starts: the
		// service only resolves here, so it needs no action counter or chats.
		sessionAgents := service.NewAssistantAgentService(service.AssistantAgentDeps{
			Repo: repository.NewAssistantAgentRepository(db),
		}).In(assistant.PlaceSession)
		agentSessions := service.NewAgentSessionService(service.AgentSessionDeps{
			TrackMerges:       mirrorCfg.Enabled(),
			Mirrors:           agentMirrors,
			BranchMirror:      agentBranchMirror,
			PullRequests:      repository.NewPullRequestRepository(db),
			Sessions:          loomSessions,
			Chats:             repository.NewLoomSessionChatRepository(db),
			Documents:         repository.NewLoomSessionDocumentRepository(db),
			Findings:          service.NewItemFindingsReader(itemCheckRepo, itemCheckCache),
			Workflows:         itemWorkflows,
			Storage:           archiveStore,
			Loom:              loomClient,
			Projects:          projectRepo,
			Members:           memberRepo,
			Items:             workItemRepo,
			RepoLinks:         repository.NewWorkItemSourceRepoRepository(db),
			HomeRepos:         repository.NewProjectSourceRepoRepository(db),
			ProjectNamespaces: projectRepo,
			Namespaces:        namespaceRepo,
			NSMembers:         namespaceMemberRepo,
			Users:             userRepo,
			KeyMinter: service.NewAuthService(userRepo, apiKeyRepo, repository.NewOAuthAccountRepository(db),
				cfg.JWTSecret, cfg.JWTExpiry, nil),
			KeyRevoker:      apiKeyRepo,
			AgentUserEmail:  loomCfg.AgentUser,
			AgentWeaverURL:  loomCfg.AgentWeaverURL,
			AgentMCPCommand: loomCfg.AgentMCPCommand,
			Env:             agentEnv,
			Agents:          sessionAgents,
			Milestones:      milestoneService,
			WrapUpItems:     workItemRepo,
			WrapUpProjects:  projectRepo,
			Log:             activityLog,
			BaseURL:         cfg.BaseURL,
		})
		scheduler.Add(workers.PeriodicTask{
			Name:     "loom.sync",
			Interval: 30 * time.Second,
			Fn:       agentSessions.Sync,
		})
		// Closes run as their own task: one can spend minutes copying chats,
		// and must not hold up the refresh above.
		scheduler.Add(workers.PeriodicTask{
			Name:     "loom.close",
			Interval: 30 * time.Second,
			Fn:       agentSessions.AdvanceCloses,
		})
		// Its own task, so a slow document read never delays loom.sync or loom.close.
		scheduler.Add(workers.PeriodicTask{
			Name:     "loom.documents",
			Interval: 30 * time.Second,
			Fn:       agentSessions.SyncDocuments,
		})
		// Its own task, so a slow clone request never delays loom.sync or loom.close.
		// Only with the mirror on: loom clones from Weaver's copy, and with
		// hosting off none exists, so a set-up would wait forever.
		if mirrorCfg.Enabled() {
			loomWorkspaces := service.NewLoomWorkspaceService(service.LoomWorkspaceDeps{
				Loom:           loomClient,
				Repos:          sourceRepoRepo,
				NSMembers:      namespaceMemberRepo,
				Access:         repository.NewProjectSourceRepoRepository(db),
				Setups:         repository.NewLoomSetupRepository(db),
				Users:          userRepo,
				AgentUserEmail: loomCfg.AgentUser,
			})
			scheduler.Add(workers.PeriodicTask{
				Name:     "loom.workspaces",
				Interval: 30 * time.Second,
				Fn:       loomWorkspaces.Advance,
			})
		}
		// Its own task, so a slow history read never delays loom.sync; only with the mirror on, which it reads.
		if mirrorCfg.Enabled() {
			merges := service.NewAgentMergeService(loomSessions, gitmirror.NewReader(gitmirror.ReaderOptions{Root: mirrorCfg.Dir}))
			scheduler.Add(workers.PeriodicTask{Name: "loom.merges", Interval: loomCfg.MergeInterval, Fn: merges.Advance})
		}

		// An agent's reply to a transition action's prompt is posted as a
		// comment on the work item, as the agent bot. Posting goes through the
		// worker's WorkItemService, as the API's comment endpoint does.
		transitionRuns := repository.NewTransitionActionRunRepository(db)
		transitionOutputs := service.NewTransitionOutputService(service.TransitionOutputDeps{
			Runs:           transitionRuns,
			Sessions:       loomSessions,
			Loom:           loomClient,
			Comments:       commentRepo,
			Poster:         workItemService,
			Items:          workItemRepo,
			Projects:       projectRepo,
			Statuses:       workflowRepo,
			Users:          userRepo,
			Members:        memberRepo,
			AgentUserEmail: loomCfg.AgentUser,
			Log:            activityLog,
			Timeout:        loomCfg.TransitionOutputTimeout,
		})
		agentSessions.SetOutputHold(transitionRuns)
		// Its own task, so a slow transcript read never delays loom.sync or
		// loom.close.
		scheduler.Add(workers.PeriodicTask{
			Name:     "loom.transition_outputs",
			Interval: 15 * time.Second,
			Fn:       transitionOutputs.Advance,
		})

		// A status move that ends an item's session and starts a new one leaves a
		// queued start; this starts it once the old session has closed, as the
		// person who moved the item. Its own task, so a start's 60 s loom create
		// never holds up loom.close, and a slow close never delays a start.
		queuedStarts := service.NewQueuedStartService(service.QueuedStartDeps{
			Queue:    repository.NewAgentQueuedStartRepository(db),
			Sessions: loomSessions,
			Starter:  agentSessions,
			Items:    workItemRepo,
			Projects: projectRepo,
			Users:    userRepo,
			Recorder: transitionOutputs,
			Events:   repository.NewWorkItemEventRepository(db),
			Log:      activityLog,
		})
		scheduler.Add(workers.PeriodicTask{
			Name:     "loom.queued_starts",
			Interval: 15 * time.Second,
			Fn:       queuedStarts.Advance,
		})
		// A close that fails for good fails its waiting start in the same
		// statement; this records the failed event for it.
		agentSessions.SetCloseFailures(queuedStarts)
		log.Info().Str("url", loomCfg.URL).Msg("loom integration configured")
	}

	// Memory graph (optional): ingest memory file versions into Graphiti.
	graphitiCfg, err := config.LoadGraphiti(os.Getenv)
	if err != nil {
		log.Fatal().Err(err).Msg("invalid graphiti configuration")
	}
	if graphitiCfg != nil {
		memoryGraphRepo := repository.NewMemoryGraphRepository(db)
		graphitiClient := graphiti.New(graphitiCfg.URL, graphitiCfg.Token)
		memoryGraph := service.NewMemoryGraphService(service.MemoryGraphDeps{
			Store:            memoryGraphRepo,
			Graph:            graphitiClient,
			CurationDebounce: graphitiCfg.CurationDebounce,
		})
		memoryCuration := service.NewMemoryCurationService(service.MemoryCurationDeps{
			Store: memoryGraphRepo,
			Files: repository.NewMemoryRepository(db),
			Graph: graphitiClient,
		})
		scheduler.Add(workers.PeriodicTask{
			Name:     "memory.ingest",
			Interval: graphitiCfg.IngestInterval,
			Fn:       memoryGraph.Ingest,
		})
		scheduler.Add(workers.PeriodicTask{
			Name:     "memory.curate",
			Interval: graphitiCfg.CurateInterval,
			Fn:       memoryCuration.Curate,
		})
		// Fact vectors come from the same Ollama model as work item search.
		if cfg.OllamaURL != "" {
			factEmbed := service.NewMemoryFactEmbedService(service.MemoryFactEmbedDeps{
				Store:    memoryGraphRepo,
				Embedder: embeddingService,
				Model:    cfg.OllamaModel,
			})
			scheduler.Add(workers.PeriodicTask{
				Name:     "memory.embed",
				Interval: graphitiCfg.IngestInterval,
				Fn:       factEmbed.Embed,
			})
		} else {
			log.Info().Msg("memory fact embedding is off: OLLAMA_URL is unset")
		}
		log.Info().Str("url", graphitiCfg.URL).Msg("memory graph configured")
	}

	// AI assistant (optional): revoke the keys of conversations whose process
	// is gone, and stop everything while the setting is off.
	assistantCfg, err := config.LoadAssistant(os.Getenv, os.ReadFile)
	if err != nil {
		log.Fatal().Err(err).Msg("invalid assistant configuration")
	}
	if assistantCfg != nil {
		// The sweep never resolves a work item or renders a turn, so the
		// lookup and prompt dependencies (Namespaces, WorkItems, Projects, ...)
		// stay nil.
		assistantService := service.NewAssistantService(service.AssistantDeps{
			Repo:       repository.NewAssistantRepository(db),
			Runner:     assistant.NewClient(assistantCfg.URL, assistantCfg.Token),
			Settings:   systemSettingRepo,
			KeyRevoker: repository.NewAPIKeyRepository(db),
			Log:        activityLog,
		})
		scheduler.Add(workers.PeriodicTask{
			Name:     "assistant.sweep",
			Interval: 60 * time.Second,
			Fn:       assistantService.Sweep,
		})
		log.Info().Str("url", assistantCfg.URL).Msg("AI assistant sweep configured")
	}

	// Run backfill if requested (before starting periodic tasks)
	if cfg.BackfillStats {
		log.Info().Msg("backfilling historical stats snapshots")
		inserted, err := statsRepo.Backfill(ctx)
		if err != nil {
			log.Fatal().Err(err).Msg("stats backfill failed")
		}
		log.Info().Int64("snapshots_inserted", inserted).Msg("stats backfill completed")
	}

	scheduler.Start(baseCtx)

	// Graceful shutdown: block until a signal cancels ctx.
	<-ctx.Done()
	log.Info().Msg("shutting down worker")

	// A code graph's build is cancelled before anything is drained, and waited for further down.
	// The dispatcher and the scheduler wait for their work without a limit, and a build whose
	// lease is not released before the process is killed counts as a failure of its repository.
	if codeGraphTask != nil {
		codeGraphTask.Stop()
	}

	shutdownCtx, cancel := context.WithTimeout(baseCtx, 10*time.Second)
	defer cancel()

	dispatcher.Shutdown(shutdownCtx)
	scheduler.Shutdown()
	if mirrorTask != nil {
		mirrorTask.Shutdown()
	}
	if codeGraphTask != nil {
		codeGraphTask.Shutdown()
	}
	if sendTask != nil {
		sendTask.Shutdown()
	}
	if pullTask != nil {
		pullTask.Shutdown()
	}
	issueTask.Shutdown()
	ciTask.Shutdown()
	// Flush the activity log, then stop the consumer, both before the NATS
	// connection and the database close. Entries published while shutting
	// down are consumed at the next start.
	activityLog.Shutdown(shutdownCtx)
	stopConsumer()
	select {
	case <-consumerDone:
	case <-shutdownCtx.Done():
		// The final report below may then miss drops the consumer still makes.
		log.Warn().Msg("server log consumer did not stop before the shutdown deadline")
	}
	// The drop reporter's ticker stopped with ctx: report what the flush and
	// the consumer's stop dropped, to stderr only, since the pipeline is shut.
	drops.FinalReport()

	log.Info().Msg("worker stopped")
}
