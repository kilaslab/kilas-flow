package n8n

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/nodes"
)

// httpLegacyFields names, for each parameter of the current HTTP Request that
// a version 1 or 2 node is rewritten to, the parameter its author set, so the
// report speaks of the node they have.
var httpLegacyFields = map[string]string{
	"method":           "requestMethod",
	"jsonQuery":        "queryParametersJson",
	"queryParameters":  "queryParametersUi",
	"jsonHeaders":      "headerParametersJson",
	"headerParameters": "headerParametersUi",
	"jsonBody":         "bodyParametersJson",
	"bodyParameters":   "bodyParametersUi",
}

// httpBeforeVersion3 is whether an HTTP Request has the parameters n8n's
// versions 1 and 2 share: requestMethod, one jsonParameters switch over the
// query, headers and body, and a flat options collection.
func httpBeforeVersion3(node Node) bool {
	if !httpRequestBase(node) || node.TypeVersion >= 3 {
		return false
	}
	holds := func(keys ...string) bool {
		return slices.ContainsFunc(keys, func(key string) bool { return node.Parameters[key] != nil })
	}
	// A file somebody or something wrote by hand may name no version, or an
	// old one over the current parameters; the parameters say which it is.
	if holds("requestMethod", "jsonParameters", "queryParametersUi", "headerParametersUi", "bodyParametersUi") {
		return true
	}
	return node.TypeVersion > 0 && !holds("method", "sendQuery", "sendHeaders", "sendBody")
}

// httpLegacyNode rewrites a version 1 or 2 HTTP Request in the parameters of
// the current one, so one translator reads both.
//
// It used to be read as a current node as it stood: every name differs, so a
// POST with a body and headers arrived as a GET of its URL, and nothing said
// so.
func httpLegacyNode(node Node) (Node, []Unsupported) {
	source := node.Parameters
	issues := make([]Unsupported, 0)
	written := map[string]any{"url": source["url"]}
	for _, key := range []string{"authentication", "genericAuthType", "nodeCredentialType"} {
		if value, present := source[key]; present {
			written[key] = value
		}
	}
	// A file that mixes the two versions' names keeps its method.
	method := defaultValue(source["requestMethod"], defaultValue(source["method"], "GET"))
	written["method"] = method

	legacyOptions, _ := source["options"].(map[string]any)
	usesJSON, _ := source["jsonParameters"].(bool)
	collection := func(name string) (string, []any) {
		if usesJSON {
			text, _ := source[name+"ParametersJson"].(string)
			return strings.TrimSpace(text), nil
		}
		wrapper, _ := source[name+"ParametersUi"].(map[string]any)
		rows, _ := wrapper["parameter"].([]any)
		return "", rows
	}

	if text, rows := collection("query"); text != "" {
		written["sendQuery"], written["specifyQuery"], written["jsonQuery"] = true, "json", text
	} else if len(rows) > 0 {
		written["sendQuery"], written["queryParameters"] = true, map[string]any{"parameters": rows}
	}
	if text, rows := collection("header"); text != "" {
		written["sendHeaders"], written["specifyHeaders"], written["jsonHeaders"] = true, "json", text
	} else if len(rows) > 0 {
		written["sendHeaders"], written["headerParameters"] = true, map[string]any{"parameters": rows}
	}
	if !httpLegacyBodyless(method) {
		text, rows := collection("body")
		issues = append(issues, httpLegacyBody(source, legacyOptions, written, usesJSON, text, rows)...)
	}

	options := map[string]any{}
	response := map[string]any{}
	redirects := map[string]any{"followRedirects": httpLegacyFollows(method, legacyOptions)}
	for _, key := range sortedKeys(legacyOptions) {
		value := legacyOptions[key]
		switch key {
		case "bodyContentType", "bodyContentCustomMimeType", "followRedirect", "followAllRedirects":
			// Read above.
		case "fullResponse":
			response["fullResponse"] = value
		case "ignoreResponseCode":
			response["neverError"] = value
		case "batchSize", "batchInterval":
			options["batching"] = map[string]any{}
		case "splitIntoItems":
			if value == false {
				issues = append(issues, Unsupported{
					Severity: SeverityLossy, Field: "options.splitIntoItems",
					Reason: "this node kept a JSON array in one item; here an array in a response becomes one item per element",
				})
			}
		case "useStream":
			// How n8n reads the response, not what the node returns.
		default:
			options[key] = value
		}
	}
	if value, present := source["allowUnauthorizedCerts"]; present {
		options["allowUnauthorizedCerts"] = value
	}
	// These versions read the response as JSON unless told otherwise, and an
	// export leaves out a setting at its default.
	format := defaultValue(source["responseFormat"], "json")
	property := defaultValue(source["dataPropertyName"], "data")
	switch format {
	case "json":
	case "string":
		format = "text"
		if full, _ := legacyOptions["fullResponse"].(bool); property != "data" && !full {
			issues = append(issues, Unsupported{
				Severity: SeverityLossy, Field: "dataPropertyName",
				Reason: fmt.Sprintf("this node put the response's text in %q; here it is in \"data\", so change the expressions "+
					"that read it", textOf(property)),
			})
		}
		response["outputPropertyName"] = property
	case "file":
		response["outputPropertyName"] = property
	}
	response["responseFormat"] = format
	options["response"] = map[string]any{"response": response}
	options["redirect"] = map[string]any{"redirect": redirects}
	written["options"] = options

	node.Parameters = written
	return node, issues
}

// httpLegacyBodyless is a method these versions show no body for.
func httpLegacyBodyless(method any) bool {
	text, _ := method.(string)
	return strings.EqualFold(text, "GET") || strings.EqualFold(text, "HEAD")
}

// httpLegacyFollows is whether the request follows a redirect. Follow Redirect
// is on unless turned off and is about GET and HEAD; the other methods follow
// one only under Follow All Redirects.
func httpLegacyFollows(method any, options map[string]any) bool {
	if all, _ := options["followAllRedirects"].(bool); all {
		return true
	}
	return httpLegacyBodyless(method) && options["followRedirect"] != false
}

// httpLegacyBody writes the body in the current parameters: a file, JSON text
// or rows, each in the content type the options name.
func httpLegacyBody(source, options, written map[string]any, usesJSON bool, text string, rows []any) []Unsupported {
	contentType := defaultString(stringParameter(options, "bodyContentType"), "json")
	if file, _ := source["sendBinaryData"].(bool); file && usesJSON {
		named := defaultString(stringParameter(source, "binaryPropertyName"), "data")
		if contentType != "multipart-form-data" {
			// The file is the whole body; JSON parameters left beside it are not sent.
			written["sendBody"], written["contentType"], written["inputDataFieldName"] = true, "binaryData", named
			return nil
		}
		// "part:property" pairs with a comma between, or one bare property,
		// which is sent as a part called file.
		for _, pair := range splitList(named) {
			part, property, isPair := strings.Cut(pair, ":")
			if !isPair || isMarkedExpression(pair) {
				part, property = "file", pair
			}
			rows = append(rows, map[string]any{
				"parameterType": nodes.HTTPFormBinary, "name": strings.TrimSpace(part), "inputDataFieldName": strings.TrimSpace(property),
			})
		}
	}
	if text == "" && len(rows) == 0 {
		return nil
	}
	written["sendBody"], written["contentType"] = true, contentType
	switch {
	case text == "":
		written["bodyParameters"] = map[string]any{"parameters": rows}
	case contentType == "raw":
		written["body"] = text
		written["rawContentType"] = options["bodyContentCustomMimeType"]
	case contentType == "json":
		written["specifyBody"], written["jsonBody"] = "json", text
	case contentType == "form-urlencoded":
		written["specifyBody"], written["jsonBody"] = "json", text
	default:
		var fields map[string]any
		if err := json.Unmarshal([]byte(text), &fields); err != nil {
			shown := ""
			if isMarkedExpression(text) {
				// Plain text is not shown: a body may have a key in it.
				shown = ", " + shownText(text) + ","
			}
			return []Unsupported{{
				Severity: SeverityBlocking, Field: "bodyParametersJson",
				Reason: fmt.Sprintf("this node builds the parts of a multipart body from JSON%s that is not one fixed object; "+
					"a multipart body here lists its parts, so add each one under Form parts", shown),
			}}
		}
		for _, name := range sortedKeys(fields) {
			rows = append(rows, map[string]any{"name": name, "value": fields[name]})
		}
		written["bodyParameters"] = map[string]any{"parameters": rows}
	}
	return nil
}

// httpFormBody carries a form-urlencoded body that is written as a whole
// rather than row by row: a JSON object of fields, or the encoded text.
func httpFormBody(node Node, parameters map[string]any) []Unsupported {
	switch stringParameter(node.Parameters, "specifyBody") {
	case "json":
		if body, present := node.Parameters["jsonBody"]; present {
			parameters["body"] = fromN8NValue(body)
		}
	case "string":
		body := constantOrMarker(node.Parameters["body"])
		if text, isText := body.(string); body == nil || isText && strings.TrimSpace(text) == "" {
			return nil
		}
		// Already encoded, so it goes out as it is under the form's own type;
		// the form body here would encode it again.
		parameters["bodyType"], parameters["body"] = "raw", body
		parameters["rawContentType"] = "application/x-www-form-urlencoded"
	}
	return nil
}

// computedNameIssues names the rows of a name/value collection whose name is
// an expression. The collection here is keyed by name, and a key is never
// evaluated.
func computedNameIssues(parameters map[string]any, flag string, keys ...string) []Unsupported {
	if enabled, present := parameters[flag].(bool); present && !enabled {
		return nil
	}
	var issues []Unsupported
	for _, key := range keys {
		wrapper, _ := parameters[key].(map[string]any)
		rows, _ := wrapper["parameters"].([]any)
		if rows == nil {
			rows, _ = wrapper["values"].([]any)
		}
		for index, row := range rows {
			fields, _ := row.(map[string]any)
			if expression.IsExpression(constantOrMarker(fields["name"])) {
				issues = append(issues, computedNameIssue(fmt.Sprintf("%s.%s[%d]", key, rowsKeyOf(wrapper), index), fields["name"]))
			}
		}
	}
	return issues
}

func rowsKeyOf(wrapper map[string]any) string {
	if _, present := wrapper["parameters"].([]any); present {
		return "parameters"
	}
	return "values"
}

func computedNameIssue(field string, name any) Unsupported {
	return Unsupported{
		Severity: SeverityBlocking, Field: field,
		Reason: fmt.Sprintf("this row's name is the expression %s, and a name here is fixed text, so the row was not carried; "+
			"send the whole collection as JSON instead, where an expression can build the names", shownText(textOf(name))),
	}
}
