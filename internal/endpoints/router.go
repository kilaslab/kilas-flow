// Package endpoints serves a tenant's API endpoints at
// /endpoints/<handle>/<version>/<path>.
//
// It owns one thing: turning a URL into a binding. A handle names the tenant,
// the tenant's endpoint bindings are matched against the path, and the match
// is handed to the webhook pipeline, which authenticates, runs the workflow and
// answers exactly as it does for a webhook.
package endpoints

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/apiroute"
	"github.com/kilaslab/kilas-flow/internal/endpointaddr"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/shutdown"
)

// Prefix is where every tenant's API is served on the instance.
const Prefix = endpointaddr.Prefix

// Pipeline serves a request already matched to a binding. *webhook.Handler is
// the implementation; the interface keeps this package free of it.
type Pipeline interface {
	ServeEndpoint(w http.ResponseWriter, r *http.Request, binding repository.WebhookBinding, params map[string]any)
}

// CORSApplier sets a binding's CORS answer on a preflight.
type CORSApplier func(w http.ResponseWriter, r *http.Request, binding repository.WebhookBinding)

// DocsPolicy says whether a tenant publishes its endpoint reference.
type DocsPolicy interface {
	Enabled(ctx context.Context, tenantID string) bool
}

// Router matches /endpoints requests to bindings.
type Router struct {
	store     repository.EndpointRepository
	pipeline  Pipeline
	cors      CORSApplier
	logger    *slog.Logger
	docs      DocsPolicy
	published *published
	fast      fastRoutes
	// follows is whether the routes in fast are dropped when one changes.
	follows bool
	// address is the API host, if the instance has one, and the hosts
	// workspaces named for themselves.
	address endpointaddr.Address
	// hostHandles is the handle of each workspace served at a host, tenant to
	// handle: a handle never changes once minted, so the first answer is kept.
	hostHandles sync.Map
}

// NewRouter builds the router. cors may be nil, in which case a preflight is
// answered with the allowed methods and no origin.
func NewRouter(store repository.EndpointRepository, pipeline Pipeline, cors CORSApplier) *Router {
	return &Router{store: store, pipeline: pipeline, cors: cors, logger: slog.Default(), fast: newFastRoutes()}
}

// WithLogger sets where routing faults are reported.
func (router *Router) WithLogger(logger *slog.Logger) *Router {
	if logger != nil {
		router.logger = logger
	}
	return router
}

// WithAddress serves each workspace that has a host at that host's root, the
// API host's workspace among them, beside /endpoints/<handle>, and names the
// host in its published reference.
func (router *Router) WithAddress(address endpointaddr.Address) *Router {
	router.address = address
	return router
}

// hostHandle is the handle of a workspace served at a host.
func (router *Router) hostHandle(ctx context.Context, tenantID string) (string, error) {
	if cached, ok := router.hostHandles.Load(tenantID); ok {
		return cached.(string), nil
	}
	handle, err := router.store.EndpointHandle(ctx, repository.TenantScope{ID: tenantID})
	if err != nil {
		return "", err
	}
	handle = strings.ToLower(handle)
	router.hostHandles.Store(tenantID, handle)
	return handle, nil
}

// WithPublicDocs serves /endpoints/<handle>/openapi.json and
// /endpoints/<handle>/docs for the tenants policy allows. An endpoint the
// tenant built at either path is matched first and keeps it.
func (router *Router) WithPublicDocs(policy DocsPolicy) *Router {
	router.docs = policy
	router.published = newPublished()
	return router
}

// Match is one endpoint a request was matched to.
type Match struct {
	Binding repository.WebhookBinding
	Params  map[string]string
}

// errNotFound is a URL no endpoint answers.
var errNotFound = errors.New("no endpoint answers this path")

// errMethod is a URL some endpoint answers, on other methods.
type errMethod struct{ allowed []string }

func (e *errMethod) Error() string { return "method not allowed" }

func (router *Router) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if router.store == nil || router.pipeline == nil {
		problem(w, http.StatusServiceUnavailable, "API endpoints are not available on this instance.")
		return
	}
	hostTenant, onHost, err := router.address.Tenant(r)
	if err != nil {
		router.refuse(w, err, "read the workspace hosts")
		return
	}
	rest, found := strings.CutPrefix(r.URL.EscapedPath(), Prefix+"/")
	if !onHost && !found {
		problem(w, http.StatusNotFound, "No endpoint answers this path.")
		return
	}
	// A request that reached a stopping server — on a keep-alive connection
	// opened before the signal — is turned away before it is matched. Matched
	// on its ended context, it used to answer 404 and log a routing fault.
	if r.Context().Err() != nil {
		if shutdown.Stopping(r.Context()) {
			w.Header().Set("Retry-After", strconv.Itoa(int(shutdown.RetryAfter/time.Second)))
			problem(w, http.StatusServiceUnavailable, shutdown.NotAcceptedDetail)
		}
		// A client that went away is answered nothing.
		return
	}
	// Matching only reads, so it runs on a context the signal does not end: a
	// lookup cut short by the signal would be answered as a path nothing
	// serves. The pipeline gets the request as it came, and decides from its
	// own context whether a stopping server still accepts it.
	released := r
	unstopped, release := shutdown.Unstopped(r.Context())
	defer release()
	r = r.WithContext(unstopped)

	var handle, path string
	if onHost && found {
		// A staging address has the same path on a workspace's host. It never falls
		// through to the workspace's production endpoints: written like one, it
		// is answered as one or not at all.
		handle, path, _ = strings.Cut(rest, "/")
		found = endpointaddr.IsStagingHandle(handle)
	}
	switch {
	case onHost && found:
		if tenantID, err := router.store.TenantForEndpointHandle(r.Context(), handle); err != nil || tenantID != hostTenant {
			if err == nil {
				err = errNotFound
			}
			router.refuse(w, err, "resolve staging handle")
			return
		}
	case onHost:
		// The host serves one workspace at its root: the whole path is the
		// endpoint's, and the handle is that workspace's own, so no path on
		// it reaches another workspace.
		minted, err := router.hostHandle(r.Context(), hostTenant)
		if err != nil {
			router.refuse(w, err, "read the host's endpoint handle")
			return
		}
		handle, path = minted, strings.TrimPrefix(r.URL.EscapedPath(), "/")
	default:
		handle, path, _ = strings.Cut(rest, "/")
	}
	method := strings.ToUpper(r.Method)
	lookup := method
	if method == http.MethodHead {
		lookup = http.MethodGet
	}
	if match, found := router.matchFast(r.Context(), handle, lookup, path); found {
		router.serve(w, released, match)
		return
	}
	tenantID, err := router.store.TenantForEndpointHandle(r.Context(), handle)
	if err != nil {
		router.refuse(w, err, "resolve endpoint handle")
		return
	}

	side := sideOf(tenantID, handle)
	match, err := router.Resolve(r.Context(), side, lookup, path)
	var notAllowed *errMethod
	switch {
	case err == nil:
	case errors.As(err, &notAllowed):
		if method == http.MethodOptions {
			router.preflight(w, r, side, path, notAllowed.allowed)
			return
		}
		w.Header().Set("Allow", strings.Join(notAllowed.allowed, ", "))
		problem(w, http.StatusMethodNotAllowed, "This endpoint does not answer "+method+".")
		return
	default:
		if errors.Is(err, errNotFound) && !side.Staging && router.serveDocs(w, r, tenantID, handle, method, path) {
			return
		}
		router.refuse(w, err, "match endpoint")
		return
	}
	if router.remembers(match.Binding.Parameters) {
		if routes, err := router.routesOf(r.Context(), side); err == nil {
			router.fast.Put(handle, routes)
		}
	}
	router.serve(w, released, match)
}

func (router *Router) serve(w http.ResponseWriter, r *http.Request, match Match) {
	params := make(map[string]any, len(match.Params))
	for name, value := range match.Params {
		params[name] = value
	}
	router.pipeline.ServeEndpoint(w, r, match.Binding, params)
}

// Side is what one handle serves: a tenant's production endpoints, or the ones
// it has on staging. No handle serves both.
type Side struct {
	TenantID string
	Staging  bool
}

func sideOf(tenantID, handle string) Side {
	return Side{TenantID: tenantID, Staging: endpointaddr.IsStagingHandle(handle)}
}

// Resolve matches a method and an escaped path (after the handle) to one of
// the endpoints of a side.
//
// Among the endpoints whose pattern matches and whose method is the one asked
// for, the most specific wins: a literal segment beats a parameter at the
// first place they differ, so GET /users/me reaches its own endpoint rather
// than /users/:id. When patterns match but none on this method, the error
// carries the methods that would have been answered, for a 405 and a
// preflight.
func (router *Router) Resolve(ctx context.Context, side Side, method, path string) (Match, error) {
	parts, ok := apiroute.SplitPath(path)
	if !ok {
		return Match{}, errNotFound
	}
	routes, err := router.routesOf(ctx, side)
	if err != nil {
		return Match{}, err
	}
	return choose(routes, method, parts)
}

// route is one stored endpoint with its pattern read.
type route struct {
	binding repository.WebhookBinding
	pattern apiroute.Pattern
}

func (router *Router) routesOf(ctx context.Context, side Side) ([]route, error) {
	list := router.store.Endpoints
	if side.Staging {
		list = router.store.StagingEndpoints
	}
	bindings, err := list(ctx, repository.TenantScope{ID: side.TenantID})
	if err != nil {
		return nil, err
	}
	routes := make([]route, 0, len(bindings))
	for _, binding := range bindings {
		if binding.Endpoint == nil || binding.TenantID != side.TenantID || binding.Staging != side.Staging {
			continue
		}
		pattern, err := apiroute.ParseDisplay(binding.Endpoint.Version, binding.Endpoint.Pattern)
		if err != nil {
			// A stored pattern that no longer parses is a fault in the row,
			// not in the request. It is skipped and reported, so one bad row
			// cannot take the tenant's other endpoints down with it.
			router.fault(err, "read stored endpoint pattern")
			continue
		}
		routes = append(routes, route{binding: binding, pattern: pattern})
	}
	return routes, nil
}

func choose(routes []route, method string, parts []string) (Match, error) {
	var (
		best        *Match
		bestPattern apiroute.Pattern
		allowed     = map[string]bool{}
	)
	for _, candidate := range routes {
		params, matched := candidate.pattern.Match(parts)
		if !matched {
			continue
		}
		allowed[candidate.binding.Method] = true
		if candidate.binding.Method != method {
			continue
		}
		if best == nil || apiroute.MoreSpecific(candidate.pattern, bestPattern) {
			best, bestPattern = &Match{Binding: candidate.binding, Params: params}, candidate.pattern
		}
	}
	if best != nil {
		return *best, nil
	}
	if len(allowed) == 0 {
		return Match{}, errNotFound
	}
	return Match{}, &errMethod{allowed: allowHeader(allowed)}
}

// allowHeader lists the methods a path answers, with the two the router
// answers itself: HEAD wherever GET is, and OPTIONS everywhere.
func allowHeader(methods map[string]bool) []string {
	list := make([]string, 0, len(methods)+2)
	for method := range methods {
		list = append(list, method)
	}
	if methods[http.MethodGet] && !methods[http.MethodHead] {
		list = append(list, http.MethodHead)
	}
	list = append(list, http.MethodOptions)
	sort.Strings(list)
	return list
}

// preflight answers a CORS preflight from the endpoints on the path.
//
// The origin answer comes from the endpoint for the method the browser says it
// will use, so each endpoint's own allow-list decides for its own method. A
// method no endpoint answers gets the methods and no origin, which the browser
// reports as a refusal before it sends anything.
func (router *Router) preflight(w http.ResponseWriter, r *http.Request, side Side, path string, allowed []string) {
	requested := strings.ToUpper(strings.TrimSpace(r.Header.Get("Access-Control-Request-Method")))
	if requested == http.MethodHead {
		requested = http.MethodGet
	}
	if requested != "" && router.cors != nil {
		if match, err := router.Resolve(r.Context(), side, requested, path); err == nil {
			router.cors(w, r, match.Binding)
		}
	}
	w.Header().Set("Allow", strings.Join(allowed, ", "))
	w.Header().Set("Access-Control-Allow-Methods", strings.Join(allowed, ", "))
	if headers := r.Header.Get("Access-Control-Request-Headers"); headers != "" {
		w.Header().Set("Access-Control-Allow-Headers", headers)
	}
	w.Header().Set("Access-Control-Max-Age", "300")
	w.WriteHeader(http.StatusNoContent)
}

// refuse answers a request no endpoint was found for.
//
// A database that does not answer says nothing about the path, so its request
// is asked for again. 404 would tell a caller, and every cache and monitor in
// between, that an endpoint which is there is gone.
func (router *Router) refuse(w http.ResponseWriter, err error, what string) {
	router.fault(err, what)
	if errors.Is(err, repository.ErrUnavailable) {
		w.Header().Set("Retry-After", strconv.Itoa(int(shutdown.RetryAfter/time.Second)))
		problem(w, http.StatusServiceUnavailable, "The request could not be routed. Try again.")
		return
	}
	problem(w, http.StatusNotFound, "No endpoint answers this path.")
}

// fault logs a lookup that failed for a reason other than "not there".
func (router *Router) fault(err error, what string) {
	if err == nil || errors.Is(err, repository.ErrNotFound) || errors.Is(err, errNotFound) {
		return
	}
	router.logger.Error("an endpoint request could not be routed", "step", what, "error", err)
}

func problem(w http.ResponseWriter, status int, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"title": http.StatusText(status), "status": status, "detail": detail})
}
