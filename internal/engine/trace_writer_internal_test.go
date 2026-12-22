package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/events"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// heldStore keeps its first write open until released, and refuses a batch
// that holds a node named "refused".
type heldStore struct {
	ExecutionStore
	entered, release chan struct{}
	batches          [][]int
}

func (store *heldStore) CreateNodeRuns(_ context.Context, _ repository.TenantScope, runs []execution.NodeRun) ([]execution.NodeRun, error) {
	if len(store.batches) == 0 {
		close(store.entered)
		<-store.release
	}
	batch := make([]int, 0, len(runs))
	refused := false
	for _, run := range runs {
		batch = append(batch, run.Sequence)
		refused = refused || run.NodeID == "refused"
	}
	store.batches = append(store.batches, batch)
	if refused {
		return nil, errors.New("refused")
	}
	return runs, nil
}

// A run goes on while a row is written. The rows it hands over meanwhile are
// written together, are announced in their order and only once stored, and are
// all accounted for when the run ends.
func TestTraceWriterStoresWhatGatheredInOneWrite(t *testing.T) {
	t.Parallel()
	store := &heldStore{entered: make(chan struct{}), release: make(chan struct{})}
	broker := events.NewBroker(events.BrokerOptions{SubscriberQueue: 256, BufferPerExecution: 256})
	service := &Service{executions: store, events: broker, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	record := execution.Record{ID: "exec_1", TenantID: "t"}
	writer := &traceWriter{
		service: service, ctx: t.Context(), tenant: repository.TenantScope{ID: "t"}, record: record,
		persist: true, written: map[int]bool{}, published: map[int]bool{},
	}
	subscription := broker.Subscribe("t", record.ID, 0)
	defer subscription.Close()

	writer.start("n0")
	writer.sink(0, NodeRun{NodeID: "n0"})
	<-store.entered
	if writer.wrote(1) || writer.announced(1) {
		t.Fatal("a row counts as stored while its write is still open")
	}
	const gathered = traceBatchRows + 10
	for index := 1; index <= gathered; index++ {
		name := fmt.Sprintf("n%d", index)
		writer.start(name)
		writer.sink(index, NodeRun{NodeID: name})
	}
	close(store.release)
	writer.drain()

	if len(store.batches) != 3 || len(store.batches[0]) != 1 || len(store.batches[1]) != traceBatchRows || len(store.batches[2]) != 10 {
		t.Fatalf("batches = %v, want 1, %d and 10 rows", store.batches, traceBatchRows)
	}
	for index := 0; index <= gathered; index++ {
		if !writer.wrote(index+1) || !writer.announced(index+1) {
			t.Fatalf("row %d is not accounted for after drain", index+1)
		}
		for _, want := range []events.Type{events.NodeStarted, events.NodeCompleted} {
			event := <-subscription.Events()
			if event.NodeID != fmt.Sprintf("n%d", index) || event.Type != want {
				t.Fatalf("event = %s %s, want n%d %s", event.NodeID, event.Type, index, want)
			}
		}
	}

	// A refused write leaves its rows to the flush and announces none of them.
	writer.sink(gathered+1, NodeRun{NodeID: "refused"})
	writer.drain()
	if writer.wrote(gathered+2) || writer.announced(gathered+2) {
		t.Error("a row whose write failed counts as stored")
	}
	select {
	case event := <-subscription.Events():
		t.Errorf("a row whose write failed was announced: %+v", event)
	default:
	}
	var none *traceWriter
	none.drain()
}
