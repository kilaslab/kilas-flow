package n8n

import (
	"encoding/json"
	"fmt"
	"maps"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/nodes"
)

// n8n's OpenAI node messages a model through OpenAI's Responses API from
// version 2. The same conversation goes out here as a chat completion, and the
// answer is written where the Responses API has it, so the steps after it read
// it as before. What only that API has is refused or named.

// openAiResponseRefusals are the settings of a version 2 message that decide
// what the model reads, and that a chat completion has nothing for.
var openAiResponseRefusals = map[string]string{
	"conversationId":     "a conversation that OpenAI keeps",
	"previousResponseId": "an earlier answer that OpenAI keeps",
	"promptConfig":       "a prompt that is stored at OpenAI",
}

// refuseOpenAiResponse says why a version 2 message cannot be sent as a chat
// completion, or "" when it can.
func refuseOpenAiResponse(node Node) string {
	const advice = ", which this server's OpenAI node does not do; rebuild the step around an HTTP Request before activating"
	for _, row := range collectionRows(node.Parameters["responses"]) {
		if kind := stringParameter(row, "type"); kind != "" && kind != "text" {
			return fmt.Sprintf("this OpenAI step sends the model a message of the type %q. Here a message is text: "+
				"ask about a picture with the operation Analyze image, or rebuild the step around an HTTP Request before activating", kind)
		}
	}
	tools, _ := node.Parameters["builtInTools"].(map[string]any)
	for _, key := range sortedKeys(tools) {
		if tools[key] != nil && tools[key] != false {
			return fmt.Sprintf("this OpenAI step lets the model use OpenAI's own tool %s%s", key, advice)
		}
	}
	options, _ := node.Parameters["options"].(map[string]any)
	for _, key := range sortedKeys(options) {
		if what, refused := openAiResponseRefusals[key]; refused && !blankSetting(options[key]) {
			return fmt.Sprintf("this OpenAI step goes on from %s (%s)%s", what, key, advice)
		}
	}
	return ""
}

// blankSetting reports an option that was added and never filled in.
func blankSetting(value any) bool {
	switch typed := value.(type) {
	case nil:
		return true
	case string:
		return strings.TrimSpace(typed) == ""
	case map[string]any:
		for _, nested := range typed {
			if !blankSetting(nested) {
				return false
			}
		}
		return true
	case []any:
		for _, nested := range typed {
			if !blankSetting(nested) {
				return false
			}
		}
		return true
	}
	return false
}

// openAiResponseToKilas maps a version 2 message onto the chat completion.
func openAiResponseToKilas(node Node) (map[string]any, []Unsupported) {
	parameters := maps.Clone(node.Parameters)
	source, _ := node.Parameters["options"].(map[string]any)
	options := maps.Clone(source)
	rows := make([]any, 0)
	if instructions := source["instructions"]; !blankSetting(instructions) {
		rows = append(rows, map[string]any{"role": "system", "content": instructions})
	}
	for _, row := range collectionRows(node.Parameters["responses"]) {
		carried := map[string]any{"content": row["content"]}
		if role, present := row["role"]; present {
			carried["role"] = role
		}
		rows = append(rows, carried)
	}
	parameters["messages"] = map[string]any{"values": rows}
	if reasoning, _ := source["reasoning"].(map[string]any); reasoning != nil {
		if chosen := onlyRow(reasoning["reasoningOptions"]); !blankSetting(chosen["effort"]) {
			options["reasoning_effort"] = chosen["effort"]
		}
	}
	format, _ := source["textFormat"].(map[string]any)
	asked := onlyRow(format["textOptions"])
	kind := stringParameter(asked, "type")
	if kind == "json_object" || kind == "json_schema" {
		parameters["jsonOutput"] = true
	}
	for _, read := range []string{"instructions", "reasoning", "textFormat", "conversationId", "previousResponseId", "promptConfig"} {
		delete(options, read)
	}
	// The defaults of n8n's form, which change nothing.
	for key, value := range map[string]any{"store": true, "parallelToolCalls": true, "serviceTier": "auto", "truncation": false, "metadata": "{}"} {
		if options[key] == value {
			delete(options, key)
		}
	}
	background, _ := options["backgroundMode"].(map[string]any)
	delete(options, "backgroundMode")
	parameters["options"] = options

	converted, issues := appModelToKilas(Node{TypeVersion: node.TypeVersion, Parameters: parameters}, false)
	converted[nodes.AppAnswerKey] = nodes.AppAnswerOutput
	if setting := onlyRow(background["values"]); setting["enabled"] == true {
		issues = append(issues, Unsupported{Severity: SeverityLossy, Field: "options.backgroundMode",
			Reason: "this step had the model work in the background and asked for the answer every 10 seconds, for minutes if need be. " +
				"Here one request waits for it: add the option Timeout if the model may take more than a minute"})
	}
	if kind == "json_schema" {
		issues = append(issues, openAiSchemaToKilas(asked, converted)...)
	}
	if verbosity := stringParameter(asked, "verbosity"); verbosity != "" && verbosity != "medium" {
		issues = append(issues, Unsupported{Severity: SeverityDropped, Field: "options.textFormat",
			Reason: fmt.Sprintf("this step asked for %s verbosity, which is not sent; say in a message how long the answer should be", verbosity)})
	}
	return converted, issues
}

// openAiSchemaToKilas writes the JSON Schema of a version 2 message.
func openAiSchemaToKilas(asked, converted map[string]any) []Unsupported {
	schema := constantOrMarker(asked["schema"])
	if blankSetting(schema) {
		return []Unsupported{{Severity: SeverityBlocking, Field: "options.textFormat",
			Reason: "this step held its answer to n8n's built-in example of a JSON schema, which the file does not hold: " +
				"write your own in JSON Schema, or clear Output content as JSON, before activating"}}
	}
	// The description is advice for the model, which reads it in the schema too.
	if text, isText := schema.(string); isText {
		var parsed map[string]any
		if description := stringParameter(asked, "description"); description != "" && !expression.IsExpression(fromN8NValue(description)) &&
			json.Unmarshal([]byte(text), &parsed) == nil && parsed != nil && parsed["description"] == nil {
			parsed["description"] = description
			if encoded, err := json.MarshalIndent(parsed, "", "  "); err == nil {
				schema = string(encoded)
			}
		}
	}
	converted[nodes.AppJSONSchemaKey] = schema
	if asked["strict"] == true {
		converted[nodes.AppJSONStrictKey] = true
	}
	return nil
}

// onlyRow is the one row of a group that n8n stores as an object, or as a list
// where its form once allowed several.
func onlyRow(value any) map[string]any {
	if list, isList := value.([]any); isList && len(list) > 0 {
		value = list[0]
	}
	row, _ := value.(map[string]any)
	return row
}
