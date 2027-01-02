package handlers

import (
	"context"
	"net"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/kilaslab/kilas-flow/internal/apiroute"
	"github.com/kilaslab/kilas-flow/internal/docspage"
	"github.com/kilaslab/kilas-flow/internal/endpointaddr"
	"github.com/kilaslab/kilas-flow/internal/endpointdocs"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// EndpointPrefix is where tenant API endpoints are served on the instance.
const EndpointPrefix = endpointaddr.Prefix

// EndpointResource is one API endpoint a workflow serves.
type EndpointResource struct {
	Method         string   `json:"method" doc:"HTTP method the endpoint answers"`
	Pattern        string   `json:"pattern" doc:"Path pattern with the version, as in /v1/users/:id"`
	Version        string   `json:"version" doc:"The version segment, empty for none"`
	Parameters     []string `json:"parameters" doc:"Names of the pattern's path parameters, in order"`
	Summary        string   `json:"summary" doc:"The author's one-line description, empty when none"`
	Authentication string   `json:"authentication" doc:"How callers authenticate: none, basicAuth, headerAuth, jwtAuth, hmacAuth or apiKey"`
	WorkflowID     string   `json:"workflowId"`
	NodeID         string   `json:"nodeId"`
	URL            string   `json:"url" doc:"The endpoint's address, with parameters left as :name: absolute on the workspace's own host or the API host (endpoints.public_url), else relative to this instance"`
}

// EnvironmentInput chooses a side of the workspace's API. It is exported because
// Huma reads no parameter of an embedded struct that is not.
type EnvironmentInput struct {
	Environment string `query:"environment" enum:"production,staging" default:"production" doc:"Which side of the workspace's API: the published revisions, or the ones on staging"`
}

func (input EnvironmentInput) staging() bool {
	return input.Environment == repository.EnvironmentStaging
}

// EndpointListResource is a tenant's API: where it is served and what answers.
type EndpointListResource struct {
	BaseURL string             `json:"baseUrl" doc:"Where this workspace's endpoints are served: its own host when it has one, the API host (endpoints.public_url) when that serves this workspace, else /endpoints/<handle> relative to this instance"`
	Host    string             `json:"host" doc:"The host this workspace named for itself with set-endpoint-host, such as api.acme.com; empty when it has none"`
	Items   []EndpointResource `json:"items" doc:"Every endpoint an active workflow serves, ordered by pattern then method"`
}

type endpointListOutput struct {
	Body EndpointListResource
}

// Endpoints serves the management view of a tenant's API endpoints.
type Endpoints struct {
	store    repository.EndpointRepository
	requests repository.EndpointRequestRepository
	tenants  TenantResolver
	address  endpointaddr.Address
	// hosts keeps the workspace's own host. Nil answers 503 to setting one.
	hosts      repository.EndpointHostRepository
	hostPolicy HostPolicy
	// dns is hostPolicy.DNS with a limit on look-ups side by side.
	dns *endpointaddr.Limited
}

// HostPolicy is who may have a host of their own, and how they prove it.
type HostPolicy struct {
	// Off is the operator's endpoints.workspace_hosts: false.
	Off bool
	// Home is the server's own workspace. Exempt is the one that needs no DNS
	// record: Home, or empty when that has to prove a host too.
	Home, Exempt string
	// DNS looks the records up.
	DNS endpointaddr.Resolver
}

// WithAddress names the API host, or the workspace's own, in the addresses
// this handler gives.
func (handler *Endpoints) WithAddress(address endpointaddr.Address) *Endpoints {
	handler.address = address
	return handler
}

// WithHosts lets the workspace set and clear a host of its own.
func (handler *Endpoints) WithHosts(hosts repository.EndpointHostRepository, policy HostPolicy) *Endpoints {
	if policy.DNS == nil {
		policy.DNS = net.DefaultResolver
	}
	handler.hosts, handler.hostPolicy, handler.dns = hosts, policy, endpointaddr.Limit(policy.DNS)
	return handler
}

// NewEndpoints builds the handler. A nil store answers 503.
func NewEndpoints(store repository.EndpointRepository, tenants TenantResolver) *Endpoints {
	if tenants == nil {
		tenants = defaultTenantResolver{}
	}
	return &Endpoints{store: store, tenants: tenants}
}

// Register mounts the endpoint operations.
func (handler *Endpoints) Register(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "list-endpoints", Method: http.MethodGet, Path: "/endpoints",
		Summary: "List the workspace's API endpoints", Tags: []string{"Endpoints"},
		Description: "Returns where this workspace's API is served and every endpoint an active workflow answers there. " +
			"An endpoint is a workflow whose trigger is an API Endpoint node; it answers at the base URL followed by its pattern, " +
			"with each :name segment filled in by the caller. environment=staging returns the address and the endpoints of the staging side.",
	}, handler.List)
	huma.Register(api, huma.Operation{
		OperationID: "get-endpoints-openapi", Method: http.MethodGet, Path: "/endpoints/openapi.json",
		Summary: "Get the workspace's API as an OpenAPI document", Tags: []string{"Endpoints"},
		Description: "Returns an OpenAPI 3.1 document describing every endpoint an active workflow answers: paths, path and query parameters, " +
			"the request schemas each endpoint enforces, how callers authenticate, and the answers given before a run (400, 401, 403, 429). " +
			"Each operation carries x-kilasflow-workflow naming the workflow and node that serve it. " +
			"A workspace whose operator turned on the endpoints.publicDocs setting also publishes the document, without that extension, " +
			"at /endpoints/<handle>/openapi.json and a reference page at /endpoints/<handle>/docs.",
	}, handler.OpenAPI)
	handler.registerHost(api)
	handler.registerRequests(api)
}

type endpointOpenAPIOutput struct {
	Body map[string]any
}

// OpenAPI answers get-endpoints-openapi.
func (handler *Endpoints) OpenAPI(ctx context.Context, input *EnvironmentInput) (*endpointOpenAPIOutput, error) {
	document, err := handler.document(ctx, input.staging(), true)
	if err != nil {
		return nil, err
	}
	return &endpointOpenAPIOutput{Body: document}, nil
}

// DocsPage renders the workspace's own reference for whoever may read its
// OpenAPI document, whether or not the workspace publishes one. The document
// is tenant text, so the page is sandboxed and carries the document inline:
// it cannot fetch with the reader's credentials, and the workflow names the
// owner's document adds are left out, as on the published page.
func (handler *Endpoints) DocsPage(w http.ResponseWriter, r *http.Request) {
	document, err := handler.document(r.Context(), r.URL.Query().Get("environment") == repository.EnvironmentStaging, false)
	if err != nil {
		status := http.StatusInternalServerError
		if statusErr, ok := err.(huma.StatusError); ok {
			status = statusErr.GetStatus()
		}
		http.Error(w, "The API reference is not available right now.", status)
		return
	}
	docspage.SandboxedInlineHandler("API reference", document).ServeHTTP(w, r)
}

// document is the workspace's OpenAPI document; internal adds the workflow
// behind each endpoint.
func (handler *Endpoints) document(ctx context.Context, staging, internal bool) (map[string]any, error) {
	if handler.store == nil {
		return nil, huma.Error503ServiceUnavailable("API endpoints are not available on this instance")
	}
	tenant := handler.tenants.Resolve(ctx)
	base, bindings, err := handler.served(ctx, tenant, staging)
	if err != nil {
		return nil, err
	}
	title := "API"
	if staging {
		title = "API (staging)"
	}
	return endpointdocs.Build(endpointdocs.Options{Title: title, Server: base, Internal: internal}, bindings), nil
}

// served reads one side of the workspace's API: where it answers, and with what.
func (handler *Endpoints) served(ctx context.Context, tenant repository.TenantScope, staging bool) (string, []repository.WebhookBinding, error) {
	handleOf, list, baseOf := handler.store.EndpointHandle, handler.store.Endpoints, handler.address.Base
	if staging {
		handleOf, list, baseOf = handler.store.StagingHandle, handler.store.StagingEndpoints, handler.address.StagingBase
	}
	handle, err := handleOf(ctx, tenant)
	if err != nil {
		return "", nil, serverProblem(ctx, "could not read the workspace's endpoint address", err)
	}
	bindings, err := list(ctx, tenant)
	if err != nil {
		return "", nil, serverProblem(ctx, "could not list the workspace's endpoints", err)
	}
	for index := range bindings {
		bindings[index].WorkflowID, _ = sideOf(bindings[index].WorkflowID)
	}
	return baseOf(ctx, tenant.ID, handle), bindings, nil
}

// List answers list-endpoints.
func (handler *Endpoints) List(ctx context.Context, input *EnvironmentInput) (*endpointListOutput, error) {
	if handler.store == nil {
		return nil, huma.Error503ServiceUnavailable("API endpoints are not available on this instance")
	}
	tenant := handler.tenants.Resolve(ctx)
	base, bindings, err := handler.served(ctx, tenant, input.staging())
	if err != nil {
		return nil, err
	}
	host, err := handler.address.Host(ctx, tenant.ID)
	if err != nil {
		return nil, serverProblem(ctx, "could not read the workspace's host", err)
	}
	items := make([]EndpointResource, 0, len(bindings))
	for _, binding := range bindings {
		items = append(items, endpointResource(base, binding))
	}
	return &endpointListOutput{Body: EndpointListResource{BaseURL: base, Host: host, Items: items}}, nil
}

func endpointResource(base string, binding repository.WebhookBinding) EndpointResource {
	resource := EndpointResource{
		Method: binding.Method, Pattern: binding.Endpoint.Pattern, Version: binding.Endpoint.Version,
		Parameters: []string{}, WorkflowID: binding.WorkflowID, NodeID: binding.NodeID,
		URL:            base + binding.Endpoint.Pattern,
		Authentication: "none",
	}
	if pattern, err := apiroute.ParseDisplay(binding.Endpoint.Version, binding.Endpoint.Pattern); err == nil {
		resource.Parameters = append(resource.Parameters, pattern.Params()...)
	}
	if summary, ok := binding.Parameters["summary"].(string); ok {
		resource.Summary = summary
	}
	if authentication, ok := binding.Parameters["authentication"].(string); ok && authentication != "" {
		resource.Authentication = authentication
	}
	return resource
}

// webhookRouteResources reports where each of a workflow's bindings answers.
//
// A webhook answers at its minted route. An API endpoint answers at its
// pattern under its tenant's base (the API host, or the handle), so the handle
// is read — minted on first use — once, and only when the workflow has an
// endpoint at all.
func webhookRouteResources(ctx context.Context, store any, address endpointaddr.Address, tenant repository.TenantScope, bindings []repository.WebhookBinding) ([]WebhookRouteResource, error) {
	resources := make([]WebhookRouteResource, 0, len(bindings))
	handle := ""
	for _, binding := range bindings {
		resource := WebhookRouteResource{NodeID: binding.NodeID, Method: binding.Method, Path: binding.Path, URL: "/webhook/" + binding.Route}
		if binding.Endpoint != nil {
			handles, ok := store.(repository.EndpointRepository)
			if !ok {
				continue
			}
			if handle == "" {
				minted, err := handles.EndpointHandle(ctx, tenant)
				if err != nil {
					return nil, err
				}
				handle = minted
			}
			resource.URL = address.Base(ctx, tenant.ID, handle) + binding.Endpoint.Pattern
		}
		resources = append(resources, resource)
	}
	return resources, nil
}
