package nodes

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/apiroute"
	"github.com/kilaslab/kilas-flow/internal/apischema"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// APIEndpointNodeType is the trigger a workflow is served on as one endpoint
// of its tenant's API, at /endpoints/<handle>/<version>/<path>.
const APIEndpointNodeType = "kilasflow.apiEndpoint"

// apiEndpointMethods are the methods an endpoint may answer. HEAD and OPTIONS
// are answered by the router itself (HEAD from GET, OPTIONS as a preflight),
// so neither is something a person chooses.
// EndpointAuthAPIKey authenticates an endpoint's callers with the workspace's
// endpoint keys (kfk1_…), managed at /api/v1/endpoint-keys. It is the one mode
// that needs no credential attached: the keys are the workspace's.
const EndpointAuthAPIKey = "apiKey"

var apiEndpointMethods = []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete}

// apiEndpointTrigger is an HTTP endpoint with a real path.
//
// It is a Webhook in every way the request pipeline cares about — the same
// authentication modes, response modes and Respond node — and differs in where
// it is served: under the tenant's API handle, its path matched as a pattern
// (`/users/:id`) with the values handed to the workflow as `$json.params`. It
// is its own type rather than an option on Webhook so an imported n8n webhook
// keeps meaning exactly what it meant there.
func apiEndpointTrigger() node.Definition {
	methodOptions := make([]node.PropertyOption, 0, len(apiEndpointMethods))
	for _, method := range apiEndpointMethods {
		methodOptions = append(methodOptions, node.PropertyOption{Label: method, Value: method})
	}
	return withFixedSettings(node.Definition{
		Type:        APIEndpointNodeType,
		Credentials: authCredentials(WebhookAuthBasic, WebhookAuthHeader, WebhookAuthJWT, WebhookAuthHMAC),
		Version:     workflow.V(1),
		DisplayName: "API Endpoint",
		Description: "Serves this workflow as one endpoint of your API, such as GET /v1/users/:id.",
		Category:    "Triggers",
		Group:       []node.NodeGroup{node.GroupTrigger},
		Webhook: &node.WebhookDeclaration{
			Name:            "default",
			PathParameter:   "path",
			MethodParameter: "method",
			Method:          http.MethodGet,
			Endpoint:        &node.EndpointDeclaration{Pattern: APIEndpointPattern},
		},
		Icon:      &node.NodeIcon{Light: "builtin:network"},
		IconColor: "#0f766e",
		Subtitle:  "{{ $parameter.method }} /{{ $parameter.version }}{{ $parameter.path }}",
		Outputs:   mainOutput(),
		Parameters: []node.PropertyDefinition{
			{
				Key: "method", Label: "Method", Kind: node.PropertyOptions, Required: true, Default: http.MethodGet,
				Options: methodOptions,
			},
			{
				Key: "version", Label: "Version", Kind: node.PropertyString, Default: apiroute.DefaultVersion,
				Description: "The first path segment, so v1 and v2 of one endpoint can be live together. Leave empty for none.",
			},
			{
				Key: "path", Label: "Path", Kind: node.PropertyString, Required: true, Default: "/",
				Description: "The path after the version. Name a variable segment with a colon, as in /users/:id; " +
					"the workflow reads it as {{ $json.params.id }}.",
			},
			{
				Key: "summary", Label: "Summary", Kind: node.PropertyString,
				Description: "One line describing the endpoint, shown in the endpoint list and the API docs.",
			},
			{
				Key: "authentication", Label: "Authentication", Kind: node.PropertyOptions, Required: true, Default: WebhookAuthNone,
				Options: []node.PropertyOption{
					{Label: "None", Value: WebhookAuthNone},
					{Label: "API key", Value: EndpointAuthAPIKey},
					{Label: "Basic auth", Value: WebhookAuthBasic},
					{Label: "Header auth", Value: WebhookAuthHeader},
					{Label: "JWT auth", Value: WebhookAuthJWT},
					{Label: "HMAC signature", Value: WebhookAuthHMAC},
				},
				Description: "API key accepts the workspace's endpoint keys, sent as X-API-Key or Authorization: Bearer; the workflow reads which key called as {{ $json.apiKey.name }}. " +
					"HMAC signature checks a signature the caller computes over the request body with a shared secret, for machine-to-machine calls such as webhooks from another service. " +
					"Basic, header, JWT and HMAC need a credential of the matching type attached before the workflow can be activated.",
			},
			{
				Key: "responseMode", Label: "Respond", Kind: node.PropertyOptions, Required: true, Default: ResponseModeNode,
				Options: []node.PropertyOption{
					{Label: "Using a Respond to Webhook node", Value: ResponseModeNode},
					{Label: "When the last node finishes", Value: ResponseModeLastNode},
					{Label: "Immediately, without waiting for the run", Value: ResponseModeImmediate},
					{Label: "Streaming AI output as it is generated", Value: ResponseModeStreaming},
				},
				Description: "Streaming answers with a text/event-stream: each piece of text an AI node generates arrives as a delta event, " +
					"and the run's result arrives last as a done event.",
			},
			{
				Key: "responseData", Label: "Response data", Kind: node.PropertyOptions, Default: ResponseDataFirstEntryJSON,
				Options: []node.PropertyOption{
					{Label: "First entry (JSON object)", Value: ResponseDataFirstEntryJSON},
					{Label: "All entries (array)", Value: ResponseDataAllEntries},
					{Label: "No data", Value: ResponseDataNone},
				},
				VisibleWhen: []node.VisibilityCondition{
					{Key: "responseMode", Equals: ResponseModeLastNode},
					{Key: "responseMode", Equals: ResponseModeStreaming},
				},
			},
			{
				Key: "options", Label: "Options", Kind: node.PropertyCollection,
				Fields: []node.PropertyDefinition{
					{
						Key: "responseCode", Label: "Response code", Kind: node.PropertyNumber,
						Description: "The status the caller is answered with when the workflow does not choose one.",
					},
					{
						Key: "responseHeaders", Label: "Response headers", Kind: node.PropertyKeyValue,
						Description: "Headers for the answers of the workflow. A Respond to Webhook node that sets the same header wins.",
						TypeOptions: &node.TypeOptions{RepeatedNames: true},
					},
					{
						Key: "allowedOrigins", Label: "Allowed origins (CORS)", Kind: node.PropertyString, Default: "*",
						Description: "Comma-separated origins a browser page may call this endpoint from. `*` accepts any.",
					},
					{
						Key: "ipWhitelist", Label: "IP allow-list", Kind: node.PropertyString,
						Description: "Comma-separated addresses or CIDR ranges allowed to call this endpoint. Empty accepts every caller.",
					},
					{
						Key: "bodySchema", Label: "Body schema", Kind: node.PropertyJSON,
						Description: "A JSON Schema the request body must match, for POST, PUT, PATCH and DELETE. A request that does not match is answered 400, listing each failing field, before any run starts. " +
							"Declare a file of a form as `{\"type\":\"string\",\"format\":\"binary\"}`.",
					},
					{
						Key: "querySchema", Label: "Query schema", Kind: node.PropertyJSON,
						Description: "A JSON Schema of type object for the query string. Values are converted to the declared types, so `?limit=10` reaches the workflow as the number 10.",
					},
					{
						Key: "paramsSchema", Label: "Path parameter schema", Kind: node.PropertyJSON,
						Description: "A JSON Schema of type object for the path parameters, such as `{\"type\":\"object\",\"properties\":{\"id\":{\"type\":\"integer\"}}}` for `/users/:id`. Values are converted like the query's.",
					},
					{
						Key: "streamNodes", Label: "Stream from nodes", Kind: node.PropertyString,
						Description: "Comma-separated names of the AI nodes whose text the caller sees as it is generated. " +
							"Empty streams every AI node in the run; name the one that writes the answer when another, such as a classifier, should stay private.",
						VisibleWhen: []node.VisibilityCondition{{Key: "responseMode", Equals: ResponseModeStreaming}},
					},
					{
						Key: "rateLimit", Label: "Rate limit (per caller, per minute)", Kind: node.PropertyNumber,
						Description: "How many requests a minute one caller may make to this endpoint; a caller is its API key, or its address when the endpoint takes no key. " +
							"Further requests get 429 with Retry-After. Empty or 0 is no limit of its own.",
					},
					{
						Key: "idempotencyKey", Label: "Idempotency key", Kind: node.PropertyOptions, Default: workflow.EndpointIdempotencyAccept,
						Options: []node.PropertyOption{
							{Label: "Accept: a repeated request runs once", Value: workflow.EndpointIdempotencyAccept},
							{Label: "Require: refuse a request without one", Value: workflow.EndpointIdempotencyRequire},
							{Label: "Ignore", Value: workflow.EndpointIdempotencyIgnore},
						},
						Description: "What to do with an Idempotency-Key header. Accept: a caller that sends one can send the same request again, for example after a timeout, " +
							"and gets the first answer; the workflow does not run a second time. Requests without the header run as always. " +
							"Require answers 400 to a request without one, before any run. Ignore leaves the header to the workflow. GET requests ignore it.",
						VisibleWhen: []node.VisibilityCondition{
							{Key: "method", Equals: http.MethodPost},
							{Key: "method", Equals: http.MethodPut},
							{Key: "method", Equals: http.MethodPatch},
							{Key: "method", Equals: http.MethodDelete},
						},
					},
					{
						Key: "execution", Label: "Execution", Kind: node.PropertyOptions, Default: workflow.EndpointExecutionAutomatic,
						Options: []node.PropertyOption{
							{Label: "Automatic", Value: workflow.EndpointExecutionAutomatic},
							{Label: "Durable: a crash runs the request again", Value: workflow.EndpointExecutionDurable},
							{Label: "Fast: a crash loses the requests in flight", Value: workflow.EndpointExecutionFast},
						},
						Description: "Most endpoints need no choice here. Automatic, which is also what an endpoint without this option gets, is quick and safe: " +
							"the run starts at once, and is saved before the first step that writes, sends or pays, so a server that crashes runs it again. " +
							"Durable saves every run before it starts and after every step. " +
							"Fast runs the workflow in memory and answers many times quicker, but a crash loses the requests in flight and the records of the last moment, " +
							"so do not choose it where that costs something, such as a payment. " +
							"A fast run cannot be watched live, and cannot contain a Wait, a form page or a node that waits for a reply.",
						VisibleWhen: []node.VisibilityCondition{
							{Key: "responseMode", Equals: ResponseModeNode},
							{Key: "responseMode", Equals: ResponseModeLastNode},
						},
					},
				},
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     WebhookExecutorID,
		Validate:       validateAPIEndpointConfiguration,
	})
}

// APIEndpointPattern reads and parses an endpoint node's version and path.
// The extractor, the validator and the management API all go through it, so
// the pattern the editor accepted is the one the router serves.
func APIEndpointPattern(parameters map[string]any) (apiroute.Pattern, error) {
	version, present := parameters["version"]
	versionText := apiroute.DefaultVersion
	if present {
		text, ok := version.(string)
		if !ok {
			return apiroute.Pattern{}, fmt.Errorf("%w: the version must be text", apiroute.ErrInvalid)
		}
		versionText = text
	}
	return apiroute.Parse(versionText, textParameter(parameters, "path"))
}

// APIEndpointMethod is the endpoint's method, upper-cased, GET when unset.
func APIEndpointMethod(parameters map[string]any) string {
	method := strings.ToUpper(textParameter(parameters, "method"))
	if method == "" {
		return http.MethodGet
	}
	return method
}

func validateAPIEndpointConfiguration(n workflow.Node) error {
	method := APIEndpointMethod(n.Parameters)
	supported := false
	for _, candidate := range apiEndpointMethods {
		supported = supported || candidate == method
	}
	if !supported {
		return fmt.Errorf("method %q is not supported; use one of %s", method, strings.Join(apiEndpointMethods, ", "))
	}
	if _, err := APIEndpointPattern(n.Parameters); err != nil {
		return err
	}
	if err := validateAccessSettings(n.Parameters); err != nil {
		return err
	}
	switch authentication := textParameter(n.Parameters, "authentication"); authentication {
	case "", WebhookAuthNone, EndpointAuthAPIKey:
	case WebhookAuthBasic, WebhookAuthHeader, WebhookAuthJWT, WebhookAuthHMAC:
		required := credentialTypesForAuth[authentication]
		if !hasCredential(n, required) {
			return fmt.Errorf("this endpoint authenticates with %s, so it needs a %s credential attached before it can be activated", authentication, required)
		}
	default:
		return fmt.Errorf("authentication mode %q is not supported", authentication)
	}
	if options, ok := n.Parameters["options"].(map[string]any); ok {
		if err := validateEndpointRateLimit(options["rateLimit"]); err != nil {
			return err
		}
		if err := validateEndpointSchemas(method, n.Parameters, options); err != nil {
			return err
		}
	}
	switch textParameter(n.Parameters, "responseMode") {
	case "", ResponseModeImmediate, ResponseModeLastNode, ResponseModeNode, ResponseModeStreaming:
	default:
		return fmt.Errorf("responseMode is not supported")
	}
	if options, ok := n.Parameters["options"].(map[string]any); ok {
		switch options["execution"] {
		case nil, "", workflow.EndpointExecutionAutomatic, workflow.EndpointExecutionDurable, workflow.EndpointExecutionFast:
		default:
			return fmt.Errorf("execution must be %s, %s or %s", workflow.EndpointExecutionAutomatic, workflow.EndpointExecutionDurable, workflow.EndpointExecutionFast)
		}
		switch options["idempotencyKey"] {
		case nil, "", workflow.EndpointIdempotencyAccept, workflow.EndpointIdempotencyRequire, workflow.EndpointIdempotencyIgnore:
		default:
			return fmt.Errorf("idempotencyKey must be %s, %s or %s", workflow.EndpointIdempotencyAccept, workflow.EndpointIdempotencyRequire, workflow.EndpointIdempotencyIgnore)
		}
		if value, present := options["streamNodes"]; present && value != nil {
			if _, ok := value.(string); !ok {
				return fmt.Errorf("streamNodes must be text: node names separated by commas")
			}
		}
	}
	return nil
}

// endpointRateLimitMax mirrors repository.EndpointKeyRateLimitMax, the
// highest allowance either a key or an endpoint takes.
const endpointRateLimitMax = 100_000

// validateEndpointRateLimit refuses a per-caller limit the router would
// silently ignore: a fraction, a negative number, one past the maximum, or an
// expression — the limit is read before any run exists to evaluate one in.
func validateEndpointRateLimit(value any) error {
	switch limit := value.(type) {
	case nil:
		return nil
	case float64:
		if limit != float64(int64(limit)) || limit < 0 || limit > endpointRateLimitMax {
			return fmt.Errorf("the rate limit must be a whole number of requests a minute between 0 and %d", endpointRateLimitMax)
		}
	case int:
		if limit < 0 || limit > endpointRateLimitMax {
			return fmt.Errorf("the rate limit must be a whole number of requests a minute between 0 and %d", endpointRateLimitMax)
		}
	case string:
		if strings.TrimSpace(limit) != "" {
			return fmt.Errorf("the rate limit must be a number of requests a minute")
		}
	default:
		return fmt.Errorf("the rate limit must be a fixed number of requests a minute, not an expression")
	}
	return nil
}

// validateEndpointSchemas compiles the endpoint's request schemas the way the
// router will, so activation refuses a schema the router would not enforce.
func validateEndpointSchemas(method string, parameters, options map[string]any) error {
	body, hasBody, err := apischema.Cached(options["bodySchema"])
	if err != nil {
		return fmt.Errorf("Body schema: %w", err)
	}
	if hasBody && body != nil {
		switch method {
		case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		default:
			return fmt.Errorf("Body schema: a %s request has no body to check; use the Query schema", method)
		}
	}
	query, hasQuery, err := apischema.Cached(options["querySchema"])
	if err != nil {
		return fmt.Errorf("Query schema: %w", err)
	}
	if hasQuery && !query.IsObject() {
		return fmt.Errorf("Query schema: %w: a query string is an object, so the schema's type is \"object\"", apischema.ErrInvalidSchema)
	}
	params, hasParams, err := apischema.Cached(options["paramsSchema"])
	if err != nil {
		return fmt.Errorf("Path parameter schema: %w", err)
	}
	if hasParams {
		if !params.IsObject() {
			return fmt.Errorf("Path parameter schema: %w: path parameters are an object, so the schema's type is \"object\"", apischema.ErrInvalidSchema)
		}
		pattern, err := APIEndpointPattern(parameters)
		if err != nil {
			return err
		}
		declared := map[string]bool{}
		for _, name := range pattern.Params() {
			declared[name] = true
		}
		for _, name := range params.Properties() {
			if !declared[name] {
				return fmt.Errorf("Path parameter schema: %w: it describes :%s, which the path %s does not have", apischema.ErrInvalidSchema, name, pattern.Display)
			}
		}
	}
	return nil
}
