package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/config"
	"github.com/aidan-bailey/weaver/internal/crypto"
	"github.com/aidan-bailey/weaver/internal/database"
	"github.com/aidan-bailey/weaver/internal/devseed"
	applog "github.com/aidan-bailey/weaver/internal/log"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/repository"
	"github.com/aidan-bailey/weaver/internal/service"
	"github.com/aidan-bailey/weaver/internal/storage"
	"github.com/aidan-bailey/weaver/internal/workers"
)

type seedUserLookup interface {
	GetByEmail(ctx context.Context, email string) (*model.User, error)
	ListAll(ctx context.Context) ([]model.User, error)
}

var validStageNames = []string{"namespaces", "repositories", "projects", "tasks"}

func parseFlags(args []string, usageOut io.Writer) (devseed.Options, error) {
	opts := devseed.DefaultOptions()
	fs := flag.NewFlagSet("seed", flag.ContinueOnError)
	if usageOut == nil {
		usageOut = io.Discard
	}
	fs.SetOutput(usageOut)

	var onlyRaw string
	fs.Int64Var(&opts.Seed, "seed", opts.Seed, "Deterministic PRNG seed")
	fs.IntVar(&opts.Namespaces, "namespaces", opts.Namespaces, "Number of sample namespaces")
	fs.IntVar(&opts.ReposPerNamespace, "repos", opts.ReposPerNamespace, "Number of repositories per namespace")
	fs.IntVar(&opts.ProjectsPerNamespace, "projects", opts.ProjectsPerNamespace, "Number of projects per namespace")
	fs.IntVar(&opts.TasksPerProject, "tasks", opts.TasksPerProject, "Number of tasks per project")
	fs.StringVar(&onlyRaw, "only", "", "Comma-separated list of stages to run (namespaces,repositories,projects,tasks)")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return devseed.Options{}, err
		}
		return devseed.Options{}, fmt.Errorf("parsing flags: %w", err)
	}
	if fs.NArg() > 0 {
		return devseed.Options{}, fmt.Errorf("unexpected positional arguments: %v", fs.Args())
	}
	opts.Only = devseed.ParseStageFilter(onlyRaw)
	if err := opts.Validate(); err != nil {
		return devseed.Options{}, err
	}
	if err := devseed.ValidateStageNames(opts.Only, validStageNames); err != nil {
		return devseed.Options{}, err
	}
	return opts, nil
}

func resolveAdminActor(ctx context.Context, users seedUserLookup, adminEmail string) (*model.AuthInfo, error) {
	if adminEmail != "" {
		u, err := users.GetByEmail(ctx, adminEmail)
		if err == nil && u != nil {
			return &model.AuthInfo{
				UserID:     u.ID,
				Email:      u.Email,
				GlobalRole: u.GlobalRole,
			}, nil
		}
		if err != nil && !errors.Is(err, model.ErrNotFound) {
			return nil, fmt.Errorf("looking up admin user %q: %w", adminEmail, err)
		}
	}

	all, err := users.ListAll(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing users for admin actor: %w", err)
	}
	for i := range all {
		if all[i].GlobalRole == model.RoleAdmin {
			return &model.AuthInfo{
				UserID:     all[i].ID,
				Email:      all[i].Email,
				GlobalRole: all[i].GlobalRole,
			}, nil
		}
	}
	return nil, errors.New("no admin user found; set ADMIN_EMAIL and ADMIN_PASSWORD or seed an admin user first")
}

func initEventPublisher(natsURL string) (service.EventPublisher, func()) {
	noop := func() {}
	if natsURL == "" {
		return workers.NoopPublisher{}, noop
	}

	nc, err := nats.Connect(natsURL, nats.Timeout(2*time.Second))
	if err != nil {
		log.Warn().Err(err).Msg("failed to connect to NATS, continuing with noop event publisher")
		return workers.NoopPublisher{}, noop
	}

	pub, err := workers.NewEventPublisher(nc, log.Logger)
	if err != nil {
		log.Warn().Err(err).Msg("failed to create event publisher, continuing with noop event publisher")
		nc.Close()
		return workers.NoopPublisher{}, noop
	}
	return pub, nc.Close
}

func main() {
	opts, err := parseFlags(os.Args[1:], os.Stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(2)
	}

	cfg, err := config.Load()
	if err != nil {
		log.Fatal().Err(err).Msg("failed to load configuration")
	}

	applog.Setup(cfg.LogLevel, cfg.LogFormat, "seed")
	ctx, stop := signal.NotifyContext(log.Logger.WithContext(context.Background()), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	db, err := database.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatal().Err(err).Msg("failed to connect to database")
	}
	defer db.Close()

	if err := database.Migrate(ctx, db); err != nil {
		log.Fatal().Err(err).Msg("failed to run migrations")
	}

	userRepo := repository.NewUserRepository(db)
	apiKeyRepo := repository.NewAPIKeyRepository(db)
	oauthAccountRepo := repository.NewOAuthAccountRepository(db)
	projectRepo := repository.NewProjectRepository(db)
	projectMemberRepo := repository.NewProjectMemberRepository(db)
	workItemRepo := repository.NewWorkItemRepository(db)
	workItemEventRepo := repository.NewWorkItemEventRepository(db)
	commentRepo := repository.NewCommentRepository(db)
	descriptionRevisionRepo := repository.NewDescriptionRevisionRepository(db)
	relationRepo := repository.NewWorkItemRelationRepository(db)
	attachmentRepo := repository.NewAttachmentRepository(db)
	timeEntryRepo := repository.NewTimeEntryRepository(db)
	watcherRepo := repository.NewWatcherRepository(db)
	workflowRepo := repository.NewWorkflowRepository(db)
	queueRepo := repository.NewQueueRepository(db)
	milestoneRepo := repository.NewMilestoneRepository(db)
	userSettingRepo := repository.NewUserSettingRepository(db)
	systemSettingRepo := repository.NewSystemSettingRepository(db)
	typeWorkflowRepo := repository.NewProjectTypeWorkflowRepository(db)
	inviteRepo := repository.NewInviteRepository(db)
	inboxRepo := repository.NewInboxRepository(db)
	slaRepo := repository.NewSLARepository(db)
	slaNotificationRepo := repository.NewSLANotificationRepository(db)
	namespaceRepo := repository.NewNamespaceRepository(db)
	namespaceMemberRepo := repository.NewNamespaceMemberRepository(db)
	sourceRepoRepo := repository.NewSourceRepoRepository(db)
	projectSourceRepoRepo := repository.NewProjectSourceRepoRepository(db)
	workItemSourceRepoRepo := repository.NewWorkItemSourceRepoRepository(db)
	labelRepo := repository.NewLabelRepository(db)

	store, err := storage.NewMinIOStorage(
		cfg.StorageEndpoint, cfg.StorageAccessKey, cfg.StorageSecretKey,
		cfg.StorageBucket, cfg.StorageRegion, cfg.StorageUseSSL,
	)
	if err != nil {
		log.Fatal().Err(err).Msg("failed to initialize storage")
	}

	var encKey []byte
	if cfg.EncryptionKey != "" {
		encKey = []byte(cfg.EncryptionKey)
		if len(encKey) != 32 {
			log.Fatal().Msg("ENCRYPTION_KEY must be exactly 32 bytes")
		}
	} else {
		encKey, err = crypto.DeriveKey(cfg.JWTSecret)
		if err != nil {
			log.Fatal().Err(err).Msg("failed to derive encryption key")
		}
	}
	encryptor, err := crypto.NewEncryptor(encKey)
	if err != nil {
		log.Fatal().Err(err).Msg("failed to create encryptor")
	}

	authService := service.NewAuthService(userRepo, apiKeyRepo, oauthAccountRepo, cfg.JWTSecret, cfg.JWTExpiry, nil)
	projectService := service.NewProjectService(projectRepo, projectMemberRepo, userRepo, workflowRepo, typeWorkflowRepo, systemSettingRepo, inviteRepo, inboxRepo, watcherRepo, userSettingRepo)
	workflowService := service.NewWorkflowService(workflowRepo)
	slaService := service.NewSLAService(slaRepo, projectRepo, projectMemberRepo, workflowRepo)
	workItemService := service.NewWorkItemService(
		service.WithWorkItemRepos(workItemRepo, workItemEventRepo, commentRepo, relationRepo, attachmentRepo, timeEntryRepo, watcherRepo),
		service.WithProjectContext(projectRepo, projectMemberRepo, workflowRepo, typeWorkflowRepo, queueRepo, milestoneRepo, userRepo),
		service.WithSLA(slaRepo, slaService),
		service.WithStorage(store, cfg.MaxUploadSize),
		service.WithDescriptionRevisions(descriptionRevisionRepo),
		service.WithSourceRepos(workItemSourceRepoRepo, sourceRepoRepo, projectSourceRepoRepo),
		service.WithLabels(labelRepo),
	)
	systemSettingService := service.NewSystemSettingService(systemSettingRepo)
	namespaceService := service.NewNamespaceService(namespaceRepo, namespaceMemberRepo, projectRepo, projectMemberRepo, userRepo, systemSettingRepo, userSettingRepo, inviteRepo)
	sourceRepoService := service.NewSourceRepoService(service.SourceRepoDeps{
		Repos:       sourceRepoRepo,
		Assignments: projectSourceRepoRepo,
		Namespaces:  namespaceRepo,
		NSMembers:   namespaceMemberRepo,
		Projects:    projectRepo,
		Members:     projectMemberRepo,
		Encryptor:   encryptor,
	})

	if cfg.AdminEmail != "" && cfg.AdminPassword != "" {
		if err := authService.SeedAdminUser(ctx, cfg.AdminEmail, cfg.AdminPassword); err != nil {
			log.Fatal().Err(err).Msg("failed to seed admin user")
		}
	}
	if err := workflowService.SeedDefaultWorkflows(ctx); err != nil {
		log.Fatal().Err(err).Msg("failed to seed default workflows")
	}
	if err := projectService.SeedDefaultTypeWorkflows(ctx); err != nil {
		log.Fatal().Err(err).Msg("failed to seed default type workflows")
	}
	if err := projectService.SeedExistingProjectTypeWorkflows(ctx); err != nil {
		log.Fatal().Err(err).Msg("failed to seed existing project type workflows")
	}
	if err := namespaceService.SeedDefaultNamespace(ctx); err != nil {
		log.Fatal().Err(err).Msg("failed to seed default namespace")
	}
	if err := systemSettingService.SeedDefaultLimits(ctx); err != nil {
		log.Fatal().Err(err).Msg("failed to seed default limit settings")
	}
	if err := systemSettingService.SeedDefaultDenyLists(ctx); err != nil {
		log.Fatal().Err(err).Msg("failed to seed default deny lists")
	}

	publisher, natsCleanup := initEventPublisher(cfg.NatsURL)
	defer natsCleanup()
	workItemService.SetPublisher(publisher)
	projectService.SetPublisher(publisher)
	namespaceService.SetPublisher(publisher)
	sourceRepoService.SetPublisher(publisher)
	sourceRepoService.SetLabelOps(labelRepo, workItemService)
	workItemService.SetSLANotifications(slaNotificationRepo)

	embedCache := service.NewFeatureFlagCache(model.SettingFeatureSemanticSearch, 60*time.Second, systemSettingRepo)
	workItemService.SetEmbedCache(embedCache)
	projectService.SetEmbedCache(embedCache)

	actor, err := resolveAdminActor(ctx, userRepo, cfg.AdminEmail)
	if err != nil {
		log.Fatal().Err(err).Msg("failed to resolve admin actor")
	}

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

	runner := devseed.NewRunner(
		devseed.NewNamespacesStage(systemSettingService, namespaceService),
		devseed.NewRepositoriesStage(namespaceService, sourceRepoService),
		devseed.NewProjectsStage(namespaceService, projectService, sourceRepoService, labelService),
		devseed.NewTasksStage(namespaceService, projectService, sourceRepoService, workItemService),
	)

	state, err := runner.Run(ctx, actor, opts)
	if err != nil {
		log.Fatal().Err(err).Msg("dev seed failed")
	}

	repoCount := 0
	for _, repos := range state.ReposByNamespace {
		repoCount += len(repos)
	}
	log.Ctx(ctx).Info().
		Int("namespaces", len(state.Namespaces)).
		Int("repositories", repoCount).
		Int("projects", len(state.Projects)).
		Int("work_items", len(state.WorkItems)).
		Msg("dev seed complete")
}
