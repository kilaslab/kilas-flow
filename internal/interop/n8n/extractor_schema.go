package n8n

import (
	"encoding/json"
	"fmt"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// n8n's Information Extractor takes what it extracts from a list of
// attributes, from an example answer or from a JSON Schema, and the extractor
// here takes all three under n8n's own names.

// extractorRequiresExample is the version from which n8n requires every field
// of an example. Before it, the model could leave any of them out.
const extractorRequiresExample = 1.2

// extractorShapeToKilas reads the shape of an extractor that names it by
// example or by schema, and what the report has to say about it.
func extractorShapeToKilas(node Node, mode string) (map[string]any, []Unsupported) {
	field, what := "jsonSchemaExample", "example"
	if mode == nodes.ExtractorFromSchema {
		field, what = "inputSchema", "JSON schema"
	}
	shape := map[string]any{"schemaType": mode}
	value := constantOrMarker(node.Parameters[field])
	if value == nil || value == "" {
		return shape, []Unsupported{{
			Severity: SeverityBlocking, Field: field,
			Reason: fmt.Sprintf("this extractor used n8n's built-in %s, which the file does not hold: write your own on the node before activating", what),
		}}
	}
	shape[field] = value
	optional := mode == nodes.ExtractorFromExample && node.TypeVersion < extractorRequiresExample
	if expression.IsExpression(value) {
		if optional {
			return shape, []Unsupported{{
				Severity: SeverityLossy, Field: field,
				Reason: "the model could leave out any field of this example, and here an example requires all of them: where the text may " +
					"lack one, set Attributes come from to JSON schema and name only the required ones there",
			}}
		}
		return shape, nil
	}
	if err := nodes.CheckExtractorShape(shape); err != nil {
		return shape, []Unsupported{{
			Severity: SeverityBlocking, Field: field,
			Reason: fmt.Sprintf("the %s of this extractor cannot be used: %v. Change it on the node before activating", what, err),
		}}
	}
	if optional {
		// The schema of the same example says it: nothing in it is required.
		schema, _, err := ai.ReadExampleSchema(shape, field)
		if err != nil {
			return shape, nil
		}
		encoded, err := json.MarshalIndent(withoutRequired(schema), "", "  ")
		if err != nil {
			return shape, nil
		}
		return map[string]any{"schemaType": nodes.ExtractorFromSchema, "inputSchema": string(encoded)}, nil
	}
	return shape, nil
}

// withoutRequired is a schema inferred from an example with every field of it
// optional, at every level.
func withoutRequired(schema map[string]any) map[string]any {
	delete(schema, "required")
	properties, _ := schema["properties"].(map[string]any)
	for _, property := range properties {
		if inner, isSchema := property.(map[string]any); isSchema {
			withoutRequired(inner)
		}
	}
	if items, isSchema := schema["items"].(map[string]any); isSchema {
		withoutRequired(items)
	}
	return schema
}

// extractorShapeToN8N writes the example or the schema back.
func extractorShapeToN8N(node workflow.Node, mode string) (map[string]any, []Lossy) {
	field := "jsonSchemaExample"
	if mode == nodes.ExtractorFromSchema {
		field = "inputSchema"
	}
	parameters := map[string]any{"schemaType": mode}
	text := parserDocumentText(node.Parameters[field])
	if text == nil {
		// n8n runs its own built-in document in place of a missing one.
		return parameters, []Lossy{{
			Severity: SeverityBlocking, Field: field,
			Reason: "this extractor does not say what to extract; enter it in n8n, which uses an example of its own until then",
		}}
	}
	parameters[field] = text
	return parameters, nil
}

// extractorExportVersion is the lowest version that means what the node does:
// an example's fields are all required here.
func extractorExportVersion(node workflow.Node) float64 {
	if stringParameter(node.Parameters, "schemaType") == nodes.ExtractorFromExample {
		return extractorRequiresExample
	}
	return 0
}
