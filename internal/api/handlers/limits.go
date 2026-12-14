package handlers

import (
	"net/http"

	"github.com/danielgtaylor/huma/v2"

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
