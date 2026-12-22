package handlers

import (
	"context"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2/sse"

	"github.com/kilaslab/kilas-flow/internal/events"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

type finishedHistory struct{ repository.ExecutionRepository }

func (finishedHistory) Get(context.Context, repository.TenantScope, string) (execution.Record, error) {
	return execution.Record{ID: "exec_1", Status: execution.StatusSucceeded}, nil
}

// A stream opened on a running execution whose history the broker lets go of
// still ends on the run's outcome: the record is read again, because the one
// read when the stream opened says the run is going on.
func TestStreamEndsOnTheOutcomeWhenItsHistoryIsReleased(t *testing.T) {
	t.Parallel()
	// Released before the first read of the feed, or during the live loop.
	for _, live := range []bool{false, true} {
		streamThroughRelease(t, live)
	}
}

func streamThroughRelease(t *testing.T, live bool) {
	t.Helper()
	broker := events.NewBroker(events.BrokerOptions{})
	handler := &Executions{events: broker, history: finishedHistory{}, tenants: defaultTenantResolver{}}
	ctx, cancel := context.WithTimeout(context.WithValue(t.Context(), streamRecordKey{},
		execution.Record{ID: "exec_1", TenantID: repository.DefaultTenantID, Status: execution.StatusRunning}), 10*time.Second)
	defer cancel()
	var last any
	send := sse.Sender(func(message sse.Message) error {
		if message.Comment == "connected" {
			release := func() { broker.Forget(repository.DefaultTenantID, "exec_1") }
			if live {
				time.AfterFunc(50*time.Millisecond, release)
			} else {
				release()
			}
		}
		if message.Data != nil {
			last = message.Data
		}
		return nil
	})
	handler.StreamEvents(ctx, &executionEventsInput{ID: "exec_1"}, send)
	if _, ok := last.(ExecutionCompletedEvent); !ok {
		t.Errorf("released live=%v: the stream ended on %T, want the execution's completed event", live, last)
	}
}
