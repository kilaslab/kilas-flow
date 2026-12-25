package handlers

import (
	"context"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// The data of a run can be a good part of what the server has, so what does not
// need it does not read it. These are the optional halves of the controller and
// of the store that can do that. Without them the whole run is read.

// headReader reads a run without its data (engine.Service, the GORM store).
type headReader interface {
	GetHead(ctx context.Context, tenant repository.TenantScope, executionID string) (execution.Record, error)
}

// headAndInputReader reads what a run was started with too (engine.Service).
type headAndInputReader interface {
	GetHeadAndInput(ctx context.Context, tenant repository.TenantScope, executionID string) (record execution.Record, done func(), err error)
}

// decodedReader reads a whole run once there is memory to decode it
// (engine.Service).
type decodedReader interface {
	GetDecoded(ctx context.Context, tenant repository.TenantScope, executionID string) (record execution.Record, done func(), err error)
}

type recordReader interface {
	Get(ctx context.Context, tenant repository.TenantScope, executionID string) (execution.Record, error)
}

// headOf reads a run without its data from a reader that can.
func headOf(ctx context.Context, from recordReader, tenant repository.TenantScope, executionID string) (execution.Record, error) {
	if reader, ok := from.(headReader); ok {
		return reader.GetHead(ctx, tenant, executionID)
	}
	return from.Get(ctx, tenant, executionID)
}

func (handler *Executions) head(ctx context.Context, tenant repository.TenantScope, executionID string) (execution.Record, error) {
	return headOf(ctx, handler.controller, tenant, executionID)
}

// headAndInput is head with the run's input. done is called when that is not
// needed any more.
func (handler *Executions) headAndInput(ctx context.Context, tenant repository.TenantScope, executionID string) (record execution.Record, done func(), err error) {
	if reader, ok := handler.controller.(headAndInputReader); ok {
		return reader.GetHeadAndInput(ctx, tenant, executionID)
	}
	record, err = handler.controller.Get(ctx, tenant, executionID)
	return record, func() {}, err
}
