package nodes

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/expression"
)

// The HTTP Request Tool's JSON fields — jsonQuery, jsonHeaders and a JSON or
// form body written as JSON text — are rendered as text and then parsed. A
// template like {"q": "{{ $fromAI('q') }}"} put the model's value into that
// text before it was parsed, so a value such as `a", "api_key": "evil` added a
// query parameter, and in jsonHeaders it set any header, Authorization
// included. The model's values are data: here they can fill a value the
// template placed them in, and never add, remove or rename a key, leave their
// string, or set a header the template did not name.
//
// Each such field is rendered twice more with placeholder values in place of
// the model's, which shows the JSON the author wrote and where every $fromAI
// value lands in it:
//
//   - When the template only places the values (it does not compute with
//     them), the request is the placeholder rendering with each placeholder
//     replaced by the model's value, escaped for where it sits: inside a JSON
//     string as string content, and a number or boolean placeholder only by a
//     number or a boolean. A quote, a backslash or a newline is then just part
//     of the value.
//   - When the template transforms a value (`.toUpperCase()`), the request is
//     the real rendering, accepted only if it has exactly the placeholder
//     rendering's keys and lists, the same value wherever the template fixed
//     one, no repeated key, and a string or number where a model value
//     landed. A value the template computes something else from (its length,
//     arithmetic) is not recognisable there, so the field is refused.
//
// A placeholder rendering that is not valid JSON means a value sits outside
// any JSON string or number position; it is refused by name, since where it
// lands cannot be known.

// toolFromAICall is one HTTP Request Tool call: the model's values for its
// $fromAI keys and the parameters as the author wrote them, before filling.
type toolFromAICall struct {
	arguments map[string]any
	template  map[string]any
}

// fromAIPlaceholders is one set of stand-in values, one per $fromAI key. The
// two sets differ in every character a transformation could change, so a
// template that computes with a value renders the sets differently.
type fromAIPlaceholders struct {
	values map[string]any
	// text is each key's placeholder as it appears in rendered text.
	text map[string]string
	// numeric reports the keys whose placeholder is a number.
	numeric map[string]bool
}

// fromAINumberBase keeps a numeric placeholder an exact integer below 2^53,
// so any expression engine prints it digit for digit.
const fromAINumberBase = 7301934000000000

func newFromAIPlaceholders(calls []ai.FromAIArgument, set string) fromAIPlaceholders {
	keys := make([]string, 0, len(calls))
	types := make(map[string]string, len(calls))
	for _, call := range calls {
		if _, seen := types[call.Key]; !seen {
			keys = append(keys, call.Key)
		}
		types[call.Key] = call.Type
	}
	sort.Strings(keys)
	placeholders := fromAIPlaceholders{
		values: make(map[string]any, len(keys)), text: make(map[string]string, len(keys)), numeric: map[string]bool{},
	}
	for index, key := range keys {
		switch types[key] {
		case "number", "boolean":
			// The second set flips the sign, and a boolean's goes to zero, so
			// a comparison or a truth test renders differently in the two.
			number := int64(fromAINumberBase) + int64(index)*16
			if set == "b" {
				number = -number
				if types[key] == "boolean" {
					number = 0
				}
			}
			placeholders.values[key] = float64(number)
			placeholders.text[key] = strconv.FormatInt(number, 10)
			placeholders.numeric[key] = true
		default:
			// Brackets no JSON text uses outside a string, letters whose case a
			// transformation would change, and nothing JSON has to escape. The
			// second set is longer, so a template that measures the value
			// renders the two differently.
			text := fmt.Sprintf("⟦fromAI-%s%d⟧", set, index)
			if set == "b" {
				text = fmt.Sprintf("⟦fromAI-second-%s%d⟧", set, index)
			}
			placeholders.values[key] = text
			placeholders.text[key] = text
		}
	}
	return placeholders
}

// replaceText swaps every placeholder of one set in text for what replace
// returns for its key, longest placeholder first so none is cut by another.
func (placeholders fromAIPlaceholders) replaceText(text string, replace func(key string) (string, error)) (string, error) {
	keys := make([]string, 0, len(placeholders.text))
	for key := range placeholders.text {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if len(placeholders.text[keys[i]]) != len(placeholders.text[keys[j]]) {
			return len(placeholders.text[keys[i]]) > len(placeholders.text[keys[j]])
		}
		return keys[i] < keys[j]
	})
	for _, key := range keys {
		if !strings.Contains(text, placeholders.text[key]) {
			continue
		}
		replacement, err := replace(key)
		if err != nil {
			return "", err
		}
		text = strings.ReplaceAll(text, placeholders.text[key], replacement)
	}
	return text, nil
}

// marks reports whether a decoded value holds one of the set's placeholders.
func (placeholders fromAIPlaceholders) marks(value any) bool {
	text, isScalar := scalarText(value)
	if !isScalar || value == nil {
		return false
	}
	// Case is ignored, so a value the template upper-cases is still known
	// as the model's, and is held to a string's place.
	lowered := strings.ToLower(text)
	for _, placeholder := range placeholders.text {
		if strings.Contains(lowered, strings.ToLower(placeholder)) {
			return true
		}
	}
	return false
}

// toolJSONFields are the fields this request will parse as JSON, by the
// switches the resolved parameters set.
func toolJSONFields(parameters map[string]any) []string {
	var fields []string
	if switchedOn(parameters["sendQuery"], false) && textValue(parameters["specifyQuery"], HTTPSpecifyKeypair) == HTTPSpecifyJSON {
		fields = append(fields, "jsonQuery")
	}
	if switchedOn(parameters["sendHeaders"], false) && textValue(parameters["specifyHeaders"], HTTPSpecifyKeypair) == HTTPSpecifyJSON {
		fields = append(fields, "jsonHeaders")
	}
	if switchedOn(parameters["sendBody"], false) {
		switch textValue(parameters["bodyType"], "json") {
		case "json", "form":
			// Body fields are encoded value by value, never parsed.
			if bodyFields, present := objectValue(parameters["bodyFields"]); !present || len(bodyFields) == 0 {
				fields = append(fields, "body")
			}
		}
	}
	return fields
}

// guardToolJSONFields checks, and where it can rebuilds, every JSON field the
// model's values reach. resolved is the real rendering; scope is the item's
// expression context with the model's values in it.
func (call *toolFromAICall) guardToolJSONFields(resolved map[string]any, scope expression.Context) error {
	for _, field := range toolJSONFields(resolved) {
		template, present := call.template[field]
		if !present {
			continue
		}
		calls, err := ai.ExtractFromAI(map[string]any{field: template})
		if err != nil {
			return err
		}
		if len(calls) == 0 {
			continue
		}
		guarded, err := call.guardField(field, template, calls, resolved[field], scope)
		if err != nil {
			return fmt.Errorf("%s: %w", field, err)
		}
		resolved[field] = guarded
	}
	return nil
}

func (call *toolFromAICall) render(field string, template any, placeholders fromAIPlaceholders, scope expression.Context) (any, error) {
	filled, err := ai.SubstituteFromAI(map[string]any{field: template}, placeholders.values)
	if err != nil {
		return nil, err
	}
	scope.FromAIArguments = placeholders.values
	rendered, err := expression.Resolve(filled, scope)
	if err != nil {
		return nil, err
	}
	return rendered[field], nil
}

func (call *toolFromAICall) guardField(field string, template any, calls []ai.FromAIArgument, real any, scope expression.Context) (any, error) {
	setA := newFromAIPlaceholders(calls, "a")
	setB := newFromAIPlaceholders(calls, "b")
	dryA, err := call.render(field, template, setA, scope)
	if err != nil {
		return nil, err
	}
	dryB, err := call.render(field, template, setB, scope)
	if err != nil {
		return nil, err
	}

	textA, isText := dryA.(string)
	if !isText {
		// An expression that returns the object itself: no text is parsed, so
		// a value cannot leave its place, but it still may not name a key.
		if err := compareFromAIShape(dryA, real, setA, false, "the object"); err != nil {
			return nil, err
		}
		return real, nil
	}
	if strings.TrimSpace(textA) == "" {
		return real, nil
	}
	structure, err := decodeStrictJSON(textA)
	if err != nil {
		return nil, fmt.Errorf("with placeholder values for its $fromAI arguments this is not valid JSON (%v), "+
			"so where the model's values land cannot be checked; put each $fromAI call inside a JSON string, "+
			"as \"{{ $fromAI('name') }}\", or where a number goes for a number argument", err)
	}
	if err := refuseFromAIKeys(structure, setA); err != nil {
		return nil, err
	}

	textB, _ := dryB.(string)
	swapped, _ := setA.replaceText(textA, func(key string) (string, error) { return setB.text[key], nil })
	if swapped == textB {
		// The template only places the values: build the request from the
		// placeholder rendering, each value escaped for where it sits.
		built, err := setA.replaceText(textA, func(key string) (string, error) {
			return fromAIJSONText(key, call.arguments[key], setA.numeric[key])
		})
		if err != nil {
			return nil, err
		}
		decoded, err := decodeStrictJSON(built)
		if err != nil {
			return nil, fmt.Errorf("the model's values did not fit the JSON template: %v", err)
		}
		if err := compareFromAIShape(structure, decoded, setA, true, "the JSON"); err != nil {
			return nil, err
		}
		return built, nil
	}

	// The template computes with a value: the real rendering, checked.
	realText, isText := real.(string)
	if !isText {
		return nil, fmt.Errorf("the model's values changed what the template renders")
	}
	decoded, err := decodeStrictJSON(realText)
	if err != nil {
		return nil, fmt.Errorf("the model's values broke the JSON template: %v", err)
	}
	if err := compareFromAIShape(structure, decoded, setA, true, "the JSON"); err != nil {
		return nil, err
	}
	return realText, nil
}

// fromAIJSONText is a model value as the text that replaces its placeholder.
// A string placeholder sits inside a JSON string, so the value is that
// string's escaped content; a number placeholder takes only a number or a
// boolean, which has no character that could leave its place.
func fromAIJSONText(key string, value any, numeric bool) (string, error) {
	if numeric {
		switch value.(type) {
		case bool, float64, float32, int, int64, int32, json.Number:
			text, _ := scalarText(value)
			if _, err := strconv.ParseFloat(text, 64); err != nil && text != "true" && text != "false" {
				return "", fmt.Errorf("tool argument %q must be a number or true/false", key)
			}
			return text, nil
		default:
			return "", fmt.Errorf("tool argument %q must be a number or true/false, not %s", key, jsonKind(value))
		}
	}
	text, isScalar := scalarText(value)
	if !isScalar || value == nil {
		encoded, err := json.Marshal(value)
		if err != nil {
			return "", fmt.Errorf("tool argument %q cannot be written as text", key)
		}
		text = string(encoded)
	}
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(text); err != nil {
		return "", fmt.Errorf("tool argument %q cannot be written as text", key)
	}
	quoted := strings.TrimSuffix(buffer.String(), "\n")
	return quoted[1 : len(quoted)-1], nil
}

// refuseFromAIKeys refuses a key built from a model value: the model fills
// values, never names what they are.
func refuseFromAIKeys(value any, placeholders fromAIPlaceholders) error {
	switch typed := value.(type) {
	case map[string]any:
		for key, nested := range typed {
			if placeholders.marks(key) {
				return fmt.Errorf("a key is built from a $fromAI value; the model may fill a value, never name a key or a header")
			}
			if err := refuseFromAIKeys(nested, placeholders); err != nil {
				return err
			}
		}
	case []any:
		for _, nested := range typed {
			if err := refuseFromAIKeys(nested, placeholders); err != nil {
				return err
			}
		}
	}
	return nil
}

// compareFromAIShape holds a rendering to the placeholder rendering's shape:
// the same keys and list lengths, the same value wherever the template fixed
// one, and — in parsed text — a string or a number where a model value went.
func compareFromAIShape(dry, real any, placeholders fromAIPlaceholders, parsed bool, where string) error {
	if keyed, isMap := dry.(map[string]any); isMap {
		for key := range keyed {
			if placeholders.marks(key) {
				return fmt.Errorf("a key is built from a $fromAI value; the model may fill a value, never name a key or a header")
			}
		}
	}
	if placeholders.marks(dry) {
		if !parsed {
			return nil
		}
		if _, isNumber := dry.(json.Number); isNumber {
			switch real.(type) {
			case json.Number, bool:
				return nil
			}
			return fmt.Errorf("the model's values changed %s: a number the template expects became %s", where, jsonKind(real))
		}
		if _, isString := real.(string); !isString {
			return fmt.Errorf("the model's values changed %s: a string the template expects became %s", where, jsonKind(real))
		}
		return nil
	}
	switch typed := dry.(type) {
	case map[string]any:
		object, isMap := real.(map[string]any)
		if !isMap || len(object) != len(typed) {
			return fmt.Errorf("the model's values changed the keys of %s", where)
		}
		for key, nested := range typed {
			value, present := object[key]
			if !present {
				return fmt.Errorf("the model's values changed the keys of %s", where)
			}
			if err := compareFromAIShape(nested, value, placeholders, parsed, where); err != nil {
				return err
			}
		}
		return nil
	case []any:
		list, isList := real.([]any)
		if !isList || len(list) != len(typed) {
			return fmt.Errorf("the model's values changed a list in %s", where)
		}
		for index := range typed {
			if err := compareFromAIShape(typed[index], list[index], placeholders, parsed, where); err != nil {
				return err
			}
		}
		return nil
	default:
		if !sameJSONScalar(dry, real) {
			return fmt.Errorf("the model's values changed a value %s fixes", where)
		}
		return nil
	}
}

func sameJSONScalar(left, right any) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	_, leftString := left.(string)
	_, rightString := right.(string)
	if leftString != rightString {
		return false
	}
	leftText, leftScalar := scalarText(left)
	rightText, rightScalar := scalarText(right)
	if !leftScalar || !rightScalar {
		return reflect.DeepEqual(left, right)
	}
	return leftText == rightText
}

// decodeStrictJSON decodes one JSON value, keeping numbers as written and
// refusing a key repeated in one object: a repeated key is how a value that
// left its string would overwrite one the template fixed.
func decodeStrictJSON(text string) (any, error) {
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	value, err := decodeStrictValue(decoder)
	if err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, fmt.Errorf("more than one JSON value")
	}
	return value, nil
}

func decodeStrictValue(decoder *json.Decoder) (any, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	delimiter, isDelimiter := token.(json.Delim)
	if !isDelimiter {
		return token, nil
	}
	switch delimiter {
	case '{':
		object := map[string]any{}
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return nil, err
			}
			key, _ := keyToken.(string)
			if _, repeated := object[key]; repeated {
				return nil, fmt.Errorf("key %q appears twice", key)
			}
			value, err := decodeStrictValue(decoder)
			if err != nil {
				return nil, err
			}
			object[key] = value
		}
		if _, err := decoder.Token(); err != nil {
			return nil, err
		}
		return object, nil
	case '[':
		list := []any{}
		for decoder.More() {
			value, err := decodeStrictValue(decoder)
			if err != nil {
				return nil, err
			}
			list = append(list, value)
		}
		if _, err := decoder.Token(); err != nil {
			return nil, err
		}
		return list, nil
	default:
		return nil, fmt.Errorf("unexpected %q", string(delimiter))
	}
}

// pinToolClock fixes `$now` for the renderings of one item, so a timestamp the
// template writes is the same in each and is not mistaken for the model's.
func pinToolClock(scope *expression.Context) {
	if scope.Now.IsZero() {
		scope.Now = time.Now()
	}
}
