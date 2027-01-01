package nodes

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The HTTP Request node's "Using JSON" query and headers and its binary body:
// n8n's `specifyQuery: json` / `specifyHeaders: json`, whose whole field may be
// an expression returning an object, and `contentType: binaryData`, which
// sends one of the item's binary properties as the request body.
const (
	// HTTPSpecifyKeypair and HTTPSpecifyJSON are the values of specifyQuery
	// and specifyHeaders, under n8n's own names.
	HTTPSpecifyKeypair = "keypair"
	HTTPSpecifyJSON    = "json"
	// HTTPBodyBinary is the bodyType that sends a binary property as it is.
	HTTPBodyBinary = "binary"
	// The values of queryParameterArrays, under n8n's own names: how a list
	// in a JSON query is written. Indices is what n8n sends when its option
	// is not set (its HTTP client's default query serialisation).
	HTTPQueryArraysIndices  = "indices"
	HTTPQueryArraysBrackets = "brackets"
	HTTPQueryArraysRepeat   = "repeat"
)

// jsonObjectParameter reads a resolved "Using JSON" field: an object an
// expression returned, or text holding a JSON object. Empty text is an empty
// object. Anything else — an array, a number, text that is not JSON — is
// refused by name, because a request sent without the parameters its author
// wrote calls a different endpoint than the one intended.
func jsonObjectParameter(value any, field string) (map[string]any, error) {
	switch typed := value.(type) {
	case nil:
		return map[string]any{}, nil
	case map[string]any:
		return typed, nil
	case string:
		if strings.TrimSpace(typed) == "" {
			return map[string]any{}, nil
		}
		decoder := json.NewDecoder(strings.NewReader(typed))
		// Numbers stay as written: a 19-digit ID must not be rounded through
		// a float on its way into the query.
		decoder.UseNumber()
		var decoded any
		if err := decoder.Decode(&decoded); err != nil {
			return nil, fmt.Errorf("%s is not valid JSON: %v", field, err)
		}
		if decoder.More() {
			return nil, fmt.Errorf("%s holds more than one JSON value; write a single object", field)
		}
		object, isObject := decoded.(map[string]any)
		if !isObject {
			return nil, fmt.Errorf("%s must be a JSON object, not %s", field, jsonKind(decoded))
		}
		return object, nil
	default:
		return nil, fmt.Errorf("%s must be a JSON object, not %s", field, jsonKind(value))
	}
}

// jsonKind names a decoded value's JSON type for an error message.
func jsonKind(value any) string {
	switch value.(type) {
	case nil:
		return "null"
	case []any:
		return "an array"
	case string:
		return "a string"
	case bool:
		return "true or false"
	case map[string]any:
		return "an object"
	case float64, json.Number, int, int64:
		return "a number"
	default:
		if _, isScalar := scalarText(value); isScalar {
			return "a number"
		}
		return fmt.Sprintf("a %T", value)
	}
}

// scalarText is a JSON scalar as the text a query or a header carries. It
// reports false for an object or an array, which have no single text form.
func scalarText(value any) (string, bool) {
	switch typed := value.(type) {
	case nil:
		return "", true
	case string:
		return typed, true
	case bool:
		return strconv.FormatBool(typed), true
	case json.Number:
		return typed.String(), true
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64), true
	case int:
		return strconv.Itoa(typed), true
	case int64:
		return strconv.FormatInt(typed, 10), true
	default:
		if at, ok := expression.DateOf(typed); ok {
			return expression.DateText(at), true
		}
		// Any other number an expression may hand back, in whatever Go
		// integer or float width it chose.
		switch reflect.ValueOf(value).Kind() {
		case reflect.Int8, reflect.Int16, reflect.Int32, reflect.Uint, reflect.Uint8,
			reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Float32:
			return fmt.Sprint(value), true
		}
		return "", false
	}
}

// sortedObjectKeys keeps the order a name is set or refused in stable, so the
// same item fails with the same message on every run.
func sortedObjectKeys(object map[string]any) []string {
	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// applyJSONQuery writes a "Using JSON" query object onto a URL's query. A
// scalar replaces any value the URL already had for that name. A list is
// written in the array format the node names, as n8n's option of the same
// name does: indices (`ids[0]=1&ids[1]=2`, n8n's default), brackets
// (`ids[]=1&ids[]=2`) or repeat (`ids=1&ids=2`); an empty list sends nothing.
// A nested object has no plain query form, so the item is refused rather than
// sent with a guessed encoding.
func applyJSONQuery(query url.Values, value any, arrayFormat string) error {
	object, err := jsonObjectParameter(value, "jsonQuery")
	if err != nil {
		return err
	}
	switch arrayFormat {
	case "", HTTPQueryArraysIndices, HTTPQueryArraysBrackets, HTTPQueryArraysRepeat:
	default:
		return fmt.Errorf("queryParameterArrays %q is not an array format; use indices, brackets or repeat", arrayFormat)
	}
	for _, key := range sortedObjectKeys(object) {
		switch typed := object[key].(type) {
		case []any:
			query.Del(key)
			for index, element := range typed {
				text, isScalar := scalarText(element)
				if !isScalar {
					return fmt.Errorf("jsonQuery: element %d of query parameter %q is %s, which a query string cannot carry; send a list of plain values", index, key, jsonKind(element))
				}
				switch arrayFormat {
				case HTTPQueryArraysRepeat:
					query.Add(key, text)
				case HTTPQueryArraysBrackets:
					query.Add(key+"[]", text)
				default:
					query.Set(key+"["+strconv.Itoa(index)+"]", text)
				}
			}
		case map[string]any:
			return fmt.Errorf("jsonQuery: query parameter %q is an object, which a query string cannot carry; send a plain value, a list of plain values, or the object as JSON text", key)
		default:
			text, _ := scalarText(typed)
			query.Set(key, text)
		}
	}
	return nil
}

// applyJSONHeaders writes a "Using JSON" headers object onto a request. A
// header holds one value, so an object, an array or null is refused by name.
func applyJSONHeaders(header http.Header, value any) error {
	object, err := jsonObjectParameter(value, "jsonHeaders")
	if err != nil {
		return err
	}
	for _, key := range sortedObjectKeys(object) {
		entry := object[key]
		text, isScalar := scalarText(entry)
		if !isScalar || entry == nil {
			return fmt.Errorf("jsonHeaders: header %q is %s; a header's value must be text, a number or true/false", key, jsonKind(entry))
		}
		header.Set(key, text)
	}
	return nil
}

// validateJSONObjectLiteral checks a "Using JSON" field written as fixed text,
// which is knowable before a run. An expression is judged per item.
func validateJSONObjectLiteral(parameters map[string]any, field string) error {
	value, present := parameters[field]
	if !present || value == nil || expression.IsExpression(value) {
		return nil
	}
	if _, isMap := value.(map[string]any); isMap {
		return nil
	}
	_, err := jsonObjectParameter(value, field)
	return err
}

// refuseEmptyExpressions fails an item for which an expression gave nothing where the
// request would go out as another one than its author wrote: a DELETE without the query
// that says what to delete, a GET in place of the method the item was to name.
func refuseEmptyExpressions(ir workflow.IRNode, resolved map[string]any) error {
	empty := func(key string) error {
		if !expression.IsExpression(ir.Parameters[key]) || strings.TrimSpace(textValue(resolved[key], "")) != "" {
			return nil
		}
		return fmt.Errorf("%s is an expression that came out empty, so the request was not sent; check the field it reads", key)
	}
	if err := empty("method"); err != nil {
		return err
	}
	if switchText(resolved["sendQuery"]) && textValue(resolved["specifyQuery"], "") == HTTPSpecifyJSON {
		if err := empty("jsonQuery"); err != nil {
			return err
		}
	}
	if workflow.KeepsOldResults(ir.Settings) {
		return nil
	}
	if kind := textValue(resolved["bodyType"], "json"); switchText(resolved["sendBody"]) && (kind == "json" || kind == "form") && len(mapValue(resolved["bodyFields"])) == 0 {
		if err := empty("body"); err != nil {
			return err
		}
	}
	if !expression.IsExpression(ir.Parameters["requestTimeoutSeconds"]) {
		return nil
	}
	if err := empty("requestTimeoutSeconds"); err != nil {
		return err
	}
	return checkTimeoutSeconds(resolved, "requestTimeoutSeconds")
}

// fileField is the binary property of an item that holds the file to send: data, unless the
// step names another. A name that an expression was to give and did not is no reason to send
// whatever file is under data.
func fileField(resolved map[string]any, key string) (string, error) {
	name, written := resolved[key]
	if written && name == nil {
		return "", fmt.Errorf("%s is an expression that came out empty, so there is no telling which file to send; check the field it reads", key)
	}
	if property := strings.TrimSpace(textValue(name, "")); property != "" {
		return property, nil
	}
	return "data", nil
}

// binaryRequestBody is one stored payload sent as the whole request body,
// streamed from binary storage while the request is written and re-opened if
// a 307 or 308 makes the client send it again.
type binaryRequestBody struct {
	stream    *multipartBody
	mediaType string
}

// newBinaryRequestBody looks the item's binary property up before anything is
// sent: a property the item does not carry, a run with no binary store, or a
// payload larger than binary.max_bytes fails the item naming the property.
func newBinaryRequestBody(parameters map[string]any, item workflow.Item, binaries engine.BinaryStore) (*binaryRequestBody, error) {
	property, err := fileField(parameters, "inputDataFieldName")
	if err != nil {
		return nil, err
	}
	reference, carried := item.Binary[property]
	if !carried || reference.ID == "" {
		return nil, fmt.Errorf("the body is binary property %q, which the item does not carry; name the property that holds the file in Input data field name", property)
	}
	if binaries == nil {
		return nil, fmt.Errorf("the body is binary property %q: %w", property, binary.ErrNotConfigured)
	}
	size, err := storedSize(binaries, reference.ID)
	if err != nil {
		return nil, fmt.Errorf("read binary property %q: %w", property, err)
	}
	if limited, ok := binaries.(interface{ MaxBytes() int64 }); ok {
		if limit := limited.MaxBytes(); limit > 0 && size > limit {
			return nil, fmt.Errorf("binary property %q is %d bytes, more than binary.max_bytes (%d bytes) allows a request body to be", property, size, limit)
		}
	}
	// One segment with no framing around it: the multipart body's streaming
	// reader, which opens the stored file when it is reached and stops at its
	// recorded size, is exactly a raw body's reader.
	stream := &multipartBody{
		segments: []multipartSegment{{binaryID: reference.ID, size: size}},
		binaries: binaries,
		length:   size,
	}
	return &binaryRequestBody{stream: stream, mediaType: multipartMediaType(reference.MediaType)}, nil
}

// attach sets the body with its exact length, so the upload is not chunked.
// An empty payload is sent as no body: a zero length beside a body reads to
// the client as "unknown" and would go chunked.
func (body *binaryRequestBody) attach(request *http.Request) error {
	if body.stream.length == 0 {
		request.Body = http.NoBody
		request.ContentLength = 0
		request.GetBody = func() (io.ReadCloser, error) { return http.NoBody, nil }
		return nil
	}
	return body.stream.attach(request)
}
