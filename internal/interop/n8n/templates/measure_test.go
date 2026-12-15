package templates

import (
	"encoding/json"
	"testing"
)

// authored builds a KilasFlow-written fixture: a Manual Trigger feeding the
// given node types in a chain. No third-party workflow is needed to hold the
// instrument itself to account.
func authored(t *testing.T, template int, types ...string) fixture {
	t.Helper()
	nodes := []map[string]any{{
		"id": "trigger", "name": "Start", "type": "n8n-nodes-base.manualTrigger",
		"typeVersion": 1, "position": []float64{0, 0}, "parameters": map[string]any{},
	}}
	connections := map[string]any{}
	previous := "Start"
	for index, nodeType := range types {
		name := "Step " + string(rune('A'+index))
		nodes = append(nodes, map[string]any{
			"id": name, "name": name, "type": nodeType, "typeVersion": 1,
			"position":   []float64{float64(200 * (index + 1)), 0},
			"parameters": map[string]any{"resource": "thing", "operation": "get"},
		})
		connections[previous] = map[string]any{"main": [][]map[string]any{{{"node": name, "type": "main", "index": 0}}}}
		previous = name
	}
	payload, err := json.Marshal(map[string]any{"template": template, "nodes": nodes, "connections": connections})
	if err != nil {
		t.Fatal(err)
	}
	var current fixture
	if err := json.Unmarshal(payload, &current); err != nil {
		t.Fatal(err)
	}
	current.payload = payload
	return current
}

func TestMeasureSortsTemplatesAndRanksBlockers(t *testing.T) {
	fixtures := []fixture{
		authored(t, 1, "n8n-nodes-base.noOp"),
		authored(t, 2, "example.unknownA"),
		authored(t, 3, "example.unknownA", "example.unknownB"),
		authored(t, 4, "example.unknownB", "example.unknownC"),
	}
	measured := measure(fixtures, shippedCatalog(t))

	if measured.Total != 4 || measured.Imported != 4 || measured.Clean != 1 {
		t.Fatalf("tiers = total %d imported %d clean %d, want 4 4 1", measured.Total, measured.Imported, measured.Clean)
	}
	if !measured.Templates[0].Clean || measured.Templates[1].Clean {
		t.Fatalf("template scores = %+v", measured.Templates)
	}
	if got := measured.Templates[2].Blockers; len(got) != 2 || got[0] != "example.unknownA" || got[1] != "example.unknownB" {
		t.Fatalf("template 3 blockers = %v", got)
	}

	byType := map[string]blocker{}
	for _, entry := range measured.Blockers {
		byType[entry.Type] = entry
	}
	if entry := byType["example.unknownA"]; entry.Templates != 2 || entry.Only != 1 || entry.Instances != 2 {
		t.Fatalf("unknownA = %+v", entry)
	}
	if entry := byType["example.unknownA"]; entry.Operations["resource=thing operation=get"] != 2 || entry.ParameterKeys["operation"] != 2 || entry.Versions["1"] != 2 {
		t.Fatalf("unknownA shape = %+v", entry)
	}

	// A alone unlocks template 2; then B unlocks 3; then C unlocks 4.
	want := []greedyStep{{"example.unknownA", 1, 2}, {"example.unknownB", 1, 3}, {"example.unknownC", 1, 4}}
	if len(measured.Greedy) != len(want) {
		t.Fatalf("greedy = %+v, want %+v", measured.Greedy, want)
	}
	for index := range want {
		if measured.Greedy[index] != want[index] {
			t.Fatalf("greedy[%d] = %+v, want %+v", index, measured.Greedy[index], want[index])
		}
	}
	if markdown := renderMarkdown(measured); len(markdown) == 0 {
		t.Fatal("empty report")
	}
}

func TestManifestParses(t *testing.T) {
	pins := loadManifest(t)
	seen := map[int]bool{}
	for _, pin := range pins.Templates {
		if seen[pin.Template] || len(pin.SHA256) != 64 {
			t.Fatalf("bad pin %+v", pin)
		}
		seen[pin.Template] = true
	}
}

// A template n8n.io serves in a shape the importer refuses must be scored as
// refused, with the importer's reason, and must not stop the measurement of
// the others. Template 6976 carried a node whose credentials were a string.
func TestMalformedTemplateIsScoredNotFatal(t *testing.T) {
	malformed := []byte(`{"template": 7, "nodes": [
		{"name": "Start", "type": "n8n-nodes-base.manualTrigger", "typeVersion": "1", "parameters": {}, "position": [0, 0]},
		{"name": "Fetch", "type": "n8n-nodes-base.httpRequest", "typeVersion": 4.2, "credentials": "oops", "parameters": {"url": "https://example.com"}, "position": [200, 0]}
	], "connections": {}}`)
	var current fixture
	_ = json.Unmarshal(malformed, &current)
	current.payload = malformed
	if len(current.Nodes) != 2 || current.Nodes[0].TypeVersion != "1" || current.Nodes[1].TypeVersion != "4.2" {
		t.Fatalf("loose decode = %+v", current.Nodes)
	}

	measured := measure([]fixture{authored(t, 1, "n8n-nodes-base.noOp"), current}, shippedCatalog(t))
	if measured.Total != 2 || measured.Imported != 1 || measured.Clean != 1 {
		t.Fatalf("tiers = total %d imported %d clean %d, want 2 1 1", measured.Total, measured.Imported, measured.Clean)
	}
	refused := measured.Templates[1]
	if refused.Imported || refused.Clean || refused.Refusal == "" {
		t.Fatalf("malformed template score = %+v", refused)
	}
}

func TestNonObjectNodeDecodesEmpty(t *testing.T) {
	var current fixture
	if err := json.Unmarshal([]byte(`{"nodes": [42, {"name": "A", "type": "x.y", "typeVersion": 2}]}`), &current); err != nil {
		t.Fatalf("decode error = %v", err)
	}
	if len(current.Nodes) != 2 || current.Nodes[0].Name != "" || current.Nodes[1].TypeVersion != "2" {
		t.Fatalf("nodes = %+v", current.Nodes)
	}
}
