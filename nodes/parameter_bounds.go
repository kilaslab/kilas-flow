package nodes

import (
	"fmt"
	"math"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A number nothing could honour is refused when the node is saved, rather than
// replaced by a default at run that nobody chose. A number written as text
// counts, because a run reads it as the number.
//
// These checks belong in a definition's ValidateNew. In Validate they would
// stop an active workflow that was activated before the check existed, and has
// run with that default ever since.

// maxNodeTimeoutSeconds is the longest time limit a node may ask for: the
// longest a run lasts unless the deployment raises it.
const maxNodeTimeoutSeconds = 3600

// unwritten reports a parameter there is nothing to check in: absent, left
// blank, or an expression whose value only a run knows.
func unwritten(value any) bool {
	return value == nil || value == "" || expression.IsExpression(value)
}

// wholeInRange reads a parameter as a whole number from low to high.
func wholeInRange(raw any, name string, low, high int) (int, error) {
	value, isNumber := numberIn(raw)
	if !isNumber || value != math.Trunc(value) || value < float64(low) || value > float64(high) {
		return 0, fmt.Errorf("%s must be a whole number from %d to %d, got %v", name, low, high, raw)
	}
	return int(value), nil
}

// checkWhole checks a parameter that says how many: a part of one is none, and was cut
// off at run.
func checkWhole(parameters map[string]any, key string, low, high int) error {
	if unwritten(parameters[key]) {
		return nil
	}
	_, err := wholeInRange(parameters[key], key, low, high)
	return err
}

// checkSwitch checks a parameter that is on or off. As text it was off, whatever it said.
func checkSwitch(parameters map[string]any, key string) error {
	if _, isSwitch := parameters[key].(bool); isSwitch || unwritten(parameters[key]) {
		return nil
	}
	return fmt.Errorf("%s must be true or false, and not text, got %v", key, parameters[key])
}

// maxModelTokens is far past what any model answers with, and stops a mistyped
// number.
const maxModelTokens = 10_000_000

// checkModelOptions checks the numbers of a model node, which the run would
// otherwise replace by its defaults. They sit in Options, and the
// OpenAI-compatible node also has its token limit beside it.
func checkModelOptions(n workflow.Node) error {
	parameters := n.Parameters
	for _, values := range []map[string]any{parameters, mapValue(parameters[modelOptionsKey])} {
		for _, bound := range []struct {
			key       string
			low, high int
		}{
			{ModelOptionMaxTokens, 1, maxModelTokens},
			{AnthropicOptionMaxTokens, 1, maxModelTokens},
			// Zero is the deployment's own timeout; the run refuses one above
			// the deployment's ceiling.
			{ModelOptionTimeout, 0, math.MaxInt32},
			{ModelOptionMaxRetries, 0, ai.MaxModelRetries},
		} {
			raw := values[bound.key]
			if unwritten(raw) {
				continue
			}
			// n8n writes -1 for no token limit of the node's own.
			if number, _ := numberIn(raw); number == -1 && bound.key == ModelOptionMaxTokens {
				continue
			}
			if _, err := wholeInRange(raw, bound.key, bound.low, bound.high); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkTimeoutSeconds checks the time limit a node carries under key, or under
// the key that timeoutParameter falls back to.
func checkTimeoutSeconds(key string) workflow.ConfigValidator {
	return func(n workflow.Node) error { return timeoutInRange(n.Parameters, key) }
}

func timeoutInRange(parameters map[string]any, key string) error {
	raw := parameters[key]
	if raw == nil {
		raw, key = parameters[legacyTimeoutKey], legacyTimeoutKey
	}
	if unwritten(raw) {
		return nil
	}
	if seconds, isNumber := numberIn(raw); !isNumber || seconds <= 0 || seconds > maxNodeTimeoutSeconds {
		return fmt.Errorf("%s must be a number of seconds above 0 and at most %d, got %v", key, maxNodeTimeoutSeconds, raw)
	}
	return nil
}

// wholeNumberFrom1 is a ValidateNew for a parameter that says how many: 2.5 was cut to 2,
// and what is below 1 counted as 1.
func wholeNumberFrom1(key, label string) workflow.ConfigValidator {
	return func(n workflow.Node) error {
		// A run says what to do with an expression written as plain text.
		if unwritten(n.Parameters[key]) || datastoreBraced(n.Parameters[key]) {
			return nil
		}
		_, err := wholeInRange(n.Parameters[key], fmt.Sprintf("%q", label), 1, math.MaxInt32)
		return err
	}
}

// setDuplicates checks how often Edit Fields is to put out an item, where it is to.
func setDuplicates(n workflow.Node) error {
	if !boolValue(n.Parameters["duplicateItem"]) {
		return nil
	}
	return wholeNumberFrom1("duplicateCount", "Duplicate count")(n)
}

// maxMemoryMinutes is a hundred years: past it the age no longer fits the
// clock's own type and comes out as any other one.
const maxMemoryMinutes = 100 * 366 * 24 * 60

// checkMemoryNumbers checks how much a memory node keeps. Zero, a fraction
// under one and a text that is no number each became the node's default, and
// one message keeps an answer without its question, which is no conversation.
func checkMemoryNumbers(n workflow.Node) error {
	for _, bound := range []struct {
		key       string
		low, high int
	}{
		{"maxMessages", 2, math.MaxInt32},
		{"maxAgeMinutes", 1, maxMemoryMinutes},
		{"contextWindowLength", 1, maxChatMemoryWindow},
		{"sessionTTL", 0, math.MaxInt32},
	} {
		if raw := n.Parameters[bound.key]; !unwritten(raw) {
			if _, err := wholeInRange(raw, bound.key, bound.low, bound.high); err != nil {
				return err
			}
		}
	}
	return nil
}
