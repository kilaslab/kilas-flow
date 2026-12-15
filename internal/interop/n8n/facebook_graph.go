package n8n

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// FacebookGraphAPINodeType mirrors nodes.FacebookGraphAPINodeType rather than
// importing it, as every other type here does.
// TestFacebookGraphImportAgreesWithTheNode keeps the two in step.
const FacebookGraphAPINodeType = "kilasflow.facebookGraphApi"

// n8n's defaults for the parameters an export leaves out when they hold them.
const (
	facebookGraphDefaultHost    = "graph.facebook.com"
	facebookGraphDefaultMethod  = "GET"
	facebookGraphDefaultVersion = ""
)

// facebookGraphLiteralPercent mirrors nodes.FacebookGraphLiteralPercentParameter:
// whether the native node sends a % in the node and the edge literally, as
// n8n's version 1.1 does, or decodes %XX first, as version 1 does. The editor
// never shows it; the import writes it from the version and the export turns
// it back into one.
const facebookGraphLiteralPercent = "literalPercent"

// facebookGraphLiteralPercentFrom is the first n8n version that sends a % as
// it is.
const facebookGraphLiteralPercentFrom = 1.1

var (
	facebookGraphHosts   = map[string]bool{"graph.facebook.com": true, "graph-video.facebook.com": true}
	facebookGraphMethods = map[string]bool{"GET": true, "POST": true, "DELETE": true}
	// facebookGraphOptions are the members of the options collection the
	// native node reads.
	facebookGraphOptions = map[string]bool{"fields": true, "queryParameters": true, "queryParametersJson": true}
	facebookGraphVersion = regexp.MustCompile(`^v[0-9]+\.[0-9]+$`)
)

func facebookGraphIssue(field, reason string, severity IssueSeverity) Unsupported {
	return Unsupported{Severity: severity, Field: field, Reason: reason}
}

// facebookGraphToKilas maps n8n's Facebook Graph API node onto the native one.
// The names are n8n's on both sides, so the parameters cross as written, with
// n8n's defaults written down for the ones an export left out; what the
// native node cannot do is reported, not quietly changed.
func facebookGraphToKilas(node Node) (map[string]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	parameters := make(map[string]any, len(node.Parameters)+3)
	for key, value := range node.Parameters {
		switch key {
		case "authType", "allowUnauthorizedCerts", "options", facebookGraphLiteralPercent:
			// Read below; and the native node's own path setting is not one
			// n8n writes, so a parameter of that name is not taken from it.
		default:
			parameters[key] = fromN8NTree(value)
		}
	}
	// Version 1 reads %XX in the path as an escape and 1.1 sends % as it is.
	// A file with no version is read as n8n reads one, as version 1.
	parameters[facebookGraphLiteralPercent] = node.TypeVersion >= facebookGraphLiteralPercentFrom

	// n8n's node puts a refused call's statusCode and Graph's error fields at
	// the top of the item it continues with; this server's runner puts every
	// node's details under the error item's error object, beside the message.
	if continues := strings.TrimSpace(node.OnError); node.ContinueOnFail || continues == "continueRegularOutput" || continues == "continueErrorOutput" {
		issues = append(issues, facebookGraphIssue("onError",
			"this node continues on fail. n8n puts a refused call's statusCode and Graph's error fields (message, type, code, "+
				"error_subcode, fbtrace_id) at the top of the item it continues with; here they are under the item's error "+
				"object, with the status as httpCode written as text, so an expression reading $json.code or $json.statusCode "+
				"after this node reads nothing. Read $json.error.code and $json.error.httpCode instead.",
			SeverityLossy))
	}

	switch authentication := strings.TrimSpace(stringParameter(node.Parameters, "authType")); authentication {
	case "", "accessToken":
	case "oAuth2":
		issues = append(issues, facebookGraphIssue("authType",
			"this node signed in to Facebook with OAuth2 (facebookGraphApiOAuth2Api), which this server does not support: "+
				"it signs in with an access token. Attach a Facebook Graph API credential holding a token with the same permissions before activating.",
			SeverityBlocking))
	default:
		issues = append(issues, facebookGraphIssue("authType", fmt.Sprintf(
			"this node signed in with %q, which this server does not support: attach a Facebook Graph API access token credential before activating.",
			authentication), SeverityBlocking))
	}

	if facebookGraphSkipsVerification(node.Parameters["allowUnauthorizedCerts"]) {
		// Refused as the HTTP Request import refuses it: verifying the
		// certificate anyway would not be what the author asked for, and
		// skipping verification is never done here.
		issues = append(issues, facebookGraphIssue("allowUnauthorizedCerts",
			"this node accepts unauthorized TLS certificates, which this server never does; "+
				"Meta's Graph API hosts present valid certificates, so turn the option off before running the workflow",
			SeverityBlocking))
	}

	if _, present := node.Parameters["hostUrl"]; !present {
		parameters["hostUrl"] = facebookGraphDefaultHost
	}
	if _, present := node.Parameters["httpRequestMethod"]; !present {
		parameters["httpRequestMethod"] = facebookGraphDefaultMethod
	}
	if _, present := node.Parameters["graphApiVersion"]; !present {
		parameters["graphApiVersion"] = facebookGraphDefaultVersion
	}

	host, hostLiteral := facebookGraphLiteral(node.Parameters["hostUrl"])
	if host != "" && hostLiteral && !facebookGraphHosts[host] {
		issues = append(issues, facebookGraphIssue("hostUrl", fmt.Sprintf(
			"this node calls %q; the Graph API is served at graph.facebook.com, and at graph-video.facebook.com for video uploads, "+
				"and this server's node calls only those. Set the Host URL before activating.", host), SeverityBlocking))
	}
	method, methodLiteral := facebookGraphLiteral(node.Parameters["httpRequestMethod"])
	if method != "" && methodLiteral && !facebookGraphMethods[method] {
		issues = append(issues, facebookGraphIssue("httpRequestMethod", fmt.Sprintf(
			"this node sends %s, and this server's Facebook Graph API node sends GET, POST or DELETE. Set the method before activating.", method),
			SeverityBlocking))
	}
	if version, literal := facebookGraphLiteral(node.Parameters["graphApiVersion"]); version != "" && literal && !facebookGraphVersion.MatchString(version) {
		issues = append(issues, facebookGraphIssue("graphApiVersion", fmt.Sprintf(
			"this node names the Graph API version %q, which is not a version such as v22.0. Set it, or leave it empty for the app's default, before activating.", version),
			SeverityBlocking))
	}

	if sends, _ := node.Parameters["sendBinaryData"].(bool); sends && methodLiteral {
		if sent := defaultString(method, facebookGraphDefaultMethod); sent != "POST" {
			issues = append(issues, facebookGraphIssue("sendBinaryData", fmt.Sprintf(
				"this node sends a binary file with %s; this server's node uploads a file with POST only, so the %s request goes without it.", sent, sent),
				SeverityLossy))
		}
	}

	// n8n shows Fields for GET alone and sends none otherwise; neither does
	// the native node. A method set by an expression keeps them for the run
	// to decide.
	fieldsApply := !methodLiteral || defaultString(method, facebookGraphDefaultMethod) == facebookGraphDefaultMethod
	options, optionIssues := facebookGraphOptionsToKilas(node.Parameters["options"], fieldsApply, defaultString(method, facebookGraphDefaultMethod))
	issues = append(issues, optionIssues...)
	if options != nil {
		parameters["options"] = options
	}
	return parameters, issues
}

// facebookGraphOptionsToKilas carries the options the native node reads and
// reports the others as dropped, the fields among them when the method is not
// GET.
func facebookGraphOptionsToKilas(raw any, fieldsApply bool, method string) (any, []Unsupported) {
	if raw == nil {
		return nil, nil
	}
	options, isObject := raw.(map[string]any)
	if !isObject {
		// An expression or a shape n8n does not write: carried as it is, for
		// the node to judge when it runs.
		return fromN8NTree(raw), nil
	}
	issues := make([]Unsupported, 0)
	kept := make(map[string]any, len(options))
	for _, key := range sortedKeys(options) {
		if !facebookGraphOptions[key] {
			if ignorableMarkdownOption(options[key]) {
				continue
			}
			issues = append(issues, facebookGraphIssue("options."+key, fmt.Sprintf(
				"the option %q is not one n8n's Facebook Graph API node reads, and this server's does not either; it was not carried.", key),
				SeverityDropped))
			continue
		}
		if key == "fields" && !fieldsApply {
			issues = append(issues, facebookGraphIssue("options.fields", fmt.Sprintf(
				"the Fields option is n8n's for GET only, and this node sends %s: n8n does not send it, and this server's node "+
					"does not either, so it was not carried.", method),
				SeverityDropped))
			continue
		}
		kept[key] = fromN8NTree(options[key])
	}
	if text, isText := options["queryParametersJson"].(string); isText && !strings.HasPrefix(text, "=") && strings.TrimSpace(text) != "" {
		var decoded any
		if err := json.Unmarshal([]byte(text), &decoded); err != nil {
			issues = append(issues, facebookGraphIssue("options.queryParametersJson",
				"Query Parameters JSON does not parse. n8n sends the request without it; this server fails the item instead of "+
					"guessing, so correct or remove it before activating.", SeverityBlocking))
		} else if _, isObject := decoded.(map[string]any); !isObject {
			issues = append(issues, facebookGraphIssue("options.queryParametersJson",
				"Query Parameters JSON is not a JSON object of names and values. n8n spreads a list into parameters named 0, 1 and so on; "+
					"this server fails the item instead, so make it an object of names and values, or remove it, before activating.", SeverityBlocking))
		}
	}
	return kept, issues
}

// facebookGraphLiteral reads a parameter's value when the import can know it:
// plain text, or an n8n expression with no template in it (`=me` is me). A
// template's value is only known per item, so it reports literal false.
func facebookGraphLiteral(raw any) (string, bool) {
	switch typed := raw.(type) {
	case nil:
		return "", true
	case string:
		if after, isExpression := strings.CutPrefix(typed, "="); isExpression {
			if strings.Contains(after, "{{") {
				return "", false
			}
			return strings.TrimSpace(after), true
		}
		return strings.TrimSpace(typed), true
	case float64:
		return fmt.Sprint(typed), true
	default:
		return "", false
	}
}

// facebookGraphSkipsVerification reports an allowUnauthorizedCerts that is on,
// or an expression that may turn it on.
func facebookGraphSkipsVerification(raw any) bool {
	if on, isBool := raw.(bool); isBool {
		return on
	}
	text, literal := facebookGraphLiteral(raw)
	if !literal {
		return true
	}
	return strings.EqualFold(text, "true")
}

// facebookGraphToN8N writes the native node back in n8n's shape, leaving out
// the defaults the import wrote down, so a round trip gives back what n8n
// wrote.
func facebookGraphToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters := make(map[string]any, len(node.Parameters))
	for key, value := range node.Parameters {
		if key == facebookGraphLiteralPercent {
			// Carried by the version instead (facebookGraphVersionFor).
			continue
		}
		parameters[key] = toN8NTree(value)
	}
	for key, fallback := range map[string]string{
		"hostUrl": facebookGraphDefaultHost, "httpRequestMethod": facebookGraphDefaultMethod, "graphApiVersion": facebookGraphDefaultVersion,
	} {
		if text, isText := parameters[key].(string); isText && text == fallback {
			delete(parameters, key)
		}
	}
	// This server reads the data field when no binary field is named; n8n's
	// own default is empty, which reads none, so the field is written.
	if sends, _ := parameters["sendBinaryData"].(bool); sends {
		if name, _ := parameters["binaryPropertyName"].(string); strings.TrimSpace(name) == "" {
			parameters["binaryPropertyName"] = "data"
		}
	}
	return parameters, nil
}

// facebookGraphVersionFor is the n8n version whose path reading the node has:
// 1.1, n8n's current version, for a node that sends a % as it is, which a
// node made here does; 1 for one that decodes %XX, as a node imported from
// version 1 does.
func facebookGraphVersionFor(node workflow.Node) float64 {
	if value, present := node.Parameters[facebookGraphLiteralPercent]; present {
		if literal, isBool := value.(bool); isBool && !literal {
			return 1
		}
	}
	return facebookGraphLiteralPercentFrom
}
