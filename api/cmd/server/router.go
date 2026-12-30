package main

import (
	"github.com/go-chi/chi/v5"
	"github.com/rs/zerolog"
	"golang.org/x/time/rate"

	"github.com/aidan-bailey/weaver/internal/config"
	"github.com/aidan-bailey/weaver/internal/handler"
	"github.com/aidan-bailey/weaver/internal/middleware"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/repository"
	"github.com/aidan-bailey/weaver/internal/serverlog"
	"github.com/aidan-bailey/weaver/internal/service"
)

// routerDeps is what the API's routes are built from: main fills it in, and a
// test can build the same router from empty values.
type routerDeps struct {
	cfg         *config.Config
	logger      zerolog.Logger
	activityLog *serverlog.Pipeline
	authService *service.AuthService

	namespaceService  *service.NamespaceService
	projectRepo       *repository.ProjectRepository
	projectMemberRepo *repository.ProjectMemberRepository

	health                *handler.HealthHandler
	metricsHandler        *handler.MetricsHandler
	gitHandler            *handler.GitHandler
	auth                  *handler.AuthHandler
	systemSettings        *handler.SystemSettingHandler
	invites               *handler.InviteHandler
	userSettings          *handler.UserSettingHandler
	pushHandler           *handler.PushHandler
	assistantSkills       *handler.AssistantSkillHandler
	labels                *handler.LabelHandler
	inbox                 *handler.InboxHandler
	agentSessions         *handler.AgentSessionHandler
	agentEnv              *handler.AgentEnvHandler
	pullRequests          *handler.PullRequestHandler
	items                 *handler.WorkItemHandler
	search                *handler.SearchHandler
	memories              *handler.MemoryHandler
	repoCodeHandler       *handler.RepoCodeHandler
	codeGraphHandler      *handler.CodeGraphHandler
	repoSendHandler       *handler.RepoSendHandler
	namespaces            *handler.NamespaceHandler
	serverLogs            *handler.ServerLogHandler
	sourceRepos           *handler.SourceRepoHandler
	loomWorkspaces        *handler.LoomWorkspaceHandler
	githubApp             *handler.GitHubAppHandler
	projects              *handler.ProjectHandler
	globalHandler         *handler.GlobalHandler
	githubCI              *handler.GitHubCIHandler
	workflows             *handler.WorkflowHandler
	queues                *handler.QueueHandler
	teams                 *handler.TeamHandler
	oncall                *handler.OncallHandler
	savedSearches         *handler.SavedSearchHandler
	sla                   *handler.SLAHandler
	escalations           *handler.EscalationHandler
	milestones            *handler.MilestoneHandler
	githubIssues          *handler.GitHubIssueHandler
	stats                 *handler.StatsHandler
	portal                *handler.PortalHandler
	assistantHandler      *handler.AssistantHandler
	assistantAgentHandler *handler.AssistantAgentHandler
	transitionActions     *handler.TransitionActionHandler
	admin                 *handler.AdminHandler
}

// newRouter builds the API's router: every route and the middleware on it.
func newRouter(d routerDeps) chi.Router {
	// Unpacked under the names main gives them, which the routes below use.
	cfg := d.cfg
	logger := d.logger
	activityLog := d.activityLog
	authService := d.authService
	namespaceService := d.namespaceService
	projectRepo := d.projectRepo
	projectMemberRepo := d.projectMemberRepo
	health := d.health
	metricsHandler := d.metricsHandler
	gitHandler := d.gitHandler
	auth := d.auth
	systemSettings := d.systemSettings
	invites := d.invites
	userSettings := d.userSettings
	pushHandler := d.pushHandler
	assistantSkills := d.assistantSkills
	labels := d.labels
	inbox := d.inbox
	agentSessions := d.agentSessions
	agentEnv := d.agentEnv
	pullRequests := d.pullRequests
	items := d.items
	search := d.search
	memories := d.memories
	repoCodeHandler := d.repoCodeHandler
	codeGraphHandler := d.codeGraphHandler
	repoSendHandler := d.repoSendHandler
	namespaces := d.namespaces
	serverLogs := d.serverLogs
	sourceRepos := d.sourceRepos
	loomWorkspaces := d.loomWorkspaces
	githubApp := d.githubApp
	projects := d.projects
	globalHandler := d.globalHandler
	githubCI := d.githubCI
	workflows := d.workflows
	queues := d.queues
	teams := d.teams
	oncall := d.oncall
	savedSearches := d.savedSearches
	sla := d.sla
	escalations := d.escalations
	milestones := d.milestones
	githubIssues := d.githubIssues
	stats := d.stats
	portal := d.portal
	assistantHandler := d.assistantHandler
	assistantAgentHandler := d.assistantAgentHandler
	transitionActions := d.transitionActions
	admin := d.admin

	// Set up router
	r := chi.NewRouter()

	// What an agent user's API key reaches. It looks routes up in r as requests
	// arrive, so it sees every route registered below.
	gate := agentGate(r)

	// Global middleware
	r.Use(middleware.RequestID)
	r.Use(middleware.Logging(logger, activityLog, cfg.TrustedProxies))
	r.Use(middleware.Recovery)
	r.Use(middleware.CORS(cfg.BaseURL))
	r.Use(middleware.SecurityHeaders)
	r.Use(middleware.BodyLimit(handler.DefaultMaxBodySize)) // every route; upload routes raise it with MaxBodySize
	r.Use(middleware.Metrics)

	// Health checks (unauthenticated)
	r.Get("/healthz", health.Healthz)
	r.Get("/readyz", health.Readyz)

	// Prometheus metrics (authenticated via system API key)
	r.With(middleware.Auth(authService, gate)).Get("/metrics", metricsHandler.ServeHTTP)

	// Git smart HTTP (clone, fetch, push), authenticated by GitService with a
	// user API key; outside /api/v1 because git builds the URL itself.
	r.Route("/git/{repoId}/{name}", gitHandler.Routes)

	// API v1 routes
	r.Route("/api/v1", func(r chi.Router) {
		// Public auth routes (rate-limited)
		authLimiter := middleware.RateLimit(rate.Limit(cfg.AuthRateLimit)/60, cfg.AuthRateBurst, cfg.TrustedProxies)
		r.With(authLimiter).Post("/auth/login", auth.Login)
		r.With(authLimiter).Post("/auth/register", auth.Register)
		r.With(authLimiter).Post("/auth/verify-email", auth.VerifyEmail)
		r.With(authLimiter).Post("/auth/forgot-password", auth.ForgotPassword)
		r.With(authLimiter).Post("/auth/reset-password", auth.ResetPassword)
		r.Get("/auth/providers", auth.AuthProviders)
		// Rate-limited: the OAuth URL endpoint creates a signed state token and
		// hits the configured providers per-call. Unlimited invocations could
		// be used to probe provider availability or exhaust state storage.
		r.With(authLimiter).Get("/auth/{provider}", auth.OAuthAuth)
		r.With(authLimiter).Post("/auth/{provider}/callback", auth.OAuthCallback)

		// Public settings (unauthenticated)
		r.Get("/settings/public", systemSettings.GetPublic)

		// Public invite info (unauthenticated) — resolves project or namespace invites.
		// Rate-limited to prevent enumeration of valid invite codes.
		r.With(authLimiter).Get("/invites/{code}", invites.GetInviteInfo)

		// Public avatar serving (loaded by <img> tags which can't send JWT)
		r.Get("/users/{userId}/avatar", auth.GetUserAvatar)

		// Authenticated routes
		r.Group(func(r chi.Router) {
			r.Use(middleware.Auth(authService, gate))

			r.Post("/auth/refresh", auth.Refresh)
			r.Post("/auth/logout", auth.Logout)
			r.Get("/auth/me", auth.Me)
			r.Post("/auth/change-password", auth.ChangePassword)

			// User profile
			r.Patch("/user/profile", auth.UpdateProfile)
			r.With(middleware.MaxBodySize(handler.AvatarMaxBodySize)).Post("/user/avatar", auth.UploadAvatar)
			r.Delete("/user/avatar", auth.DeleteAvatar)

			// API key management
			r.Get("/user/api-keys", auth.ListAPIKeys)
			r.Post("/user/api-keys", auth.CreateAPIKey)
			r.Patch("/user/api-keys/{keyId}", auth.RenameAPIKey)
			r.Delete("/user/api-keys/{keyId}", auth.DeleteAPIKey)

			// Connected OAuth accounts
			r.Get("/user/connected-accounts", auth.ListConnectedAccounts)
			r.Delete("/user/connected-accounts/{accountId}", auth.UnlinkConnectedAccount)

			// Global user preferences
			r.Route("/user/preferences", func(r chi.Router) {
				r.Get("/", userSettings.ListGlobal)
				r.Route("/{key}", func(r chi.Router) {
					r.Get("/", userSettings.GetGlobal)
					r.Put("/", userSettings.SetGlobal)
					r.Delete("/", userSettings.DeleteGlobal)
				})
			})

			// Web Push: this device's subscription and a test notification
			r.Route("/user/push", func(r chi.Router) {
				r.Get("/", pushHandler.Config)
				r.Post("/subscriptions", pushHandler.Subscribe)
				r.Delete("/subscriptions", pushHandler.Unsubscribe)
				r.Post("/test", pushHandler.Test)
			})

			// Assistant skills: the caller's personal collection, and every
			// skill by ID (the service hides what the caller can't read).
			r.Route("/user/"+handler.PathAssistantSkills, assistantSkills.ScopeRoutes(model.AssistantSkillScopeUser))
			r.Route("/"+handler.PathAssistantSkills, assistantSkills.Routes)

			// Labels: every label by ID (the service hides what the caller can't manage).
			r.Route("/"+handler.PathLabels, labels.Routes)

			// User inbox
			r.Route("/user/inbox", func(r chi.Router) {
				r.Get("/", inbox.List)
				r.Post("/", inbox.Add)
				r.Get("/count", inbox.Count)
				r.Delete("/completed", inbox.ClearCompleted)
				r.Route("/{inboxItemId}", func(r chi.Router) {
					r.Delete("/", inbox.Remove)
					r.Patch("/", inbox.Reorder)
				})
			})

			// User's agent sessions (the Agents dock) and the ones waiting on them (Feed)
			r.Get("/user/agent-sessions", agentSessions.ListMine)
			r.Get("/user/agent-sessions/needs-you", agentSessions.ListNeedsYou)
			// The running session's own picked environment variables (its bot API key)
			r.Get("/user/"+handler.PathAgentEnv, agentEnv.Session)
			r.Post("/user/"+handler.PathAgentPullRequest, pullRequests.OpenForAgentSession)

			// User watchlist
			r.Get("/user/watchlist", items.ListWatchedItemIDs)

			// User search (scoped to co-project members)
			r.Get("/users", auth.SearchUsers)
			r.Get("/users/search", auth.SearchUsersDeprecated) // deprecated — use /users

			// Accept invite (authenticated) — resolves project or namespace invites
			r.Post("/invites/{code}/accept", invites.AcceptInvite)

			// Semantic search
			r.Get("/search", search.Search)

			// Search the memories of every repository the caller can read.
			r.Get("/"+handler.PathMemories+"/search", memories.Search)

			// Repository code, read from Weaver's copies, and repository memories.
			// Visibility spans a namespace and its projects, so the services
			// check it, not middleware.Namespace.
			r.Route("/"+handler.PathRepositories+"/{repoId}", func(r chi.Router) {
				r.Get("/branches", repoCodeHandler.Branches)
				r.Get("/tree", repoCodeHandler.Tree)
				r.Get("/file", repoCodeHandler.File)
				r.Get("/compare", repoCodeHandler.Compare)
				r.Get("/search", repoCodeHandler.Search)
				r.Get("/symbols", repoCodeHandler.Symbols)
				r.Get("/symbols/find", repoCodeHandler.FindSymbols)
				r.Get("/symbols/references", repoCodeHandler.SymbolReferences)
				r.Get("/graph", codeGraphHandler.Outline)
				r.Get("/graph/group", codeGraphHandler.Group)
				r.Get("/graph/search", codeGraphHandler.Search)
				r.Get("/graph/paths", codeGraphHandler.Paths)
				r.Get("/graph/node", codeGraphHandler.Node)
				r.Get("/send", repoSendHandler.State)
				r.Post("/send", repoSendHandler.Send)
				r.Route("/"+handler.PathMemories, func(r chi.Router) {
					r.Get("/", memories.List)
					r.Get("/file", memories.GetFile)
					r.Put("/file", memories.PutFile)
					r.Delete("/file", memories.DeleteFile)
					r.Get("/versions", memories.ListVersions)
					r.Get("/versions/{versionId}", memories.GetVersion)
					r.Get("/facts", memories.Facts)
					r.Get("/graph", memories.Graph)
					r.Post("/facts/retry", memories.RetryFacts)
					r.Get("/proposals", memories.Proposals)
					r.Post("/proposals/{proposalId}/accept", memories.AcceptProposal)
					r.Post("/proposals/{proposalId}/reject", memories.RejectProposal)
					r.Post("/proposals/{proposalId}/regenerate", memories.RegenerateProposal)
				})
			})

			// Namespaces
			r.Route("/namespaces", func(r chi.Router) {
				r.Get("/", namespaces.List)
				r.Post("/", namespaces.Create)
				r.Route("/{slug}", func(r chi.Router) {
					r.Get("/", namespaces.Get)
					r.Patch("/", namespaces.Update)
					r.Delete("/", namespaces.Delete)
					r.Route("/"+handler.PathAssistantSkills, assistantSkills.ScopeRoutes(model.AssistantSkillScopeNamespace))
					r.Route("/"+handler.PathLabels, labels.ScopeRoutes(model.LabelScopeNamespace))
					r.Route("/"+handler.PathAgentEnv, agentEnv.ScopeRoutes(model.AgentEnvScopeNamespace))
					r.Route("/"+handler.PathLogs, func(r chi.Router) {
						r.Get("/", serverLogs.ListNamespace)
						r.Get("/{logId}", serverLogs.GetNamespace)
					})
					r.Route("/members", func(r chi.Router) {
						r.Get("/", namespaces.ListMembers)
						r.Post("/", namespaces.AddMember)
						r.Put("/{userId}", namespaces.UpdateMemberRole)
						r.Delete("/{userId}", namespaces.RemoveMember)
					})
					r.Route("/invites", func(r chi.Router) {
						r.Get("/", namespaces.ListInvites)
						r.Post("/", namespaces.CreateInvite)
						r.Delete("/{inviteId}", namespaces.DeleteInvite)
					})
					r.Route("/"+handler.PathRepositories, func(r chi.Router) {
						r.Get("/", sourceRepos.ListNamespace)
						r.Post("/", sourceRepos.CreateNamespace)
						r.Route("/{repoId}", func(r chi.Router) {
							r.Get("/", sourceRepos.GetNamespace)
							r.Patch("/", sourceRepos.UpdateNamespace)
							r.Delete("/", sourceRepos.DeleteNamespace)
							r.Post("/sync", sourceRepos.SyncNamespace)
							r.Get("/loom", loomWorkspaces.State)
							r.Post("/loom/setup", loomWorkspaces.Setup)
							r.Put("/loom/origin", loomWorkspaces.MoveOrigin)
							r.Route("/"+handler.PathLabels, labels.ScopeRoutes(model.LabelScopeRepository))
							r.Route("/"+handler.PathAgentEnv, agentEnv.ScopeRoutes(model.AgentEnvScopeRepository))
							r.Route("/"+handler.PathAgentEnvDefaults, agentEnv.DefaultsRoutes)
						})
					})
					r.Get("/loom/workspaces", agentSessions.LoomWorkspaces)
					r.Route("/github-installations", func(r chi.Router) {
						r.Get("/", githubApp.ListNamespaceInstallations)
						r.Get("/{installationId}/repositories", githubApp.ListInstallationRepos)
					})
					r.Post("/projects/{projectKey}/migrate", namespaces.MigrateProject)
				})
			})

			// Projects (cross-namespace, no namespace middleware — returns all projects)
			r.Get("/"+handler.PathProjects, projects.List)

			// Work items across every project the caller can see
			r.Get("/"+handler.PathItems, globalHandler.Items)

			// Milestones across every project the caller can see
			r.Get("/"+handler.PathMilestones, globalHandler.Milestones)

			// Repositories across the caller's namespace catalogs and projects
			r.Get("/"+handler.PathRepositories, globalHandler.Repositories)

			// CI runs of the GitHub repositories in the caller's scope
			r.Get("/"+handler.PathCIRuns, githubCI.List)
			r.Get("/"+handler.PathCIRuns+"/summary", githubCI.Summary)
			r.Post("/"+handler.PathCIRuns+"/sync", githubCI.Sync)
			r.Get("/"+handler.PathCIRuns+"/{repoId}/{runId}", githubCI.Get)

			// Active agent sessions across every project the caller can see
			r.Get("/"+handler.PathAgentSessions, globalHandler.AgentSessions)
			r.Get("/"+handler.PathAgentSessions+"/accounts", globalHandler.AgentAccounts)

			// Projects (namespace-scoped)
			r.Route("/{namespace}/"+handler.PathProjects, func(r chi.Router) {
				r.Use(middleware.Namespace(namespaceService))
				r.Get("/", projects.List)
				r.Post("/", projects.Create)
				r.Route("/{projectKey}", func(r chi.Router) {
					// User settings (e.g. notifications preferences) must be accessible
					// to every project member, including users with the customer role,
					// so they are registered outside the ExcludeCustomer group below.
					r.Route("/"+handler.PathUserSettings, func(r chi.Router) {
						r.Get("/", userSettings.List)
						r.Route("/{key}", func(r chi.Router) {
							r.Get("/", userSettings.Get)
							r.Put("/", userSettings.Set)
							r.Delete("/", userSettings.Delete)
						})
					})

					// All other project-scoped routes exclude customer role users.
					r.Group(func(r chi.Router) {
						r.Use(middleware.ExcludeCustomer(projectRepo, projectMemberRepo))
						r.Get("/", projects.Get)
						r.Patch("/", projects.Update)
						r.Delete("/", projects.Delete)
						r.Route("/"+handler.PathAssistantSkills, assistantSkills.ScopeRoutes(model.AssistantSkillScopeProject))
						r.Route("/"+handler.PathLabels, labels.ScopeRoutes(model.LabelScopeProject))
						r.Route("/"+handler.PathAgentEnv, agentEnv.ScopeRoutes(model.AgentEnvScopeProject))
						r.Route("/"+handler.PathMembers, func(r chi.Router) {
							r.Get("/", projects.ListMembers)
							r.Post("/", projects.AddMember)
							r.Patch("/{userId}", projects.UpdateMemberRole)
							r.Delete("/{userId}", projects.RemoveMember)
						})
						r.Route("/"+handler.PathInvites, func(r chi.Router) {
							r.Get("/", projects.ListInvites)
							r.Post("/", projects.CreateInvite)
							r.Delete("/{inviteId}", projects.DeleteInvite)
						})
						r.Route("/"+handler.PathTypeWorkflows, func(r chi.Router) {
							r.Get("/", projects.ListTypeWorkflows)
							r.Put("/{type}", projects.UpdateTypeWorkflow)
						})
						r.Route("/"+handler.PathWorkflows, func(r chi.Router) {
							r.Get("/", workflows.ListProjectWorkflows)
							r.Get("/statuses", workflows.ListAvailableStatuses)
							r.Post("/", workflows.CreateProjectWorkflow)
							r.Route("/{workflowId}", func(r chi.Router) {
								r.Get("/", workflows.GetProjectWorkflow)
								r.Patch("/", workflows.UpdateProjectWorkflow)
								r.Delete("/", workflows.DeleteProjectWorkflow)
							})
						})
						r.Route("/"+handler.PathQueues, func(r chi.Router) {
							r.Get("/", queues.List)
							r.Post("/", queues.Create)
							r.Route("/{queueId}", func(r chi.Router) {
								r.Get("/", queues.Get)
								r.Patch("/", queues.Update)
								r.Delete("/", queues.Delete)
								r.Route("/categories", func(r chi.Router) {
									r.Get("/", queues.ListCategories)
									r.Post("/", queues.CreateCategory)
									r.Route("/{categoryId}", func(r chi.Router) {
										r.Patch("/", queues.UpdateCategory)
										r.Delete("/", queues.DeleteCategory)
									})
								})
								r.Route("/teams", func(r chi.Router) {
									r.Get("/", queues.ListQueueTeams)
									r.Post("/", queues.AssignQueueTeam)
									r.Delete("/{teamId}", queues.UnassignQueueTeam)
								})
							})
						})
						r.Route("/"+handler.PathTeams, func(r chi.Router) {
							r.Get("/", teams.List)
							r.Post("/", teams.Create)
							r.Route("/{teamId}", func(r chi.Router) {
								r.Get("/", teams.Get)
								r.Patch("/", teams.Update)
								r.Delete("/", teams.Delete)
								r.Route("/members", func(r chi.Router) {
									r.Get("/", teams.ListMembers)
									r.Post("/", teams.AddMember)
									r.Delete("/{userId}", teams.RemoveMember)
								})
								r.Route("/"+handler.PathOncall, func(r chi.Router) {
									r.Get("/", oncall.Get)
									r.Post("/", oncall.Create)
									r.Patch("/", oncall.Update)
									r.Delete("/", oncall.Delete)
									r.Get("/history", oncall.ListHistory)
									r.Route("/overrides", func(r chi.Router) {
										r.Post("/", oncall.CreateOverride)
										r.Get("/", oncall.ListOverrides)
										r.Route("/{overrideId}", func(r chi.Router) {
											r.Patch("/", oncall.UpdateOverride)
											r.Delete("/", oncall.DeleteOverride)
										})
									})
								})
							})
						})
						r.Route("/"+handler.PathSavedSearches, func(r chi.Router) {
							r.Get("/", savedSearches.List)
							r.Post("/", savedSearches.Create)
							r.Route("/{searchId}", func(r chi.Router) {
								r.Patch("/", savedSearches.Update)
								r.Delete("/", savedSearches.Delete)
							})
						})
						r.Route("/"+handler.PathSLATargets, func(r chi.Router) {
							r.Get("/", sla.List)
							r.Put("/", sla.BulkUpsert)
							r.Delete("/{targetId}", sla.Delete)
						})
						r.Route("/"+handler.PathEscalationLists, func(r chi.Router) {
							r.Get("/", escalations.List)
							r.Post("/", escalations.Create)
							r.Get("/mappings", escalations.ListMappings)
							r.Put("/mappings/{type}", escalations.UpdateMapping)
							r.Delete("/mappings/{type}", escalations.DeleteMapping)
							r.Route("/{listId}", func(r chi.Router) {
								r.Get("/", escalations.Get)
								r.Put("/", escalations.Update)
								r.Delete("/", escalations.Delete)
							})
						})
						r.Route("/"+handler.PathMilestones, func(r chi.Router) {
							r.Get("/", milestones.List)
							r.Post("/", milestones.Create)
							r.Route("/{milestoneId}", func(r chi.Router) {
								r.Get("/", milestones.Get)
								r.Patch("/", milestones.Update)
								r.Delete("/", milestones.Delete)
								r.Get("/stats", milestones.Stats)
							})
						})
						r.Route("/"+handler.PathRepositories, func(r chi.Router) {
							r.Get("/", sourceRepos.ListProject)
							r.Get("/available", sourceRepos.ListAvailableProject)
							r.Post("/", sourceRepos.AssignProject)
							r.Delete("/{repoId}", sourceRepos.UnassignProject)
						})
						r.Put("/home-repository", sourceRepos.SetProjectHome)
						r.Route("/"+handler.PathIssues, func(r chi.Router) {
							r.Get("/", githubIssues.List)
							r.Get("/summary", githubIssues.Summary)
							r.Get("/filters", githubIssues.Filters)
							r.Post("/sync", githubIssues.Sync)
							r.Get("/{repoId}/{number}", githubIssues.Get)
						})
						r.Route("/"+handler.PathPullRequests, func(r chi.Router) {
							r.Get("/", pullRequests.List)
							r.Post("/", pullRequests.Open)
							r.Route("/{repoId}/{number}", func(r chi.Router) {
								r.Get("/", pullRequests.Get)
								r.Patch("/", pullRequests.Update)
								r.Post("/close", pullRequests.Close)
								r.Post("/reopen", pullRequests.Reopen)
								r.Post("/merge", pullRequests.Merge)
								r.Post("/github/retry", pullRequests.RetryGitHub)
								r.Get("/events", pullRequests.Events)
								r.Get("/comments", pullRequests.ListComments)
								r.Post("/comments", pullRequests.CreateComment)
								r.Patch("/comments/{commentId}", pullRequests.UpdateComment)
								r.Delete("/comments/{commentId}", pullRequests.DeleteComment)
								r.Get("/compare", pullRequests.Compare)
								r.Post("/items", pullRequests.LinkItem)
								r.Delete("/items/{itemNumber}", pullRequests.UnlinkItem)
							})
						})
						r.Get("/"+handler.PathAgentSessions, agentSessions.ListProject)
						r.Get("/"+handler.PathAgentSessions+"/active", agentSessions.ListActive)
						r.Route("/"+handler.PathStats, func(r chi.Router) {
							r.Get("/timeline", stats.Timeline)
						})
						r.Route("/"+handler.PathItems, func(r chi.Router) {
							r.Get("/", items.List)
							r.Post("/", items.Create)
							r.Route("/{itemNumber}", func(r chi.Router) {
								r.Get("/", items.Get)
								r.Patch("/", items.Update)
								r.Delete("/", items.Delete)
								r.Get("/"+handler.PathLabels, labels.ListForItem)
								r.Post("/"+handler.PathLabels, items.ChangeLabels)
								r.Get("/"+handler.PathPullRequests, pullRequests.ListForItem)
								r.Get("/"+handler.PathPullRequests+"/sessions", pullRequests.OpenableSessions)
								r.Route("/"+handler.PathComments, func(r chi.Router) {
									r.Get("/", items.ListComments)
									r.Post("/", items.CreateComment)
									r.Patch("/{commentId}", items.UpdateComment)
									r.Delete("/{commentId}", items.DeleteComment)
								})
								r.Route("/"+handler.PathDescriptionRevisions, func(r chi.Router) {
									r.Get("/", items.ListDescriptionRevisions)
									r.Get("/{revId}", items.GetDescriptionRevision)
								})
								r.Post("/"+handler.PathSplit, items.Split)
								r.Route("/"+handler.PathRelations, func(r chi.Router) {
									r.Get("/", items.ListRelations)
									r.Post("/", items.CreateRelation)
									r.Delete("/{relationId}", items.DeleteRelation)
								})
								r.Route("/"+handler.PathFindings, func(r chi.Router) {
									r.Get("/", items.ListFindings)
									r.Post("/{findingId}/dismiss", items.DismissFinding)
									r.Post("/{findingId}/restore", items.RestoreFinding)
								})
								r.Get("/"+handler.PathBlockers, items.ListBlockers)
								r.Route("/"+handler.PathSubItems, func(r chi.Router) {
									r.Get("/", items.ListSubItems)
									r.Post("/", items.AddSubItem)
									r.Post("/from-checkbox", items.CreateSubItemFromCheckbox)
									r.Patch("/reorder", items.ReorderSubItems)
									r.Delete("/{childId}", items.UnlinkSubItem)
								})
								r.Route("/"+handler.PathRepositories, func(r chi.Router) {
									r.Get("/", items.ListRepositories)
									r.Post("/", items.LinkRepository)
									r.Delete("/{repoId}", items.UnlinkRepository)
								})
								r.Route("/"+handler.PathIssues, func(r chi.Router) {
									r.Get("/", items.ListGitHubIssues)
									r.Post("/", items.LinkGitHubIssue)
									r.Delete("/{repoId}/{number}", items.UnlinkGitHubIssue)
								})
								r.Route("/"+handler.PathAttachments, func(r chi.Router) {
									r.Get("/", items.ListAttachments)
									r.With(middleware.MaxBodySize(handler.UploadMaxBodySize(cfg.MaxUploadSize))).Post("/", items.UploadAttachment)
									r.Get("/{attachmentId}", items.DownloadAttachment)
									r.Patch("/{attachmentId}", items.UpdateAttachmentComment)
									r.Delete("/{attachmentId}", items.DeleteAttachment)
								})
								r.Route("/"+handler.PathTimeEntries, func(r chi.Router) {
									r.Get("/", items.ListTimeEntries)
									r.Post("/", items.CreateTimeEntry)
									r.Patch("/{timeEntryId}", items.UpdateTimeEntry)
									r.Delete("/{timeEntryId}", items.DeleteTimeEntry)
								})
								r.Route("/"+handler.PathWatchers, func(r chi.Router) {
									r.Get("/", items.ListWatchers)
									r.Post("/", items.AddWatcher)
									r.Delete("/{userId}", items.RemoveWatcher)
								})
								r.Route("/"+handler.PathAgentSession, func(r chi.Router) {
									r.Get("/", agentSessions.Get)
									r.Post("/", agentSessions.Start)
									r.Get("/turns", agentSessions.Turns)
									r.Get("/stream", agentSessions.Stream)
									r.Get("/mockup", agentSessions.Mockup)
									r.Get("/diff", agentSessions.Diff)
									r.Get("/document", agentSessions.Document)
									r.Get("/jobs/{job}/log", agentSessions.JobLog)
									r.Post("/land", agentSessions.Land)
									r.Post("/push", agentSessions.Push)
									r.Get("/launch-options", agentSessions.LaunchOptions)
									r.Post("/send", agentSessions.Send)
									r.Post("/asks/{ask}/answer", agentSessions.Answer)
									r.Post("/close", agentSessions.Close)
									r.Post("/close/copy-now", agentSessions.CopyNow)
									r.Post("/close/skip-wrap-up", agentSessions.SkipWrapUp)
									r.Get("/archives", agentSessions.ListArchives)
									r.Get("/archives/{sessionId}/chats/{chatId}", agentSessions.ArchivedChat)
									r.Get("/archives/{sessionId}/zip", agentSessions.ArchiveZip)
									r.Get("/documents", agentSessions.ListDocuments)
									r.Get("/documents/{documentId}", agentSessions.StoredDocument)
								})
								r.Post("/watch", items.ToggleWatch)
								r.Get("/"+handler.PathEvents, items.ListEvents)
							})
						})
					})
				})
			})

			// Portal routes (customer-facing)
			r.Route("/portal/{namespace}/projects/{projectKey}", func(r chi.Router) {
				r.Get("/queues", portal.ListQueues)
				r.Route("/tickets", func(r chi.Router) {
					r.Post("/", portal.CreateTicket)
					r.Get("/", portal.ListTickets)
					r.Route("/{itemNumber}", func(r chi.Router) {
						r.Get("/", portal.GetTicket)
						r.Patch("/", portal.UpdateTicket)
						r.Get("/comments", portal.ListComments)
						r.Post("/comments", portal.AddComment)
						r.Get("/events", portal.ListEvents)
						r.Route("/attachments", func(r chi.Router) {
							r.Get("/", portal.ListAttachments)
							r.With(middleware.MaxBodySize(handler.UploadMaxBodySize(cfg.MaxUploadSize))).Post("/", portal.UploadAttachment)
							r.Get("/{attachmentId}", portal.DownloadAttachment)
							r.Patch("/{attachmentId}", portal.UpdateAttachmentComment)
							r.Delete("/{attachmentId}", portal.DeleteAttachment)
						})
					})
				})
			})

			// AI assistant panel (system admins only)
			r.Route("/"+handler.PathAssistant, func(r chi.Router) {
				r.Use(middleware.RequireAdmin)
				r.With(middleware.MaxBodySize(handler.AssistantScreenMaxBody)).Post("/screens", assistantHandler.ShowScreen)
				assistantHandler.Routes(r)
			})

			// Admin routes (requires admin role)
			r.Route("/admin", func(r chi.Router) {
				r.Use(middleware.RequireAdmin)
				r.Route("/"+handler.PathAssistantSkills, assistantSkills.ScopeRoutes(model.AssistantSkillScopeGlobal))
				r.Route("/"+handler.PathAssistantAgents, assistantAgentHandler.Routes)
				r.Route("/"+handler.PathLabels, labels.ScopeRoutes(model.LabelScopeGlobal))
				r.Get("/loom", agentSessions.AdminStatus)
				r.Route("/"+handler.PathLogs, func(r chi.Router) {
					r.Get("/", serverLogs.ListSystem)
					r.Get("/stats", serverLogs.Stats)
					r.Get("/{logId}", serverLogs.GetSystem)
				})
				r.Route("/item-checks", func(r chi.Router) {
					r.Get("/", systemSettings.GetItemChecks)
					r.Post("/recheck", systemSettings.RecheckItemChecks)
				})
				r.Post("/repositories/{repoId}/"+handler.PathMemories+"/rebuild", memories.RebuildFacts)
				r.Route("/api-keys", func(r chi.Router) {
					r.Get("/", auth.ListSystemAPIKeys)
					r.Post("/", auth.CreateSystemAPIKey)
					r.Patch("/{keyId}", auth.RenameSystemAPIKey)
					r.Delete("/{keyId}", auth.DeleteSystemAPIKey)
				})
				r.Route("/github-app", func(r chi.Router) {
					r.Get("/", githubApp.AdminGet)
					r.Post("/installations/reconcile", githubApp.AdminReconcile)
					r.Put("/installations/{installationId}/namespaces/{slug}", githubApp.AdminGrant)
					r.Delete("/installations/{installationId}/namespaces/{slug}", githubApp.AdminRevoke)
				})
				r.Route("/workflows", func(r chi.Router) {
					r.Get("/", workflows.List)
					r.Get("/statuses", workflows.ListSystemStatuses)
					r.Get("/transition-action-options", transitionActions.Options)
					r.Post("/", workflows.Create)
					r.Route("/{workflowId}", func(r chi.Router) {
						r.Get("/", workflows.Get)
						r.Route("/transitions", func(r chi.Router) {
							r.Get("/", workflows.ListTransitions)
							r.Route("/{transitionId}/"+handler.PathTransitionActions, transitionActions.Routes)
						})
						r.Patch("/", workflows.Update)
						r.Delete("/", workflows.Delete)
					})
				})
				r.Route("/users", func(r chi.Router) {
					r.Get("/", admin.ListUsers)
					r.Post("/", admin.CreateUser)
					r.Route("/{userId}", func(r chi.Router) {
						r.Patch("/", admin.UpdateUser)
						r.Post("/reset-password", admin.ResetUserPassword)
						r.Route("/projects", func(r chi.Router) {
							r.Get("/", admin.ListUserProjects)
							r.Post("/", admin.AddUserToProject)
							r.Patch("/{projectId}", admin.UpdateUserProjectRole)
							r.Delete("/{projectId}", admin.RemoveUserFromProject)
						})
					})
				})
				r.Get("/stats", admin.GetStats)
				r.Get("/projects", admin.ListAllProjects)
				r.Get("/namespaces", admin.ListAllNamespaces)
				r.Route("/settings", func(r chi.Router) {
					r.Get("/", systemSettings.List)
					r.Route("/smtp_config", func(r chi.Router) {
						r.Get("/", systemSettings.GetSMTP)
						r.Put("/", systemSettings.SetSMTP)
						r.Post("/test", systemSettings.TestSMTP)
					})
					r.Route("/github_issue_sync", func(r chi.Router) {
						r.Get("/", systemSettings.GetIssueSync)
						r.Put("/", systemSettings.SetIssueSync)
						r.Delete("/", systemSettings.ResetIssueSync)
					})
					r.Route("/github_ci_sync", func(r chi.Router) {
						r.Get("/", systemSettings.GetCISync)
						r.Put("/", systemSettings.SetCISync)
						r.Delete("/", systemSettings.ResetCISync)
					})
					r.Route("/server_log_retention", func(r chi.Router) {
						r.Get("/", systemSettings.GetServerLogRetention)
						r.Put("/", systemSettings.SetServerLogRetention)
						r.Delete("/", systemSettings.ResetServerLogRetention)
					})
					r.Route("/model_provider", func(r chi.Router) {
						r.Get("/", systemSettings.GetModelProvider)
						r.Put("/", systemSettings.SetModelProvider)
						r.Delete("/", systemSettings.DeleteModelProvider)
					})
					r.Route("/oauth_config/{provider}", func(r chi.Router) {
						r.Get("/", systemSettings.GetOAuthConfig)
						r.Put("/", systemSettings.SetOAuthConfig)
					})
					r.Route("/{key}", func(r chi.Router) {
						r.Get("/", systemSettings.Get)
						r.Put("/", systemSettings.Set)
						r.Delete("/", systemSettings.Delete)
					})
				})
			})
		})
	})

	return r
}
