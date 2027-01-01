package handlers

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2/sse"

	"github.com/kilaslab/kilas-flow/internal/engine"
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

// The engine is what answers this lookup in a real server.
var _ activeWaiter = (*engine.Service)(nil)

type heldController struct {
	waitingController
	wait repository.Wait
}

func (controller *heldController) ActiveWait(context.Context, repository.TenantScope, string) (repository.Wait, error) {
	return controller.wait, nil
}

// A run that waits publishes nothing until it is answered, so a stream opened after
// its history went (a restart, an hour without an event) says that it waits, and a
// stream whose server still has the history does not say it twice.
func TestStreamSaysThatARunWaitsWhenItsHistoryIsGone(t *testing.T) {
	t.Parallel()
	limit := time.Date(2026, 9, 23, 10, 5, 0, 0, time.UTC)
	open := func(mode string, links engine.ResumeLinks, resume uint64, before func(*events.Broker)) []sse.Message {
		record := execution.Record{ID: "exec_1", TenantID: repository.DefaultTenantID, Status: execution.StatusWaiting}
		broker := events.NewBroker(events.BrokerOptions{})
		before(broker)
		handler := &Executions{events: broker, tenants: defaultTenantResolver{}, controller: &heldController{
			waitingController: waitingController{record: record, links: links},
			wait:              repository.Wait{NodeID: "ask", Mode: mode, ExpiresAt: limit, ResumeToken: "secret-token"},
		}}
		ctx, cancel := context.WithTimeout(context.WithValue(t.Context(), streamRecordKey{}, record), 100*time.Millisecond)
		defer cancel()
		var sent []sse.Message
		handler.StreamEvents(ctx, &executionEventsInput{ID: "exec_1", From: resume}, func(message sse.Message) error {
			if message.Data != nil {
				sent = append(sent, message)
			}
			return nil
		})
		return sent
	}
	nothing := func(*events.Broker) {}

	for name, test := range map[string]struct {
		mode  string
		links engine.ResumeLinks
		want  string
	}{
		"a webhook":                        {engine.WaitModeWebhook, engine.ResumeLinks{}, `{"expiresAt":"2026-09-23T10:05:00Z","mode":"webhook","nodeId":"ask"}`},
		"a timer":                          {engine.WaitModeInterval, engine.ResumeLinks{ResumeAt: &limit}, `{"expiresAt":"2026-09-23T10:05:00Z","mode":"interval","nodeId":"ask"}`},
		"a person, at most until a moment": {engine.WaitModeApproval, engine.ResumeLinks{ResumeAt: &limit}, `{"continuesAtLimit":true,"expiresAt":"2026-09-23T10:05:00Z","mode":"approval","nodeId":"ask"}`},
	} {
		sent := open(test.mode, test.links, 7, nothing)
		if len(sent) != 1 {
			t.Errorf("waiting for %s: %d events, want one", name, len(sent))
			continue
		}
		event, ok := sent[0].Data.(ExecutionWaitingEvent)
		if !ok || event.NodeID != "ask" || event.Status != "waiting" || string(event.Data) != test.want {
			t.Errorf("waiting for %s: %+v with %s, want the wait at ask with %s", name, sent[0].Data, event.Data, test.want)
		}
		if sent[0].IDString != "" || !strings.HasPrefix(sent[0].Comment, lostEventsMarker) {
			t.Errorf("waiting for %s: id %q and comment %q, want no id and the mark of lost events", name, sent[0].IDString, sent[0].Comment)
		}
	}

	sent := open(engine.WaitModeWebhook, engine.ResumeLinks{}, 1, func(broker *events.Broker) {
		broker.Publish(events.Event{TenantID: repository.DefaultTenantID, ExecutionID: "exec_1", Type: engine.EventExecutionWaiting})
	})
	if len(sent) != 0 {
		t.Errorf("a client that has the event got %d more", len(sent))
	}
}
