package n8n

import (
	"regexp"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// --- Read/Write Files from Disk ------------------------------------------------
//
// The native node keeps n8n's parameter names (operation, fileSelector,
// fileName, dataPropertyName and an options collection), so the translators
// copy. Two things differ, and both are said on import rather than left for
// the first run to show. The node works only where the server's operator set
// files.root, which is runtime configuration an import cannot see; and every
// path is inside the tenant's own folder there, a leading slash included.
// Neither blocks the import: a server that has files.root runs the workflow
// unchanged.

// ReadWriteFileNodeType is the native node n8n's readWriteFile imports onto.
const ReadWriteFileNodeType = "kilasflow.readWriteFile"

// The options each operation reads. n8n keeps one options collection for both
// operations, so an option of the other operation can linger in a document
// where n8n never read it.
var (
	readWriteFileReadOptions  = map[string]bool{"fileExtension": true, "fileName": true, "mimeType": true, "dataPropertyName": true}
	readWriteFileWriteOptions = map[string]bool{"append": true}
)

// ReadWriteFileOptionSupported reports whether the importer carries an option
// for an operation, so a test can hold the importer's lists to the node's.
func ReadWriteFileOptionSupported(operation, key string) bool {
	if operation == "write" {
		return readWriteFileWriteOptions[key]
	}
	return readWriteFileReadOptions[key]
}

// readWriteFileBraces is a {a,b} group, which n8n's glob expands and the
// native matcher refuses.
var readWriteFileBraces = regexp.MustCompile(`\{[^{}]*,[^{}]*\}`)

func readWriteFileOperation(node Node) string {
	return defaultString(stringParameter(node.Parameters, "operation"), "read")
}

func refuseUnsupportedReadWriteFile(node Node) string {
	const tail = "; it was imported as an unsupported placeholder so the workflow does not run differently from how it was written"
	operation := readWriteFileOperation(node)
	if strings.HasPrefix(operation, "=") {
		return ""
	}
	if operation != "read" && operation != "write" {
		return "this Read/Write Files from Disk node's operation is " + operation + ", and KilasFlow's node reads or writes" + tail
	}
	options, _ := node.Parameters["options"].(map[string]any)
	unknown := make([]string, 0)
	for _, key := range sortedKeys(options) {
		if !readWriteFileReadOptions[key] && !readWriteFileWriteOptions[key] && !ignorableMarkdownOption(options[key]) {
			unknown = append(unknown, key)
		}
	}
	if len(unknown) > 0 {
		return "this Read/Write Files from Disk node sets the option " + strings.Join(unknown, ", ") +
			", which KilasFlow's Read/Write Files from Disk node does not implement" + tail
	}
	return ""
}

func readWriteFileToKilas(node Node) (map[string]any, []Unsupported) {
	operation := readWriteFileOperation(node)
	issues := []Unsupported{{
		Severity: SeverityLossy,
		Reason: "this node reads and writes files only in the tenant's own folder under the server's files.root, which is empty, and the node off, " +
			"until the server's operator sets it (KILASFLOW_FILES_ROOT). A path starting with / means that folder, not the machine's root, " +
			"so files the workflow expects (/data, /home/node/.n8n) have to be placed there",
	}}

	// n8n's default operation is read, written down so the native node does
	// not depend on sharing it.
	converted := map[string]any{"operation": fromN8NValue(operation)}
	keys := []string{"fileSelector"}
	accepted := readWriteFileReadOptions
	if operation == "write" {
		keys = []string{"fileName", "dataPropertyName"}
		accepted = readWriteFileWriteOptions
	}
	for key, value := range copyToKilas(node.Parameters, keys...) {
		converted[key] = value
	}
	if selector, literal := node.Parameters["fileSelector"].(string); literal && operation == "read" &&
		!strings.HasPrefix(selector, "=") && readWriteFileBraces.MatchString(selector) {
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "fileSelector",
			Reason: "the selector " + selector + " picks between alternatives with {a,b}, which this server's file selector does not expand; split it into one selector per pattern",
		})
	}

	if source, ok := node.Parameters["options"].(map[string]any); ok {
		options := map[string]any{}
		for _, key := range sortedKeys(source) {
			if accepted[key] || operation != "read" && operation != "write" {
				options[key] = fromN8NValue(source[key])
				continue
			}
			if ignorableMarkdownOption(source[key]) {
				continue
			}
			// Left over from the other operation: n8n never read it here.
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: "options." + key,
				Reason: "the option " + key + " belongs to the other operation of this node; n8n ignored it here and it was not carried",
			})
		}
		if len(options) > 0 {
			converted["options"] = options
		}
	}
	return converted, issues
}

func readWriteFileToN8N(node workflow.Node) (map[string]any, []Lossy) {
	written := copyToN8N(node.Parameters, "operation", "fileSelector", "fileName", "dataPropertyName")
	if source, ok := node.Parameters["options"].(map[string]any); ok && len(source) > 0 {
		options := map[string]any{}
		for key, value := range source {
			options[key] = toN8NValue(value)
		}
		written["options"] = options
	}
	return written, nil
}
