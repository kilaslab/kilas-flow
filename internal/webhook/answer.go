package webhook

import (
	"context"
	"time"

	"github.com/kilaslab/kilas-flow/internal/events"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// RunReader reads the runs an Answers waits on. *engine.Service satisfies it.
type RunReader interface {
	Get(ctx context.Context, tenant repository.TenantScope, executionID string) (execution.Record, error)
	ExecutionState(ctx context.Context, tenant repository.TenantScope, executionID string) (execution.Status, bool, error)
}

// RunAnswer is what a run has to say to a caller that is not an HTTP delivery.
type RunAnswer struct {
	// Status is the run's status when it was read. A run whose Respond to
	// Webhook node answered may still be going, and is reported as running.
	Status execution.Status
	// Responded reports that a Respond to Webhook node answered, with
	// ResponseBody. ResponseFile is set when it answered with a stored file,
	// which has no body here.
	Responded    bool
	ResponseBody string
	ResponseFile bool
	// Items are what the last node that produced any produced, once the run
	// succeeded without a Respond node answering. The trigger does not count:
	// what it produced is what the caller sent.
	Items []workflow.Item
}

// Settled reports whether the answer is final: a node answered, or the run
// ended.
func (answer RunAnswer) Settled() bool { return answer.Responded || terminal(answer.Status) }

// Answers reads what runs answer, for a surface that queues runs itself rather
// than through a webhook binding. The rule is the webhook boundary's own: the
// first Respond to Webhook node wins, whatever the rest of the graph does
// afterwards, and otherwise the last node that produced items.
type Answers struct {
	runs   RunReader
	events *events.Broker
}

// NewAnswers builds the reader. A nil broker waits by reading the stored run.
func NewAnswers(runs RunReader, broker *events.Broker) *Answers {
	return &Answers{runs: runs, events: broker}
}

// Read returns the run's answer as it stands now, without waiting.
func (answers *Answers) Read(ctx context.Context, tenant repository.TenantScope, executionID string) (RunAnswer, error) {
	record, err := answers.runs.Get(ctx, tenant, executionID)
	if err != nil {
		return RunAnswer{}, err
	}
	answer := RunAnswer{Status: record.Status}
	if response, found := findResponse(record.NodeRuns); found {
		answer.respond(response)
		return answer, nil
	}
	if record.Status == execution.StatusSucceeded {
		if last, items := lastNodeOutput(record.NodeRuns); last != record.TriggerNodeID {
			answer.Items = items
		}
	}
	return answer, nil
}

// Await waits until the run answers or ends, for at most timeout.
//
// It returns an unsettled answer, and no error, when the time runs out or the
// caller's context ends first: the run exists and goes on either way, so what
// the caller is owed is "still running" and never a failure that invites
// queueing it again.
func (answers *Answers) Await(ctx context.Context, tenant repository.TenantScope, executionID string, timeout time.Duration) (RunAnswer, error) {
	running := RunAnswer{Status: execution.StatusRunning}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var stream <-chan events.Event
	if answers.events != nil {
		// Subscribing replays the events already retained for this run, so an
		// answer published before this line is not missed.
		subscription := answers.events.Subscribe(tenant.ID, executionID, 0)
		defer subscription.Close()
		stream = subscription.Events()
	}
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	polls := pollBackoff{}
	// due stays set until a read succeeds: the event that announces the end of
	// the run comes once.
	due := false
	for {
		select {
		case event, open := <-stream:
			if !open {
				// The broker released the stream; the stored run is the floor.
				stream = nil
				continue
			}
			if response, found := responseFromEvent(event); found {
				running.respond(response)
				return running, nil
			}
			if !runEnded(event) {
				continue
			}
			due = true
		case now := <-ticker.C:
			due = polls.due(now) || due
		case <-ctx.Done():
			return running, nil
		}
		if !due {
			continue
		}
		status, _, err := answers.runs.ExecutionState(ctx, tenant, executionID)
		if err != nil {
			continue
		}
		due = false
		if !terminal(status) {
			// A run that waits may have answered first, and from another
			// process the answer reaches here only through the record.
			if status != execution.StatusWaiting {
				continue
			}
			if answer, err := answers.Read(ctx, tenant, executionID); err == nil && answer.Responded {
				return answer, nil
			}
			continue
		}
		answer, err := answers.Read(ctx, tenant, executionID)
		if err != nil && ctx.Err() != nil {
			return running, nil
		}
		return answer, err
	}
}

func (answer *RunAnswer) respond(response nodeResponse) {
	answer.Responded = true
	answer.ResponseBody = response.body
	answer.ResponseFile = response.file != nil
}
