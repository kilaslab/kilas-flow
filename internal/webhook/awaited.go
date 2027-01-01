package webhook

import (
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// awaiter lets runs that somebody waits for begin before those of the same tenant that
// were acknowledged already.
type awaiter interface {
	Awaited(tenant repository.TenantScope, executionID string) (over func())
}

// Awaits notes with whatever claims the runs, if it can, that a caller waits for one in
// the queue, until over is called.
func Awaits(runs any, tenant repository.TenantScope, executionID string, status execution.Status) (over func()) {
	if claims, ok := runs.(awaiter); ok && status == execution.StatusQueued {
		return claims.Awaited(tenant, executionID)
	}
	return func() {}
}
