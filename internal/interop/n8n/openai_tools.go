package n8n

import (
	"fmt"
	"sort"

	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// n8nOpenAiType is n8n's OpenAI node, the one whose Message a Model step
// calls the tools wired to it.
const n8nOpenAiType = "@n8n/n8n-nodes-langchain.openAi"

// openAiToolBoundSince is the first typeVersion of n8n's OpenAI node with a
// Max Tool Calls Iterations option. Before it the node ran its tool loop with
// no bound at all, whatever its options held.
const openAiToolBoundSince = 1.5

// openAiHiddenToolWireIssues drops the ai_tool wires into an OpenAI node that
// hides its tools (see openAiHidesTools), and reports each.
//
// n8n draws no tools input on such a node and sends the model no tools, so a
// wire left in its JSON is one n8n never followed. Carrying it would have the
// step call tools it never called; dropping it from the source before anything
// else reads the connections also lets the tool, which n8n never ran, be
// switched off as stranded rather than reported as cut loose.
func openAiHiddenToolWireIssues(source *Document) []Unsupported {
	hidden := map[string]string{}
	for _, node := range source.Nodes {
		if node.Type != n8nOpenAiType {
			continue
		}
		if why := openAiHidesTools(node); why != "" {
			hidden[node.Name] = why
		}
	}
	if len(hidden) == 0 {
		return nil
	}
	sourceNames := make([]string, 0, len(source.Connections))
	for name := range source.Connections {
		sourceNames = append(sourceNames, name)
	}
	sort.Strings(sourceNames)
	var issues []Unsupported
	for _, sourceName := range sourceNames {
		kinds := source.Connections[sourceName]
		outputs, wired := kinds[string(workflow.ConnectionTool)]
		if !wired {
			continue
		}
		kept := make([][]Target, len(outputs))
		dropped, empty := false, true
		for index, targets := range outputs {
			for _, target := range targets {
				why, hides := hidden[target.Node]
				if !hides {
					kept[index] = append(kept[index], target)
					empty = false
					continue
				}
				dropped = true
				issues = append(issues, Unsupported{
					Severity: SeverityLossy, NodeName: sourceName, Field: "connections",
					Reason: fmt.Sprintf("the %q connection from %q to %q was held back: %s, "+
						"so n8n drew no tools input on it and never sent it this tool. Clear Hide Tools or pick a model that calls functions in n8n, or "+
						"connect the tool to %q's Tools input here, to have the model call it",
						string(workflow.ConnectionTool), sourceName, target.Node, why, target.Node),
				})
			}
		}
		if !dropped {
			continue
		}
		if empty {
			delete(kinds, string(workflow.ConnectionTool))
		} else {
			kinds[string(workflow.ConnectionTool)] = kept
		}
		if len(kinds) == 0 {
			delete(source.Connections, sourceName)
		}
	}
	return issues
}

// boundUnversionedToolLoops writes maxToolsIterations 0 on every imported
// OpenAI node that n8n ran at a typeVersion before the option existed and
// that has a tool wired to it.
//
// Those versions looped on tool calls with no bound, ignoring any
// maxToolsIterations their options held; this node's default bound is 15.
// Zero is the nearest this server has to n8n's "no bound": it stops at its own
// cap on model calls (nodes.OpenAIAppMaxToolsIterations). A node with no tool runs one
// model call either way and is left as it is.
func boundUnversionedToolLoops(imported []workflow.Node, connections []workflow.Connection, sourceByID map[string]Node) []Unsupported {
	tooled := map[string]bool{}
	for _, connection := range connections {
		if connection.Kind == workflow.ConnectionTool {
			tooled[connection.Target.NodeID] = true
		}
	}
	var issues []Unsupported
	for index := range imported {
		node := &imported[index]
		source, known := sourceByID[node.ID]
		if node.Type != OpenAIAppNodeType || !tooled[node.ID] || !known ||
			source.Type != n8nOpenAiType || source.TypeVersion >= openAiToolBoundSince {
			continue
		}
		if node.Parameters == nil {
			node.Parameters = map[string]any{}
		}
		options, _ := node.Parameters["options"].(map[string]any)
		if options == nil {
			options = map[string]any{}
			node.Parameters["options"] = options
		}
		options[appOptionMaxToolsIterations] = 0.0
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, NodeName: node.Name, NodeID: node.ID, Field: "options." + appOptionMaxToolsIterations,
			Reason: fmt.Sprintf("n8n's OpenAI node before version %v called tools with no bound on the number of model calls; "+
				"Max Tool Calls Iterations was set to 0, which here stops at this server's cap of %d model calls",
				openAiToolBoundSince, nodes.OpenAIAppMaxToolsIterations),
		})
	}
	return issues
}

// openAiModelsWithoutFunctionCalls are the model ids for which n8n's OpenAI
// node, from typeVersion 1.2, shows its hidden Hide Tools parameter, whose
// default is "hide": these models take no function definitions.
var openAiModelsWithoutFunctionCalls = map[string]bool{
	"babbage-002": true, "dall-e-2": true, "dall-e-3": true, "davinci-002": true,
	"gpt-3.5-turbo-0301": true, "gpt-3.5-turbo-16k": true, "gpt-3.5-turbo-16k-0613": true,
	"gpt-3.5-turbo-instruct": true, "gpt-3.5-turbo-instruct-0914": true,
	"gpt-4-0314": true, "gpt-4-32k-0314": true, "gpt-4-vision-preview": true,
	"text-embedding-3-large": true, "text-embedding-3-small": true, "text-embedding-ada-002": true,
	"tts-1": true, "tts-1-1106": true, "tts-1-hd": true, "tts-1-hd-1106": true, "whisper-1": true,
}

// openAiHidesTools says why an n8n OpenAI node sends its model no tools, or ""
// when it sends them. An explicit hideTools "hide" hides them. So does an
// absent hideTools from 1.2 on a model in openAiModelsWithoutFunctionCalls,
// since n8n then resolves the parameter to its default, "hide". A model chosen
// by expression is read only at run time, so it hides nothing here.
func openAiHidesTools(node Node) string {
	value, set := node.Parameters["hideTools"]
	if set {
		if value == "hide" {
			return fmt.Sprintf("Hide Tools (hideTools) is \"hide\" on %q", node.Name)
		}
		return ""
	}
	if node.TypeVersion != 0 && node.TypeVersion < 1.2 {
		return ""
	}
	model := node.Parameters["modelId"]
	if locator, ok := model.(map[string]any); ok {
		model = locator["value"]
	}
	if name, ok := model.(string); ok && openAiModelsWithoutFunctionCalls[name] {
		return fmt.Sprintf("%q runs %s, which n8n sends no tools to", node.Name, name)
	}
	return ""
}
