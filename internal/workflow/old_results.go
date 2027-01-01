package workflow

import (
	"maps"
	"regexp"
	"slices"
)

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

// scripts are the node types that run JavaScript, with the parameter that holds it.
// What a Date makes of a text that is none changed.
var scripts = map[string]string{
	"kilasflow.jsCode":   "jsCode",
	"kilasflow.codeTool": "jsCode",
	"kilasflow.sort":     "code",
}

var namesDate = regexp.MustCompile(`\bDate\b`)

func changed(node Node) bool {
	if source, _ := node.Parameters[scripts[node.Type]].(string); source != "" {
		return namesDate.MatchString(source)
	}
	return changedNodes[node.Type]
}

// KeepOldResults marks the nodes of a document from before their results
// changed, so that the workflow goes on as it was saved.
func KeepOldResults(document *Document) {
	settle(document, func(Node) (bool, bool) { return true, true })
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
}

// SayNewResults writes down that the nodes without the mark give the new
// results, for a document that is stored where nothing else says when it was
// written.
func SayNewResults(document *Document) {
	settle(document, func(Node) (bool, bool) { return false, true })
}

// settle sets the mark on the nodes that changed and say nothing of it, where
// choose says that it is to be set. The maps of a caller are not written to.
func settle(document *Document, choose func(Node) (value, set bool)) {
	cloned := false
	for index, node := range document.Nodes {
		if _, chosen := node.Settings[OldResultsSetting]; chosen || !changed(node) {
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

// KeepsOldResults reads the setting.
func KeepsOldResults(settings map[string]any) bool {
	keep, _ := settings[OldResultsSetting].(bool)
	return keep
}
