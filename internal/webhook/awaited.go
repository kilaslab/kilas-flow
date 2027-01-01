package webhook

import (
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// awaiter lets runs that somebody waits for begin before those of the same tenant that
// were acknowledged already.
type awaiter interface {
	Awaited(tenant repository.TenantScope, workflowID, executionID string) (over func())
}

// Awaits notes with whatever claims the runs, if it can, that a caller waits for one of the
// workflow in the queue, until over is called. workflowID may be empty if it isn't known.
func Awaits(runs any, tenant repository.TenantScope, workflowID, executionID string, status execution.Status) (over func()) {
	if claims, ok := runs.(awaiter); ok && status == execution.StatusQueued {
		return claims.Awaited(tenant, workflowID, executionID)
	}
	return func() {}
}
