package routing

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// plan is everything one node's properties add up to: the request to make, what
// to do with the response, and whether to page.
type plan struct {
	request     Request
	postReceive []PostReceive
	maxResults  int
	pagination  *Pagination
	// wait is the operation's own, with its seconds still a template, and shown
	// the parameters that template reads: the visible ones, with the declared
	// default standing in for one the node never stored.
	wait  *Wait
	shown map[string]any
	// files are the item's attachments this request uploads, keyed by the
	// multipart field name. A non-empty map is what makes the request
	// multipart; there is no separate flag, because a flag could be set on a
	// request that ends up sending no file.
	files map[string]workflow.BinaryRef
	// drops are the values a refusal may be about.
	drops []drop
	// jsonFields are the parameters whose field is a JSON editor.
	jsonFields map[string]bool
}

// buildPlan walks the node's properties in declaration order and folds each
// one's routing into the request.
//
// Declaration order is the contract, not an implementation detail: a
// declarative node is written so that `resource` narrows the URL, `operation`
// sets it, and the operation's own parameters fill the body — reordering that
// walk changes which override wins.
//
// A property that is not visible contributes nothing. That matters more than it
// looks: a node keeps the parameters of every resource it has ever been set to,
// so without the visibility check a Telegram node switched from Message to Chat
// would still send the message body it no longer shows.
func buildPlan(
	definition node.Definition,
	description *Node,
	parameters map[string]any,
	item workflow.Item,
	base expression.Context,
) (plan, error) {
	built := plan{request: cloneRequest(description.Defaults), jsonFields: map[string]bool{}}
	// The defaults are templates too — a pack whose base URL comes from the
	// credential writes `{{ $credentials.baseUrl }}` there, which is how one
	// pack serves every self-hosted instance of the same product.
	if err := built.request.resolveTemplates(templateEvaluator(base)); err != nil {
		return plan{}, fmt.Errorf("requestDefaults: %w", err)
	}
	version := definition.Version.String()

	// Two passes. The first settles which properties are in play, because an
	// operation's `sends` reads parameters by name and must not be able to
	// reach a value belonging to a resource the node is no longer set to.
	visible := make(map[string]any, len(definition.Parameters))
	// Visibility is evaluated against the declared defaults filled in, because
	// a rule reading a sibling the node never stored would otherwise hide a
	// field the user can see.
	shown := property.WithDefaults(definition.Parameters, parameters)
	for _, declared := range definition.Parameters {
		if !property.VisibleProperty(declared, shown, version) {
			continue
		}
		value, fromDefault, present := parameterValue(declared, parameters)
		if !present {
			continue
		}
		if fromDefault {
			// A declared default may itself be an expression. The generator
			// that produced the packages these workflows were authored against
			// injects exactly that — WAHA's `session` and `chatId` are filled
			// from the trigger item — and the value never passes through
			// `expression.Resolve`, which only sees parameters the node
			// actually carries. Resolving it here is what makes a template that
			// omits the parameter entirely work at all.
			resolved, err := resolveDefault(declared.Key, value, base)
			if err != nil {
				return plan{}, fmt.Errorf("default for %q: %w", declared.Key, err)
			}
			// A default that resolves to nothing is an absent parameter, not a
			// null one: sending `null` to a service that documents a default is
			// worse than sending nothing.
			if resolved == nil {
				continue
			}
			value = resolved
		}
		visible[declared.Key] = value
		built.jsonFields[declared.Key] = declared.Kind == property.KindJSON
	}

	built.shown = visible

	resourceKey, operationKey := description.Cascade.Keys()
	for _, declared := range definition.Parameters {
		value, present := visible[declared.Key]
		if !present {
			continue
		}
		// The cascade is applied where the operation is chosen, so a later
		// property's routing still overrides it — the same ordering the
		// per-option form has.
		if description.Cascade != nil && declared.Key == operationKey {
			resource := stringOf(visible[resourceKey])
			operation := stringOf(value)
			routed, found := description.Cascade.Routes[resource][operation]
			if !found {
				return plan{}, fmt.Errorf("no request is declared for resource %q operation %q", resource, operation)
			}
			if routed.Native {
				// Execute hands a native operation to its handler before a
				// plan is built, reading the resource and operation as
				// authored. Reaching here means an expression in either
				// resolved to it, item by item, and a native operation is
				// chosen once for the node: it has to be fixed.
				return plan{}, fmt.Errorf("resource %q operation %q is run by this server's own code, so the resource and operation "+
					"must be fixed values for it, not expressions", resource, operation)
			}
			if err := built.apply(routed, value, visible, item, base); err != nil {
				return plan{}, fmt.Errorf("resource %q operation %q: %w", resource, operation, err)
			}
		}
		if routing, found := description.Properties[declared.Key]; found {
			if err := built.apply(routing, value, visible, item, base); err != nil {
				return plan{}, fmt.Errorf("property %q: %w", declared.Key, err)
			}
		}
		options, found := description.Options[declared.Key]
		if !found {
			continue
		}
		for _, selected := range selectedValues(value) {
			routing, found := options[selected]
			if !found {
				continue
			}
			if err := built.apply(routing, value, visible, item, base); err != nil {
				return plan{}, fmt.Errorf("property %q option %q: %w", declared.Key, selected, err)
			}
		}
	}
	return built, nil
}

// apply folds one routing object into the plan.
func (built *plan) apply(routing Routing, value any, visible map[string]any, item workflow.Item, base expression.Context) error {
	// `$value` is bound to the property this routing belongs to, so a request
	// template and a send template written on the same property see the same
	// value.
	evaluate := templateEvaluator(withValue(base, value))
	if routing.Request != nil {
		if err := built.request.merge(*routing.Request, evaluate); err != nil {
			return err
		}
	}
	if routing.Send != nil {
		if err := built.send(*routing.Send, value, item, evaluate); err != nil {
			return err
		}
	}
	for _, instruction := range routing.Sends {
		// A parameter that is not currently shown is not sent. A node keeps
		// the parameters of every resource it has ever been set to, and an
		// operation that named one of those by accident would otherwise post
		// it to an endpoint that never asked for it.
		source, shown := visible[instruction.From]
		if !shown {
			continue
		}
		if built.jsonFields[instruction.From] && instruction.Value == "" && (instruction.Type == "" || instruction.Type == "body") {
			source = parsedJSON(source)
		}
		if err := built.send(instruction, source, item, templateEvaluator(withValue(base, source))); err != nil {
			return fmt.Errorf("sends %q: %w", instruction.From, err)
		}
	}
	if routing.Output != nil {
		built.postReceive = append(built.postReceive, routing.Output.PostReceive...)
		if routing.Output.MaxResults > 0 {
			built.maxResults = routing.Output.MaxResults
		}
	}
	if routing.Operations != nil && routing.Operations.Pagination != nil {
		built.pagination = routing.Operations.Pagination
	}
	if routing.Wait != nil {
		built.wait = routing.Wait
	}
	return nil
}

// parsedJSON is the list or object that a JSON field holds as text. The editor
// stores a fixed value parsed, but an expression such as
// {"url": "{{ $json.link }}"} gives text, and so does a workflow from n8n. The
// service takes a list or an object there, not a text that spells one. Any
// other text is what it says and stays as it is.
func parsedJSON(value any) any {
	text, ok := value.(string)
	if !ok {
		return value
	}
	trimmed := strings.TrimSpace(text)
	if !strings.HasPrefix(trimmed, "{") && !strings.HasPrefix(trimmed, "[") {
		return value
	}
	decoder := json.NewDecoder(strings.NewReader(trimmed))
	// A long ID stays the digits it was written with.
	decoder.UseNumber()
	var parsed any
	if decoder.Decode(&parsed) != nil {
		return value
	}
	if _, err := decoder.Token(); err != io.EOF {
		return value
	}
	return parsed
}

// send places one property's value into the body or the query string.
func (built *plan) send(instruction Send, value any, item workflow.Item, evaluate func(any) (any, error)) error {
	if strings.TrimSpace(instruction.Property) == "" {
		return fmt.Errorf("send needs a destination property")
	}
	if instruction.Type == "binary" {
		// The parameter names a binary property on the item, not a value.
		name, _ := value.(string)
		if strings.TrimSpace(name) == "" {
			// A cleared field names no file.
			return nil
		}
		reference, attached := item.Binary[strings.TrimSpace(name)]
		if !attached {
			return fmt.Errorf("the item has no binary property %q to upload", name)
		}
		if instruction.Value != "" {
			named, err := evaluate(instruction.Value)
			if err != nil {
				return err
			}
			if text, _ := named.(string); strings.TrimSpace(text) != "" {
				reference.FileName = strings.TrimSpace(text)
			}
		}
		if built.files == nil {
			built.files = map[string]workflow.BinaryRef{}
		}
		built.files[instruction.Property] = reference
		return nil
	}
	sent := value
	if instruction.Value != "" {
		// The evaluator has `$value` bound to this property, so `{{ $value }}`
		// and `{{ $value.trim() }}` both work.
		rewritten, err := evaluate(instruction.Value)
		if err != nil {
			return err
		}
		sent = rewritten
	}

	destination := &built.request.Body
	switch instruction.Type {
	case "query":
		destination = &built.request.Query
	case "path":
		destination = &built.request.Path
	}
	if *destination == nil {
		*destination = map[string]any{}
	}
	dotted := instruction.PropertyInDotNotation == nil || *instruction.PropertyInDotNotation
	setPath(*destination, instruction.Property, sent, dotted)
	if instruction.DropWhenRefused != "" {
		built.drops = append(built.drops, drop{key: instruction.Property, query: instruction.Type == "query", words: instruction.DropWhenRefused})
	}
	return nil
}

// drop is a value to leave out when the service refuses the request with words.
type drop struct {
	key   string
	query bool
	words string
}

// withoutRefused takes out what the answer says was refused, and reports
// whether anything was. The maps are the attempt's own.
func withoutRefused(attempt *Request, drops []drop, contents []byte) bool {
	dropped := false
	answer := strings.ToLower(string(contents))
	for _, candidate := range drops {
		values := attempt.Body
		if candidate.query {
			values = attempt.Query
		}
		if _, sent := values[candidate.key]; sent && strings.Contains(answer, strings.ToLower(candidate.words)) {
			delete(values, candidate.key)
			dropped = true
		}
	}
	return dropped
}

// merge folds an override into the effective request.
//
// Scalars replace; maps merge key by key. That is the difference between an
// operation choosing its own URL — which must replace the default — and an
// operation adding a header, which must not erase the defaults' headers.
func (request *Request) merge(override Request, evaluate func(any) (any, error)) error {
	for _, field := range []struct {
		into *string
		from string
	}{
		{&request.Method, override.Method},
		{&request.BaseURL, override.BaseURL},
		{&request.URL, override.URL},
	} {
		if field.from == "" {
			continue
		}
		resolved, err := evaluate(field.from)
		if err != nil {
			return err
		}
		*field.into = stringOf(resolved)
	}
	for _, pair := range []struct {
		into *map[string]any
		from map[string]any
	}{
		{&request.Headers, override.Headers},
		{&request.Query, override.Query},
		{&request.Body, override.Body},
		{&request.Path, override.Path},
	} {
		if len(pair.from) == 0 {
			continue
		}
		if *pair.into == nil {
			*pair.into = map[string]any{}
		}
		for key, value := range pair.from {
			resolved, err := evaluate(value)
			if err != nil {
				return fmt.Errorf("%s: %w", key, err)
			}
			(*pair.into)[key] = resolved
		}
	}
	return nil
}

// resolveTemplates evaluates every template in a request in place.
//
// Only the pack's own strings ever pass through here. A value a `routing.send`
// already placed is concrete data — often the user's own message text — and
// re-evaluating it would turn a message containing `{{` into a parse error, or
// worse, into an expression.
func (request *Request) resolveTemplates(evaluate func(any) (any, error)) error {
	for _, field := range []*string{&request.Method, &request.BaseURL, &request.URL} {
		if *field == "" {
			continue
		}
		resolved, err := evaluate(*field)
		if err != nil {
			return err
		}
		*field = stringOf(resolved)
	}
	for _, values := range []map[string]any{request.Headers, request.Query, request.Body, request.Path} {
		for key, value := range values {
			resolved, err := evaluate(value)
			if err != nil {
				return fmt.Errorf("%s: %w", key, err)
			}
			values[key] = resolved
		}
	}
	return nil
}

func cloneRequest(source Request) Request {
	cloned := Request{Method: source.Method, BaseURL: source.BaseURL, URL: source.URL, IdempotencyHeader: source.IdempotencyHeader}
	cloned.Headers = cloneAnyMap(source.Headers)
	cloned.Query = cloneAnyMap(source.Query)
	cloned.Body = cloneAnyMap(source.Body)
	cloned.Path = cloneAnyMap(source.Path)
	return cloned
}

func cloneAnyMap(source map[string]any) map[string]any {
	if source == nil {
		return nil
	}
	cloned := make(map[string]any, len(source))
	for key, value := range source {
		cloned[key] = value
	}
	return cloned
}

// parameterValue reads a property's value, falling back to its declared
// default.
//
// The fallback is not a convenience: a declarative node's routing is written
// against the value the editor shows, and the editor shows the default for a
// property the user never touched. Skipping those would send a request missing
// exactly the fields nobody had to think about.
func parameterValue(declared node.PropertyDefinition, parameters map[string]any) (value any, fromDefault, present bool) {
	if stored, carried := parameters[declared.Key]; carried && stored != nil {
		return stored, false, true
	}
	if declared.Default == nil {
		return nil, false, false
	}
	return declared.Default, true, true
}

// resolveDefault evaluates a declared default that is itself an expression.
func resolveDefault(key string, value any, base expression.Context) (any, error) {
	if !expression.IsExpression(value) {
		return value, nil
	}
	resolved, err := expression.Resolve(map[string]any{key: value}, base)
	if err != nil {
		return nil, err
	}
	return resolved[key], nil
}

// selectedValues reads which options are selected, for options and multiOptions
// alike.
func selectedValues(value any) []string {
	switch typed := value.(type) {
	case string:
		return []string{typed}
	case []string:
		return typed
	case []any:
		selected := make([]string, 0, len(typed))
		for _, entry := range typed {
			if text, ok := entry.(string); ok {
				selected = append(selected, text)
			}
		}
		return selected
	default:
		return nil
	}
}

// setPath writes into a nested map, creating the objects along the way.
//
// With dot notation off, the key is written whole — a destination genuinely
// named `user.name` is a real thing an API can want, and guessing wrong there
// silently sends a differently shaped body.
func setPath(target map[string]any, path string, value any, dotted bool) {
	if !dotted || !strings.Contains(path, ".") {
		target[path] = value
		return
	}
	segments := strings.Split(path, ".")
	current := target
	for _, segment := range segments[:len(segments)-1] {
		next, ok := current[segment].(map[string]any)
		if !ok {
			next = map[string]any{}
			current[segment] = next
		}
		current = next
	}
	current[segments[len(segments)-1]] = value
}

// templateEvaluator resolves a routing template against one item.
//
// Only strings are templates. A number, a boolean or an already-structured
// object in routing metadata is data and is passed through: running it through
// the expression evaluator would turn a body value of `{{`, which some APIs
// genuinely take, into a parse error.
func templateEvaluator(base expression.Context) func(any) (any, error) {
	return func(value any) (any, error) {
		text, ok := value.(string)
		if !ok {
			return value, nil
		}
		return expression.Evaluate(text, base)
	}
}

// withValue rebinds `$value` for one `routing.send` template.
func withValue(base expression.Context, value any) expression.Context {
	base.Value = value
	return base
}
