package workflow

import (
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
)

// OldResultsSetting, in the settings of a workflow, writes a null inside a text as the
// word null, and has a step that goes on after an error read each item as if it came
// alone, with $itemIndex 0. In the settings of a node it makes the node give the
// results that it gave up to version 0.1.0, where its node type gives others now.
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
			(mayHaveDot(parameters["includeFields"]) || mayHaveDot(parameters["excludeFields"])) ||
			namesAPlace(parameters["assignments"])
	},
	"kilasflow.datastore":          always,
	"kilasflow.datastoreTool":      always,
	"kilasflow.dateTime":           always,
	"kilasflow.redis":              always,
	"kilasflow.readWriteFile":      always,
	"kilasflow.memoryBuffer":       always,
	"kilasflow.memoryPostgresChat": always,
	"kilasflow.memoryRedisChat":    always,
	"kilasflow.extractFromFile":    always,
	"kilasflow.if":                 comparesDatesOrNumbers,
	"kilasflow.filter":             comparesDatesOrNumbers,
	"kilasflow.switch":             comparesDatesOrNumbers,
	"kilasflow.modelSelector":      comparesDatesOrNumbers,
	"kilasflow.summarize":          always,
	"kilasflow.crypto": func(parameters map[string]any) bool {
		action, fixed := parameters["action"].(string)
		return !fixed && parameters["action"] != nil || action == "hmac"
	},
	"kilasflow.jsCode":      readsAnotherStep,
	"kilasflow.foreignCode": readsAnotherStep,
	"kilasflow.loop":        startsAgain,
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

// comparesDatesOrNumbers finds a condition on one of them at any depth: a Switch has its
// conditions in its rules.
func comparesDatesOrNumbers(parameters map[string]any) bool {
	var within func(value any) bool
	within = func(value any) bool {
		switch typed := value.(type) {
		case []any:
			return slices.ContainsFunc(typed, within)
		case map[string]any:
			if operator, _ := typed["operator"].(map[string]any); operator["type"] == "dateTime" || operator["type"] == "number" {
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

// placeInName is a field's name that leads into a list, such as items[0].price.
var placeInName = regexp.MustCompile(`\[|\.\d+(?:\.|$)`)

// namesAPlace finds such a name among the fields that a step writes.
func namesAPlace(assignments any) bool {
	switch typed := assignments.(type) {
	case []any:
		return slices.ContainsFunc(typed, namesAPlace)
	case map[string]any:
		if typed["mode"] == "expression" {
			// The names come from it.
			_, computed := typed["value"].(string)
			return computed
		}
		for key, value := range typed {
			name, fixed := value.(string)
			if key == "name" && (!fixed || placeInName.MatchString(name)) || placeInName.MatchString(key) || namesAPlace(value) {
				return true
			}
		}
	}
	return false
}

// readsAnotherStep finds a script that may hand on items of an earlier step.
func readsAnotherStep(parameters map[string]any) bool {
	source, _ := parameters["jsCode"].(string)
	return strings.Contains(source, "$(") || strings.Contains(source, "$items") || strings.Contains(source, "$node")
}

// startsAgain finds a loop with n8n's reset option, which an import kept and no loop read.
func startsAgain(parameters map[string]any) bool {
	return parameters["reset"] != nil && parameters["reset"] != false
}

func mayHaveDot(names any) bool {
	text, fixed := names.(string)
	return names != nil && (!fixed || strings.ContainsAny(text, ".["))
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

// scripts are the node types that run JavaScript, with the parameter that holds it.
// What a Date makes of a text that is none changed.
var scripts = map[string]string{
	"kilasflow.jsCode":   "jsCode",
	"kilasflow.codeTool": "jsCode",
	"kilasflow.sort":     "code",
}

var namesDate = regexp.MustCompile(`\bDate\b`)

func changed(node Node) bool {
	if source, _ := node.Parameters[scripts[node.Type]].(string); source != "" && namesDate.MatchString(source) {
		return true
	}
	about := changedNodes[node.Type]
	return about != nil && about(node.Parameters)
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
		if _, chosen := node.Settings[OldResultsSetting]; chosen || !changed(node) && !holdsTextSetting(node) && !holdsOneError(node) {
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

// goesOnAfterErrors reports whether a node is run one item at a time.
func goesOnAfterErrors(node Node) bool {
	mode, _ := node.Settings["onError"].(string)
	return mode != "" && mode != "stopWorkflow" || node.Settings["continueOnFail"] == true
}

// readsPlace finds an expression that may be about the place of an item or about all of
// them. That includes an item of another node, paired by the place where nothing else
// says which it is.
var placeInText = regexp.MustCompile(`\$(?:itemIndex|input|items?|node)\b|\$\(`)

func readsPlace(value any) bool {
	switch typed := value.(type) {
	case string:
		return placeInText.MatchString(typed)
	case []any:
		return slices.ContainsFunc(typed, readsPlace)
	case map[string]any:
		for _, entry := range typed {
			if readsPlace(entry) {
				return true
			}
		}
	}
	return false
}

// oneErrorForAll are the steps that answer a failure of their whole batch with one
// item (engine.BatchFailure). On the error output it held the error alone, also where
// the batch was one item.
var oneErrorForAll = map[string]bool{
	"kilasflow.jsCode": true, "kilasflow.pyCode": true, "kilasflow.executeCommand": true, "kilasflow.sendEvent": true,
	"kilasflow.airtable": true, "kilasflow.googleSheets": true,
}

// GivesOneErrorForAll reports such a step.
func GivesOneErrorForAll(nodeType string) bool { return oneErrorForAll[nodeType] }

func holdsOneError(node Node) bool {
	mode, _ := node.Settings["onError"].(string)
	return GivesOneErrorForAll(node.Type) && mode == OnErrorContinueBranch
}

// textReaders are, by node type and version, what finds a text in an on/off or a
// number setting. Such a text counted as not set in most steps, and is read as the
// value it says now.
var textReaders = struct {
	sync.RWMutex
	byType map[string]map[TypeVersion]func(parameters map[string]any) bool
}{byType: map[string]map[TypeVersion]func(map[string]any) bool{}}

// NoteTextReader is called by the node registry for each definition it takes: what
// reads a stored document for its old results has no catalogue.
func NoteTextReader(nodeType string, version TypeVersion, holdsText func(parameters map[string]any) bool) {
	textReaders.Lock()
	defer textReaders.Unlock()
	if textReaders.byType[nodeType] == nil {
		textReaders.byType[nodeType] = map[TypeVersion]func(map[string]any) bool{}
	}
	textReaders.byType[nodeType][version] = holdsText
}

// holdsTextSetting reports a node with a text, or an expression that may come to one,
// in an on/off or a number setting. Every other node gives what it gave.
func holdsTextSetting(node Node) bool {
	textReaders.RLock()
	defer textReaders.RUnlock()
	for _, holdsText := range textReaders.byType[node.Type] {
		if holdsText(node.Parameters) {
			return true
		}
	}
	return false
}

// ReadTexts is the document as a run reads it: a text in an on/off or a number
// setting is the value it says. A node that keeps its old results stays as it is,
// and so does the caller's document.
func ReadTexts(document Document, catalog Catalog) Document {
	cloned := false
	for index, node := range document.Nodes {
		if len(node.Parameters) == 0 || KeepsOldResults(node.Settings) {
			continue
		}
		definition, found := catalog.Lookup(node.Type, node.TypeVersion)
		if !found || definition.ReadTexts == nil {
			continue
		}
		parameters, changed := definition.ReadTexts(node.Parameters)
		if !changed {
			continue
		}
		if !cloned {
			document.Nodes, cloned = slices.Clone(document.Nodes), true
		}
		document.Nodes[index].Parameters = parameters
	}
	return document
}

// settleTexts sets the mark on the workflow, where it is about the expressions of
// every node, so it is one setting for all: see OldResultsSetting. It also says how the
// filter of a trigger, which has no such setting, reads a date that is a number, and a
// number that is an empty text.
func settleTexts(document *Document, value bool) {
	if _, chosen := document.Settings[OldResultsSetting]; chosen ||
		!slices.ContainsFunc(document.Nodes, func(node Node) bool {
			return hasMixedTemplate(node.Parameters) || comparesDatesOrNumbers(map[string]any{"": node.Parameters["triggerFilter"]})
		}) &&
			// The expression can be that of a memory or a tool of the node.
			(!slices.ContainsFunc(document.Nodes, goesOnAfterErrors) ||
				!slices.ContainsFunc(document.Nodes, func(node Node) bool { return readsPlace(node.Parameters) })) {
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
