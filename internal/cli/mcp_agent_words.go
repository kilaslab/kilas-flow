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

	switch {
	case whole || scopes["datastore:write"]:
		powers = append(powers, "read and change the rows of data tables")
	case scopes["datastore:read"]:
		powers = append(powers, "read data tables")
	default:
		powers = append(powers, "NOT read data tables here, though a workflow can")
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
		best := agentToolFor(commandInWords.FindStringSubmatch(command)[1])
		if best == "" {
			return command
		}

		return mcpToolName(best)
	})
}

// agentNextActions stand in for the advice that names a tool the agent set does
// not offer, by verb path and error code.
var agentNextActions = map[string]map[string]string{
	"node describe": {"not_found": "find the type with `kilasflow node search`"},
	"run":           {"not_found": "check the id; `kilasflow workflow list` lists the workflows"},
	"skills show":   {"not_found": "pass one of those names"},
}

// agentScopeDenied is what an agent does about a step its key may not take. It
// cannot change the key, so the step is the user's.
const agentScopeDenied = "do not retry; key.may in the answer of `kilasflow context` says what this key may do, so leave this step to the user"

// agentNextAction is what to do about a failure for a caller of the agent set:
// its own advice where there is one, else the advice given.
func agentNextAction(failure *ExitError, verb Verb, advice string) string {
	if own, found := agentNextActions[verb.Path][failure.ErrCode]; found {
		return own
	}
	if advice == nextActions[scopeDeniedCode] {
		return agentScopeDenied
	}
	for _, command := range commandInWords.FindAllStringSubmatch(advice, -1) {
		if mcpToolFromCommand(command[1]) != "" && agentToolFor(command[1]) == "" {
			// A tool the caller does not have is a call that is refused.
			return "correct what the message names, then call the tool again"
		}
	}

	return advice
}

// agentToolFor is the verb of the set a command line runs, or "".
func agentToolFor(line string) string {
	best := ""
	for _, offered := range mcpAgentTools {
		if (line == offered.path || strings.HasPrefix(line, offered.path+" ")) && len(offered.path) > len(best) {
			best = offered.path
		}
	}

	return best
}

// dropRepeats takes out what a run says twice: a step's input is the output of
// the step before it, and the run's own output that of its last. A step that
// failed keeps its input, which is what it failed on.
//
// A Data table step says it once only. The trace holds the ids it touched in
// place of its rows, so they stay where they are: in the input of the step
// after it, or in the run's output when it was the last.
func dropRepeats(value any) {
	switch typed := value.(type) {
	case map[string]any:
		if runs, ok := typed["nodeRuns"].([]any); ok && len(runs) > 0 {
			summed, rows := stepsWithoutRows(runs), map[string]any{}
			last, _ := typed["output"].(map[string]any)
			for node := range summed {
				if output, put := last[node]; put {
					rows[node] = output
				}
			}
			delete(typed, "output")
			if len(rows) > 0 {
				typed["output"] = rows
			}
			for _, entry := range runs {
				if run, ok := entry.(map[string]any); ok && run["status"] == "succeeded" && !comesFrom(run["input"], summed) {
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

// stepsWithoutRows names the nodes whose recorded output is the summary of a
// Data table step, {"datastore": {"ids": …, "rows": …}} (internal/datastore).
func stepsWithoutRows(runs []any) map[string]bool {
	summed := map[string]bool{}
	for _, entry := range runs {
		run, _ := entry.(map[string]any)
		output, _ := run["output"].(map[string]any)
		if _, isSummary := output["datastore"]; isSummary {
			summed[text(run["nodeId"])] = true
		}
	}

	return summed
}

// comesFrom says whether an item of a step's input was put out by one of these
// nodes, as the item's own record of where it came from has it.
func comesFrom(input any, nodes map[string]bool) bool {
	if len(nodes) == 0 {
		return false
	}
	ports, _ := input.(map[string]any)
	for _, port := range ports {
		items, _ := port.([]any)
		for _, entry := range items {
			item, _ := entry.(map[string]any)
			paired, _ := item["pairedItem"].(map[string]any)
			from, _ := paired["from"].([]any)
			for _, step := range from {
				if source, _ := step.(map[string]any); nodes[text(source["nodeId"])] {
					return true
				}
			}
		}
	}

	return false
}
