package ai

import (
	"encoding/json"
	"fmt"
	"strings"
)

// PlanToolName is the tool an agent writes its plan with.
const PlanToolName = "update_plan"

// maxPlanSteps bounds a plan: past it a model is listing, not planning.
const maxPlanSteps = 50

// PlanStep is one step of an agent's plan.
type PlanStep struct {
	Step string `json:"step"`
	// Status is pending, in_progress or completed.
	Status string `json:"status"`
}

const (
	planPending    = "pending"
	planInProgress = "in_progress"
	planCompleted  = "completed"
)

// planInstructions joins the system prompt of an agent that plans.
const planInstructions = "When the request takes more than two steps, call " + PlanToolName + " first with the whole plan. " +
	"Call it again whenever a step starts, finishes or changes, always with every step and its current status. " +
	"Keep at most one step in_progress. Skip the plan for a request you can answer directly."

func planDefinition() ToolDefinition {
	return ToolDefinition{
		Name:        PlanToolName,
		Description: "Write down or update your plan for the current request. Each call replaces the whole plan.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"steps": map[string]any{
					"type":        "array",
					"description": "Every step of the plan, in order.",
					"items": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"step":   map[string]any{"type": "string", "description": "What the step does, in a few words."},
							"status": map[string]any{"type": "string", "enum": []string{planPending, planInProgress, planCompleted}},
						},
						"required": []string{"step", "status"},
					},
				},
			},
			"required": []string{"steps"},
		},
	}
}

// readPlan reads the plan out of a call's arguments. A step may be a plain
// string, which is how a small model tends to write one; it is pending.
func readPlan(arguments json.RawMessage) ([]PlanStep, error) {
	var payload struct {
		Steps []json.RawMessage `json:"steps"`
	}
	if err := json.Unmarshal(arguments, &payload); err != nil {
		return nil, fmt.Errorf("the plan could not be read: %w", err)
	}
	if len(payload.Steps) == 0 {
		return nil, fmt.Errorf("the plan has no steps; send every step in steps")
	}
	if len(payload.Steps) > maxPlanSteps {
		return nil, fmt.Errorf("the plan has %d steps and at most %d are kept; plan in larger steps", len(payload.Steps), maxPlanSteps)
	}
	plan := make([]PlanStep, 0, len(payload.Steps))
	for index, raw := range payload.Steps {
		var step PlanStep
		var text string
		if json.Unmarshal(raw, &text) == nil {
			step = PlanStep{Step: text}
		} else if err := json.Unmarshal(raw, &step); err != nil {
			return nil, fmt.Errorf("step %d of the plan could not be read: %w", index+1, err)
		}
		step.Step = strings.TrimSpace(step.Step)
		if step.Step == "" {
			return nil, fmt.Errorf("step %d of the plan is empty", index+1)
		}
		switch step.Status {
		case "":
			step.Status = planPending
		case planPending, planInProgress, planCompleted:
		default:
			return nil, fmt.Errorf("step %d of the plan has status %q; use %s, %s or %s", index+1, step.Status, planPending, planInProgress, planCompleted)
		}
		plan = append(plan, step)
	}
	return plan, nil
}

// planSummary is what the model reads back after writing its plan: where it
// stands and what comes next, so a long run is reminded of both.
func planSummary(plan []PlanStep) string {
	done := 0
	next := ""
	for _, step := range plan {
		if step.Status == planCompleted {
			done++
			continue
		}
		if next == "" {
			next = step.Step
		}
	}
	if next == "" {
		return fmt.Sprintf("Plan saved. All %d steps are completed.", len(plan))
	}
	return fmt.Sprintf("Plan saved. %d of %d steps completed. Next: %s", done, len(plan), next)
}
