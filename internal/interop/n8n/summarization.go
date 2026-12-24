package n8n

import (
	"fmt"
	"sort"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The Summarization Chain, @n8n/n8n-nodes-langchain.chainSummarization.
//
// n8n's version 1 always read a document loader and named its method under
// `type`, with the prompts straight in its options. Versions 2 and 2.1 read
// the items (as JSON, or as binary) or a document loader, split the text with
// their own sizes or a splitter sub-node, and keep the method and prompts in
// options.summarizationMethodAndPrompts. Every one of them lands on this
// server's version 2, which reads the same choices; version 1 of this
// server's chain is a different, older shape that only native workflows use.

// summarizationTargetVersion is where every n8n Summarization Chain lands.
var summarizationTargetVersion = workflow.V(2)

// summarizationMethods are the methods both sides run, under n8n's names.
var summarizationMethods = map[string]bool{"map_reduce": true, "refine": true, "stuff": true}

// summarizationImportVersion lands n8n's version 1 on this server's version
// 2: it always read a document loader, which only version 2 does here. Later
// versions keep their own number, which resolves down to 2.
func summarizationImportVersion(node Node) workflow.TypeVersion {
	if node.TypeVersion < 2 {
		return summarizationTargetVersion
	}
	return workflow.TypeVersion{}
}

// refuseUnsupportedSummarizationInput refuses the input this server's chain
// does not read, and an input mode it does not know.
func refuseUnsupportedSummarizationInput(node Node) string {
	operation, isText := node.Parameters["operationMode"].(string)
	if !isText {
		if node.Parameters["operationMode"] != nil {
			return "this chain chose its input with an expression, which this server's Summarization Chain cannot " +
				"follow: its ports depend on the choice. Set Data to summarize to one value before activating"
		}
		return ""
	}
	switch operation {
	case "", "nodeInputJson", "nodeInputBinary", "documentLoader":
		return ""
	default:
		return fmt.Sprintf("this chain's input mode %q is not one this server's Summarization Chain has; it reads the "+
			"items, the file each item carries or a Default Data Loader. Rebuild the step before activating", operation)
	}
}

// chainSummarizationToKilas maps any of n8n's versions onto this server's
// version 2.
func chainSummarizationToKilas(node Node) (map[string]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	converted := map[string]any{}
	options, _ := node.Parameters["options"].(map[string]any)

	var method any
	var prompts map[string]any
	if node.TypeVersion < 2 {
		converted["operationMode"] = "documentLoader"
		method = node.Parameters["type"]
		prompts = options
		issues = append(issues, unknownSummarizationKeys(node.Parameters, "", "type", "options")...)
		issues = append(issues, unknownSummarizationKeys(options, "options.",
			"combineMapPrompt", "prompt", "refinePrompt", "refineQuestionPrompt")...)
	} else {
		if mode := stringParameter(node.Parameters, "operationMode"); mode != "" {
			converted["operationMode"] = mode
		} else {
			converted["operationMode"] = "nodeInputJson"
		}
		readsItself := converted["operationMode"] == "nodeInputJson" || converted["operationMode"] == "nodeInputBinary"
		if readsItself {
			switch chunking := node.Parameters["chunkingMode"].(type) {
			case nil:
			case string:
				if chunking != "simple" && chunking != "advanced" {
					issues = append(issues, Unsupported{
						Severity: SeverityBlocking, Field: "chunkingMode",
						Reason: fmt.Sprintf("this chain chunked its text with the %q strategy, which this server's Summarization "+
							"Chain does not have: it splits with its own sizes (simple) or a Text Splitter sub-node (advanced). "+
							"Pick one before activating", chunking),
					})
				} else {
					converted["chunkingMode"] = chunking
				}
			default:
				converted["chunkingMode"] = fromN8NValue(chunking)
				issues = append(issues, Unsupported{
					Severity: SeverityBlocking, Field: "chunkingMode",
					Reason: "this chain chose its chunking strategy with an expression; this server's chain needs one value, " +
						"since a Text Splitter port exists only for the advanced strategy. Pick one before activating",
				})
			}
			for _, key := range []string{"chunkSize", "chunkOverlap"} {
				if value, present := node.Parameters[key]; present {
					converted[key] = fromN8NValue(value)
				}
			}
		}
		methodAndPrompts, _ := options["summarizationMethodAndPrompts"].(map[string]any)
		prompts, _ = methodAndPrompts["values"].(map[string]any)
		method = prompts["summarizationMethod"]
		issues = append(issues, unknownSummarizationKeys(node.Parameters, "",
			"operationMode", "chunkingMode", "chunkSize", "chunkOverlap", "options")...)
		issues = append(issues, unknownSummarizationKeys(options, "options.",
			"summarizationMethodAndPrompts", "batching", "binaryDataKey")...)
		issues = append(issues, unknownSummarizationKeys(prompts, "options.summarizationMethodAndPrompts.values.",
			"summarizationMethod", "combineMapPrompt", "prompt", "refinePrompt", "refineQuestionPrompt")...)
		if key, present := options["binaryDataKey"]; present {
			if converted["operationMode"] == "nodeInputBinary" {
				converted["options"] = map[string]any{"binaryDataKey": fromN8NValue(key)}
			} else {
				issues = append(issues, Unsupported{
					Severity: SeverityDropped, Field: "options.binaryDataKey",
					Reason: "the binary field only matters when the chain summarizes binary input, which this one does not; n8n ignores it too",
				})
			}
		}
	}

	resolvedMethod := "map_reduce"
	switch typed := method.(type) {
	case nil:
	case string:
		if summarizationMethods[typed] {
			resolvedMethod = typed
			converted["summarizationMethod"] = typed
		} else if typed != "" {
			issues = append(issues, Unsupported{
				Severity: SeverityBlocking, Field: "summarizationMethod",
				Reason: fmt.Sprintf("this chain summarized with the %q method, which this server's Summarization Chain does "+
					"not have: it runs map_reduce, refine and stuff. Pick one before activating", typed),
			})
		}
	default:
		converted["summarizationMethod"] = fromN8NValue(typed)
		resolvedMethod = ""
	}
	issues = append(issues, summarizationPrompts(prompts, resolvedMethod, node.TypeVersion < 2, converted)...)

	outputKey, outputIssues := summarizationOutputKey(node, options)
	converted["outputKey"] = outputKey
	issues = append(issues, outputIssues...)
	return converted, issues
}

// summarizationPrompts carries the prompts the chosen method reads, under
// this server's names. n8n's own `prompt` is two prompts by method: the one
// that combines the summaries in map-reduce, and the only one in stuff. A
// prompt the method never reads is named rather than kept, since n8n ignores
// it too. With the method an expression, every prompt is carried.
func summarizationPrompts(prompts map[string]any, method string, legacy bool, converted map[string]any) []Unsupported {
	issues := make([]Unsupported, 0)
	field := "options.summarizationMethodAndPrompts.values."
	if legacy {
		field = "options."
	}
	targets := map[string]map[string]string{
		"map_reduce": {"combineMapPrompt": "mapPrompt", "prompt": "combinePrompt"},
		"stuff":      {"prompt": "stuffPrompt"},
		"refine":     {"refineQuestionPrompt": "initialPrompt", "refinePrompt": "refinePrompt"},
		"": {
			"combineMapPrompt": "mapPrompt", "refineQuestionPrompt": "initialPrompt", "refinePrompt": "refinePrompt",
		},
	}[method]
	requirements := map[string][]string{
		"mapPrompt": {"text"}, "combinePrompt": {"text"}, "stuffPrompt": {"text"},
		"initialPrompt": {"text"}, "refinePrompt": {"existing_answer", "text"},
	}
	keys := make([]string, 0, len(prompts))
	for key := range prompts {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if key == "summarizationMethod" {
			continue
		}
		value := prompts[key]
		if method == "" && key == "prompt" {
			// The method is decided per item, so the one n8n prompt lands
			// on both places it could mean.
			converted["combinePrompt"] = fromN8NValue(value)
			converted["stuffPrompt"] = fromN8NValue(value)
			continue
		}
		target, read := targets[key]
		if !read {
			if _, known := map[string]bool{"combineMapPrompt": true, "prompt": true, "refinePrompt": true, "refineQuestionPrompt": true}[key]; known {
				issues = append(issues, Unsupported{
					Severity: SeverityDropped, Field: field + key,
					Reason: fmt.Sprintf("the %s method never reads this prompt, in n8n or here, so it was not carried", method),
				})
			}
			continue
		}
		converted[target] = fromN8NValue(value)
		template, isText := value.(string)
		if !isText || strings.HasPrefix(template, "=") || strings.TrimSpace(template) == "" {
			continue
		}
		for _, variable := range requirements[target] {
			if !strings.Contains(strings.ReplaceAll(template, "{{", ""), "{"+variable+"}") {
				issues = append(issues, Unsupported{
					Severity: SeverityBlocking, Field: field + key,
					Reason: fmt.Sprintf("this prompt has no {%s} placeholder, so the model would never see %s; this server's "+
						"chain refuses to run it that way. Add {%s} where it belongs before activating", variable,
						map[string]string{"text": "the text", "existing_answer": "the summary so far"}[variable], variable),
				})
			}
		}
	}
	return issues
}

// summarizationOutputKey names where the summary lands, which is n8n's
// version difference: 2 answers {response}, and 2.1 answers {output} when it
// runs its items in batches, which it does unless the batch size is 1.
func summarizationOutputKey(node Node, options map[string]any) (string, []Unsupported) {
	issues := make([]Unsupported, 0)
	batching, _ := options["batching"].(map[string]any)
	if node.TypeVersion < 2.1 {
		if len(batching) > 0 {
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: "options.batching",
				Reason: "batching exists from n8n 2.1 on; this node is older and n8n ignored it",
			})
		}
		return "response", issues
	}
	if delay, present := batching["delayBetweenBatches"]; present {
		if milliseconds, isNumber := delay.(float64); !isNumber || milliseconds > 0 {
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: "options.batching.delayBetweenBatches",
				Reason: "n8n paused between batches of items; this server summarizes the items one after another with no pause. " +
					"Add a Wait node in a loop if a model's rate limit needs the pause",
			})
		}
	}
	size, present := batching["batchSize"]
	if !present {
		return "output", issues
	}
	switch typed := size.(type) {
	case float64:
		if typed <= 1 {
			return "response", issues
		}
		return "output", issues
	default:
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "options.batching.batchSize",
			Reason: "the batch size was an expression, and it decides where n8n put the summary (output.output_text in " +
				"batches, response.output_text one at a time). The summary lands at output.output_text; change Output field if " +
				"the expression meant one at a time",
		})
		return "output", issues
	}
}

// unknownSummarizationKeys names keys the chain has no reading for, so none
// is dropped quietly.
func unknownSummarizationKeys(parameters map[string]any, prefix string, known ...string) []Unsupported {
	allowed := map[string]bool{}
	for _, key := range known {
		allowed[key] = true
	}
	keys := make([]string, 0, len(parameters))
	for key := range parameters {
		if !allowed[key] && !strings.HasPrefix(key, "notice") {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	issues := make([]Unsupported, 0, len(keys))
	for _, key := range keys {
		issues = append(issues, Unsupported{
			Severity: SeverityDropped, Field: prefix + key,
			Reason: "this setting is not one this server's Summarization Chain reads, so it was not carried",
		})
	}
	return issues
}

// summarizationExportVersion writes the version whose output layout the node
// has: 2.1 puts the summary under output, 2 under response. Version 1 of this
// server's chain goes out at 2.1, as it always has.
func summarizationExportVersion(node workflow.Node) float64 {
	if node.TypeVersion.Compare(summarizationTargetVersion) < 0 {
		return 2.1
	}
	if stringParameter(node.Parameters, "outputKey") == "output" {
		return 2.1
	}
	return 2
}

// namedTextLoss is about a chain that names the text to summarize.
var namedTextLoss = Lossy{
	Severity: SeverityLossy, Field: "textToSummarize",
	Reason: "n8n's chain summarizes every text value in the item and has no field to name one text, so it " +
		"was not carried. Keep only that text on the item (an Edit Fields node) before the chain",
}

// chainSummarizationToN8N writes the chain back in n8n's version 2 shape.
func chainSummarizationToN8N(node workflow.Node) (map[string]any, []Lossy) {
	if node.TypeVersion.Compare(summarizationTargetVersion) < 0 {
		return chainSummarizationV1ToN8N(node)
	}
	lossy := make([]Lossy, 0)
	parameters := map[string]any{}
	mode := stringParameter(node.Parameters, "operationMode")
	if mode == "" {
		mode = "nodeInputJson"
	}
	parameters["operationMode"] = mode
	if mode == "nodeInputJson" || mode == "nodeInputBinary" {
		for _, key := range []string{"chunkingMode", "chunkSize", "chunkOverlap"} {
			if value, present := node.Parameters[key]; present {
				parameters[key] = toN8NValue(value)
			}
		}
		if value, present := node.Parameters["textToSummarize"]; present && value != nil && value != "" && mode == "nodeInputJson" {
			lossy = append(lossy, namedTextLoss)
		}
	}

	values := map[string]any{}
	method := node.Parameters["summarizationMethod"]
	if method != nil {
		values["summarizationMethod"] = toN8NValue(method)
	}
	methodName, _ := method.(string)
	if methodName == "" && method == nil {
		methodName = "map_reduce"
	}
	sources := map[string][][2]string{
		"map_reduce": {{"mapPrompt", "combineMapPrompt"}, {"combinePrompt", "prompt"}},
		"stuff":      {{"stuffPrompt", "prompt"}},
		"refine":     {{"initialPrompt", "refineQuestionPrompt"}, {"refinePrompt", "refinePrompt"}},
		"":           {{"mapPrompt", "combineMapPrompt"}, {"initialPrompt", "refineQuestionPrompt"}, {"refinePrompt", "refinePrompt"}, {"combinePrompt", "prompt"}},
	}[methodName]
	for _, pair := range sources {
		if value, present := node.Parameters[pair[0]]; present && value != nil && value != "" {
			values[pair[1]] = toN8NValue(value)
		}
	}
	if methodName == "" {
		if stuff, combine := node.Parameters["stuffPrompt"], node.Parameters["combinePrompt"]; stuff != nil && stuff != "" &&
			fmt.Sprint(stuff) != fmt.Sprint(combine) {
			lossy = append(lossy, Lossy{
				Severity: SeverityLossy, Field: "stuffPrompt",
				Reason: "n8n keeps one prompt for stuff and for combining in map-reduce, and the method here is an expression; " +
					"the combine prompt was written, and the stuff prompt was not",
			})
		}
	}
	options := map[string]any{}
	if len(values) > 0 {
		options["summarizationMethodAndPrompts"] = map[string]any{"values": values}
	}
	if key, present := mapValue(node.Parameters["options"])["binaryDataKey"]; present && key != nil && key != "" && mode == "nodeInputBinary" {
		options["binaryDataKey"] = toN8NValue(key)
	}
	if limit, present := mapValue(node.Parameters["options"])["maxChunks"]; present && limit != nil {
		if number, isNumber := limit.(float64); !isNumber || number != 100 {
			lossy = append(lossy, Lossy{
				Severity: SeverityLossy, Field: "options.maxChunks",
				Reason: "n8n's chain has no bound on how many chunks one item splits into, so the bound was not carried",
			})
		}
	}
	switch key := stringParameter(node.Parameters, "outputKey"); key {
	case "", "response", "output":
	default:
		lossy = append(lossy, Lossy{
			Severity: SeverityLossy, Field: "outputKey",
			Reason: fmt.Sprintf("n8n's chain writes the summary under response or output, not %q; it was written as version 2's response", key),
		})
	}
	if len(options) > 0 {
		parameters["options"] = options
	}
	return parameters, lossy
}

// chainSummarizationV1ToN8N writes this server's version 1 back: the together
// mode is n8n's JSON-input one, and the per-item mode is named as the
// difference it is, because n8n's node has no per-item spelling.
func chainSummarizationV1ToN8N(node workflow.Node) (map[string]any, []Lossy) {
	lossy := make([]Lossy, 0)
	parameters := map[string]any{"operationMode": "nodeInputJson"}
	if stringParameter(node.Parameters, "operationMode") == "perItem" {
		lossy = append(lossy, Lossy{
			Severity: SeverityLossy, Field: "operationMode",
			Reason: "this chain summarized each item on its own. n8n's Summarization Chain has no per-item mode, so it " +
				"exports as the whole-input mode; the two read the same items differently",
		})
	}
	if value := node.Parameters["textToSummarize"]; value != nil && value != "" {
		lossy = append(lossy, namedTextLoss)
	}
	if options, present := node.Parameters["options"]; present {
		parameters["options"] = toN8NValue(options)
	}
	return parameters, lossy
}

func mapValue(value any) map[string]any {
	typed, _ := value.(map[string]any)
	return typed
}
