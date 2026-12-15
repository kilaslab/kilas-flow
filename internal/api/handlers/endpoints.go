package handlers

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/kilaslab/kilas-flow/internal/apiroute"
	"github.com/kilaslab/kilas-flow/internal/endpointdocs"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// EndpointPrefix is where tenant API endpoints are served. It mirrors
// endpoints.Prefix, which this package cannot import without a cycle through
// the webhook pipeline.
const EndpointPrefix = "/endpoints"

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
	URL            string   `json:"url" doc:"The endpoint's address, relative to this instance, with parameters left as :name"`
}

// EndpointListResource is a tenant's API: where it is served and what answers.
type EndpointListResource struct {
	BaseURL string             `json:"baseUrl" doc:"Where this workspace's endpoints are served, relative to this instance: /endpoints/<handle>"`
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
			"with each :name segment filled in by the caller.",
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
	handler.registerRequests(api)
}

type endpointOpenAPIOutput struct {
	Body map[string]any
}

// OpenAPI answers get-endpoints-openapi.
func (handler *Endpoints) OpenAPI(ctx context.Context, _ *struct{}) (*endpointOpenAPIOutput, error) {
	if handler.store == nil {
		return nil, huma.Error503ServiceUnavailable("API endpoints are not available on this instance")
	}
	tenant := handler.tenants.Resolve(ctx)
	handle, err := handler.store.EndpointHandle(ctx, tenant)
	if err != nil {
		return nil, serverProblem(ctx, "could not read the workspace's endpoint address", err)
	}
	bindings, err := handler.store.Endpoints(ctx, tenant)
	if err != nil {
		return nil, serverProblem(ctx, "could not list the workspace's endpoints", err)
	}
	document := endpointdocs.Build(endpointdocs.Options{Title: "API", Server: EndpointPrefix + "/" + handle, Internal: true}, bindings)
	return &endpointOpenAPIOutput{Body: document}, nil
}

// List answers list-endpoints.
func (handler *Endpoints) List(ctx context.Context, _ *struct{}) (*endpointListOutput, error) {
	if handler.store == nil {
		return nil, huma.Error503ServiceUnavailable("API endpoints are not available on this instance")
	}
	tenant := handler.tenants.Resolve(ctx)
	handle, err := handler.store.EndpointHandle(ctx, tenant)
	if err != nil {
		return nil, serverProblem(ctx, "could not read the workspace's endpoint address", err)
	}
	bindings, err := handler.store.Endpoints(ctx, tenant)
	if err != nil {
		return nil, serverProblem(ctx, "could not list the workspace's endpoints", err)
	}
	base := EndpointPrefix + "/" + handle
	items := make([]EndpointResource, 0, len(bindings))
	for _, binding := range bindings {
		items = append(items, endpointResource(base, binding))
	}
	return &endpointListOutput{Body: EndpointListResource{BaseURL: base, Items: items}}, nil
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
// A webhook answers at its minted route. An API endpoint answers under its
// tenant's handle at its pattern, so the handle is read — minted on first use
// — once, and only when the workflow has an endpoint at all.
func webhookRouteResources(ctx context.Context, store any, tenant repository.TenantScope, bindings []repository.WebhookBinding) ([]WebhookRouteResource, error) {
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
			resource.URL = EndpointPrefix + "/" + handle + binding.Endpoint.Pattern
		}
		resources = append(resources, resource)
	}
	return resources, nil
}
