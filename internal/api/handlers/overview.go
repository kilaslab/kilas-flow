package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// overviewWindow is how far back the overview's execution counts reach. It is
// fixed, not a parameter: the window is what bounds the cost of the request.
const overviewWindow = 24 * time.Hour

// OverviewResource is the tenant's dashboard summary.
type OverviewResource struct {
	Workflows   OverviewActiveCount `json:"workflows"`
	Schedules   OverviewActiveCount `json:"schedules"`
	Credentials OverviewCount       `json:"credentials"`
	Executions  OverviewExecutions  `json:"executions"`
}

// OverviewCount is how many of one resource the tenant has.
type OverviewCount struct {
	Total int64 `json:"total"`
}

// OverviewActiveCount is a count of a resource that can be switched on.
type OverviewActiveCount struct {
	Total  int64 `json:"total"`
	Active int64 `json:"active" doc:"How many of them are active"`
}

// OverviewExecutions is how the executions that started in the window went.
type OverviewExecutions struct {
	Since          time.Time         `json:"since" doc:"Start of the window: executions that started at or after this instant are counted"`
	WindowHours    int               `json:"windowHours" doc:"Length of the window in hours"`
	Total          int64             `json:"total" doc:"Every execution that started in the window, in any status"`
	Succeeded      int64             `json:"succeeded"`
	Failed         int64             `json:"failed"`
	Running        int64             `json:"running" doc:"Queued, running or cancelling: not finished yet"`
	Waiting        int64             `json:"waiting" doc:"Paused on a wait, an approval or a form"`
	Cancelled      int64             `json:"cancelled"`
	RecentFailures []OverviewFailure `json:"recentFailures" doc:"The newest failed executions of the window, newest first, at most five"`
}

// OverviewFailure is one failed execution of the window.
type OverviewFailure struct {
	ID           string            `json:"id"`
	WorkflowID   string            `json:"workflowId"`
	WorkflowName string            `json:"workflowName,omitempty" doc:"The workflow's current name. Absent when the workflow has since been deleted."`
	Trigger      execution.Trigger `json:"trigger"`
	StartedAt    time.Time         `json:"startedAt"`
	FinishedAt   *time.Time        `json:"finishedAt,omitempty"`
	Error        string            `json:"error,omitempty" doc:"Why it failed, in one sentence, as get-execution gives it in error.message; cut off after 500 characters"`
}

// Overviews serves the dashboard summary.
type Overviews struct {
	store   repository.OverviewRepository
	tenants TenantResolver
}

// NewOverviews builds the overview handler. A nil store answers 503.
func NewOverviews(store repository.OverviewRepository, tenants TenantResolver) *Overviews {
	if tenants == nil {
		tenants = defaultTenantResolver{}
	}
	return &Overviews{store: store, tenants: tenants}
}

type overviewOutput struct{ Body OverviewResource }

// Register mounts the overview operation.
func (handler *Overviews) Register(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "get-overview", Method: http.MethodGet, Path: "/overview",
		Summary: "Get the workspace overview", Tags: []string{"Overview"},
		Description: "Returns the tenant's counts in one request: workflows and schedules with how many are active, credentials, and the executions that started in the last 24 hours by outcome, with the five newest failures. " +
			"The counts are aggregates over the caller's tenant only. The execution figures cover a fixed window so the request costs the same however long the instance has been running.",
	}, handler.Get)
}

// Get reads the caller's tenant's summary.
func (handler *Overviews) Get(ctx context.Context, _ *struct{}) (*overviewOutput, error) {
	if handler.store == nil {
		return nil, huma.Error503ServiceUnavailable("overview unavailable")
	}
	since := time.Now().UTC().Add(-overviewWindow)
	overview, err := handler.store.Overview(ctx, handler.tenants.Resolve(ctx), since)
	if err != nil {
		return nil, serverProblem(ctx, "overview failed", err)
	}

	executions := OverviewExecutions{
		Since: overview.Since, WindowHours: int(overviewWindow / time.Hour),
		Succeeded: overview.Executions[execution.StatusSucceeded],
		Failed:    overview.Executions[execution.StatusFailed],
		Running: overview.Executions[execution.StatusQueued] + overview.Executions[execution.StatusRunning] +
			overview.Executions[execution.StatusCancelling],
		Waiting:        overview.Executions[execution.StatusWaiting],
		Cancelled:      overview.Executions[execution.StatusCancelled],
		RecentFailures: make([]OverviewFailure, 0, len(overview.RecentFailures)),
	}
	for _, total := range overview.Executions {
		executions.Total += total
	}
	for _, failure := range overview.RecentFailures {
		executions.RecentFailures = append(executions.RecentFailures, OverviewFailure{
			ID: failure.ID, WorkflowID: failure.WorkflowID, WorkflowName: failure.WorkflowName,
			Trigger: failure.Trigger, StartedAt: failure.StartedAt, FinishedAt: failure.FinishedAt,
			Error: failureSentence(failure.Error),
		})
	}
	return &overviewOutput{Body: OverviewResource{
		Workflows:   OverviewActiveCount{Total: overview.Workflows, Active: overview.ActiveWorkflows},
		Schedules:   OverviewActiveCount{Total: overview.Schedules, Active: overview.ActiveSchedules},
		Credentials: OverviewCount{Total: overview.Credentials},
		Executions:  executions,
	}}, nil
}

// failureSentenceLimit is enough for any sentence of our own, and keeps a
// service's page of HTML out of a summary.
const failureSentenceLimit = 500

// failureSentence reads the one line out of a recorded error, with the values
// get-execution withholds withheld here too.
func failureSentence(recorded []byte) string {
	var failure struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(execution.Redact(recorded), &failure) != nil {
		return ""
	}
	if sentence := []rune(failure.Message); len(sentence) > failureSentenceLimit {
		return string(sentence[:failureSentenceLimit]) + "…"
	}
	return failure.Message
}
