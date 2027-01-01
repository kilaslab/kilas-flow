package docedit

import (
	"maps"
	"reflect"
	"slices"
	"strings"
)

// Diff is what differs between two documents. Nodes are matched by id, so a
// renamed node is one change, and connections by what they join, so an id that a
// save gave anew is none.
type Diff struct {
	Identical bool `json:"identical"`
	// CosmeticOnly is a difference that changes nothing a run does: nodes that
	// were moved, and notes.
	CosmeticOnly bool               `json:"cosmeticOnly"`
	Name         *Change            `json:"name,omitempty"`
	Nodes        []NodeChange       `json:"nodes"`
	Connections  []ConnectionChange `json:"connections"`
	// Settings are the workflow's own.
	Settings []Change `json:"settings"`
	// PinnedOutput names the nodes whose pinned output differs.
	PinnedOutput []string `json:"pinnedOutput"`
	// Other names what else of the document differs, such as its tags.
	Other []string `json:"other"`
}

// Change is one value before and after. The side that had none is left out.
type Change struct {
	Field  string `json:"field"`
	Before any    `json:"before,omitempty"`
	After  any    `json:"after,omitempty"`
}

// NodeChange is a node that was added, removed or changed.
type NodeChange struct {
	NodeID  string   `json:"nodeId"`
	Name    string   `json:"name"`
	Type    string   `json:"type"`
	Status  string   `json:"status"`
	Changes []Change `json:"changes,omitempty"`
}

// ConnectionChange is a connection that was added or removed, by the names of
// its nodes.
type ConnectionChange struct {
	Status     string `json:"status"`
	Kind       string `json:"kind"`
	Source     string `json:"source"`
	SourcePort string `json:"sourcePort"`
	Target     string `json:"target"`
	TargetPort string `json:"targetPort"`
}

const (
	statusAdded   = "added"
	statusRemoved = "removed"
	statusChanged = "changed"
)

const annotationType = "kilasflow.stickyNote"

// Compare says what changed from one document to another.
func Compare(before, after Document) Diff {
	diff := Diff{
		Nodes: compareNodes(before, after), Connections: compareConnections(before, after),
		Settings:     compareBags("", object(before["settings"]), object(after["settings"])),
		PinnedOutput: []string{}, Other: []string{},
	}
	if text(before["name"]) != text(after["name"]) {
		diff.Name = &Change{Field: "name", Before: before["name"], After: after["name"]}
	}
	diff.PinnedOutput = comparePins(before, after)
	known := []string{"id", "name", "nodes", "connections", "settings", "pinData", "schemaVersion"}
	for _, other := range compareBags("", before, after) {
		if !slices.Contains(known, other.Field) {
			diff.Other = append(diff.Other, other.Field)
		}
	}
	rest := len(diff.Connections) + len(diff.Settings) + len(diff.PinnedOutput) + len(diff.Other)
	diff.Identical = diff.Name == nil && len(diff.Nodes) == 0 && rest == 0
	diff.CosmeticOnly = !diff.Identical && diff.Name == nil && rest == 0 && !slices.ContainsFunc(diff.Nodes, changesARun)
	return diff
}

func changesARun(node NodeChange) bool {
	if node.Type == annotationType {
		return false
	}
	return node.Status != statusChanged || slices.ContainsFunc(node.Changes, func(change Change) bool { return change.Field != "position" })
}

func compareNodes(before, after Document) []NodeChange {
	earlier := map[string]map[string]any{}
	for _, node := range objects(before["nodes"]) {
		earlier[text(node["id"])] = node
	}
	added, removed, changed := []NodeChange{}, []NodeChange{}, []NodeChange{}
	for _, node := range objects(after["nodes"]) {
		id := text(node["id"])
		change := NodeChange{NodeID: id, Name: text(node["name"]), Type: text(node["type"]), Status: statusAdded}
		previous, had := earlier[id]
		if !had {
			added = append(added, change)
			continue
		}
		delete(earlier, id)
		if change.Changes = compareNode(previous, node); len(change.Changes) > 0 {
			change.Status = statusChanged
			changed = append(changed, change)
		}
	}
	for _, node := range objects(before["nodes"]) {
		if id := text(node["id"]); earlier[id] != nil {
			removed = append(removed, NodeChange{NodeID: id, Name: text(node["name"]), Type: text(node["type"]), Status: statusRemoved})
		}
	}
	return append(append(added, removed...), changed...)
}

// comparePins names the nodes whose pinned output differs. It is kept by the
// node's name, so a renamed node is looked up by each of its names.
func comparePins(before, after Document) []string {
	pinsBefore, pinsAfter := object(before["pinData"]), object(after["pinData"])
	earlier := map[string]string{}
	for _, node := range objects(before["nodes"]) {
		earlier[text(node["id"])] = text(node["name"])
	}
	changed := []string{}
	for _, node := range objects(after["nodes"]) {
		name := text(node["name"])
		// One that was added had no name, and so no pin.
		if !reflect.DeepEqual(pinsBefore[earlier[text(node["id"])]], pinsAfter[name]) {
			changed = append(changed, name)
		}
	}
	return changed
}

func compareNode(before, after map[string]any) []Change {
	var changes []Change
	// A node that was never configured may have no parameters, or empty ones.
	for _, bag := range []string{"parameters", "credentials", "settings"} {
		changes = append(changes, compareBags(bag+".", object(before[bag]), object(after[bag]))...)
	}
	for _, change := range compareBags("", before, after) {
		switch change.Field {
		case "parameters", "credentials", "settings":
		case "disabled":
			// Left out is the same as false.
			if change.Before == true || change.After == true {
				changes = append(changes, Change{Field: change.Field, Before: change.Before == true, After: change.After == true})
			}
		default:
			changes = append(changes, change)
		}
	}
	return changes
}

// compareBags lists the keys that differ, in order.
func compareBags(prefix string, before, after map[string]any) []Change {
	keys := slices.Collect(maps.Keys(before))
	for key := range after {
		if _, both := before[key]; !both {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	changes := []Change{}
	for _, key := range keys {
		if !reflect.DeepEqual(before[key], after[key]) {
			changes = append(changes, Change{Field: prefix + key, Before: before[key], After: after[key]})
		}
	}
	return changes
}

func compareConnections(before, after Document) []ConnectionChange {
	names := map[string]string{}
	for _, document := range []Document{before, after} {
		for _, node := range objects(document["nodes"]) {
			names[text(node["id"])] = text(node["name"])
		}
	}
	earlier, later := connectionsOf(before), connectionsOf(after)
	changes := []ConnectionChange{}
	note := func(status string, list, others []connection) {
		held := map[connection]bool{}
		for _, each := range others {
			held[each] = true
		}
		for _, each := range list {
			if !held[each] {
				changes = append(changes, ConnectionChange{
					Status: status, Kind: each.kind, Source: nameOr(names, each.source), SourcePort: each.sourcePort,
					Target: nameOr(names, each.target), TargetPort: each.targetPort,
				})
			}
		}
	}
	note(statusAdded, later, earlier)
	note(statusRemoved, earlier, later)
	return changes
}

func nameOr(names map[string]string, id string) string {
	if name := names[id]; strings.TrimSpace(name) != "" {
		return name
	}
	return id
}

type connection struct{ kind, source, sourcePort, target, targetPort string }

func connectionsOf(document Document) []connection {
	list := objects(document["connections"])
	found := make([]connection, 0, len(list))
	for _, each := range list {
		source, target := object(each["source"]), object(each["target"])
		found = append(found, connection{
			kind: text(each["kind"]), source: text(source["nodeId"]), sourcePort: text(source["port"]),
			target: text(target["nodeId"]), targetPort: text(target["port"]),
		})
	}
	return found
}
