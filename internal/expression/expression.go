package expression

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
)

// ExecutionContext is the `$execution` root: identity a parameter may read
// without reaching into runtime internals.
type ExecutionContext struct {
	ID   string
	Mode string
	// Test is true for a run its caller marked as a trial
	// ($execution.test): a host API may answer without acting.
	Test bool
	// ResumeURL is the per-run machine resume link ($execution.resumeUrl),
	// minted before the graph runs so a workflow can send it before
	// suspending. Empty when the service composed no links.
	ResumeURL string
	// ApprovalURL is the human page for the same token
	// ($execution.approvalUrl). Empty alongside ResumeURL.
	ApprovalURL string
	// ResumeFormURL is the hosted form page for the same token
	// ($execution.resumeFormUrl), the link n8n workflows send so a person
	// can fill in the form a Wait node is waiting on. Empty alongside
	// ResumeURL.
	ResumeFormURL string
}

// PreviousNode is the `$prevNode` root: which output of which run of which node
// handed the item over.
type PreviousNode struct {
	Name        string
	OutputIndex int
	RunIndex    int
}

// Page is what the settings for the pages of an HTTP Request read.
type Page struct {
	// Response is the last answer: body, headers, statusCode and statusMessage.
	// It is empty before the first request.
	Response map[string]any
	// Request is the last request: url, qs, headers and body. What a credential
	// put on it is not in there.
	Request map[string]any
	// Count is how many pages have been fetched.
	Count int
}

// Memory is how a run counts what its expressions make. Either may be nil.
type Memory struct {
	// Keep is told of each result Resolve puts into the parameters, and may
	// refuse it. lent takes as many bytes for it as there are of what was borrowed
	// to make it, gives the rest back, and answers how many that is.
	Keep func(result any, lent func(bytes int64) int64) error
	// Borrow is asked for the memory of an expression that makes much, before it
	// does. settle gives it back, but for what the result takes of it, and answers
	// how much that is. It may wait: leave is called before that, and what it
	// returns after it.
	Borrow func(leave func() (back func()), bytes int64) (settle func(result int64) (kept int64), err error)
}

// Context supplies the approved expression roots. Anything absent here is
// unreachable from a parameter by construction.
type Context struct {
	// JSON is the current item, exposed as `$json`.
	JSON map[string]any
	// Binary is the metadata of the current item's files, exposed as `$binary`:
	// workflow.Item.FileMetadata, never contents or anything to find them by.
	Binary map[string]any
	// Input is every item on each input port, exposed as `$input`.
	Input map[string][]map[string]any
	// InputFiles is Binary for each item of Input. A port none of whose items
	// has a file may be left out.
	InputFiles map[string][]map[string]any
	// Lists is shared by the contexts of one node's items, which read the same
	// lists. Nil makes each anew.
	Lists *Lists
	// Results counts what the expressions of the whole run hand back. Nil counts
	// nothing.
	Results *Results
	// Done ends an evaluation that is still running, or waiting, when the node's
	// time is up or its run is cancelled. Nil never does.
	Done <-chan struct{}
	// Nodes maps a node's display name to its last output item, `$node`.
	Nodes map[string]map[string]any
	// Memory, if set, counts what the expressions make for the run.
	Memory *Memory
	// all is the evaluation this is the context of.
	all *evaluation
	// Env is the allowlisted environment, `$env`. The runtime decides what
	// enters this map; the evaluator never reads os.Environ itself.
	Env       map[string]string
	Execution ExecutionContext
	// NodeItems is every completed node's output with its `json` wrapper,
	// backing `$('Name')` and `$node["Name"].json.…`.
	NodeItems map[string]NodeItem
	// NodeBranches is, by name, the output of each node in NodeItems that the
	// node being evaluated is connected to. `$('Name').all()`, `.first()` and
	// `.last()` read that output, as n8n's do; a node missing from it is read
	// at its first output.
	NodeBranches map[string]int
	// Previous is the node the current item came from, `$prevNode`. Nil for a node
	// that nothing leads to.
	Previous *PreviousNode
	// At is the context of another item of this node, which `$item(index)` reads.
	// Nil leaves the index in Input to answer, with other nodes read by position.
	At func(index int) Context
	// Workflow is the `$workflow` root, including the timezone the clock reads.
	Workflow WorkflowContext
	// ItemIndex is the current item's position, `$itemIndex`.
	ItemIndex int
	// RunIndex is which run of the current node this is, `$runIndex`.
	RunIndex int
	// Vars is the workflow's static variables, `$vars`. Empty when the runtime
	// keeps none, which is the current state of the product; the root exists so
	// a workflow written against n8n fails on a missing *key* rather than on a
	// missing root.
	Vars map[string]any
	// KeepUndefined hands back Undefined for a lone expression whose value does
	// not exist, in place of the null a JSON parameter holds. A comparison asks
	// for it: `$json.stock < 5` is false for an item without a stock, and true
	// for one whose stock is null.
	KeepUndefined bool
	// Missing, when it is given, is set once a value that is not there went into a
	// text or was left out of an object: `'docs-' + $json.tenant` is a text all the
	// same, and a caller that looks something up by it has to know.
	Missing *bool
	// KeepJSDate hands back a JSDate for a lone expression that is a `new Date()`,
	// in place of its text. A step asks for it that stores days.
	KeepJSDate bool
	// Now fixes the clock for `$now` and `$today`, so one evaluation of a
	// parameter tree sees a single instant and a test can pin it.
	Now time.Time
	// Timezone is the IANA zone the clock reads when Now is not pinned:
	// the workflow's settings.timezone.
	Timezone string
	// AllowFromAI permits `$fromAI`, which is only meaningful in a parameter an
	// AI agent fills. Anywhere else it is a clear error rather than a value,
	// or an author will use it in an HTTP URL and get something meaningless.
	AllowFromAI bool
	// FromAIArguments is what an AI agent supplied for the one tool call this
	// parameter tree serves. When it is set, `$fromAI('key', …)` evaluates to
	// that argument — a value the expression computes with, never text the
	// evaluator parses — or to the call's own default when the agent left the
	// key out; a key with neither is an error naming it. Nil keeps AllowFromAI
	// deciding, as before.
	//
	// It exists so a tool that writes can hand the agent's arguments to an
	// author's expression without splicing them into its source: spliced text
	// runs as code, and `$execution`, `$env` and every upstream node's output
	// are one argument away.
	FromAIArguments map[string]any
	// Tool is the tool call a person is being asked about, `$tool`: its name
	// and the parameters the agent wants to give it. Nil anywhere else, where
	// the root is an error.
	Tool map[string]any
	// Page is how far an HTTP Request that fetches page by page has come:
	// `$response`, `$request` and `$pageCount`. Nil anywhere else, where the
	// roots are an error.
	Page *Page

	// --- Declarative routing ------------------------------------------------
	//
	// Two roots that exist for one caller: the interpreter in
	// `internal/routing`, which resolves a node pack's request templates. They
	// are deliberately absent from Roots(), so the editor never offers them and
	// no user-authored expression is written against them.
	//
	// The alternative was a second, private evaluator for routing templates.
	// That would have been a second attack surface over tenant-authored data
	// and would have drifted from this one within a release; two extra roots on
	// the single evaluator keep the property that a parameter can never become
	// code.

	// Parameters is the node's own already-resolved parameters, `$parameter`.
	Parameters map[string]any
	// Value is the property being sent, `$value`. It is what a `routing.send`
	// template rewrites — `{{ $value.trim() }}` — and is meaningless outside
	// one, which is why it is gated with the other two.
	Value any
	// Credentials is the **non-secret** half of the node's credential,
	// `$credentials` — a base URL, never a token. The filtering happens at the
	// caller, from the credential type's own field descriptors, so a type this
	// evaluator has never heard of exposes nothing rather than everything.
	Credentials map[string]string
	// AllowRouting permits the two roots above. Without it they are an error
	// naming where they are valid, rather than resolving to an empty map and
	// letting a template silently produce a URL with a hole in it.
	AllowRouting bool

	// ParameterLabel names a place in the node's parameter tree the way the
	// editor labels it, for the error Resolve returns when an expression
	// there fails: `Fields to Set → x` rather than
	// `assignments.assignments[0].value`. It is given the failing template
	// too, so a labeller can decline a tree that is not the one it labels — an
	// agent's request reused for its tool's parameters. Empty, or a nil
	// function, keeps the stored path. The runner sets it from the node's
	// definition.
	ParameterLabel func(path []any, template string) string
}

const (
	modeKey        = "mode"
	valueKey       = "value"
	expressionMode = "expression"
)

// IsExpression reports whether a parameter value is the explicit expression
// marker `{"mode":"expression","value":"…"}`.
//
// Requiring the marker means a fixed string that happens to contain `{{ }}` is
// still data. Nothing is evaluated by accident.
func IsExpression(value any) bool {
	object, ok := value.(map[string]any)
	if !ok {
		return false
	}
	if mode, _ := object[modeKey].(string); mode != expressionMode {
		return false
	}
	_, isString := object[valueKey].(string)
	return isString
}

// Resolve evaluates every expression marker in a parameter tree and returns a
// plain value tree. Fixed values pass through untouched.
//
// A failure is a *ParameterError naming the parameter the expression sits in,
// by its label when the context carries ParameterLabel.
func Resolve(parameters map[string]any, ctx Context) (map[string]any, error) {
	ctx.stopClock()
	resolved := make(map[string]any, len(parameters))
	for key, value := range parameters {
		evaluated, err := resolveValue(value, ctx, []any{key})
		if err != nil {
			return nil, err
		}
		resolved[key] = evaluated
	}
	return resolved, nil
}

func resolveValue(value any, ctx Context, path []any) (any, error) {
	if IsExpression(value) {
		marker := value.(map[string]any)
		template, _ := marker[valueKey].(string)
		evaluated, room, err := evaluate(template, ctx)
		if err != nil {
			room.giveBack()
			return nil, ctx.parameterError(path, template, err)
		}
		if ctx.Memory != nil && ctx.Memory.Keep != nil {
			err = ctx.Memory.Keep(evaluated, room.keep)
		}
		room.giveBack()
		if err != nil {
			return nil, err
		}
		if text, isText := evaluated.(string); isText {
			if kind, _ := marker[property.ExpressionAs].(string); kind != "" {
				if settled, ok := property.ReadText(property.Kind(kind), text); ok {
					return settled, nil
				}
			}
		}
		return evaluated, nil
	}
	switch typed := value.(type) {
	case map[string]any:
		resolved := make(map[string]any, len(typed))
		for key, nested := range typed {
			evaluated, err := resolveValue(nested, ctx, appendPath(path, key))
			if err != nil {
				return nil, err
			}
			resolved[key] = evaluated
		}
		return resolved, nil
	case []any:
		resolved := make([]any, len(typed))
		for index, nested := range typed {
			evaluated, err := resolveValue(nested, ctx, appendPath(path, index))
			if err != nil {
				return nil, err
			}
			resolved[index] = evaluated
		}
		return resolved, nil
	default:
		return value, nil
	}
}

// appendPath extends a path without sharing its backing array with a sibling.
func appendPath(path []any, step any) []any {
	extended := make([]any, len(path), len(path)+1)
	copy(extended, path)
	return append(extended, step)
}

// ParameterError is an expression that failed in one parameter of a node,
// with where in the parameter tree it sits.
//
// The path is the parameter's own key followed by the keys and list
// positions below it — `assignments`, `assignments`, 0, `value` for the
// first row of a Set node — which is how the tree is stored and not how
// anybody reads it. Label is the same place as the editor names it
// (`Fields to Set → x`), when the context could say; the message uses it and
// falls back to the dotted path.
type ParameterError struct {
	Path  []any
	Label string
	Err   error
}

func (err *ParameterError) Error() string {
	name := err.Label
	if name == "" {
		name = PathString(err.Path)
	}
	return fmt.Sprintf("parameter %q: %v", name, err.Err)
}

func (err *ParameterError) Unwrap() error { return err.Err }

// PathString renders a parameter path the way a JSON reader writes it:
// `assignments.assignments[0].value`.
func PathString(path []any) string {
	var builder strings.Builder
	for index, step := range path {
		switch typed := step.(type) {
		case int:
			fmt.Fprintf(&builder, "[%d]", typed)
		default:
			if index > 0 {
				builder.WriteByte('.')
			}
			fmt.Fprint(&builder, typed)
		}
	}
	return builder.String()
}

// parameterError wraps an expression's failure with the parameter it sits in.
func (ctx Context) parameterError(path []any, template string, cause error) error {
	failure := &ParameterError{Path: path, Err: cause}
	failure.Label = ctx.label(path, template)
	return failure
}

// label is ParameterLabel's name for a place, or "" when it has none. The
// label only dresses an error that is already being returned, so a labeller
// that panics costs the label, never the run: the error keeps the stored
// path, and the node fails with the expression's own cause.
func (ctx Context) label(path []any, template string) (named string) {
	if ctx.ParameterLabel == nil {
		return ""
	}
	defer func() {
		if recover() != nil {
			named = ""
		}
	}()
	return ctx.ParameterLabel(path, template)
}

// Evaluate resolves `{{ … }}` segments in a template.
//
// A template that is exactly one expression returns that value with its type
// intact, so a number stays a number and a date stays a date a node can use. A
// template mixing text and expressions returns a string.
func Evaluate(template string, ctx Context) (any, error) {
	value, room, err := evaluate(template, ctx)
	room.giveBack()
	return value, err
}

// evaluate is Evaluate, whose value is still counted in room. The caller gives
// that back, also after an error.
func evaluate(template string, ctx Context) (any, *room, error) {
	segments, err := split(template)
	if err != nil {
		return nil, nil, err
	}
	all := newEvaluation(&ctx)
	defer all.leave()
	value, err := all.whole(segments)
	if err == nil {
		err = all.refusal()
	}
	return value, all.room, err
}

// whole is the value of a template.
func (all *evaluation) whole(segments []segment) (any, error) {
	if len(segments) == 1 && segments[0].isExpression {
		value, err := all.value(segments[0].text)
		if err != nil {
			return nil, err
		}
		switch typed := value.(type) {
		case undefinedValue:
			// A lone expression that resolved to nothing is null, which is what
			// a JSON parameter can actually carry.
			if all.ctx.KeepUndefined {
				return Undefined, nil
			}
			return nil, nil
		case dateValue:
			// A date never escapes as the evaluator's own struct: the Set node
			// marshalled it to "{}" and the DateTime and IF nodes refused it.
			// time.Time is what those nodes already accept, and it marshals as
			// an ISO timestamp with an offset.
			if typed.invalid != nil {
				return nil, typed.invalid
			}
			return typed.at, nil
		case *jsDate:
			if all.ctx.KeepJSDate && typed.valid() {
				return JSDate{At: typed.local(), Text: jsString(typed.json())}, nil
			}
			return typed.json(), nil
		}
		return (&copying{all: all, whole: value}).plainValue(value)
	}

	text, err := all.render(segments, nil)
	if err != nil {
		return nil, err
	}
	return text, nil
}

// render is a template as text: its literal text, through literal where that is
// given, and each expression's value in its place.
func (all *evaluation) render(segments []segment, literal func(string) string) (string, error) {
	var builder strings.Builder
	nulls := nullsIn{segments: segments, always: all.ctx.Workflow.NullsAsText}
	for index, segment := range segments {
		if !segment.isExpression {
			if literal != nil {
				segment.text = literal(segment.text)
			}
			if err := all.write(&builder, segment.text); err != nil {
				return "", err
			}
			continue
		}
		text, null, err := all.text(segment.text, builder.Len())
		if err != nil {
			return "", err
		}
		if null && nulls.written(index) {
			text = "null"
		}
		if err := all.refusal(); err != nil {
			return "", err
		}
		if err := all.write(&builder, text); err != nil {
			return "", err
		}
	}
	return builder.String(), all.kept(builder.Len())
}

// nullsIn is where in a template a null is written as such. In a text for people it is
// nothing, as in n8n, and no customer is greeted as "null". A JSON text needs it: one
// that begins with { or [ and ends with } or ], as the author wrote it. There it is a
// value, unless it stands between quotes, which is a text again.
type nullsIn struct {
	segments []segment
	// always is set for a workflow from before this was so.
	always bool
	// looked says whether json is known, and quoted whether a quote is open before
	// the segment at.
	looked, json, quoted bool
	at                   int
}

func (nulls *nullsIn) written(index int) bool {
	if nulls.always {
		return true
	}
	if !nulls.looked {
		first, last := nulls.segments[0], nulls.segments[len(nulls.segments)-1]
		start, end := strings.TrimSpace(first.text), strings.TrimSpace(last.text)
		nulls.looked = true
		nulls.json = !first.isExpression && !last.isExpression &&
			(strings.HasPrefix(start, "{") && strings.HasSuffix(end, "}") || strings.HasPrefix(start, "[") && strings.HasSuffix(end, "]"))
	}
	if !nulls.json {
		return false
	}
	for ; nulls.at < index; nulls.at++ {
		if nulls.segments[nulls.at].isExpression {
			continue
		}
		text := nulls.segments[nulls.at].text
		for at := 0; at < len(text); at++ {
			switch text[at] {
			case '"':
				nulls.quoted = !nulls.quoted
			case '\\':
				at++
			}
		}
	}
	return !nulls.quoted
}

// write puts text behind what is written already. That moves where there is no room
// left behind it, and much text is borrowed for first.
func (all *evaluation) write(builder *strings.Builder, text string) error {
	before := builder.Len()
	if before+len(text) >= largeCopy && builder.Cap()-before < len(text) && all.lends() {
		if err := all.grow(int64(all.engine.live + builder.Cap() + 2*before + len(text))); err != nil {
			return err
		}
	}
	builder.WriteString(text)
	return nil
}

type segment struct {
	text         string
	isExpression bool
	// raw is the segment exactly as written, delimiters included, so a
	// caller that rewrites the literal text can put every expression back
	// byte for byte.
	raw string
}

// plainValue converts an evaluated value into one a parameter can carry.
//
// The evaluator's own types are not parameters. `$input` is an object of ports
// with n8n's API on it, a namespace is a bag of functions, a function is not a
// value and a lineage refusal is not an item — and each of them used to reach a
// Set node as the literal `{}`, because that is what an unexported struct with
// no exported fields marshals to. `$input` was the regression: it returned the
// port map before the rewrite and returned `{}` after it.
//
// Containers are walked for the same reason, so a rule that holds for a lone
// expression holds one level down. A refusal inside a container cannot reach
// here — the evaluator raises it where it is produced — and the marker the
// runtime attaches to a node view is dropped rather than written as null.
func (copying *copying) plainValue(value any) (any, error) {
	switch typed := value.(type) {
	case nil, undefinedValue:
		return nil, nil
	case inputSource:
		return typed.plain(), nil
	case envSource:
		return fieldsOfEnv(typed), nil
	case namespaceValue:
		// JSON's own encoding of a namespace is `{}`: every member is a
		// function, which JSON cannot carry. Producing that deliberately is the
		// point — it is no longer an accident of Go's reflection.
		return map[string]any{}, nil
	case closure:
		return nil, fmt.Errorf("a function is not a parameter value")
	case *pattern:
		return nil, fmt.Errorf("a regular expression is not a parameter value")
	case *jsDate:
		return typed.json(), nil
	case lineageError:
		return nil, fmt.Errorf("%s", typed.reason)
	case *duration, *interval:
		return jsString(typed), nil
	case dateValue:
		if typed.invalid != nil {
			return nil, typed.invalid
		}
		// A date keeps its own type inside a container because it knows how to
		// marshal as an ISO timestamp.
		typed.inItem = true
		// What setLocale chose is for the text made here, and JSON has no place for it.
		typed.locale = ""
		return typed, nil
	case time.Time, FromAIRequest:
		// The agent's marker is a plain struct.
		return value, nil
	case float64:
		// JSON cannot carry NaN or Infinity. JavaScript's own encoding of them
		// is null, which is also what a workflow that divides by a zero count
		// should find in its item rather than an execution that fails after its
		// side effects.
		if math.IsNaN(typed) || math.IsInf(typed, 0) {
			return nil, nil
		}
		// JSON in JavaScript has no negative zero, and Go's writes one as -0. Adding
		// zero makes it the other.
		return typed + 0, nil
	case []any:
		if err := copying.add(listSize(typed)); err != nil {
			return nil, err
		}
		values := make([]any, len(typed))
		for index, entry := range typed {
			converted, err := copying.plainValue(entry)
			if err != nil {
				return nil, err
			}
			values[index] = converted
		}
		return values, nil
	case map[string]any:
		if err := copying.add(runmemory.MapOf(len(typed))); err != nil {
			return nil, err
		}
		fields := make(map[string]any, len(typed))
		for key, entry := range members(typed) {
			switch entry.(type) {
			case lineageError, undefinedValue:
				copying.all.ctx.dropsMember(entry)
				// An absent value is left out, as JSON.stringify leaves it out:
				// `{ reason: $json.missing }` sends no reason, not a null one.
				continue
			}
			converted, err := copying.plainValue(entry)
			if err != nil {
				return nil, err
			}
			fields[key] = converted
		}
		return fields, nil
	default:
		return value, nil
	}
}

// Bodies returns the source of each `{{ … }}` segment of a template, in order
// and split exactly as Evaluate splits it. The text around them is literal:
// it is rendered as written, and nothing in it is evaluated.
//
// For a caller that reads what an expression will run without running it —
// the $fromAI calls an agent tool offers the model are the calls its
// expressions evaluate, not every one written in their text.
func Bodies(template string) ([]string, error) {
	segments, err := split(template)
	if err != nil {
		return nil, err
	}
	bodies := make([]string, 0, len(segments))
	for _, segment := range segments {
		if segment.isExpression {
			bodies = append(bodies, segment.text)
		}
	}
	return bodies, nil
}

// split separates literal text from `{{ … }}` expressions. An unterminated
// opener is an error rather than literal text, so a typo surfaces at save time
// instead of silently sending braces to an upstream API.
func split(template string) ([]segment, error) {
	room := 3
	if strings.HasPrefix(template, "{{") {
		// Most often one expression and nothing else.
		room = 1
	}
	segments := make([]segment, 0, room)
	rest := template
	for {
		start := strings.Index(rest, "{{")
		if start < 0 {
			if rest != "" {
				segments = append(segments, segment{text: rest, raw: rest})
			}
			break
		}
		if start > 0 {
			segments = append(segments, segment{text: rest[:start], raw: rest[:start]})
		}
		remainder := rest[start+2:]
		end, found := closingBraces(remainder[:min(len(remainder), maxExpressionBytes+len("}}"))])
		if !found {
			if len(remainder) > maxExpressionBytes {
				return nil, fmt.Errorf("expression is longer than %d KiB, or is missing its closing }}", maxExpressionBytes>>10)
			}
			return nil, fmt.Errorf("expression is missing its closing }}")
		}
		segments = append(segments, segment{
			text: strings.TrimSpace(remainder[:end]), isExpression: true, raw: rest[start : start+2+end+2],
		})
		rest = remainder[end+2:]
	}
	if len(segments) == 0 {
		segments = append(segments, segment{text: ""})
	}
	return segments, nil
}

// closingBraces finds where an expression body ends: the index of the `}}` that
// closes it, or false when the body never closes.
//
// Searching for the two characters is wrong, because a body is an expression
// and `}}` is ordinary text inside a string literal, a template or a nested
// object. `JSON.parse('{"a":{"b":1}}')` — the spelling a JSON request body
// needs — was cut in the middle and reported as a syntax error in the
// expression rather than as a problem with the delimiter.
//
// The scan follows the quoting rules the parser does: a quoted or backticked
// literal is skipped whole, and so are a comment and a regular expression (see
// slashes). A `${…}` inside a template ends at its own closing brace, and an
// object brace has to close before the delimiter can.
func closingBraces(text string) (int, bool) {
	depth := 0
	var seen slashes
	for index := 0; index < len(text); index++ {
		switch text[index] {
		case '\'', '"', '`':
			end, ok := skipLiteral(text, index)
			if !ok {
				return 0, false
			}
			index = end
		case '/':
			if last, skipped := seen.skip(text, 0, index); skipped {
				index = last
			}
		case '{':
			depth++
		case '}':
			if depth == 0 {
				if index+1 < len(text) && text[index+1] == '}' {
					return index, true
				}
				continue
			}
			depth--
		}
	}
	return 0, false
}

// skipLiteral returns the index of the closing quote of the string or template
// literal that starts at the given index, or false when it never closes.
func skipLiteral(text string, start int) (int, bool) {
	quote := text[start]
	for index := start + 1; index < len(text); index++ {
		switch text[index] {
		case '\\':
			index++
		case quote:
			return index, true
		case '$':
			// A template's interpolation is an expression of its own, with its
			// own braces and its own literals.
			if quote == '`' && index+1 < len(text) && text[index+1] == '{' {
				end, ok := skipInterpolation(text, index+1)
				if !ok {
					return 0, false
				}
				index = end
			}
		}
	}
	return 0, false
}

// skipInterpolation returns the index of the brace that closes the `${` at the
// given index.
func skipInterpolation(text string, open int) (int, bool) {
	depth := 0
	var seen slashes
	for index := open; index < len(text); index++ {
		switch text[index] {
		case '\'', '"', '`':
			end, ok := skipLiteral(text, index)
			if !ok {
				return 0, false
			}
			index = end
		case '/':
			if last, skipped := seen.skip(text, open+1, index); skipped {
				index = last
			}
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return index, true
			}
		}
	}
	return 0, false
}

func anyMap(source map[string]any) map[string]any {
	if source == nil {
		return map[string]any{}
	}
	return source
}
