package handlers

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/kilaslab/kilas-flow/internal/endpointaddr"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// EndpointHostResource is the host a workspace's API is served at.
type EndpointHostResource struct {
	Host    string                     `json:"host" doc:"The workspace's own host, such as api.acme.com; empty when it has none"`
	BaseURL string                     `json:"baseUrl" doc:"Where the workspace's endpoints are served now: the host when it has one, else as list-endpoints gives it"`
	Proof   *EndpointHostProofResource `json:"proof,omitempty" doc:"The DNS record that proves the host is the workspace's own. Left out when it needs none: a name under .localhost, and the server's own workspace when server.public_url is set or sign-in is off"`
}

// EndpointHostProofResource is the DNS record a workspace proves a host with.
type EndpointHostProofResource struct {
	Type  string `json:"type" doc:"The record's type: TXT"`
	Name  string `json:"name" doc:"The record's full name, such as _kilasflow.api.acme.com"`
	Value string `json:"value" doc:"The record's value"`
	Found bool   `json:"found" doc:"Whether the DNS gives the record now. A new one can take some minutes to show. False, too, when the DNS gives no answer"`
}

// HeldEndpointHostResource is one workspace's host as the operator sees it.
type HeldEndpointHostResource struct {
	Host      string     `json:"host"`
	TenantID  string     `json:"tenantId"`
	ProvenAt  *time.Time `json:"provenAt,omitempty" doc:"When the workspace's DNS record was found. Left out for a host that needed none, and for one that was set before a record was asked for, which is not served until it is set again"`
	CreatedAt time.Time  `json:"createdAt"`
}

type endpointHostBody struct {
	Host string `json:"host" minLength:"1" maxLength:"242" doc:"A host name of the workspace's own, without a scheme, port or path, such as api.acme.com. Point it at this server, or at the proxy in front of it."`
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

type getEndpointHostInput struct {
	Host string `query:"host" maxLength:"242" doc:"A host the workspace may set, to read its DNS record first. Left out, the one it has"`
}

type endpointHostOutput struct{ Body EndpointHostResource }

type deletedEndpointHostOutput struct {
	Status int `status:"204"`
}

type listEndpointHostsOutput struct {
	Body struct {
		Items []HeldEndpointHostResource `json:"items"`
	}
}

type removeEndpointHostInput struct {
	Host string `path:"host" doc:"The host, such as api.acme.com"`
}

// registerHost mounts the operations on the workspace's host, and the
// operator's on all of them.
func (handler *Endpoints) registerHost(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "get-endpoint-host", Method: http.MethodGet, Path: "/endpoints/host",
		Summary: "Read the workspace's API host and its DNS record", Tags: []string{"Endpoints"},
		Description: "Gives the host this workspace's API is served at, and the DNS record that proves it. With `host`, gives the record " +
			"for a host the workspace may set, and whether the DNS has it. Changes nothing.",
	}, handler.GetHost)
	huma.Register(api, huma.Operation{
		OperationID: "set-endpoint-host", Method: http.MethodPut, Path: "/endpoints/host",
		Summary: "Serve the workspace's API at a host of its own", Tags: []string{"Endpoints"},
		Description: "Serves this workspace's endpoints at the root of a host, such as https://api.acme.com/v1/products, " +
			"in place of the host it had. The host answers the API only: no dashboard and no /api. Every endpoint also stays at " +
			"/endpoints/<handle> on the instance. Point the name at this server, or at the proxy in front of it, which has to pass " +
			"the Host on; the address is given with the scheme and port of the instance's API host, or of the instance.\n\n" +
			"The workspace proves the host with a DNS record that get-endpoint-host names, looked up here and not on every request. " +
			"Without it the answer is 422, with the record in `errors[0].value`. The server's own workspace needs none when server.public_url is set or sign-in is off. " +
			"A value that is no host name is 422, as are this instance's own host, its API host (endpoints.public_url) and the host " +
			"this request was sent to. A host another workspace proved is 409 while that workspace's record is there. " +
			"403 when the operator turned workspace hosts off. The change applies at once on the process " +
			"that served it and within 2 s on every other.",
	}, handler.SetHost)
	huma.Register(api, huma.Operation{
		OperationID: "delete-endpoint-host", Method: http.MethodDelete, Path: "/endpoints/host", DefaultStatus: http.StatusNoContent,
		Summary: "Stop serving the workspace's API at its own host", Tags: []string{"Endpoints"},
		Description: "The host answers this API no more, and another workspace may take it. While the name still points at the server it " +
			"opens the server itself, like any other name that does, so take its DNS records away too. The endpoints stay at " +
			"/endpoints/<handle>, and at the instance's API host for the workspace it serves. A workspace with no host answers 204 too.",
	}, handler.ClearHost)
	huma.Register(api, huma.Operation{
		OperationID: "list-endpoint-hosts", Method: http.MethodGet, Path: "/endpoint-hosts",
		Summary: "List every workspace's API host", Tags: []string{"Admin"},
		Description: "Every host a workspace set for its API, by name, with the workspace that has it. " + operatorNote,
	}, handler.ListHosts)
	huma.Register(api, huma.Operation{
		OperationID: "remove-endpoint-host", Method: http.MethodDelete, Path: "/endpoint-hosts/{host}", DefaultStatus: http.StatusNoContent,
		Summary: "Take a host from the workspace that has it", Tags: []string{"Admin"},
		Description: "The workspace's API stays at its handle. The workspace may set the host again when it can prove it: " +
			"endpoints.workspace_hosts turns that off for all. " + operatorNote,
	}, handler.RemoveHost)
}

// hostsReady is why no operation on a host can be answered, or nil.
func (handler *Endpoints) hostsReady() error {
	if handler.hosts == nil {
		return huma.Error503ServiceUnavailable("workspace hosts are not available on this instance")
	}
	return nil
}

// checkedHost reads the host a request names.
func (handler *Endpoints) checkedHost(raw, requestHost string) (string, error) {
	host, err := endpointaddr.CheckHost(raw)
	if err != nil {
		return "", huma.Error422UnprocessableEntity("the host is not a host name", &huma.ErrorDetail{
			Location: "body.host", Value: raw,
			Message: "give a host name without a scheme, port or path, such as api.acme.com",
		})
	}
	if handler.address.Reserved(host) || host == requestHost {
		return "", huma.Error422UnprocessableEntity("the host is this instance's own", &huma.ErrorDetail{
			Location: "body.host", Value: raw,
			Message: "this host serves the instance itself; give a name of the workspace's own",
		})
	}
	return host, nil
}

// errNoDNS is a DNS that gives no answer about a record.
var errNoDNS = errors.New("the DNS gave no answer")

// proofOf is the record the workspace proves a host with, looked up now. Nil is
// a host that needs none. The record comes with errNoDNS too, as not found.
func (handler *Endpoints) proofOf(ctx context.Context, tenant repository.TenantScope, host string) (*EndpointHostProofResource, error) {
	if !endpointaddr.NeedsProof(host, tenant.ID, handler.hostPolicy.Exempt) {
		return nil, nil
	}
	handle, err := handler.store.EndpointHandle(ctx, tenant)
	if err != nil {
		return nil, serverProblem(ctx, "could not read the workspace's endpoint handle", err)
	}
	record := endpointaddr.ProofOf(host, handle)
	proof := &EndpointHostProofResource{Type: "TXT", Name: record.Name, Value: record.Value}
	if proof.Found, err = record.Found(ctx, handler.dns.For(tenant.ID)); err != nil {
		return proof, errNoDNS
	}
	return proof, nil
}

// GetHost answers get-endpoint-host.
func (handler *Endpoints) GetHost(ctx context.Context, input *getEndpointHostInput) (*endpointHostOutput, error) {
	if err := handler.hostsReady(); err != nil {
		return nil, err
	}
	tenant := handler.tenants.Resolve(ctx)
	handle, err := handler.store.EndpointHandle(ctx, tenant)
	if err != nil {
		return nil, serverProblem(ctx, "could not read the workspace's endpoint handle", err)
	}
	held, err := handler.hosts.EndpointHosts(ctx)
	if err != nil {
		return nil, serverProblem(ctx, "could not read the workspace's host", err)
	}
	answer := EndpointHostResource{BaseURL: handler.address.Base(ctx, tenant.ID, handle)}
	if own := slices.IndexFunc(held, func(host repository.EndpointHost) bool { return host.TenantID == tenant.ID }); own >= 0 {
		answer.Host = held[own].Host
	}
	asked := answer.Host
	if input.Host != "" {
		if asked, err = handler.checkedHost(input.Host, ""); err != nil {
			return nil, err
		}
	}
	if asked != "" {
		// What record to make is known whatever the DNS says.
		if answer.Proof, err = handler.proofOf(ctx, tenant, asked); err != nil && !errors.Is(err, errNoDNS) {
			return nil, err
		}
	}
	return &endpointHostOutput{Body: answer}, nil
}

// SetHost answers set-endpoint-host.
func (handler *Endpoints) SetHost(ctx context.Context, input *setEndpointHostInput) (*endpointHostOutput, error) {
	if err := handler.hostsReady(); err != nil {
		return nil, err
	}
	if handler.hostPolicy.Off {
		return nil, huma.Error403Forbidden("the operator of this server turned off hosts of a workspace's own")
	}
	host, err := handler.checkedHost(input.Body.Host, input.requestHost)
	if err != nil {
		return nil, err
	}
	tenant := handler.tenants.Resolve(ctx)
	proof, err := handler.proofOf(ctx, tenant, host)
	if errors.Is(err, errNoDNS) {
		return nil, huma.Error503ServiceUnavailable("the DNS gave no answer about " + proof.Name + ": try again")
	}
	if err != nil {
		return nil, err
	}
	if proof != nil && !proof.Found {
		detail := "prove that " + host + " is this workspace's: make a TXT record named " + proof.Name + " with the value " + proof.Value +
			", then set the host again; a new record can take some minutes to show"
		if tenant.ID == handler.hostPolicy.Home {
			detail += ". The server's own workspace needs no record once server.public_url is set"
		}
		return nil, huma.Error422UnprocessableEntity(detail,
			&huma.ErrorDetail{Location: "body.host", Value: proof, Message: "the DNS has no such record"},
		)
	}
	claim := repository.EndpointHostClaim{Host: host, Proven: proof != nil}
	if claim.Proven {
		if claim.From, err = handler.holderWithoutProof(ctx, tenant.ID, host); err != nil {
			return nil, err
		}
	}
	if err := handler.hosts.SetEndpointHost(ctx, tenant, claim); err != nil {
		if errors.Is(err, repository.ErrEndpointHostTaken) {
			return nil, huma.Error409Conflict("another workspace is served at this host")
		}
		return nil, serverProblem(ctx, "could not save the workspace's host", err)
	}
	return &endpointHostOutput{Body: EndpointHostResource{Host: host, BaseURL: handler.address.Origin(host), Proof: proof}}, nil
}

// holderWithoutProof is the workspace that has a host and can't show that it is
// its own, or "": it never proved it, or its record is gone since, as when a
// domain was sold.
func (handler *Endpoints) holderWithoutProof(ctx context.Context, tenantID, host string) (string, error) {
	held, err := handler.hosts.EndpointHosts(ctx)
	if err != nil {
		return "", serverProblem(ctx, "could not read the workspaces' hosts", err)
	}
	for _, holder := range held {
		if holder.Host != host || holder.TenantID == tenantID {
			continue
		}
		if holder.ProvenAt == nil {
			return holder.TenantID, nil
		}
		handle, err := handler.store.EndpointHandle(ctx, repository.TenantScope{ID: holder.TenantID})
		if err != nil {
			return "", serverProblem(ctx, "could not read the workspaces' hosts", err)
		}
		// A DNS that gives no answer leaves the host where it is.
		if found, err := endpointaddr.ProofOf(host, handle).Found(ctx, handler.dns.For(tenantID)); err == nil && !found {
			return holder.TenantID, nil
		}
	}
	return "", nil
}

// ClearHost answers delete-endpoint-host.
func (handler *Endpoints) ClearHost(ctx context.Context, _ *struct{}) (*deletedEndpointHostOutput, error) {
	if err := handler.hostsReady(); err != nil {
		return nil, err
	}
	if err := handler.hosts.ClearEndpointHost(ctx, handler.tenants.Resolve(ctx)); err != nil {
		return nil, serverProblem(ctx, "could not clear the workspace's host", err)
	}
	return &deletedEndpointHostOutput{Status: http.StatusNoContent}, nil
}

// ListHosts answers list-endpoint-hosts.
func (handler *Endpoints) ListHosts(ctx context.Context, _ *struct{}) (*listEndpointHostsOutput, error) {
	if err := operatorOnly(ctx); err != nil {
		return nil, err
	}
	if err := handler.hostsReady(); err != nil {
		return nil, err
	}
	held, err := handler.hosts.EndpointHosts(ctx)
	if err != nil {
		return nil, serverProblem(ctx, "could not list the workspaces' hosts", err)
	}
	out := &listEndpointHostsOutput{}
	out.Body.Items = make([]HeldEndpointHostResource, 0, len(held))
	for _, host := range held {
		out.Body.Items = append(out.Body.Items, HeldEndpointHostResource(host))
	}
	return out, nil
}

// RemoveHost answers remove-endpoint-host.
func (handler *Endpoints) RemoveHost(ctx context.Context, input *removeEndpointHostInput) (*deletedEndpointHostOutput, error) {
	if err := operatorOnly(ctx); err != nil {
		return nil, err
	}
	if err := handler.hostsReady(); err != nil {
		return nil, err
	}
	if err := handler.hosts.RemoveEndpointHost(ctx, endpointaddr.Hostname(input.Host)); err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return nil, huma.Error404NotFound("no workspace has this host")
		}
		return nil, serverProblem(ctx, "could not remove the host", err)
	}
	return &deletedEndpointHostOutput{Status: http.StatusNoContent}, nil
}
