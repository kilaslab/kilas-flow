package n8n

import (
	"fmt"
	"slices"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// OpenWeatherMapNodeType is the native node an n8n OpenWeatherMap node
// imports onto. The mapping in n8n.go spells it out instead, because the node
// catalogue generator reads the type from there; the import tests check that
// a node imports as this type.
const OpenWeatherMapNodeType = nodes.OpenWeatherMapNodeType

// openWeatherMapPublishedVersions are the typeVersions n8n's OpenWeatherMap
// node has. Their parameters are the same, so both import alike. Neither
// carries an address: n8n honours a base URL set on the credential on both
// versions, and 1.1 only marks that support, as the version n8n's AI gateway
// requires. The native node always calls api.openweathermap.org.
var openWeatherMapPublishedVersions = []float64{1, 1.1}

// openWeatherMapSelectors are the parameters whose value picks what the node
// does, with how a message names each. The values each takes are the node's
// own, from nodes.OpenWeatherMapSelectorValues.
var openWeatherMapSelectors = []struct{ key, what string }{
	{"operation", "operation"},
	{"format", "format"},
	{"locationSelection", "location selection"},
}

// openWeatherMapToKilas carries n8n's OpenWeatherMap node across.
//
// The native node reads n8n's keys and has n8n's defaults, so a parameter the
// file left out stays out: it means the same thing on both sides, and the
// export writes back exactly what was imported. What the node cannot run, or
// does not read, is named.
func openWeatherMapToKilas(node Node) (map[string]any, []Unsupported) {
	parameters := make(map[string]any, len(node.Parameters))
	issues := make([]Unsupported, 0)
	reads := nodes.OpenWeatherMapParameterKeys()
	for _, key := range sortedKeys(node.Parameters) {
		value := node.Parameters[key]
		if !slices.Contains(reads, key) {
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: key,
				Reason: fmt.Sprintf("n8n's OpenWeatherMap node has no parameter %q that this server knows of, so it was not carried; "+
					"the node reads the operation, format, location and language only", key),
			})
			continue
		}
		parameters[key] = fromN8NValue(value)
	}

	for _, selector := range openWeatherMapSelectors {
		raw, present := node.Parameters[selector.key]
		if !present {
			continue
		}
		text, isText := raw.(string)
		switch {
		case isText && strings.HasPrefix(text, "="):
			if selector.key == "operation" {
				issues = append(issues, Unsupported{
					Severity: SeverityLossy, Field: "operation",
					Reason: "the operation is an expression: n8n worked it out once, from the first item, and ran every item with it; " +
						"this server works it out for each item, which differs only when the items disagree",
				})
			}
		case !isText || !slices.Contains(nodes.OpenWeatherMapSelectorValues(selector.key), text):
			values := nodes.OpenWeatherMapSelectorValues(selector.key)
			issues = append(issues, Unsupported{
				Severity: SeverityBlocking, Field: selector.key,
				Reason: fmt.Sprintf("this node's %s is %v, which the OpenWeatherMap node does not run: set it to one of %s before activating",
					selector.what, raw, strings.Join(values, ", ")),
			})
		}
	}
	if len(parameters) == 0 {
		return nil, issues
	}
	return parameters, issues
}

// openWeatherMapToN8N writes the node back under the same keys it came in
// with, restoring the `=` on an expression.
func openWeatherMapToN8N(node workflow.Node) (map[string]any, []Lossy) {
	return packToN8N(node)
}
