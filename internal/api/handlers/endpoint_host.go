package handlers

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/kilaslab/kilas-flow/internal/endpointaddr"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// EndpointHostResource is the host a workspace's API is served at.
type EndpointHostResource struct {
	Host    string `json:"host" doc:"The workspace's own host, such as api.acme.com; empty when it has none"`
	BaseURL string `json:"baseUrl" doc:"Where the workspace's endpoints are served now: the host when it has one, else as list-endpoints gives it"`
}

type endpointHostBody struct {
	Host string `json:"host" minLength:"1" maxLength:"253" doc:"A host name of the workspace's own, without a scheme, port or path, such as api.acme.com. Point it at this server, or at the proxy in front of it."`
}

type setEndpointHostInput struct {
	Body endpointHostBody
	// requestHost is the host this request was sent to, which is refused as
	// a workspace's host: it answers the dashboard and /api for its caller.
	requestHost string
}

func (input *setEndpointHostInput) Resolve(ctx huma.Context) []error {
	input.requestHost = endpointaddr.Hostname(ctx.Host())
	return nil
}

type endpointHostOutput struct{ Body EndpointHostResource }

type deletedEndpointHostOutput struct {
	Status int `status:"204"`
}

// registerHost mounts the operations that set and clear the workspace's host.
func (handler *Endpoints) registerHost(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "set-endpoint-host", Method: http.MethodPut, Path: "/endpoints/host",
		Summary: "Serve the workspace's API at a host of its own", Tags: []string{"Endpoints"},
		Description: "Serves this workspace's endpoints at the root of a host, such as https://api.acme.com/v1/products, " +
			"in place of the host it had. The host answers the API only: no dashboard and no /api. Every endpoint also stays at " +
			"/endpoints/<handle> on the instance. Point the name at this server, or at the proxy in front of it, which has to pass " +
			"the Host on; the address is given with the scheme and port of the instance's API host, or of the instance. " +
			"A value that is no host name is 422, as are this instance's own host, its API host (endpoints.public_url) and the host " +
			"this request was sent to; a host another workspace is served at is 409. The change applies at once on the process " +
			"that served it and within 2 s on every other.",
	}, handler.SetHost)
	huma.Register(api, huma.Operation{
		OperationID: "delete-endpoint-host", Method: http.MethodDelete, Path: "/endpoints/host", DefaultStatus: http.StatusNoContent,
		Summary: "Stop serving the workspace's API at its own host", Tags: []string{"Endpoints"},
		Description: "The host answers nothing from then on, and another workspace may take it. The endpoints stay at /endpoints/<handle>, " +
			"and at the instance's API host for the workspace it serves. A workspace with no host answers 204 too.",
	}, handler.ClearHost)
}

// SetHost answers set-endpoint-host.
func (handler *Endpoints) SetHost(ctx context.Context, input *setEndpointHostInput) (*endpointHostOutput, error) {
	if handler.hosts == nil {
		return nil, huma.Error503ServiceUnavailable("workspace hosts are not available on this instance")
	}
	host, err := endpointaddr.CheckHost(input.Body.Host)
	if err != nil {
		return nil, huma.Error422UnprocessableEntity("the host is not a host name", &huma.ErrorDetail{
			Location: "body.host", Value: input.Body.Host,
			Message: "give a host name without a scheme, port or path, such as api.acme.com",
		})
	}
	if handler.address.Reserved(host) || host == input.requestHost {
		return nil, huma.Error422UnprocessableEntity("the host is this instance's own", &huma.ErrorDetail{
			Location: "body.host", Value: input.Body.Host,
			Message: "this host serves the instance itself; give a name of the workspace's own",
		})
	}
	tenant := handler.tenants.Resolve(ctx)
	if err := handler.hosts.SetEndpointHost(ctx, tenant, host); err != nil {
		if errors.Is(err, repository.ErrEndpointHostTaken) {
			return nil, huma.Error409Conflict("another workspace is served at this host")
		}
		return nil, serverProblem(ctx, "could not save the workspace's host", err)
	}
	return &endpointHostOutput{Body: EndpointHostResource{Host: host, BaseURL: handler.address.Origin(host)}}, nil
}

// ClearHost answers delete-endpoint-host.
func (handler *Endpoints) ClearHost(ctx context.Context, _ *struct{}) (*deletedEndpointHostOutput, error) {
	if handler.hosts == nil {
		return nil, huma.Error503ServiceUnavailable("workspace hosts are not available on this instance")
	}
	if err := handler.hosts.ClearEndpointHost(ctx, handler.tenants.Resolve(ctx)); err != nil {
		return nil, serverProblem(ctx, "could not clear the workspace's host", err)
	}
	return &deletedEndpointHostOutput{Status: http.StatusNoContent}, nil
}
