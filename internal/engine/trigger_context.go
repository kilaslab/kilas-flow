package engine

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

const (
	// timezoneCacheTime is short only so that a workflow nobody calls any more
	// is forgotten: a version's settings never change.
	timezoneCacheTime    = time.Minute
	timezoneCacheEntries = 4096
)

// TriggerContext is what the runs of one version know of their workflow as far as a
// trigger's filter asks: the zone they read the clock in, which is settings.timezone,
// or the instance's own when the workflow names none, and how they write a null
// inside a text.
//
// It is for whoever evaluates an expression before there is a run, such as a
// trigger's filter, where `$today` has to be the day the run would see. A
// version that is gone answers the instance's zone, because queueing its run is
// what reports that; any other failure is ErrUnavailable and worth a retry.
func (service *Service) TriggerContext(ctx context.Context, tenant repository.TenantScope, workflowID, versionID string) (expression.WorkflowContext, error) {
	return service.timezones.Get(ctx, tenant.ID+"\x00"+versionID, func(ctx context.Context) (expression.WorkflowContext, error) {
		record := execution.Record{TenantID: tenant.ID, WorkflowID: workflowID, WorkflowVersionID: versionID}
		document, err := service.executions.RanDocument(ctx, tenant, record)
		if errors.Is(err, repository.ErrNotFound) {
			return expression.WorkflowContext{Timezone: service.defaultTimezone}, nil
		}
		if err != nil {
			return expression.WorkflowContext{}, fmt.Errorf("%w: read the workflow's settings: %w", repository.ErrUnavailable, err)
		}
		whole := service.evaluationWorkflowContext(document)
		return expression.WorkflowContext{Timezone: whole.Timezone, NullsAsText: whole.NullsAsText}, nil
	})
}
