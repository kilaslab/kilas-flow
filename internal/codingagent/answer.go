package codingagent

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/ai"
)

// answerShape is the JSON Schema a run's answer has to fit.
type answerShape struct {
	schema map[string]any
	// wrapped says the schema is not an object's, and the agent is asked for an
	// object that holds the answer: Claude Code takes nothing else.
	wrapped bool
}

// answerKey holds the answer of a wrapped shape.
const answerKey = "answer"

func shapeOf(raw json.RawMessage) (*answerShape, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	shape := &answerShape{}
	if err := json.Unmarshal(raw, &shape.schema); err != nil {
		return nil, err
	}
	if kind, _ := shape.schema["type"].(string); kind != "object" && kind != "" {
		shape.wrapped = true
		shape.schema = map[string]any{
			"type": "object", "properties": map[string]any{answerKey: shape.schema}, "required": []any{answerKey}, "additionalProperties": false,
		}
	}
	return shape, nil
}

func (shape *answerShape) raw() json.RawMessage {
	encoded, _ := json.Marshal(shape.schema)
	return encoded
}

// instructions ask for the shape in words, for an agent that has no option for
// one.
func (shape *answerShape) instructions() string {
	return "When the work is done, your last message is the answer itself. " + ai.FormatInstructions(shape.schema)
}

// read takes the answer out of what an agent finished with.
func (shape *answerShape) read(result Result) (json.RawMessage, error) {
	text := result.Text
	if len(result.Structured) > 0 {
		text = string(result.Structured)
	}
	value, err := ai.ParseAndValidateOutput(shape.schema, text)
	if err != nil {
		// The answer itself is the reader's already.
		said, _, _ := strings.Cut(err.Error(), "; raw output: ")
		return nil, fmt.Errorf("%s", clip(said, 1000))
	}
	if shape.wrapped {
		value = value.(map[string]any)[answerKey]
	}
	return json.Marshal(value)
}

// repair asks for the answer again.
func (shape *answerShape) repair(problem error) string {
	return "That answer cannot be used: " + problem.Error() + ". Do no more work. " + shape.instructions()
}
