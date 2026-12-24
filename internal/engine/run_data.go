package engine

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
)

// A finished run can hold a good part of what the server has, and reading it
// back takes that much again, a few times over. Readers that only need to know
// which run it is and how it ended read its head. The others take turns, with
// each other and with the runs (ServiceDeps.Memory).

// runDataStore is the store's way to read a run without its data, or a piece
// of it at a time. The GORM store implements it.
type runDataStore interface {
	GetHead(ctx context.Context, tenant repository.TenantScope, executionID string) (execution.Record, error)
	DataTotal(ctx context.Context, tenant repository.TenantScope, executionID string) (int64, error)
	DataSizes(ctx context.Context, tenant repository.TenantScope, executionID string) (repository.DataSizes, error)
	LoadNodeRuns(ctx context.Context, tenant repository.TenantScope, executionID string, nodeRunIDs []string, omit ...repository.RunData) ([]execution.NodeRun, error)
	LoadData(ctx context.Context, tenant repository.TenantScope, executionID, nodeRunID string, text repository.RunData, size int64) ([]byte, error)
}

var (
	// ErrRunTooLarge is a read of more data than the server has memory for.
	ErrRunTooLarge = errors.New("this run holds more data than this server has the memory to read. Give the server more memory, or raise " + runmemory.Setting)
	// ErrRunReadBusy is a read that found no room beside the others.
	ErrRunReadBusy = errors.New("other runs with much data are being read, and this one needs the same memory. Try again in a moment")
)

const (
	// readWait is how long a read waits for memory.
	readWait = 30 * time.Second
	// dataCopies is how often a text exists while it is read: as the database
	// hands it over, as it is kept, and with what is redacted taken out.
	dataCopies = 3
	// decodedCopies is the same for one that is decoded as well.
	decodedCopies = 6
	// smallRead is a read that takes no turn.
	smallRead = 1 << 20
)

// GetHead is Get without the run's data (see repository.GetHead).
func (service *Service) GetHead(ctx context.Context, tenant repository.TenantScope, executionID string) (execution.Record, error) {
	store, ok := service.executions.(runDataStore)
	if !ok {
		return service.Get(ctx, tenant, executionID)
	}
	record, err := store.GetHead(ctx, tenant, executionID)
	if errors.Is(err, repository.ErrNotFound) {
		service.CatchUp(ctx, tenant.ID)
		return store.GetHead(ctx, tenant, executionID)
	}
	return record, err
}

// GetHeadAndInput is GetHead with what the run was started with. done is called
// when the input is not needed any more.
func (service *Service) GetHeadAndInput(ctx context.Context, tenant repository.TenantScope, executionID string) (record execution.Record, done func(), err error) {
	store, ok := service.executions.(runDataStore)
	if !ok {
		record, err = service.Get(ctx, tenant, executionID)
		return record, func() {}, err
	}
	if record, err = service.GetHead(ctx, tenant, executionID); err != nil {
		return execution.Record{}, nil, err
	}
	sizes, err := store.DataSizes(ctx, tenant, executionID)
	if err != nil {
		return execution.Record{}, nil, err
	}
	if done, err = service.ReadMemory(ctx, sizes.Input*dataCopies); err != nil {
		return execution.Record{}, nil, err
	}
	if record.Input, err = store.LoadData(ctx, tenant, executionID, "", repository.RunInput, sizes.Input); err != nil {
		done()
		return execution.Record{}, nil, err
	}
	return record, done, nil
}

// GetDecoded is Get for a caller that decodes the data. done is called when
// neither is needed any more.
func (service *Service) GetDecoded(ctx context.Context, tenant repository.TenantScope, executionID string) (record execution.Record, done func(), err error) {
	done = func() {}
	if store, ok := service.executions.(runDataStore); ok {
		total, err := store.DataTotal(ctx, tenant, executionID)
		if err != nil && !errors.Is(err, repository.ErrNotFound) {
			return execution.Record{}, nil, err
		}
		if done, err = service.ReadMemory(ctx, total*decodedCopies); err != nil {
			return execution.Record{}, nil, err
		}
	}
	if record, err = service.Get(ctx, tenant, executionID); err != nil {
		done()
		return execution.Record{}, nil, err
	}
	return record, done, nil
}

// DataTotal is how many bytes a run's data is.
func (service *Service) DataTotal(ctx context.Context, tenant repository.TenantScope, executionID string) (int64, error) {
	store, ok := service.executions.(runDataStore)
	if !ok {
		return 0, errors.New("this store cannot measure a run")
	}
	return store.DataTotal(ctx, tenant, executionID)
}

// DataSizes measures a run's data (see repository.DataSizes).
func (service *Service) DataSizes(ctx context.Context, tenant repository.TenantScope, executionID string) (repository.DataSizes, error) {
	store, ok := service.executions.(runDataStore)
	if !ok {
		return repository.DataSizes{}, errors.New("this store cannot measure a run")
	}
	return store.DataSizes(ctx, tenant, executionID)
}

// LoadNodeRuns reads some node runs (see repository.LoadNodeRuns).
func (service *Service) LoadNodeRuns(ctx context.Context, tenant repository.TenantScope, executionID string, nodeRunIDs []string, omit ...repository.RunData) ([]execution.NodeRun, error) {
	return service.executions.(runDataStore).LoadNodeRuns(ctx, tenant, executionID, nodeRunIDs, omit...)
}

// LoadData reads one text of a run (see repository.LoadData). done is called
// when it is not needed any more.
func (service *Service) LoadData(ctx context.Context, tenant repository.TenantScope, executionID, nodeRunID string, text repository.RunData, size int64) (data []byte, done func(), err error) {
	if done, err = service.ReadMemory(ctx, size*dataCopies); err != nil {
		return nil, nil, err
	}
	if data, err = service.executions.(runDataStore).LoadData(ctx, tenant, executionID, nodeRunID, text, size); err != nil {
		done()
		return nil, nil, err
	}
	return data, done, nil
}

// ReadMemory asks for bytes of the memory that large runs share, for data that
// is read back, and waits a while for them. A few are not asked for. done is
// called when what was read is let go. What a run reads counts as its own.
func (service *Service) ReadMemory(ctx context.Context, bytes int64) (done func(), err error) {
	if service.memory == nil || bytes <= smallRead || ctx.Value(readsAskedFor{}) != nil {
		return func() {}, nil
	}
	if runmemory.Gathering(ctx) {
		// The step has it until it ends.
		return func() {}, runmemory.Gather(ctx, bytes)
	}
	if account := runmemory.From(ctx); account != nil {
		if err := account.Need(ctx, runmemory.Ask{Data: bytes}); err != nil {
			return nil, err
		}
		return sync.OnceFunc(func() { account.Give(bytes) }), nil
	}
	account, err := service.accountToRead(ctx, bytes)
	if err != nil {
		return nil, err
	}
	return account.Close, nil
}

// readsAskedFor marks the context of reads whose memory was asked for before.
type readsAskedFor struct{}

// HoldAnswer asks for the memory of an answer that is put together from a run's
// texts and kept until done is called, and for reading those one by one, until
// read is called. Reads with the context that it returns ask for no more.
func (service *Service) HoldAnswer(ctx context.Context, answer, largest int64) (reads context.Context, read, done func(), err error) {
	reads = context.WithValue(ctx, readsAskedFor{}, true)
	if service.memory == nil {
		return reads, func() {}, func() {}, nil
	}
	reading := largest * dataCopies
	account, err := service.accountToRead(ctx, answer+reading)
	if err != nil {
		return nil, nil, nil, err
	}
	return reads, sync.OnceFunc(func() { account.Give(reading) }), account.Close, nil
}

// accountToRead has bytes for a reader that is not a run.
func (service *Service) accountToRead(ctx context.Context, bytes int64) (*runmemory.Account, error) {
	waiting, cancel := context.WithTimeoutCause(ctx, readWait, ErrRunReadBusy)
	defer cancel()
	account := service.memory.Account()
	var tooMuch *runmemory.TooMuch
	switch err := account.Take(waiting, runmemory.Ask{Data: bytes}); {
	case errors.As(err, &tooMuch):
		return nil, ErrRunTooLarge
	case err != nil:
		return nil, err
	}
	return account, nil
}
