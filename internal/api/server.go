// Package api builds the kilasflow HTTP surface: the REST API, the generated
// OpenAPI document and docs UI, the webhook entrypoint, and the embedded SPA.
//
// Production runs a single origin, so all of these are mounted on one router.
package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"

	"github.com/kilaslab/kilas-flow/internal/activation"
	"github.com/kilaslab/kilas-flow/internal/api/handlers"
	"github.com/kilaslab/kilas-flow/internal/api/middleware"
	"github.com/kilaslab/kilas-flow/internal/auth"
	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/chatwidget"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/datastore"
	"github.com/kilaslab/kilas-flow/internal/embed"
	"github.com/kilaslab/kilas-flow/internal/endpointaddr"
	"github.com/kilaslab/kilas-flow/internal/events"
	"github.com/kilaslab/kilas-flow/internal/idempotency"
	"github.com/kilaslab/kilas-flow/internal/inbound"
	"github.com/kilaslab/kilas-flow/internal/loadoptions"
	"github.com/kilaslab/kilas-flow/internal/mcpoauth"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/shutdown"
	"github.com/kilaslab/kilas-flow/internal/signin"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/tenantsettings"
	"github.com/kilaslab/kilas-flow/internal/webhook"
)

// Path prefixes for the single-origin layout. Keeping them in one place makes
// the Vite dev proxy easy to keep in step (see web/vite.config.ts).
const (
	APIPrefix     = "/api/v1"
	OpenAPIPath   = "/api/openapi"
	SchemasPath   = "/api/schemas"
	DocsPath      = "/docs"
	WebhookPrefix = "/webhook"
	// ResumePrefix is where an approval page resumes a durable wait by token.
	// It is a path token rather than an API operation because the person
	// clicking it may hold nothing but the link, and it is listed here because
	// the Vite dev proxy mirrors this block.
	ResumePrefix = "/resume"
	// FormWaitingPrefix is where a waiting execution serves its hosted form
	// page: a multi-page form's next page, or a form Wait's fields. Listed
	// here because the Vite dev proxy mirrors this block.
	FormWaitingPrefix = "/form-waiting"
	// OAuthPrefix is the Google Connect popup callback. It is listed here
	// because the Vite dev proxy mirrors this block.
	OAuthPrefix = "/oauth"
	// ChatWidgetPrefix serves the chat widget's JavaScript, which a Chat
	// Trigger's hosted page and other sites load. Listed here because the
	// Vite dev proxy mirrors this block.
	ChatWidgetPrefix = chatwidget.Prefix
)

// Deps are the collaborators a Server needs, passed by the caller rather than
// resolved from a global.
type Deps struct {
	Config       config.Config
	Logger       *slog.Logger
	DB           handlers.Pinger
	NodeRegistry *node.Registry
	Workflows    repository.WorkflowRepository
	Executions   repository.ExecutionRepository
	Credentials  repository.CredentialRepository
	// Binaries holds the files executions stored, so an editor can show or
	// download one. Nil leaves that endpoint answering 503.
	Binaries binary.Store
	// Events is the live execution feed. A nil broker disables streaming
	// without affecting durable execution.
	Events *events.Broker
	// Schedules is the cron surface. A nil store disables the endpoints.
	Schedules repository.ScheduleRepository
	// TriggerStatus knows how polling and consuming triggers are doing. A nil
	// store lists none.
	TriggerStatus repository.TriggerStatusReader
	// WebhookListens are the windows in which a webhook trigger takes one test
	// request, and CanListen says which trigger types have them. A nil store
	// answers 503.
	WebhookListens repository.WebhookListenRepository
	CanListen      func(nodeType string) bool
	// CredentialRepairs tries failing triggers again when a person changes a
	// credential. Nil leaves them to their next try.
	CredentialRepairs repository.CredentialRepairs
	// Variables is the tenant's `$vars` store. A nil store disables the
	// endpoints.
	Variables repository.VariableRepository
	// EndpointKeys are the keys the tenant's API endpoints accept. A nil
	// store answers the endpoint-keys operations with 503.
	EndpointKeys repository.EndpointKeyRepository
	// EndpointRequests is the log of requests API endpoints answered. A nil
	// store answers the endpoint stats and request operations with 503.
	EndpointRequests repository.EndpointRequestRepository
	// Overview reads the dashboard summary. A nil store answers the endpoint
	// with 503.
	Overview repository.OverviewRepository
	// Usage reads the metered usage ledger. A nil store answers the usage
	// endpoints with 503.
	Usage repository.UsageRepository
	// NotificationLog is the tenant's outbound notification delivery log. A
	// nil log answers the endpoint with 503.
	NotificationLog handlers.DeliveryLog
	// Datastores is the row store. A nil engine disables the endpoints.
	Datastores *datastore.Engine
	// ImportMemory is what the files being imported into data tables may take
	// together, or 0 for no limit.
	ImportMemory int64
	// Webhook serves the reserved /webhook prefix. A nil handler keeps the
	// prefix answering "not implemented" rather than falling through to the SPA.
	Webhook http.Handler
	// Endpoints serves tenant API endpoints under /endpoints. A nil handler
	// answers "not implemented" there, like Webhook.
	Endpoints http.Handler
	// EndpointAddress is the API host (endpoints.public_url). Every request
	// sent to it goes to Endpoints whatever its path, and the addresses the
	// API gives name it. The zero value names no host.
	EndpointAddress endpointaddr.Address
	// HomeTenant is the server's own workspace. HostExempt is it too, or empty
	// when it has to prove an API host like every other one.
	HomeTenant string
	HostExempt string
	// HostDNS looks those records up. Nil is the machine's resolver.
	HostDNS endpointaddr.Resolver
	// EmbedIssuer mints and verifies iframe sessions. A nil issuer disables
	// embedding rather than defaulting it open.
	EmbedIssuer *embed.Issuer
	// ExecutionController owns live worker wakeups and cancellation. It is
	// separate from the repository so HTTP never reaches into ORM state.
	ExecutionController handlers.ExecutionController
	// ResumeService owns the durable-wait surface behind the /resume prefix:
	// wait info for the approval page and token consumes that re-queue their
	// execution. Nil leaves the prefix answering "unavailable" rather than
	// half-working. It is a separate field rather than part of
	// ExecutionController so existing controller fakes keep compiling.
	ResumeService handlers.ResumeService
	// FormWaits serves the hosted form pages behind the /form-waiting prefix:
	// the pages of a multi-page form after its trigger's own, and the form a
	// Wait declares. Nil leaves the prefix answering "unavailable".
	FormWaits webhook.FormWaits
	// FormFollow keeps somebody filling a form in while its workflow pauses
	// between two pages. Nil thanks them as soon as it pauses.
	FormFollow *webhook.FormFollow
	Tenants    handlers.TenantResolver
	// Agents builds the endpoint AI agents connect to (internal/agentmcp), given
	// the router its calls go through. It is built outside because the tools
	// are the command line's, and the command line is tested against this
	// package.
	Agents func(router http.Handler) http.Handler
	// Apps lets apps sign in to that endpoint (mcp.oauth). Nil is off: every
	// address of it answers 404.
	Apps *mcpoauth.Server
	// AppGrants lists the apps somebody let in, and ends their access, also
	// while Apps is nil.
	AppGrants *repository.GORMOAuthStore
	// AuthStore is the identity boundary: tenants, accounts and API keys. Nil
	// leaves the identity endpoints reporting that authentication is not
	// configured, and — with Config.Auth.Enabled set — leaves every API key
	// refused rather than admitted.
	AuthStore repository.AuthRepository
	// AuthIssuer signs browser sessions and stream tickets. Nil disables both
	// for the same reason: an instance that cannot verify a session must not
	// mint one.
	AuthIssuer *auth.Issuer
	// SignIn says whether this server asks for a sign-in. Nil takes
	// Config.Auth.Enabled at its word, with auto read as true.
	SignIn *signin.Gate
	// Owners creates the account that owns the server. Nil leaves the setup
	// operations saying that there is nothing to set up.
	Owners handlers.OwnerStore
	// TriggerCoordinator registers a workflow's webhook triggers with the
	// remote services they depend on, around activation. Nil leaves a workflow
	// activating and routing normally without telling any service where to
	// deliver, which is what every trigger did before it existed.
	TriggerCoordinator handlers.TriggerCoordinator
	// ActivationAdvisor names the steps of a workflow being switched on that
	// cannot work as they are set. Nil gives no such notices.
	ActivationAdvisor activation.Advisor
	// OptionLoader resolves a property's selectable values at edit time. Nil
	// leaves the endpoint answering "unavailable" rather than half-working.
	OptionLoader *loadoptions.Resolver
	// CredentialResolverFor builds a tenant-scoped credential resolver for an
	// option loader, so a request naming another tenant's credential resolves
	// to nothing rather than to a secret.
	CredentialResolverFor func(repository.TenantScope) loadoptions.CredentialResolver
	// HTTPPolicy is the instance egress policy. A credential probe runs under
	// it rather than under a policy of its own, so testing a credential and
	// using it reach the same set of hosts. A zero value falls back to
	// safehttp.DefaultPolicy.
	HTTPPolicy safehttp.Policy
	// NodeAvailability reports which nodes this deployment cannot run, keyed by
	// node type, so the editor can say so before a workflow is saved rather
	// than after it runs. Nil means everything registered can run.
	NodeAvailability func() map[string]string
	// CodeChecker compiles Go Code nodes for `POST /workflows/validate`, and
	// for nothing else: a save never waits on a build. Nil leaves validate
	// checking everything but compilation.
	CodeChecker handlers.CodeChecker
	// DatabaseGuard is the same guard the database executors receive, so a
	// SQLite credential naming KilasFlow's own database is refused by the test
	// endpoint too rather than only at run time.
	DatabaseGuard sqlnode.Guard
	// SessionMemory is the agent conversation store. Deleting a workflow
	// drops its sessions through it. Nil leaves deletion removing only the
	// workflow, with conversations ageing out under retention instead.
	SessionMemory handlers.SessionForgetter
	// Idempotency makes a retried request replay its first outcome instead of
	// repeating the side effect. Nil makes a request carrying Idempotency-Key
	// answer 503 rather than silently unprotected: the caller sent the key
	// believing its retry was safe.
	Idempotency *idempotency.Service
	// TenantPurger deletes one tenant and everything it owns, behind the
	// operator surface's DELETE /tenants/{id}. Nil leaves that one operation
	// answering 503: a composition root that has no purge must say so rather
	// than delete the tenant row and orphan every row pointing at it.
	TenantPurger handlers.TenantPurger
	// HostEvents is the fan-out behind POST /api/v1/events: one published
	// event, one execution per active workflow listening for it. Nil leaves
	// the endpoint answering 503 rather than accepting events nobody can run,
	// which is the composition root's way of saying the surface is off.
	HostEvents handlers.HostEventPublisher
	// Tools is what lets a host's own agent run workflows as tools, behind
	// /api/v1/tools. Nil leaves both operations answering 503.
	Tools handlers.ToolCaller
	// RateLimiter bounds the run and events APIs per tenant. Nil leaves both
	// unlimited, which is what a deployment without the per-tenant limiter
	// wired has always had.
	RateLimiter handlers.RateLimiter
	// TenantSettings is the per-tenant settings cache behind PATCH
	// /tenants/{id}. Nil leaves that operation answering 503.
	TenantSettings *tenantsettings.Cache
	Version        string
	// Updates knows whether there is a newer version. Nil leaves its operations
	// answering 503.
	Updates handlers.UpdateChecker
	// Home is the server's own workspace, whose people run it.
	Home string
	// OAuthSigningKey HMAC-signs Google Connect state. Empty disables Connect.
	OAuthSigningKey []byte
	// OAuthTokenURL overrides Google's token endpoint in tests.
	OAuthTokenURL string
	// OAuthIdentityURL overrides the Google call that names the connected
	// account in tests. Empty means the call each credential type declares.
	OAuthIdentityURL string
	// MicrosoftTokenURL overrides the Microsoft identity platform's token
	// endpoint, per tenant, in tests. Nil means login.microsoftonline.com.
	MicrosoftTokenURL func(tenant string) string
	// MicrosoftIdentityURL overrides Microsoft Graph's /me call that names the
	// connected account, in tests. Empty means Graph itself.
	MicrosoftIdentityURL string
	// RedditTokenURL and RedditIdentityURL override Reddit's token endpoint
	// and the /api/v1/me call that names the connected account, in tests.
	// Empty means Reddit itself.
	RedditTokenURL    string
	RedditIdentityURL string
	// SlackTokenURL and SlackIdentityURL override Slack's oauth.v2.access and
	// the auth.test call that names the connected workspace, in tests. Empty
	// means Slack itself.
	SlackTokenURL    string
	SlackIdentityURL string
	// SupabaseTokenURL and SupabaseIdentityURL override Supabase's token
	// endpoint and the list of projects that names the connected organization,
	// in tests. Empty means Supabase itself.
	SupabaseTokenURL    string
	SupabaseIdentityURL string
	// OAuthHTTP is the client used to exchange and refresh Google tokens.
	OAuthHTTP *http.Client
	// ReceiveBuffer is how many bytes a connection may have received that nobody has read
	// (see inbound.Bound). Zero leaves that to the system.
	ReceiveBuffer int
}

// maxRequestHead is how much a request's address and headers may be together. They are
// read before anything is known of the caller, so a small server has to have room for
// those of many.
const maxRequestHead = 64 << 10

const (
	// runsShare is the part of the memory from which on no more requests begin that start
	// a run. It is less than what a run may wait in the line with (runmemory.Roomy), which
	// is much faster than the queue.
	runsShare = 0.65
	// connectionsShare is the part from which on no more connections are accepted.
	connectionsShare = 0.85
)

// Server owns the HTTP listener and the route tree.
type Server struct {
	cfg    config.Config
	log    *slog.Logger
	router *chi.Mux
	http   *http.Server
	// stop ends the context every request served through http is released
	// with, at the shutdown signal and with a shutdown.Cause naming how long
	// the drain may last; see Serve.
	stop context.CancelCauseFunc
}

// NewServer builds the router and the underlying http.Server.
func NewServer(deps Deps) *Server {
	installProblemRedaction()
	if deps.SignIn == nil {
		deps.SignIn = signin.Fixed(deps.Config.Auth.Enabled)
	}
	router := chi.NewMux()

	router.Use(middleware.RequestID)
	router.Use(middleware.Recover(deps.Logger))
	router.Use(middleware.Logger(deps.Logger))
	// The API host answers the API and nothing else: no dashboard, no /api and
	// no sign-in. It is handed over before every gate below, which guard the
	// instance's own surfaces; the endpoint pipeline authenticates its callers
	// itself.
	if deps.Endpoints != nil {
		router.Use(apiHost(deps.EndpointAddress, deps.Endpoints))
	}
	// Ahead of the authentication gate, and that order is the point: a
	// preflight carries no credential by definition — it is the browser asking
	// whether it may send one — so a gate that answered it would refuse the
	// request that was supposed to authorise the real one. The layer reflects
	// only the configured embed origins and never allows credentials, so a page
	// outside the allowlist still gets nothing.
	//
	// Scoped to the API prefix, because that is the whole of its justification:
	// the host page opens the execution event stream against the API, and the
	// webhook surface and the SPA's own assets are not cross-origin API calls.
	router.Use(middleware.CORS(deps.Config.Embed.AllowedOrigins, APIPrefix))
	// Ahead of EmbedAuth, and composing with it rather than stacking on top:
	// a request carrying an embed token is passed straight through to the embed
	// layer, so it is confined to one workflow instead of also having to
	// present a key that would only widen it.
	//
	// Scoped to the API prefix, because this same mux carries the public
	// webhook surface and the SPA's own static assets, and neither can present
	// a credential.
	router.Use(middleware.Authenticate(middleware.AuthOptions{
		SignIn:    deps.SignIn,
		Keys:      deps.AuthStore,
		Sessions:  deps.AuthIssuer,
		Users:     deps.AuthStore,
		Cookies:   sessionCookies(deps.Config),
		Names:     middleware.NewNames(deps.SignIn.NewDefaults, deps.Config.Server.PublicURL),
		APIPrefix: APIPrefix,
	}))
	// Mounted for every request, but inert unless a request carries an embed
	// token: the internal dashboard is unaffected, and an embedded editor is
	// confined to its own workflow and scopes.
	//
	// The field is a *embed.Issuer and the middleware takes an interface, so an
	// installation with no embed signing key must hand it a nil interface and
	// not a typed nil: a nil pointer inside a non-nil interface is not equal to
	// nil, and the layer's "embed sessions are not configured" answer would be
	// replaced by a nil dereference on the first token a stranger sends.
	var embedVerifier middleware.EmbedVerifier
	if deps.EmbedIssuer != nil {
		embedVerifier = deps.EmbedIssuer
	}
	// public_url names the editor iframe's own origin, which its writes carry.
	router.Use(middleware.EmbedAuth(embedVerifier, deps.Config.Server.PublicURL))
	// The other credential that is narrowed rather than trusted whole, in the
	// same chain position because it answers the same question about the same
	// path shapes: a scoped API key is confined to its scope list and its
	// workflow binding, while a session, a tenant-wide key and an
	// unauthenticated request pass through untouched.
	router.Use(middleware.ScopeAuth())
	router.Use(middleware.RefuseStagingIDs)

	documentsSignIn := deps.SignIn.On(context.Background())
	if !documentsSignIn {
		// The document says whether operations need a credential, and is written
		// once. A server that begins to ask for a sign-in while it runs has to
		// say so in it too, so the change is made on the way out.
		router.Use(requireSignInInDocument(deps.SignIn))
	}
	api := humachi.New(router, openAPIConfig(deps, documentsSignIn))
	// The operations read their bodies at once, and the sign-in was checked by then.
	api.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
		inbound.Reads(ctx.Context())
		next(ctx)
	})

	registerRoutes(router, api, deps)

	stopping, stop := context.WithCancelCause(context.Background())
	srv := &Server{
		cfg:    deps.Config,
		log:    deps.Logger,
		router: router,
		stop:   stop,
	}

	srv.http = &http.Server{
		Addr: deps.Config.Server.Addr(),
		// Outside the router so that it wraps every request, including the
		// ones a router middleware answers itself.
		Handler:           shutdown.Release(stopping, inbound.Turns(runmemory.Requests{Share: runsShare}, startsRuns, router)),
		ReadHeaderTimeout: deps.Config.Server.ReadHeaderTimeout,
		MaxHeaderBytes:    maxRequestHead,
		IdleTimeout:       idleConnection,
	}
	if deps.ReceiveBuffer > 0 {
		inbound.Bound(srv.http, deps.ReceiveBuffer)
	}

	return srv
}

// startsRuns reports whether a request is for a webhook or an endpoint.
func startsRuns(r *http.Request) bool {
	return strings.HasPrefix(r.URL.Path, WebhookPrefix+"/") || strings.HasPrefix(r.URL.Path, handlers.EndpointPrefix+"/")
}

// openAPIConfig describes the generated document and the docs UI.
func openAPIConfig(deps Deps, signInRequired bool) huma.Config {
	cfg := huma.DefaultConfig("KilasFlow API", deps.Version)

	cfg.Info.Description = "Embeddable workflow automation engine. " +
		"Every operation available in the editor is available here: the canvas " +
		"is a client of this API, not the owner of workflow state."

	// Served from the same origin as the SPA, so relative paths are correct.
	cfg.OpenAPIPath = OpenAPIPath
	cfg.SchemasPath = SchemasPath

	// Huma's built-in renderers pull their JavaScript from unpkg. kilasflow serves
	// its own page from a vendored bundle instead (see docs.go), so disable
	// Huma's and register ours in registerRoutes.
	cfg.DocsPath = ""

	// The document used to describe no authentication at all while the server
	// enforced it on every operation: /docs offered nowhere to enter a key, a
	// generated client carried no auth typing, and a reader concluded the API was
	// open by design. Both credentials the middleware accepts are declared here.
	if cfg.Components == nil {
		cfg.Components = &huma.Components{}
	}
	cfg.Components.SecuritySchemes = map[string]*huma.SecurityScheme{
		apiKeyScheme: {
			Type:   "http",
			Scheme: "bearer",
			Description: "An API key from Settings → API keys. Send it as " +
				"`Authorization: Bearer <key>`.",
		},
		sessionScheme: {
			Type: "apiKey",
			In:   "cookie",
			Name: auth.CookieName(!deps.Config.Auth.CookieInsecure),
			Description: "Browser session cookie issued by POST /api/v1/auth/login. " +
				"Anything that can hold a cookie can use it. A sign-in over plain HTTP " +
				"gets it as " + auth.InsecureSessionCookieName + ".",
		},
	}

	// Enforcement is what the document should describe, so the requirement is
	// attached at the root — and only when auth is on. A root requirement is
	// inherited by every operation, which is the right default: an operation
	// added later is described as authenticated without anyone remembering to say
	// so. The handful that are public are marked off explicitly below.
	if signInRequired {
		cfg.Security = signInRequirement()
	}

	return cfg
}

func signInRequirement() []map[string][]string {
	return []map[string][]string{
		{apiKeyScheme: {}},
		{sessionScheme: {}},
	}
}

// sessionCookies is how this server names and reads its session cookies.
func sessionCookies(cfg config.Config) auth.SessionCookies {
	return auth.SessionCookies{Insecure: cfg.Auth.CookieInsecure, PublicURL: cfg.Server.PublicURL}
}

// Names of the security schemes in the generated document.
const (
	apiKeyScheme  = "apiKey"
	sessionScheme = "session"
)

// publicOperationPaths are the operations served without a credential, relative
// to APIPrefix. They mirror middleware's publicOperations map, which is the
// authority on what is actually served without one — this copy exists so the
// document can say the same thing, and TestPublicOperationsNeedNoCredential
// asserts the two agree as behaviour rather than as text.
//
// The webhook and resume prefixes are not listed because they are mounted as
// plain routes with no operation in the document.
var publicOperationPaths = map[string]bool{
	"/health":      true,
	"/ready":       true,
	"/auth/login":  true,
	"/auth/logout": true,
	"/setup":       true,
	"/setup/owner": true,
}

// markPublicOperations takes the document-level credential requirement off the
// operations that need none. Without this, /docs shows a lock on login and a
// generated client insists on a key to call health.
func markPublicOperations(api huma.API) {
	for route, item := range api.OpenAPI().Paths {
		if !publicOperationPaths[strings.TrimPrefix(route, APIPrefix)] {
			continue
		}
		for _, operation := range operationsOf(item) {
			if operation == nil {
				continue
			}
			// An empty, non-nil requirement array is how the specification says
			// "nothing is required here": it overrides the document root, whereas
			// leaving the field alone would inherit it.
			operation.Security = []map[string][]string{}
		}
	}
}

// operationsOf lists the operations a path item carries, so callers do not have
// to repeat the eight accessors.
func operationsOf(item *huma.PathItem) []*huma.Operation {
	return []*huma.Operation{
		item.Get, item.Put, item.Post, item.Delete,
		item.Options, item.Head, item.Patch, item.Trace,
	}
}

// Handler exposes the route tree for testing.
func (s *Server) Handler() http.Handler {
	return s.router
}

// Run listens on the configured address and serves until ctx is cancelled, then
// shuts down gracefully so in-flight requests and workflow executions are
// allowed to finish.
func (s *Server) Run(ctx context.Context) error {
	listener, err := net.Listen("tcp", s.http.Addr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", s.cfg.Server.Addr(), err)
	}
	return s.Serve(ctx, listener)
}

// Serve is Run on a listener the caller opened. It takes ownership of the
// listener and closes it on return.
//
// At the signal every request is released: its context ends with
// shutdown.ErrStopping as the cause, before http.Server.Shutdown starts waiting
// on it. http.Server's Shutdown stops accepting connections but never cancels
// an active request's context, and an event stream only returns when its
// context is done or the execution ends — so one open editor tab used to hold
// the server for the whole shutdown timeout and then report failure.
//
// The cause is what lets the one kind of request that still owes its caller an
// answer — a webhook held until the workflow responds — tell the server
// stopping apart from the client leaving, and keep waiting through
// shutdown.Hold inside the window rather than return with nothing written,
// which net/http sends as an empty 200. The base context is deliberately not
// the one that is cancelled: a request's own context has to keep tracking its
// client's connection after the signal, or a held request could not see the
// client go.
func (s *Server) Serve(ctx context.Context, listener net.Listener) error {
	errCh := make(chan error, 1)

	defer s.stop(context.Canceled)
	base := context.WithoutCancel(ctx)
	s.http.BaseContext = func(net.Listener) context.Context { return base }

	// After the memory limit is set, and around every other handler.
	listener = inbound.Outside(s.http, listener, runmemory.Requests{Share: connectionsShare})

	go func() {
		s.log.Info("http server listening",
			"addr", s.cfg.Server.Addr(),
			"editor", EditorURL(s.cfg.Server),
			"docs", DocsPath,
			"openapi", OpenAPIPath+".json",
		)

		if err := s.http.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- fmt.Errorf("serve on %s: %w", listener.Addr(), err)
			return
		}

		errCh <- nil
	}()

	select {
	case err := <-errCh:
		return err

	case <-ctx.Done():
		s.log.Info("shutting down", "timeout", s.cfg.Server.ShutdownTimeout)

		// Released before Shutdown so every open request context — including
		// each event stream — is done by the time Shutdown waits on them. The
		// cause carries the window, so a held webhook stops waiting inside it.
		s.stop(shutdown.Cause(time.Now(), s.cfg.Server.ShutdownTimeout))

		shutdownCtx, cancel := context.WithTimeout(
			context.WithoutCancel(ctx), s.cfg.Server.ShutdownTimeout)
		defer cancel()

		if err := s.http.Shutdown(shutdownCtx); err != nil {
			// Logged as well as returned: the return value becomes a plain
			// stderr line from main, which a structured log pipeline never
			// sees, and a shutdown that timed out is exactly the line an
			// operator needs to find.
			s.log.Error("graceful shutdown did not finish", "error", err)
			return fmt.Errorf("graceful shutdown: %w", err)
		}

		s.log.Info("shutdown complete")
		return nil
	}
}

// idleConnection is how long a connection is kept between two requests. Without
// an end to it, whoever can reach the port could hold every open file the
// process may have, with one request each. It is longer than any proxy in front
// keeps one to use again, Google's load balancers with 10 minutes included: one
// that is used while this side closes it is a failed request.
const idleConnection = 11 * time.Minute

// EditorPath is where the dashboard's workflow list lives; `/` and `/app`
// redirect there.
const EditorPath = "/app/workflows"

// EditorURL is the address the boot log names for the editor, so a first run
// prints something to open (FEAT-p01rcw).
func EditorURL(server config.Server) string { return BaseURL(server) + EditorPath }

// SetupURL is the link that opens the page to create the owner with the code
// already filled in. The code is in the fragment, which a browser keeps to
// itself: it reaches no request log, no proxy and no Referer.
func SetupURL(server config.Server, code string) string {
	return BaseURL(server) + SetupPath + "#" + code
}

// SetupPath is the page that creates the owner account.
const SetupPath = "/setup"

// BaseURL is where a person reaches this server: server.public_url when one is
// set, then the address a container's port is published on, then the listen
// address. A wildcard host is shown as localhost: http://0.0.0.0:8080 is not a
// page anyone can open.
func BaseURL(server config.Server) string {
	if base := strings.TrimRight(strings.TrimSpace(server.PublicURL), "/"); base != "" {
		return base
	}
	host, port := server.Host, strconv.Itoa(server.Port)
	if publishedHost, publishedPort, err := net.SplitHostPort(server.PublishedOn); err == nil {
		host, port = publishedHost, publishedPort
	}
	switch host {
	case "", "0.0.0.0", "::", "[::]":
		host = "localhost"
	}
	return "http://" + net.JoinHostPort(host, port)
}
