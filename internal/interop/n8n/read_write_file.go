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
//
// n8n's two versions differ on a selector that matches nothing: 1 returns no
// items, 1.1 fails the item with "No file(s) found". The native node fails,
// as 1.1 does, unless its allowNoMatch option is on, which a version 1 import
// sets. [ ] and ( ) are literal unless literalBrackets is false, as in n8n,
// and that option is carried as it is.

// ReadWriteFileNodeType is the native node n8n's readWriteFile imports onto.
const ReadWriteFileNodeType = "kilasflow.readWriteFile"

// The options each operation reads. n8n keeps one options collection for both
// operations, so an option of the other operation can linger in a document
// where n8n never read it.
var (
	readWriteFileReadOptions  = map[string]bool{"fileExtension": true, "fileName": true, "mimeType": true, "dataPropertyName": true, "literalBrackets": true}
	readWriteFileWriteOptions = map[string]bool{"append": true}
)

// readWriteFileAllowNoMatch is the native read option no n8n document
// carries: the importer sets it for version 1, and the exporter leaves it out.
const readWriteFileAllowNoMatch = "allowNoMatch"

// ReadWriteFileOptionSupported reports whether the importer carries an option
// for an operation, so a test can hold the importer's lists to the node's.
func ReadWriteFileOptionSupported(operation, key string) bool {
	if operation == "write" {
		return readWriteFileWriteOptions[key]
	}
	return readWriteFileReadOptions[key] || key == readWriteFileAllowNoMatch
}

// readWriteFileBraces is a {a,b} group, which n8n's glob expands and the
// native matcher refuses.
var readWriteFileBraces = regexp.MustCompile(`\{[^{}]*,[^{}]*\}`)

// readWriteFileGroups is a (a|b) group, which n8n's glob reads as
// alternatives once brackets are not literal, and the native matcher refuses.
var readWriteFileGroups = regexp.MustCompile(`\([^()]*\|[^()]*\)`)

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
		Reason: "this node reads and writes files only in the tenant's own folder under the server's files.root, and is off on a server whose operator " +
			"has not set it (KILASFLOW_FILES_ROOT). A path starting with / means that folder, not the machine's root, " +
			"so files the workflow expects (/data, /home/node/.n8n) have to be placed there. fileSize is a number of bytes, where n8n writes a size like 1.2 kB",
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
	source, _ := node.Parameters["options"].(map[string]any)
	if selector, literal := node.Parameters["fileSelector"].(string); literal && operation == "read" && !strings.HasPrefix(selector, "=") {
		if readWriteFileBraces.MatchString(selector) {
			issues = append(issues, Unsupported{
				Severity: SeverityBlocking, Field: "fileSelector",
				Reason: "the selector " + selector + " picks between alternatives with {a,b}, which this server's file selector does not expand; split it into one selector per pattern",
			})
		}
		if literalBrackets, set := source["literalBrackets"].(bool); set && !literalBrackets && readWriteFileGroups.MatchString(selector) {
			issues = append(issues, Unsupported{
				Severity: SeverityBlocking, Field: "fileSelector",
				Reason: "the selector " + selector + " picks between alternatives with a (a|b) group, which this server's file selector does not support; split it into one selector per pattern",
			})
		}
	}

	options := map[string]any{}
	if source != nil {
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
	}
	// Version 1 returns no items for a selector that matches nothing, where
	// 1.1 and the native node fail the item.
	if operation == "read" && node.TypeVersion < 1.1 {
		options[readWriteFileAllowNoMatch] = true
	}
	if len(options) > 0 {
		converted["options"] = options
	}
	return converted, issues
}

func readWriteFileToN8N(node workflow.Node) (map[string]any, []Lossy) {
	written := copyToN8N(node.Parameters, "operation", "fileSelector", "fileName", "dataPropertyName")
	var issues []Lossy
	if source, ok := node.Parameters["options"].(map[string]any); ok && len(source) > 0 {
		options := map[string]any{}
		for key, value := range source {
			if key == readWriteFileAllowNoMatch {
				if allow, _ := value.(bool); allow {
					issues = append(issues, Lossy{
						Severity: SeverityLossy, Field: "options." + key,
						Reason: "this node returns no items when its selector matches no file; n8n's version 1.1 fails the item with No file(s) found instead",
					})
				}
				continue
			}
			options[key] = toN8NValue(value)
		}
		if len(options) > 0 {
			written["options"] = options
		}
	}
	return written, issues
}
