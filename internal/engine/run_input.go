package engine

import (
	"context"
	"encoding/json"

	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

const (
	// shortInput is a text that is not looked at: however small its objects are,
	// it is less than smallInput once it is read.
	shortInput = 4 << 10
	// smallInput is an input that is not counted before its trigger put it out.
	smallInput = 256 << 10
)

// RequestBody is the memory of a request's body (see runmemory.Body). Whoever
// starts a run of it here hands it over with the Payload.
func (service *Service) RequestBody(tenantID string, drop func()) *runmemory.Body {
	return service.memory.Body(tenantID, drop)
}

// inputBytes is what a run's input takes in memory with its text, or 0 for one that
// is not counted: many small objects take forty times their text.
func inputBytes(payload json.RawMessage) int64 {
	if len(payload) > shortInput {
		if came := int64(len(payload)) + runmemory.Unpacked(payload); came > smallInput {
			return came
		}
	}
	return 0
}

// readInput is inputItem for a run, which asks for the memory before it reads the
// text. counted is whether it did. What a sub-workflow starts with is in the memory
// of its caller already.
func readInput(ctx context.Context, payload json.RawMessage) (item workflow.Item, counted bool, err error) {
	if account := runmemory.From(ctx); account != nil && !runmemory.Gathering(ctx) {
		if came := inputBytes(payload); came > 0 {
			if err := account.Need(ctx, runmemory.Ask{Data: came}); err != nil {
				return workflow.Item{}, false, err
			}
			counted = true
		}
	}
	item, err = inputItem(payload)
	return item, counted, err
}

// item is readInput for a run that was admitted; a nil admission is one that was
// not.
func (admitted *admission) item(ctx context.Context, payload json.RawMessage) (workflow.Item, bool, error) {
	if admitted == nil {
		return readInput(ctx, payload)
	}
	if admitted.refused != nil {
		return workflow.Item{}, false, admitted.refused
	}
	item, err := inputItem(payload)
	return item, admitted.input > 0, err
}

// input is readInput for a request, whose body may be counted.
func (payload Payload) input(ctx context.Context) (workflow.Item, bool, error) {
	if !payload.counted && payload.Item == nil {
		return readInput(ctx, payload.Text)
	}
	item, err := payload.item()
	return item, payload.counted, err
}

// account is the one of a run that is made of the payload, or nothing where the
// run is to wait in the queue.
func (payload *Payload) account(service *Service) (*runmemory.Account, bool) {
	account, came, handed := payload.Body.Run()
	if !handed {
		return nil, false
	}
	payload.Body, payload.counted = nil, came > 0
	if account == nil {
		account = service.memory.Account()
	}
	return account, true
}
