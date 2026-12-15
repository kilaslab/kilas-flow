package endpointcrud_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/datastore"
	"github.com/kilaslab/kilas-flow/internal/endpointcrud"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

func productsTable() datastore.Datastore {
	return datastore.Datastore{
		ID: "ds_products", TenantID: "acme", Name: "Products",
		Columns: []datastore.ColumnDef{
			{Name: "sku", Type: datastore.ColumnString, Position: 0, Unique: true},
			{Name: "qty", Type: datastore.ColumnNumber, Position: 1},
			{Name: "paid", Type: datastore.ColumnBoolean, Position: 2},
			{Name: "shipped", Type: datastore.ColumnDate, Position: 3},
		},
	}
}

func endpointsOf(document workflow.Document) map[string]workflow.Node {
	found := map[string]workflow.Node{}
	for _, node := range document.Nodes {
		if node.Type == "kilasflow.apiEndpoint" {
			found[node.Parameters["method"].(string)+" "+node.Parameters["path"].(string)] = node
		}
	}
	return found
}

func schemaOf(t *testing.T, node workflow.Node, key string) map[string]any {
	t.Helper()
	options, _ := node.Parameters["options"].(map[string]any)
	raw, ok := options[key].(string)
	if !ok {
		t.Fatalf("%s has no %s", node.Name, key)
	}
	var schema map[string]any
	if err := json.Unmarshal([]byte(raw), &schema); err != nil {
		t.Fatalf("%s %s is not JSON: %v", node.Name, key, err)
	}
	return schema
}

func TestTheDraftIsAValidWorkflowWithFiveRoutes(t *testing.T) {
	document, err := endpointcrud.Build(productsTable(), endpointcrud.Options{})
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	if err := workflow.ValidateDraftWithServerID(document); err != nil {
		t.Fatalf("ValidateDraftWithServerID() error = %v", err)
	}
	if document.Name != "Products API" {
		t.Errorf("Name = %q", document.Name)
	}
	routes := endpointsOf(document)
	for _, want := range []string{"GET /products", "GET /products/:id", "POST /products", "PATCH /products/:id", "DELETE /products/:id"} {
		node, ok := routes[want]
		if !ok {
			t.Errorf("no endpoint for %s (have %v)", want, routes)
			continue
		}
		if node.Parameters["version"] != "v1" || node.Parameters["authentication"] != endpointcrud.AuthAPIKey ||
			node.Parameters["responseMode"] != "responseNode" {
			t.Errorf("%s parameters = %#v", want, node.Parameters)
		}
	}
	if len(routes) != 5 {
		t.Errorf("%d endpoints, want 5", len(routes))
	}
	names := map[string]bool{}
	for _, node := range document.Nodes {
		if names[node.Name] {
			t.Errorf("node name %q is used twice; expressions reach nodes by name", node.Name)
		}
		names[node.Name] = true
		if node.Type == "kilasflow.datastore" {
			locator, _ := node.Parameters["dataTableId"].(map[string]any)
			if locator["value"] != "ds_products" {
				t.Errorf("%s reads table %v, want ds_products", node.Name, locator["value"])
			}
		}
	}
}

// A file column is written by uploading to its cell, never by a row write:
// the engine refuses a value for one. The draft's body schema leaves it out,
// so the endpoint answers such a field 400 before the workflow runs, and its
// published reference does not advertise the column as writable.
func TestTheBodySchemaLeavesFileColumnsOut(t *testing.T) {
	table := productsTable()
	table.Columns = append(table.Columns, datastore.ColumnDef{Name: "manual", Type: datastore.ColumnFile, Position: 4})
	document, err := endpointcrud.Build(table, endpointcrud.Options{})
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	routes := endpointsOf(document)
	for _, route := range []string{"POST /products", "PATCH /products/:id"} {
		schema := schemaOf(t, routes[route], "bodySchema")
		properties := schema["properties"].(map[string]any)
		if _, ok := properties["manual"]; ok {
			t.Errorf("%s body schema lets a caller write the file column: %v", route, properties)
		}
		if _, ok := properties["sku"]; !ok || len(properties) != 4 {
			t.Errorf("%s body schema = %v, want the four writable columns", route, properties)
		}
		if schema["additionalProperties"] != false {
			t.Errorf("%s body schema allows unknown fields", route)
		}
	}
}

func TestTheBodySchemaFollowsTheColumnsAndRefusesOthers(t *testing.T) {
	document, err := endpointcrud.Build(productsTable(), endpointcrud.Options{})
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	routes := endpointsOf(document)
	create := schemaOf(t, routes["POST /products"], "bodySchema")
	if create["additionalProperties"] != false {
		t.Errorf("create schema allows unknown fields: %#v", create)
	}
	if _, partial := create["minProperties"]; partial {
		t.Error("create schema needs a field; an empty row is a valid insert")
	}
	properties := create["properties"].(map[string]any)
	want := map[string]string{"sku": "string", "qty": "number", "paid": "boolean", "shipped": "string"}
	if len(properties) != len(want) {
		t.Errorf("properties = %v, want exactly the user columns", properties)
	}
	for column, kind := range want {
		types, _ := properties[column].(map[string]any)["type"].([]any)
		if len(types) != 2 || types[0] != kind || types[1] != "null" {
			t.Errorf("%s type = %v, want [%s null]", column, types, kind)
		}
	}
	for _, system := range []string{"id", "createdAt", "updatedAt"} {
		if _, ok := properties[system]; ok {
			t.Errorf("a caller may write the system column %s", system)
		}
	}
	update := schemaOf(t, routes["PATCH /products/:id"], "bodySchema")
	if update["minProperties"] != float64(1) {
		t.Errorf("update schema minProperties = %v, want 1", update["minProperties"])
	}
	for _, route := range []string{"GET /products/:id", "PATCH /products/:id", "DELETE /products/:id"} {
		params := schemaOf(t, routes[route], "paramsSchema")
		id := params["properties"].(map[string]any)["id"].(map[string]any)
		if id["type"] != "integer" || id["minimum"] != float64(1) {
			t.Errorf("%s id schema = %v", route, id)
		}
	}
	query := schemaOf(t, routes["GET /products"], "querySchema")
	limit := query["properties"].(map[string]any)["limit"].(map[string]any)
	if limit["maximum"] != float64(endpointcrud.MaxPageSize) {
		t.Errorf("limit schema = %v", limit)
	}
}

func TestOptionsChooseTheResourceVersionAuthAndOperations(t *testing.T) {
	document, err := endpointcrud.Build(productsTable(), endpointcrud.Options{
		Resource: "items", Version: "v2", Authentication: endpointcrud.AuthNone,
		Operations: []string{"get", "list"},
	})
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	if err := workflow.ValidateDraftWithServerID(document); err != nil {
		t.Fatalf("ValidateDraftWithServerID() error = %v", err)
	}
	routes := endpointsOf(document)
	if len(routes) != 2 {
		t.Fatalf("routes = %v, want list and get only", routes)
	}
	for _, route := range []string{"GET /items", "GET /items/:id"} {
		node, ok := routes[route]
		if !ok {
			t.Fatalf("no %s", route)
		}
		if node.Parameters["version"] != "v2" || node.Parameters["authentication"] != endpointcrud.AuthNone {
			t.Errorf("%s parameters = %#v", route, node.Parameters)
		}
	}
	for _, node := range document.Nodes {
		if node.Type == "kilasflow.set" || strings.Contains(node.Name, "Delete") {
			t.Errorf("node %q belongs to an operation that was not asked for", node.Name)
		}
	}
}

func TestTheResourceComesFromTheTableName(t *testing.T) {
	for name, want := range map[string]string{
		"Products":              "products",
		"Order Lines 2026":      "order-lines-2026",
		"  --Café ünïcode--":    "caf-n-code",
		"2026 orders":           "orders",
		"!!!":                   "rows",
		"日本語":                   "rows",
		"İzmir orders":          "zmir-orders",
		"\u212Aelvin":           "elvin",
		strings.Repeat("a", 80): strings.Repeat("a", 40),
	} {
		if got := endpointcrud.Resource(name); got != want {
			t.Errorf("Resource(%q) = %q, want %q", name, got, want)
		}
		if _, err := endpointcrud.Build(datastore.Datastore{ID: "ds", Name: name}, endpointcrud.Options{}); err != nil {
			t.Errorf("Build(%q) error = %v; a derived resource must always be accepted", name, err)
		}
	}
}

// Node names reach expressions inside $("..."); a resource is the only
// caller-chosen part of a name, so it is held to a pattern that cannot break
// out of the string.
func TestBadOptionsAreRefused(t *testing.T) {
	for label, options := range map[string]endpointcrud.Options{
		"quote in resource":    {Resource: `items")+x+("`},
		"upper case resource":  {Resource: "Items"},
		"slash in resource":    {Resource: "items/all"},
		"leading digit":        {Resource: "1items"},
		"too long":             {Resource: strings.Repeat("a", 41)},
		"unknown operation":    {Operations: []string{"list", "truncate"}},
		"credential-only auth": {Authentication: "jwt"},
		"bad version":          {Version: "version one"},
	} {
		if _, err := endpointcrud.Build(productsTable(), options); !errors.Is(err, endpointcrud.ErrInvalid) {
			t.Errorf("%s: Build() error = %v, want ErrInvalid", label, err)
		}
	}
	if _, err := endpointcrud.Build(datastore.Datastore{Name: "No id"}, endpointcrud.Options{}); !errors.Is(err, endpointcrud.ErrInvalid) {
		t.Errorf("a table with no id: error = %v, want ErrInvalid", err)
	}
}

// The not-found and conflict answers are fixed text: they never echo the
// table's name or the engine's message, which names nodes and columns.
func TestErrorAnswersDoNotNameTheTable(t *testing.T) {
	table := productsTable()
	table.Name = "Secret supplier margins"
	document, err := endpointcrud.Build(table, endpointcrud.Options{Resource: "items"})
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	for _, node := range document.Nodes {
		if node.Type != "kilasflow.respondToWebhook" {
			continue
		}
		encoded, _ := json.Marshal(node.Parameters)
		if strings.Contains(string(encoded), "Secret") || strings.Contains(string(encoded), "$json.error") {
			t.Errorf("%s answers with %s", node.Name, encoded)
		}
	}
}
