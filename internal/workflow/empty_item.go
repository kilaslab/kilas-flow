package workflow

import (
	"maps"
	"slices"
	"strings"
)

// EmptyItemSetting makes a node that found nothing put out one item that says
// so, the way it did up to version 0.1.0, instead of none.
//
// It is never offered: KeepEmptyItems puts it on the nodes of documents saved
// before, and the Settings tab shows it there so that it can be switched off.
const EmptyItemSetting = "emptyItemWhenNothingFound"

// emptyItemNodes are the node types that changed, each with the operations that
// can find nothing: "" is one left at its default, and no list is every node.
var emptyItemNodes = map[string][]string{
	"kilasflow.httpRequest": nil,
	"kilasflow.gmail":       {"get", "getall", "getmany"},
	"kilasflow.googleDrive": {"search", "list", ""},
	"kilasflow.postgres":    {"select"},
	"kilasflow.mysql":       {"select"},
}

// KeepEmptyItems marks the nodes of a document from before a step that found
// nothing ended its branch, so that the workflow goes on as it was saved.
func KeepEmptyItems(document *Document) {
	for index, node := range document.Nodes {
		operations, changed := emptyItemNodes[node.Type]
		if !changed || !mayFindNothing(node, operations) {
			continue
		}
		settings := maps.Clone(node.Settings)
		if settings == nil {
			settings = map[string]any{}
		}
		if _, chosen := settings[EmptyItemSetting]; !chosen {
			settings[EmptyItemSetting] = true
		}
		document.Nodes[index].Settings = settings
	}
}

// mayFindNothing reports a node that runs one of the operations, or may: an
// expression can name any.
func mayFindNothing(node Node, operations []string) bool {
	operation, fixed := node.Parameters["operation"].(string)
	if operations == nil || !fixed && node.Parameters["operation"] != nil {
		return true
	}
	return slices.Contains(operations, strings.ToLower(strings.TrimSpace(operation)))
}

// PutsOutEmptyItem reports a node that keeps its empty item.
func PutsOutEmptyItem(settings map[string]any) bool {
	keep, _ := settings[EmptyItemSetting].(bool)
	return keep
}
