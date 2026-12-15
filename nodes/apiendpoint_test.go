package nodes_test

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func apiEndpointDefinitions(t *testing.T) (endpoint, webhook node.Definition) {
	t.Helper()
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	endpoint, found := registry.Get(nodes.APIEndpointNodeType, workflow.V(1))
	if !found {
		t.Fatal("the API Endpoint node is not registered")
	}
	webhook, found = registry.Get(nodes.WebhookNodeType, workflow.V(1))
	if !found {
		t.Fatal("the Webhook node is not registered")
	}
	return endpoint, webhook
}

// API key authentication needs no credential, and is the endpoint's alone: a
// plain webhook has no workspace keys to check against.
func TestAPIKeyAuthenticationIsAnEndpointMode(t *testing.T) {
	t.Parallel()
	endpoint, webhook := apiEndpointDefinitions(t)
	parameters := map[string]any{"method": "GET", "path": "/users/:id", "authentication": nodes.EndpointAuthAPIKey}
	if err := endpoint.Validate(workflow.Node{Parameters: parameters}); err != nil {
		t.Fatalf("an API key endpoint with no credential was refused: %v", err)
	}
	if err := webhook.Validate(workflow.Node{Parameters: map[string]any{"path": "hook", "authentication": nodes.EndpointAuthAPIKey}}); err == nil {
		t.Fatal("a plain webhook accepted API key authentication")
	}
}

// HMAC signature needs its credential attached, and is the endpoint's alone:
// a plain webhook does not offer it.
func TestHMACSignatureIsAnEndpointModeWithACredential(t *testing.T) {
	t.Parallel()
	endpoint, webhook := apiEndpointDefinitions(t)
	parameters := map[string]any{"method": "POST", "path": "/hooks", "authentication": nodes.WebhookAuthHMAC}
	if err := endpoint.Validate(workflow.Node{Parameters: parameters}); err == nil || !strings.Contains(err.Error(), "hmacAuth credential") {
		t.Fatalf("an HMAC endpoint with no credential = %v, want a refusal naming the hmacAuth credential", err)
	}
	signed := workflow.Node{Parameters: parameters, Credentials: map[string]string{"hmacAuth": "cred_1"}}
	if err := endpoint.Validate(signed); err != nil {
		t.Fatalf("an HMAC endpoint with its credential was refused: %v", err)
	}
	// A credential of another type does not stand in for it.
	if err := endpoint.Validate(workflow.Node{Parameters: parameters, Credentials: map[string]string{"jwtAuth": "cred_1"}}); err == nil {
		t.Fatal("an HMAC endpoint accepted a JWT credential in place of its own")
	}
	offered := false
	for _, requirement := range endpoint.Credentials {
		offered = offered || requirement.Type == "hmacAuth"
	}
	if !offered {
		t.Error("the endpoint does not list hmacAuth among its credentials, so the editor cannot attach one")
	}
	if err := webhook.Validate(workflow.Node{Parameters: map[string]any{"path": "hook", "authentication": nodes.WebhookAuthHMAC}, Credentials: map[string]string{"hmacAuth": "cred_1"}}); err == nil {
		t.Fatal("a plain webhook accepted HMAC signature authentication")
	}
}

func TestAnEndpointsRateLimitIsAWholeNumber(t *testing.T) {
	t.Parallel()
	endpoint, _ := apiEndpointDefinitions(t)
	for name, check := range map[string]struct {
		limit any
		ok    bool
	}{
		"unset":          {nil, true},
		"zero, no limit": {float64(0), true},
		"sixty":          {float64(60), true},
		"empty text":     {"", true},
		"a fraction":     {1.5, false},
		"negative":       {float64(-1), false},
		"over the cap":   {float64(100_001), false},
		"text":           {"sixty", false},
		"an expression":  {map[string]any{"mode": "expression", "value": "{{ 5 }}"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			parameters := map[string]any{"method": "GET", "path": "/users", "options": map[string]any{"rateLimit": check.limit}}
			err := endpoint.Validate(workflow.Node{Parameters: parameters})
			if (err == nil) != check.ok {
				t.Fatalf("Validate(rateLimit %v) error = %v, want ok %v", check.limit, err, check.ok)
			}
		})
	}
}

// The request schemas are checked when the workflow is saved, so a schema the
// endpoint could not apply never goes live.
func TestAnEndpointsRequestSchemasAreCheckedOnSave(t *testing.T) {
	t.Parallel()
	endpoint, _ := apiEndpointDefinitions(t)
	object := `{"type":"object","properties":{"id":{"type":"integer"}}}`
	for name, check := range map[string]struct {
		method, path string
		options      map[string]any
		refusal      string
	}{
		"a body schema on POST":           {"POST", "/users", map[string]any{"bodySchema": object}, ""},
		"a body schema as an object":      {"PATCH", "/users/:id", map[string]any{"bodySchema": map[string]any{"type": "object"}}, ""},
		"empty schemas":                   {"GET", "/users", map[string]any{"bodySchema": "", "querySchema": " ", "paramsSchema": nil}, ""},
		"a query schema on GET":           {"GET", "/users", map[string]any{"querySchema": `{"type":"object","properties":{"limit":{"type":"integer","maximum":100}}}`}, ""},
		"a parameter the path declares":   {"GET", "/users/:id", map[string]any{"paramsSchema": object}, ""},
		"a body schema on GET":            {"GET", "/users", map[string]any{"bodySchema": object}, "Body Schema: a GET request has no body"},
		"a body schema that is not JSON":  {"POST", "/users", map[string]any{"bodySchema": `{"type":`}, "Body Schema:"},
		"a misspelt type":                 {"POST", "/users", map[string]any{"bodySchema": `{"type":"strin"}`}, "Body Schema:"},
		"an unchecked keyword":            {"POST", "/users", map[string]any{"bodySchema": `{"oneOf":[{"type":"string"}]}`}, "oneOf"},
		"an expression":                   {"POST", "/users", map[string]any{"bodySchema": map[string]any{"mode": "expression", "value": "{{ $json }}"}}, "Body Schema:"},
		"a query schema that is a string": {"GET", "/users", map[string]any{"querySchema": `{"type":"string"}`}, "Query Schema:"},
		"a parameter the path lacks":      {"GET", "/users/:id", map[string]any{"paramsSchema": `{"type":"object","properties":{"userId":{"type":"string"}}}`}, "does not have"},
		"params on a path without any":    {"GET", "/users", map[string]any{"paramsSchema": object}, "Path Parameter Schema:"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			err := endpoint.Validate(workflow.Node{Parameters: map[string]any{"method": check.method, "path": check.path, "options": check.options}})
			switch {
			case check.refusal == "" && err != nil:
				t.Fatalf("Validate() error = %v, want it accepted", err)
			case check.refusal != "" && (err == nil || !strings.Contains(err.Error(), check.refusal)):
				t.Fatalf("Validate() error = %v, want one containing %q", err, check.refusal)
			}
		})
	}
}
