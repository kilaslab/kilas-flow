package handlers

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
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
	Sampled bool                    `json:"sampled" doc:"True when the window held more requests than are read for the latency figures, which then come from the newest ones; the counts are never sampled"`
	Missing int64                   `json:"missing" doc:"Requests of the window that are in none of these figures: they were answered, but the database did not keep up and they could not be logged. 0 but for a flood or a database that stood still"`
	Items   []EndpointStatsResource `json:"items" doc:"One row for each route called in the window, ordered by pattern then method"`
}

type endpointStatsInput struct {
	environmentInput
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
	Items []EndpointRequestResource    `json:"items"`
	Next  *string                      `json:"next" doc:"Pass as before for the next, older page; null on the last page"`
	Gaps  []EndpointRequestGapResource `json:"gaps" doc:"Where requests are missing between the ones on this page, newest first: they were answered, but the database did not keep up and they could not be logged. Whichever filter is set, a gap counts the requests of every route"`
}

// EndpointRequestGapResource is a stretch of the log with requests missing.
type EndpointRequestGapResource struct {
	From     time.Time `json:"from" doc:"Start of the first minute with requests missing"`
	To       time.Time `json:"to" doc:"End of the last one"`
	Requests int64     `json:"requests" doc:"How many are missing"`
}

type endpointRequestsInput struct {
	environmentInput
	Method  string `query:"method" maxLength:"16" doc:"Only this request method"`
	Pattern string `query:"pattern" maxLength:"255" doc:"Only this route, as its pattern: /v1/users/:id"`
	Outcome string `query:"outcome" enum:"success,clientError,serverError" doc:"Only requests answered below 400, with a 4xx, or with a 5xx"`
	Before  string `query:"before" pattern:"^[1-9][0-9]{0,17}-[0-9]{1,17}$" doc:"Opaque cursor: the next of the page before, for the requests older than that page"`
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
			"Requests are kept for seven days; a path no route matches is not counted. " +
			"missing says how many requests of the window could not be logged and are in no figure.",
	}, handler.Stats)
	huma.Register(api, huma.Operation{
		OperationID: "list-endpoint-requests", Method: http.MethodGet, Path: "/endpoints/requests",
		Summary: "List requests API endpoints answered", Tags: []string{"Endpoints"},
		Description: "Lists requests most recently answered first: when, which route, the status, the time to answer, the key prefix and the run it started. " +
			"No body, header, query or path value is kept. Requests are kept for seven days. " +
			"gaps says where requests could not be logged, and how many.",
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
	summary, err := handler.requests.EndpointRequestStats(ctx, handler.tenants.Resolve(ctx), time.Now().Add(-length), input.staging())
	if err != nil {
		return nil, serverProblem(ctx, "could not read the endpoint request stats", err)
	}
	body := EndpointStatsListResource{Window: window, Since: summary.Since, Sampled: summary.Sampled, Missing: summary.Missing, Items: make([]EndpointStatsResource, 0, len(summary.Items))}
	for _, item := range summary.Items {
		workflowID, _ := sideOf(item.WorkflowID)
		body.Items = append(body.Items, EndpointStatsResource{
			Method: item.Method, Pattern: item.Pattern, WorkflowID: workflowID, NodeID: item.NodeID,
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
	before, span, err := parseRequestCursor(input.Before)
	if err != nil {
		return nil, huma.Error422UnprocessableEntity("before must be the next of an earlier page")
	}
	tenant := handler.tenants.Resolve(ctx)
	rows, err := handler.requests.EndpointRequests(ctx, tenant, repository.EndpointRequestFilter{
		Staging: input.staging(), Method: input.Method, Pattern: input.Pattern, Outcome: repository.EndpointRequestOutcome(input.Outcome),
		Before: before, Limit: limit + 1,
	})
	if err != nil {
		return nil, serverProblem(ctx, "could not list the endpoint requests", err)
	}
	more := len(rows) > limit
	rows = rows[:min(len(rows), limit)]
	body := EndpointRequestListResource{Items: make([]EndpointRequestResource, 0, len(rows))}
	for _, row := range rows {
		workflowID, _ := sideOf(row.WorkflowID)
		body.Items = append(body.Items, EndpointRequestResource{
			ID: row.ID, At: row.At, Method: row.Method, Pattern: row.Pattern, Status: row.Status, DurationMs: row.DurationMS,
			KeyPrefix: row.KeyPrefix, ExecutionID: row.ExecutionID, WorkflowID: workflowID,
			WorkflowVersionID: row.WorkflowVersionID, NodeID: row.NodeID,
		})
	}
	if more {
		span.From = oldestRequest(span.To, rows)
		next := requestCursor(rows[limit-1].ID, span.From)
		body.Next = &next
	}
	minutes, err := handler.requests.EndpointRequestGaps(ctx, tenant, span)
	if err != nil {
		return nil, serverProblem(ctx, "could not list the endpoint requests", err)
	}
	body.Gaps = mergeRequestGaps(minutes, body.Items)
	return &endpointRequestsOutput{Body: body}, nil
}

// A page's cursor is the id of its last request and the time its gaps end at.
// The requests go by id, the order they were answered in, and a slow one arrived
// before others above it: the last one's own time would have a gap on two pages,
// or on none.
func requestCursor(id int64, gapsUntil time.Time) string {
	return fmt.Sprintf("%d-%d", id, gapsUntil.UnixMicro())
}

// parseRequestCursor is the id to list requests before, and where the gaps of
// that page begin. Without a cursor both are open.
func parseRequestCursor(cursor string) (int64, repository.EndpointRequestSpan, error) {
	if cursor == "" {
		return 0, repository.EndpointRequestSpan{}, nil
	}
	first, second, _ := strings.Cut(cursor, "-")
	id, err := strconv.ParseInt(first, 10, 64)
	if err != nil {
		return 0, repository.EndpointRequestSpan{}, err
	}
	at, err := strconv.ParseInt(second, 10, 64)
	if err != nil {
		return 0, repository.EndpointRequestSpan{}, err
	}
	return id, repository.EndpointRequestSpan{To: time.UnixMicro(at).UTC()}, nil
}

// oldestRequest is the time up to which a page tells of gaps, the next page
// telling of the older ones: that of its oldest request, and never later than
// the pages before it got to.
func oldestRequest(reached time.Time, rows []repository.EndpointRequest) time.Time {
	for _, row := range rows {
		if reached.IsZero() || row.At.Before(reached) {
			reached = row.At
		}
	}
	return reached
}

// mergeRequestGaps joins the minutes with no request of the page between them,
// so a page never has more gaps than places for one. Both lists are newest
// first.
func mergeRequestGaps(minutes []repository.EndpointRequestGap, items []EndpointRequestResource) []EndpointRequestGapResource {
	gaps := []EndpointRequestGapResource{}
	place, previous := 0, -1
	for _, minute := range minutes {
		for place < len(items) && !items[place].At.Before(minute.At) {
			place++
		}
		if place != previous {
			gaps, previous = append(gaps, EndpointRequestGapResource{To: minute.At.Add(time.Minute)}), place
		}
		gap := &gaps[len(gaps)-1]
		gap.From = minute.At
		gap.Requests += minute.Requests
	}
	return gaps
}
