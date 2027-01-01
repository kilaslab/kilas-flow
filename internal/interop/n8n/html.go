package n8n

import (
	"strings"

	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// --- HTML ----------------------------------------------------------------------
//
// The two nodes share their parameter names (operation, html, sourceData,
// dataPropertyName, extractionValues and an options collection), so the
// translators copy. The options are an allow-list: one the native node lacks
// would change what the node writes, so the node is refused to the placeholder
// with the option named.

var htmlSupportedOptions = map[string]bool{
	"trimValues": true, "cleanUpText": true,
	"capitalize": true, "customStyling": true, "caption": true,
	"tableAttributes": true, "headerAttributes": true, "rowAttributes": true, "cellAttributes": true,
}

// HTMLOptionSupported reports whether the importer carries an HTML option. It
// exists so a test can hold the importer's list to the native node's.
func HTMLOptionSupported(key string) bool { return htmlSupportedOptions[key] }

func refuseUnsupportedHTMLOption(node Node) string {
	options, _ := node.Parameters["options"].(map[string]any)
	unsupported := make([]string, 0)
	for _, key := range sortedKeys(options) {
		if !htmlSupportedOptions[key] && !ignorableMarkdownOption(options[key]) {
			unsupported = append(unsupported, key)
		}
	}
	if len(unsupported) == 0 {
		return ""
	}
	return "this HTML node sets the option " + strings.Join(unsupported, ", ") + ", which KilasFlow's HTML node does not implement; " +
		"it was imported as an unsupported placeholder so the workflow does not run with a different result than the one it was written for"
}

// htmlTidyOptions are on here for a plain text when nothing is said, and off in
// n8n.
var htmlTidyOptions = []string{"trimValues", "cleanUpText"}

// htmlImportVersion gives a step of n8n's first version the number of its second. Both
// take the text of all elements that a selector matches, where 1.2 takes the first
// one, and a step made here has the first version's number too.
func htmlImportVersion(node Node) workflow.TypeVersion {
	if node.TypeVersion < 1.2 {
		return workflow.MustTypeVersion("1.1")
	}
	return workflow.TypeVersion{}
}

// htmlExportVersion is the version whose node reads the page as this step does.
func htmlExportVersion(node workflow.Node, version float64) float64 {
	if node.TypeVersion == workflow.MustTypeVersion("1.1") || workflow.KeepsOldResults(node.Settings) {
		return 1.1
	}
	return version
}

var htmlExtractionKeys = []string{"key", "cssSelector", "returnValue", "attribute", "skipSelectors", "returnArray"}

func htmlToKilas(node Node) (map[string]any, []Unsupported) {
	converted := copyToKilas(node.Parameters, "operation", "html", "sourceData", "dataPropertyName")
	// n8n's editor writes a template without the `=` that marks an expression
	// everywhere else, and its node fills in what stands between the braces.
	// Read as plain text, the page showed `{{ $json.name }}` to its readers.
	if template, isText := converted["html"].(string); isText && strings.Contains(template, "{{") {
		converted["html"] = expressionValue(template)
	}
	if wrapper, ok := node.Parameters["extractionValues"].(map[string]any); ok {
		rows := make([]any, 0)
		entries, _ := wrapper["values"].([]any)
		for _, entry := range entries {
			if row, isRow := entry.(map[string]any); isRow {
				rows = append(rows, copyToKilas(row, htmlExtractionKeys...))
			}
		}
		converted["extractionValues"] = map[string]any{"values": rows}
	}
	if source, ok := node.Parameters["options"].(map[string]any); ok {
		options := map[string]any{}
		for key := range htmlSupportedOptions {
			if value, present := source[key]; present {
				options[key] = fromN8NValue(value)
			}
		}
		if len(options) > 0 {
			converted["options"] = options
		}
	}
	if stringParameter(node.Parameters, "operation") != nodes.HTMLOperationExtract {
		return converted, nil
	}
	if node.TypeVersion >= 1.2 {
		converted["textAs"] = nodes.HTMLTextLayout
		return converted, nil
	}
	// n8n tidies a value only when it is told to, and this node a plain text
	// unless it is told not to.
	options, _ := converted["options"].(map[string]any)
	if options == nil {
		options = map[string]any{}
		converted["options"] = options
	}
	for _, key := range htmlTidyOptions {
		if _, set := options[key]; !set {
			options[key] = false
		}
	}
	return converted, nil
}

func htmlToN8N(node workflow.Node) (map[string]any, []Lossy) {
	written := copyToN8N(node.Parameters, "operation", "html", "sourceData", "dataPropertyName")
	// Without the mark, as n8n writes a template. With it, n8n's node gives
	// an item without any html.
	if template, isText := written["html"].(string); isText && expression.IsExpression(node.Parameters["html"]) {
		written["html"] = strings.TrimPrefix(template, "=")
	}
	if wrapper, ok := node.Parameters["extractionValues"].(map[string]any); ok {
		rows := make([]any, 0)
		entries, _ := wrapper["values"].([]any)
		for _, entry := range entries {
			if row, isRow := entry.(map[string]any); isRow {
				rows = append(rows, copyToN8N(row, htmlExtractionKeys...))
			}
		}
		written["extractionValues"] = map[string]any{"values": rows}
	}
	if source, ok := node.Parameters["options"].(map[string]any); ok && len(source) > 0 {
		options := map[string]any{}
		for key, value := range source {
			options[key] = toN8NValue(value)
		}
		written["options"] = options
	}
	if stringParameter(node.Parameters, "operation") != nodes.HTMLOperationExtract {
		return written, nil
	}
	options, _ := written["options"].(map[string]any)
	if options == nil {
		options = map[string]any{}
	}
	plain := stringParameter(node.Parameters, "textAs") != nodes.HTMLTextLayout
	for _, key := range htmlTidyOptions {
		if _, set := options[key]; !set && plain {
			options[key] = true
		} else if plain && options[key] == false {
			delete(options, key)
		}
	}
	if delete(written, "options"); len(options) > 0 {
		written["options"] = options
	}
	return written, nil
}
