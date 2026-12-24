package cli

import (
	"regexp"
	"strings"
)

// agentPowers says in words what the key's scopes let an agent do, and what
// they do not, so it asks its user in time.
func agentPowers(identity map[string]any) []string {
	held, _ := identity["scopes"].([]any)
	scopes := make(map[string]bool, len(held))
	for _, scope := range held {
		scopes[text(scope)] = true
	}
	whole := len(held) == 0

	powers := []string{"read workflows and runs"}
	if whole || scopes["workflow:write"] {
		powers = append(powers, "make and change workflows")
	}
	if whole || scopes["workflow:run"] {
		powers = append(powers, "run workflows")
	}
	switch {
	case whole:
		powers = append(powers, "switch workflows on and off")
	case scopes["workflow:activate"]:
		powers = append(powers, "switch on and off the workflows made with this key")
	default:
		powers = append(powers, "NOT switch a workflow on: the user does that")
	}

	return append(powers, "NOT save credentials: the user does that")
}

// commandInWords is a command an error suggests, as the CLI writes it.
var commandInWords = regexp.MustCompile("`kilasflow ([^`]+)`")

// agentWords turns the commands an error suggests into the tools they are here.
// One that is no tool for agents stays: it is still what a person runs.
func agentWords(message string) string {
	message = strings.ReplaceAll(message, nextActions[confirmationCode], "pass confirm: true if the user asked for this")

	return commandInWords.ReplaceAllStringFunc(message, func(command string) string {
		line := commandInWords.FindStringSubmatch(command)[1]
		best := ""
		for _, offered := range mcpAgentTools {
			if (line == offered.path || strings.HasPrefix(line, offered.path+" ")) && len(offered.path) > len(best) {
				best = offered.path
			}
		}
		if best == "" {
			return command
		}

		return mcpToolName(best)
	})
}

// dropRepeats takes out what a run says twice: a step's input is the output of
// the step before it, and the run's own output that of its last. A step that
// failed keeps its input, which is what it failed on.
func dropRepeats(value any) {
	switch typed := value.(type) {
	case map[string]any:
		if runs, ok := typed["nodeRuns"].([]any); ok && len(runs) > 0 {
			delete(typed, "output")
			for _, entry := range runs {
				if run, ok := entry.(map[string]any); ok && run["status"] == "succeeded" {
					delete(run, "input")
				}
			}
		}
		for _, inner := range typed {
			dropRepeats(inner)
		}
	case []any:
		for _, inner := range typed {
			dropRepeats(inner)
		}
	}
}
