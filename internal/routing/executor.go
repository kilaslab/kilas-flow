package routing

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/awaiting"
	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/toomany"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Catalog supplies the definition whose properties the interpreter walks.
//
// The interpreter needs the ordered property list and each property's
// visibility rule, and those live on the definition rather than being copied
// into routing metadata: a second copy of a visibility rule is a rule that will
// disagree with the editor's copy about whether a field is even shown.
type Catalog interface {
	Get(nodeType string, version workflow.TypeVersion) (node.Definition, bool)
}

// Executor runs any node described by routing metadata, with no node-specific
// Go anywhere in the path.
type Executor struct {
	policy  safehttp.Policy
	client  *http.Client
	routes  *Registry
	catalog Catalog
	// natives run the operations a routing marks Native, keyed by the
	// exact node type, version, resource and operation they serve.
	natives map[nativeKey]engine.Executor
}

// rateLimitWaits bound how often a call the service refused as one too many is
// sent again. Only a wait the service names is waited: a pack says nothing of
// the limits of the API it describes.
var rateLimitWaits = make([]time.Duration, 3)

type nativeKey struct {
	nodeType            string
	version             workflow.TypeVersion
	resource, operation string
}

// NewExecutor builds the interpreter.
func NewExecutor(policy safehttp.Policy, routes *Registry, catalog Catalog) *Executor {
	return &Executor{policy: policy, client: safehttp.NewClient(policy), routes: routes, catalog: catalog,
		natives: map[nativeKey]engine.Executor{}}
}

// InstallNative binds the server's own executor to one operation a pack
// marks native. It is the composition root's to call, before the executor is
// shared, and it serves only the operation named: a native routing on any
// other node type, resource or operation still has no handler.
func (executor *Executor) InstallNative(nodeType string, version workflow.TypeVersion, resource, operation string, handler engine.Executor) error {
	if handler == nil {
		return fmt.Errorf("a native operation needs an executor")
	}
	key := nativeKey{nodeType: nodeType, version: version, resource: resource, operation: operation}
	if _, exists := executor.natives[key]; exists {
		return fmt.Errorf("%s v%s %s/%s already has a native executor", nodeType, version, resource, operation)
	}
	executor.natives[key] = handler
	return nil
}

// CheckNatives refuses a routing registry holding a native operation with no
// handler installed for it. The composition root calls it once every pack has
// registered, so a native operation nobody installed refuses the boot, naming
// the node type, resource and operation, rather than failing on the first run
// of a workflow that uses it.
func (executor *Executor) CheckNatives() error {
	if executor.routes == nil {
		return nil
	}
	executor.routes.mu.RLock()
	defer executor.routes.mu.RUnlock()
	var missing []string
	for key, description := range executor.routes.nodes {
		if description.Cascade == nil {
			continue
		}
		for resource, operations := range description.Cascade.Routes {
			for operation, routed := range operations {
				if !routed.Native {
					continue
				}
				if _, installed := executor.natives[nativeKey{nodeType: key.nodeType, version: key.version, resource: resource, operation: operation}]; !installed {
					missing = append(missing, fmt.Sprintf("%s v%s %s/%s", key.nodeType, key.version, resource, operation))
				}
			}
		}
	}
	if len(missing) == 0 {
		return nil
	}
	sort.Strings(missing)
	return fmt.Errorf("native operations with no handler installed (a pack marks them native and this server runs no code for them): %s",
		strings.Join(missing, ", "))
}

// native returns the handler of the operation the node is set to, when its
// routing marks it native. The resource and operation are read as authored,
// with the definition's defaults filled in: both are structural, and an
// expression in either matches no native operation.
func (executor *Executor) native(ir workflow.IRNode, definition node.Definition, description *Node) (engine.Executor, bool, error) {
	if description.Cascade == nil {
		return nil, false, nil
	}
	resourceKey, operationKey := description.Cascade.Keys()
	shown := property.WithDefaults(definition.Parameters, ir.Parameters)
	resource, _ := shown[resourceKey].(string)
	operation, _ := shown[operationKey].(string)
	routed, found := description.Cascade.Routes[resource][operation]
	if !found || !routed.Native {
		return nil, false, nil
	}
	handler, installed := executor.natives[nativeKey{nodeType: ir.Type, version: ir.TypeVersion, resource: resource, operation: operation}]
	if !installed {
		return nil, true, fmt.Errorf("node %q: resource %q operation %q is run by this server's own code, which is not installed here",
			ir.Name, resource, operation)
	}
	return handler, true, nil
}

// Execute runs the node once per incoming item.
//
// Once per item is the declarative contract, and it is why the page loop below
// lives inside this one: a two-item input must produce two independent reads of
// a paginated list, not one list counted twice.
func (executor *Executor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	description, found := executor.routes.Lookup(ir.Type, ir.TypeVersion)
	if !found {
		return nil, fmt.Errorf("node %q: no routing description is registered for %s v%s", ir.Name, ir.Type, ir.TypeVersion)
	}
	definition, found := executor.catalog.Get(ir.Type, ir.TypeVersion)
	if !found {
		return nil, fmt.Errorf("node %q: %s v%s is not in the node catalogue", ir.Name, ir.Type, ir.TypeVersion)
	}
	if handler, native, err := executor.native(ir, definition, description); native {
		if err != nil {
			return nil, err
		}
		return handler.Execute(ctx, ir, input, request)
	}

	// The credential is resolved once. It does not vary per item, and resolving
	// it inside the loop would decrypt the same secret once per row.
	resolved, _, hasCredential, err := request.ResolveNodeCredential(ctx, ir)
	if err != nil {
		return nil, err
	}
	public := map[string]string{}
	if hasCredential {
		// Non-secret half only, from the credential type's own field
		// descriptors. A type this build does not know yields nothing rather
		// than everything.
		// Declared defaults are filled first, so a Telegram credential saved
		// with no base URL reads Telegram's own in `$credentials.baseUrl`.
		_, public = credentials.Split(resolved.Type, credentials.WithDefaults(resolved.Type, resolved.Fields))
	}

	items := input["main"]
	if len(items) == 0 {
		// A routed node behind a trigger that produced no items still makes its
		// one call, the same way the HTTP node does.
		items = []workflow.Item{{JSON: map[string]any{}}}
	}

	produced, ends := make([]workflow.Item, 0, len(items)), make([]int, 0, len(items))
	for index, item := range items {
		outputs, err := executor.runOne(ctx, ir, definition, description, input, request, item, index, len(items), public)
		if err != nil {
			return nil, engine.AtItem(ir.Name, request, index, len(items), err)
		}
		produced = append(produced, outputs...)
		ends = append(ends, len(produced))
	}
	workflow.PairMade(ir.ID, items, produced, ends)
	return workflow.NodeOutput{produced}, nil
}

func (executor *Executor) runOne(
	ctx context.Context,
	ir workflow.IRNode,
	definition node.Definition,
	description *Node,
	input workflow.NodeInput,
	request engine.Request,
	item workflow.Item,
	index, count int,
	public map[string]string,
) ([]workflow.Item, error) {
	// Parameters resolve on the advertised grammar first, without the routing
	// roots: what a user wrote in the editor is evaluated the same way it would
	// be in any other node. Only the pack's own templates then see `$parameter`.
	base := request.ExpressionContext(item, input, index)
	parameters, err := expression.Resolve(ir.Parameters, base)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}

	routingContext := base
	routingContext.AllowRouting = true
	routingContext.Parameters = parameters
	routingContext.Credentials = public

	built, err := buildPlan(definition, description, parameters, item, routingContext)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}

	step := stepKey(ir, request, routingContext.RunIndex, index)
	if built.wait != nil {
		waiting := routingContext
		waiting.Parameters = built.shown
		return nil, executor.askAndWait(ctx, ir, built, request, parameters, count, step, templateEvaluator(waiting))
	}

	pageSize, offset := 0, 0
	if built.pagination != nil {
		pageSize = built.pagination.Properties.PageSize
	}

	collected := make([]workflow.Item, 0, 8)
	for page := 0; page < MaxPages; page++ {
		attempt := cloneRequest(built.request)
		if built.pagination != nil {
			applyOffset(&attempt, built.pagination.Properties, offset, pageSize)
		}
		if page == 0 || step == "" {
			attempt.identify(step)
		} else {
			attempt.identify(step + "-" + strconv.Itoa(page))
		}

		decoded, err := executor.call(ctx, ir, attempt, built.files, built.drops, request, parameters)
		if err != nil {
			return nil, err
		}

		pageItems, err := postProcess(decoded, built.postReceive, routingContext)
		if err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
		if err := executor.attachDownloads(ctx, ir, built.postReceive, pageItems, request, routingContext); err != nil {
			return nil, err
		}
		for _, produced := range pageItems {
			// One request can turn one input item into a whole page, so the
			// runner's count-based rule would mark every result "lineage lost".
			// The executor does know better: each of these descends from the
			// item that made the call, and inherits the origin that item
			// already carried. One whose origin was lost is stamped by Execute.
			if origin := item.Paired; origin != nil && !origin.Lost {
				inherited := *origin
				produced.Paired = &inherited
			}
			collected = append(collected, produced)
		}

		if built.pagination == nil {
			break
		}
		// A short page is the end of the list. Counting the extracted items
		// rather than the decoded body is what makes `rootProperty` and
		// pagination agree about how big a page was.
		if len(pageItems) < pageSize {
			break
		}
		if built.maxResults > 0 && len(collected) >= built.maxResults {
			break
		}
		offset += pageSize
	}

	if built.maxResults > 0 && len(collected) > built.maxResults {
		collected = collected[:built.maxResults]
	}
	return collected, nil
}

// stepKey identifies one item's turn at one node of one execution, the same on
// every attempt at it. A hash, because a node's ID is whatever its document
// says and a header is not.
//
// Empty when there is nothing to tell two requests apart by: outside a stored
// execution, and for an agent's tool, which may be called twice in a turn and
// mean it.
func stepKey(ir workflow.IRNode, request engine.Request, run, index int) string {
	if request.Execution.ID == "" || request.FromAIArguments != nil {
		return ""
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%d\x00%d", request.Execution.ID, ir.ID, run, request.ItemOffset+index)))
	return hex.EncodeToString(sum[:16])
}

// identify puts the key in the header the pack named, on a request that
// writes. A read is repeatable by itself.
func (request *Request) identify(key string) {
	if request.IdempotencyHeader == "" || key == "" || request.method() == http.MethodGet || request.method() == http.MethodHead {
		return
	}
	if request.Headers == nil {
		request.Headers = map[string]any{}
	}
	// Header names ignore case and map keys do not: a value the operation set
	// under another spelling would win or lose at random.
	for name := range request.Headers {
		if strings.EqualFold(name, request.IdempotencyHeader) {
			delete(request.Headers, name)
		}
	}
	request.Headers[request.IdempotencyHeader] = key
}

// call makes one request and decodes its answer.
func (executor *Executor) call(
	ctx context.Context,
	ir workflow.IRNode,
	attempt Request,
	files map[string]workflow.BinaryRef,
	drops []drop,
	request engine.Request,
	parameters map[string]any,
) (any, error) {
	response, err := executor.exchange(ctx, ir, executor.client, attempt, files, request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()

	contents, truncated, err := executor.policy.ReadResponse(response)
	if err != nil {
		return nil, fmt.Errorf("node %q: read response: %w", ir.Name, err)
	}
	if response.StatusCode == http.StatusBadRequest && withoutRefused(&attempt, drops, contents) {
		return executor.call(ctx, ir, attempt, files, drops, request, parameters)
	}
	if response.StatusCode >= 400 {
		return nil, refusedCall(ir, attempt, response.StatusCode, parameters, contents)
	}
	if truncated {
		return nil, fmt.Errorf("node %q: response exceeds the configured size limit", ir.Name)
	}

	decoded, err := decodeResponse(contents)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	return decoded, nil
}

// refusedCall is the error of a call the service did not accept.
//
// It names what a user can change: which node, which operation, what the
// server said, and — when the service explains itself — its own words, which
// are usually the only actionable part.
//
// The URL is deliberately not repeated: a path-placed credential puts the token
// in it, and Redacted() hides userinfo, not a path segment. The path is the
// routing's own, from before the credential was placed.
func refusedCall(ir workflow.IRNode, attempt Request, status int, parameters map[string]any, contents []byte) error {
	path := ""
	if target, err := attempt.target(); err == nil {
		path = target.Path
	}
	return fmt.Errorf("node %q: %s %s returned %d%s%s",
		ir.Name, attempt.method(), path, status, operationSuffix(parameters), serviceDescription(contents))
}

// method is the request's verb, GET when the routing names none.
func (request *Request) method() string {
	if method := strings.ToUpper(request.Method); method != "" {
		return method
	}
	return http.MethodGet
}

// exchange sends one request through the policy and the credential path and
// returns the response, whatever its status. The caller closes its body.
func (executor *Executor) exchange(
	ctx context.Context,
	ir workflow.IRNode,
	client *http.Client,
	attempt Request,
	files map[string]workflow.BinaryRef,
	request engine.Request,
) (*http.Response, error) {
	target, err := attempt.target()
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	// Checked before the dial as well as at it: relying on the dialer alone
	// means the check runs after DNS, so an unresolvable host fails with a
	// lookup error instead of the policy's own, and a forbidden-but-resolvable
	// host is contacted before it is refused.
	if err := executor.policy.CheckURL(target); err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}

	var body []byte
	contentType := ""
	switch {
	case len(files) > 0:
		var held engine.HeldFiles
		defer held.Release(ctx)
		if err := held.Hold(ctx, request.Binaries, 1, math.MaxInt64, slices.Collect(maps.Values(files))...); err != nil {
			return nil, fmt.Errorf("node %q: read the attachments: %w", ir.Name, err)
		}
		// An upload turns the whole request into multipart: the scalar fields
		// travel beside the file rather than as a JSON body, because that is
		// the only shape an API accepting a file part understands.
		body, contentType, err = multipartBody(attempt.Body, files, request)
		if err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
	case len(attempt.Body) > 0:
		body, err = json.Marshal(attempt.Body)
		if err != nil {
			return nil, fmt.Errorf("node %q: encode request body: %w", ir.Name, err)
		}
		contentType = "application/json"
	}
	method := attempt.method()

	var reader *bytes.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	var httpRequest *http.Request
	if reader != nil {
		httpRequest, err = http.NewRequestWithContext(ctx, method, target.String(), reader)
	} else {
		httpRequest, err = http.NewRequestWithContext(ctx, method, target.String(), nil)
	}
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	if contentType != "" {
		httpRequest.Header.Set("Content-Type", contentType)
	}
	for key, value := range attempt.Headers {
		httpRequest.Header.Set(key, stringOf(value))
	}
	engine.SetExecutionHeaders(httpRequest.Header, request.Execution)
	if err := request.Authenticate(ctx, ir, httpRequest); err != nil {
		return nil, err
	}

	// Telegram takes about twenty messages a minute for one group.
	response, err := toomany.Do(client, httpRequest, rateLimitWaits)
	if err != nil {
		// The credential was just placed on this request, in its query or —
		// for the Telegram Bot API — in its path, and the transport error
		// prints the URL: only the scheme and host go on.
		return nil, fmt.Errorf("node %q: %w", ir.Name, safehttp.RedactError(err))
	}
	return response, nil
}

// target assembles baseURL and url into one absolute URL.
func (request Request) target() (*url.URL, error) {
	// A value that is no name leaves the path of another request, often one on
	// everything there is: "delete the message {id}" with an empty ID, or "..",
	// is "delete the messages".
	for name, value := range request.Path {
		if !strings.Contains(request.URL, "{"+name+"}") {
			continue
		}
		switch text := stringOf(value); {
		case strings.TrimSpace(text) == "":
			return nil, fmt.Errorf("%s is empty, and the address of this request needs it", name)
		case safehttp.IsDotSegment(strings.TrimSpace(text)):
			return nil, fmt.Errorf("%q is not a valid %s", text, name)
		}
	}
	joined := substitutePath(strings.TrimSpace(request.URL), request.Path)
	if base := strings.TrimSpace(request.BaseURL); base != "" {
		if joined == "" {
			joined = base
		} else if strings.HasPrefix(strings.ToLower(joined), "http://") || strings.HasPrefix(strings.ToLower(joined), "https://") {
			// An operation may point at another host entirely; an absolute URL
			// wins over the base rather than being pasted onto it.
		} else {
			joined = strings.TrimSuffix(base, "/") + "/" + strings.TrimPrefix(joined, "/")
		}
	}
	if joined == "" {
		return nil, fmt.Errorf("routing produced no URL: the node's operation declares no request")
	}
	target, err := url.Parse(joined)
	if err != nil {
		return nil, fmt.Errorf("routing produced an unusable URL %q: %w", joined, err)
	}
	if len(request.Query) > 0 {
		query := safehttp.Query(target.RawQuery)
		for key, value := range request.Query {
			query.Set(key, stringOf(value))
		}
		target.RawQuery = query.Encode()
	}
	return target, nil
}

// substitutePath fills `{name}` placeholders with escaped path segments.
//
// Escaping is the point. A chat id containing a slash, substituted raw, would
// silently change which endpoint is called — and the value comes from a
// workflow author or from item data, so it is not the pack's to trust.
func substitutePath(target string, values map[string]any) string {
	for name, value := range values {
		target = strings.ReplaceAll(target, "{"+name+"}", safehttp.PathSegment(stringOf(value)))
	}
	return target
}

// applyOffset writes the paging parameters into the request for one page.
func applyOffset(attempt *Request, properties OffsetPagination, offset, pageSize int) {
	destination := &attempt.Query
	if properties.Type == "body" {
		destination = &attempt.Body
	}
	if *destination == nil {
		*destination = map[string]any{}
	}
	(*destination)[properties.OffsetParameter] = offset
	if properties.LimitParameter != "" {
		(*destination)[properties.LimitParameter] = pageSize
	}
}

// operationSuffix names the resource and operation in effect, when the node has
// them, so a failure says which of a hundred operations failed.
//
// Read from the resolved parameters rather than from the routing description:
// the two keys are the format's own convention, and a node that carries them
// without routing on them still has a user who needs to know which one broke.
func operationSuffix(parameters map[string]any) string {
	named := make([]string, 0, 2)
	for _, key := range []string{"resource", "operation"} {
		if value, present := parameters[key]; present && value != nil {
			named = append(named, fmt.Sprintf("%s %v", key, value))
		}
	}
	if len(named) == 0 {
		return ""
	}
	return " (" + strings.Join(named, ", ") + ")"
}

// serviceDescription pulls the service's own explanation out of an error body.
//
// Telegram answers `{"ok":false,"description":"Bad Request: chat not found"}`,
// and that sentence is the only part of the failure a user can act on. Many
// APIs put it one level down, `{"error":{"message":"…"}}`, and problem+json
// calls it `detail`. The keys are the ones such services actually use;
// anything else contributes nothing rather than a guess.
func serviceDescription(contents []byte) string {
	var body map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(contents), &body); err != nil {
		return ""
	}
	text, details := descriptionIn(body), detailsIn(body)
	if nested, ok := body["error"].(map[string]any); ok {
		if text == "" {
			text = descriptionIn(nested)
		}
		if details == "" {
			details = detailsIn(nested)
		}
	}
	switch {
	case details == "" || strings.Contains(text, details):
	case text == "":
		text = details
	default:
		text += " (" + details + ")"
	}
	if text == "" {
		return ""
	}
	return ": " + text
}

const (
	maxErrorDetails     = 5
	maxErrorDetailRunes = 200
)

// detailsIn is what a refusal says about the parts of the request, in one
// line: `{"message":"Invalid row","details":{"tanggal":"must be a date"}}` is
// only useful with the second half. It reads a sentence, a map from the field
// to what is wrong with it, and a list of either, under the two names APIs use
// for it. A longer list is cut, and says so.
func detailsIn(body map[string]any) string {
	for _, key := range []string{"details", "errors"} {
		var parts []string
		switch details := body[key].(type) {
		case string:
			parts = append(parts, strings.TrimSpace(details))
		case map[string]any:
			if part := fieldDetail(details); part != "" {
				parts = append(parts, part)
				break
			}
			for _, field := range slices.Sorted(maps.Keys(details)) {
				if text := detailText(details[field]); text != "" {
					parts = append(parts, field+": "+text)
				}
			}
		case []any:
			for _, entry := range details {
				text := detailText(entry)
				if row, ok := entry.(map[string]any); ok {
					text = fieldDetail(row)
				}
				if text != "" {
					parts = append(parts, text)
				}
			}
		}
		parts = slices.DeleteFunc(parts, func(part string) bool { return part == "" })
		if len(parts) == 0 {
			continue
		}
		more := ""
		if len(parts) > maxErrorDetails {
			parts, more = parts[:maxErrorDetails], "; …"
		}
		for index, part := range parts {
			if runes := []rune(part); len(runes) > maxErrorDetailRunes {
				parts[index] = string(runes[:maxErrorDetailRunes]) + "…"
			}
		}
		return strings.Join(parts, "; ") + more
	}
	return ""
}

// fieldDetail is one entry that says what is wrong in a member of its own,
// and where, when it says that too.
func fieldDetail(entry map[string]any) string {
	text := descriptionIn(entry)
	if text == "" {
		text = detailText(entry["msg"])
	}
	if text == "" {
		return ""
	}
	for _, key := range []string{"column", "field", "path", "location", "loc", "param", "name"} {
		if where := detailText(entry[key]); where != "" {
			return where + ": " + text
		}
	}
	return text
}

// detailText is a plain value, or a list of them (a path, or several
// complaints about one field). Anything nested deeper says nothing in a line.
func detailText(value any) string {
	switch typed := value.(type) {
	case string, float64, bool:
		return strings.TrimSpace(stringOf(typed))
	case []any:
		parts := make([]string, 0, len(typed))
		for _, entry := range typed {
			switch entry.(type) {
			case string, float64, bool:
				parts = append(parts, strings.TrimSpace(stringOf(entry)))
			}
		}
		return strings.Join(parts, ", ")
	}
	return ""
}

func descriptionIn(body map[string]any) string {
	for _, key := range []string{"description", "error_description", "message", "detail", "error"} {
		if text, ok := body[key].(string); ok && strings.TrimSpace(text) != "" {
			return strings.TrimSpace(text)
		}
	}
	return ""
}

func decodeResponse(contents []byte) (any, error) {
	trimmed := bytes.TrimSpace(contents)
	if len(trimmed) == 0 {
		return map[string]any{}, nil
	}
	var decoded any
	if err := json.Unmarshal(trimmed, &decoded); err != nil {
		// A declarative pack describes a JSON API. A body that is not JSON is a
		// server saying something went wrong in a way the pack did not predict,
		// and guessing at it would produce an item shaped like nothing.
		return nil, fmt.Errorf("response is not JSON: %w", err)
	}
	return decoded, nil
}

func stringOf(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case bool:
		return strconv.FormatBool(typed)
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case int:
		return strconv.Itoa(typed)
	case json.Number:
		return typed.String()
	default:
		if at, ok := expression.DateOf(typed); ok {
			return expression.DateText(at)
		}
		encoded, err := json.Marshal(typed)
		if err != nil {
			return fmt.Sprintf("%v", typed)
		}
		return string(encoded)
	}
}

// multipartBody encodes scalar fields alongside the item's attachments.
//
// The payload is read from the binary store here rather than being carried on
// the item, which is the whole point of the store: a fifty-megabyte video is
// streamed into one request and never enters an execution record.
func multipartBody(fields map[string]any, files map[string]workflow.BinaryRef, request engine.Request) ([]byte, string, error) {
	if request.Binaries == nil {
		return nil, "", fmt.Errorf("binary storage is not configured on this server")
	}
	buffer := &bytes.Buffer{}
	room := int64(4096)
	for _, file := range files {
		// The store knows the size.
		if payload, stored, err := request.Binaries.Get(file.ID); err == nil {
			payload.Close()
			room += max(stored.Size, 0) + 1024
		}
	}
	buffer.Grow(int(room))
	writer := multipart.NewWriter(buffer)

	// Sorted, so the same request encodes the same way twice — a body that
	// differs run to run is a body nobody can diff in a bug report.
	for _, key := range sortedKeys(fields) {
		if err := writer.WriteField(key, stringOf(fields[key])); err != nil {
			return nil, "", err
		}
	}
	for _, key := range sortedFileKeys(files) {
		reference := files[key]
		payload, _, err := request.Binaries.Get(reference.ID)
		if err != nil {
			return nil, "", fmt.Errorf("read the attachment for %q: %w", key, err)
		}
		name := reference.FileName
		if name == "" {
			name = key
		}
		part, err := writer.CreateFormFile(key, name)
		if err != nil {
			payload.Close()
			return nil, "", err
		}
		_, copyErr := io.Copy(part, payload)
		payload.Close()
		if copyErr != nil {
			return nil, "", fmt.Errorf("read the attachment for %q: %w", key, copyErr)
		}
	}
	if err := writer.Close(); err != nil {
		return nil, "", err
	}
	return buffer.Bytes(), writer.FormDataContentType(), nil
}

// attachDownloads runs the binaryData post-receive action over produced items.
//
// It happens after the response is shaped rather than inside postProcess,
// because it makes a *second network call* — through the same policy and the
// same credential — and postProcess is otherwise pure.
func (executor *Executor) attachDownloads(
	ctx context.Context,
	ir workflow.IRNode,
	actions []PostReceive,
	items []workflow.Item,
	request engine.Request,
	base expression.Context,
) error {
	for _, action := range actions {
		if action.Type != PostReceiveBinaryData {
			continue
		}
		template, _ := action.Properties["url"].(string)
		property, _ := action.Properties["property"].(string)
		if property == "" {
			property = "data"
		}
		for index := range items {
			// `$json` is the item being downloaded for, so a template reads the
			// path the API just returned.
			itemContext := base
			itemContext.JSON = items[index].JSON
			resolved, err := expression.Evaluate(template, itemContext)
			if err != nil {
				return fmt.Errorf("node %q: postReceive %s url: %w", ir.Name, PostReceiveBinaryData, err)
			}
			link := stringOf(resolved)
			if strings.TrimSpace(link) == "" {
				continue
			}
			if err := executor.download(ctx, ir, link, property, &items[index], request); err != nil {
				return err
			}
		}
	}
	return nil
}

func (executor *Executor) download(
	ctx context.Context,
	ir workflow.IRNode,
	link, property string,
	item *workflow.Item,
	request engine.Request,
) error {
	if request.Binaries == nil {
		return fmt.Errorf("node %q: binary storage is not configured on this server", ir.Name)
	}
	target, err := url.Parse(link)
	if err != nil {
		return fmt.Errorf("node %q: the download URL is unusable: %w", ir.Name, err)
	}
	if err := executor.policy.CheckURL(target); err != nil {
		return fmt.Errorf("node %q: %w", ir.Name, err)
	}
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return fmt.Errorf("node %q: %w", ir.Name, err)
	}
	engine.SetExecutionHeaders(httpRequest.Header, request.Execution)
	if err := request.Authenticate(ctx, ir, httpRequest); err != nil {
		return err
	}
	response, err := awaiting.Do(executor.client, httpRequest)
	if err != nil {
		return fmt.Errorf("node %q: download: %w", ir.Name, safehttp.RedactError(err))
	}
	defer response.Body.Close()
	if response.StatusCode >= 400 {
		return fmt.Errorf("node %q: downloading %s answered %d", ir.Name, target.Redacted(), response.StatusCode)
	}
	contents, truncated, err := executor.policy.ReadResponse(response)
	if err != nil {
		return fmt.Errorf("node %q: download: %w", ir.Name, err)
	}
	if truncated {
		return fmt.Errorf("node %q: the download exceeds the configured size limit", ir.Name)
	}
	name := path.Base(target.Path)
	reference, err := request.Binaries.Put(name, downloadedType(response, name, contents), bytes.NewReader(contents))
	if err != nil {
		return fmt.Errorf("node %q: store the download: %w", ir.Name, err)
	}
	awaiting.Got(ctx, -reference.Size)
	item.Binary = workflow.WithFile(item.Binary, property, reference)
	return nil
}

// downloadedType is what a download is: the type the server gave it, or what
// its name and bytes say when the server said nothing. Telegram's file server
// calls a voice note application/octet-stream, which no step that takes audio
// accepts. The name in Content-Disposition comes first, because a download's
// path often ends in an ID.
func downloadedType(response *http.Response, name string, contents []byte) string {
	if _, parameters, err := mime.ParseMediaType(response.Header.Get("Content-Disposition")); err == nil && binary.TypeByName(parameters["filename"]) != "" {
		name = parameters["filename"]
	}
	return binary.MediaType(response.Header.Get("Content-Type"), name, contents)
}

func sortedKeys(values map[string]any) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func sortedFileKeys(values map[string]workflow.BinaryRef) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
