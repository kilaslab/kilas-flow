package cli

// One node type for an agent: what to write, without what only a person's
// editor needs.
//
// The catalogue's definition carries labels, icons, help for each control and
// the settings every node shares, and says of a parameter only which control
// shows it. "conditions" tells the editor to draw rows; it does not tell a
// model that the value is {"combinator":…,"conditions":[…]}, and a model that
// has to guess guesses n8n's shape or its own. So the rendering drops the first
// and adds an example of the second.

import (
	"slices"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/conditions"
)

// agentNode renders one definition. A key it does not know is dropped: the
// definition's owner is the editor, and `node describe` still has it whole.
func agentNode(definition map[string]any) map[string]any {
	node := keep(definition, "type", "version", "displayName", "description", "inputs", "outputs", "credentials", "unavailable", "trial")
	node["parameters"] = agentParameters(definition["parameters"])
	if definition["portsFromParameters"] == true {
		node["ports"] = "These inputs and outputs are those of a node with nothing set. Yours depend on its parameters, for example one output per rule, " +
			"named \"0\", \"1\" and so on. If a connection names another port, workflow_validate lists the ports the node has."
	}
	if chosen, _ := definition["credentialTypeParameter"].(map[string]any); chosen != nil {
		node["otherCredentials"] = map[string]any{
			"description": "It also takes any other credential type you name in this parameter, such as the type of a service that has no node.",
			"parameter":   chosen["parameter"], "visibleWhen": chosen["visibleWhen"],
		}
	}
	if usesConditions(definition["parameters"]) {
		node["conditionOperations"] = conditions.Operations()
	}

	return node
}

func agentParameters(declared any) []any {
	list, _ := declared.([]any)
	parameters := make([]any, 0, len(list))
	for _, entry := range list {
		parameter, ok := entry.(map[string]any)
		if !ok || parameter["kind"] == "notice" {
			continue
		}
		parameters = append(parameters, agentParameter(parameter))
	}

	return parameters
}

func agentParameter(declared map[string]any) map[string]any {
	parameter := keep(declared, "key", "kind", "description", "default", "visibleWhen")
	if _, described := parameter["description"]; !described {
		if label, _ := declared["label"].(string); label != "" && !strings.EqualFold(strings.ReplaceAll(label, " ", ""), text(declared["key"])) {
			parameter["description"] = label
		}
	}
	if declared["required"] == true {
		parameter["required"] = true
	}
	if rule, _ := declared["displayOptions"].(map[string]any); len(rule) > 0 {
		// The full rule replaces the shorthand, as it does in the editor.
		delete(parameter, "visibleWhen")
		parameter["visible"] = rule
	}
	if options, _ := declared["options"].([]any); len(options) > 0 {
		parameter["options"] = agentOptions(options)
	}
	if _, loads := declared["loadOptions"]; loads {
		parameter["values"] = "node_options loads them"
	}
	refined, _ := declared["typeOptions"].(map[string]any)
	for name, value := range keep(refined, "minValue", "maxValue", "operations") {
		parameter[name] = value
	}
	if modes := agentModes(declared["modes"]); len(modes) > 0 {
		parameter["modes"] = modes
	}
	if fields, _ := declared["fields"].([]any); len(fields) > 0 {
		parameter["fields"] = agentParameters(fields)
	}
	if groups, _ := declared["groups"].([]any); len(groups) > 0 {
		rendered := make(map[string]any, len(groups))
		for _, entry := range groups {
			if group, ok := entry.(map[string]any); ok {
				rendered[text(group["key"])] = agentParameters(group["fields"])
			}
		}
		parameter["groups"] = rendered
	}
	if example := agentParameterExample(declared); example != nil {
		parameter["example"] = example
	}

	return parameter
}

// agentModes are the names of the ways a resource can be named, which is also
// what node_options takes as mode.
func agentModes(declared any) []string {
	modes, _ := declared.([]any)
	names := make([]string, 0, len(modes))
	for _, entry := range modes {
		if mode, ok := entry.(map[string]any); ok {
			names = append(names, text(mode["name"]))
		}
	}

	return names
}

// agentOptions is a menu by its values. A caption is kept only where it says
// more than the value does. Values that are offered only beside another choice,
// such as the operations of one resource, are listed together under that rule.
func agentOptions(options []any) []any {
	values := make([]any, 0, len(options))
	under := map[string]map[string]any{}
	for _, entry := range options {
		option, _ := entry.(map[string]any)
		rule, conditional := option["visibleWhen"]
		if !conditional || rule == nil {
			values = append(values, agentOptionValues([]any{entry})...)

			continue
		}
		written, err := encodeAnswer(rule)
		if err != nil {
			continue
		}
		group, known := under[written]
		if !known {
			group = map[string]any{"visibleWhen": rule, "values": []any{}}
			under[written] = group
			values = append(values, group)
		}
		group["values"] = append(group["values"].([]any), agentOptionValues([]any{entry})...)
	}

	return values
}

func agentOptionValues(options []any) []any {
	values := make([]any, 0, len(options))
	for _, entry := range options {
		option, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		value, label := option["value"], text(option["label"])
		if described := text(option["description"]); described != "" {
			label = described
		}
		if name, isText := value.(string); label == "" || isText && sameWords(name, label) {
			values = append(values, value)

			continue
		}
		values = append(values, map[string]any{"value": value, "label": label})
	}

	return values
}

func sameWords(left, right string) bool {
	squash := strings.NewReplacer(" ", "", "_", "", "-", "", ".", "")

	return strings.EqualFold(squash.Replace(left), squash.Replace(right))
}

// agentParameterExample is a value of the shape a kind stores, for the kinds
// whose name does not say it. TestTheParameterExamplesAreStoredShapes reads
// each with the reader the nodes use.
func agentParameterExample(declared map[string]any) any {
	switch declared["kind"] {
	case "conditions":
		refined, _ := declared["typeOptions"].(map[string]any)
		if refined["operations"] != nil {
			// A WHERE names a column.
			return map[string]any{"combinator": "and", "conditions": []any{map[string]any{
				"leftValue": "status", "operator": map[string]any{"type": "string", "operation": "equals"}, "rightValue": "open",
			}}}
		}

		return map[string]any{
			"combinator": "and",
			"conditions": []any{map[string]any{
				"leftValue":  map[string]any{"mode": "expression", "value": "{{ $json.status }}"},
				"operator":   map[string]any{"type": "string", "operation": "equals"},
				"rightValue": "open",
			}},
		}
	case "assignmentCollection":
		return map[string]any{"assignments": []any{map[string]any{
			"id": "1", "name": "text", "type": "string", "value": map[string]any{"mode": "expression", "value": "{{ $json.title }}"},
		}}}
	case "keyValue":
		return map[string]any{"name": "value"}
	case "multiOptions":
		values := make([]any, 0, 2)
		options, _ := declared["options"].([]any)
		for _, entry := range options[:min(2, len(options))] {
			option, _ := entry.(map[string]any)
			values = append(values, option["value"])
		}
		if len(values) == 0 {
			return []any{"one", "two"}
		}

		return values
	case "resourceLocator":
		mode, names := "id", agentModes(declared["modes"])
		if len(names) > 0 && !slices.Contains(names, mode) {
			mode = names[len(names)-1]
		}

		return map[string]any{"__rl": true, "mode": mode, "value": "the " + mode}
	case "resourceMapper":
		return map[string]any{
			"mappingMode": "defineBelow", "value": map[string]any{"column": "value"}, "matchingColumns": []any{},
		}
	case "fixedCollection":
		groups, _ := declared["groups"].([]any)
		if len(groups) == 0 {
			return nil
		}
		group, _ := groups[0].(map[string]any)
		row := map[string]any{}
		fields, _ := group["fields"].([]any)
		for _, entry := range fields {
			field, ok := entry.(map[string]any)
			if !ok || len(row) == 3 {
				continue
			}
			if _, conditional := field["visibleWhen"]; conditional {
				continue
			}
			row[text(field["key"])] = exampleOf(field)
		}
		refined, _ := declared["typeOptions"].(map[string]any)
		if refined["multipleValues"] == true {
			return map[string]any{text(group["key"]): []any{row}}
		}

		return map[string]any{text(group["key"]): row}
	default:
		return nil
	}
}

func exampleOf(field map[string]any) any {
	if value, has := field["default"]; has {
		return value
	}
	if options, _ := field["options"].([]any); len(options) > 0 {
		if first, ok := options[0].(map[string]any); ok {
			return first["value"]
		}
	}
	if nested := agentParameterExample(field); nested != nil {
		return nested
	}
	switch field["kind"] {
	case "number":
		return 1
	case "boolean":
		return true
	default:
		return "…"
	}
}

// usesConditions says whether a parameter takes the full list of comparisons. One
// that runs only some of them lists its own.
func usesConditions(declared any) bool {
	list, _ := declared.([]any)
	for _, entry := range list {
		parameter, _ := entry.(map[string]any)
		refined, _ := parameter["typeOptions"].(map[string]any)
		if parameter["kind"] == "conditions" && refined["operations"] == nil || usesConditions(parameter["fields"]) {
			return true
		}
		groups, _ := parameter["groups"].([]any)
		for _, group := range groups {
			if held, _ := group.(map[string]any); usesConditions(held["fields"]) {
				return true
			}
		}
	}

	return false
}

func keep(from map[string]any, names ...string) map[string]any {
	kept := make(map[string]any, len(names))
	for _, name := range names {
		if value, has := from[name]; has && value != nil {
			kept[name] = value
		}
	}

	return kept
}

func text(value any) string {
	written, _ := value.(string)

	return written
}
