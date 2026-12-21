package n8n

import (
	"strings"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// --- Edit Image ----------------------------------------------------------------
//
// The two nodes share their parameter names (operation, dataPropertyName, each
// operation's own fields, the multi-step list and an options collection), so
// the translators copy. The native node runs fewer operations than n8n's and
// composites one way; a node that asks for anything else is refused to the
// placeholder with the operation named, because a picture passed through
// untouched would look like a result.
//
// What cannot be carried is the typeface: n8n draws text in a font installed
// on its host and the native node draws in the one it ships, so a text
// operation imports with that difference reported.

// editImageOperations mirrors nodes.EditImageOperations (a test holds the two
// together).
var editImageOperations = map[string]bool{
	"blur": true, "border": true, "composite": true, "create": true, "crop": true, "draw": true,
	"information": true, "multiStep": true, "resize": true, "rotate": true, "text": true,
}

// editImageFieldKeys are the fields the operations read, on the node and on
// each step of a multi-step edit.
var editImageFieldKeys = []string{
	"operation", "blur", "sigma", "borderWidth", "borderHeight", "borderColor",
	"dataPropertyNameComposite", "operator", "backgroundColor", "width", "height", "resizeOption",
	"positionX", "positionY", "rotate", "text", "fontSize", "fontColor", "lineLength",
	"primitive", "color", "startPositionX", "startPositionY", "endPositionX", "endPositionY", "cornerRadius",
}

// editImageSupportedOptions mirrors nodes.EditImageOptionKeys.
var editImageSupportedOptions = map[string]bool{"fileName": true, "format": true, "quality": true}

// EditImageOperationSupported and EditImageOptionSupported report what the
// importer carries. They exist so a test can hold the importer's lists to the
// native node's.
func EditImageOperationSupported(operation string) bool { return editImageOperations[operation] }
func EditImageOptionSupported(key string) bool          { return editImageSupportedOptions[key] }

// editImageSteps is the node's own operation followed by its multi-step rows.
func editImageSteps(node Node) []map[string]any {
	steps := []map[string]any{node.Parameters}
	collection, _ := node.Parameters["operations"].(map[string]any)
	rows, _ := collection["operations"].([]any)
	for _, row := range rows {
		if step, ok := row.(map[string]any); ok {
			steps = append(steps, step)
		}
	}
	return steps
}

func editImageStepOperation(step map[string]any) string {
	return defaultString(stringParameter(step, "operation"), "border")
}

func refuseUnsupportedEditImage(node Node) string {
	const runs = "it runs blur, border, composite, create, crop, draw, information, multiStep, resize, rotate and text"
	const tail = "; it was imported as an unsupported placeholder so the workflow does not pass on a picture the node never edited"
	for index, step := range editImageSteps(node) {
		operation := editImageStepOperation(step)
		if strings.HasPrefix(operation, "=") {
			continue
		}
		// A step is never information or multiStep; a file that says so is
		// not one n8n wrote, and the native node would refuse it at run time.
		if !editImageOperations[operation] || (index > 0 && (operation == "information" || operation == "multiStep")) {
			return "this Edit Image node uses the " + operation + " operation, which KilasFlow's Edit Image node does not run: " + runs + tail
		}
		if operator := stringParameter(step, "operator"); operation == "composite" && operator != "" && operator != "Over" {
			return "this Edit Image node composites with the " + operator + " operator, which KilasFlow's Edit Image node does not implement: it composites with Over" + tail
		}
	}
	options, _ := node.Parameters["options"].(map[string]any)
	unsupported := make([]string, 0)
	for _, key := range sortedKeys(options) {
		// The font is dropped with a note rather than refused: see below.
		if !editImageSupportedOptions[key] && key != "font" && !ignorableMarkdownOption(options[key]) {
			unsupported = append(unsupported, key)
		}
	}
	if len(unsupported) > 0 {
		return "this Edit Image node sets the option " + strings.Join(unsupported, ", ") +
			", which KilasFlow's Edit Image node does not implement" + tail
	}
	if stringParameter(options, "format") == "webp" {
		return "this Edit Image node writes WebP, which KilasFlow's Edit Image node reads and does not write: it writes BMP, GIF, JPEG, PNG and TIFF" + tail
	}
	return ""
}

func editImageToKilas(node Node) (map[string]any, []Unsupported) {
	converted := copyToKilas(node.Parameters, append([]string{"dataPropertyName"}, editImageFieldKeys...)...)
	steps := editImageSteps(node)
	if len(steps) > 1 {
		rows := make([]any, 0, len(steps)-1)
		for _, step := range steps[1:] {
			rows = append(rows, copyToKilas(step, editImageFieldKeys...))
		}
		converted["operations"] = map[string]any{"operations": rows}
	}
	source, _ := node.Parameters["options"].(map[string]any)
	options := map[string]any{}
	for key := range editImageSupportedOptions {
		if value, present := source[key]; present {
			options[key] = fromN8NValue(value)
		}
	}
	if len(options) > 0 {
		converted["options"] = options
	}

	issues := make([]Unsupported, 0)
	writesText, namesFont := false, stringParameter(source, "font") != ""
	for _, step := range steps {
		operation := editImageStepOperation(step)
		writesText = writesText || operation == "text"
		namesFont = namesFont || (operation == "text" && stringParameter(step, "font") != "")
		if operation == "information" {
			issues = append(issues, Unsupported{
				Severity: SeverityLossy, Field: "operation",
				Reason: "this node reported everything its image library knew about the picture; KilasFlow's Edit Image node reports format, Geometry and size (width and height) only",
			})
		}
	}
	if writesText {
		reason := "this node drew its text in the default font of the machine n8n ran on; KilasFlow's Edit Image node draws in the Go Regular typeface it ships, so the letters' shapes and widths differ"
		if namesFont {
			reason = "this node drew its text in a font it named from the machine n8n ran on, and the font was not carried; KilasFlow's Edit Image node draws in the Go Regular typeface it ships, so the letters' shapes and widths differ"
		}
		issues = append(issues, Unsupported{Severity: SeverityLossy, Field: "font", Reason: reason})
	}
	return converted, issues
}

func editImageToN8N(node workflow.Node) (map[string]any, []Lossy) {
	written := copyToN8N(node.Parameters, append([]string{"dataPropertyName"}, editImageFieldKeys...)...)
	if collection, ok := node.Parameters["operations"].(map[string]any); ok {
		list, _ := collection["operations"].([]any)
		rows := make([]any, 0, len(list))
		for _, row := range list {
			if step, isStep := row.(map[string]any); isStep {
				rows = append(rows, copyToN8N(step, editImageFieldKeys...))
			}
		}
		written["operations"] = map[string]any{"operations": rows}
	}
	if source, ok := node.Parameters["options"].(map[string]any); ok && len(source) > 0 {
		options := map[string]any{}
		for key, value := range source {
			options[key] = toN8NValue(value)
		}
		written["options"] = options
	}
	return written, nil
}
