package nodes_test

import (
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
