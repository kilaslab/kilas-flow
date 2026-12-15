package handlers

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/kilaslab/kilas-flow/internal/repository"
)

// WithRequests serves the endpoint request log's stats and listing.
func (handler *Endpoints) WithRequests(requests repository.EndpointRequestRepository) *Endpoints {
	handler.requests = requests
	return handler
}

// The windows the stats read, by name.
var endpointStatsWindows = map[string]time.Duration{
	"1h":  time.Hour,
	"24h": 24 * time.Hour,
	"7d":  7 * 24 * time.Hour,
}

// EndpointStatsResource is one route's requests over the window.
type EndpointStatsResource struct {
	Method       string    `json:"method" doc:"The request method, as the caller sent it (HEAD is its own row)"`
	Pattern      string    `json:"pattern" doc:"The route's path pattern with the version, as in /v1/users/:id"`
	WorkflowID   string    `json:"workflowId" doc:"The workflow that answered the route's latest request"`
	NodeID       string    `json:"nodeId"`
	Requests     int64     `json:"requests" doc:"Requests answered in the window, refused ones included"`
	ClientErrors int64     `json:"clientErrors" doc:"Requests answered with a 4xx status"`
	ServerErrors int64     `json:"serverErrors" doc:"Requests answered with a 5xx status"`
	P50Ms        int64     `json:"p50Ms" doc:"Median time to answer, in milliseconds"`
	P95Ms        int64     `json:"p95Ms" doc:"95th percentile time to answer, in milliseconds"`
	LastAt       time.Time `json:"lastAt" doc:"When the route last answered"`
}

// EndpointStatsListResource is every route's stats over one window.
type EndpointStatsListResource struct {
	Window  string                  `json:"window" enum:"1h,24h,7d"`
	Since   time.Time               `json:"since" doc:"Start of the window"`
	Sampled bool                    `json:"sampled" doc:"True when the window held more requests than are read for the latency figures, which then come from the newest ones; the counts are always exact"`
	Items   []EndpointStatsResource `json:"items" doc:"One row for each route called in the window, ordered by pattern then method"`
}

type endpointStatsInput struct {
	Window string `query:"window" enum:"1h,24h,7d" default:"24h" doc:"How far back to count"`
}

type endpointStatsOutput struct {
	Body EndpointStatsListResource
}

// EndpointRequestResource is one request an endpoint answered.
type EndpointRequestResource struct {
	ID                int64     `json:"id"`
	At                time.Time `json:"at" doc:"When the request arrived"`
	Method            string    `json:"method"`
	Pattern           string    `json:"pattern" doc:"The route it matched, not the path the caller sent"`
	Status            int       `json:"status" doc:"The status the caller got; 499 means the caller went away before the answer"`
	DurationMs        int64     `json:"durationMs" doc:"Time to answer, in milliseconds"`
	KeyPrefix         string    `json:"keyPrefix" doc:"Public prefix of the endpoint key the caller used, empty when none was checked"`
	ExecutionID       string    `json:"executionId" doc:"The run the request started, empty when it was answered before one was queued"`
	WorkflowID        string    `json:"workflowId"`
	WorkflowVersionID string    `json:"workflowVersionId" doc:"The published version that served the request"`
	NodeID            string    `json:"nodeId"`
}

// EndpointRequestListResource is a page of requests, newest first.
type EndpointRequestListResource struct {
	Items []EndpointRequestResource `json:"items"`
	Next  *int64                    `json:"next" doc:"Pass as before for the next, older page; null on the last page"`
}

type endpointRequestsInput struct {
	Method  string `query:"method" maxLength:"16" doc:"Only this request method"`
	Pattern string `query:"pattern" maxLength:"255" doc:"Only this route, as its pattern: /v1/users/:id"`
	Outcome string `query:"outcome" enum:"success,clientError,serverError" doc:"Only requests answered below 400, with a 4xx, or with a 5xx"`
	Before  int64  `query:"before" minimum:"0" doc:"Only requests older than this id"`
	Limit   int    `query:"limit" minimum:"1" maximum:"100" default:"50" doc:"Requests to return"`
}

type endpointRequestsOutput struct {
	Body EndpointRequestListResource
}

func (handler *Endpoints) registerRequests(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "get-endpoint-stats", Method: http.MethodGet, Path: "/endpoints/stats",
		Summary: "Get each API endpoint's request stats", Tags: []string{"Endpoints"},
		Description: "Counts the requests each route answered in the window, how many got a 4xx or a 5xx, " +
			"and its median and 95th percentile time to answer. Requests refused before a run (a missing key, a 400, a 429) count too. " +
			"Requests are kept for seven days; a path no route matches is not counted.",
	}, handler.Stats)
	huma.Register(api, huma.Operation{
		OperationID: "list-endpoint-requests", Method: http.MethodGet, Path: "/endpoints/requests",
		Summary: "List requests API endpoints answered", Tags: []string{"Endpoints"},
		Description: "Lists requests most recently answered first: when, which route, the status, the time to answer, the key prefix and the run it started. " +
			"No body, header, query or path value is kept. Requests are kept for seven days.",
	}, handler.Requests)
}

// Stats answers get-endpoint-stats.
func (handler *Endpoints) Stats(ctx context.Context, input *endpointStatsInput) (*endpointStatsOutput, error) {
	if handler.requests == nil {
		return nil, huma.Error503ServiceUnavailable("The endpoint request log is not available on this instance")
	}
	window := input.Window
	if window == "" {
		window = "24h"
	}
	length, ok := endpointStatsWindows[window]
	if !ok {
		return nil, huma.Error422UnprocessableEntity("window must be 1h, 24h or 7d")
	}
	summary, err := handler.requests.EndpointRequestStats(ctx, handler.tenants.Resolve(ctx), time.Now().Add(-length))
	if err != nil {
		return nil, serverProblem(ctx, "could not read the endpoint request stats", err)
	}
	body := EndpointStatsListResource{Window: window, Since: summary.Since, Sampled: summary.Sampled, Items: make([]EndpointStatsResource, 0, len(summary.Items))}
	for _, item := range summary.Items {
		body.Items = append(body.Items, EndpointStatsResource{
			Method: item.Method, Pattern: item.Pattern, WorkflowID: item.WorkflowID, NodeID: item.NodeID,
			Requests: item.Requests, ClientErrors: item.ClientErrors, ServerErrors: item.ServerErrors,
			P50Ms: item.P50MS, P95Ms: item.P95MS, LastAt: item.LastAt,
		})
	}
	return &endpointStatsOutput{Body: body}, nil
}

// Requests answers list-endpoint-requests.
func (handler *Endpoints) Requests(ctx context.Context, input *endpointRequestsInput) (*endpointRequestsOutput, error) {
	if handler.requests == nil {
		return nil, huma.Error503ServiceUnavailable("The endpoint request log is not available on this instance")
	}
	limit := input.Limit
	if limit == 0 {
		limit = 50
	}
	rows, err := handler.requests.EndpointRequests(ctx, handler.tenants.Resolve(ctx), repository.EndpointRequestFilter{
		Method: input.Method, Pattern: input.Pattern, Outcome: repository.EndpointRequestOutcome(input.Outcome),
		Before: input.Before, Limit: limit + 1,
	})
	if err != nil {
		return nil, serverProblem(ctx, "could not list the endpoint requests", err)
	}
	body := EndpointRequestListResource{Items: make([]EndpointRequestResource, 0, min(len(rows), limit))}
	for index, row := range rows {
		if index == limit {
			next := body.Items[limit-1].ID
			body.Next = &next
			break
		}
		body.Items = append(body.Items, EndpointRequestResource{
			ID: row.ID, At: row.At, Method: row.Method, Pattern: row.Pattern, Status: row.Status, DurationMs: row.DurationMS,
			KeyPrefix: row.KeyPrefix, ExecutionID: row.ExecutionID, WorkflowID: row.WorkflowID,
			WorkflowVersionID: row.WorkflowVersionID, NodeID: row.NodeID,
		})
	}
	return &endpointRequestsOutput{Body: body}, nil
}
