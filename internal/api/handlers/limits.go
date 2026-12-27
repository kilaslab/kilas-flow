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

// ActiveWorkflowLimitCode is the named problem code of an activation refused
// because the tenant already has limits.maxActiveWorkflows active workflows,
// so a client can tell its plan limit from any other 409 without parsing the
// message.
const ActiveWorkflowLimitCode = "active_workflow_limit_reached"

// activeWorkflowLimitDoc is the sentence the activating operations add to
// their descriptions.
const activeWorkflowLimitDoc = "Activating a workflow that is not active yet is refused with 409 and " +
	"`active_workflow_limit_reached` (with `limit` and `active` beside the code) when the tenant already has " +
	"its limits.maxActiveWorkflows workflows active; republishing an active workflow is never refused for it."

// tenantLimitIssue is the typed value attached to a quota refusal's detail.
type tenantLimitIssue struct {
	Code   string `json:"code"`
	Limit  int    `json:"limit"`
	Active int64  `json:"active"`
}

// activeWorkflowLimitProblem is the 409 an activation past the tenant's quota
// answers with. A conflict rather than a 403: nothing about the caller's
// authority is wrong, the tenant's current state is in the way, and
// deactivating another workflow changes the answer.
func activeWorkflowLimitProblem(refused *repository.ActiveWorkflowLimitError) error {
	detail := refused.Error()
	return &huma.ErrorModel{
		Status: http.StatusConflict,
		Title:  http.StatusText(http.StatusConflict),
		Detail: detail,
		Errors: []*huma.ErrorDetail{{
			Message: detail,
			Value:   tenantLimitIssue{Code: ActiveWorkflowLimitCode, Limit: refused.Limit, Active: refused.Active},
		}},
	}
}

// MonthlyLimitCode is the named problem code of a run refused because the tenant
// has used its limits.maxExecutionsPerMonth, so a client can tell its plan's limit
// from a rate limit, which is a 429 too and over within seconds.
const MonthlyLimitCode = "monthly_execution_limit_reached"

// monthlyLimitDoc is the sentence the operations that start a run by themselves
// add to their descriptions.
const monthlyLimitDoc = "Refused with 429 and `monthly_execution_limit_reached` (with `limit`, `used` and `resetsAt` beside the code, " +
	"and without a Retry-After) when the tenant has used its limits.maxExecutionsPerMonth; nothing is started then."

// monthlyLimitIssue is the typed value attached to that refusal's detail.
type monthlyLimitIssue struct {
	Code     string    `json:"code"`
	Limit    int64     `json:"limit"`
	Used     int64     `json:"used"`
	ResetsAt time.Time `json:"resetsAt"`
}

// monthlyLimitProblem is the 429 of a refused run, or nil for any other error. It
// has no Retry-After, which a client would obey for weeks: resetsAt says when the
// month ends, and an operator who raises the limit ends it sooner.
func monthlyLimitProblem(err error) error {
	refused, limited := errors.AsType[*execution.MonthlyLimitError](err)
	if !limited {
		return nil
	}
	detail := refused.Error()
	return &huma.ErrorModel{
		Status: http.StatusTooManyRequests,
		Title:  http.StatusText(http.StatusTooManyRequests),
		Detail: detail,
		Errors: []*huma.ErrorDetail{{
			Message: detail,
			Value:   monthlyLimitIssue{Code: MonthlyLimitCode, Limit: refused.Limit, Used: refused.Used, ResetsAt: refused.ResetsAt},
		}},
	}
}

// monthAdmitter says whether a tenant has runs left for the month. The engine's
// Service implements it; without one there is no limit.
type monthAdmitter interface {
	AdmitMonth(ctx context.Context, tenantID string) error
	// NoteRunOfMonth is told of a run that was not started through the Service.
	NoteRunOfMonth(tenantID string)
}
