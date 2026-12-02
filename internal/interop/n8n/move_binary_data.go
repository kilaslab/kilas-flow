package n8n

import (
	"fmt"
	"strings"
)

// --- Move Binary Data (legacy) -------------------------------------------------
//
// The legacy node moves data between an item's JSON and its binary data, in
// one of two directions; KilasFlow has a node for each. Reading a file into a
// JSON field maps onto Extract From File, and writing JSON or a field to a
// file maps onto Convert to File, chosen from the node's mode.
//
// What the legacy node did, written down from its documented behaviour:
//
//   - binaryToJson with "set all data" (the default) parses the file as JSON
//     and makes it the item's whole JSON, whatever the file held. Without it,
//     the file's text goes to one destination field, optionally parsed as
//     JSON or kept as base64.
//   - jsonToBinary with "convert all data" (the default) writes the item's
//     whole JSON to a file. Without it, one source field is written as JSON
//     text, so a string arrives in the file inside quotes; "use raw data"
//     writes a string as it is, and "data is base64" decodes one.
//   - Both directions take the source away once it is moved (the binary field,
//     the whole JSON, or the source field) unless "keep source" is on. The
//     native nodes always keep it.
//
// So the mapping is narrower than the node. A mode no native node has is
// refused to the placeholder with the reason named; a difference that leaves
// the moved data itself right (the source staying on the item, a file's media
// type) is imported and reported as lossy.

const moveBinaryDataTail = "; it was imported as an unsupported placeholder so the workflow does not run with different data than the one it was written for"

func moveBinaryDataMode(node Node) string {
	return defaultString(stringParameter(node.Parameters, "mode"), "binaryToJson")
}

// moveBinaryDataKilasType picks the native node for the node's direction.
func moveBinaryDataKilasType(node Node) string {
	if moveBinaryDataMode(node) == "jsonToBinary" {
		return ConvertToFileNodeType
	}
	return ExtractFromFileNodeType
}

// moveBinaryDataFlag reads a boolean a node may have left at its default.
// fixed is false when the value is an expression, which cannot pick a mapping.
func moveBinaryDataFlag(parameters map[string]any, key string, fallback bool) (value, fixed bool) {
	switch typed := parameters[key].(type) {
	case nil:
		return fallback, true
	case bool:
		return typed, true
	default:
		return fallback, false
	}
}

var moveBinaryDataOptions = map[string]map[string]bool{
	"binaryToJson": {"encoding": true, "jsonParse": true, "keepAsBase64": true, "keepSource": true, "stripBOM": true},
	"jsonToBinary": {"addBOM": true, "dataIsBase64": true, "encoding": true, "fileName": true, "keepSource": true, "mimeType": true, "useRawData": true},
}

func refuseUnsupportedMoveBinaryData(node Node) string {
	mode := moveBinaryDataMode(node)
	known, mapped := moveBinaryDataOptions[mode]
	if !mapped {
		return fmt.Sprintf("this Move Binary Data node uses the %q mode, which KilasFlow does not map: it maps binaryToJson onto Extract From File (kilasflow.extractFromFile) and jsonToBinary onto Convert to File (kilasflow.convertToFile)%s", mode, moveBinaryDataTail)
	}
	options, _ := node.Parameters["options"].(map[string]any)
	unsupported := make([]string, 0)
	for _, key := range sortedKeys(options) {
		if !known[key] {
			unsupported = append(unsupported, key)
		}
	}
	if len(unsupported) > 0 {
		return "this Move Binary Data node sets the option " + strings.Join(unsupported, ", ") + ", which KilasFlow does not map" + moveBinaryDataTail
	}
	// Every switch picks between two different results, so one set by an
	// expression cannot be mapped to either.
	for _, flag := range []struct {
		source map[string]any
		key    string
	}{
		{node.Parameters, "setAllData"}, {node.Parameters, "convertAllData"},
		{options, "jsonParse"}, {options, "keepAsBase64"}, {options, "keepSource"}, {options, "stripBOM"},
		{options, "addBOM"}, {options, "dataIsBase64"}, {options, "useRawData"},
	} {
		if _, fixed := moveBinaryDataFlag(flag.source, flag.key, false); !fixed {
			return "this Move Binary Data node sets " + flag.key + " with an expression, and the native nodes need it chosen when the workflow is written" + moveBinaryDataTail
		}
	}
	if encoding := strings.ToLower(strings.ReplaceAll(textOf(options["encoding"]), "-", "")); encoding != "" && encoding != "utf8" {
		return "this Move Binary Data node reads or writes its text as " + textOf(options["encoding"]) +
			", and Extract From File (kilasflow.extractFromFile) and Convert to File (kilasflow.convertToFile) work in UTF-8 only" + moveBinaryDataTail
	}

	if mode == "binaryToJson" {
		all, _ := moveBinaryDataFlag(node.Parameters, "setAllData", true)
		if base64, _ := moveBinaryDataFlag(options, "keepAsBase64", false); !all && base64 {
			return "this Move Binary Data node writes the file to a field as a base64 string, which KilasFlow does not: " +
				"Extract From File (kilasflow.extractFromFile) writes an object holding the base64 and the media type with its binaryToProperty operation" + moveBinaryDataTail
		}
		for _, key := range []string{"sourceKey", "destinationKey"} {
			name := stringParameter(node.Parameters, key)
			// Extract From File reads its two field names as written.
			if strings.HasPrefix(name, "=") {
				return "this Move Binary Data node names its " + key + " with an expression, and Extract From File (kilasflow.extractFromFile) reads its field names as written" + moveBinaryDataTail
			}
			if key == "destinationKey" && !all && strings.Contains(name, ".") {
				return "this Move Binary Data node writes to the nested field " + name + ", and Extract From File (kilasflow.extractFromFile) writes to a top-level field" + moveBinaryDataTail
			}
		}
		return ""
	}

	all, _ := moveBinaryDataFlag(node.Parameters, "convertAllData", true)
	isBase64, _ := moveBinaryDataFlag(options, "dataIsBase64", false)
	if raw, _ := moveBinaryDataFlag(options, "useRawData", false); !all && !isBase64 && !raw {
		return "this Move Binary Data node writes one field to a file as JSON text, so a string is written inside quotes, which Convert to File (kilasflow.convertToFile) does not do: " +
			"it writes a text field as it is (the legacy node's Use Raw Data), or the whole item as JSON" + moveBinaryDataTail
	}
	mimeType := stringParameter(options, "mimeType")
	if all && mimeType != "" && mimeType != "application/json" {
		return "this Move Binary Data node labels the JSON file it writes " + mimeType + ", and Convert to File (kilasflow.convertToFile) labels a JSON file application/json" + moveBinaryDataTail
	}
	if addBOM, _ := moveBinaryDataFlag(options, "addBOM", false); !all && isBase64 && addBOM {
		return "this Move Binary Data node adds a byte order mark to a file decoded from base64, which Convert to File (kilasflow.convertToFile) does not do" + moveBinaryDataTail
	}
	return ""
}

func moveBinaryDataToKilas(node Node) (map[string]any, []Unsupported) {
	options, _ := node.Parameters["options"].(map[string]any)
	issues := make([]Unsupported, 0)
	lossy := func(field, reason string) {
		issues = append(issues, Unsupported{Severity: SeverityLossy, Field: field, Reason: reason})
	}
	keepSource, _ := moveBinaryDataFlag(options, "keepSource", false)
	// n8n omits a key left at its default, and both keys default to "data".
	sourceKey := fromN8NValue(defaultString(stringParameter(node.Parameters, "sourceKey"), "data"))
	destinationKey := fromN8NValue(defaultString(stringParameter(node.Parameters, "destinationKey"), "data"))

	if moveBinaryDataMode(node) != "jsonToBinary" {
		if !keepSource {
			lossy("options.keepSource", "this node took the file off the item once it was read; Extract From File leaves the file on the item")
		}
		if all, _ := moveBinaryDataFlag(node.Parameters, "setAllData", true); all {
			// The legacy default: the file's JSON becomes the item's data.
			lossy("setAllData", "this node made whatever JSON the file held the item's data; Extract From File does that for a JSON object, and fails on a file that holds an array or a single value")
			return map[string]any{"operation": "json", "binaryPropertyName": sourceKey, "replaceJson": true}, issues
		}
		converted := map[string]any{"operation": "text", "binaryPropertyName": sourceKey, "destinationKey": destinationKey}
		if parse, _ := moveBinaryDataFlag(options, "jsonParse", false); parse {
			converted["operation"] = "json"
		}
		if strip, _ := moveBinaryDataFlag(options, "stripBOM", true); strip {
			lossy("options.stripBOM", "this node dropped a byte order mark from the start of the file; Extract From File keeps it in the text, and does not parse a JSON file that starts with one")
		}
		return converted, issues
	}

	carried := map[string]any{}
	carry := func(keys ...string) {
		for _, key := range keys {
			if value, present := options[key]; present {
				carried[key] = fromN8NValue(value)
			}
		}
	}
	converted := map[string]any{"binaryPropertyName": destinationKey}
	all, _ := moveBinaryDataFlag(node.Parameters, "convertAllData", true)
	isBase64, _ := moveBinaryDataFlag(options, "dataIsBase64", false)
	switch {
	case all:
		converted["operation"], converted["mode"] = "toJson", "each"
		carry("fileName", "addBOM")
		if !keepSource {
			lossy("options.keepSource", "this node emptied the item's JSON once the file was written; Convert to File keeps it")
		}
	case isBase64:
		converted["operation"], converted["sourceProperty"] = "toBinary", sourceKey
		carry("fileName", "mimeType")
		if _, named := carried["mimeType"]; !named {
			// The legacy node's own default, where the native one would detect.
			carried["mimeType"] = "application/json"
		}
	default:
		converted["operation"], converted["sourceProperty"] = "toText", sourceKey
		carry("fileName", "addBOM")
		if mimeType := stringParameter(options, "mimeType"); mimeType != "" && mimeType != "text/plain" {
			lossy("options.mimeType", "this node labelled the file "+mimeType+"; Convert to File labels a text file text/plain")
		}
		lossy("sourceKey", "this node also wrote a number, and an object as JSON; Convert to File writes text, and fails on a field that is not text, naming the field")
	}
	if !all && !keepSource {
		lossy("options.keepSource", "this node removed the source field from the item's JSON once the file was written; Convert to File keeps it")
	}
	if len(carried) > 0 {
		converted["options"] = carried
	}
	return converted, issues
}
