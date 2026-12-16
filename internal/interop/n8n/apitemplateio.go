package n8n

import (
	"fmt"
	"slices"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// APITemplateIoNodeType is the native node an n8n APITemplate.io node
// imports onto. The mapping in n8n.go spells it out, because the node
// catalogue generator reads the type from there.
const APITemplateIoNodeType = nodes.APITemplateIoNodeType

const apiTemplateIoRefusalTail = "; it was imported as an unsupported placeholder so the workflow does not call APITemplate.io differently from how it was written"

// apiTemplateIoOptionKeys are the keys of the Options collection the native
// node reads.
var apiTemplateIoOptionKeys = []string{"fileName"}

// refuseUnsupportedAPITemplateIo names why an n8n APITemplate.io node must not
// import as the native node: another version, the account resource, an
// operation other than create, or a parameter the native node does not read.
func refuseUnsupportedAPITemplateIo(node Node) string {
	if node.TypeVersion != 0 && node.TypeVersion != 1 {
		return fmt.Sprintf("this APITemplate.io node is version %v, and KilasFlow's APITemplate.io node reads version 1's parameters", node.TypeVersion) + apiTemplateIoRefusalTail
	}
	resource, resourceIsText := stringParameterValue(node.Parameters, "resource", nodes.APITemplateIoDefaultResource)
	operation, operationIsText := stringParameterValue(node.Parameters, "operation", nodes.APITemplateIoOperationCreate)
	if resource == "account" {
		return "this APITemplate.io node reads the account's information, which KilasFlow's APITemplate.io node does not: it creates images and PDFs" + apiTemplateIoRefusalTail
	}
	if resourceIsText && !strings.HasPrefix(resource, "=") && resource != nodes.APITemplateIoResourceImage && resource != nodes.APITemplateIoResourcePDF {
		return fmt.Sprintf("this APITemplate.io node's resource is %q, which KilasFlow's APITemplate.io node does not run: it creates images and PDFs", resource) + apiTemplateIoRefusalTail
	}
	if operationIsText && !strings.HasPrefix(operation, "=") && operation != nodes.APITemplateIoOperationCreate {
		return fmt.Sprintf("this APITemplate.io node runs %s: %s, which KilasFlow's APITemplate.io node does not: it creates images and PDFs", resource, operation) + apiTemplateIoRefusalTail
	}
	for _, key := range sortedKeys(node.Parameters) {
		if !slices.Contains(nodes.APITemplateIoParameterKeys, key) {
			return fmt.Sprintf("this APITemplate.io node sets %q, a parameter KilasFlow's APITemplate.io node does not read", key) + apiTemplateIoRefusalTail
		}
	}
	if options, isObject := node.Parameters["options"].(map[string]any); isObject {
		for _, key := range sortedKeys(options) {
			if !slices.Contains(apiTemplateIoOptionKeys, key) {
				return fmt.Sprintf("this APITemplate.io node sets the option %q, which KilasFlow's APITemplate.io node does not read", key) + apiTemplateIoRefusalTail
			}
		}
	}
	return ""
}

// stringParameterValue reads a parameter as text, with a default for one the
// file left out. The second result is false for a value that is not text.
func stringParameterValue(parameters map[string]any, key, fallback string) (string, bool) {
	raw, present := parameters[key]
	if !present || raw == nil {
		return fallback, true
	}
	text, isText := raw.(string)
	return strings.TrimSpace(text), isText
}

// apiTemplateIoToKilas carries the node across under n8n's own keys, which
// the native node reads with n8n's defaults; a parameter the file left out
// stays out. An expression as the resource or operation is worked out per
// item, where n8n worked it out once for the first item.
func apiTemplateIoToKilas(node Node) (map[string]any, []Unsupported) {
	parameters := make(map[string]any, len(node.Parameters))
	issues := make([]Unsupported, 0)
	for _, key := range sortedKeys(node.Parameters) {
		parameters[key] = fromN8NTree(node.Parameters[key])
	}
	for _, key := range []string{"resource", "operation"} {
		if text, isText := node.Parameters[key].(string); isText && strings.HasPrefix(text, "=") {
			issues = append(issues, Unsupported{
				Severity: SeverityLossy, Field: key,
				Reason: "the " + key + " is an expression: n8n worked it out once, from the first item, and ran every item with it; " +
					"this server works it out for each item, which differs only when the items disagree",
			})
		}
	}
	if len(parameters) == 0 {
		return nil, issues
	}
	return parameters, issues
}

// apiTemplateIoToN8N writes the node back under the keys it came in with,
// restoring the `=` on every expression, nested ones included.
func apiTemplateIoToN8N(node workflow.Node) (map[string]any, []Lossy) {
	if len(node.Parameters) == 0 {
		return nil, nil
	}
	parameters := make(map[string]any, len(node.Parameters))
	for key, value := range node.Parameters {
		parameters[key] = toN8NTree(value)
	}
	return parameters, nil
}
