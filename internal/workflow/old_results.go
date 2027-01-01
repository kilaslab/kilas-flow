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

	"kilasflow.datastore":          true,
	"kilasflow.dateTime":           true,
	"kilasflow.redis":              true,
	"kilasflow.readWriteFile":      true,
	"kilasflow.memoryBuffer":       true,
	"kilasflow.memoryPostgresChat": true,
	"kilasflow.memoryRedisChat":    true,
	"kilasflow.extractFromFile":    true,
	"kilasflow.if":                 true,
	"kilasflow.filter":             true,
	"kilasflow.switch":             true,
	"kilasflow.summarize":          true,
}

// foundNothing are those of them that went on with an empty item when a search
// found nothing.
var foundNothing = map[string]bool{
	"kilasflow.httpRequest": true,
	"kilasflow.gmail":       true,
	"kilasflow.googleDrive": true,
	"kilasflow.postgres":    true,
	"kilasflow.mysql":       true,
}

// GoesOnWithNothing reports a node whose branch goes on after a search without
// a result, as it did before 0.2.0.
func GoesOnWithNothing(node Node) bool {
	return foundNothing[node.Type] && KeepsOldResults(node.Settings)
}

// KeepOldResults marks the nodes of a document from before their results
// changed, so that the workflow goes on as it was saved.
func KeepOldResults(document *Document) {
	for index, node := range document.Nodes {
		if !changedNodes[node.Type] {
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
