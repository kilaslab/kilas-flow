package execution

import "errors"

// ErrTenantQueueFull refuses a triggered run because its tenant already has
// as many executions waiting for a worker as the deployment allows
// (execution.max_queued_per_tenant). Nothing was queued; the sender may try
// again once the backlog drains.
var ErrTenantQueueFull = errors.New("the tenant has too many executions waiting for a worker")
