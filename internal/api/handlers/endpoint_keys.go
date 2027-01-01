package handlers

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/kilaslab/kilas-flow/internal/repository"
)

// EndpointKeyResource is one of the keys a workspace hands its API's callers.
// It never carries the secret: that exists once, in the create answer.
type EndpointKeyResource struct {
	ID                 string    `json:"id"`
	Name               string    `json:"name" doc:"A label telling keys apart, such as the client it was given to. A workflow reads it as $json.apiKey.name."`
	Prefix             string    `json:"prefix" doc:"The public part of the key, shown so two keys can be told apart. Not a secret."`
	Endpoints          []string  `json:"endpoints" doc:"Endpoints the key may call, as METHOD /v1/path. Empty means every endpoint that uses API key authentication."`
	RateLimitPerMinute int       `json:"rateLimitPerMinute" doc:"Requests a minute this key may make across every endpoint it calls; 0 is no limit of its own."`
	Environment        string    `json:"environment" enum:"production,staging" doc:"The side of the API the key opens. No key opens both."`
	CreatedAt          time.Time `json:"createdAt"`
}

// CreatedEndpointKeyResource is the create answer: the key and, once, its token.
type CreatedEndpointKeyResource struct {
	EndpointKeyResource
	Token string `json:"token" doc:"The whole key, kfk1_…. Shown only in this answer; only a hash is stored, so a lost key is replaced, not recovered."`
}

// EndpointKeys serves the keys a workspace's API endpoints accept.
type EndpointKeys struct {
	store   repository.EndpointKeyRepository
	tenants TenantResolver
}

// NewEndpointKeys builds the handler. A nil store answers 503.
func NewEndpointKeys(store repository.EndpointKeyRepository, tenants TenantResolver) *EndpointKeys {
	if tenants == nil {
		tenants = defaultTenantResolver{}
	}
	return &EndpointKeys{store: store, tenants: tenants}
}

type endpointKeyBody struct {
	Name               string   `json:"name" minLength:"1" maxLength:"64" doc:"A label telling keys apart, at most 64 characters."`
	Endpoints          []string `json:"endpoints,omitempty" maxItems:"100" doc:"Endpoints the key may call, as METHOD /v1/path (parameter names do not matter). Omit for every endpoint."`
	RateLimitPerMinute int      `json:"rateLimitPerMinute,omitempty" minimum:"0" maximum:"100000" doc:"Requests a minute across every endpoint the key calls; 0 or omitted is no limit of its own."`
	Environment        string   `json:"environment,omitempty" enum:"production,staging" doc:"The side of the API the key opens, production when omitted. A staging key is refused by production endpoints, and the other way round."`
}

type createEndpointKeyInput struct{ Body endpointKeyBody }

type endpointKeyPathInput struct {
	ID string `path:"id" minLength:"1" doc:"Endpoint key identifier"`
}

type createdEndpointKeyOutput struct {
	Status   int    `status:"201"`
	Location string `header:"Location"`
	Body     CreatedEndpointKeyResource
}

type endpointKeyListOutput struct{ Body []EndpointKeyResource }

type deletedEndpointKeyOutput struct {
	Status int `status:"204"`
}

// Register mounts the endpoint key operations.
func (handler *EndpointKeys) Register(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "list-endpoint-keys", Method: http.MethodGet, Path: "/endpoint-keys",
		Summary: "List endpoint keys", Tags: []string{"Endpoints"},
		Description: "Returns the keys this workspace's API endpoints accept, newest first, without their secrets. " +
			"The list is not paged: a workspace holds at most 100 keys.",
	}, handler.List)
	huma.Register(api, huma.Operation{
		OperationID: "create-endpoint-key", Method: http.MethodPost, Path: "/endpoint-keys", DefaultStatus: http.StatusCreated,
		Summary: "Create an endpoint key", Tags: []string{"Endpoints"},
		Description: "Mints a key for the callers of this workspace's API endpoints. The answer carries the whole key once; only a hash is kept. " +
			"Callers send it as X-API-Key or Authorization: Bearer to an endpoint whose authentication is API key. " +
			"An endpoint key cannot call this management API.",
	}, handler.Create)
	huma.Register(api, huma.Operation{
		OperationID: "delete-endpoint-key", Method: http.MethodDelete, Path: "/endpoint-keys/{id}", DefaultStatus: http.StatusNoContent,
		Summary: "Delete an endpoint key", Tags: []string{"Endpoints"},
		Description: "Revokes a key: a caller holding it is refused with 401 from the next request on.",
	}, handler.Delete)
}

// List answers list-endpoint-keys.
func (handler *EndpointKeys) List(ctx context.Context, _ *struct{}) (*endpointKeyListOutput, error) {
	if handler.store == nil {
		return nil, huma.Error503ServiceUnavailable("endpoint keys are not available on this instance")
	}
	keys, err := handler.store.ListEndpointKeys(ctx, handler.tenants.Resolve(ctx))
	if err != nil {
		return nil, handler.problem(ctx, err)
	}
	resources := make([]EndpointKeyResource, 0, len(keys))
	for _, key := range keys {
		resources = append(resources, endpointKeyResource(key))
	}
	return &endpointKeyListOutput{Body: resources}, nil
}

// Create answers create-endpoint-key.
func (handler *EndpointKeys) Create(ctx context.Context, input *createEndpointKeyInput) (*createdEndpointKeyOutput, error) {
	if handler.store == nil {
		return nil, huma.Error503ServiceUnavailable("endpoint keys are not available on this instance")
	}
	key, token, err := handler.store.CreateEndpointKey(ctx, handler.tenants.Resolve(ctx), repository.EndpointKeySpec{
		Name: input.Body.Name, Endpoints: input.Body.Endpoints, RateLimitPerMinute: input.Body.RateLimitPerMinute,
		Staging: input.Body.Environment == repository.EnvironmentStaging,
	})
	if err != nil {
		return nil, handler.problem(ctx, err)
	}
	return &createdEndpointKeyOutput{
		Status: http.StatusCreated, Location: "/api/v1/endpoint-keys/" + key.ID,
		Body: CreatedEndpointKeyResource{EndpointKeyResource: endpointKeyResource(key), Token: token},
	}, nil
}

// Delete answers delete-endpoint-key.
func (handler *EndpointKeys) Delete(ctx context.Context, input *endpointKeyPathInput) (*deletedEndpointKeyOutput, error) {
	if handler.store == nil {
		return nil, huma.Error503ServiceUnavailable("endpoint keys are not available on this instance")
	}
	if err := handler.store.DeleteEndpointKey(ctx, handler.tenants.Resolve(ctx), input.ID); err != nil {
		return nil, handler.problem(ctx, err)
	}
	return &deletedEndpointKeyOutput{Status: http.StatusNoContent}, nil
}

func (handler *EndpointKeys) problem(ctx context.Context, err error) error {
	switch {
	case errors.Is(err, repository.ErrNotFound):
		return huma.Error404NotFound("endpoint key not found")
	case errors.Is(err, repository.ErrEndpointKeyInvalid):
		return invalidProblem(err, strings.TrimPrefix(err.Error(), repository.ErrEndpointKeyInvalid.Error()+": "))
	case internalFailure(err) || connectionLost(err):
		return serverProblem(ctx, "endpoint key operation failed", err)
	default:
		return invalidProblem(err, err.Error())
	}
}

func endpointKeyResource(key repository.EndpointKey) EndpointKeyResource {
	endpoints := key.Endpoints
	if endpoints == nil {
		endpoints = []string{}
	}
	environment := repository.EnvironmentProduction
	if key.Staging {
		environment = repository.EnvironmentStaging
	}
	return EndpointKeyResource{
		ID: key.ID, Name: key.Name, Prefix: key.Prefix, Endpoints: endpoints,
		RateLimitPerMinute: key.RateLimitPerMinute, Environment: environment, CreatedAt: key.CreatedAt,
	}
}
