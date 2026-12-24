package engine

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

const (
	// timezoneCacheTime is short only so that a workflow nobody calls any more
	// is forgotten: a version's settings never change.
	timezoneCacheTime    = time.Minute
	timezoneCacheEntries = 4096
)

// WorkflowTimezone is the zone the runs of one version read the clock in:
// settings.timezone, or the instance's own when the workflow names none.
//
// It is for whoever evaluates an expression before there is a run, such as a
// trigger's filter, where `$today` has to be the day the run would see. A
// version that is gone answers the instance's zone, because queueing its run is
// what reports that; any other failure is ErrUnavailable and worth a retry.
func (service *Service) WorkflowTimezone(ctx context.Context, tenant repository.TenantScope, workflowID, versionID string) (string, error) {
	return service.timezones.Get(ctx, tenant.ID+"\x00"+versionID, func(ctx context.Context) (string, error) {
		record := execution.Record{TenantID: tenant.ID, WorkflowID: workflowID, WorkflowVersionID: versionID}
		document, err := service.executions.RanDocument(ctx, tenant, record)
		if errors.Is(err, repository.ErrNotFound) {
			return service.defaultTimezone, nil
		}
		if err != nil {
			return "", fmt.Errorf("%w: read the workflow's time zone: %w", repository.ErrUnavailable, err)
		}
		return service.evaluationWorkflowContext(document).Timezone, nil
	})
}
