// Package endpointdocs describes a workspace's API endpoints as one OpenAPI
// 3.1 document: every path and method an active workflow answers, its
// parameters, the request schemas it enforces, how callers authenticate and
// the answers the pipeline gives before a run (400, 401, 403, 429).
//
// The document is built from the same bindings the router matches, so it
// describes exactly what is live. A schema the endpoint enforces is published
// as written: the subset internal/apischema accepts is valid OpenAPI 3.1.
package endpointdocs

import (
	"fmt"
	"hash/fnv"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/kilaslab/kilas-flow/internal/apiroute"
	"github.com/kilaslab/kilas-flow/internal/apischema"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Authentication modes an API Endpoint node takes. They mirror the node's
// option values; this package does not import the node catalogue.
const (
	authNone   = "none"
	authBasic  = "basicAuth"
	authHeader = "headerAuth"
	authJWT    = "jwtAuth"
	authHMAC   = "hmacAuth"
	authAPIKey = "apiKey"
)

// Options shape a document.
type Options struct {
	// Title is the document's title, such as "Acme API".
	Title string
	// Server is where the endpoints are served, relative to the instance
	// (/endpoints/<handle>) or absolute.
	Server string
	// Internal adds what only the workspace should see: each operation's
	// workflow and node, and the endpoints limited to an address allow-list.
	// A published document leaves all of it out, and strips the schema
	// keywords meant for the schema's maintainers ($comment, $id).
	Internal bool
}

// Build describes the endpoints among bindings. Bindings that are not
// endpoints, or whose pattern no longer parses, are left out, and so, unless
// Internal, are endpoints limited to an address allow-list: an owner who
// restricted who may call one has not chosen to tell everyone it exists.
func Build(options Options, bindings []repository.WebhookBinding) map[string]any {
	title := strings.TrimSpace(options.Title)
	if title == "" {
		title = "API"
	}
	paths := map[string]map[string]any{}
	schemes := map[string]any{}
	validation := false
	// The router matches /v1/users/:id and /v1/users/:userId as one route,
	// and OpenAPI forbids two path templates that differ only in parameter
	// names, so every method of one route is filed under the first method's
	// spelling and its path parameters renamed to match, by position.
	spelling := map[string]apiroute.Pattern{}

	ordered := append([]repository.WebhookBinding(nil), bindings...)
	sort.SliceStable(ordered, func(i, j int) bool {
		left, right := ordered[i], ordered[j]
		if left.Endpoint == nil || right.Endpoint == nil {
			return left.Endpoint != nil
		}
		if left.Endpoint.Pattern != right.Endpoint.Pattern {
			return left.Endpoint.Pattern < right.Endpoint.Pattern
		}
		return methodRank(left.Method) < methodRank(right.Method)
	})
	var operations []map[string]any
	for _, binding := range ordered {
		if binding.Endpoint == nil {
			continue
		}
		if !options.Internal && addressRestricted(binding) {
			continue
		}
		pattern, err := apiroute.ParseDisplay(binding.Endpoint.Version, binding.Endpoint.Pattern)
		if err != nil {
			continue
		}
		route, seen := spelling[pattern.Key]
		if !seen {
			spelling[pattern.Key] = pattern
			route = pattern
		}
		operation, checks := describe(binding, pattern, route.Params(), schemes, options.Internal)
		validation = validation || checks
		path := openAPIPath(route.Display)
		if paths[path] == nil {
			paths[path] = map[string]any{}
		}
		paths[path][strings.ToLower(binding.Method)] = operation
		operations = append(operations, operation)
	}
	assignOperationIDs(operations)

	components := map[string]any{"schemas": map[string]any{"Problem": problemSchema()}}
	if validation {
		components["schemas"].(map[string]any)["ValidationProblem"] = validationProblemSchema()
	}
	if len(schemes) > 0 {
		components["securitySchemes"] = schemes
	}
	pathsDocument := make(map[string]any, len(paths))
	for path, item := range paths {
		pathsDocument[path] = item
	}
	document := map[string]any{
		"openapi": "3.1.0",
		"info": map[string]any{
			"title":   title,
			"version": "1",
			"description": "Every endpoint this workspace's active workflows answer. Each request runs a workflow; " +
				"requests that fail authentication, the rate limit or the request schema are answered before a run exists.",
		},
		"paths":      pathsDocument,
		"components": components,
	}
	if options.Server != "" {
		document["servers"] = []any{map[string]any{"url": options.Server}}
	}
	return document
}

// describe is one endpoint's operation, its path parameters named names (the
// route's first spelling). checks reports whether it enforces a request
// schema, so the validation problem is declared once.
func describe(binding repository.WebhookBinding, pattern apiroute.Pattern, names []string, schemes map[string]any, internal bool) (map[string]any, bool) {
	options, _ := binding.Parameters["options"].(map[string]any)
	summary, _ := binding.Parameters["summary"].(string)
	summary = strings.TrimSpace(summary)
	if summary == "" {
		summary = binding.Method + " " + pattern.Display
	}
	operation := map[string]any{
		"operationId": baseOperationID(binding.Method, pattern),
		"x-route":     binding.Method + " " + pattern.Key,
		"summary":     summary,
		"tags":        []any{tag(pattern)},
	}
	if internal {
		operation["x-kilasflow-workflow"] = map[string]any{"workflowId": binding.WorkflowID, "nodeId": binding.NodeID}
	}

	var parameters []any
	paramsDocument, paramsSchema := schemaOf(options, "paramsSchema", internal)
	for index, name := range pattern.Params() {
		schema := map[string]any{"type": "string"}
		if declared := propertyOf(paramsDocument, paramsSchema, name); len(declared) > 0 {
			schema = declared
		}
		published := name
		if index < len(names) {
			published = names[index]
		}
		parameters = append(parameters, map[string]any{"name": published, "in": "path", "required": true, "schema": schema})
	}
	queryDocument, querySchema := schemaOf(options, "querySchema", internal)
	if querySchema != nil {
		required := requiredOf(queryDocument)
		names := querySchema.Properties()
		sort.Strings(names)
		for _, name := range names {
			property := propertyOf(queryDocument, querySchema, name)
			parameter := map[string]any{"name": name, "in": "query", "required": required[name], "schema": property}
			if description, ok := property["description"].(string); ok {
				parameter["description"] = description
			}
			parameters = append(parameters, parameter)
		}
	}
	idempotency := workflow.EndpointIdempotency(binding.Method, binding.Parameters)
	if idempotency != workflow.EndpointIdempotencyIgnore {
		parameters = append(parameters, map[string]any{
			"name": "Idempotency-Key", "in": "header", "required": idempotency == workflow.EndpointIdempotencyRequire,
			"description": "A value of your own that names this request, such as a UUID. Send the same request again with the same key, " +
				"for example when no answer arrived, and it runs once: the repeat gets the first answer, with `Idempotent-Replayed: true`.",
			"schema": map[string]any{"type": "string", "minLength": 1, "maxLength": 255, "pattern": "^[!-~]+$"},
		})
	}
	if len(parameters) > 0 {
		operation["parameters"] = parameters
	}
	bodyDocument, bodySchema := schemaOf(options, "bodySchema", internal)
	if bodySchema != nil {
		// A form body is checked against the same schema, its fields
		// converted like query values.
		content := map[string]any{
			"application/json":                  map[string]any{"schema": bodyDocument},
			"application/x-www-form-urlencoded": map[string]any{"schema": bodyDocument},
			"multipart/form-data":               map[string]any{"schema": bodyDocument},
		}
		switch whole, fields := bodySchema.Files(); {
		case whole:
			// The body is the file, of whatever type its header says.
			content = map[string]any{"*/*": map[string]any{"schema": bodyDocument}}
		case fields:
			// Only a multipart form can bring a file in a field.
			delete(content, "application/json")
			delete(content, "application/x-www-form-urlencoded")
		}
		operation["requestBody"] = map[string]any{"required": true, "content": content}
	}

	answer := map[string]any{"description": "The workflow's answer: the status, headers and body its Respond to Webhook node, or its last node, gives."}
	mode, _ := binding.Parameters["responseMode"].(string)
	if stream, _ := binding.Parameters["$eventStream"].(bool); stream && mode != "immediate" {
		answer = map[string]any{
			"description": "A server-sent event stream. The connection stays open, and an event arrives whenever something is sent to the caller. " +
				"Nothing is repeated after a reconnect, so load the current state each time the stream opens.",
			"content": map[string]any{"text/event-stream": map[string]any{"schema": map[string]any{"type": "string"}}},
		}
	}
	if mode == "streaming" {
		// A streaming endpoint answers with an event stream whatever its
		// workflow does, so the document says so rather than promising the
		// body a Respond node would give.
		answer = map[string]any{
			"description": "A server-sent event stream: a `delta` event, `{\"text\": …}`, for each piece of text the workflow's AI nodes generate, " +
				"then one `done` event carrying the run's result as JSON, or one `error` event, `{\"message\": …}`, if the run failed or ran out of time. " +
				"The deltas are a preview and may be incomplete; `done` holds the whole result.",
			"content": map[string]any{"text/event-stream": map[string]any{"schema": map[string]any{"type": "string"}}},
		}
	}
	responses := map[string]any{
		"2XX":     answer,
		"default": problemResponse(otherAnswers, "Problem"),
	}
	// Every endpoint shares the workspace's request allowance; an endpoint
	// and its keys may add their own.
	limits := []string{"this workspace's endpoints have used their requests for the minute"}
	checks := paramsSchema != nil || querySchema != nil || bodySchema != nil
	if checks {
		responses["400"] = problemResponse("The request does not match the endpoint's schema. Every failing field is listed.", "ValidationProblem")
	}
	authentication, _ := binding.Parameters["authentication"].(string)
	if authentication == "" {
		authentication = authNone
	}
	if idempotency != workflow.EndpointIdempotencyIgnore {
		// What a repeat gets is the first answer, so the header is one of the
		// answer's own.
		answer["headers"] = map[string]any{"Idempotent-Replayed": map[string]any{
			"description": "`true` on an answer that was given before to the same request with the same Idempotency-Key.",
			"schema":      map[string]any{"type": "string", "const": "true"},
		}}
		conflict := "The Idempotency-Key belongs to a different request (`code` is `idempotency_key_reused`), or its first request " +
			"is still being processed (`idempotency_key_in_flight`); Retry-After says when to ask again. The workflow may answer 409 too, in its own words."
		if authentication == authNone {
			conflict += " It is also the answer to a repeat that comes with other cookies than the first request (`idempotency_key_other_cookies`); nothing runs again."
		}
		responses["409"] = problemResponse(conflict, "Problem")
		responses["default"] = problemResponse(otherAnswers+" An Idempotency-Key that is not 1-255 printable ASCII characters is answered 422, "+
			"and one whose answer is no longer kept 410, with nothing run again.", "Problem")
		if idempotency == workflow.EndpointIdempotencyRequire {
			if checks {
				responses["400"] = problemResponse("The request does not match the endpoint's schema, every failing field listed, or has no Idempotency-Key.", "ValidationProblem", "Problem")
			} else {
				responses["400"] = problemResponse("The request has no Idempotency-Key.", "Problem")
			}
		}
	}
	switch authentication {
	case authAPIKey:
		schemes["endpointKey"] = map[string]any{
			"type": "apiKey", "in": "header", "name": "X-API-Key",
			"description": "A workspace endpoint key (kfk1_…). The same key may be sent as Authorization: Bearer.",
		}
		schemes["endpointKeyBearer"] = map[string]any{"type": "http", "scheme": "bearer", "description": "A workspace endpoint key (kfk1_…)."}
		operation["security"] = []any{map[string]any{"endpointKey": []any{}}, map[string]any{"endpointKeyBearer": []any{}}}
		responses["401"] = problemResponse("No key, or one this workspace does not hold.", "Problem")
		responses["403"] = problemResponse("The key is limited to other endpoints.", "Problem")
		limits = append(limits, "the key has used its own allowance")
	case authBasic:
		schemes["basicAuth"] = map[string]any{"type": "http", "scheme": "basic"}
		operation["security"] = []any{map[string]any{"basicAuth": []any{}}}
		responses["401"] = problemResponse("Missing or wrong credentials.", "Problem")
	case authJWT:
		schemes["jwtBearer"] = map[string]any{"type": "http", "scheme": "bearer", "bearerFormat": "JWT"}
		operation["security"] = []any{map[string]any{"jwtBearer": []any{}}}
		responses["401"] = problemResponse("Missing, expired or wrongly signed token.", "Problem")
	case authHeader:
		// The header's name is part of the endpoint's credential, which a
		// published document does not reveal. Declaring no security at all
		// would tell every tool the endpoint is open, so it declares none
		// and says in words, and in an extension, that a header is needed.
		operation["description"] = "Authenticated with a header whose name and value the endpoint's owner gives you."
		operation["x-kilasflow-auth"] = "header"
		responses["401"] = problemResponse("The header is missing or wrong.", "Problem")
	case authHMAC:
		// The signature and timestamp headers are settings of the
		// endpoint's credential, like a header credential's name, so they
		// are described in words rather than declared as a scheme.
		operation["description"] = "Every request is signed. Send a hex HMAC (SHA-256 or SHA-512, as the endpoint's owner tells you) " +
			"of the exact request body, keyed with the secret they give you, in their signature header. When they also name a " +
			"timestamp header, send the current unix time in it and sign \"<timestamp>.<body>\" instead; a request whose " +
			"timestamp is outside the window they set is refused. When they say the request is signed as well as the body, " +
			"sign \"<timestamp>\\n<METHOD>\\n<path and query, exactly as sent>\\n<body>\", leaving out the timestamp line " +
			"when there is no timestamp header."
		operation["x-kilasflow-auth"] = "hmac"
		responses["401"] = problemResponse("The signature or its timestamp is missing, stale or does not match the body.", "Problem")
	default:
		operation["security"] = []any{}
	}
	if internal && addressRestricted(binding) {
		description := "The caller's address is not on the endpoint's allow-list."
		if authentication == authAPIKey {
			description = "The caller's address is not on the endpoint's allow-list, or the key is limited to other endpoints."
		}
		responses["403"] = problemResponse(description, "Problem")
	}
	if limit := binding.EndpointRateLimit(); limit > 0 {
		limits = append(limits, fmt.Sprintf("this caller has used the endpoint's %d requests", limit))
	}
	responses["429"] = problemResponse("Too many requests: "+strings.Join(limits, ", or ")+". Retry-After says when to try again.", "Problem")
	operation["responses"] = responses
	return operation, checks
}

// otherAnswers describes what an operation does not list one by one.
const otherAnswers = "Any other answer: one the workflow chose, a request body over the size limit (413), " +
	"a run that failed (500) or did not finish in time (504), or a refusal of the instance's own policy."

// addressRestricted reports whether the endpoint answers only an allow-list
// of addresses.
func addressRestricted(binding repository.WebhookBinding) bool {
	options, _ := binding.Parameters["options"].(map[string]any)
	raw, _ := options["ipWhitelist"].(string)
	return strings.TrimSpace(raw) != ""
}

// schemaOf reads one of the node's request schemas. A schema that does not
// compile is left out: the endpoint answers 500 until it is fixed, and the
// document does not promise a contract nobody enforces.
//
// It compiles without apischema's shared cache: that cache serves live
// requests of every workspace, and describing one workspace's endpoints must
// not push the others out of it.
func schemaOf(options map[string]any, key string, internal bool) (map[string]any, *apischema.Schema) {
	if options == nil {
		return nil, nil
	}
	document, ok, err := apischema.Decode(options[key])
	if err != nil || !ok {
		return nil, nil
	}
	compiled, err := apischema.Compile(document)
	if err != nil {
		return nil, nil
	}
	if !internal {
		document = publishable(document)
	}
	return document, compiled
}

// maintainerKeywords describe a schema to the people who keep it, not to its
// callers; JSON Schema asks that $comment never be shown to end users.
var maintainerKeywords = map[string]bool{"$comment": true, "$id": true}

// publishable copies a schema without its maintainer keywords, at every level
// that is itself a schema. Under properties the keys are field names, so a
// field called $comment stays; under enum, const, default and examples the
// values are data and are left alone.
func publishable(schema map[string]any) map[string]any {
	copied := make(map[string]any, len(schema))
	for key, value := range schema {
		if maintainerKeywords[key] {
			continue
		}
		switch key {
		case "properties":
			if properties, ok := value.(map[string]any); ok {
				fields := make(map[string]any, len(properties))
				for name, property := range properties {
					if nested, ok := property.(map[string]any); ok {
						property = publishable(nested)
					}
					fields[name] = property
				}
				value = fields
			}
		case "items", "additionalProperties":
			if nested, ok := value.(map[string]any); ok {
				value = publishable(nested)
			}
		}
		copied[key] = value
	}
	return copied
}

func propertyOf(document map[string]any, schema *apischema.Schema, name string) map[string]any {
	if schema == nil {
		return nil
	}
	properties, _ := document["properties"].(map[string]any)
	if property, ok := properties[name].(map[string]any); ok {
		return property
	}
	if additional, ok := document["additionalProperties"].(map[string]any); ok {
		return additional
	}
	return map[string]any{}
}

func requiredOf(document map[string]any) map[string]bool {
	required := map[string]bool{}
	list, _ := document["required"].([]any)
	for _, entry := range list {
		if name, ok := entry.(string); ok {
			required[name] = true
		}
	}
	return required
}

// openAPIPath writes /v1/users/:id as /v1/users/{id}.
func openAPIPath(display string) string {
	parts := strings.Split(display, "/")
	for index, part := range parts {
		if name, isParam := strings.CutPrefix(part, ":"); isParam {
			parts[index] = "{" + name + "}"
		}
	}
	return strings.Join(parts, "/")
}

// tag groups operations by the first literal segment after the version.
func tag(pattern apiroute.Pattern) string {
	for _, part := range strings.Split(strings.TrimPrefix(pattern.Path, "/"), "/") {
		if part != "" && !strings.HasPrefix(part, ":") {
			return part
		}
	}
	return "root"
}

// baseOperationID is an identifier from the method and pattern: GET
// /v1/users/:id is getV1UsersById.
func baseOperationID(method string, pattern apiroute.Pattern) string {
	var builder strings.Builder
	builder.WriteString(strings.ToLower(method))
	for _, part := range strings.Split(pattern.Display, "/") {
		if part == "" {
			continue
		}
		if name, isParam := strings.CutPrefix(part, ":"); isParam {
			builder.WriteString("By")
			part = name
		}
		upper := true
		for _, r := range part {
			if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
				upper = true
				continue
			}
			if upper {
				r = unicode.ToUpper(r)
				upper = false
			}
			builder.WriteRune(r)
		}
	}
	return builder.String()
}

// assignOperationIDs makes the identifiers unique. Where two operations would
// share one (GET /v1/users/:id and GET /v1/users-by-id), each of them gets a
// suffix from its own method and route, so the result does not depend on
// which was listed first; an operation with no rival keeps the plain form.
func assignOperationIDs(operations []map[string]any) {
	count := map[string]int{}
	for _, operation := range operations {
		count[operation["operationId"].(string)]++
	}
	for _, operation := range operations {
		route, _ := operation["x-route"].(string)
		delete(operation, "x-route")
		id := operation["operationId"].(string)
		if count[id] > 1 {
			sum := fnv.New32a()
			_, _ = sum.Write([]byte(route))
			operation["operationId"] = id + "_" + strconv.FormatUint(uint64(sum.Sum32()), 36)
		}
	}
	// Two suffixes that collide are vanishingly rare, but a document with a
	// repeated identifier is invalid, so the later one is numbered.
	used := map[string]bool{}
	for _, operation := range operations {
		id := operation["operationId"].(string)
		for suffix := 2; used[id]; suffix++ {
			id = operation["operationId"].(string) + "_" + strconv.Itoa(suffix)
		}
		used[id] = true
		operation["operationId"] = id
	}
}

func methodRank(method string) int {
	for index, candidate := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		if method == candidate {
			return index
		}
	}
	return 99
}

// problemResponse is an answer that is a problem document of one of schemas.
func problemResponse(description string, schemas ...string) map[string]any {
	references := make([]any, len(schemas))
	for index, schema := range schemas {
		references[index] = map[string]any{"$ref": "#/components/schemas/" + schema}
	}
	schema := references[0]
	if len(references) > 1 {
		schema = map[string]any{"anyOf": references}
	}
	return map[string]any{
		"description": description,
		"content":     map[string]any{"application/problem+json": map[string]any{"schema": schema}},
	}
}

func problemSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"title":  map[string]any{"type": "string"},
			"status": map[string]any{"type": "integer"},
			"detail": map[string]any{"type": "string"},
			"code":   map[string]any{"type": "string", "description": "What was wrong, on the refusals a client may want to tell apart."},
		},
	}
}

func validationProblemSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"title":  map[string]any{"type": "string"},
			"status": map[string]any{"type": "integer", "const": 400},
			"detail": map[string]any{"type": "string"},
			"code":   map[string]any{"type": "string", "const": "invalid_request"},
			"errors": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type":     "object",
					"required": []any{"location", "message"},
					"properties": map[string]any{
						"location": map[string]any{"type": "string", "description": "Where in the request: body.items[2].sku, query.limit, params.id"},
						"message":  map[string]any{"type": "string"},
					},
				},
			},
		},
	}
}
