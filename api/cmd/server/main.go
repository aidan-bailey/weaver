package main

import (
	"context"
	"encoding/json"
	"flag"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"golang.org/x/time/rate"

	"github.com/aidan-bailey/weaver/internal/assistant"
	"github.com/aidan-bailey/weaver/internal/config"
	"github.com/aidan-bailey/weaver/internal/crypto"
	"github.com/aidan-bailey/weaver/internal/database"
	"github.com/aidan-bailey/weaver/internal/email"
	"github.com/aidan-bailey/weaver/internal/graphiti"
	"github.com/aidan-bailey/weaver/internal/handler"
	applog "github.com/aidan-bailey/weaver/internal/log"
	"github.com/aidan-bailey/weaver/internal/loom"
	"github.com/aidan-bailey/weaver/internal/metrics"
	"github.com/aidan-bailey/weaver/internal/middleware"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/modelprovider"
	"github.com/aidan-bailey/weaver/internal/repository"
	"github.com/aidan-bailey/weaver/internal/serenaclient"
	"github.com/aidan-bailey/weaver/internal/serverlog"
	"github.com/aidan-bailey/weaver/internal/service"
	"github.com/aidan-bailey/weaver/internal/storage"
	vcsgithub "github.com/aidan-bailey/weaver/internal/vcs/github"
	ghapp "github.com/aidan-bailey/weaver/internal/vcs/github/app"
	"github.com/aidan-bailey/weaver/internal/vcs/gitmirror"
	"github.com/aidan-bailey/weaver/internal/webpush"
	"github.com/aidan-bailey/weaver/internal/workers"
)

// commitSHA is set at build time via -ldflags.
var commitSHA = "dev"

// Docker's default stop grace period is 10 s before it kills the process, so
// the whole shutdown stays inside it: the HTTP drain may take httpDrainBudget,
// and the activity log's flush gets what is left of shutdownBudget.
const (
	shutdownBudget  = 10 * time.Second
	httpDrainBudget = 7 * time.Second
)

// minTransitionActionTimeout is the floor under which LOOM_TRANSITION_ACTION_TIMEOUT
// warns: loom's Create takes up to 60 s, plus a margin.
const minTransitionActionTimeout = 65 * time.Second

func main() {
	migrateOnly := flag.Bool("migrate-only", false, "Run migrations and exit")
	flag.Parse()

	// Load configuration
	cfg, err := config.Load()
	if err != nil {
		log.Fatal().Err(err).Msg("failed to load configuration")
	}

	// Configure logger
	applog.Setup(cfg.LogLevel, cfg.LogFormat, "api")

	baseCtx := log.Logger.WithContext(context.Background())
	// Cancel ctx on SIGINT (Ctrl+C) / SIGTERM so startup and the request loop
	// alike observe shutdown; baseCtx stays live for the graceful-shutdown path.
	ctx, stop := signal.NotifyContext(baseCtx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	log.Info().Msg("starting weaver")

	// Connect to database
	db, err := database.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatal().Err(err).Msg("failed to connect to database")
	}
	defer db.Close()

	log.Info().Msg("connected to database")

	// Register metrics collectors
	metrics.RegisterCollector(metrics.NewDBCollector(db))
	metrics.RegisterCollector(metrics.NewResourceCollector(db))

	// Run migrations
	if err := database.Migrate(ctx, db); err != nil {
		log.Fatal().Err(err).Msg("failed to run migrations")
	}

	if *migrateOnly {
		log.Info().Msg("migrations complete, exiting")
		return
	}

	// Initialize repositories
	userRepo := repository.NewUserRepository(db)
	apiKeyRepo := repository.NewAPIKeyRepository(db)
	projectRepo := repository.NewProjectRepository(db)
	projectMemberRepo := repository.NewProjectMemberRepository(db)
	workItemRepo := repository.NewWorkItemRepository(db)
	workItemEventRepo := repository.NewWorkItemEventRepository(db)
	commentRepo := repository.NewCommentRepository(db)
	descriptionRevisionRepo := repository.NewDescriptionRevisionRepository(db)
	relationRepo := repository.NewWorkItemRelationRepository(db)
	workflowRepo := repository.NewWorkflowRepository(db)
	queueRepo := repository.NewQueueRepository(db)
	queueCategoryRepo := repository.NewQueueCategoryRepository(db)
	queueTeamRepo := repository.NewQueueTeamRepository(db)
	teamRepo := repository.NewTeamRepository(db)
	savedSearchRepo := repository.NewSavedSearchRepository(db)
	milestoneRepo := repository.NewMilestoneRepository(db)
	userSettingRepo := repository.NewUserSettingRepository(db)
	systemSettingRepo := repository.NewSystemSettingRepository(db)
	attachmentRepo := repository.NewAttachmentRepository(db)
	timeEntryRepo := repository.NewTimeEntryRepository(db)
	inboxRepo := repository.NewInboxRepository(db)
	oauthAccountRepo := repository.NewOAuthAccountRepository(db)
	typeWorkflowRepo := repository.NewProjectTypeWorkflowRepository(db)
	inviteRepo := repository.NewInviteRepository(db)
	slaRepo := repository.NewSLARepository(db)
	escalationRepo := repository.NewEscalationRepository(db)
	watcherRepo := repository.NewWatcherRepository(db)
	emailVerificationRepo := repository.NewEmailVerificationRepository(db)
	passwordResetRepo := repository.NewPasswordResetRepository(db)
	statsRepo := repository.NewStatsRepository(db)
	embeddingRepo := repository.NewEmbeddingRepository(db)
	namespaceRepo := repository.NewNamespaceRepository(db)
	namespaceMemberRepo := repository.NewNamespaceMemberRepository(db)
	sourceRepoRepo := repository.NewSourceRepoRepository(db)
	projectSourceRepoRepo := repository.NewProjectSourceRepoRepository(db)
	workItemSourceRepoRepo := repository.NewWorkItemSourceRepoRepository(db)
	githubIssueRepo := repository.NewGitHubIssueRepository(db)
	workItemGitHubIssueRepo := repository.NewWorkItemGitHubIssueRepository(db)
	labelRepo := repository.NewLabelRepository(db)

	// Initialize storage
	store, err := storage.NewMinIOStorage(
		cfg.StorageEndpoint, cfg.StorageAccessKey, cfg.StorageSecretKey,
		cfg.StorageBucket, cfg.StorageRegion, cfg.StorageUseSSL,
	)
	if err != nil {
		log.Fatal().Err(err).Msg("failed to initialize storage")
	}

	// Initialize services
	// Build OAuth providers from config
	var oauthProviders []service.OAuthProvider
	if cfg.DiscordClientID != "" && cfg.DiscordClientSecret != "" {
		oauthProviders = append(oauthProviders, service.NewDiscordProvider(
			cfg.DiscordClientID, cfg.DiscordClientSecret, cfg.BaseURL+"/auth/discord/callback", nil,
		))
	}
	if cfg.GoogleClientID != "" && cfg.GoogleClientSecret != "" {
		oauthProviders = append(oauthProviders, service.NewGoogleProvider(
			cfg.GoogleClientID, cfg.GoogleClientSecret, cfg.BaseURL+"/auth/google/callback", nil,
		))
	}
	if cfg.GitHubClientID != "" && cfg.GitHubClientSecret != "" {
		oauthProviders = append(oauthProviders, service.NewGitHubProvider(
			cfg.GitHubClientID, cfg.GitHubClientSecret, cfg.BaseURL+"/auth/github/callback", nil,
		))
	}
	if cfg.MicrosoftClientID != "" && cfg.MicrosoftClientSecret != "" {
		oauthProviders = append(oauthProviders, service.NewMicrosoftProvider(
			cfg.MicrosoftClientID, cfg.MicrosoftClientSecret, cfg.BaseURL+"/auth/microsoft/callback", nil,
		))
	}

	authService := service.NewAuthService(
		userRepo, apiKeyRepo, oauthAccountRepo,
		cfg.JWTSecret, cfg.JWTExpiry,
		oauthProviders,
	)
	authService.SetLoginThrottle(service.NewLoginThrottle(cfg.LoginMaxFailures, cfg.LoginFailureWindow))
	projectService := service.NewProjectService(projectRepo, projectMemberRepo, userRepo, workflowRepo, typeWorkflowRepo, systemSettingRepo, inviteRepo, inboxRepo, watcherRepo, userSettingRepo)
	workflowService := service.NewWorkflowService(workflowRepo)
	transitionActionRepo := repository.NewTransitionActionRepository(db)
	transitionActionService := service.NewTransitionActionService(transitionActionRepo)
	queueService := service.NewQueueService(queueRepo, queueCategoryRepo, queueTeamRepo, projectRepo, projectMemberRepo, userRepo)
	teamService := service.NewTeamService(teamRepo, projectRepo, projectMemberRepo, userRepo)
	oncallRepo := repository.NewOncallRotationRepository(db)
	oncallOverrideRepo := repository.NewOncallOverrideRepository(db)
	oncallService := service.NewOncallService(oncallRepo, teamRepo, projectRepo, projectMemberRepo, userRepo)
	oncallService.SetOverrideRepository(oncallOverrideRepo)
	savedSearchService := service.NewSavedSearchService(savedSearchRepo, projectRepo, projectMemberRepo)
	milestoneService := service.NewMilestoneService(milestoneRepo, projectRepo, projectMemberRepo)
	slaService := service.NewSLAService(slaRepo, projectRepo, projectMemberRepo, workflowRepo)
	slaService.SetBackfiller(workItemRepo)
	escalationService := service.NewEscalationService(escalationRepo, projectRepo, projectMemberRepo, userRepo)
	workItemService := service.NewWorkItemService(
		service.WithWorkItemRepos(workItemRepo, workItemEventRepo, commentRepo, relationRepo, attachmentRepo, timeEntryRepo, watcherRepo),
		service.WithProjectContext(projectRepo, projectMemberRepo, workflowRepo, typeWorkflowRepo, queueRepo, milestoneRepo, userRepo),
		service.WithSLA(slaRepo, slaService),
		service.WithStorage(store, cfg.MaxUploadSize),
		service.WithDescriptionRevisions(descriptionRevisionRepo),
		service.WithSourceRepos(workItemSourceRepoRepo, sourceRepoRepo, projectSourceRepoRepo),
		service.WithGitHubIssues(workItemGitHubIssueRepo, githubIssueRepo),
		service.WithLabels(labelRepo),
	)
	inboxService := service.NewInboxService(inboxRepo, projectMemberRepo)
	userSettingService := service.NewUserSettingService(userSettingRepo, projectRepo, projectMemberRepo)
	systemSettingService := service.NewSystemSettingService(systemSettingRepo)
	// Issue sync's switch and intervals: the saved setting, else the ISSUE_SYNC_*
	// variables. The worker builds its own reader the same way.
	issueSyncEnabled, issueSyncInterval, issueSyncAnonInterval := config.LoadIssueSync(os.Getenv).Defaults()
	issueSyncSettings := service.NewIssueSyncSettingsReader(systemSettingRepo, model.IssueSyncSettings{
		Enabled: issueSyncEnabled, Interval: issueSyncInterval, AnonInterval: issueSyncAnonInterval,
	}, log.Logger)
	// CI sync's switch and intervals: the saved setting, else the CI_SYNC_*
	// variables. The worker builds its own reader the same way.
	ciSyncSettings := service.NewCISyncSettingsReader(systemSettingRepo, config.LoadCISync(os.Getenv).Defaults(), log.Logger)
	// The server log's retention: the saved setting, else the SERVER_LOG_*
	// variables. The worker builds its own reader the same way.
	serverLogCfg := config.LoadServerLog(os.Getenv)
	serverLogRetention := service.NewServerLogRetentionReader(systemSettingRepo, serverLogCfg.Retention(), log.Logger)
	namespaceService := service.NewNamespaceService(namespaceRepo, namespaceMemberRepo, projectRepo, projectMemberRepo, userRepo, systemSettingRepo, userSettingRepo, inviteRepo)
	projectService.SetSubItemDetacher(workItemService)
	namespaceService.SetSubItemDetacher(workItemService)
	adminRepo := repository.NewAdminRepository(db)
	adminService := service.NewAdminService(userRepo, projectRepo, projectMemberRepo, adminRepo)
	statsService := service.NewStatsService(statsRepo, projectRepo, projectMemberRepo)

	// Initialize embedding and search services
	embeddingService := service.NewEmbeddingService(cfg.OllamaURL, cfg.OllamaModel)
	searchService := service.NewSearchService(embeddingService, embeddingRepo, workItemRepo, teamRepo, queueRepo, milestoneRepo, projectMemberRepo, systemSettingRepo).
		WithGitHubIssues(githubIssueRepo)

	// Seed admin user if configured
	if cfg.AdminEmail != "" && cfg.AdminPassword != "" {
		if err := authService.SeedAdminUser(ctx, cfg.AdminEmail, cfg.AdminPassword); err != nil {
			log.Fatal().Err(err).Msg("failed to seed admin user")
		}
	}

	// Seed default workflows
	if err := workflowService.SeedDefaultWorkflows(ctx); err != nil {
		log.Fatal().Err(err).Msg("failed to seed default workflows")
	}

	// Seed default type-workflow setting
	if err := projectService.SeedDefaultTypeWorkflows(ctx); err != nil {
		log.Fatal().Err(err).Msg("failed to seed default type workflows")
	}

	// Backfill type-workflow mappings for existing projects
	if err := projectService.SeedExistingProjectTypeWorkflows(ctx); err != nil {
		log.Fatal().Err(err).Msg("failed to seed existing project type workflows")
	}

	// Seed default namespace and backfill existing projects
	if err := namespaceService.SeedDefaultNamespace(ctx); err != nil {
		log.Fatal().Err(err).Msg("failed to seed default namespace")
	}

	// Seed default limit settings (max projects/namespaces per user)
	if err := systemSettingService.SeedDefaultLimits(ctx); err != nil {
		log.Fatal().Err(err).Msg("failed to seed default limit settings")
	}

	// Seed default deny lists (reserved namespace slugs and project keys)
	if err := systemSettingService.SeedDefaultDenyLists(ctx); err != nil {
		log.Fatal().Err(err).Msg("failed to seed default deny lists")
	}

	// Sync default namespace display name when brand changes
	systemSettingService.SetBrandChangeHandler(namespaceService.UpdateDefaultNamespaceDisplayName)
	systemSettingService.SetSignInGuard(authService.CheckSignInKept)
	systemSettingService.SetIssueSyncReader(issueSyncSettings)
	systemSettingService.SetCISyncReader(ciSyncSettings)
	systemSettingService.SetServerLogRetentionReader(serverLogRetention)

	// Initialize encryption
	var encKey []byte
	if cfg.EncryptionKey != "" {
		encKey = []byte(cfg.EncryptionKey)
		if len(encKey) != 32 {
			log.Fatal().Msg("ENCRYPTION_KEY must be exactly 32 bytes")
		}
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

	pushRepo := repository.NewPushRepository(db)
	pushService := service.NewPushService(service.PushDeps{
		Repo: pushRepo, Cipher: encryptor, UserSettings: userSettingRepo, SystemSettings: systemSettingRepo,
		Sender: webpush.NewSender(webpush.Config{Subject: webpush.Subject(cfg.BaseURL)}), BaseURL: cfg.BaseURL,
	})

	systemSettingService.SetModelProviderCheck(func(ctx context.Context) error {
		_, err := modelprovider.LoadConfig(ctx, systemSettingRepo, encryptor)
		return err
	})

	sourceRepoService := service.NewSourceRepoService(service.SourceRepoDeps{
		Repos:       sourceRepoRepo,
		Assignments: projectSourceRepoRepo,
		Namespaces:  namespaceRepo,
		NSMembers:   namespaceMemberRepo,
		Projects:    projectRepo,
		Members:     projectMemberRepo,
		Encryptor:   encryptor,
	})
	namespaceService.SetProjectMover(labelRepo, workItemService)
	githubCIService := service.NewGitHubCIService(service.GitHubCIDeps{
		Projects: projectService,
		Runs:     repository.NewGitHubCIRepository(db),
		Syncs:    repository.NewGitHubCISyncRepository(db),
		Settings: ciSyncSettings,
	})
	githubIssueService := service.NewGitHubIssueService(service.GitHubIssueDeps{
		Issues:   githubIssueRepo,
		Syncs:    repository.NewGitHubIssueSyncRepository(db),
		Repos:    projectSourceRepoRepo,
		Projects: projectRepo,
		Members:  projectMemberRepo,
		Settings: issueSyncSettings,
	})

	// GitHub App (optional): lets namespaces sync repositories through
	// installation tokens and pick repositories from an installation.
	ghAppCfg, err := config.LoadGitHubApp(os.Getenv, os.ReadFile)
	if err != nil {
		log.Fatal().Err(err).Msg("invalid GitHub App configuration")
	}
	// Send to GitHub reads the same mirrors as the code routes. Its Reader and
	// Installations stay nil interfaces, never typed nils, until mirroring is on
	// and the GitHub App is configured.
	repoSendDeps := service.RepoSendDeps{
		Repos:            sourceRepoRepo,
		NamespaceMembers: namespaceMemberRepo,
		ProjectAccess:    projectSourceRepoRepo,
		Mirrors:          repository.NewRepoMirrorRepository(db),
		Sends:            repository.NewRepoSendRepository(db),
	}
	githubAppDeps := service.GitHubAppDeps{
		Installations: repository.NewGitHubInstallationRepository(db),
		Repos:         sourceRepoRepo,
		Namespaces:    namespaceRepo,
		NSMembers:     namespaceMemberRepo,
	}
	// The pull requests' writes to GitHub carry the credential the worker's
	// fetches do: the repository's own token, else the App's installation token.
	repoCreds := workers.NewRepoCredentials(encryptor, log.Logger)
	if ghAppCfg != nil {
		// Set Client only when configured: a nil *ghapp.Client in the
		// interface would not be nil.
		appClient := ghapp.New(cfg.GitHubAPIURL, ghAppCfg.ClientID, ghAppCfg.Key, &http.Client{Timeout: 15 * time.Second})
		githubAppDeps.Client = appClient
		githubAppDeps.Slug = ghAppCfg.Slug
		repoSendDeps.Installations = repository.NewGitHubInstallationRepository(db)
		repoCreds.SetGitHubApp(repository.NewGitHubInstallationRepository(db), appClient)
		log.Info().Str("slug", ghAppCfg.Slug).Msg("GitHub App configured")
	}
	githubAppService := service.NewGitHubAppService(githubAppDeps)
	sourceRepoService.SetAuthSources(githubAppService)
	sourceRepoService.SetMirrors(repository.NewRepoMirrorRepository(db))
	sourceRepoService.SetLabelOps(labelRepo, workItemService)

	// Code intelligence is available only while the Serena service is
	// configured. Its symbol queries go through serenaclient, one MCP session
	// per call, from the symbol routes below.
	serenaCfg, err := config.LoadSerena(os.Getenv)
	if err != nil {
		log.Fatal().Err(err).Msg("invalid serena configuration")
	}

	// Repository code reads (assistant and MCP) come from the worker's mirrors.
	// With mirroring off the Reader stays unset, and with Serena unconfigured
	// so does Symbols: a nil interface, not a typed nil *Reader or *Client,
	// which the service could not tell from a real one.
	repoCodeDeps := service.RepoCodeDeps{
		Repos:            sourceRepoRepo,
		NamespaceMembers: namespaceMemberRepo,
		ProjectAccess:    projectSourceRepoRepo,
		Mirrors:          repository.NewRepoMirrorRepository(db),
	}
	mirrorCfg := config.LoadMirror(os.Getenv)
	// One resolver answers which workflow an item runs on, for the agent
	// sessions and for the pull requests' merge.
	itemWorkflows := service.NewItemWorkflowResolver(typeWorkflowRepo, workflowRepo)
	// Pull requests read the same mirrors; their Mirror stays a nil interface
	// with mirroring off, for the same reason.
	pullRequestDeps := service.PullRequestDeps{
		PullRequests: repository.NewPullRequestRepository(db),
		Comments:     repository.NewPullRequestCommentRepository(db),
		Sessions:     repository.NewLoomSessionRepository(db),
		Projects:     projectRepo,
		Members:      projectMemberRepo,
		Items:        workItemRepo,
		Repos:        sourceRepoRepo,
		ProjectRepos: projectSourceRepoRepo,
		ItemEvents:   workItemEventRepo,
		MirrorSync:   repository.NewRepoMirrorRepository(db),
		BaseURL:      cfg.BaseURL,
		// A merge moves its linked items to their workflows' merged status.
		ItemMover:     workItemService,
		ItemWorkflows: itemWorkflows,
		// Open, Merge and the GitHub actions ask the worker's repository.pulls
		// task to read the repository at once.
		PullSync: repository.NewGitHubPullSyncRepository(db),
		// Merge writes to GitHub in the request, with the repository's credential.
		GitHub: vcsgithub.NewRepoPulls(vcsgithub.NewPullsClient(cfg.GitHubAPIURL, &http.Client{Timeout: 35 * time.Second}), repoCreds),
	}
	// The git routes serve the same mirrors. Their Mirror is a nil interface
	// until a server exists, never a typed nil *gitmirror.Server.
	var gitHosting service.GitMirror
	if mirrorCfg.Enabled() {
		// Repository responses carry the URL the git routes below serve.
		sourceRepoService.SetCloneURLBase(cfg.BaseURL)
		mirrorReader := gitmirror.NewReader(gitmirror.ReaderOptions{Root: mirrorCfg.Dir})
		repoCodeDeps.Reader = mirrorReader
		repoSendDeps.Reader = mirrorReader
		pullRequestDeps.Mirror = mirrorReader

		gitServer := gitmirror.NewServer(gitmirror.ServerOptions{
			Root:          mirrorCfg.Dir,
			MaxConcurrent: mirrorCfg.ServeConcurrency,
			PushMaxBytes:  mirrorCfg.PushMaxBytes,
		})
		if !gitServer.RootWritable() {
			log.Warn().Str("dir", mirrorCfg.Dir).Msg("MIRROR_DIR is not writable by the API (a read-only mount?): git push to hosted repositories answers 503 until it is")
		}
		gitHosting = gitServer
	}
	repoCodeDeps.Symbols = symbolsClient(serenaCfg)
	// One service for the code routes and the pull requests' compare.
	repoCodeService := service.NewRepoCodeService(repoCodeDeps)
	pullRequestDeps.Code = repoCodeService
	repoCodeHandler := handler.NewRepoCodeHandler(repoCodeService)
	repoSendService := service.NewRepoSendService(repoSendDeps)
	pullRequestDeps.Branches = repoSendService
	repoSendHandler := handler.NewRepoSendHandler(repoSendService)

	// Clone, fetch and push over HTTP. GitService authenticates and
	// authorizes; the handler lifts the server's deadlines for a long
	// transfer and counts only refused credentials against the auth limiter's
	// rate.
	gitService := service.NewGitService(service.GitDeps{
		Keys:             authService,
		Repos:            sourceRepoRepo,
		NamespaceMembers: namespaceMemberRepo,
		ProjectAccess:    projectSourceRepoRepo,
		Mirrors:          repoCodeDeps.Mirrors,
		Mirror:           gitHosting,
	})
	gitHandler := handler.NewGitHandler(gitService,
		middleware.NewFailureLimiter(rate.Limit(cfg.AuthRateLimit)/60, cfg.AuthRateBurst, cfg.TrustedProxies),
		handler.GitHandlerOptions{
			Timeout:        mirrorCfg.ServeTimeout,
			UploadMaxBytes: 32 << 20,
			PushMaxBytes:   mirrorCfg.PushMaxBytes,
		})

	// Loom agent sessions (optional): start loom sessions from work items.
	loomCfg, err := config.LoadLoom(os.Getenv, os.ReadFile)
	if err != nil {
		log.Fatal().Err(err).Msg("invalid loom configuration")
	}
	// Agent environment variables: what people manage on namespaces, projects
	// and repositories. The loom agent's own email is refused on these routes.
	agentEnvDeps := service.AgentEnvDeps{
		Store:            repository.NewAgentEnvRepository(db),
		Cipher:           encryptor,
		Namespaces:       namespaceRepo,
		NamespaceMembers: namespaceMemberRepo,
		Projects:         projectRepo,
		ProjectMembers:   projectMemberRepo,
		Repos:            sourceRepoRepo,
	}
	if loomCfg != nil {
		agentEnvDeps.AgentUserEmail = loomCfg.AgentUser
	}
	agentEnvService := service.NewAgentEnvService(agentEnvDeps)
	agentEnv := handler.NewAgentEnvHandler(agentEnvService)
	// Connect to NATS for event publishing (optional — notifications degrade gracefully).
	// This comes before the services that take the activity log's recorder.
	publisher, natsConn, natsCleanup := initEventPublisher(cfg.NatsURL)
	defer natsCleanup()

	// The activity log: the sink is chosen by whether NATS is configured, not
	// by whether it is reachable now. With a connection, entries go to the log
	// stream (the worker's consumer writes them to Postgres) and the pipeline
	// retries then drops them until NATS is back; without one (NATS_URL empty
	// or the connect failed) they go straight to Postgres. Shutdown flushes it
	// before the NATS connection and the database close (both deferred, so
	// they run after the shutdown block).
	serverLogRepo := repository.NewServerLogRepository(db)
	serverLogResolver := serverlog.NewResolver(repository.NewServerLogLookupRepository(db), time.Now, log.Logger)
	serverLogOnDrop := func(reason string, n int) {
		metrics.ServerLogDroppedTotal.WithLabelValues(reason).Add(float64(n))
	}
	serverLogSink, serverLogDropReason, logQueue, logWrittenDirectly := chooseServerLogSink(
		natsConn, openServerLogJetStream, serverLogRepo,
		serverlog.StreamLimits{MaxBytes: serverLogCfg.QueueMaxBytes(), MaxAge: 24 * time.Hour},
		serverLogOnDrop, log.Logger)
	activityLog := serverlog.NewPipeline(serverlog.Options{
		Source:         model.ServerLogSourceAPI,
		Sink:           serverLogSink,
		SinkDropReason: serverLogDropReason,
		Resolver:       serverLogResolver,
		RequestID:      middleware.GetRequestID,
		OnDrop:         serverLogOnDrop,
		Logger:         log.Logger,
	})
	go activityLog.Run(baseCtx)
	if logWrittenDirectly {
		trimmer := service.NewServerLogTrimmer(serverLogRepo, serverLogRetention, time.Now, service.ServerLogTrimBudget)
		go runServerLogTrim(ctx, trimmer, activityLog, service.ServerLogTrimInterval)
	}

	itemCheckRepo := repository.NewItemCheckRepository(db)
	itemCheckCache := service.NewFeatureFlagCache(model.SettingFeatureItemChecks, 60*time.Second, systemSettingRepo)

	// The assistant agents come first: a session start resolves its session agent through them.
	assistantAgentRepo := repository.NewAssistantAgentRepository(db)
	// Migrations seed session agents with no user; each gets its user here.
	agentUsersCreated, err := assistantAgentRepo.EnsureAgentUsers(ctx)
	if err != nil {
		log.Fatal().Err(err).Msg("failed to bring agent users into line with their agents")
	}
	log.Info().Int("created", agentUsersCreated).Msg("agent users are in line with their agents")
	assistantAgents := service.NewAssistantAgentService(service.AssistantAgentDeps{Repo: assistantAgentRepo, Actions: transitionActionRepo})

	// Chats and Storage are set even when loom is off: archives stay readable.
	agentDeps := service.AgentSessionDeps{
		TrackMerges:       mirrorCfg.Enabled(),
		Sessions:          repository.NewLoomSessionRepository(db),
		Chats:             repository.NewLoomSessionChatRepository(db),
		Documents:         repository.NewLoomSessionDocumentRepository(db),
		Findings:          service.NewItemFindingsReader(itemCheckRepo, itemCheckCache),
		Workflows:         itemWorkflows,
		PullRequests:      repository.NewPullRequestRepository(db),
		Storage:           store,
		Projects:          projectRepo,
		Members:           projectMemberRepo,
		Items:             workItemRepo,
		RepoLinks:         workItemSourceRepoRepo,
		HomeRepos:         projectSourceRepoRepo,
		Workspaces:        projectSourceRepoRepo,
		ProjectNamespaces: projectRepo,
		Namespaces:        namespaceRepo,
		NSMembers:         namespaceMemberRepo,
		Users:             userRepo,
		KeyMinter:         authService,
		KeyRevoker:        apiKeyRepo,
		Env:               agentEnvService,
		Agents:            assistantAgents.In(assistant.PlaceSession),
		QueuedStarts:      repository.NewAgentQueuedStartRepository(db),
		Milestones:        milestoneService,
		WrapUpItems:       workItemRepo,
		WrapUpProjects:    projectRepo,
		Log:               activityLog,
		BaseURL:           cfg.BaseURL,
	}
	// loomWeaver gives loom the Weaver URL and the Loom Agent's memory sync
	// key, started beside the HTTP server; nil when loom is off. Only the API runs
	// it, not the worker: each run revokes the keys an earlier one minted.
	var loomWeaver *service.LoomWeaverConnector
	// loomWorkspaceClient stays a nil interface with loom off: a nil
	// *loom.Client assigned to it would not be nil.
	var loomWorkspaceClient service.LoomWorkspaceClient
	if loomCfg != nil {
		// Set Loom only when configured: a nil *loom.Client in the interface
		// would not be nil.
		loomClient := loom.New(loomCfg.URL, loomCfg.Token)
		agentDeps.Loom = loomClient
		loomWorkspaceClient = loomClient
		// A repository created from now on gets its loom workspace set up by
		// the worker, which clones from Weaver's copy: only with hosting on.
		if mirrorCfg.Enabled() {
			sourceRepoService.SetLoomSetups(repository.NewLoomSetupRepository(db))
		}
		// Only the API streams from loom; the worker's deps never set Stream.
		agentDeps.Stream = loomClient
		agentDeps.AgentUserEmail = loomCfg.AgentUser
		agentDeps.AgentWeaverURL = loomCfg.AgentWeaverURL
		agentDeps.AgentMCPCommand = loomCfg.AgentMCPCommand
		loomWeaver = service.NewLoomWeaverConnector(service.LoomWeaverDeps{
			Loom:           loomClient,
			Users:          userRepo,
			KeyMinter:      authService,
			Keys:           apiKeyRepo,
			AgentUserEmail: loomCfg.AgentUser,
			WeaverURL:      loomCfg.AgentWeaverURL,
		})
		log.Info().Str("url", loomCfg.URL).Msg("loom integration configured")
		// A start_session action spends up to 60 s in loom's Create; a shorter
		// deadline fires while that is in flight and the session may still start.
		if loomCfg.TransitionActionTimeout < minTransitionActionTimeout {
			log.Warn().Dur("timeout", loomCfg.TransitionActionTimeout).
				Msgf("LOOM_TRANSITION_ACTION_TIMEOUT is under %s, loom's session start timeout plus its margin: a start_session action can time out while loom is still starting the session", minTransitionActionTimeout)
		}
	}
	if mirrorCfg.Enabled() {
		// A new pushed head that the API's own reads see (the live feed, the item view) requests a mirror sync.
		agentDeps.Mirrors = repository.NewRepoMirrorRepository(db)
		// A continuing start checks the branch it would continue in the mirror.
		agentDeps.BranchMirror = pullRequestDeps.Mirror
	}
	// The repository settings' loom workspace routes answer loom_not_configured
	// themselves when Loom is nil.
	loomWorkspaces := handler.NewLoomWorkspaceHandler(service.NewLoomWorkspaceService(service.LoomWorkspaceDeps{
		Loom:           loomWorkspaceClient,
		Repos:          sourceRepoRepo,
		Namespaces:     namespaceRepo,
		NSMembers:      namespaceMemberRepo,
		Access:         projectSourceRepoRepo,
		Mirrors:        repository.NewRepoMirrorRepository(db),
		Setups:         repository.NewLoomSetupRepository(db),
		Users:          userRepo,
		AgentUserEmail: agentDeps.AgentUserEmail,
		Hosting:        mirrorCfg.Enabled(),
	}))
	agentDeps.Attachments = attachmentRepo // only the server sends messages
	agentSessionService := service.NewAgentSessionService(agentDeps)
	pullRequestDeps.Log = activityLog
	workItemService.SetAgentSessions(agentSessionService)

	// Transition triggers: after a person's status change, run the exact
	// transition's agentic actions. AgentUserEmail and ActionTimeout stay at
	// their zero values when loom is off.
	transitionPrompts := service.NewTransitionPromptService(service.TransitionPromptDeps{
		Items:         workItemService,
		Members:       projectService,
		Projects:      projectRepo,
		TypeWorkflows: typeWorkflowRepo,
		Workflows:     workflowRepo,
		Namespaces:    projectRepo,
		BaseURL:       cfg.BaseURL,
	})
	transitionOutputs := service.NewTransitionOutputService(service.TransitionOutputDeps{
		Runs: repository.NewTransitionActionRunRepository(db),
		Log:  activityLog,
	})
	triggerDeps := service.TransitionTriggerDeps{
		Actions:  transitionActionService,
		Renderer: transitionPrompts,
		Sessions: agentSessionService,
		Recorder: transitionOutputs,
		Events:   workItemEventRepo,
		Statuses: workflowRepo,
		Log:      activityLog,
	}
	if loomCfg != nil {
		triggerDeps.AgentUserEmail = loomCfg.AgentUser
		triggerDeps.ActionTimeout = loomCfg.TransitionActionTimeout
	}
	transitionTrigger := service.NewTransitionTriggerService(triggerDeps)
	workItemService.SetTransitionTrigger(transitionTrigger)

	// Repository memories: Claude's memory topic files, kept for Loom. Writes
	// by the Loom Agent user (LOOM_AGENT_USER) are recorded as Claude's.
	memoryDeps := service.MemoryDeps{
		Store:            repository.NewMemoryRepository(db),
		Repos:            sourceRepoRepo,
		NamespaceMembers: namespaceMemberRepo,
		ProjectAccess:    projectSourceRepoRepo,
		Users:            userRepo,
		Scope:            projectService,
		NamespaceIDs:     namespaceMemberRepo,
	}
	if loomCfg != nil {
		memoryDeps.AgentUserEmail = loomCfg.AgentUser
	}
	// The fact features are on only while Graphiti is configured: the health
	// probe keeps its last verdict in the settings after Graphiti is switched off.
	if memoryGraphCfg, err := config.LoadGraphiti(os.Getenv); err != nil {
		log.Fatal().Err(err).Msg("invalid graphiti configuration")
	} else if memoryGraphCfg != nil {
		memoryDeps.Facts = repository.NewMemoryGraphRepository(db)
		memoryDeps.GraphStatus = service.NewSettingGraphStatus(systemSettingRepo)
		// Query embedding needs Ollama, as the worker's memory.embed task does:
		// without it a search ranks by keyword alone, with no warning per search.
		if cfg.OllamaURL != "" {
			memoryDeps.Embedder = embeddingService
			memoryDeps.EmbeddingModel = cfg.OllamaModel
		}
	}
	memoryService := service.NewMemoryService(memoryDeps)
	memories := handler.NewMemoryHandler(memoryService)

	// AI assistant (optional): the admins' chat panel, backed by the assistant runner.
	assistantCfg, err := config.LoadAssistant(os.Getenv, os.ReadFile)
	if err != nil {
		log.Fatal().Err(err).Msg("invalid assistant configuration")
	}
	assistantRepo := repository.NewAssistantRepository(db)
	authService.SetAgentLookup(assistantRepo) // sets the "via <agent>" mark on requests made with a chat's key
	// An approval an item chat waits on lives in this process's memory, so this process's
	// timer buzzes the owner's devices for it; the worker's check handles the other waits.
	feedPush := service.NewFeedPushService(service.FeedPushDeps{
		Chats: assistantRepo, Push: pushService, UserSettings: userSettingRepo, SystemSettings: systemSettingRepo, BaseURL: cfg.BaseURL,
	})
	assistantDeps := service.AssistantDeps{
		Repo:          assistantRepo,
		Push:          feedPush,
		Settings:      systemSettingRepo,
		KeyMinter:     authService,
		KeyRevoker:    apiKeyRepo,
		SavedSearches: savedSearchRepo,
		Projects:      projectRepo,
		Workflows:     workflowRepo,
		Namespaces:    namespaceRepo,
		WorkItems:     workItemRepo,
		Users:         userRepo,
		Agents:        assistantAgents.In(assistant.PlaceChat),
		Screens:       assistantRepo,
		Judge:         service.NewAttentionJudge(systemSettingRepo, encryptor),
		BaseURL:       cfg.BaseURL,
		Log:           activityLog,
	}
	if assistantCfg != nil {
		// Set Runner only when configured: a nil *assistant.Client in the
		// interface would not be nil.
		assistantDeps.Runner = assistant.NewClient(assistantCfg.URL, assistantCfg.Token)
		assistantDeps.RunConcurrency = assistantCfg.RunConcurrency
		log.Info().Str("url", assistantCfg.URL).Msg("AI assistant configured")
	}
	assistantSkillService := service.NewAssistantSkillService(service.AssistantSkillDeps{
		Repo:             repository.NewAssistantSkillRepository(db),
		Namespaces:       namespaceRepo,
		NamespaceMembers: namespaceMemberRepo,
		Projects:         projectRepo,
		ProjectMembers:   projectMemberRepo,
	})
	transitionPrompts.SetSkills(assistantSkillService)
	assistantSkills := handler.NewAssistantSkillHandler(assistantSkillService)
	labelService := service.NewLabelService(service.LabelDeps{
		Store:            labelRepo,
		Namespaces:       namespaceRepo,
		NamespaceMembers: namespaceMemberRepo,
		Projects:         projectRepo,
		ProjectMembers:   projectMemberRepo,
		Repos:            sourceRepoRepo,
		Items:            workItemRepo,
		RepoLinks:        workItemSourceRepoRepo,
	})
	labels := handler.NewLabelHandler(labelService)
	assistantDeps.Skills = assistantSkillService
	// The loom agent's chat reads its tags through the same service, with or
	// without the assistant.
	assistantTags := service.NewAssistantTagService(service.AssistantTagDeps{
		Store:        repository.NewAssistantTagRepository(db),
		Scope:        projectService,
		Namespaces:   namespaceService,
		Repos:        sourceRepoService,
		Memories:     memoryService,
		Projects:     projectRepo,
		ProjectRepos: projectSourceRepoRepo,
		Milestones:   milestoneRepo,
		BaseURL:      assistantDeps.BaseURL,
	})
	assistantDeps.Tags = assistantTags
	agentSessionService.SetTags(assistantTags)
	assistantService := service.NewAssistantService(assistantDeps)
	defer assistantService.Close()
	assistantAgents.SetChats(assistantService)
	transitionActionService.SetAgents(assistantAgents)
	assistantAgentHandler := handler.NewAssistantAgentHandler(assistantAgents)
	// Unattended assistant runs (a transition's run_agent action):
	// the queue and dispatcher exist only while the assistant is configured.
	var assistantRuns *service.AssistantRunService
	if assistantCfg != nil {
		assistantRuns = service.NewAssistantRunService(service.AssistantRunDeps{
			Runs:        repository.NewAssistantRunRepository(db),
			Chats:       assistantService,
			Agents:      assistantAgents.In(assistant.PlaceChat),
			Skills:      assistantSkillService,
			ItemRefs:    assistantRepo,
			Items:       workItemRepo,
			Users:       userRepo,
			Comments:    workItemService,
			Events:      workItemEventRepo,
			Settings:    systemSettingRepo,
			Log:         activityLog,
			Concurrency: assistantCfg.RunConcurrency,
			Timeout:     assistantCfg.RunTimeout,
		})
		assistantService.SetRunHooks(assistantRuns)
		transitionTrigger.SetAssistantRuns(assistantRuns)
	}
	workItemService.SetItemCheckCache(itemCheckCache)
	workItemService.SetItemFindings(itemCheckRepo)
	systemSettingService.SetItemChecks(itemCheckRepo)
	systemSettingService.SetOnChange(func(ctx context.Context, key string, value json.RawMessage) {
		if key == model.SettingFeatureItemChecks {
			// Serve or hide findings at once on this replica; the others
			// follow within the cache's TTL.
			itemCheckCache.Invalidate()
		}
		// A changed run limit applies from the next pass; wake one now, so a
		// raised limit starts waiting runs at once.
		if key == model.SettingAssistantRunConcurrency && assistantRuns != nil {
			assistantRuns.Wake()
		}
		if !service.AssistantSettingStopsChats(key, value) {
			return
		}
		// Switched off, the credential changed, or Context7 was switched on or
		// off: stop every process and revoke its key, off the request. A chat
		// picks up on its next message.
		go func() {
			stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			defer cancel()
			if err := assistantService.StopAll(stopCtx); err != nil {
				log.Error().Err(err).Msg("stopping the AI assistant")
			}
		}()
	})

	// Initialize email sender
	emailSender := email.NewSender(encryptor, systemSettingRepo)

	// Configure email verification on auth service
	authService.SetEmailVerification(emailVerificationRepo, systemSettingRepo, emailSender, cfg.BaseURL)
	authService.SetPasswordReset(passwordResetRepo)

	// Configure encryptor on auth service (for decrypting OAuth secrets from DB)
	authService.SetEncryptor(encryptor)

	// Configure storage for avatar uploads
	authService.SetStorage(store)

	// Seed OAuth config from env vars if not already in DB
	seedOAuthConfig(ctx, systemSettingRepo, encryptor, cfg)

	workItemService.SetPublisher(publisher)
	projectService.SetPublisher(publisher)
	milestoneService.SetPublisher(publisher)
	queueService.SetPublisher(publisher)
	systemSettingService.SetPublisher(publisher)
	oncallService.SetPublisher(publisher)
	teamService.SetPublisher(publisher)
	namespaceService.SetPublisher(publisher)
	sourceRepoService.SetPublisher(publisher)
	githubAppService.SetPublisher(publisher)
	labelService.SetPublisher(publisher)

	// Wire SLA notification repository for clearing notifications on status transitions
	slaNotificationRepo := repository.NewSLANotificationRepository(db)
	workItemService.SetSLANotifications(slaNotificationRepo)

	// Set up embed feature flag cache (shared across services, 60s TTL)
	embedCache := service.NewFeatureFlagCache(model.SettingFeatureSemanticSearch, 60*time.Second, systemSettingRepo)
	workItemService.SetEmbedCache(embedCache)
	labelService.SetEmbedCache(embedCache)
	sourceRepoService.SetEmbedCache(embedCache)
	projectService.SetEmbedCache(embedCache)
	milestoneService.SetEmbedCache(embedCache)
	queueService.SetEmbedCache(embedCache)
	teamService.SetEmbedCache(embedCache)

	// Start Ollama availability probe (background goroutine)
	go func() {
		probeAndWrite := func() {
			available, _ := embeddingService.Probe(ctx)
			val, _ := json.Marshal(available)
			_ = systemSettingRepo.Upsert(ctx, &model.SystemSetting{
				Key:   model.SettingOllamaAvailable,
				Value: val,
			})
		}
		probeAndWrite() // Run immediately on startup
		ticker := time.NewTicker(60 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				probeAndWrite()
			case <-ctx.Done():
				return
			}
		}
	}()

	// Start Graphiti availability probe (background goroutine), when configured
	graphitiCfg, err := config.LoadGraphiti(os.Getenv)
	if err != nil {
		log.Fatal().Err(err).Msg("invalid graphiti configuration")
	}
	if graphitiCfg != nil {
		graphitiClient := graphiti.New(graphitiCfg.URL, graphitiCfg.Token)
		go func() {
			probeAndWrite := func() {
				h, err := graphitiClient.Health(ctx)
				if err != nil {
					h = graphiti.Health{}
				}
				val, _ := json.Marshal(h.OK)
				_ = systemSettingRepo.Upsert(ctx, &model.SystemSetting{
					Key:   model.SettingGraphitiAvailable,
					Value: val,
				})
			}
			probeAndWrite() // Run immediately on startup
			ticker := time.NewTicker(60 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-ticker.C:
					probeAndWrite()
				case <-ctx.Done():
					return
				}
			}
		}()
	}

	// Initialize handlers
	health := handler.NewHealthHandler(db, commitSHA)
	auth := handler.NewAuthHandler(authService, projectService, projectMemberRepo, namespaceMemberRepo, cfg.BaseURL)
	projects := handler.NewProjectHandler(projectService, cfg.BaseURL)
	workflows := handler.NewWorkflowHandler(workflowService, projectService)
	transitionActions := handler.NewTransitionActionHandler(transitionActionService)
	queues := handler.NewQueueHandler(queueService)
	teams := handler.NewTeamHandler(teamService)
	oncall := handler.NewOncallHandler(oncallService)
	savedSearches := handler.NewSavedSearchHandler(savedSearchService)
	milestones := handler.NewMilestoneHandler(milestoneService)
	items := handler.NewWorkItemHandler(workItemService, slaService, cfg.MaxUploadSize, cfg.BaseURL)
	globalHandler := handler.NewGlobalHandler(projectService, workItemService, milestoneService, sourceRepoService, agentSessionService, slaService, cfg.BaseURL)
	userSettings := handler.NewUserSettingHandler(userSettingService)
	pushHandler := handler.NewPushHandler(pushService)
	systemSettings := handler.NewSystemSettingHandler(systemSettingService, encryptor, emailSender, cfg.MaxUploadSize)
	systemSettings.SetLoomEnabled(agentSessionService.Enabled())
	if loomCfg != nil {
		systemSettings.SetLoomWebURL(loomCfg.WebURL)
	}
	systemSettings.SetAssistantAvailable(assistantService.Available)
	systemSettings.SetCodeIntelligenceAvailable(serenaCfg != nil)
	agentSessions := handler.NewAgentSessionHandler(agentSessionService)
	assistantHandler := handler.NewAssistantHandler(assistantService, 15*time.Second)
	admin := handler.NewAdminHandler(adminService)
	sla := handler.NewSLAHandler(slaService)
	escalations := handler.NewEscalationHandler(escalationService)
	inbox := handler.NewInboxHandler(inboxService, slaService)
	stats := handler.NewStatsHandler(statsService)
	search := handler.NewSearchHandler(searchService, cfg.BaseURL)
	namespaces := handler.NewNamespaceHandler(namespaceService, cfg.BaseURL)
	sourceRepos := handler.NewSourceRepoHandler(sourceRepoService)
	githubIssues := handler.NewGitHubIssueHandler(githubIssueService)
	githubCI := handler.NewGitHubCIHandler(githubCIService)
	pullRequests := handler.NewPullRequestHandler(service.NewPullRequestService(pullRequestDeps))
	serverLogs := handler.NewServerLogHandler(service.NewServerLogService(service.ServerLogDeps{
		Store:      serverLogRepo,
		Namespaces: namespaceRepo,
		NSMembers:  namespaceMemberRepo,
		Queue:      logQueue,
	}))
	githubApp := handler.NewGitHubAppHandler(githubAppService)
	invites := handler.NewInviteHandler(projectService, namespaceService)
	portal := handler.NewPortalHandler(workItemService, queueService, authService, cfg.MaxUploadSize)

	metricsHandler := handler.NewMetricsHandler()

	r := newRouter(routerDeps{
		cfg:                   cfg,
		logger:                log.Logger,
		activityLog:           activityLog,
		authService:           authService,
		namespaceService:      namespaceService,
		projectRepo:           projectRepo,
		projectMemberRepo:     projectMemberRepo,
		health:                health,
		metricsHandler:        metricsHandler,
		gitHandler:            gitHandler,
		auth:                  auth,
		systemSettings:        systemSettings,
		invites:               invites,
		userSettings:          userSettings,
		pushHandler:           pushHandler,
		assistantSkills:       assistantSkills,
		labels:                labels,
		inbox:                 inbox,
		agentSessions:         agentSessions,
		agentEnv:              agentEnv,
		pullRequests:          pullRequests,
		items:                 items,
		search:                search,
		memories:              memories,
		repoCodeHandler:       repoCodeHandler,
		repoSendHandler:       repoSendHandler,
		namespaces:            namespaces,
		serverLogs:            serverLogs,
		sourceRepos:           sourceRepos,
		loomWorkspaces:        loomWorkspaces,
		githubApp:             githubApp,
		projects:              projects,
		globalHandler:         globalHandler,
		githubCI:              githubCI,
		workflows:             workflows,
		queues:                queues,
		teams:                 teams,
		oncall:                oncall,
		savedSearches:         savedSearches,
		sla:                   sla,
		escalations:           escalations,
		milestones:            milestones,
		githubIssues:          githubIssues,
		stats:                 stats,
		portal:                portal,
		assistantHandler:      assistantHandler,
		assistantAgentHandler: assistantAgentHandler,
		transitionActions:     transitionActions,
		admin:                 admin,
	})

	// Start HTTP server
	srv := &http.Server{
		Addr:         cfg.ListenAddr(),
		Handler:      r,
		ReadTimeout:  120 * time.Second,
		WriteTimeout: 120 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	// Graceful shutdown
	errCh := make(chan error, 1)
	go func() {
		log.Info().Str("addr", srv.Addr).Msg("http server listening")
		errCh <- srv.ListenAndServe()
	}()
	// Follow the conversations the runner kept alive across an API restart,
	// then start the run dispatcher. Recover goes first: it ends the runs a
	// restart orphaned before ResumeConsumers re-adopts what is still running.
	// A runner that can't be reached yet is asked until it can, and the
	// dispatcher doesn't wait for that.
	go func() {
		if assistantRuns != nil {
			if err := assistantRuns.Recover(ctx); err != nil {
				log.Error().Err(err).Msg("recovering assistant runs")
			}
		}
		if err := assistantService.ResumeConsumers(ctx); err != nil {
			log.Error().Err(err).Msg("resuming AI assistant conversations")
			go assistantService.ResumeUntilReachable(ctx)
		}
		if assistantRuns != nil {
			go assistantRuns.Run(ctx)
			// Runs queued before the restart go out now, not after the first interval.
			assistantRuns.Wake()
		}
	}()
	// Hold the live agent chat's one connection to loom's stream, open while a
	// page is subscribed. ctx carries the logger the feed logs through.
	go agentSessionService.RunFeed(ctx)
	// Give loom its memory sync key, retrying until loom takes it.
	if loomWeaver != nil {
		go func() {
			if err := loomWeaver.Run(ctx); err != nil && ctx.Err() == nil {
				log.Error().Err(err).Msg("loom refused the memory sync connection; set LOOM_AGENT_WEAVER_URL to an origin (no path) and restart the API")
			}
		}()
	}

	select {
	case <-ctx.Done():
		log.Info().Msg("shutting down")
	case err := <-errCh:
		if err != nil && err != http.ErrServerClosed {
			log.Fatal().Err(err).Msg("http server error")
		}
	}

	shutdownCtx, cancel := context.WithTimeout(baseCtx, shutdownBudget)
	defer cancel()

	// Flush the activity log after the HTTP server has stopped taking requests,
	// whether or not it stopped cleanly, and before the NATS connection and the
	// database close. The drain has its own share of the budget, so a slow one
	// leaves the flush the rest rather than an expired context.
	drainCtx, cancelDrain := context.WithTimeout(shutdownCtx, httpDrainBudget)
	shutdownErr := srv.Shutdown(drainCtx)
	cancelDrain()
	activityLog.Shutdown(shutdownCtx)
	if shutdownErr != nil {
		log.Fatal().Err(shutdownErr).Msg("server shutdown error")
	}

	log.Info().Msg("server stopped")
}

// openServerLogJetStream opens the activity log's JetStream context on nc,
// with an ack timeout so an ack that never arrives does not stay registered.
func openServerLogJetStream(nc *nats.Conn) (nats.JetStreamContext, error) {
	return nc.JetStream(nats.PublishAsyncTimeout(10 * time.Second))
}

// chooseServerLogSink picks the activity log's sink. With a NATS connection
// whose JetStream context opens, entries go to the log stream for the worker's
// consumer, a refused batch is dropped as publish_failed, and queue reports
// the stream's backlog to the log's stats. Without a connection, or when
// JetStream does not open, entries go to repo, a refused batch is dropped as
// write_failed, queue is a nil interface, and direct is true: no worker
// consumer is there to trim the log, so this process does.
func chooseServerLogSink(
	conn *nats.Conn,
	openJS func(*nats.Conn) (nats.JetStreamContext, error),
	repo serverlog.LogSink,
	limits serverlog.StreamLimits,
	onDrop func(reason string, n int),
	logger zerolog.Logger,
) (sink serverlog.LogSink, dropReason string, queue service.ServerLogQueue, direct bool) {
	if conn == nil {
		return repo, serverlog.DropWriteFailed, nil, true
	}
	js, err := openJS(conn)
	if err != nil {
		logger.Warn().Err(err).Msg("failed to open JetStream, the activity log writes directly to Postgres for this process's life")
		return repo, serverlog.DropWriteFailed, nil, true
	}
	sink = serverlog.NewNATSSink(js, limits, logger).WithConnection(conn).WithOnDrop(onDrop)
	return sink, serverlog.DropPublishFailed, serverlog.NewQueue(js), false
}

// symbolsClient returns the code intelligence client for cfg, or a nil
// interface when Serena is not configured. Assigning a nil *serenaclient.Client
// to the interface would give the service a non-nil Symbols that it could not
// tell from a real one.
func symbolsClient(cfg *config.Serena) service.RepoCodeSymbols {
	if cfg == nil {
		return nil
	}
	return serenaclient.New(serenaclient.Options{URL: cfg.URL, Token: cfg.Token})
}

// runServerLogTrim trims the server log at start and then every interval
// until ctx ends, recording each run as a task entry. The first run does not
// wait for the ticker: a process that restarts more often than the interval
// would never trim. It runs only in a process that writes the log to Postgres
// itself: with NATS the worker's scheduler trims it.
func runServerLogTrim(ctx context.Context, trimmer *service.ServerLogTrimmer, rec service.ActivityRecorder, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if !trimServerLogOnce(ctx, trimmer, rec) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// trimServerLogOnce runs one trim and records it, and reports false when ctx
// ended during it.
func trimServerLogOnce(ctx context.Context, trimmer *service.ServerLogTrimmer, rec service.ActivityRecorder) bool {
	start := time.Now()
	err := trimmer.Trim(ctx)
	if ctx.Err() != nil {
		// The shutdown cut the run short: not a failure to report.
		return false
	}
	if err != nil {
		log.Error().Err(err).Msg("server log trim failed")
	}
	e := model.ServerLogEntry{
		Kind:       model.ServerLogKindTask,
		Name:       "serverlog.retention",
		Trigger:    model.ServerLogTriggerSchedule,
		ActorType:  model.ServerLogActorSystem,
		DurationMS: time.Since(start).Milliseconds(),
		Outcome:    model.ServerLogOutcomeOK,
	}
	if err != nil {
		e.Outcome = model.ServerLogOutcomeError
		e.ErrorKey, _ = model.ErrorKey(err)
	}
	rec.Record(ctx, e)
	return true
}

// initEventPublisher returns the event publisher and the NATS connection. The
// connection is nil only when NATS_URL is empty or nats.Connect failed. When
// the connection exists but the event publisher could not be made (the NATS
// server is not reachable yet), events go to the NoopPublisher but the
// connection stays open, and the activity log uses it: it chooses its sink by
// whether NATS is configured, not by whether NATS is up. The cleanup func
// closes the connection in every case.
func initEventPublisher(natsURL string) (service.EventPublisher, *nats.Conn, func()) {
	noop := func() {}
	if natsURL == "" {
		log.Warn().Msg("NATS_URL not configured, notifications disabled")
		return workers.NoopPublisher{}, nil, noop
	}

	nc, err := nats.Connect(natsURL,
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
		log.Warn().Err(err).Msg("failed to connect to NATS, notifications disabled; the activity log writes directly to Postgres for this process's life")
		return workers.NoopPublisher{}, nil, noop
	}

	pub, err := workers.NewEventPublisher(nc, log.Logger)
	if err != nil {
		log.Warn().Err(err).Msg("failed to create event publisher, notifications disabled")
		log.Warn().Msg("the activity log will use NATS and retry until it is reachable")
		return workers.NoopPublisher{}, nc, nc.Close
	}

	log.Info().Str("url", natsURL).Msg("connected to NATS for event publishing")
	return pub, nc, nc.Close
}

// seedOAuthConfig seeds OAuth provider config from env vars into the database
// if no DB config exists yet. This provides backward compatibility — env vars
// are used only for initial seeding, then the DB config takes over.
func seedOAuthConfig(ctx context.Context, settings service.SystemSettingRepositoryInterface, encryptor *crypto.Encryptor, cfg *config.Config) {
	type providerEnv struct {
		name       string
		settingKey string
		enabledKey string
		clientID   string
		secret     string
	}

	providers := []providerEnv{
		{
			name:       "discord",
			settingKey: model.SettingOAuthDiscordConfig,
			enabledKey: model.SettingAuthDiscordEnabled,
			clientID:   cfg.DiscordClientID,
			secret:     cfg.DiscordClientSecret,
		},
		{
			name:       "google",
			settingKey: model.SettingOAuthGoogleConfig,
			enabledKey: model.SettingAuthGoogleEnabled,
			clientID:   cfg.GoogleClientID,
			secret:     cfg.GoogleClientSecret,
		},
		{
			name:       "github",
			settingKey: model.SettingOAuthGitHubConfig,
			enabledKey: model.SettingAuthGitHubEnabled,
			clientID:   cfg.GitHubClientID,
			secret:     cfg.GitHubClientSecret,
		},
		{
			name:       "microsoft",
			settingKey: model.SettingOAuthMicrosoftConfig,
			enabledKey: model.SettingAuthMicrosoftEnabled,
			clientID:   cfg.MicrosoftClientID,
			secret:     cfg.MicrosoftClientSecret,
		},
	}

	for _, p := range providers {
		if p.clientID == "" || p.secret == "" {
			continue // env vars not set, skip
		}

		// Check if DB config already exists
		_, err := settings.Get(ctx, p.settingKey)
		if err == nil {
			log.Debug().Str("provider", p.name).Msg("oauth config already in database, skipping seed")
			continue
		}

		// Encrypt the client secret
		encryptedSecret, err := encryptor.Encrypt(p.secret)
		if err != nil {
			log.Error().Err(err).Str("provider", p.name).Msg("failed to encrypt oauth client secret for seeding")
			continue
		}

		oauthCfg := model.OAuthProviderConfig{
			ClientID:     p.clientID,
			ClientSecret: encryptedSecret,
		}

		value, err := json.Marshal(oauthCfg)
		if err != nil {
			log.Error().Err(err).Str("provider", p.name).Msg("failed to marshal oauth config for seeding")
			continue
		}

		if err := settings.Upsert(ctx, &model.SystemSetting{Key: p.settingKey, Value: value}); err != nil {
			log.Error().Err(err).Str("provider", p.name).Msg("failed to seed oauth config")
			continue
		}

		// Also seed the enabled setting
		enabledValue, _ := json.Marshal(true)
		if err := settings.Upsert(ctx, &model.SystemSetting{Key: p.enabledKey, Value: enabledValue}); err != nil {
			log.Error().Err(err).Str("provider", p.name).Msg("failed to seed oauth enabled setting")
			continue
		}

		log.Info().Str("provider", p.name).Msg("seeded oauth config from environment variables")
	}
}
