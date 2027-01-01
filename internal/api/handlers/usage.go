package handlers

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// usageMaxDays is the longest range one usage read covers. It bounds the cost
// of the request; a longer report is several reads.
const usageMaxDays = 400

// UsageResource is a tenant's metered usage over a range of UTC days.
type UsageResource struct {
	From        string      `json:"from" format:"date" doc:"First day of the range, inclusive, as a UTC date"`
	To          string      `json:"to" format:"date" doc:"Last day of the range, inclusive, as a UTC date"`
	Granularity string      `json:"granularity" enum:"day,month,total" doc:"How the rows are grouped"`
	Totals      UsageTotals `json:"totals" doc:"The whole range summed"`
	// Whatever the range is, because the question is asked now.
	MonthlyLimit *UsageMonthlyLimit `json:"monthlyLimit,omitempty" doc:"How much of limits.maxExecutionsPerMonth the tenant has used in the current UTC month, whatever range was asked for. Absent for a tenant without that limit."`
	Executions   []UsageExecutions  `json:"executions" doc:"Executions by period, trigger and final status, ordered by period, then trigger, then status"`
	Models       []UsageModelTokens `json:"models" doc:"Model calls by period and model name, ordered by period, then model"`
}

// UsageMonthlyLimit is where a tenant stands with its runs of this month.
type UsageMonthlyLimit struct {
	Limit    int64     `json:"limit" doc:"Runs the tenant may have in a UTC month"`
	Used     int64     `json:"used" doc:"Runs of this month: those that ended in it, and those that began in it and have not ended. Every trigger counts but manual and subworkflow."`
	Reached  bool      `json:"reached" doc:"True while the tenant's workflows start no runs by themselves"`
	ResetsAt time.Time `json:"resetsAt" doc:"When the next month begins"`
}

// MonthlyRunsReader reads where a tenant stands with its limit of runs a month, nil
// without one. The engine's Service implements it.
type MonthlyRunsReader interface {
	MonthlyRuns(ctx context.Context, tenantID string) (*execution.MonthlyRuns, error)
}

// UsageTotals sums a usage read.
type UsageTotals struct {
	Executions       int64 `json:"executions" doc:"Executions that ended in the range, in any final status"`
	Succeeded        int64 `json:"succeeded"`
	Failed           int64 `json:"failed"`
	Cancelled        int64 `json:"cancelled"`
	DurationMs       int64 `json:"durationMs" doc:"Wall time of those executions, from queueing to their end, in milliseconds"`
	NodeRuns         int64 `json:"nodeRuns" doc:"Node runs those executions recorded"`
	ModelCalls       int64 `json:"modelCalls"`
	PromptTokens     int64 `json:"promptTokens"`
	CompletionTokens int64 `json:"completionTokens"`
	TotalTokens      int64 `json:"totalTokens"`
}

// UsageExecutions is the executions of one period with one trigger that ended
// in one status.
type UsageExecutions struct {
	Period     string            `json:"period" doc:"YYYY-MM-DD for day, YYYY-MM for month, or total"`
	Trigger    execution.Trigger `json:"trigger"`
	Status     execution.Status  `json:"status" doc:"succeeded, failed or cancelled"`
	Executions int64             `json:"executions"`
	DurationMs int64             `json:"durationMs" doc:"Wall time from queueing to the end, summed, in milliseconds. It includes time spent queued and time spent waiting."`
	NodeRuns   int64             `json:"nodeRuns"`
}

// UsageModelTokens is the calls to one model in one period.
type UsageModelTokens struct {
	Period           string `json:"period"`
	Model            string `json:"model" doc:"The model name the call log recorded, or unknown"`
	Calls            int64  `json:"calls"`
	PromptTokens     int64  `json:"promptTokens"`
	CompletionTokens int64  `json:"completionTokens"`
	TotalTokens      int64  `json:"totalTokens" doc:"What the provider reported as the total, or prompt plus completion when it reported none"`
}

// Usage serves the metered usage of the caller's tenant and, to the
// operator, of any tenant.
type Usage struct {
	store   repository.UsageRepository
	tenants TenantResolver
	now     func() time.Time
	months  MonthlyRunsReader
	known   TenantReader
}

// TenantReader finds a tenant by its ID, and answers repository.ErrNotFound for none.
type TenantReader interface {
	GetTenant(ctx context.Context, id string) (repository.Tenant, error)
}

// WithTenants has the operator's read of a tenant that does not exist answer 404. A nil
// reader leaves it a report of zeros.
func (handler *Usage) WithTenants(known TenantReader) *Usage {
	handler.known = known
	return handler
}

// WithMonthlyRuns has the report say where the tenant stands with its limit of runs
// a month. A nil reader leaves it out.
func (handler *Usage) WithMonthlyRuns(months MonthlyRunsReader) *Usage {
	handler.months = months
	return handler
}

// NewUsage builds the usage handler. A nil store answers 503.
func NewUsage(store repository.UsageRepository, tenants TenantResolver) *Usage {
	if tenants == nil {
		tenants = defaultTenantResolver{}
	}
	return &Usage{store: store, tenants: tenants, now: time.Now}
}

// UsageRange is the range and grouping of a usage read.
type UsageRange struct {
	From        string `query:"from" format:"date" doc:"First UTC day, inclusive (YYYY-MM-DD). Defaults to the first day of the current month."`
	To          string `query:"to" format:"date" doc:"Last UTC day, inclusive (YYYY-MM-DD). Defaults to today. At most 400 days after from."`
	Granularity string `query:"granularity" enum:"day,month,total" default:"day" doc:"Group by UTC day, by UTC month, or into one total"`
}

type getUsageInput struct {
	UsageRange
}

type getTenantUsageInput struct {
	ID string `path:"id" doc:"Tenant ID"`
	UsageRange
}

type usageOutput struct{ Body UsageResource }

const usageDescription = "Every execution is metered once, in the same transaction that ends it, into a ledger kept apart from " +
	"the executions: retention, deleting a run or deleting a workflow never changes what was metered. " +
	"A day is the UTC date the execution ended on. Model calls and tokens are read from the call logs of the " +
	"execution's AI nodes; a provider that reports no usage adds calls with zero tokens. Runs still queued, " +
	"running or waiting are not in the ledger yet."

// Register mounts the usage operations.
func (handler *Usage) Register(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "get-usage", Method: http.MethodGet, Path: "/usage",
		Summary: "Get the workspace's usage", Tags: []string{"Usage"},
		Description: "Returns the caller's tenant's executions, node runs, run time, model calls and tokens over a range of UTC days, " +
			"for showing a customer what they used or checking a quota. " + usageDescription,
	}, handler.Get)
	huma.Register(api, huma.Operation{
		OperationID: "get-tenant-usage", Method: http.MethodGet, Path: "/tenants/{id}/usage",
		Summary: "Get a tenant's usage", Tags: []string{"Admin"},
		Description: "The same report as get-usage, for any tenant, so a host can bill each of its customers from one credential. " +
			"An unknown or deleted tenant answers 404: a tenant's ledger is removed with the tenant, so read it before deleting one you still have to bill. " +
			usageDescription + " Requires the operator credential: an API key scoped to the operator tenant. Any other principal, a customer's key or any session, is refused.",
	}, handler.GetTenant)
}

// Get reads the caller's tenant's usage.
func (handler *Usage) Get(ctx context.Context, input *getUsageInput) (*usageOutput, error) {
	return handler.read(ctx, handler.tenants.Resolve(ctx), input.UsageRange)
}

// GetTenant reads one tenant's usage for the operator.
func (handler *Usage) GetTenant(ctx context.Context, input *getTenantUsageInput) (*usageOutput, error) {
	if err := operatorOnly(ctx); err != nil {
		return nil, err
	}
	if input.ID == "" {
		return nil, huma.Error422UnprocessableEntity("tenant id is required")
	}
	if handler.known != nil {
		// Zeros for a mistyped ID would read as a customer who used nothing.
		if _, err := handler.known.GetTenant(ctx, input.ID); errors.Is(err, repository.ErrNotFound) {
			return nil, huma.Error404NotFound("tenant not found")
		} else if err != nil {
			return nil, serverProblem(ctx, "could not read the tenant", err)
		}
	}
	return handler.read(ctx, repository.TenantScope{ID: input.ID}, input.UsageRange)
}

func (handler *Usage) read(ctx context.Context, tenant repository.TenantScope, window UsageRange) (*usageOutput, error) {
	if handler.store == nil {
		return nil, huma.Error503ServiceUnavailable("usage unavailable")
	}
	from, to, err := handler.resolveRange(window)
	if err != nil {
		return nil, err
	}
	granularity := window.Granularity
	if granularity == "" {
		granularity = string(repository.UsageByDay)
	}
	usage, err := handler.store.Usage(ctx, tenant, repository.UsageQuery{
		From: from, To: to, Granularity: repository.UsageGranularity(granularity),
	})
	if err != nil {
		return nil, serverProblem(ctx, "usage failed", err)
	}

	resource := UsageResource{
		From: from, To: to, Granularity: granularity,
		Executions: make([]UsageExecutions, 0, len(usage.Executions)),
		Models:     make([]UsageModelTokens, 0, len(usage.Models)),
	}
	if handler.months != nil {
		month, err := handler.months.MonthlyRuns(ctx, tenant.ID)
		if err != nil {
			return nil, serverProblem(ctx, "usage failed", err)
		}
		if month != nil {
			resource.MonthlyLimit = &UsageMonthlyLimit{
				Limit: month.Limit, Used: month.Used, Reached: month.Used >= month.Limit, ResetsAt: month.ResetsAt,
			}
		}
	}
	for _, row := range usage.Executions {
		resource.Executions = append(resource.Executions, UsageExecutions{
			Period: row.Period, Trigger: row.Trigger, Status: row.Status,
			Executions: row.Executions, DurationMs: row.DurationMs, NodeRuns: row.NodeRuns,
		})
		resource.Totals.Executions += row.Executions
		resource.Totals.DurationMs += row.DurationMs
		resource.Totals.NodeRuns += row.NodeRuns
		switch row.Status {
		case execution.StatusSucceeded:
			resource.Totals.Succeeded += row.Executions
		case execution.StatusFailed:
			resource.Totals.Failed += row.Executions
		case execution.StatusCancelled:
			resource.Totals.Cancelled += row.Executions
		}
	}
	for _, row := range usage.Models {
		resource.Models = append(resource.Models, UsageModelTokens{
			Period: row.Period, Model: row.Model, Calls: row.Calls,
			PromptTokens: row.PromptTokens, CompletionTokens: row.CompletionTokens, TotalTokens: row.TotalTokens,
		})
		resource.Totals.ModelCalls += row.Calls
		resource.Totals.PromptTokens += row.PromptTokens
		resource.Totals.CompletionTokens += row.CompletionTokens
		resource.Totals.TotalTokens += row.TotalTokens
	}
	return &usageOutput{Body: resource}, nil
}

// resolveRange fills in the default range and refuses one that is backwards
// or too long, naming the parameter at fault.
func (handler *Usage) resolveRange(window UsageRange) (string, string, error) {
	today := handler.now().UTC()
	from := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)
	if window.From != "" {
		parsed, err := time.Parse(repository.UsageDayLayout, window.From)
		if err != nil {
			return "", "", huma.Error422UnprocessableEntity("from must be a date (YYYY-MM-DD)", &huma.ErrorDetail{
				Location: "query.from", Value: window.From, Message: "not a date",
			})
		}
		from = parsed
	}
	if window.To != "" {
		parsed, err := time.Parse(repository.UsageDayLayout, window.To)
		if err != nil {
			return "", "", huma.Error422UnprocessableEntity("to must be a date (YYYY-MM-DD)", &huma.ErrorDetail{
				Location: "query.to", Value: window.To, Message: "not a date",
			})
		}
		to = parsed
	}
	if to.Before(from) {
		return "", "", huma.Error422UnprocessableEntity("to is before from", &huma.ErrorDetail{
			Location: "query.to", Value: to.Format(repository.UsageDayLayout), Message: "must be on or after from",
		})
	}
	if to.Sub(from) > usageMaxDays*24*time.Hour {
		return "", "", huma.Error422UnprocessableEntity("the range is longer than 400 days", &huma.ErrorDetail{
			Location: "query.to", Value: to.Format(repository.UsageDayLayout), Message: "at most 400 days after from",
		})
	}
	return from.Format(repository.UsageDayLayout), to.Format(repository.UsageDayLayout), nil
}
