package workflow

import (
	"maps"
	"slices"
	"strings"
)

// OldResultsSetting makes a node give the results that it gave up to version
// 0.1.0, where its node type gives others now.
//
// It is never offered: KeepOldResults puts it on the nodes of documents saved
// before, and the Settings tab shows it there so that it can be switched off.
const OldResultsSetting = "resultsBefore020"

// changedNodes are the node types whose results changed, each with the settings
// that the change is about: a step with others has nothing to keep. What changed
// is said where each is defined, in package nodes.
var changedNodes = map[string]func(parameters map[string]any) bool{
	"kilasflow.httpRequest": always,
	"kilasflow.gmail":       always,
	"kilasflow.googleDrive": always,
	"kilasflow.postgres":    always,
	"kilasflow.mysql":       always,
	"kilasflow.splitOut":    always,
	"kilasflow.merge":       unless("mode", "", "append", "chooseBranch"),
	"kilasflow.sort":        unless("type", "random", "code"),
	"kilasflow.html":        unless("operation", "", "generateHtmlTemplate", "convertToHtmlTable"),
	"kilasflow.set": func(parameters map[string]any) bool {
		return unless("include", "", "all", "none")(parameters) &&
			(mayHaveDot(parameters["includeFields"]) || mayHaveDot(parameters["excludeFields"]))
	},
}

func always(map[string]any) bool { return true }

// unless is true but for these values. An expression may come to any.
func unless(key string, values ...string) func(map[string]any) bool {
	return func(parameters map[string]any) bool {
		if parameters[key] == nil {
			return !slices.Contains(values, "")
		}
		value, fixed := parameters[key].(string)
		return !fixed || !slices.Contains(values, value)
	}
}

func mayHaveDot(names any) bool {
	text, fixed := names.(string)
	return names != nil && (!fixed || strings.Contains(text, "."))
}

// gaveEmptyItem are those of them that put out an item where they found nothing,
// and end the branch there now.
var gaveEmptyItem = map[string]bool{
	"kilasflow.httpRequest": true, "kilasflow.gmail": true, "kilasflow.googleDrive": true, "kilasflow.postgres": true, "kilasflow.mysql": true,
}

// KeepOldResults marks the nodes of a document from before their results
// changed, so that the workflow goes on as it was saved.
func KeepOldResults(document *Document) {
	for index, node := range document.Nodes {
		if about := changedNodes[node.Type]; about == nil || !about(node.Parameters) {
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

// KeepsOldResults reads the setting.
func KeepsOldResults(settings map[string]any) bool {
	keep, _ := settings[OldResultsSetting].(bool)
	return keep
}

// KeepsEmptyItem is whether a step goes on with an item where it found nothing.
func KeepsEmptyItem(nodeType string, settings map[string]any) bool {
	return gaveEmptyItem[nodeType] && KeepsOldResults(settings)
}
