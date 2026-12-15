package webhook_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/nodes"
)

const orderSchema = `{
  "type": "object",
  "required": ["sku", "quantity"],
  "additionalProperties": false,
  "properties": {
    "sku": {"type": "string", "pattern": "^[A-Z]{3}-[0-9]+$"},
    "quantity": {"type": "integer", "minimum": 1, "maximum": 99},
    "note": {"type": "string", "maxLength": 140}
  }
}`

// An endpoint with schemas answers a request that does not match with 400,
// every failing field located in the request, and queues nothing. A request
// that matches reaches the workflow with its query and path values converted
// to the declared types.
func TestAnEndpointChecksItsRequestBeforeARunExists(t *testing.T) {
	h := newHarness(t)
	h.activate(t, endpointDocument("Orders", map[string]any{
		"method": http.MethodPost, "version": "v1", "path": "/stores/:storeId/orders",
		"options": map[string]any{
			"bodySchema":   orderSchema,
			"querySchema":  `{"type":"object","properties":{"dryRun":{"type":"boolean"},"priority":{"type":"integer","enum":[1,2,3]}}}`,
			"paramsSchema": `{"type":"object","properties":{"storeId":{"type":"integer","minimum":1}}}`,
		},
	}, respondNode(`{{ JSON.stringify({ nextStore: $json.params.storeId + 1, dryRun: $json.query.dryRun, nextPriority: $json.query.priority + 1, sku: $json.body.sku, quantity: $json.body.quantity }) }}`, 201)))
	router, base := h.endpointServer(t)

	call := func(path, contentType, body string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPost, base+path, strings.NewReader(body))
		if contentType != "" {
			request.Header.Set("Content-Type", contentType)
		}
		return h.serveWhileDraining(router, request)
	}

	for _, refused := range []struct {
		name, path, contentType, body string
		want                          []string
	}{
		{"missing fields", "/v1/stores/7/orders", "application/json", `{}`,
			[]string{"body.sku: is required", "body.quantity: is required"}},
		{"every part wrong at once", "/v1/stores/0/orders?dryRun=maybe&priority=9", "application/json", `{"sku":"abc","quantity":0,"admin":true}`,
			[]string{"params.storeId: must be at least 1", "query.dryRun: must be a boolean, not a string", "query.priority: must be one of 1, 2, 3",
				"body.admin: is not a field this endpoint accepts", "body.quantity: must be at least 1", "body.sku: does not match the pattern ^[A-Z]{3}-[0-9]+$"}},
		{"a path parameter that is not a number", "/v1/stores/main/orders", "application/json", `{"sku":"ABC-1","quantity":1}`,
			[]string{"params.storeId: must be an integer, not a string"}},
		{"broken JSON", "/v1/stores/7/orders", "application/json", `{"sku":`,
			[]string{"body: is not valid JSON"}},
		{"no body", "/v1/stores/7/orders", "", ``,
			[]string{"body: must be an object, not null"}},
		{"a text body", "/v1/stores/7/orders", "text/plain", `ABC-1 x 2`,
			[]string{"body: must be an object, not a string"}},
	} {
		t.Run(refused.name, func(t *testing.T) {
			queued := h.queuedCount()
			recorder := call(refused.path, refused.contentType, refused.body)
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("status = %d (%s), want 400", recorder.Code, recorder.Body)
			}
			if got := recorder.Header().Get("Content-Type"); got != "application/problem+json" {
				t.Errorf("Content-Type = %q", got)
			}
			var body struct {
				Code   string `json:"code"`
				Errors []struct{ Location, Message string }
			}
			if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
				t.Fatalf("body %s: %v", recorder.Body, err)
			}
			got := make([]string, len(body.Errors))
			for index, failure := range body.Errors {
				got[index] = failure.Location + ": " + failure.Message
			}
			if body.Code != "invalid_request" || strings.Join(got, " | ") != strings.Join(refused.want, " | ") {
				t.Errorf("errors = %q (code %q)\nwant %q", got, body.Code, refused.want)
			}
			if h.queuedCount() != queued {
				t.Error("a refused request queued a run")
			}
		})
	}

	t.Run("a matching request runs with typed values", func(t *testing.T) {
		recorder := call("/v1/stores/7/orders?dryRun=true&priority=2", "application/json", `{"sku":"ABC-12","quantity":3}`)
		if recorder.Code != http.StatusCreated {
			t.Fatalf("status = %d (%s), want 201", recorder.Code, recorder.Body)
		}
		var body map[string]any
		_ = json.Unmarshal(recorder.Body.Bytes(), &body)
		// A string would concatenate: "7"+1 is "71".
		if body["nextStore"] != float64(8) || body["dryRun"] != true || body["nextPriority"] != float64(3) ||
			body["sku"] != "ABC-12" || body["quantity"] != float64(3) {
			t.Fatalf("body = %#v, want typed store, dryRun and priority", body)
		}
	})

	t.Run("a form body is converted like a query string", func(t *testing.T) {
		recorder := call("/v1/stores/7/orders", "application/x-www-form-urlencoded", `sku=ABC-9&quantity=4`)
		if recorder.Code != http.StatusCreated {
			t.Fatalf("status = %d (%s), want 201", recorder.Code, recorder.Body)
		}
		var body map[string]any
		_ = json.Unmarshal(recorder.Body.Bytes(), &body)
		if body["quantity"] != float64(4) {
			t.Fatalf("quantity = %#v, want the number 4", body["quantity"])
		}
	})
}

// An endpoint with no schemas takes any request, as before.
func TestAnEndpointWithoutSchemasChecksNothing(t *testing.T) {
	h := newHarness(t)
	h.activate(t, endpointDocument("Echo", map[string]any{
		"method": http.MethodPost, "version": "v1", "path": "/echo/:id",
		"options": map[string]any{"bodySchema": "", "querySchema": "  "},
	}, respondNode(`{{ JSON.stringify({ id: $json.params.id, q: $json.query.n }) }}`, 200)))
	router, base := h.endpointServer(t)
	request := httptest.NewRequest(http.MethodPost, base+"/v1/echo/abc?n=5", strings.NewReader(`not json`))
	recorder := h.serveWhileDraining(router, request)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"id":"abc"`) || !strings.Contains(recorder.Body.String(), `"q":"5"`) {
		t.Fatalf("status = %d, body = %s; want 200 with untyped values", recorder.Code, recorder.Body)
	}
}

// The schema is checked after authentication, so a caller without a key
// learns nothing about what the endpoint expects. Repeated query keys are
// converted item by item.
func TestASchemaIsCheckedOnlyForAnAuthenticatedCaller(t *testing.T) {
	h := newHarness(t)
	keys := h.withEndpointKeys(t)
	h.activate(t, endpointDocument("Search", map[string]any{
		"method": http.MethodGet, "version": "v1", "path": "/search", "authentication": nodes.EndpointAuthAPIKey,
		"options": map[string]any{"querySchema": `{"type":"object","required":["q"],"properties":{"q":{"type":"string","minLength":2},"ids":{"type":"array","maxItems":3,"items":{"type":"integer"}}}}`},
	}, respondNode(`{{ JSON.stringify({ total: $json.query.ids.reduce((sum, id) => sum + id, 0) }) }}`, 200)))
	router, base := h.endpointServer(t)
	token := h.mintKey(t, keys, h.tenant, repository.EndpointKeySpec{Name: "Search"})

	call := func(query, key string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodGet, base+"/v1/search"+query, nil)
		if key != "" {
			request.Header.Set("X-API-Key", key)
		}
		return h.serveWhileDraining(router, request)
	}
	if recorder := call("", ""); recorder.Code != http.StatusUnauthorized || strings.Contains(recorder.Body.String(), "query.q") {
		t.Fatalf("no key: status = %d, body = %s; want 401 that says nothing of the schema", recorder.Code, recorder.Body)
	}
	if recorder := call("", token); recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), `"location":"query.q"`) {
		t.Fatalf("with a key: status = %d, body = %s; want 400 at query.q", recorder.Code, recorder.Body)
	}
	if recorder := call("?q=go&ids=1&ids=x", token); recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), `"location":"query.ids[1]"`) {
		t.Fatalf("a bad repeated key: status = %d, body = %s; want 400 at query.ids[1]", recorder.Code, recorder.Body)
	}
	if recorder := call("?q=go&ids=1&ids=2&ids=40", token); recorder.Code != http.StatusOK || strings.TrimSpace(recorder.Body.String()) != `{"total":43}` {
		t.Fatalf("status = %d, body = %s; want the ids summed as numbers", recorder.Code, recorder.Body)
	}
}
