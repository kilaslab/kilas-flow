package nodes

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"mime"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/net/html/charset"
	"golang.org/x/text/encoding/charmap"

	"github.com/kilaslab/kilas-flow/internal/awaiting"
	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/plainjson"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// HTTPExecutorID is the server-owned binding for the HTTP Request node.
const HTTPExecutorID = "core.httpRequest"

// The HTTP Request node's authentication modes, under n8n's own values so an
// imported node's `authentication` parameter means here what it meant there.
const (
	// HTTPAuthNone sends no credential, whatever is attached.
	HTTPAuthNone = "none"
	// HTTPAuthGeneric signs with one of the generic types: basic, header,
	// bearer, query, custom, or OAuth2. It is the default, and a node saved
	// before the parameter existed reads as it, so its attached credential is
	// applied exactly as it always was.
	HTTPAuthGeneric = "genericCredentialType"
	// HTTPAuthPredefined signs with a credential of the type nodeCredentialType
	// names: any stored type whose authentication applies to a request, a
	// node pack's included. It is n8n's escape hatch for every service without
	// a node of its own.
	HTTPAuthPredefined = "predefinedCredentialType"

	// HTTPCredentialTypesLoader lists the types nodeCredentialType may name.
	HTTPCredentialTypesLoader = "httpCredentialTypes"
)

// httpGenericAuthTypes are the generic credential types, in the order the
// node declares them and genericAuthType offers them.
var httpGenericAuthTypes = []string{
	"httpBasicAuth", "httpHeaderAuth", "httpBearerAuth", "httpQueryAuth", "httpCustomAuth", credentials.OAuth2Type,
}

// HTTPGenericAuthTypes are the generic credential types genericAuthType may
// name, in the order the node declares them.
func HTTPGenericAuthTypes() []string {
	return append([]string(nil), httpGenericAuthTypes...)
}

// IsHTTPGenericAuthType reports whether genericAuthType may name the type.
func IsHTTPGenericAuthType(credentialType string) bool {
	return isHTTPGenericAuthType(credentialType)
}

func isHTTPGenericAuthType(credentialType string) bool {
	for _, generic := range httpGenericAuthTypes {
		if generic == credentialType {
			return true
		}
	}
	return false
}

// HTTPSignable reports whether a credential type can sign an HTTP Request
// node's request: it is registered — built in or by a node pack — and declares
// how it authenticates a request. A database or mail credential declares no
// placement, and a type that only verifies requests arriving here is never
// sent anywhere, so neither can be named. Nor can a Supabase account, whose
// token would fetch its projects' keys into an item.
//
// It is asked at run time, not when the node's definition is built, because a
// pack registers its credential types after the built-in nodes are.
func HTTPSignable(credentialType string) bool {
	registered, found := credentials.Default().Get(strings.TrimSpace(credentialType))
	return found && registered.Authenticate != nil && !registered.NeverSentOverHTTP &&
		registered.Authenticate.Placement != credentials.PlacementSupabaseManagement
}

// httpAcceptsCredential is the HTTP Request node's AcceptsCredential: beyond
// the generic types it declares, it takes exactly the one type its predefined
// mode names, and only one that can sign a request. A type named by an
// expression is not known until the run, so nothing is admitted for it.
func httpAcceptsCredential(parameters map[string]any, credentialType string) bool {
	mode, _ := parameters["authentication"].(string)
	named, _ := parameters["nodeCredentialType"].(string)
	return mode == HTTPAuthPredefined && strings.TrimSpace(named) == credentialType && HTTPSignable(credentialType)
}

// HTTPCredentialTypeOptions lists the types the predefined mode may name, for
// its picker: every signable type in the registry, by display name.
func HTTPCredentialTypeOptions() []node.PropertyOption {
	options := make([]node.PropertyOption, 0)
	for _, registered := range credentials.Default().List() {
		if isHTTPGenericAuthType(registered.ID) || !HTTPSignable(registered.ID) {
			continue
		}
		options = append(options, node.PropertyOption{Label: registered.DisplayName, Value: registered.ID})
	}
	return options
}

func httpRequestNode() node.Definition {
	generic := []node.VisibilityCondition{{Key: "authentication", Equals: HTTPAuthGeneric}}
	credentialRequirements := make([]node.CredentialRequirement, 0, len(httpGenericAuthTypes))
	for _, credentialType := range httpGenericAuthTypes {
		credentialRequirements = append(credentialRequirements, node.CredentialRequirement{Type: credentialType, VisibleWhen: generic})
	}
	definition := node.Definition{
		Type:        "kilasflow.httpRequest",
		Credentials: credentialRequirements,
		CredentialTypeParameter: &node.CredentialTypeParameter{
			Parameter:   "nodeCredentialType",
			VisibleWhen: []node.VisibilityCondition{{Key: "authentication", Equals: HTTPAuthPredefined}},
		},
		AcceptsCredential: httpAcceptsCredential,
		Version:           workflow.V(1),
		DisplayName:       "HTTP Request",
		Description:       "Calls an external HTTP API and returns its response as items.",
		Category:          "Core",
		Group:             []node.NodeGroup{node.GroupOutput},
		Icon:              &node.NodeIcon{Light: "builtin:globe"},
		IconColor:         "#10b981",
		Subtitle:          "{{ $parameter.method }} {{ $parameter.url }}",
		Inputs:            mainInput(),
		Outputs:           mainOutput(),
		Parameters: []node.PropertyDefinition{
			{
				Key: "method", Label: "Method", Kind: node.PropertyOptions, Required: true, Default: "GET",
				Options: []node.PropertyOption{
					{Label: "GET", Value: "GET"}, {Label: "POST", Value: "POST"}, {Label: "PUT", Value: "PUT"},
					{Label: "PATCH", Value: "PATCH"}, {Label: "DELETE", Value: "DELETE"}, {Label: "HEAD", Value: "HEAD"},
				},
			},
			{
				Key: "url", Label: "URL", Kind: node.PropertyString, Required: true,
				Description: "Absolute http or https URL. Supports expressions.",
			},
			{
				Key: "authentication", Label: "Authentication", Kind: node.PropertyOptions, Default: HTTPAuthGeneric,
				Options: []node.PropertyOption{
					{Label: "None", Value: HTTPAuthNone},
					{Label: "Generic credential type", Value: HTTPAuthGeneric},
					{Label: "Predefined credential type", Value: HTTPAuthPredefined},
				},
				Description: "Generic signs with a basic, header, bearer, query, custom or OAuth2 credential. Predefined " +
					"signs with a credential of any type that can sign a request, such as OpenAI or Google Sheets, held to " +
					"that credential's allowed hosts. None sends no credential.",
			},
			{
				Key: "genericAuthType", Label: "Generic auth type", Kind: node.PropertyOptions,
				Options: []node.PropertyOption{
					{Label: "Basic Auth", Value: "httpBasicAuth"},
					{Label: "Header Auth", Value: "httpHeaderAuth"},
					{Label: "Bearer Auth", Value: "httpBearerAuth"},
					{Label: "Query Auth", Value: "httpQueryAuth"},
					{Label: "Custom Auth", Value: "httpCustomAuth"},
					{Label: "OAuth2", Value: credentials.OAuth2Type},
				},
				Description: "Which attached credential signs the request. Leave it empty to use the first attached one.",
				VisibleWhen: []node.VisibilityCondition{{Key: "authentication", Equals: HTTPAuthGeneric}},
			},
			{
				Key: "nodeCredentialType", Label: "Credential type", Kind: node.PropertyOptions,
				Description: "The credential type to sign with, by its ID, for example openAiApi or googleSheetsOAuth2Api. " +
					"Attach a credential of that type below.",
				LoadOptions: &node.OptionsLoader{Source: property.LoaderInternal, Name: HTTPCredentialTypesLoader},
				VisibleWhen: []node.VisibilityCondition{{Key: "authentication", Equals: HTTPAuthPredefined}},
			},
			{Key: "sendQuery", Label: "Send query parameters", Kind: node.PropertyBoolean, Default: false},
			{
				Key: "specifyQuery", Label: "Specify query parameters", Kind: node.PropertyOptions, Default: HTTPSpecifyKeypair,
				Options: []node.PropertyOption{
					{Label: "Using fields below", Value: HTTPSpecifyKeypair},
					{Label: "Using JSON", Value: HTTPSpecifyJSON},
				},
				VisibleWhen: []node.VisibilityCondition{{Key: "sendQuery", Equals: true}},
			},
			{
				Key: "queryParameters", Label: "Query parameters", Kind: node.PropertyKeyValue,
				// Hidden only once JSON is chosen: a node saved before the
				// choice existed has no value for it and keeps its fields.
				DisplayOptions: node.Visibility{
					Show: []node.Condition{{Key: "sendQuery", Values: []any{true}}},
					Hide: []node.Condition{{Key: "specifyQuery", Values: []any{HTTPSpecifyJSON}}},
				},
			},
			{
				Key: "jsonQuery", Label: "Query parameters (JSON)", Kind: node.PropertyString, TypeOptions: &node.TypeOptions{Rows: 4},
				Description: "A JSON object of query parameters, or an expression returning one, resolved for each item. " +
					"A list is written as Array format says; a nested object is refused.",
				VisibleWhen: []node.VisibilityCondition{{Key: "sendQuery", Equals: true}, {Key: "specifyQuery", Equals: HTTPSpecifyJSON}},
			},
			{
				Key: "queryParameterArrays", Label: "Array format in query parameters", Kind: node.PropertyOptions,
				Default:     HTTPQueryArraysIndices,
				Description: "How a list in the JSON query is written. Indices is what n8n sends when this option is not set.",
				Options: []node.PropertyOption{
					{Label: "Indices: ids[0]=1&ids[1]=2", Value: HTTPQueryArraysIndices},
					{Label: "Brackets: ids[]=1&ids[]=2", Value: HTTPQueryArraysBrackets},
					{Label: "Repeat: ids=1&ids=2", Value: HTTPQueryArraysRepeat},
				},
				VisibleWhen: []node.VisibilityCondition{{Key: "sendQuery", Equals: true}, {Key: "specifyQuery", Equals: HTTPSpecifyJSON}},
			},
			{Key: "sendHeaders", Label: "Send headers", Kind: node.PropertyBoolean, Default: false},
			{
				Key: "specifyHeaders", Label: "Specify headers", Kind: node.PropertyOptions, Default: HTTPSpecifyKeypair,
				Options: []node.PropertyOption{
					{Label: "Using fields below", Value: HTTPSpecifyKeypair},
					{Label: "Using JSON", Value: HTTPSpecifyJSON},
				},
				VisibleWhen: []node.VisibilityCondition{{Key: "sendHeaders", Equals: true}},
			},
			{
				Key: "headers", Label: "Headers", Kind: node.PropertyKeyValue,
				// Hidden only once JSON is chosen: a node saved before the
				// choice existed has no value for it and keeps its fields.
				DisplayOptions: node.Visibility{
					Show: []node.Condition{{Key: "sendHeaders", Values: []any{true}}},
					Hide: []node.Condition{{Key: "specifyHeaders", Values: []any{HTTPSpecifyJSON}}},
				},
			},
			{
				Key: "jsonHeaders", Label: "Headers (JSON)", Kind: node.PropertyString,
				Description: "A JSON object of headers, or an expression returning one, resolved for each item. Each value must be text, a number or true/false.",
				VisibleWhen: []node.VisibilityCondition{{Key: "sendHeaders", Equals: true}, {Key: "specifyHeaders", Equals: HTTPSpecifyJSON}},
			},
			{Key: "sendBody", Label: "Send body", Kind: node.PropertyBoolean, Default: false},
			{
				Key: "bodyType", Label: "Body type", Kind: node.PropertyOptions, Default: "json",
				Options: []node.PropertyOption{
					{Label: "JSON", Value: "json"},
					{Label: "Form URL-encoded", Value: "form"},
					{Label: "Multipart form-data", Value: "multipart"},
					{Label: "Raw text", Value: "raw"},
					{Label: "Binary file", Value: HTTPBodyBinary},
				},
				VisibleWhen: []node.VisibilityCondition{{Key: "sendBody", Equals: true}},
			},
			{
				Key: "inputDataFieldName", Label: "Input data field name", Kind: node.PropertyString, Default: "data",
				Description: "The item's binary property sent as the whole body, streamed from binary storage. Its media type " +
					"is the Content-Type unless a header sets one.",
				VisibleWhen: []node.VisibilityCondition{{Key: "sendBody", Equals: true}, {Key: "bodyType", Equals: HTTPBodyBinary}},
			},
			{
				Key: "formParts", Label: "Form parts", Kind: node.PropertyFixedCollection,
				TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add part"},
				Description: "The parts of a multipart body, in order: a text field, or a file read from one of the " +
					"item's binary properties. A file is streamed from binary storage, never held in the item.",
				VisibleWhen: []node.VisibilityCondition{{Key: "sendBody", Equals: true}, {Key: "bodyType", Equals: "multipart"}},
				Groups: []node.PropertyGroup{{
					Key: httpFormPartsGroup, Label: "Part",
					Fields: []node.PropertyDefinition{
						{
							Key: "parameterType", Label: "Type", Kind: node.PropertyOptions, Default: httpFormText,
							Options: []node.PropertyOption{
								{Label: "Text", Value: httpFormText},
								{Label: "File from binary data", Value: httpFormBinary},
							},
						},
						{Key: "name", Label: "Name", Kind: node.PropertyString, Required: true},
						{
							Key: "value", Label: "Value", Kind: node.PropertyString,
							VisibleWhen: []node.VisibilityCondition{{Key: "parameterType", Equals: httpFormText}},
						},
						{
							Key: "inputDataFieldName", Label: "Binary property", Kind: node.PropertyString, Default: "data",
							Description: "The item's binary property the file is read from.",
							VisibleWhen: []node.VisibilityCondition{{Key: "parameterType", Equals: httpFormBinary}},
						},
					},
				}},
			},
			{
				Key: "body", Label: "Body", Kind: node.PropertyString, TypeOptions: &node.TypeOptions{Rows: 5},
				Description: "JSON object, form fields as JSON, or raw text. Supports expressions.",
				VisibleWhen: []node.VisibilityCondition{
					{Key: "sendBody", Equals: true},
					{Key: "bodyType", Equals: "json"}, {Key: "bodyType", Equals: "form"}, {Key: "bodyType", Equals: "raw"},
				},
			},
			{
				Key: "bodyFields", Label: "Body fields", Kind: node.PropertyKeyValue,
				Description: "One field per row. Each item sends its own values: use an expression to take one from the item. Leave every row empty to use the Body field above instead.",
				VisibleWhen: []node.VisibilityCondition{
					{Key: "sendBody", Equals: true}, {Key: "bodyType", Equals: "json"}, {Key: "bodyType", Equals: "form"},
				},
			},
			{
				Key: "rawContentType", Label: "Raw content type", Kind: node.PropertyString,
				Default:     "text/plain; charset=utf-8",
				Description: "Content type sent with a raw body.",
				VisibleWhen: []node.VisibilityCondition{
					{Key: "sendBody", Equals: true}, {Key: "bodyType", Equals: "raw"},
				},
			},
			{
				Key: "responseFormat", Label: "Response format", Kind: node.PropertyOptions, Default: "autodetect",
				Options: []node.PropertyOption{
					{Label: "Autodetect", Value: "autodetect"},
					{Label: "JSON", Value: "json"},
					{Label: "Text", Value: "text"},
					{Label: "File", Value: "file"},
				},
				Description: "Autodetect attaches a response that is not text or JSON under the binary " +
					"property `data` when this server has binary storage configured, and decodes it as " +
					"text otherwise. File always attaches, and says so if storage is unavailable.",
			},
			{
				Key: "outputPropertyName", Label: "Binary property", Kind: node.PropertyString, Default: "data",
				Description: "Which binary property on the output item the response is attached to.",
				VisibleWhen: []node.VisibilityCondition{{Key: "responseFormat", Equals: "file"}},
			},
			{
				Key: "fullResponse", Label: "Include response headers and status", Kind: node.PropertyBoolean, Default: false,
				Description: "Off, the item is the answer itself: an object as it is, a list as one item per entry, and anything else in a field named data. On, the item has the answer in body, beside headers, statusCode and statusMessage. Header names are in lower case, and set-cookie is a list.",
			},
			{
				Key: "followRedirects", Label: "Follow redirects", Kind: node.PropertyBoolean, Default: false, Initial: true,
				Description: "Off, a 3xx response is returned to the workflow as it is, so a link that redirects gives no file. On, the request follows up to " +
					"the deployment's redirect ceiling.",
			},
			{
				Key: "neverError", Label: "Never fail on HTTP error status", Kind: node.PropertyBoolean, Default: false,
				Description: "Return 4xx and 5xx responses as items instead of failing the node.",
			},
			{
				Key: "requestTimeoutSeconds", Label: "Request timeout (seconds)", Kind: node.PropertyNumber, Default: 30,
			},
		},
		SharedSettings: settingsSince020("An empty list as the answer gives one empty item, an item that gets a file loses its fields, a body field without a value is sent as null, and a switch set to a text is off."),
		ExecutorID:     HTTPExecutorID,
		Validate:       validateHTTPConfiguration,
		ValidateNew:    checkTimeoutSeconds("requestTimeoutSeconds"),
	}
	definition.Parameters = append(append(definition.Parameters, httpPageProperties()...), httpBatchProperties()...)
	return definition
}

// validateHTTPConfiguration checks what can be known before an execution.
//
// A URL built from an expression is only knowable at run time, so the compiler
// checks the shape and the executor re-checks the resolved value against the
// SSRF policy.
func validateHTTPConfiguration(node workflow.Node) error {
	method, err := stringParameter(node.Parameters, "method")
	if err != nil {
		return err
	}
	if method != "" && !knownHTTPMethod(method) {
		return fmt.Errorf("method %q is not supported", method)
	}
	raw, err := stringParameter(node.Parameters, "url")
	if err != nil {
		return err
	}
	// Only a field the node will read: a JSON field left behind after the
	// node was switched back to key/value rows is not sent, so it cannot
	// block the workflow.
	for field, specify := range map[string]string{"jsonQuery": "specifyQuery", "jsonHeaders": "specifyHeaders"} {
		if textValue(node.Parameters[specify], HTTPSpecifyKeypair) != HTTPSpecifyJSON {
			continue
		}
		if err := validateJSONObjectLiteral(node.Parameters, field); err != nil {
			return err
		}
	}
	if err := ValidateHTTPPages(node.Parameters); err != nil {
		return err
	}
	if expression.IsExpression(node.Parameters["url"]) {
		return nil
	}
	if strings.TrimSpace(raw) == "" {
		return fmt.Errorf("url is required")
	}
	target, parseErr := url.Parse(withScheme(raw))
	if parseErr != nil {
		return fmt.Errorf("url is not a valid URL")
	}
	if scheme := strings.ToLower(target.Scheme); scheme != "http" && scheme != "https" {
		return fmt.Errorf("url must use http or https")
	}
	if target.Host == "" {
		return fmt.Errorf("url must include a host")
	}
	return nil
}

func knownHTTPMethod(method string) bool {
	switch strings.ToUpper(method) {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodHead:
		return true
	default:
		return false
	}
}

// stringParameter reads a parameter that may be a fixed string or an
// expression marker, returning the raw template for the latter.
func stringParameter(parameters map[string]any, key string) (string, error) {
	value, found := parameters[key]
	if !found || value == nil {
		return "", nil
	}
	if expression.IsExpression(value) {
		template, _ := value.(map[string]any)["value"].(string)
		return template, nil
	}
	text, ok := value.(string)
	if !ok {
		return "", fmt.Errorf("%s must be text", key)
	}
	return text, nil
}

// HTTPExecutor performs outbound requests under an SSRF policy.
type HTTPExecutor struct {
	policy safehttp.Policy
	// client follows redirects up to the policy's ceiling.
	client *http.Client
	// stopping hands the redirect response itself back to the node, which is
	// n8n's default.
	stopping *http.Client
}

// NewHTTPExecutor builds the HTTP Request executor for one policy.
//
// Two clients rather than one. n8n's HTTP Request node does not follow
// redirects unless it is asked to, and it hands the 302 itself to the workflow;
// KilasFlow followed them unconditionally, so `options.redirect.followRedirects
// = false` could not be expressed and a workflow that wanted to inspect a
// redirect never saw one. Both clients share the policy's transport, so the
// redirect hop check, the address allowlist and the credential domain scope all
// still apply on the following client.
func NewHTTPExecutor(policy safehttp.Policy) *HTTPExecutor {
	following := safehttp.NewClient(policy)
	stopping := safehttp.NewClient(policy)
	stopping.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &HTTPExecutor{policy: policy, client: following, stopping: stopping}
}

// redirectClient returns the client a node's redirect policy selects.
func (executor *HTTPExecutor) redirectClient(parameters map[string]any) *http.Client {
	if switchedOn(parameters["followRedirects"], false) {
		return executor.client
	}
	return executor.stopping
}

// Execute sends one request per incoming item and maps each response to an
// output item. Running per item is what lets a URL or body reference `$json`.
func (executor *HTTPExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	return executor.execute(ctx, ir, input, request, nil)
}

// execute is Execute with an agent's $fromAI arguments in the expression
// context. The HTTP Request tool passes them, so the author's expressions read
// the model's values as data rather than having them spliced into their
// source; the step node passes nil.
func (executor *HTTPExecutor) execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request, toolCall *toolFromAICall) (workflow.NodeOutput, error) {
	items := input["main"]
	if len(items) == 0 {
		// A trigger-less run still has to make the configured call once, with an
		// empty `$json`, or an HTTP node behind a webhook with no body would
		// silently do nothing.
		items = []workflow.Item{{JSON: map[string]any{}}}
	}

	parameters, pageSettings := apartFromPages(ir.Parameters)
	results, ends := make([]workflow.Item, 0, len(items)), make([]int, 0, len(items))
	for index, item := range items {
		scope := expressionContext(item, input, request, index)
		if toolCall != nil {
			scope.FromAIArguments = toolCall.arguments
			pinToolClock(&scope)
		}
		resolved, err := expression.Resolve(parameters, scope)
		if workflow.KeepsOldResults(ir.Settings) {
			withoutTextSwitches(resolved)
		}
		if err != nil {
			return nil, sentBefore(ir.Name, request, index, len(items), fmt.Errorf("node %q: %w", ir.Name, err))
		}
		if toolCall != nil {
			// A JSON field is parsed after it renders, so the model's values
			// are checked, and placed as data, before anything is sent.
			if err := toolCall.guardToolJSONFields(resolved, scope); err != nil {
				return nil, fmt.Errorf("node %q: %w", ir.Name, err)
			}
		} else if !workflow.KeepsOldResults(ir.Settings) {
			if err := markMissingFields(ir.Parameters, resolved, scope); err != nil {
				return nil, fmt.Errorf("node %q: %w", ir.Name, err)
			}
		}
		if err := pauseBetweenBatches(ctx, parameters, resolved, request.ItemOffset+index); err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
		if mode := textValue(resolved["pagination"], HTTPPagesOff); mode != HTTPPagesOff {
			produced, err := executor.sendPages(ctx, ir, mode, resolved, pageSettings, scope, request, item)
			if err != nil {
				return nil, err
			}
			results = append(results, produced...)
			ends = append(ends, len(results))
			continue
		}
		answer, err := executor.sendOne(ctx, ir, resolved, request, item, nil)
		if err != nil {
			return nil, sentBefore(ir.Name, request, index, len(items), err)
		}
		results = append(results, answer.items...)
		ends = append(ends, len(results))
	}
	workflow.PairMade(ir.ID, items, results, ends)
	return workflow.NodeOutput{results}, nil
}

// sentBefore names the item that failed, and says whether what the items before it asked
// for went out: running the step again sends that again.
func sentBefore(node string, request engine.Request, index, count int, err error) error {
	switch {
	case count < 2:
	case index == 0:
		err = fmt.Errorf("%w (no other item was sent)", err)
	default:
		err = fmt.Errorf("%w (the items before it were sent)", err)
	}
	return engine.AtItem(node, request, index, count, err)
}

// markMissingFields marks the body fields whose expression has no value, so that
// requestBody leaves them out. Resolve gives null for them, as for one that is null,
// and a service may take null for "empty this field".
func markMissingFields(authored, resolved map[string]any, scope expression.Context) error {
	templates := mapValue(authored["bodyFields"])
	for name, value := range mapValue(resolved["bodyFields"]) {
		if value != nil || !expression.IsExpression(templates[name]) {
			continue
		}
		scope.KeepUndefined = true
		value, err := expression.Evaluate(textValue(mapValue(templates[name])["value"], ""), scope)
		if err != nil {
			return err
		}
		if expression.IsUndefined(value) {
			mapValue(resolved["bodyFields"])[name] = value
		}
	}
	return nil
}

// expressionContext is the runtime's shared context builder, kept as a local
// name because every executor in this package calls it.
func expressionContext(item workflow.Item, input workflow.NodeInput, request engine.Request, index int) expression.Context {
	return request.ExpressionContext(item, input, index)
}

// switchText reports a switch that is on, or that holds the text "true".
func switchText(value any) bool { return textValue(value, "") == "true" }

// sendOne makes one request. page is where it stands among the pages of its item, and
// nil for a step that makes one request for each.
func (executor *HTTPExecutor) sendOne(ctx context.Context, ir workflow.IRNode, parameters map[string]any, request engine.Request, item workflow.Item, page *httpPage) (httpAnswer, error) {
	if err := refuseEmptyExpressions(ir, parameters); err != nil {
		return httpAnswer{}, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	method := strings.ToUpper(textValue(parameters["method"], http.MethodGet))
	if !knownHTTPMethod(method) {
		return httpAnswer{}, fmt.Errorf("node %q: method %q is not supported", ir.Name, method)
	}

	target, err := url.Parse(encodeURL(withScheme(textValue(parameters["url"], ""))))
	if err != nil {
		return httpAnswer{}, fmt.Errorf("node %q: url is not a valid URL", ir.Name)
	}
	if page != nil && page.next != nil {
		next := *page.next
		target = &next
	}
	if err := executor.policy.CheckURL(target); err != nil {
		return httpAnswer{}, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	address := target.String()
	page.keepUser(target)
	if switchedOn(parameters["sendQuery"], false) {
		var added []string
		safehttp.ChangeQuery(target, func(query url.Values) {
			named := maps.Clone(query)
			if textValue(parameters["specifyQuery"], HTTPSpecifyKeypair) == HTTPSpecifyJSON {
				err = applyJSONQuery(query, parameters["jsonQuery"], textValue(parameters["queryParameterArrays"], HTTPQueryArraysIndices))
			} else {
				for key, value := range mapValue(parameters["queryParameters"]) {
					query.Set(key, textValue(value, ""))
				}
			}
			if page != nil && page.next != nil {
				// What the service put into the address of its next page wins.
				maps.Copy(query, named)
			}
			for key := range query {
				if _, given := named[key]; !given {
					added = append(added, key)
				}
			}
		})
		if err != nil {
			return httpAnswer{}, fmt.Errorf("node %q: %w", ir.Name, err)
		}
		if len(added) > 0 && page.leaves(target) {
			slices.Sort(added)
			return httpAnswer{}, fmt.Errorf("node %q: %w", ir.Name, page.notSentTo(target, "the query parameters of this step",
				"If they are meant for it, add them to the address in the expression: "+strings.Join(added, ", ")))
		}
	}
	if page != nil && len(page.query) > 0 {
		safehttp.ChangeQuery(target, func(query url.Values) {
			for name, value := range page.query {
				query.Set(name, value)
			}
		})
	}
	if switchedOn(parameters["sendBody"], false) && page.leaves(target) {
		return httpAnswer{}, fmt.Errorf("node %q: %w", ir.Name, page.notSentTo(target, "the body of this step", "Get those pages with a step of their own"))
	}

	var (
		body        io.Reader
		contentType string
		multipart   *multipartBody
		binaryBody  *binaryRequestBody
	)
	switch {
	case switchedOn(parameters["sendBody"], false) && textValue(parameters["bodyType"], "json") == "multipart":
		multipart, err = newMultipartBody(parameters, item, request.Binaries)
	case switchedOn(parameters["sendBody"], false) && textValue(parameters["bodyType"], "json") == HTTPBodyBinary:
		binaryBody, err = newBinaryRequestBody(parameters, item, request.Binaries)
	default:
		body, contentType, err = requestBody(parameters)
	}
	if err != nil {
		return httpAnswer{}, fmt.Errorf("node %q: %w", ir.Name, err)
	}

	sent, err := page.sentBody(&body, contentType)
	if err != nil {
		return httpAnswer{}, fmt.Errorf("node %q: %w", ir.Name, err)
	}

	timeout := executor.policy.Timeout
	if seconds := timeoutParameter(parameters, "requestTimeoutSeconds"); seconds > 0 {
		requested := time.Duration(seconds * float64(time.Second))
		// The node may only tighten the deployment's ceiling, never raise it.
		if executor.policy.Timeout <= 0 || requested < executor.policy.Timeout {
			timeout = requested
		}
	}
	requestCtx := ctx
	if timeout > 0 {
		var cancel context.CancelFunc
		requestCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	// explain names the limit and who set it, when it is this request's own
	// timeout that ended the call and not the run's context.
	explain := func(err error) error {
		if err == nil || ctx.Err() != nil || !errors.Is(requestCtx.Err(), context.DeadlineExceeded) {
			return err
		}
		remedy := "raise Request timeout (seconds) in the node's options"
		if timeout == executor.policy.Timeout {
			remedy = "it is this deployment's outbound timeout, which a node cannot raise"
		}
		return fmt.Errorf("the request took longer than its timeout of %s (%s): %w", timeout, remedy, err)
	}

	httpRequest, err := http.NewRequestWithContext(requestCtx, method, target.String(), body)
	if err != nil {
		return httpAnswer{}, fmt.Errorf("node %q: build request: %w", ir.Name, err)
	}
	if multipart != nil {
		if err := multipart.attach(httpRequest); err != nil {
			return httpAnswer{}, fmt.Errorf("node %q: %w", ir.Name, err)
		}
		contentType = multipart.contentType()
	}
	if binaryBody != nil {
		if err := binaryBody.attach(httpRequest); err != nil {
			return httpAnswer{}, fmt.Errorf("node %q: %w", ir.Name, err)
		}
		contentType = binaryBody.mediaType
	}
	if contentType != "" {
		httpRequest.Header.Set("Content-Type", contentType)
	}
	// Headers are written after the body's own Content-Type, so one the author
	// set wins over the type the body declared.
	if switchedOn(parameters["sendHeaders"], false) {
		if textValue(parameters["specifyHeaders"], HTTPSpecifyKeypair) == HTTPSpecifyJSON {
			if err := applyJSONHeaders(httpRequest.Header, parameters["jsonHeaders"]); err != nil {
				return httpAnswer{}, fmt.Errorf("node %q: %w", ir.Name, err)
			}
		} else {
			for key, value := range mapValue(parameters["headers"]) {
				httpRequest.Header.Set(key, textValue(value, ""))
			}
		}
	}
	if page.leaves(target) {
		maps.DeleteFunc(httpRequest.Header, func(name string, _ []string) bool { return !slices.Contains(httpPlainHeaders, name) })
	}
	if page != nil {
		for name, value := range page.headers {
			httpRequest.Header.Set(name, value)
		}
		// Before the credential is on it, so that no expression reads one.
		page.sent(address, httpRequest, sent)
	}
	if err := authenticateHTTPRequest(requestCtx, ir, parameters, request, httpRequest); err != nil {
		return httpAnswer{}, err
	}
	if err := page.keepsCredential(httpRequest); err != nil {
		return httpAnswer{}, fmt.Errorf("node %q: %w", ir.Name, err)
	}

	if host := httpRequest.Header.Get("Host"); host != "" && !workflow.KeepsOldResults(ir.Settings) {
		// net/http leaves it out, and another site than the one meant may answer.
		if named, err := url.Parse("//" + host); err != nil || !strings.EqualFold(named.Hostname(), httpRequest.URL.Hostname()) {
			return httpAnswer{}, fmt.Errorf("node %q: the header Host is %q and the URL's host %q: a request always names the host of its URL, so put %q there or remove the header", ir.Name, host, httpRequest.URL.Host, host)
		}
	}
	if accepted := httpRequest.Header.Get("Accept-Encoding"); accepted != "" && !strings.EqualFold(accepted, "identity") &&
		(textValue(parameters["responseFormat"], "") != "file" || !workflow.KeepsOldResults(ir.Settings)) {
		// A header copied from a browser. The transport asks for gzip by itself, and
		// unpacks the answer only if it did the asking.
		httpRequest.Header.Del("Accept-Encoding")
	}

	response, err := awaiting.Do(executor.redirectClient(parameters), httpRequest)
	if err != nil {
		// The transport error prints the URL, and an httpQueryAuth credential
		// was just written into its query: only the scheme and host go on.
		return httpAnswer{}, fmt.Errorf("node %q: %w", ir.Name, explain(safehttp.RedactError(err)))
	}
	defer response.Body.Close()

	answer := httpAnswer{status: response.StatusCode}
	if page != nil {
		answer.from = response.Request.URL
		if slices.Contains(page.doneCodes, response.StatusCode) {
			answer.done = true
			return answer, nil
		}
		if answer.redirects() && !switchedOn(parameters["neverError"], false) && !switchedOn(parameters["fullResponse"], false) {
			return httpAnswer{}, fmt.Errorf("node %q: %w", ir.Name, page.notFollowed(response.StatusCode, switchedOn(parameters["followRedirects"], false)))
		}
	}

	format := textValue(parameters["responseFormat"], "autodetect")
	responseType := response.Header.Get("Content-Type")
	failed := !switchedOn(parameters["neverError"], false) && response.StatusCode >= 400
	if !failed && storesAFile(format, responseType, request.Binaries != nil) {
		if page == nil {
			answer.items, err = executor.storeFile(ctx, ir, request, parameters, target, response, item)
			return answer, explain(err)
		}
		answer.response = responseEnvelope(ir, response, nil, "")
		file, err := newHTTPPageFile(response)
		if err != nil {
			return httpAnswer{}, fmt.Errorf("node %q: %w", ir.Name, explain(safehttp.RedactError(err)))
		}
		if answer.empty = file.empty; answer.endsPages(page) {
			return answer, nil
		}
		answer.items, err = executor.storeFile(ctx, ir, request, parameters, target, response, item)
		answer.sum = file.sum(response.StatusCode)
		return answer, explain(err)
	}

	contents, truncated, err := executor.policy.ReadResponse(response)
	if err != nil {
		return httpAnswer{}, fmt.Errorf("node %q: read response: %w", ir.Name, explain(err))
	}
	contents = inUTF8(contents, responseType)
	if failed {
		// The body read above is what the service said went wrong, so the
		// error carries it, with the request it answered.
		return httpAnswer{}, newHTTPStatusError(ir.Name, method, target, response, contents, truncated)
	}
	// Half an answer that reports success is worse than a failure naming the
	// bound: a list no longer parses, a page ends in the middle, a PDF does
	// not open.
	if truncated {
		return httpAnswer{}, fmt.Errorf("node %q: %w", ir.Name, executor.policy.TooLarge("the response"))
	}

	if err := runmemory.Gather(ctx, unpackedBody(contents, format, responseType)); err != nil {
		return httpAnswer{}, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	decoded := decodeBody(contents, format, responseType)
	if page != nil {
		answer.response = responseEnvelope(ir, response, nil, "")
		answer.response["body"] = decoded
		answer.empty = nothingIn(contents, decoded)
		answer.sum = sumOfAnswer(response.StatusCode, contents)
	}
	answer.items = decodeItems(ir, response, contents, decoded, parameters)
	return answer, nil
}

// storeFile stores the answer as it arrives, so a large file is never in memory.
// The file joins what the item has.
func (executor *HTTPExecutor) storeFile(ctx context.Context, ir workflow.IRNode, request engine.Request, parameters map[string]any, target *url.URL, response *http.Response, item workflow.Item) ([]workflow.Item, error) {
	if request.Binaries == nil {
		// The shared error names the setting and its environment variable,
		// because the node that needed storage is rarely where the mistake was
		// made — the root was set wrong at boot.
		return nil, fmt.Errorf("node %q: %w", ir.Name, binary.ErrNotConfigured)
	}
	fileName := responseFileName(response, target)
	file := executor.policy.File(response.Body, "the response")
	media, body := binary.Identify(mediaType(response.Header.Get("Content-Type")), fileName, file)
	reference, err := request.Binaries.Put(fileName, media, body)
	if file.Err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, file.Err)
	}
	if err != nil {
		return nil, fmt.Errorf("node %q: store response: %w", ir.Name, err)
	}
	awaiting.Got(ctx, -reference.Size)
	// The payload itself never enters the item, the execution record or a log
	// line — only the reference does.
	if item.JSON == nil || ir.Type == HTTPToolNodeType || workflow.KeepsOldResults(ir.Settings) {
		// An agent's tool has the model's own arguments for an item.
		item = workflow.Item{JSON: map[string]any{}}
	}
	stored := workflow.Item{
		JSON:   item.JSON,
		Binary: workflow.WithFile(item.Binary, textValue(parameters["outputPropertyName"], "data"), reference),
	}
	if switchedOn(parameters["fullResponse"], false) {
		// n8n keeps the envelope beside the file when both were asked for, so
		// a workflow reading `$json.statusCode` still resolves. The payload is
		// deliberately absent from it: a stored file's bytes never enter the
		// item, and n8n leaves `body` out of this shape for the same reason.
		stored.JSON = responseEnvelope(ir, response, nil, "")
	}
	return []workflow.Item{stored}, nil
}

// authenticateHTTPRequest signs the request with the credential the node's
// authentication mode selects. Every branch ends in the engine's credential
// seam, so the credential's type, its owner and its allowed hosts are checked
// before its secret touches the request, whichever mode chose it.
func authenticateHTTPRequest(ctx context.Context, ir workflow.IRNode, parameters map[string]any, request engine.Request, httpRequest *http.Request) error {
	switch mode := strings.TrimSpace(textValue(parameters["authentication"], "")); mode {
	case HTTPAuthNone:
		return nil
	case HTTPAuthPredefined:
		credentialType := strings.TrimSpace(textValue(parameters["nodeCredentialType"], ""))
		if credentialType == "" {
			return fmt.Errorf("node %q: authentication is a predefined credential type, but no credential type is chosen", ir.Name)
		}
		if !HTTPSignable(credentialType) {
			return fmt.Errorf("node %q: credential type %s cannot sign an HTTP request on this server: create the credential from a type it has, or use a generic credential type", ir.Name, credentialType)
		}
		return request.AuthenticateAs(ctx, ir, credentialType, httpRequest)
	case "", HTTPAuthGeneric:
		if credentialType := strings.TrimSpace(textValue(parameters["genericAuthType"], "")); credentialType != "" {
			if !isHTTPGenericAuthType(credentialType) {
				return fmt.Errorf("node %q: generic auth type %s is not supported; use one of %s", ir.Name, credentialType, strings.Join(httpGenericAuthTypes, ", "))
			}
			return request.AuthenticateAs(ctx, ir, credentialType, httpRequest)
		}
		// No type chosen: the first attached credential, as a node saved
		// before the mode existed has always been signed.
		return request.Authenticate(ctx, ir, httpRequest)
	default:
		return fmt.Errorf("node %q: authentication %q is not supported", ir.Name, mode)
	}
}

// httpErrorBodyLimit bounds how much of a failed response's body its error
// carries. The error travels into the run's own error, its trace row, a log
// line and every error item, so an HTML error page or a dump is cut here
// rather than carried whole; a kilobyte holds any API's error object.
const httpErrorBodyLimit = 1024

// HTTPStatusError is a response the node failed on because of its status: a
// 4xx or a 5xx while Never Fail is off.
//
// It names what n8n's NodeApiError names — the status, the request and what
// the service answered — because `request failed with status 500` alone left
// the user unable to tell which call failed or why. The URL is the scheme and
// host alone, as a transport error's is (safehttp.RedactURL): the path and the
// query are where a secret sits, and httpQueryAuth has just written one into
// the query.
type HTTPStatusError struct {
	// Node is the failing node's name, which the run's error starts with.
	Node       string
	StatusCode int
	Method     string
	URL        string
	// Body is the response body as text, cut to httpErrorBodyLimit.
	Body string
	// Truncated says the body was cut, here or by the policy's size bound.
	Truncated bool
}

func newHTTPStatusError(node, method string, target *url.URL, response *http.Response, contents []byte, truncated bool) *HTTPStatusError {
	body := strings.ToValidUTF8(strings.TrimSpace(string(contents)), "�")
	if len(body) > httpErrorBodyLimit {
		// Cutting at a byte count can split a rune; the partial one is dropped.
		body = strings.ToValidUTF8(body[:httpErrorBodyLimit], "")
		truncated = true
	}
	return &HTTPStatusError{
		Node: node, StatusCode: response.StatusCode, Method: method,
		URL: safehttp.RedactURL(target.String()), Body: body, Truncated: truncated,
	}
}

func (err *HTTPStatusError) Error() string {
	text := fmt.Sprintf("node %q: request failed with status %d (%s %s)", err.Node, err.StatusCode, err.Method, err.URL)
	if err.Body != "" {
		text += ": " + err.Body
		if err.Truncated {
			text += "…"
		}
	}
	return text
}

// description is n8n's NodeApiError description: the status and the body.
func (err *HTTPStatusError) description() string {
	if err.Body == "" {
		return fmt.Sprintf("%d - %s", err.StatusCode, http.StatusText(err.StatusCode))
	}
	return fmt.Sprintf("%d - %s", err.StatusCode, err.Body)
}

// ItemErrorFields is what an error item carries beside the message and the
// node's name. `httpCode` is text, as n8n's NodeApiError writes it, and is
// what an imported flow branches on for a 404 or a 429.
func (err *HTTPStatusError) ItemErrorFields() map[string]any {
	fields := map[string]any{
		"httpCode":    strconv.Itoa(err.StatusCode),
		"description": err.description(),
		"method":      err.Method,
		"url":         err.URL,
		"body":        err.Body,
	}
	if err.Truncated {
		fields["truncated"] = true
	}
	return fields
}

// decodeItems turns one response body, decoded in body, into the items n8n would produce.
//
// n8n's default output is the parsed body itself, not an envelope around it: an
// object becomes the item, a top-level array becomes one item per element, any
// other body lands under `data`, and an empty body yields `{}`. KilasFlow used
// to wrap every response in {body, headers, statusCode, truncated}, so every
// `$json.<field>` downstream of an imported HTTP Request resolved to nothing —
// 199 nodes across the template corpus.
//
// fullResponse asks for the envelope instead, and then the shape is exactly
// n8n's: {body, headers, statusCode, statusMessage} with lower-case header
// names.
func decodeItems(ir workflow.IRNode, response *http.Response, contents []byte, body any, parameters map[string]any) []workflow.Item {
	if switchedOn(parameters["fullResponse"], false) {
		// The envelope carries the body as it was decoded, not as the text it
		// arrived as: n8n keeps the parsed object under `body`, and
		// `$json.body.<field>` is how an imported workflow reads a response.
		// Stringifying it here broke exactly that expression.
		return []workflow.Item{{JSON: responseEnvelope(ir, response, body, textValue(parameters["outputPropertyName"], "data"))}}
	}
	if len(bytes.TrimSpace(contents)) == 0 {
		// A 204, a HEAD response, or an empty body: n8n answers with an empty
		// object rather than `{data: ""}`, so a downstream node reading a
		// field it expected to be absent behaves the same on both platforms.
		return []workflow.Item{{JSON: map[string]any{}}}
	}

	switch typed := body.(type) {
	case map[string]any:
		return []workflow.Item{{JSON: typed}}
	case []any:
		items := make([]workflow.Item, 0, len(typed))
		for _, entry := range typed {
			if object, ok := entry.(map[string]any); ok {
				items = append(items, workflow.Item{JSON: object})
				continue
			}
			// An array element that is not an object cannot be an item, so it
			// is carried under `data` — the same key n8n uses for a body that
			// is not an object — rather than dropped.
			items = append(items, workflow.Item{JSON: map[string]any{"data": entry}})
		}
		if len(items) == 0 {
			return nothingFound(ir, workflow.Item{})
		}
		return items
	case nil:
		return []workflow.Item{{JSON: map[string]any{}}}
	default:
		return []workflow.Item{{JSON: map[string]any{"data": typed}}}
	}
}

// responseEnvelope builds n8n's full-response shape.
//
// Header names are lower-cased, which is what n8n's item carries and what an
// expression like `$json.headers['content-type']` is written against. The
// status message is added because n8n's envelope has one and an imported node
// reading it would otherwise resolve to nothing.
//
// The body keeps the type it was decoded with. A JSON response stays the parsed
// object under `body`, so `$json.body.<field>` — the expression an imported
// workflow is written with — resolves. A body read as text goes under the
// node's output property name (default `data`) instead, which is where n8n puts
// it, and a nil body — a stored file, whose bytes live in the binary reference
// beside the envelope — leaves the key out entirely, as n8n does.
func responseEnvelope(ir workflow.IRNode, response *http.Response, body any, outputPropertyName string) map[string]any {
	envelope := map[string]any{
		"headers":       lowerCaseHeaders(response, workflow.KeepsOldResults(ir.Settings)),
		"statusCode":    float64(response.StatusCode),
		"statusMessage": http.StatusText(response.StatusCode),
	}
	switch typed := body.(type) {
	case nil:
	case string:
		if outputPropertyName == "" {
			outputPropertyName = "data"
		}
		envelope[outputPropertyName] = typed
	default:
		envelope["body"] = typed
	}
	return envelope
}

// lowerCaseHeaders is n8n's header map: every name in lower case, so an
// expression written against n8n (`$json.headers['content-type']`) resolves.
// Set-Cookie is a list, however many cookies there are, and any other header sent
// several times is one text, as Node.js gives both. Up to 0.1.0 it was the first alone.
func lowerCaseHeaders(response *http.Response, firstAlone bool) map[string]any {
	headers := make(map[string]any, len(response.Header))
	for key, values := range response.Header {
		switch {
		case len(values) == 0:
		case firstAlone:
			headers[strings.ToLower(key)] = values[0]
		case key == "Set-Cookie":
			cookies := make([]any, len(values))
			for index, cookie := range values {
				cookies[index] = cookie
			}
			headers["set-cookie"] = cookies
		default:
			headers[strings.ToLower(key)] = strings.Join(values, ", ")
		}
	}
	return headers
}

// storesAFile decides whether a response is attached instead of decoded.
//
// `file` is a request, and one that cannot be honoured is an error the caller
// should see — a node asked for a file and got a string is a silent wrong
// answer. `autodetect` is a preference: it diverts a non-text response only
// when there is somewhere to divert it to, and otherwise decodes it exactly as
// it did before. Binary storage is off by default, so the alternative would be
// every non-text response on every unconfigured server failing at once.
func storesAFile(format, contentType string, configured bool) bool {
	if format == "file" {
		return true
	}
	if format != "autodetect" || isTextual(contentType) {
		return false
	}
	return configured
}

// isTextual reports whether a content type is meant to be read as text.
//
// An absent content type is treated as text: that is what an ordinary API that
// forgot the header sends, and turning every unlabelled response into a file
// would be a worse default than the one it replaces.
func isTextual(contentType string) bool {
	media := strings.ToLower(mediaType(contentType))
	if media == "" {
		return true
	}
	if strings.HasPrefix(media, "text/") {
		return true
	}
	switch media {
	case "application/json", "application/xml", "application/xhtml+xml",
		"application/javascript", "application/x-www-form-urlencoded",
		"application/ld+json", "application/problem+json",
		"application/ndjson", "application/x-ndjson",
		"application/yaml", "application/x-yaml",
		"application/graphql", "application/sql":
		return true
	}
	// Structured suffixes: application/vnd.api+json and friends are text.
	return strings.HasSuffix(media, "+json") || strings.HasSuffix(media, "+xml")
}

// mediaType strips parameters from a Content-Type header.
func mediaType(contentType string) string {
	media, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return strings.TrimSpace(strings.Split(contentType, ";")[0])
	}
	return media
}

// responseFileName names the stored payload, preferring what the server said.
//
// The name is metadata — the payload is keyed by a generated ID, never by this
// — but it is shown to a person and may be handed to another node, so a remote
// server does not get to put a path in it.
func responseFileName(response *http.Response, target *url.URL) string {
	if disposition := response.Header.Get("Content-Disposition"); disposition != "" {
		if name := plainFileName(dispositionFileName(disposition)); name != "" {
			return name
		}
	}
	if target != nil {
		if name := plainFileName(target.Path); name != "" {
			return name
		}
	}
	return "data"
}

// dispositionFileName is the file name in a Content-Disposition header. Many servers
// write one with spaces or accents without the quotes it needs, or in Latin-1: a browser
// reads the first up to the next semicolon, and so does this.
func dispositionFileName(disposition string) string {
	_, parameters, err := mime.ParseMediaType(disposition)
	name := parameters["filename"]
	if err != nil {
		for _, parameter := range strings.Split(disposition, ";") {
			if key, value, _ := strings.Cut(parameter, "="); strings.EqualFold(strings.TrimSpace(key), "filename") {
				name = strings.Trim(strings.TrimSpace(value), `"'`)
				break
			}
		}
	}
	if !utf8.ValidString(name) {
		if decoded, err := charmap.Windows1252.NewDecoder().String(name); err == nil {
			name = decoded
		}
	}
	return name
}

// plainFileName reduces a candidate to a single path-free segment, or nothing.
//
// Both separators are cut, not just this platform's: the header comes off the
// wire, so a Windows-shaped path is exactly as likely as a POSIX one and
// `filepath.Base` would keep it whole on a Linux server.
func plainFileName(candidate string) string {
	name := strings.TrimSpace(candidate)
	if index := strings.LastIndexAny(name, `/\`); index >= 0 {
		name = name[index+1:]
	}
	if name == "." || name == ".." {
		return ""
	}
	return name
}

func requestBody(parameters map[string]any) (io.Reader, string, error) {
	if !switchedOn(parameters["sendBody"], false) {
		return nil, "", nil
	}
	kind := textValue(parameters["bodyType"], "json")
	// Fields are encoded *after* the per-item expression pass, which is the
	// whole point of holding them as a map: `{{ $json.id }}` reaches this
	// function as the item's id, and the wire sees the value rather than the
	// template that produced it.
	fields, present := objectValue(parameters["bodyFields"])
	if _, written := parameters["body"]; kind == "raw" && written {
		// Rows left from when the body was JSON are not on show for raw text,
		// and must not go out in its place, also not for an item whose text
		// is empty. Only a step with no text at all is read by its rows.
		present = false
	}
	if present && len(fields) > 0 {
		switch kind {
		case "form":
			form := url.Values{}
			for key, value := range fields {
				if !expression.IsUndefined(value) {
					form.Set(key, textValue(value, ""))
				}
			}
			return strings.NewReader(form.Encode()), "application/x-www-form-urlencoded", nil
		default:
			fields = maps.Clone(fields)
			maps.DeleteFunc(fields, func(_ string, value any) bool { return expression.IsUndefined(value) })
			encoded, err := json.Marshal(fields)
			if err != nil {
				return nil, "", fmt.Errorf("body fields are not encodable as JSON")
			}
			return strings.NewReader(string(encoded)), "application/json", nil
		}
	}
	raw := textValue(parameters["body"], "")
	switch kind {
	case "json":
		if strings.TrimSpace(raw) == "" {
			return nil, "application/json", nil
		}
		if !json.Valid([]byte(raw)) {
			return nil, "", fmt.Errorf("body is not valid JSON")
		}
		return strings.NewReader(raw), "application/json", nil
	case "form":
		fields := map[string]any{}
		if strings.TrimSpace(raw) != "" {
			if !json.Valid([]byte(raw)) {
				return nil, "", fmt.Errorf("form body must be a JSON object of fields")
			}
			decoder := json.NewDecoder(strings.NewReader(raw))
			decoder.UseNumber()
			if err := decoder.Decode(&fields); err != nil {
				return nil, "", fmt.Errorf("form body must be a JSON object of fields")
			}
		}
		form := url.Values{}
		for key, value := range fields {
			if number, isNumber := value.(json.Number); isNumber {
				if float, err := number.Float64(); err == nil && math.Abs(float) < 1<<53 {
					value = float
				}
				// A longer one is an ID, which a float would round.
			}
			form.Set(key, textValue(value, ""))
		}
		return strings.NewReader(form.Encode()), "application/x-www-form-urlencoded", nil
	default:
		return strings.NewReader(raw), textValue(parameters["rawContentType"], "text/plain; charset=utf-8"), nil
	}
}

// encodeURL escapes the characters an interpolated value may have introduced.
//
// An expression is resolved into the URL *after* the template was written, so
// `{{ $json.x }}` holding "hello world" put a raw space on the request line and
// the upstream answered 400 — n8n's HTTP client percent-encodes instead. The
// path needs nothing here: net/url re-escapes it on the way out. The query is
// carried verbatim by net/url, so it is the part that has to be fixed.
//
// Existing escapes are left alone, so a URL that already carries `%20` is not
// encoded twice into `%2520`.
func encodeURL(raw string) string {
	target, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	target.RawQuery = escapeKeepingEscapes(target.RawQuery)
	return target.String()
}

// withScheme is an address as people type and paste it, example.com/data or
// with spaces around it, as one a request can be sent to. It gets https://, and
// http:// where the host is this computer or a bare IP address, which seldom
// have a certificate. Anything that does not begin with a host stays as it is,
// for the check that follows to name.
func withScheme(raw string) string {
	raw = strings.TrimSpace(raw)
	if strings.Contains(raw, "://") && !strings.ContainsAny(raw[:strings.Index(raw, "://")], "/?#") {
		return raw
	}
	rest := strings.TrimPrefix(raw, "//")
	host := rest[:len(rest)-len(strings.TrimLeftFunc(rest, func(letter rune) bool { return !strings.ContainsRune("/?#", letter) }))]
	name := host
	if at, port, err := net.SplitHostPort(host); err == nil {
		if _, err := strconv.Atoi(port); err != nil {
			return raw
		}
		name = at
	}
	switch {
	case name == "localhost" || net.ParseIP(strings.Trim(name, "[]")) != nil:
		return "http://" + rest
	case strings.Contains(strings.Trim(name, "."), ".") && !strings.ContainsAny(name, " @:\\{}"):
		return "https://" + rest
	}
	return raw
}

// escapeKeepingEscapes percent-encodes the bytes a URL component may not carry,
// leaving an existing `%XX` sequence as it is.
func escapeKeepingEscapes(value string) string {
	var builder strings.Builder
	builder.Grow(len(value))
	for index := 0; index < len(value); {
		letter := value[index]
		if letter == '%' && index+3 <= len(value) && isHexPair(value[index+1:]) {
			builder.WriteString(value[index : index+3])
			index += 3
			continue
		}
		if allowedInQuery(letter) {
			builder.WriteByte(letter)
			index++
			continue
		}
		// Percent-encoded rather than QueryEscape, which writes a space as `+`:
		// valid in a query but not in a path, and not what an upstream API that
		// compares its own input expects to see.
		builder.WriteString(fmt.Sprintf("%%%02X", letter))
		index++
	}
	return builder.String()
}

// isHexPair reports whether a string starts with two hex digits.
func isHexPair(value string) bool {
	if len(value) < 2 {
		return false
	}
	return isHexDigit(value[0]) && isHexDigit(value[1])
}

func isHexDigit(letter byte) bool {
	switch {
	case letter >= '0' && letter <= '9':
		return true
	case letter >= 'a' && letter <= 'f':
		return true
	case letter >= 'A' && letter <= 'F':
		return true
	default:
		return false
	}
}

// allowedInQuery is the set of bytes that may stay as they are in a query.
//
// Deliberately conservative: everything else is escaped, which is always valid
// in a URL, while leaving a stray space or a quote in place is not.
func allowedInQuery(letter byte) bool {
	switch {
	case letter >= 'a' && letter <= 'z', letter >= 'A' && letter <= 'Z', letter >= '0' && letter <= '9':
		return true
	}
	switch letter {
	case '-', '_', '.', '~', '!', '$', '&', '(', ')', '*', '+', ',', ';', '=', ':', '@', '/', '?', '[', ']', '\'':
		return true
	default:
		return false
	}
}

func readsJSON(format, contentType string) bool {
	return format == "json" || (format == "autodetect" && strings.Contains(strings.ToLower(contentType), "json"))
}

// unpackedBody is about what decodeBody makes of a body beside its text.
func unpackedBody(contents []byte, format, contentType string) int64 {
	if !readsJSON(format, contentType) {
		return 0
	}
	return runmemory.Unpacked(contents)
}

func decodeBody(contents []byte, format, contentType string) any {
	if readsJSON(format, contentType) {
		// An empty body is an empty object, which is what n8n's envelope
		// carries under `body` for a 204 or a HEAD response: `$json.body` then
		// answers an object a workflow can index rather than a string. The
		// default output path never sees this value — it answers an empty body
		// with `{}` before reading the body at all.
		// A server that writes its JSON as a file may put a byte order mark
		// before it, which is not part of it.
		text := bytes.TrimSpace(bytes.TrimPrefix(contents, []byte("\xef\xbb\xbf")))
		if len(text) == 0 {
			return map[string]any{}
		}
		if decoded, err := plainjson.Unmarshal(text); err == nil {
			return decoded
		}
		// An upstream that mislabels its content type should not fail the node;
		// the raw text is still the honest answer.
	}
	return string(contents)
}

// inUTF8 is a text answer in UTF-8, whatever character set it came in. One that is UTF-8
// already stays as it is, also where the header says otherwise: many a server says
// ISO-8859-1 of everything it sends.
func inUTF8(contents []byte, contentType string) []byte {
	_, parameters, _ := mime.ParseMediaType(contentType)
	label := strings.ToLower(parameters["charset"])
	marked := bytes.HasPrefix(contents, []byte("\xff\xfe")) || bytes.HasPrefix(contents, []byte("\xfe\xff"))
	if !isTextual(contentType) || utf8.Valid(contents) && !strings.HasPrefix(label, "utf-16") {
		return contents
	}
	if marked || label == "" && mediaType(contentType) == "text/html" {
		_, label, _ = charset.DetermineEncoding(contents, contentType)
	}
	if label == "" || label == "utf-8" {
		return contents
	}
	reader, err := mailCharsetReader(label, bytes.NewReader(contents))
	if err != nil {
		return contents
	}
	text, err := io.ReadAll(reader)
	if err != nil {
		return contents
	}
	return bytes.TrimPrefix(text, []byte("\ufeff"))
}

func textValue(value any, fallback string) string {
	switch typed := value.(type) {
	case nil:
		return fallback
	case string:
		if typed == "" {
			return fallback
		}
		return typed
	case bool:
		return strconv.FormatBool(typed)
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	default:
		// A date, such as {{ $now }}. As JSON it would carry quotes into the
		// text.
		if at, ok := expression.DateOf(typed); ok {
			return expression.DateText(at)
		}
		encoded, err := jsonText(typed)
		if err != nil {
			return fallback
		}
		return encoded
	}
}

func boolValue(value any) bool {
	typed, _ := value.(bool)
	return typed
}

// withoutTextSwitches switches off what a text switches on: up to 0.1.0 a switch that
// held one counted as off.
func withoutTextSwitches(parameters map[string]any) {
	for _, key := range []string{"sendQuery", "sendHeaders", "sendBody", "fullResponse", "neverError", "followRedirects"} {
		if _, isText := parameters[key].(string); isText {
			delete(parameters, key)
		}
	}
}

// switchedOn is whether a switch is on. The text "true" or "false", as an agent or a
// form writes one, counts as what it says; anything else leaves the switch at what it is
// when nobody set it.
func switchedOn(value any, unset bool) bool {
	switch typed := value.(type) {
	case bool:
		return typed
	case string:
		if on := strings.EqualFold(strings.TrimSpace(typed), "true"); on || strings.EqualFold(strings.TrimSpace(typed), "false") {
			return on
		}
	}
	return unset
}

// numberValue is value as a number, and 0 for what is none.
func numberValue(value any) float64 {
	number, _ := numberIn(value)
	return number
}

// numberIn is value as a number, and whether it is one. A number written as text, as one
// out of a form, a query or a CSV file is, counts as that number: read as none, "3" made
// a pause of three minutes one of zero.
//
// Text two people would read as two numbers is none. "1.500" is one and a half here and
// fifteen hundred there, and "3,5" is no number to a computer. Nor is what only Go
// writes, such as "1_000".
func numberIn(value any) (float64, bool) {
	switch typed := value.(type) {
	case float64:
		return typed, true
	case int:
		return float64(typed), true
	case int64:
		return float64(typed), true
	case json.Number:
		parsed, err := typed.Float64()
		if err != nil {
			return 0, false
		}
		return parsed, true
	case string:
		text := strings.TrimSpace(typed)
		parsed, err := strconv.ParseFloat(text, 64)
		if err != nil || strings.ContainsAny(text, "_xX") || math.IsNaN(parsed) || math.IsInf(parsed, 0) || thousandsOrNot.MatchString(text) {
			return 0, false
		}
		return parsed, true
	default:
		return 0, false
	}
}

// notANumber says that a setting holds what is no number, and why when it looks like one:
// "1.500" is how a numeric column and toFixed(3) write one and a half.
func notANumber(label, wanted string, value any) error {
	if text, isText := value.(string); isText && thousandsOrNot.MatchString(strings.TrimSpace(text)) {
		return fmt.Errorf("%q is %s, which can be %s or %s: write {{ Number(…) }} around it for the first", label, shownValue(value),
			strings.TrimRight(strings.TrimRight(strings.TrimSpace(text), "0"), "."), strings.Replace(strings.TrimSpace(text), ".", "", 1))
	}
	return fmt.Errorf("%q must be %s, not %s", label, wanted, shownValue(value))
}

// thousandsOrNot matches a point that separates thousands to some and decimals to others.
var thousandsOrNot = regexp.MustCompile(`^[+-]?[1-9][0-9]{0,2}\.[0-9]{3}$`)

func mapValue(value any) map[string]any {
	typed, _ := value.(map[string]any)
	return typed
}

// objectValue distinguishes an absent object from an empty one.
//
// `mapValue` cannot: a parameter that is not a map and a parameter that is an
// empty map both read as nil, and "no fields were configured" has to fall back
// to the Body field while "two fields were configured" must not.
func objectValue(value any) (map[string]any, bool) {
	typed, ok := value.(map[string]any)
	return typed, ok
}
