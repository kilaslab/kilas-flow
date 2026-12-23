package nodes

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// An agent whose tool waits for a person parks its run and goes on from there
// when the answer comes. What the agent had finished travels in the wait: the
// answers to the items before, and the conversation about the one it was on.

// pausedAgent is an AI Agent caught waiting for one of its items.
type pausedAgent struct {
	// Item is the item the agent was on, and Done the outputs of those before.
	Item int             `json:"item"`
	Done []workflow.Item `json:"done"`
	// Run is the agent loop's own state (ai.PauseError.State).
	Run json.RawMessage `json:"run"`

	resume *ai.AgentResume
}

// pauseAgent turns a paused loop into the suspension that parks the run. It
// returns neither for every other outcome.
func pauseAgent(outcome error, index int, done []workflow.Item) (*engine.SuspendError, error) {
	var pause *ai.PauseError
	if !errors.As(outcome, &pause) {
		return nil, nil
	}
	var suspended *engine.SuspendError
	if !errors.As(pause.Cause, &suspended) {
		return nil, fmt.Errorf("a tool asked to wait without saying for what: %w", outcome)
	}
	state, err := json.Marshal(pausedAgent{Item: index, Done: done, Run: pause.State})
	if err != nil {
		return nil, fmt.Errorf("keep the paused agent: %w", err)
	}
	suspended.Reenter = state
	return suspended, nil
}

// pausedAgentFrom reads what this execution continues, or nil when it starts
// afresh.
func pausedAgentFrom(request engine.Request, items int) (*pausedAgent, error) {
	if request.Resumed == nil {
		return nil, nil
	}
	var paused pausedAgent
	if err := json.Unmarshal(request.Resumed.State, &paused); err != nil {
		return nil, fmt.Errorf("read the paused agent: %w", err)
	}
	if paused.Item < 0 || paused.Item >= items || len(paused.Done) != paused.Item {
		return nil, fmt.Errorf("the paused agent does not match its input")
	}
	answer, err := json.Marshal(resumeAnswer{Expired: request.Resumed.Expired, Answer: request.Resumed.Answer})
	if err != nil {
		return nil, fmt.Errorf("read the answer: %w", err)
	}
	paused.resume = &ai.AgentResume{State: paused.Run, Answer: answer}
	return &paused, nil
}
