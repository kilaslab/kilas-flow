package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/kilaslab/kilas-flow/internal/events"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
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
	// As the server makes it: a reader is not cut off by what one write announces.
	broker := events.NewBroker(events.BrokerOptions{})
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

	// What a node reports comes after its start, and an answer to a caller
	// does not wait for either.
	writer.start("agent")
	writer.emit(service, events.Event{TenantID: "t", ExecutionID: record.ID, NodeID: "agent", Type: "ai.model.delta"})
	writer.drain()
	for _, want := range []events.Type{events.NodeStarted, "ai.model.delta"} {
		if event := <-subscription.Events(); event.Type != want {
			t.Fatalf("event = %s, want %s", event.Type, want)
		}
	}
	writer.mu.Lock()
	writer.idle = make(chan struct{}) // as if a write were open
	writer.mu.Unlock()
	writer.start("respond")
	writer.emit(service, events.Event{TenantID: "t", ExecutionID: record.ID, NodeID: "respond", Type: events.Type(ResponseEventName)})
	if event := <-subscription.Events(); event.Type != events.Type(ResponseEventName) {
		t.Errorf("event = %s, want the answer first", event.Type)
	}
}

// A run that is faster than its database waits instead of queueing its whole
// trace.
func TestTraceWriterHoldsARunThatGetsTooFarAhead(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		store := &heldStore{entered: make(chan struct{}), release: make(chan struct{})}
		writer := &traceWriter{
			service: &Service{executions: store, log: slog.New(slog.NewTextHandler(io.Discard, nil))}, ctx: t.Context(),
			tenant: repository.TenantScope{ID: "t"}, record: execution.Record{ID: "exec_1", TenantID: "t"},
			persist: true, written: map[int]bool{}, published: map[int]bool{},
		}
		handed := 0
		done := make(chan struct{})
		go func() {
			defer close(done)
			for range 3 * traceQueueSteps {
				writer.sink(handed, NodeRun{NodeID: "n"})
				handed++
			}
		}()
		<-store.entered
		synctest.Wait()
		if handed > 2*traceQueueSteps {
			t.Errorf("the run handed over %d steps while one write was open", handed)
		}
		close(store.release)
		<-done
		writer.drain()
		if len(writer.written) != 3*traceQueueSteps {
			t.Errorf("%d steps stored, want %d", len(writer.written), 3*traceQueueSteps)
		}
	})
}

// The writer keeps the text of an output for the row of the next node, whose
// input it is. For a large run that is up to 8 MB, which go when memory is short.
func TestTheTraceWriterLetsGoOfTextsWhenMemoryIsShort(t *testing.T) {
	store := &heldStore{entered: make(chan struct{}), release: make(chan struct{})}
	close(store.release)
	service := &Service{executions: store, events: events.NewBroker(events.BrokerOptions{}), log: slog.New(slog.DiscardHandler)}
	pool := runmemory.New(200<<20, true)
	rows := make([]workflow.Item, 1000)
	for index := range rows {
		rows[index].JSON = map[string]any{"text": strings.Repeat("x", 500)}
	}
	account := pool.Account()
	defer account.Close()
	if err := account.Take(t.Context(), runmemory.Ask{Data: 2 << 20}); err != nil {
		t.Fatal(err)
	}
	writer := &traceWriter{
		service: service, ctx: runmemory.With(t.Context(), account), tenant: repository.TenantScope{ID: "t"}, record: execution.Record{ID: "exec_1", TenantID: "t"},
		persist: true, written: map[int]bool{}, published: map[int]bool{},
	}
	defer writer.drain()
	kept := func() bool {
		writer.mu.Lock()
		defer writer.mu.Unlock()
		return writer.encoder.Keeps()
	}
	write := func(index int) {
		writer.sink(index, NodeRun{NodeID: "n", Output: workflow.NodeOutput{rows}})
		writer.mu.Lock()
		idle := writer.idle
		writer.mu.Unlock()
		if idle != nil {
			<-idle
		}
	}
	write(0)
	if !kept() {
		t.Fatal("with memory left it keeps nothing for the next row")
	}
	runmemory.Container(100 << 20)
	defer runmemory.Container(0)
	other := pool.Account()
	defer other.Close()
	if err := other.Take(t.Context(), runmemory.Ask{Data: 50 << 20}); err != nil {
		t.Fatal(err)
	}
	for began := time.Now(); kept(); time.Sleep(time.Millisecond) {
		if time.Since(began) > 10*time.Second {
			t.Fatal("it still keeps the texts once memory is short")
		}
	}
	write(1)
	if kept() {
		t.Error("it keeps the texts of a row written while memory is short")
	}
}

// The word that memory is short can reach a writer late, when its run is being
// settled with the encoder. Taking the encoder's data away then failed the run.
func TestTheTraceWriterLeavesTheEncoderToWhoeverSettlesTheRun(t *testing.T) {
	t.Parallel()
	service := &Service{events: events.NewBroker(events.BrokerOptions{}), log: slog.New(slog.DiscardHandler)}
	writer := &traceWriter{
		service: service, ctx: t.Context(), record: execution.Record{ID: "exec_1", TenantID: "t"},
		written: map[int]bool{}, published: map[int]bool{},
	}
	output := workflow.NodeOutput{{{JSON: map[string]any{"text": "x"}}}}
	writer.sink(0, NodeRun{NodeID: "n", Output: output})
	writer.drain()
	if !writer.encoder.Keeps() {
		t.Fatal("the writer keeps nothing for the flush")
	}
	late := make(chan struct{})
	go func() {
		defer close(late)
		for range 1000 {
			writer.letGo()
		}
	}()
	for range 1000 {
		if _, err := writer.encoder.Outputs(map[string]workflow.NodeOutput{"n": output}); err != nil {
			t.Fatal(err)
		}
	}
	<-late
	if !writer.encoder.Keeps() {
		t.Error("a late call emptied the encoder")
	}
}
