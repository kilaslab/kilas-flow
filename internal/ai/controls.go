package ai

import (
	"errors"
	"fmt"
)

// Controls are the abilities of LoopRuntime an agent opts into. Each one is
// off at its zero value, and with all of them off the loop is the plain one:
// one tool at a time, one model, and a bound on its iterations.
type Controls struct {
	// ToolConcurrency is how many of the tools asked for in one turn may run
	// at the same time. Zero and one run them one after another, in the order
	// the model asked.
	ToolConcurrency int
	// Fallback answers a turn the main model failed, and every turn after it
	// for the rest of the run. Nil fails the run instead.
	Fallback *FallbackModel
	// Limits end a run that has spent too much.
	Limits Limits
	// ForceFirstTool makes the model call a tool on its first turn. It does
	// nothing on an agent with no tools.
	ForceFirstTool bool
	// ToolSearchAbove offers the model a search over its tools instead of all
	// their definitions when it has more than this many. Zero always sends
	// every definition.
	ToolSearchAbove int
	// SummarizeAbove replaces the older part of the conversation with a
	// summary once a request would hold more than this many tokens. Zero
	// never summarizes.
	SummarizeAbove int
	// Plan gives the model a tool to write its plan down with and to keep it
	// current, and asks it to use it for work of several steps.
	Plan bool
}

// FallbackModel is a second model with its own settings.
type FallbackModel struct {
	Model ChatModel
	// Settings are the model's name, sampling knobs, token bound, retries and
	// timeout. Its messages, tools and tool choice are the loop's to set.
	Settings ModelRequest
}

// Limits bound what one run may spend. Zero means no limit.
//
// A token or cost limit is checked between turns, because what a turn costs is
// known only once it has been answered: a run ends on the first turn that
// reaches the limit, not before it, and that turn's answer is kept when it is
// one. Tokens spent inside tools (a sub-agent's, a vector store's) count.
type Limits struct {
	// TotalTokens is prompt and completion tokens together.
	TotalTokens int
	// ToolCalls is how many tools may run. The calls over it are answered
	// with the refusal, and the model is asked to answer with what it has.
	ToolCalls int
	// Cost is in the currency the two prices are in, which are per million
	// tokens. It cannot be enforced without a price.
	Cost        float64
	InputPrice  float64
	OutputPrice float64
}

// StopReason names the limit that ended a run.
type StopReason string

const (
	StoppedByTokens StopReason = "tokens"
	StoppedByCost   StopReason = "cost"
)

// What an agent ended by a limit answers with, worded as MaxIterationsMessage
// is.
const (
	TokenLimitMessage = "Agent stopped due to its token limit."
	CostLimitMessage  = "Agent stopped due to its cost limit."
)

// MaxToolConcurrency bounds Controls.ToolConcurrency, so one turn asking for a
// hundred tools does not open a hundred connections at once.
const MaxToolConcurrency = 16

func (limits Limits) cost(usage Usage) float64 {
	prompt, completion := usage.PromptTokens, usage.CompletionTokens
	return (float64(prompt)*limits.InputPrice + float64(completion)*limits.OutputPrice) / 1_000_000
}

// reached names the limit a run's spending has reached.
func (limits Limits) reached(usage Usage) (StopReason, string) {
	total := usage.TotalTokens
	if sum := usage.PromptTokens + usage.CompletionTokens; sum > total {
		total = sum
	}
	if limits.TotalTokens > 0 && total >= limits.TotalTokens {
		return StoppedByTokens, TokenLimitMessage
	}
	if limits.Cost > 0 && limits.cost(usage) >= limits.Cost {
		return StoppedByCost, CostLimitMessage
	}
	return "", ""
}

func (controls Controls) validate() error {
	if controls.Limits.Cost > 0 && controls.Limits.InputPrice <= 0 && controls.Limits.OutputPrice <= 0 {
		return errors.New("a cost limit needs the price of the model's input or output tokens")
	}
	if controls.Limits.Cost < 0 || controls.Limits.InputPrice < 0 || controls.Limits.OutputPrice < 0 {
		return errors.New("a cost limit and its prices cannot be negative")
	}
	if controls.Fallback != nil && controls.Fallback.Model == nil {
		return errors.New("the fallback model is missing")
	}
	return nil
}

// reservedToolNames are the names the loop's own tools go by under these
// controls. An attached tool of the same name would be unreachable.
func (controls Controls) checkReserved(attached map[string]Tool) error {
	reserved := map[string]string{}
	if controls.Plan {
		reserved[PlanToolName] = "the agent's plan"
	}
	if controls.searches(len(attached)) {
		reserved[SearchToolsName] = "the tool search"
	}
	for name, use := range reserved {
		if _, clash := attached[name]; clash {
			return fmt.Errorf("tool %q is reserved for %s; rename the attached tool", name, use)
		}
	}
	return nil
}

func (controls Controls) searches(tools int) bool {
	return controls.ToolSearchAbove > 0 && tools > controls.ToolSearchAbove
}
