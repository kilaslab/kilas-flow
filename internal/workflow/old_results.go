package workflow

import (
	"maps"
	"slices"
	"strings"
)

// OldResultsSetting, in the settings of a workflow, writes a null inside a text as the
// word null. In the settings of a node it makes the node give the results that it gave up to version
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
	"kilasflow.datastore":          always,
	"kilasflow.dateTime":           always,
	"kilasflow.redis":              always,
	"kilasflow.readWriteFile":      always,
	"kilasflow.memoryBuffer":       always,
	"kilasflow.memoryPostgresChat": always,
	"kilasflow.memoryRedisChat":    always,
	"kilasflow.extractFromFile":    always,
	"kilasflow.if":                 comparesDates,
	"kilasflow.filter":             comparesDates,
	"kilasflow.switch":             comparesDates,
	"kilasflow.modelSelector":      comparesDates,
	"kilasflow.summarize":          always,
	"kilasflow.jsCode":             readsAnotherStep,
	"kilasflow.foreignCode":        readsAnotherStep,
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

// comparesDates finds a condition on dates at any depth: a Switch has its
// conditions in its rules.
func comparesDates(parameters map[string]any) bool {
	var within func(value any) bool
	within = func(value any) bool {
		switch typed := value.(type) {
		case []any:
			return slices.ContainsFunc(typed, within)
		case map[string]any:
			if operator, _ := typed["operator"].(map[string]any); operator["type"] == "dateTime" {
				return true
			}
			for _, entry := range typed {
				if within(entry) {
					return true
				}
			}
		}
		return false
	}
	return within(parameters)
}

// readsAnotherStep finds a script that may hand on items of an earlier step.
func readsAnotherStep(parameters map[string]any) bool {
	source, _ := parameters["jsCode"].(string)
	return strings.Contains(source, "$(") || strings.Contains(source, "$items") || strings.Contains(source, "$node")
}

func mayHaveDot(names any) bool {
	text, fixed := names.(string)
	return names != nil && (!fixed || strings.Contains(text, "."))
}

// hasMixedTemplate finds a text with a {{ }} and something else in it, at any depth.
func hasMixedTemplate(value any) bool {
	switch typed := value.(type) {
	case string:
		text := strings.TrimSpace(typed)
		first, end := strings.Index(text, "{{"), strings.Index(text, "}}")
		return first >= 0 && end >= 0 && (first > 0 || end != len(text)-2)
	case []any:
		return slices.ContainsFunc(typed, hasMixedTemplate)
	case map[string]any:
		for _, entry := range typed {
			if hasMixedTemplate(entry) {
				return true
			}
		}
	}
	return false
}

// KeepOldResults marks the nodes of a document from before their results
// changed, so that the workflow goes on as it was saved.
func KeepOldResults(document *Document) {
	settle(document, func(Node) (bool, bool) { return true, true })
	settleTexts(document, true)
}

// CarryOldResults keeps the mark on the nodes that had it in the version before.
// A document can come from somebody who never saw it: a tab that was open during
// the upgrade, a file, a backend that sends its own copy. Only a node that says
// false gives the new results.
func CarryOldResults(document *Document, before Document) {
	kept := map[string]string{}
	for _, node := range before.Nodes {
		if KeepsOldResults(node.Settings) {
			kept[node.ID] = node.Type
		}
	}
	settle(document, func(node Node) (bool, bool) { return true, kept[node.ID] == node.Type })
	if KeepsOldResults(before.Settings) {
		settleTexts(document, true)
	}
}

// SayNewResults writes down that the nodes without the mark give the new
// results, for a document that is stored where nothing else says when it was
// written.
func SayNewResults(document *Document) {
	settle(document, func(Node) (bool, bool) { return false, true })
	settleTexts(document, false)
}

// settle sets the mark on the nodes that changed and say nothing of it, where
// choose says that it is to be set. The maps of a caller are not written to.
func settle(document *Document, choose func(Node) (value, set bool)) {
	cloned := false
	for index, node := range document.Nodes {
		about := changedNodes[node.Type]
		if _, chosen := node.Settings[OldResultsSetting]; chosen || (about == nil || !about(node.Parameters)) && !holdsTextSwitch(node) {
			continue
		}
		value, set := choose(node)
		if !set {
			continue
		}
		if !cloned {
			document.Nodes, cloned = slices.Clone(document.Nodes), true
		}
		settings := maps.Clone(node.Settings)
		if settings == nil {
			settings = map[string]any{}
		}
		settings[OldResultsSetting] = value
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

// settleTexts sets the mark on the workflow, where it says that a null inside a text
// is the word null. It is about the text of every node, so it is one setting for all.
func settleTexts(document *Document, value bool) {
	if _, chosen := document.Settings[OldResultsSetting]; chosen ||
		!slices.ContainsFunc(document.Nodes, func(node Node) bool { return hasMixedTemplate(node.Parameters) }) {
		return
	}
	settings := maps.Clone(document.Settings)
	if settings == nil {
		settings = map[string]any{}
	}
	settings[OldResultsSetting] = value
	document.Settings = settings
}

// KeepsOldResults reads the setting, of a node or of a workflow.
func KeepsOldResults(settings map[string]any) bool {
	keep, _ := settings[OldResultsSetting].(bool)
	return keep
}
