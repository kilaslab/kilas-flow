package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// This file is `/workflows/{id}/webhooks/{nodeId}/listen`: a webhook trigger
// that takes one real request while its workflow is being built.

// What a window is doing.
const (
	listenNone     = "none"
	listenWaiting  = "waiting"
	listenReceived = "received"
)

// defaultListenSeconds is long enough to go to another service and press its
// test button, and short enough that a forgotten window closes soon.
const defaultListenSeconds = 300

// WebhookListenResource is a trigger's window for one request.
type WebhookListenResource struct {
	NodeID string `json:"nodeId" doc:"The trigger node"`
	State  string `json:"state" enum:"none,waiting,received" doc:"none: nobody waits for a request, or the time is over. waiting: the next request to the address is kept. received: it came, and is in request."`
	// URL and Methods say where to send the request and how.
	URL        string     `json:"url" doc:"The trigger's address, the same one that answers once the workflow is active"`
	Methods    []string   `json:"methods" nullable:"false" doc:"The HTTP methods the trigger takes"`
	ExpiresAt  *time.Time `json:"expiresAt,omitempty" doc:"When the window closes or, once a request came, until when it is kept"`
	ReceivedAt *time.Time `json:"receivedAt,omitempty" doc:"When the request came"`
	// Request is an object for every trigger that can wait for one.
	Request json.RawMessage `json:"request,omitempty" doc:"The request as the trigger hands it to the workflow. Secrets in it, such as an Authorization header, read [redacted]. Send it as input to POST /workflows/{id}/run to try the workflow with it."`
	Files   int             `json:"files,omitempty" doc:"How many files the request had. They are not kept."`
}

type webhookListenPathInput struct {
	ID     string `path:"id" minLength:"1" doc:"Workflow identifier"`
	NodeID string `path:"nodeId" minLength:"1" doc:"Trigger node identifier"`
}

type startWebhookListenInput struct {
	ID     string `path:"id" minLength:"1" doc:"Workflow identifier"`
	NodeID string `path:"nodeId" minLength:"1" doc:"Trigger node identifier"`
	Body   *struct {
		Seconds int  `json:"seconds,omitempty" minimum:"10" maximum:"900" doc:"How long to wait for the request. 300 when it is left out."`
		Restart bool `json:"restart,omitempty" doc:"Start over: forget a request that came already, and wait for the next one"`
	}
}

type webhookListenOutput struct {
	Body WebhookListenResource
}

// WithWebhookListens gives the handler the store of these windows, and says
// which trigger types can wait for a request. A nil store answers 503.
func (handler *Workflows) WithWebhookListens(store repository.WebhookListenRepository, listens func(nodeType string) bool) *Workflows {
	handler.listens, handler.canListen = store, listens
	return handler
}

func (handler *Workflows) registerListens(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "listen-for-webhook-request", Method: http.MethodPost, Path: "/workflows/{id}/webhooks/{nodeId}/listen",
		Summary: "Wait for one test request",
		Description: "Lets a webhook trigger of a workflow that is not active take the next request to its address, for 5 minutes or as many seconds as you say. " +
			"The request is checked as it is on an active workflow, kept for 15 minutes, and starts no run. While the trigger waits, and once the request came, a second call answers how it stands, like get-webhook-listen. Send restart to wait for another one. " +
			"The trigger is taken from the latest saved revision. Answers 409 while the workflow is active, because a request then runs it, and 422 for a trigger that has no address of this kind: a form, a chat, an MCP server and an API endpoint.",
		Tags: []string{"Workflows"},
	}, handler.StartListen)
	huma.Register(api, huma.Operation{
		OperationID: "get-webhook-listen", Method: http.MethodGet, Path: "/workflows/{id}/webhooks/{nodeId}/listen",
		Summary:     "Read the test request a webhook got",
		Description: "Says whether the trigger still waits for a test request, and returns the request once it came. Ask every second or two while you wait.",
		Tags:        []string{"Workflows"},
	}, handler.GetListen)
	huma.Register(api, huma.Operation{
		OperationID: "stop-webhook-listen", Method: http.MethodDelete, Path: "/workflows/{id}/webhooks/{nodeId}/listen", DefaultStatus: http.StatusNoContent,
		Summary:     "Stop waiting for a test request",
		Description: "Closes the window and deletes the request it got. Does nothing when there is none.",
		Tags:        []string{"Workflows"},
	}, handler.StopListen)
}

// listenable loads the workflow and its trigger, and refuses a node that cannot
// wait for a request.
func (handler *Workflows) listenable(ctx context.Context, input webhookListenPathInput) (workflow.StoredWorkflow, error) {
	if err := handler.available(false); err != nil {
		return workflow.StoredWorkflow{}, err
	}
	if handler.listens == nil {
		return workflow.StoredWorkflow{}, huma.Error503ServiceUnavailable("waiting for a test request is not available")
	}
	stored, err := handler.workflows.Get(ctx, handler.tenant(ctx), input.ID)
	if err != nil {
		return workflow.StoredWorkflow{}, handler.problem(ctx, err)
	}
	for _, node := range stored.LatestVersion.Document.Nodes {
		if node.ID != input.NodeID {
			continue
		}
		if handler.canListen != nil && !handler.canListen(node.Type) {
			return workflow.StoredWorkflow{}, errCannotListen()
		}
		return stored, nil
	}
	return workflow.StoredWorkflow{}, huma.Error404NotFound("this workflow's latest saved revision has no such node")
}

func errCannotListen() error {
	return huma.Error422UnprocessableEntity("this node cannot wait for a test request: only an enabled Webhook trigger, or a service's trigger that is called at such an address, can")
}

// StartListen opens the window.
func (handler *Workflows) StartListen(ctx context.Context, input *startWebhookListenInput) (*webhookListenOutput, error) {
	stored, err := handler.listenable(ctx, webhookListenPathInput{ID: input.ID, NodeID: input.NodeID})
	if err != nil {
		return nil, err
	}
	if stored.Active {
		return nil, huma.Error409Conflict("this workflow is active, so a request to its address runs it: find the request under Executions, or deactivate the workflow first")
	}
	if input.Body == nil || !input.Body.Restart {
		listen, err := handler.listens.WebhookListen(ctx, handler.tenant(ctx), stored, input.NodeID)
		if err == nil {
			return &webhookListenOutput{Body: webhookListenResource(listen)}, nil
		}
		if !errors.Is(err, repository.ErrNotFound) {
			return nil, handler.problem(ctx, err)
		}
	}
	seconds := defaultListenSeconds
	if input.Body != nil && input.Body.Seconds > 0 {
		seconds = input.Body.Seconds
	}
	listen, err := handler.listens.StartWebhookListen(ctx, handler.tenant(ctx), stored, input.NodeID, time.Duration(seconds)*time.Second)
	if errors.Is(err, repository.ErrNotFound) {
		// The trigger is switched off, has no address, or is an API endpoint.
		return nil, errCannotListen()
	}
	if err != nil {
		return nil, handler.problem(ctx, err)
	}
	return &webhookListenOutput{Body: webhookListenResource(listen)}, nil
}

// GetListen reads the window and what it got.
func (handler *Workflows) GetListen(ctx context.Context, input *webhookListenPathInput) (*webhookListenOutput, error) {
	stored, err := handler.listenable(ctx, *input)
	if err != nil {
		return nil, err
	}
	listen, err := handler.listens.WebhookListen(ctx, handler.tenant(ctx), stored, input.NodeID)
	if errors.Is(err, repository.ErrNotFound) {
		return &webhookListenOutput{Body: WebhookListenResource{NodeID: input.NodeID, State: listenNone, Methods: []string{}}}, nil
	}
	if err != nil {
		return nil, handler.problem(ctx, err)
	}
	return &webhookListenOutput{Body: webhookListenResource(listen)}, nil
}

// StopListen closes the window.
func (handler *Workflows) StopListen(ctx context.Context, input *webhookListenPathInput) (*struct{}, error) {
	stored, err := handler.listenable(ctx, *input)
	if err != nil {
		return nil, err
	}
	if err := handler.listens.StopWebhookListen(ctx, handler.tenant(ctx), stored.ID, input.NodeID); err != nil {
		return nil, handler.problem(ctx, err)
	}
	return nil, nil
}

func webhookListenResource(listen repository.WebhookListen) WebhookListenResource {
	expires := listen.ExpiresAt
	resource := WebhookListenResource{NodeID: listen.NodeID, State: listenWaiting, Methods: make([]string, 0, len(listen.Bindings)), ExpiresAt: &expires}
	for _, binding := range listen.Bindings {
		resource.URL = "/webhook/" + binding.Route
		resource.Methods = append(resource.Methods, binding.Method)
	}
	if listen.ReceivedAt != nil {
		resource.State, resource.ReceivedAt = listenReceived, listen.ReceivedAt
		resource.Request, resource.Files = listen.Item, listen.Files
	}
	return resource
}
