package nodes_test

import (
	"maps"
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

// A choice the endpoint would not know, and so take for its default, is refused:
// whoever misspells Require would have requests without a key accepted.
func TestAnEndpointsIdempotencyChoiceIsOneItKnows(t *testing.T) {
	t.Parallel()
	endpoint, _ := apiEndpointDefinitions(t)
	for _, check := range []struct {
		choice any
		ok     bool
	}{{nil, true}, {"", true}, {"accept", true}, {"require", true}, {"ignore", true}, {"required", false}, {true, false}, {"{{ 'accept' }}", false}} {
		parameters := map[string]any{"method": "POST", "path": "/orders", "options": map[string]any{"idempotencyKey": check.choice}}
		if err := endpoint.Validate(workflow.Node{Parameters: parameters}); (err == nil) != check.ok {
			t.Errorf("Validate(idempotencyKey %v) error = %v, want ok %v", check.choice, err, check.ok)
		}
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

// Each authenticated trigger asks for exactly the credential its chosen
// Authentication mode needs: None and API key show no picker, and every other
// mode shows one picker of the matching type. The editor reads visibleWhen to
// decide, so a requirement without it put four pickers on every endpoint.
func TestAnAuthenticatedTriggerAsksOnlyForTheChosenModesCredential(t *testing.T) {
	t.Parallel()
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	want := map[string]string{
		nodes.WebhookAuthBasic:  "httpBasicAuth",
		nodes.WebhookAuthHeader: "httpHeaderAuth",
		nodes.WebhookAuthJWT:    "jwtAuth",
		nodes.WebhookAuthHMAC:   "hmacAuth",
	}
	for _, nodeType := range []string{nodes.APIEndpointNodeType, nodes.WebhookNodeType, nodes.FormTriggerNodeType} {
		definition, found := registry.Get(nodeType, workflow.V(1))
		if !found {
			t.Fatalf("%s is not registered", nodeType)
		}
		var modes []string
		for _, parameter := range definition.Parameters {
			if parameter.Key != "authentication" {
				continue
			}
			for _, option := range parameter.Options {
				modes = append(modes, option.Value)
			}
		}
		if len(modes) == 0 {
			t.Fatalf("%s has no Authentication options", nodeType)
		}
		for _, mode := range modes {
			var shown []string
			for _, requirement := range definition.Credentials {
				if len(requirement.VisibleWhen) == 0 {
					t.Fatalf("%s offers %s whatever the Authentication mode", nodeType, requirement.Type)
				}
				visible := true
				for _, condition := range requirement.VisibleWhen {
					visible = visible && condition.Key == "authentication" && condition.Equals == mode
				}
				if visible {
					shown = append(shown, requirement.Type)
				}
			}
			expected, needsOne := want[mode]
			switch {
			case !needsOne && len(shown) != 0:
				t.Errorf("%s with Authentication %q offers %v, want no credential", nodeType, mode, shown)
			case needsOne && (len(shown) != 1 || shown[0] != expected):
				t.Errorf("%s with Authentication %q offers %v, want only %s", nodeType, mode, shown, expected)
			}
		}
		if len(definition.Credentials) != len(modes)-countWithoutCredential(modes, want) {
			t.Errorf("%s declares %d credentials for %d modes that need one", nodeType, len(definition.Credentials), len(modes)-countWithoutCredential(modes, want))
		}
	}
}

func countWithoutCredential(modes []string, want map[string]string) int {
	count := 0
	for _, mode := range modes {
		if _, needsOne := want[mode]; !needsOne {
			count++
		}
	}
	return count
}

// Streaming is the endpoint's own response mode. A plain webhook refuses it:
// n8n's Webhook has a mode of the same name with another wire format, and
// answering an imported one in ours would hand its callers a format they do
// not read.
func TestStreamingIsAnEndpointResponseMode(t *testing.T) {
	t.Parallel()
	endpoint, webhook := apiEndpointDefinitions(t)
	for name, check := range map[string]struct {
		options map[string]any
		ok      bool
	}{
		"every AI node":   {nil, true},
		"named nodes":     {map[string]any{"streamNodes": "Writer, Summary"}, true},
		"an empty list":   {map[string]any{"streamNodes": ""}, true},
		"not text":        {map[string]any{"streamNodes": []any{"Writer"}}, false},
		"a number":        {map[string]any{"streamNodes": float64(3)}, false},
		"with a header":   {map[string]any{"responseHeaders": map[string]any{"entries": []any{}}}, true},
		"a response code": {map[string]any{"responseCode": float64(200)}, true},
	} {
		t.Run(name, func(t *testing.T) {
			parameters := map[string]any{"method": "POST", "path": "/chat", "responseMode": nodes.ResponseModeStreaming}
			if check.options != nil {
				parameters["options"] = check.options
			}
			err := endpoint.Validate(workflow.Node{Parameters: parameters})
			if (err == nil) != check.ok {
				t.Fatalf("Validate(%v) error = %v, want ok %v", check.options, err, check.ok)
			}
		})
	}
	if err := webhook.Validate(workflow.Node{Parameters: map[string]any{"path": "hook", "responseMode": nodes.ResponseModeStreaming}}); err == nil {
		t.Fatal("a plain webhook accepted the streaming response mode")
	}
	// The option shows only where it does something.
	for _, property := range endpoint.Parameters {
		if property.Key != "options" {
			continue
		}
		for _, field := range property.Fields {
			if field.Key != "streamNodes" {
				continue
			}
			if len(field.VisibleWhen) != 1 || field.VisibleWhen[0].Equals != nodes.ResponseModeStreaming {
				t.Errorf("streamNodes visible when %v, want only in streaming mode", field.VisibleWhen)
			}
			return
		}
	}
	t.Error("the endpoint offers no Stream From Nodes option")
}

// An endpoint nobody chose Execution for stores none, so that one whose author
// chose Durable can be told from it: the editor writes the defaults of a
// node's own fields into every node it adds, and an option's only once somebody
// adds the option. Fast stored as a field of its own, where only unreleased
// builds had it, is not honoured: the editor could not show it.
func TestAnEndpointsExecutionIsAutomaticUntilItIsChosen(t *testing.T) {
	t.Parallel()
	endpoint, _ := apiEndpointDefinitions(t)
	for _, property := range endpoint.Parameters {
		if property.Key == "execution" {
			t.Error("Execution is a field of its own, whose default the editor would write into every endpoint")
		}
	}
	for name, test := range map[string]struct {
		set  map[string]any
		fast bool
	}{
		"nothing":                         {set: map[string]any{}},
		"other options":                   {set: map[string]any{"options": map[string]any{"responseCode": 201}}},
		"automatic":                       {set: map[string]any{"options": map[string]any{"execution": "automatic"}}},
		"durable":                         {set: map[string]any{"options": map[string]any{"execution": "durable"}}},
		"fast":                            {set: map[string]any{"options": map[string]any{"execution": "fast"}}, fast: true},
		"durable, where main had it once": {set: map[string]any{"execution": "durable"}},
		"fast, where main had it once":    {set: map[string]any{"execution": "fast"}},
	} {
		parameters := map[string]any{"method": "GET", "path": "/users", "authentication": "none", "responseMode": nodes.ResponseModeNode}
		maps.Copy(parameters, test.set)
		if err := endpoint.Validate(workflow.Node{Parameters: parameters}); err != nil {
			t.Errorf("%s was refused: %v", name, err)
		}
		if got := workflow.EndpointRunsFast(parameters); got != test.fast {
			t.Errorf("%s runs fast: %v, want %v", name, got, test.fast)
		}
	}
	if err := endpoint.Validate(workflow.Node{Parameters: map[string]any{"path": "/users", "options": map[string]any{"execution": "sometimes"}}}); err == nil {
		t.Error("an unknown execution was accepted")
	}
}
