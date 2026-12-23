package n8n

import (
	"strings"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// --- Execute Command -----------------------------------------------------------
//
// n8n's node is a command line and whether it runs once, and the native node keeps
// both names. Where the command runs is what an import has to say: in the
// workspace's own files folder, as this server's user, and only where this server
// runs commands at all.
//
// A command line with an expression in it is carried as it is, since that is the
// workflow, and reported: whatever the expression holds, the shell reads.

// ExecuteCommandNodeType is the native node n8n's executeCommand imports onto.
const ExecuteCommandNodeType = "kilasflow.executeCommand"

const executeCommandN8NType = "n8n-nodes-base.executeCommand"

func executeCommandToKilas(node Node) (map[string]any, []Unsupported) {
	converted := copyToKilas(node.Parameters, "command")
	converted["run"] = "shell"
	if once, set := node.Parameters["executeOnce"].(bool); set {
		converted["executeOnce"] = once
	}
	issues := []Unsupported{{
		Severity: SeverityLossy,
		Reason: "the command runs where KilasFlow runs, as its user, and starts in this workspace's files folder, the one Read/Write Files from Disk uses. " +
			"The programs it calls, and files it names by a path from the machine's root, have to be there. It gets a clean environment without n8n's or this server's own variables",
	}}
	if text, _ := node.Parameters["command"].(string); strings.HasPrefix(text, "=") && strings.Contains(text, "{{") {
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "command",
			Reason: "the command holds an expression, and the shell runs whatever text it turns into: a quote, a $( ) or a ; in the data is a command of its own. " +
				"It was imported as written. Where the data comes from somebody else, add it under Variables and write \"$NAME\" in the command",
		})
	}
	return converted, issues
}

func executeCommandToN8N(node workflow.Node) (map[string]any, []Lossy) {
	written := map[string]any{}
	if once, set := node.Parameters["executeOnce"].(bool); set {
		written["executeOnce"] = once
	}
	var issues []Lossy
	lossy := func(field, reason string) {
		issues = append(issues, Lossy{Severity: SeverityLossy, Field: field, Reason: reason})
	}
	if stringParameter(node.Parameters, "run") == "program" {
		words := []string{shellQuoted(stringParameter(node.Parameters, "program"))}
		expressions := false
		for _, row := range collectionRows(node.Parameters["arguments"]) {
			switch value := toN8NValue(row["value"]).(type) {
			case string:
				template, isExpression := strings.CutPrefix(value, "=")
				if _, authored := row["value"].(string); authored || !isExpression {
					words = append(words, shellQuoted(value))
					continue
				}
				expressions = true
				words = append(words, "'"+template+"'")
			}
		}
		line := strings.Join(words, " ")
		if expressions {
			line = "=" + line
			lossy("arguments", "n8n gives every command to a shell, so an argument with an expression can break out of its quotes there; check what it can hold")
		} else {
			lossy("arguments", "n8n gives every command to a shell; the program and its arguments were written as one quoted command")
		}
		written["command"] = line
	} else {
		for key, value := range copyToN8N(node.Parameters, "command") {
			written[key] = value
		}
	}
	if len(collectionRows(node.Parameters["variables"])) > 0 {
		lossy("variables", "n8n's Execute Command node has no variables of its own; the command will not find these there")
	}
	if options, _ := node.Parameters["options"].(map[string]any); len(options) > 0 {
		lossy("options", "n8n's Execute Command node has no standard input, time limit or Never Error; set On Error in its settings instead")
	}
	return written, issues
}

// shellQuoted is a word a shell reads as exactly text.
func shellQuoted(text string) string {
	return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'"
}

func collectionRows(value any) []map[string]any {
	collection, _ := value.(map[string]any)
	list, _ := collection["values"].([]any)
	rows := make([]map[string]any, 0, len(list))
	for _, entry := range list {
		if row, ok := entry.(map[string]any); ok {
			rows = append(rows, row)
		}
	}
	return rows
}
