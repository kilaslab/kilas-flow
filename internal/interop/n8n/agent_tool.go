package n8n

import (
	"fmt"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// agentToolNodeType is an agent offered to another agent as a tool.
const agentToolNodeType = nodes.AgentToolNodeType

// agentToolToKilas is the agent's import with the tool's own name and
// description. n8n keeps the settings of both in the same places.
func agentToolToKilas(node Node) (map[string]any, []Unsupported) {
	parameters, issues := agentToKilas(node)
	parameters["toolName"] = nodes.NormalizeToolName(node.Name)
	if description := node.Parameters["toolDescription"]; description != nil && description != "" {
		parameters["toolDescription"] = fromN8NValue(description)
	} else {
		written := fmt.Sprintf("Hands a task to %s, an agent with tools of its own.", node.Name)
		parameters["toolDescription"] = written
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "toolDescription",
			Reason: fmt.Sprintf("this tool had no description of its own, so it was set to %q. Describe when the agent should call it.", written),
		})
	}
	if text, isText := node.Parameters["text"].(string); node.Parameters["text"] == nil || isText && strings.TrimSpace(text) == "" {
		// The agent's own fallback reads a chat's input, which is the calling
		// agent's question and not the task this one is given.
		delete(parameters, "prompt")
		for _, property := range nodes.AgentToolDefinition().Parameters {
			if property.Key == "prompt" {
				parameters["prompt"] = property.Default
			}
		}
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "text",
			Reason: "this agent had no prompt, so it was set to a task the calling agent writes",
		})
	}
	// An agent's answer to another agent is one text: nobody watches it being
	// written, and its steps are in the run's logs.
	delete(parameters, "enableStreaming")
	if steps, _ := parameters["returnIntermediateSteps"].(bool); steps {
		issues = append(issues, Unsupported{
			Severity: SeverityDropped, Field: "options.returnIntermediateSteps",
			Reason: "an AI Agent Tool hands back its answer alone; the steps it took are in the run's logs",
		})
	}
	delete(parameters, "returnIntermediateSteps")
	return parameters, issues
}

func agentToolToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters, lossy := agentToN8N(node)
	delete(parameters, "promptType")
	parameters["toolDescription"] = toN8NValue(node.Parameters["toolDescription"])
	return parameters, append(lossy, toolNameLossy(node)...)
}
