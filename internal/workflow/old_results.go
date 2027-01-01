package workflow

import "maps"

// OldResultsSetting makes a node give the results that it gave up to version
// 0.1.0, where its node type gives others now.
//
// It is never offered: KeepOldResults puts it on the nodes of documents saved
// before, and the Settings tab shows it there so that it can be switched off.
const OldResultsSetting = "resultsBefore020"

// changedNodes are the node types whose results changed. What changed is said
// where each is defined, in package nodes.
var changedNodes = map[string]bool{
	"kilasflow.httpRequest": true,
	"kilasflow.gmail":       true,
	"kilasflow.googleDrive": true,
	"kilasflow.postgres":    true,
	"kilasflow.mysql":       true,
}

// KeepOldResults marks the nodes of a document from before their results
// changed, so that the workflow goes on as it was saved.
func KeepOldResults(document *Document) {
	for index, node := range document.Nodes {
		if !changedNodes[node.Type] && !holdsTextSwitch(node) {
			continue
		}
		settings := maps.Clone(node.Settings)
		if settings == nil {
			settings = map[string]any{}
		}
		if _, chosen := settings[OldResultsSetting]; !chosen {
			settings[OldResultsSetting] = true
		}
		document.Nodes[index].Settings = settings
	}
}

// switches are the on/off parameters of the node types that took a text in one for
// nothing set, and read "true" and "false" as what they say now.
var switches = map[string][]string{
	"kilasflow.set":      {"duplicateItem", "dotNotation", "ignoreConversionErrors", "includeBinary", "stripBinary"},
	"kilasflow.httpTool": {"sendQuery", "sendHeaders", "sendBody", "fullResponse", "neverError"},
}

// holdsTextSwitch reports a node with something else than true or false in one of its
// switches. Every other node of its type gives what it gave, and needs no setting.
func holdsTextSwitch(node Node) bool {
	options, _ := node.Parameters["options"].(map[string]any)
	for _, key := range switches[node.Type] {
		for _, value := range []any{node.Parameters[key], options[key]} {
			if _, isSwitch := value.(bool); value != nil && !isSwitch {
				return true
			}
		}
	}
	return false
}

// KeepsOldResults reads the setting.
func KeepsOldResults(settings map[string]any) bool {
	keep, _ := settings[OldResultsSetting].(bool)
	return keep
}
