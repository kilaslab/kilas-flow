package engine

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The sweep of waits runs on a timer's goroutine, where a panic would end the
// process. This service has no store, so asking it for the waits is one.
func TestAPanicInTheSweepOfWaitsIsKeptThere(t *testing.T) {
	(&Service{log: slog.New(slog.DiscardHandler)}).sweepWaits(context.Background())
}

// failedRows is a store that is only asked to fail runs.
type failedRows struct {
	ExecutionStore
	failed []execution.Record
}

func (store *failedRows) UpdateRuntime(_ context.Context, _ repository.TenantScope, record execution.Record) (execution.Record, error) {
	store.failed = append(store.failed, record)
	return record, nil
}

// What settles a run guards the values that nodes made. Should anything else
// there panic, here the clock, the caller still hears that the run failed and
// its record is written or, where it has a row, that row is closed.
func TestAPanicWhileSettlingARunEndsIt(t *testing.T) {
	refused := fastVersion{refused: errors.New("not compiled"), document: workflow.Document{Name: "Broken"}}
	for name, start := range map[string]func(*Service, *FastRun, execution.Record){
		"fast": func(service *Service, run *FastRun, record execution.Record) {
			service.runFast(t.Context(), run, record, refused, func() {})
		},
		"in memory": func(service *Service, run *FastRun, record execution.Record) {
			inline := &inlineRun{FastRun: run, service: service, record: record, cancel: func() {}}
			inline.work(t.Context(), t.Context(), refused, resumeURLs{}, func() {}, func() {})
		},
		"stored": func(service *Service, run *FastRun, record execution.Record) {
			inline := &inlineRun{FastRun: run, service: service, record: record, cancel: func() {}, stored: true}
			service.inline.leases.hold(record.ID, func() {})
			inline.work(t.Context(), t.Context(), refused, resumeURLs{}, func() {}, func() {})
		},
	} {
		t.Run(name, func(t *testing.T) {
			written, rows := &ledger{}, &failedRows{}
			service := &Service{log: slog.New(slog.DiscardHandler), executions: rows, defaultTimeout: time.Minute, now: func() time.Time { panic("no clock") },
				active: map[string]context.CancelFunc{},
				fast:   &fastRuns{recorder: recorderOn(written)},
				inline: &inlineRuns{recorder: recorderOn(written), leases: &inlineLeases{held: map[string]heldRun{}, watched: true}}}
			run := &FastRun{ID: "exec-1", answered: make(chan struct{}), done: make(chan struct{})}
			start(service, run, execution.Record{ID: run.ID, TenantID: "t", WorkflowID: "wf", Status: execution.StatusRunning})
			select {
			case <-run.Done():
			default:
				t.Fatal("nobody told the caller")
			}
			if record := run.Record(); record.Status != execution.StatusFailed || record.FinishedAt == nil || !strings.Contains(string(record.Error), "bug in KilasFlow") {
				t.Errorf("the caller is told of %s with %s", record.Status, record.Error)
			}
			closeRecorder(t, service.fast.recorder, time.Second)
			closeRecorder(t, service.inline.recorder, time.Second)
			inMemory, closed := written.count(), len(rows.failed)
			if name == "stored" && (inMemory != 0 || closed != 1) || name != "stored" && (inMemory != 1 || closed != 0) {
				t.Errorf("%d records written and %d rows closed", inMemory, closed)
			}
			if len(service.inline.leases.held) != 0 || len(service.active) != 0 {
				t.Error("the run is still held")
			}
		})
	}
}
