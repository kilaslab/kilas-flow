package nodes_test

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// Who may call an address is settled before a run exists, so a setting that only
// a run could work out is refused. It used to read as no setting, and the
// address was open to everybody.
func TestATriggerRefusesAccessSettingsItCannotRead(t *testing.T) {
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatal(err)
	}
	computed := map[string]any{"mode": "expression", "value": "{{ 'basicAuth' }}"}
	base := map[string]map[string]any{
		nodes.WebhookNodeType:     {"path": "a"},
		nodes.FormTriggerNodeType: {"path": "a", "formTitle": "A", "formFields": map[string]any{"values": []any{map[string]any{"fieldLabel": "Name", "fieldType": "text"}}}},
		nodes.MCPTriggerNodeType:  {"path": "a"},
		nodes.APIEndpointNodeType: {"path": "/a", "method": "GET"},
	}
	for nodeType, working := range base {
		definition, found := registry.Resolve(nodeType, workflow.TypeVersion{})
		if !found {
			t.Fatalf("%s is not registered", nodeType)
		}
		validate := func(extra map[string]any) error {
			parameters := map[string]any{}
			for _, from := range []map[string]any{working, extra} {
				for key, value := range from {
					parameters[key] = value
				}
			}
			return definition.Validate(workflow.Node{ID: "t", Type: nodeType, Parameters: parameters})
		}
		if err := validate(map[string]any{"authentication": "none", "options": map[string]any{"ipWhitelist": "10.0.0.0/8", "allowedOrigins": "*"}}); err != nil {
			t.Errorf("%s: plain settings are refused: %v", nodeType, err)
		}
		for name, extra := range map[string]map[string]any{
			"authentication":         {"authentication": computed},
			"options":                {"options": computed},
			"options.ipWhitelist":    {"options": map[string]any{"ipWhitelist": []any{"10.0.0.1"}}},
			"options.allowedOrigins": {"options": map[string]any{"allowedOrigins": computed}},
		} {
			if err := validate(extra); err == nil || !strings.Contains(err.Error(), name) {
				t.Errorf("%s: %s: error = %v, want one that names the setting", nodeType, name, err)
			}
		}
	}
}
