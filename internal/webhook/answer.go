package webhook

import (
	"context"
	"time"

	"github.com/kilaslab/kilas-flow/internal/events"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// RunReader reads the runs an Answers waits on. *engine.Service satisfies it.
type RunReader interface {
	ExecutionState(ctx context.Context, tenant repository.TenantScope, executionID string) (execution.Status, bool, error)
	// ChatMessagesAfter reads the node runs that carry a response, whichever
	// node wrote it, without their inputs and outputs.
	ChatMessagesAfter(ctx context.Context, tenant repository.TenantScope, executionID string, afterSequence int) ([]execution.NodeRun, error)
}

// RunAnswer is what a run has to say to a caller that is not an HTTP delivery.
type RunAnswer struct {
	// Status is the run's status when it was read. A run whose Respond to
	// Webhook node answered may still be going.
	Status execution.Status
	// Responded reports that a Respond to Webhook node answered, with Body.
	// File is set when it answered with a stored file, which has no body here.
	Responded bool
	Body      string
	File      bool
}

// Answers reads what runs answer, for a surface that queues runs itself rather
// than through a webhook binding: the first Respond to Webhook node's answer,
// whatever the rest of the graph does afterwards.
//
// Unlike a webhook it never falls back to the last node's output. "The last
// node that produced items" is, for a workflow that looked something up and
// then refused it, the thing it refused.
type Answers struct {
	runs   RunReader
	events *events.Broker
}

// NewAnswers builds the reader. A nil broker waits by reading the stored run.
func NewAnswers(runs RunReader, broker *events.Broker) *Answers {
	return &Answers{runs: runs, events: broker}
}

// Await waits until the run answers or ends, for at most timeout, and returns
// the answer as it then stands. A run that has neither answered nor ended is
// returned with the status it has and no error, also when the caller's context
// ends first: the run goes on either way. ErrNotFound is a run that is not
// kept.
func (answers *Answers) Await(ctx context.Context, tenant repository.TenantScope, executionID string, timeout time.Duration) (RunAnswer, error) {
	waiting, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var stream <-chan events.Event
	if answers.events != nil {
		// Subscribing replays the events already retained for this run, so an
		// answer published before this line is not missed.
		subscription := answers.events.Subscribe(tenant.ID, executionID, 0)
		defer subscription.Close()
		stream = subscription.Events()
	}
	// The first read is not waited for: the run may have ended long ago.
	answer, err := answers.read(waiting, tenant, executionID)
	defer Awaits(answers.runs, tenant, "", executionID, answer.Status)()
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	polls := pollBackoff{}
	for err == nil && !answer.Responded && !terminal(answer.Status) {
		select {
		case event, open := <-stream:
			if !open {
				// The broker released the stream; the stored run is the floor.
				stream = nil
				continue
			}
			if response, found := responseFromEvent(event); found {
				answer.respond(response)
				return answer, nil
			}
			if !runEnded(event) {
				continue
			}
		case now := <-ticker.C:
			if !polls.due(now) {
				continue
			}
		case <-waiting.Done():
			return answer, nil
		}
		latest, readErr := answers.read(waiting, tenant, executionID)
		if readErr != nil && waiting.Err() != nil {
			return answer, nil
		}
		answer, err = latest, readErr
	}
	if err != nil && waiting.Err() != nil {
		return RunAnswer{Status: execution.StatusRunning}, nil
	}
	return answer, err
}

// read is the run's answer now. The status is read before the responses: a
// run that ended between the two reads has its response by the second, where
// the other order could report an ended run that answered as one that did not.
//
// Both reads are narrow, and the responses are read while the run goes on, not
// only once it stops: an answer from a run on another process reaches this one
// through nothing else.
func (answers *Answers) read(ctx context.Context, tenant repository.TenantScope, executionID string) (RunAnswer, error) {
	status, _, err := answers.runs.ExecutionState(ctx, tenant, executionID)
	if err != nil {
		return RunAnswer{}, err
	}
	answer := RunAnswer{Status: status}
	runs, err := answers.runs.ChatMessagesAfter(ctx, tenant, executionID, 0)
	if err != nil {
		return RunAnswer{}, err
	}
	if response, found := findResponse(runs); found {
		answer.respond(response)
	}
	return answer, nil
}

func (answer *RunAnswer) respond(response nodeResponse) {
	answer.Responded, answer.Body, answer.File = true, response.body, response.file != nil
}
