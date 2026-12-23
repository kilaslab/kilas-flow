package endpointdocs_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/endpointdocs"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

func endpoint(method, version, pattern string, parameters map[string]any) repository.WebhookBinding {
	return repository.WebhookBinding{
		TenantID: "acme", WorkflowID: "wf_" + method, NodeID: "trigger", Method: method,
		Parameters: parameters,
		Endpoint:   &repository.EndpointRoute{Version: version, Pattern: pattern},
	}
}

func build(t *testing.T, internal bool, bindings ...repository.WebhookBinding) map[string]any {
	t.Helper()
	document := endpointdocs.Build(endpointdocs.Options{Title: "Acme API", Server: "/endpoints/h1", Internal: internal}, bindings)
	encoded, err := json.Marshal(document)
	if err != nil {
		t.Fatalf("the document does not encode: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	return decoded
}

func at(t *testing.T, value any, path ...string) any {
	t.Helper()
	for _, key := range path {
		object, ok := value.(map[string]any)
		if !ok {
			t.Fatalf("at %s: not an object (%T)", strings.Join(path, "."), value)
		}
		value, ok = object[key]
		if !ok {
			t.Fatalf("at %s: no %q", strings.Join(path, "."), key)
		}
	}
	return value
}

func TestTheDocumentDescribesWhatTheEndpointsEnforce(t *testing.T) {
	orders := endpoint("POST", "v1", "/v1/stores/:storeId/orders", map[string]any{
		"summary": "Place an order", "authentication": "apiKey",
		"options": map[string]any{
			"bodySchema":   `{"type":"object","required":["sku"],"properties":{"sku":{"type":"string"},"quantity":{"type":"integer","minimum":1}}}`,
			"querySchema":  `{"type":"object","required":["channel"],"properties":{"dryRun":{"type":"boolean","description":"Check without placing"},"channel":{"enum":["web","pos"]}}}`,
			"paramsSchema": `{"type":"object","properties":{"storeId":{"type":"integer","minimum":1}}}`,
			"rateLimit":    float64(30),
		},
	})
	read := endpoint("GET", "v1", "/v1/stores/:storeId/orders/:orderId", map[string]any{"authentication": "jwtAuth"})
	open := endpoint("GET", "", "/health", nil)
	webhook := repository.WebhookBinding{TenantID: "acme", Method: "POST", Path: "hook", Route: "r1"}
	document := build(t, false, orders, read, open, webhook)

	if at(t, document, "openapi") != "3.1.0" || at(t, document, "info", "title") != "Acme API" {
		t.Fatalf("header = %v %v", document["openapi"], document["info"])
	}
	if servers := at(t, document, "servers").([]any); len(servers) != 1 || at(t, servers[0], "url") != "/endpoints/h1" {
		t.Errorf("servers = %v", servers)
	}
	paths := at(t, document, "paths").(map[string]any)
	if len(paths) != 3 {
		t.Fatalf("paths = %v, want the three endpoints and not the webhook", keys(paths))
	}

	post := at(t, paths, "/v1/stores/{storeId}/orders", "post")
	if at(t, post, "summary") != "Place an order" || at(t, post, "operationId") != "postV1StoresByStoreIdOrders" {
		t.Errorf("summary/operationId = %v / %v", at(t, post, "summary"), at(t, post, "operationId"))
	}
	if _, leaked := post.(map[string]any)["x-kilasflow-workflow"]; leaked {
		t.Error("a published document names the workflow")
	}
	parameters := at(t, post, "parameters").([]any)
	want := []string{"path storeId true integer", "query channel true ", "query dryRun false boolean", "header Idempotency-Key false string"}
	if len(parameters) != len(want) {
		t.Fatalf("parameters = %v", parameters)
	}
	for index, parameter := range parameters {
		schemaType, _ := at(t, parameter, "schema").(map[string]any)["type"].(string)
		got := at(t, parameter, "in").(string) + " " + at(t, parameter, "name").(string) + " " +
			map[bool]string{true: "true", false: "false"}[at(t, parameter, "required").(bool)] + " " + schemaType
		if got != want[index] {
			t.Errorf("parameter %d = %q, want %q", index, got, want[index])
		}
	}
	if at(t, parameters[2], "description") != "Check without placing" {
		t.Errorf("the query parameter lost its description")
	}
	if at(t, post, "requestBody", "content", "application/json", "schema", "properties", "quantity", "minimum") != float64(1) {
		t.Error("the body schema is not published as written")
	}
	responses := at(t, post, "responses").(map[string]any)
	for _, code := range []string{"2XX", "400", "401", "403", "429"} {
		if _, ok := responses[code]; !ok {
			t.Errorf("POST orders has no %s answer: %v", code, keys(responses))
		}
	}
	if !strings.Contains(at(t, responses, "429", "description").(string), "30 requests") {
		t.Errorf("429 = %v, want the endpoint's own limit", responses["429"])
	}
	if at(t, responses, "400", "content", "application/problem+json", "schema", "$ref") != "#/components/schemas/ValidationProblem" {
		t.Error("400 does not point at the validation problem")
	}
	security := at(t, post, "security").([]any)
	if len(security) != 2 {
		t.Errorf("security = %v, want the key as a header or a bearer token", security)
	}

	get := at(t, paths, "/v1/stores/{storeId}/orders/{orderId}", "get")
	for _, parameter := range at(t, get, "parameters").([]any) {
		if at(t, parameter, "schema", "type") != "string" {
			t.Errorf("an undeclared path parameter is %v, want a string", at(t, parameter, "schema"))
		}
	}
	if _, ok := at(t, get, "responses").(map[string]any)["400"]; ok {
		t.Error("an endpoint without schemas promises a 400")
	}
	if len(at(t, get, "security").([]any)) != 1 {
		t.Error("a JWT endpoint does not declare its bearer scheme")
	}
	if security := at(t, paths, "/health", "get", "security").([]any); len(security) != 0 {
		t.Errorf("an open endpoint declares security %v", security)
	}

	schemes := at(t, document, "components", "securitySchemes").(map[string]any)
	if at(t, schemes, "endpointKey", "name") != "X-API-Key" || at(t, schemes, "jwtBearer", "bearerFormat") != "JWT" {
		t.Errorf("security schemes = %v", schemes)
	}
}

func TestTheWorkspacesOwnDocumentNamesTheWorkflows(t *testing.T) {
	document := build(t, true, endpoint("GET", "v1", "/v1/users", nil))
	if at(t, document, "paths", "/v1/users", "get", "x-kilasflow-workflow", "workflowId") != "wf_GET" {
		t.Fatal("the internal document does not name the workflow")
	}
}

// A schema the endpoint cannot enforce is not published, and a header
// credential's name is not revealed.
func TestTheDocumentPromisesOnlyWhatIsEnforced(t *testing.T) {
	broken := endpoint("POST", "v1", "/v1/broken", map[string]any{"options": map[string]any{"bodySchema": `{"type":"strin"}`}})
	header := endpoint("GET", "v1", "/v1/secret", map[string]any{"authentication": "headerAuth"})
	document := build(t, false, broken, header)
	operation := at(t, document, "paths", "/v1/broken", "post").(map[string]any)
	if _, ok := operation["requestBody"]; ok {
		t.Error("a broken schema was published")
	}
	if _, ok := at(t, document, "components").(map[string]any)["securitySchemes"]; ok {
		t.Error("header authentication declared a scheme, which would name its header")
	}
	if !strings.Contains(at(t, document, "paths", "/v1/secret", "get", "description").(string), "header") {
		t.Error("header authentication is not explained")
	}
}

// Two endpoints whose names collapse to one operation id still get distinct ids.
func TestOperationIDsAreUnique(t *testing.T) {
	document := build(t, false,
		endpoint("GET", "v1", "/v1/a-b", nil),
		endpoint("GET", "v1", "/v1/a_b", nil),
		endpoint("GET", "v1", "/v1/a.b", nil),
	)
	seen := map[string]bool{}
	for path, item := range at(t, document, "paths").(map[string]any) {
		id := at(t, item, "get", "operationId").(string)
		if seen[id] {
			t.Errorf("%s repeats operationId %s", path, id)
		}
		seen[id] = true
	}
	if len(seen) != 3 {
		t.Fatalf("ids = %v", seen)
	}
}

func TestAnEmptyWorkspaceIsAValidDocument(t *testing.T) {
	document := build(t, false)
	if paths := at(t, document, "paths").(map[string]any); len(paths) != 0 {
		t.Fatalf("paths = %v", paths)
	}
}

func keys(object map[string]any) []string {
	list := make([]string, 0, len(object))
	for key := range object {
		list = append(list, key)
	}
	return list
}

// /v1/users/:id and /v1/users/:userId are one route to the router; OpenAPI
// forbids two templates that differ only in names, so both methods are filed
// under the first spelling, the second's parameter renamed by position, its
// own schema still applied.
func TestOneRouteIsOnePathWhateverItsParametersAreCalled(t *testing.T) {
	document := build(t, false,
		endpoint("GET", "v1", "/v1/users/:id", nil),
		endpoint("PUT", "v1", "/v1/users/:userId", map[string]any{"options": map[string]any{
			"paramsSchema": `{"type":"object","properties":{"userId":{"type":"integer"}}}`,
		}}),
	)
	paths := at(t, document, "paths").(map[string]any)
	if len(paths) != 1 {
		t.Fatalf("paths = %v, want the one route", keys(paths))
	}
	put := at(t, paths, "/v1/users/{id}", "put")
	parameter := at(t, put, "parameters").([]any)[0]
	if at(t, parameter, "name") != "id" || at(t, parameter, "schema", "type") != "integer" {
		t.Errorf("PUT's path parameter = %v, want id typed by its own schema", parameter)
	}
}

func TestAddressRestrictedEndpointsAreNotPublished(t *testing.T) {
	restricted := endpoint("GET", "v1", "/v1/internal", map[string]any{"options": map[string]any{"ipWhitelist": "10.0.0.0/8"}})
	open := endpoint("GET", "v1", "/v1/open", map[string]any{"options": map[string]any{"ipWhitelist": "  "}})
	public := build(t, false, restricted, open)
	paths := at(t, public, "paths").(map[string]any)
	if _, listed := paths["/v1/internal"]; listed || paths["/v1/open"] == nil {
		t.Fatalf("published paths = %v, want only the open endpoint", keys(paths))
	}
	internal := build(t, true, restricted)
	if !strings.Contains(at(t, internal, "paths", "/v1/internal", "get", "responses", "403", "description").(string), "allow-list") {
		t.Error("the workspace's own document does not explain the 403")
	}
}

func TestMaintainerNotesAreNotPublished(t *testing.T) {
	schema := `{"$id":"urn:orders","$comment":"ticket 42: tighten later","type":"object",` +
		`"properties":{"$comment":{"type":"string","$comment":"nested note"},"lines":{"type":"array","items":{"$comment":"x","type":"string","enum":["$comment"]}}},` +
		`"additionalProperties":false}`
	orders := endpoint("POST", "v1", "/v1/orders", map[string]any{"options": map[string]any{"bodySchema": schema}})
	published := build(t, false, orders)
	encoded, _ := json.Marshal(at(t, published, "paths", "/v1/orders", "post", "requestBody"))
	text := string(encoded)
	if strings.Contains(text, "ticket 42") || strings.Contains(text, "nested note") || strings.Contains(text, "urn:orders") || strings.Contains(text, `"x"`) {
		t.Errorf("maintainer notes published: %s", text)
	}
	body := at(t, published, "paths", "/v1/orders", "post", "requestBody", "content", "application/json", "schema")
	if at(t, body, "properties", "$comment", "type") != "string" || at(t, body, "properties", "lines", "items", "enum").([]any)[0] != "$comment" {
		t.Errorf("a field named $comment or an enum value was dropped: %v", body)
	}
	for _, media := range []string{"application/x-www-form-urlencoded", "multipart/form-data"} {
		at(t, published, "paths", "/v1/orders", "post", "requestBody", "content", media, "schema")
	}
	internal := build(t, true, orders)
	if at(t, internal, "paths", "/v1/orders", "post", "requestBody", "content", "application/json", "schema", "$comment") != "ticket 42: tighten later" {
		t.Error("the workspace's own document lost its notes")
	}
}

// Every endpoint can be refused by the workspace-wide allowance; an endpoint's
// own limit, however its option arrived typed, and a key's add to it.
func TestEveryEndpointDeclaresItsRateLimits(t *testing.T) {
	document := build(t, false,
		endpoint("GET", "v1", "/v1/a", nil),
		endpoint("GET", "v1", "/v1/b", map[string]any{"authentication": "apiKey", "options": map[string]any{"rateLimit": 12}}),
	)
	plain := at(t, document, "paths", "/v1/a", "get", "responses", "429", "description").(string)
	if !strings.Contains(plain, "workspace") || strings.Contains(plain, "key") {
		t.Errorf("plain 429 = %q", plain)
	}
	keyed := at(t, document, "paths", "/v1/b", "get", "responses", "429", "description").(string)
	if !strings.Contains(keyed, "workspace") || !strings.Contains(keyed, "key") || !strings.Contains(keyed, "12 requests") {
		t.Errorf("keyed 429 = %q, want the workspace, the key and the endpoint's 12", keyed)
	}
	at(t, document, "paths", "/v1/a", "get", "responses", "default")
}

// Header authentication must not read as an open endpoint to a tool.
func TestHeaderAuthenticationIsNotDeclaredOpen(t *testing.T) {
	document := build(t, false, endpoint("GET", "v1", "/v1/secret", map[string]any{"authentication": "headerAuth"}))
	operation := at(t, document, "paths", "/v1/secret", "get").(map[string]any)
	if _, declared := operation["security"]; declared {
		t.Errorf("security = %v, want none declared", operation["security"])
	}
	if operation["x-kilasflow-auth"] != "header" {
		t.Errorf("x-kilasflow-auth = %v", operation["x-kilasflow-auth"])
	}
}

// A signed endpoint must not read as open either, and its document names
// neither the secret nor the headers, which belong to the credential.
func TestHMACAuthenticationIsExplainedNotDeclared(t *testing.T) {
	document := build(t, false, endpoint("POST", "v1", "/v1/hooks", map[string]any{"authentication": "hmacAuth"}))
	operation := at(t, document, "paths", "/v1/hooks", "post").(map[string]any)
	if _, declared := operation["security"]; declared {
		t.Errorf("security = %v, want none declared", operation["security"])
	}
	if operation["x-kilasflow-auth"] != "hmac" {
		t.Errorf("x-kilasflow-auth = %v", operation["x-kilasflow-auth"])
	}
	if description, _ := operation["description"].(string); !strings.Contains(description, "<timestamp>.<body>") {
		t.Errorf("the signing rule is not explained: %q", description)
	}
	if description, _ := operation["description"].(string); !strings.Contains(description, "<METHOD>") {
		t.Errorf("the request-signing rule is not explained: %q", description)
	}
	if _, ok := at(t, document, "components").(map[string]any)["securitySchemes"]; ok {
		t.Error("hmac authentication declared a scheme")
	}
	at(t, document, "paths", "/v1/hooks", "post", "responses", "401")
}

// Colliding identifiers get a suffix from their own route, so adding or
// reordering endpoints does not rename another one.
func TestCollidingOperationIDsDoNotDependOnOrder(t *testing.T) {
	idsOf := func(bindings ...repository.WebhookBinding) map[string]string {
		ids := map[string]string{}
		for path, item := range at(t, build(t, false, bindings...), "paths").(map[string]any) {
			ids[path] = at(t, item, "get", "operationId").(string)
		}
		return ids
	}
	byID := endpoint("GET", "v1", "/v1/users/:id", nil)
	literal := endpoint("GET", "v1", "/v1/users-by-id", nil)
	first, second := idsOf(byID, literal), idsOf(literal, byID)
	if first["/v1/users/{id}"] == first["/v1/users-by-id"] {
		t.Fatalf("ids collide: %v", first)
	}
	for path := range first {
		if first[path] != second[path] || !strings.HasPrefix(first[path], "getV1UsersById_") {
			t.Errorf("%s: %q then %q", path, first[path], second[path])
		}
	}
	if alone := idsOf(byID); alone["/v1/users/{id}"] != "getV1UsersById" {
		t.Errorf("an id with no rival = %q", alone["/v1/users/{id}"])
	}
}

// A streaming endpoint's answer is an event stream, and the document says so
// instead of promising the body a Respond node would give.
func TestAStreamingEndpointIsDocumentedAsAnEventStream(t *testing.T) {
	chat := endpoint("POST", "v1", "/v1/chat", map[string]any{"responseMode": "streaming"})
	plain := endpoint("GET", "v1", "/v1/ping", nil)
	paths := at(t, build(t, false, chat, plain), "paths").(map[string]any)

	streamed := at(t, paths, "/v1/chat", "post", "responses", "2XX")
	if _, ok := at(t, streamed, "content").(map[string]any)["text/event-stream"]; !ok {
		t.Errorf("streaming answer = %v, want text/event-stream content", streamed)
	}
	description := at(t, streamed, "description").(string)
	for _, word := range []string{"delta", "done", "error"} {
		if !strings.Contains(description, word) {
			t.Errorf("description %q does not name the %s event", description, word)
		}
	}
	if _, streams := at(t, paths, "/v1/ping", "get", "responses", "2XX").(map[string]any)["content"]; streams {
		t.Error("an endpoint that does not stream is documented with stream content")
	}
}

// So is one whose Respond to Webhook node keeps the caller connected.
func TestAnEndpointThatOpensAnEventStreamIsDocumentedAsOne(t *testing.T) {
	paths := at(t, build(t, false,
		endpoint("GET", "v1", "/v1/events", map[string]any{"$eventStream": true}),
		endpoint("GET", "v1", "/v1/now", map[string]any{"$eventStream": true, "responseMode": "immediate"}),
	), "paths").(map[string]any)
	content, _ := at(t, paths, "/v1/events", "get", "responses", "2XX").(map[string]any)["content"].(map[string]any)
	if _, ok := content["text/event-stream"]; !ok {
		t.Errorf("content = %v, want text/event-stream", content)
	}
	if _, streams := at(t, paths, "/v1/now", "get", "responses", "2XX").(map[string]any)["content"]; streams {
		t.Error("an endpoint that answers before its workflow runs is documented as a stream")
	}
}

// A file is described the way OpenAPI tools upload one: a multipart field, or
// the whole body, of format binary.
func TestAFileIsDescribedAsAnUpload(t *testing.T) {
	t.Parallel()
	body := func(schema string) map[string]any {
		document := build(t, false, endpoint("POST", "v1", "/v1/claims", map[string]any{"options": map[string]any{"bodySchema": schema}}))
		return at(t, document, "paths", "/v1/claims", "post", "requestBody", "content").(map[string]any)
	}
	form := body(`{"type":"object","properties":{"title":{"type":"string"},"photo":{"type":"string","format":"binary"}}}`)
	if len(form) != 1 || at(t, form, "multipart/form-data", "schema", "properties", "photo", "format") != "binary" {
		t.Errorf("a form with a file = %v, want multipart/form-data alone", form)
	}
	several := body(`{"type":"object","properties":{"photos":{"type":"array","items":{"type":"string","format":"binary"}}}}`)
	if len(several) != 1 || several["multipart/form-data"] == nil {
		t.Errorf("a form with a list of files = %v, want multipart/form-data alone", several)
	}
	whole := body(`{"type":"string","format":"binary"}`)
	if len(whole) != 1 || at(t, whole, "*/*", "schema", "format") != "binary" {
		t.Errorf("a body that is a file = %v", whole)
	}
	if plain := body(`{"type":"object","properties":{"title":{"type":"string"}}}`); len(plain) != 3 {
		t.Errorf("a body without files = %v, want the three ways to send it", plain)
	}
}

// A caller learns from the document that it may send a key, that it must where
// the endpoint insists, and nothing of it where the header means nothing.
func TestTheDocumentShowsTheIdempotencyKeyWhereItCounts(t *testing.T) {
	option := func(choice string) map[string]any {
		return map[string]any{"options": map[string]any{"idempotencyKey": choice}}
	}
	schema := option("require")
	schema["options"].(map[string]any)["bodySchema"] = `{"type":"object"}`
	document := build(t, false,
		endpoint("POST", "v1", "/v1/default", nil),
		endpoint("DELETE", "v1", "/v1/required", option("require")),
		endpoint("PUT", "v1", "/v1/checked", schema),
		endpoint("PATCH", "v1", "/v1/ignored", option("ignore")),
		endpoint("GET", "v1", "/v1/read", option("require")),
		endpoint("POST", "v1", "/v1/keyed", map[string]any{"authentication": "apiKey"}),
	)
	// Cookies are looked at only where the endpoint does not check its callers.
	for path, looks := range map[string]bool{"/v1/default": true, "/v1/keyed": false} {
		conflict := at(t, document, "paths", path, "post", "responses", "409", "description").(string)
		if strings.Contains(conflict, "idempotency_key_other_cookies") != looks {
			t.Errorf("%s: the 409 is described as %q", path, conflict)
		}
	}
	for route, want := range map[string]struct {
		shown, required bool
		refusal         any
	}{
		"/v1/default post":    {shown: true},
		"/v1/required delete": {shown: true, required: true, refusal: map[string]any{"$ref": "#/components/schemas/Problem"}},
		"/v1/checked put": {shown: true, required: true, refusal: map[string]any{"anyOf": []any{
			map[string]any{"$ref": "#/components/schemas/ValidationProblem"}, map[string]any{"$ref": "#/components/schemas/Problem"},
		}}},
		"/v1/ignored patch": {},
		"/v1/read get":      {},
	} {
		path, method, _ := strings.Cut(route, " ")
		operation := at(t, document, "paths", path, method).(map[string]any)
		parameters, _ := operation["parameters"].([]any)
		if shown := len(parameters) == 1 && at(t, parameters[0], "name") == "Idempotency-Key" && at(t, parameters[0], "in") == "header"; shown != want.shown {
			t.Errorf("%s: parameters = %v, want the header shown: %v", route, parameters, want.shown)
		}
		responses := at(t, operation, "responses").(map[string]any)
		_, conflict := responses["409"]
		_, marked := at(t, responses, "2XX").(map[string]any)["headers"]
		if conflict != want.shown || marked != want.shown {
			t.Errorf("%s: a 409 is described: %v, the replayed header: %v, want %v", route, conflict, marked, want.shown)
		}
		if want.shown && at(t, parameters[0], "required") != want.required {
			t.Errorf("%s: required = %v", route, at(t, parameters[0], "required"))
		}
		var refusal any
		if described, found := responses["400"]; found {
			refusal = at(t, described, "content", "application/problem+json", "schema")
		}
		if !reflect.DeepEqual(refusal, want.refusal) {
			t.Errorf("%s: a missing key is refused with %v, want %v", route, refusal, want.refusal)
		}
	}
}
