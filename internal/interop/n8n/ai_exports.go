package n8n

import (
	"encoding/json"
	"fmt"
	"net/url"
	"reflect"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// Two AI nodes here are several of n8n's: the Embeddings node calls whichever
// API its base URL names, and the parser has the item list as one of its
// schemas. An export reads the settings to find the one that does the same.

// embeddingsExportMapping is the provider's own n8n node for embeddings that
// call Ollama or Gemini, and false for any other address or for a node with
// options of OpenAI's, which goes out as OpenAI's with its address.
func embeddingsExportMapping(node workflow.Node) (mapping, bool) {
	if node.Type != EmbeddingsNodeType {
		return mapping{}, false
	}
	stored, _ := node.Parameters["options"].(map[string]any)
	for key, value := range stored {
		// An option an import kept, such as the dimensions, is one of n8n's
		// OpenAI node, and the provider's own node has none of them.
		if key != "baseURL" && value != nil && value != "" {
			return mapping{}, false
		}
	}
	if size := node.Parameters[nodes.EmbeddingsDimensionsKey]; size != nil && size != "" {
		return mapping{}, false
	}
	entry := mapping{kilasType: node.Type, kilasVersion: workflow.V(1), versionFor: onlyVersionOne}
	base := strings.TrimRight(stringParameter(node.Parameters, "baseUrl"), "/")
	if base == geminiEmbeddingsBaseURL {
		entry.n8nType, entry.toN8N = "@n8n/n8n-nodes-langchain.embeddingsGoogleGemini", geminiEmbeddingsToN8N
		return entry, true
	}
	// Ollama runs anywhere and is known by its port.
	if address, err := url.Parse(base); err == nil && address.Port() == ollamaPort {
		entry.n8nType, entry.toN8N = "@n8n/n8n-nodes-langchain.embeddingsOllama", ollamaEmbeddingsToN8N
		return entry, true
	}
	return mapping{}, false
}

const ollamaPort = "11434"

// onlyVersionOne is the version of an n8n node that has no other. The node here
// may carry the number of the n8n node it was imported from, which is another.
func onlyVersionOne(workflow.Node) float64 { return 1 }

func ollamaEmbeddingsToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters := map[string]any{"model": embeddingsModel(node)}
	lossy := embeddingsTimeoutLoss(node)
	// The address n8n's credential starts with needs no word.
	if base := strings.TrimSuffix(strings.TrimRight(stringParameter(node.Parameters, "baseUrl"), "/"), "/v1"); base != "http://localhost:"+ollamaPort {
		lossy = append(lossy, Lossy{
			Severity: SeverityLossy, Field: "baseUrl",
			Reason: fmt.Sprintf("n8n keeps Ollama's address in the credential; set the base URL there to %s", shownText(base)),
		})
	}
	return parameters, lossy
}

func geminiEmbeddingsToN8N(node workflow.Node) (map[string]any, []Lossy) {
	model := embeddingsModel(node)
	if name, isText := model.(string); isText && name != "" && !strings.HasPrefix(name, "=") && !strings.HasPrefix(name, "models/") {
		model = "models/" + name
	}
	return map[string]any{"modelName": model}, embeddingsTimeoutLoss(node)
}

// embeddingsOpenAiToN8N writes the address where n8n's node has it, among the
// options. The rest of the options are the ones an import kept.
func embeddingsOpenAiToN8N(node workflow.Node) (map[string]any, []Lossy) {
	options := map[string]any{}
	stored, _ := node.Parameters["options"].(map[string]any)
	for key, value := range stored {
		options[key] = toN8NValue(value)
	}
	delete(options, "baseURL")
	if base := stringParameter(node.Parameters, "baseUrl"); base != "" && strings.TrimRight(base, "/") != nodes.DefaultEmbeddingsBaseURL {
		options["baseURL"] = base
	}
	if size := toN8NValue(node.Parameters[nodes.EmbeddingsDimensionsKey]); size != nil && size != "" {
		options["dimensions"] = size
	}
	return map[string]any{"model": embeddingsModel(node), "options": options}, embeddingsTimeoutLoss(node)
}

// embeddingsModel is the node's model, or its default written out: n8n's
// default is another one, whose vectors do not match.
func embeddingsModel(node workflow.Node) any {
	if model := toN8NValue(node.Parameters["model"]); model != nil && model != "" {
		return model
	}
	return nodes.DefaultEmbeddingsModel
}

// embeddingsTimeoutLoss names a time limit somebody set, which only n8n's
// OpenAI node has an option for.
func embeddingsTimeoutLoss(node workflow.Node) []Lossy {
	limit, set := node.Parameters["timeout"]
	if !set || limit == nil || limit == float64(60000) {
		return nil
	}
	return []Lossy{{
		Severity: SeverityLossy, Field: "timeout",
		Reason: "the time limit of an embeddings call was not written; set one in n8n if its node has the option",
	}}
}

// itemListParserExportMapping is n8n's Item List Output Parser for a parser
// that reads a list of texts, which is all that node can read. A list of
// anything else goes out as the Structured one, with the list's schema.
func itemListParserExportMapping(node workflow.Node) (mapping, bool) {
	if node.Type != "kilasflow.outputParser" || stringParameter(node.Parameters, "schemaType") != ai.OutputSchemaItemList {
		return mapping{}, false
	}
	schema, _, err := ai.ParseSavedOutputSchema(node.Parameters)
	if err != nil || !reflect.DeepEqual(schema["items"], map[string]any{"type": "string"}) {
		return mapping{}, false
	}
	return mapping{
		n8nType: n8nOutputParserItemList, kilasType: node.Type, kilasVersion: workflow.V(1),
		versionFor: onlyVersionOne, toN8N: itemListParserToN8N,
	}, true
}

func itemListParserToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters := map[string]any{"options": map[string]any{}}
	if _, retries, err := ai.ParseSavedOutputSchema(node.Parameters); err != nil || retries == 0 {
		return parameters, nil
	}
	return parameters, []Lossy{{
		Severity: SeverityLossy, Field: "maxRetries",
		Reason: "this parser asks the model again after an answer it cannot read; n8n's Item List parser does not",
	}}
}

// itemListSchema is the schema a list parser holds an answer to, as text, or
// nil when the parser does not say what an item is. An expression says so only
// when it runs, and the list around it cannot be written then.
func itemListSchema(node workflow.Node) any {
	if expression.IsExpression(node.Parameters["jsonSchema"]) {
		return nil
	}
	schema, _, err := ai.ParseSavedOutputSchema(node.Parameters)
	if err != nil {
		return nil
	}
	return parserDocumentText(schema)
}

// parserDocumentText is a schema or an example as the JSON text n8n's field
// holds, or nil when there is none.
func parserDocumentText(document any) any {
	switch typed := toN8NValue(document).(type) {
	case nil:
		return nil
	case string:
		if strings.TrimSpace(typed) == "" {
			return nil
		}
		return typed
	default:
		encoded, err := json.MarshalIndent(typed, "", "  ")
		if err != nil {
			return nil
		}
		return string(encoded)
	}
}
