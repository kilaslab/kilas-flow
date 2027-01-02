package api

import (
	"context"
	"net/http"
	"os"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/go-chi/chi/v5"

	"github.com/kilaslab/kilas-flow/internal/api/handlers"
	"github.com/kilaslab/kilas-flow/internal/api/middleware"
	"github.com/kilaslab/kilas-flow/internal/chatwidget"
	"github.com/kilaslab/kilas-flow/internal/mcp"
	"github.com/kilaslab/kilas-flow/internal/mcpoauth"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/web"
	"github.com/kilaslab/kilas-flow/internal/webhook"
)

// registerRoutes mounts every route kilasflow serves.
//
// Ordering matters: the SPA claims "/*" and must be registered last, or it
// would shadow the API. New milestones add their operations to the v1 group.
func registerRoutes(router *chi.Mux, api huma.API, deps Deps) {
	// Version the operations without versioning the spec endpoints, so the
	// document stays at a stable /api/openapi.json across API versions.
	v1 := huma.NewGroup(api, APIPrefix)

	answersAgents := deps.Config.MCP.Enabled && deps.Agents != nil
	system := handlers.NewSystem(deps.Version, deps.DB).WithSignIn(deps.SignIn).WithAgents(answersAgents).WithApps(deps.Apps != nil)
	// The guard is the point: a nil *datastore.Engine stored in the reporter
	// interface would be a non-nil interface, so an unconditional WithFleet
	// would call FleetStatus through a nil pointer and answer 503 on every
	// instance that has no row store.
	if deps.Datastores != nil {
		system = system.WithFleet(deps.Datastores)
	}
	system.Register(v1)
	handlers.NewUpdates(deps.Updates, deps.Tenants, deps.Home).Register(v1)
	handlers.NewAuth(deps.AuthStore, deps.AuthIssuer, deps.Executions, deps.Tenants).
		WithCookies(sessionCookies(deps.Config)).
		WithSetup(deps.Owners, deps.SignIn, deps.Config.Server, deps.Config.Auth.BootstrapTenant).Register(v1)
	handlers.NewConnectedApps(deps.Apps, deps.AppGrants, deps.AuthStore, deps.Tenants, deps.Config.Server.PublicURL).Register(v1)
	// The operator surface is registered beside the identity endpoints because
	// it is the same boundary: it mints the tenants and accounts every other
	// route is then scoped to. It is not a tenant-scoped handler — it takes the
	// API prefix instead of a TenantResolver, because a resolver would answer
	// "which tenant is this request for" when the whole point of these
	// operations is that the operator names a different one.
	handlers.NewAdmin(deps.AuthStore, APIPrefix).WithTenantPurger(deps.TenantPurger).
		WithTenantSettings(deps.TenantSettings).Register(v1)
	handlers.NewNodeTypes(deps.NodeRegistry).
		WithOptionLoading(deps.Tenants, deps.OptionLoader, deps.CredentialResolverFor).
		WithAvailability(deps.NodeAvailability).Register(v1)
	workflows := handlers.NewWorkflows(deps.Workflows, deps.Executions, deps.NodeRegistry, deps.Tenants, deps.ExecutionController).
		WithTriggers(deps.TriggerCoordinator).WithActivationAdvisor(deps.ActivationAdvisor).WithSessionMemory(deps.SessionMemory).WithIdempotency(deps.Idempotency).
		WithEndpointAddress(deps.EndpointAddress).
		WithCredentials(deps.Credentials).WithCodeChecker(deps.CodeChecker).WithRateLimiter(deps.RateLimiter).
		WithTriggerStatus(deps.TriggerStatus, deps.Config.Execution.MaxConsumersPerTenant).
		WithWebhookListens(deps.WebhookListens, deps.CanListen)
	workflows.Register(v1)
	handlers.NewStaging(workflows, deps.Datastores, deps.Variables).Register(v1)
	handlers.NewExecutions(deps.ExecutionController, deps.Executions, deps.Events, deps.Tenants, deps.NodeRegistry).
		WithWorkflowVersions(deps.Workflows).WithCredentials(deps.Credentials).WithRateLimiter(deps.RateLimiter).
		WithBinaries(deps.Binaries).Register(v1)
	credentials := handlers.NewCredentials(deps.Credentials, deps.Tenants).
		WithHTTPPolicy(credentialTestPolicy(deps)).
		WithDatabaseGuard(deps.DatabaseGuard).
		WithTestTimeout(deps.Config.Credential.TestTimeout)
	googleSecret := ""
	if env := strings.TrimSpace(deps.Config.Google.ClientSecretEnv); env != "" {
		googleSecret = strings.TrimSpace(os.Getenv(env))
	}
	credentials.WithOAuth(
		deps.OAuthSigningKey,
		deps.Config.Server.PublicURL,
		deps.Config.Google.ClientID,
		googleSecret,
		deps.OAuthTokenURL,
		deps.OAuthHTTP,
	).WithOAuthIdentityURL(deps.OAuthIdentityURL).WithMicrosoftTokenURL(deps.MicrosoftTokenURL).WithMicrosoftIdentityURL(deps.MicrosoftIdentityURL).
		WithRedditEndpoints(deps.RedditTokenURL, deps.RedditIdentityURL).
		WithSlackEndpoints(deps.SlackTokenURL, deps.SlackIdentityURL).
		WithSupabaseEndpoints(deps.SupabaseTokenURL, deps.SupabaseIdentityURL)
	if deps.CredentialRepairs != nil {
		credentials.WithRepairs(deps.CredentialRepairs)
	}
	// Used Connect states are recorded in the database, not in this process:
	// any replica may serve a callback, and a replay that landed on another
	// one would find an in-memory record empty. The idempotency table is the
	// replica-safe "this happened once" record the server already keeps.
	if deps.Idempotency != nil {
		credentials.WithOAuthStateLedger(deps.Idempotency)
	}
	credentials.Register(v1)
	handlers.NewSchedules(deps.Schedules, deps.Tenants).WithWorkflows(deps.Workflows).Register(v1)
	handlers.NewVariables(deps.Variables, deps.Tenants).Register(v1)
	handlers.NewOverviews(deps.Overview, deps.Tenants).Register(v1)
	usage := handlers.NewUsage(deps.Usage, deps.Tenants)
	if months, ok := deps.ExecutionController.(handlers.MonthlyRunsReader); ok {
		usage.WithMonthlyRuns(months)
	}
	if deps.AuthStore != nil {
		usage.WithTenants(deps.AuthStore)
	}
	usage.Register(v1)
	handlers.NewNotifications(deps.NotificationLog, deps.Tenants).Register(v1)
	handlers.NewDatastores(deps.Datastores, deps.Tenants).WithIdempotency(deps.Idempotency).WithImportMemory(deps.ImportMemory).Register(v1)
	handlers.NewEmbedSessions(deps.EmbedIssuer, deps.Workflows, deps.Tenants).
		WithDatastores(deps.Datastores).WithCredentials(deps.Credentials).Register(v1)
	handlers.NewInterop(deps.Workflows, deps.NodeRegistry, deps.Tenants).
		WithCredentials(deps.Credentials).WithDatastores(deps.Datastores).WithImportMemory(deps.ImportMemory).
		WithEndpointAddress(deps.EndpointAddress).Register(v1)
	var endpointStore repository.EndpointRepository
	if store, ok := deps.Workflows.(repository.EndpointRepository); ok {
		endpointStore = store
	}
	var hostStore repository.EndpointHostRepository
	if store, ok := deps.Workflows.(repository.EndpointHostRepository); ok {
		hostStore = store
	}
	endpointsAPI := handlers.NewEndpoints(endpointStore, deps.Tenants).WithRequests(deps.EndpointRequests).
		WithAddress(deps.EndpointAddress).WithHosts(hostStore, handlers.HostPolicy{
		Off: !deps.Config.Endpoints.WorkspaceHosts, Home: deps.HomeTenant, Exempt: deps.HostExempt, DNS: deps.HostDNS,
	})
	endpointsAPI.Register(v1)
	// The workspace's own reference page: HTML, so it is a plain route rather
	// than an operation, behind the same sign-in and scopes as the document.
	router.Get(APIPrefix+"/endpoints/docs", endpointsAPI.DocsPage)
	handlers.NewEndpointKeys(deps.EndpointKeys, deps.Tenants).Register(v1)
	// The host → workflow path. Registered beside the interop surface because
	// it answers the same question from the other side: how work that starts
	// outside this installation reaches the workflows that serve it.
	handlers.NewEvents(deps.HostEvents, deps.Tenants).
		WithIdempotency(deps.Idempotency).WithRateLimiter(deps.RateLimiter).Register(v1)

	// The same path from the host's own agent: a workflow as one of its tools.
	handlers.NewTools(deps.Tools, deps.Tenants).
		WithIdempotency(deps.Idempotency).WithRateLimiter(deps.RateLimiter).Register(v1)

	// Self-hosted API reference. Huma's own docs endpoint is disabled in
	// openAPIConfig because it loads Scalar from a CDN.
	router.Handle(DocsPath, docsHandler("KilasFlow API"))

	// The webhook prefix is answered explicitly rather than falling through to
	// the SPA, which would hand an API client an HTML page.
	webhookHandler := deps.Webhook
	if webhookHandler == nil {
		webhookHandler = notImplemented("Webhook triggers are not configured on this instance.")
	}
	router.Handle(WebhookPrefix, webhookHandler)
	router.Handle(WebhookPrefix+"/*", webhookHandler)

	// Tenant API endpoints, answered explicitly for the same reason: a caller
	// of an API must never be handed the SPA's HTML.
	endpointHandler := deps.Endpoints
	if endpointHandler == nil {
		endpointHandler = notImplemented("API endpoints are not configured on this instance.")
	}
	router.Handle(handlers.EndpointPrefix, endpointHandler)
	router.Handle(handlers.EndpointPrefix+"/*", endpointHandler)

	// The resume prefix answers the same way: per-execution resume URLs keyed
	// by an opaque single-use token, never modelled as webhook bindings.
	resumeHandler := handlers.NewResume(deps.ResumeService, deps.Tenants).
		WithMaxBodyBytes(deps.Config.Webhook.MaxBodyBytes).Handler()
	router.Handle(handlers.ResumePrefix, resumeHandler)
	router.Handle(handlers.ResumePrefix+"/*", resumeHandler)

	// The hosted form pages of waiting executions, keyed by the same opaque
	// single-use token as the resume URL. Served beside /resume rather than
	// under /webhook: a page belongs to one waiting execution, not to a
	// binding, and the bindings index is unique per route.
	uploads, _ := deps.Webhook.(*webhook.Handler)
	formWaiting := webhook.NewFormWaiting(deps.FormWaits, webhook.Limits{
		MaxBodyBytes:    deps.Config.Webhook.MaxBodyBytes,
		ResponseTimeout: deps.Config.Webhook.ResponseTimeout,
	}).WithLogger(deps.Logger).WithFormFollow(deps.FormFollow).WithUploads(uploads).WithEmbedCheck(func(ctx context.Context) bool {
		_, embedded := middleware.EmbedSessionFrom(ctx)
		return embedded
	})
	router.Handle(FormWaitingPrefix, formWaiting)
	router.Handle(FormWaitingPrefix+"/*", formWaiting)

	router.Handle(handlers.OAuthCallbackPath, credentials.OAuthCallback())

	// AI agents. Answered explicitly when it is off too, so an agent's client
	// reads why rather than the SPA's HTML.
	agents := notImplemented("This server does not answer agents: mcp.enabled is off.")
	if answersAgents {
		agents = deps.Agents(router)
	}
	agents = middleware.BodyDeadline(agents)
	router.Handle(mcp.HTTPPath, agents)
	router.Handle(mcp.HTTPPath+"/", agents)
	// How an app signs in to it. The addresses are claimed while that is off as
	// well: a client probes them, and must not take the SPA's page for an answer.
	var apps http.Handler = http.HandlerFunc(mcpoauth.NotFound)
	if deps.Apps != nil {
		apps = deps.Apps
	}
	apps = middleware.BodyDeadline(apps)
	router.Handle(mcpoauth.WellKnownPrefix+"/*", apps)
	router.Handle(mcpoauth.Prefix+"/*", apps)

	// The chat widget's modules, answered explicitly so a missing one is a 404
	// rather than the SPA's HTML, which a browser would refuse as a module
	// with a MIME error that names nothing useful.
	chatWidget := chatwidget.Handler()
	router.Handle(ChatWidgetPrefix, chatWidget)
	router.Handle(ChatWidgetPrefix+"/*", chatWidget)

	// Last, because it reads the document every registration above wrote into:
	// the public operations have to be marked after they exist, and the SPA route
	// above is the one that must stay last among the handlers.
	markPublicOperations(api)

	router.Handle("/*", web.Handler(web.WithFrameAncestors(deps.Config.Embed.AllowedOrigins)))
}

// credentialTestPolicy is the egress policy a credential probe runs under.
//
// It is the instance's own policy, not a fresh default: a probe held to
// different rules than the HTTP node would either refuse a target the workflow
// can legitimately reach, or reach one the deployment has ruled out. A zero
// policy means the composition root passed none, and the conservative default
// is the only safe reading of that.
func credentialTestPolicy(deps Deps) safehttp.Policy {
	if deps.HTTPPolicy.Timeout == 0 && deps.HTTPPolicy.MaxResponseBytes == 0 {
		return safehttp.DefaultPolicy()
	}
	return deps.HTTPPolicy
}

// notImplemented answers a reserved route with a problem document rather than
// a 404, so the path is visibly claimed but not yet functional.
func notImplemented(detail string) http.Handler {
	body := `{"title":"Not Implemented","status":501,"detail":"` + detail + `"}`

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusNotImplemented)
		_, _ = w.Write([]byte(body))
	})
}
