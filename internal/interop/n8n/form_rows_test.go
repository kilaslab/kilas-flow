package n8n_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

const formRowsExport = `{"name":"Rows","connections":{},"nodes":[
  {"id":"g","name":"Docs","type":"n8n-nodes-base.googleDocs","typeVersion":2,"position":[0,0],"parameters":{
    "operation":"update","documentURL":"doc1",
    "actionsUi":{"actionFields":[
      {"action":"insert","locationChoice":"location","index":5,"text":"={{ $json.who }}"},
      {"action":"insert","object":"pageBreak","insertSegment":"footer","segmentId":"kix.1"},
      {"action":"replaceAll","text":"{{name}}","replaceText":"Ada","matchCase":true}]},
    "updateFields":{"writeControlObject":{"control":"targetRevisionId","value":"rev7"}}}},
  {"id":"d","name":"Chat","type":"n8n-nodes-base.discord","typeVersion":2,"position":[0,0],"parameters":{
    "resource":"message","content":"Hi",
    "guildId":{"__rl":true,"mode":"id","value":"1"},"channelId":{"__rl":true,"mode":"id","value":"2"},
    "options":{},
    "embeds":{"values":[
      {"title":"={{ $json.title }}","description":"v2","color":"#00ff00","author":"CI","url":"https://example.test","timestamp":"2026-12-24T09:00:00.000Z","image":"https://example.test/a.png","thumbnail":"https://example.test/b.png"},
      {"inputMethod":"json","json":"{\"title\":\"Raw\"}"}]}}},
  {"id":"p","name":"Shape","type":"@n8n/n8n-nodes-langchain.outputParserStructured","typeVersion":1.3,"position":[0,0],"parameters":{
    "schemaType":"manual","inputSchema":"{\n  \"type\": \"object\",\n  \"properties\": { \"mood\": { \"type\": \"string\", \"enum\": [\"good\", \"bad\"] } }\n}"}},
  {"id":"l","name":"List","type":"@n8n/n8n-nodes-langchain.outputParserItemList","typeVersion":1,"position":[0,0],"parameters":{}}]}`

func parameterOf(t *testing.T, of workflow.Node, key string) node.PropertyDefinition {
	t.Helper()
	definition, found := registry(t).Resolve(of.Type, of.TypeVersion)
	if !found {
		t.Fatalf("%s %s is not registered", of.Type, of.TypeVersion)
	}
	for _, declared := range definition.Parameters {
		if declared.Key == key {
			return declared
		}
	}
	t.Fatalf("%s has no parameter %q", of.Type, key)
	return node.PropertyDefinition{}
}

// The rows an n8n export carries are the rows the form shows: under the group
// the form reads, with a field for every key. A key without one would be there
// and run, and nobody would see it.
func TestImportedRowsAreTheFormsRows(t *testing.T) {
	t.Parallel()
	document := importFixture(t, formRowsExport).Document
	for _, collection := range []struct {
		name, key, group string
		rows             int
	}{
		{"Docs", "actionsUi", "actionFields", 3},
		{"Docs", "updateFields", "writeControlObject", 1},
		{"Chat", "embeds", "values", 2},
	} {
		declared := parameterOf(t, nodeByName(document, collection.name), collection.key)
		if declared.Kind != node.PropertyFixedCollection || len(declared.Groups) != 1 || declared.Groups[0].Key != collection.group {
			t.Fatalf("%s.%s is %s with groups %#v, want one group %q", collection.name, collection.key, declared.Kind, declared.Groups, collection.group)
		}
		fields := map[string]bool{}
		for _, field := range declared.Groups[0].Fields {
			fields[field.Key] = true
		}
		stored, _ := nodeByName(document, collection.name).Parameters[collection.key].(map[string]any)
		rows, isList := stored[collection.group].([]any)
		if !isList {
			rows = []any{stored[collection.group]}
		}
		if len(rows) != collection.rows {
			t.Fatalf("%s.%s = %#v, want %d row(s)", collection.name, collection.key, stored, collection.rows)
		}
		for index, row := range rows {
			for key := range row.(map[string]any) {
				if !fields[key] {
					t.Errorf("%s.%s row %d holds %q, which the form has no field for", collection.name, collection.key, index+1, key)
				}
			}
		}
	}
}

// What an import stored goes back out as it came: the forms are a view of it.
func TestRowsGoBackToN8nAsTheyCame(t *testing.T) {
	t.Parallel()
	exported, err := n8n.Export(importFixture(t, formRowsExport).Document, registry(t))
	if err != nil {
		t.Fatal(err)
	}
	var source struct {
		Nodes []struct {
			Name       string         `json:"name"`
			Parameters map[string]any `json:"parameters"`
		} `json:"nodes"`
	}
	if err := json.Unmarshal([]byte(formRowsExport), &source); err != nil {
		t.Fatal(err)
	}
	written := map[string]map[string]any{}
	for _, entry := range exported.Document.Nodes {
		written[entry.Name] = entry.Parameters
	}
	for _, original := range source.Nodes {
		for _, key := range []string{"actionsUi", "updateFields", "embeds", "inputSchema"} {
			if want, present := original.Parameters[key]; present && !reflect.DeepEqual(written[original.Name][key], want) {
				t.Errorf("%s.%s = %#v, want %#v", original.Name, key, written[original.Name][key], want)
			}
		}
	}
}

// A row's expression is the editor's own kind once the form wrote it, and a
// collection can be the text it was when its field was a JSON box. n8n reads
// neither, so both go out as n8n writes them.
func TestRowsTheFormWroteAreReadableToN8n(t *testing.T) {
	t.Parallel()
	expression := map[string]any{"mode": "expression", "value": "{{ $json.who }}"}
	document := workflow.Document{SchemaVersion: 1, Name: "Rows", Nodes: []workflow.Node{
		{ID: "g", Name: "Docs", Type: "kilasflow.googleDocs", TypeVersion: workflow.V(1), Parameters: map[string]any{
			"operation": "update", "documentURL": "doc1",
			"actionsUi":    map[string]any{"actionFields": []any{map[string]any{"action": "insert", "text": expression}}},
			"updateFields": map[string]any{"writeControlObject": map[string]any{"value": expression}},
		}},
		{ID: "d", Name: "Chat", Type: "kilasflow.discord", TypeVersion: workflow.V(2), Parameters: map[string]any{
			"embeds": `{"values":[{"title":"Release"}]}`,
		}},
		{ID: "l", Name: "Lists", Type: "kilasflow.googleDocs", TypeVersion: workflow.V(1), Parameters: map[string]any{
			"operation": "update", "documentURL": "doc1",
			"actionsUi":    []any{map[string]any{"action": "insert", "text": expression}},
			"updateFields": map[string]any{"writeControlObject": `{"control":"targetRevisionId","value":"r1"}`},
		}},
		{ID: "b", Name: "Bare", Type: "kilasflow.discord", TypeVersion: workflow.V(2), Parameters: map[string]any{
			"embeds": []any{map[string]any{"title": "Row"}, map[string]any{"title": "API", "color": "#0000ff", "image": "https://example.test/a.png", "footer": map[string]any{"text": "v2"}}},
		}},
		{ID: "e", Name: "Whole", Type: "kilasflow.discord", TypeVersion: workflow.V(2), Parameters: map[string]any{"embeds": expression}},
	}}
	exported, err := n8n.Export(document, registry(t))
	if err != nil {
		t.Fatal(err)
	}
	written := map[string]map[string]any{}
	for _, entry := range exported.Document.Nodes {
		written[entry.Name] = entry.Parameters
	}
	for _, test := range []struct {
		node, key string
		want      any
	}{
		{"Docs", "actionsUi", map[string]any{"actionFields": []any{map[string]any{"action": "insert", "text": "={{ $json.who }}"}}}},
		{"Docs", "updateFields", map[string]any{"writeControlObject": map[string]any{"value": "={{ $json.who }}"}}},
		{"Chat", "embeds", map[string]any{"values": []any{map[string]any{"title": "Release"}}}},
		{"Lists", "actionsUi", map[string]any{"actionFields": []any{map[string]any{"action": "insert", "text": "={{ $json.who }}"}}}},
		{"Lists", "updateFields", map[string]any{"writeControlObject": map[string]any{"control": "targetRevisionId", "value": "r1"}}},
		{"Bare", "embeds", map[string]any{"values": []any{
			map[string]any{"title": "Row"},
			map[string]any{"inputMethod": "json", "json": `{"color":255,"footer":{"text":"v2"},"image":{"url":"https://example.test/a.png"},"title":"API"}`},
		}}},
		{"Whole", "embeds", "={{ $json.who }}"},
	} {
		if got := written[test.node][test.key]; !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s.%s = %#v, want %#v", test.node, test.key, got, test.want)
		}
	}
}
