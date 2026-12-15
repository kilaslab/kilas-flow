package n8n

import (
	"fmt"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// n8n's HTTP Request before typeVersion 3 named its credential in
// `authentication` itself. Each maps onto the generic type that does the same
// thing; digest auth and OAuth1 have no KilasFlow type.
var legacyHTTPAuthentication = map[string]string{
	"basicAuth":  "httpBasicAuth",
	"headerAuth": "httpHeaderAuth",
	"queryAuth":  "httpQueryAuth",
	"oAuth2":     credentials.OAuth2Type,
	"digestAuth": "httpDigestAuth",
	"oAuth1":     "oAuth1Api",
}

// credentialToCreate names the KilasFlow credential type an imported node
// needs, the way the dashboard lists it, so the import report says exactly
// what to create rather than "attach a credential".
func credentialToCreate(credentialType string) string {
	if registered, found := credentials.Default().Get(credentialType); found {
		return fmt.Sprintf("a KilasFlow %q credential (type %s)", registered.DisplayName, credentialType)
	}
	return fmt.Sprintf("a %s credential", credentialType)
}

// httpAuthToKilas carries the HTTP Request node's authentication mode so it
// runs here: the generic types, n8n's OAuth2 included, and any predefined
// type this server registers that can sign a request. A mode KilasFlow cannot
// honour blocks the node, because sending the request unsigned is how an
// import quietly calls an API anonymously.
func httpAuthToKilas(node Node, parameters map[string]any) []Unsupported {
	authentication := stringParameter(node.Parameters, "authentication")
	if authentication == "" || authentication == "none" {
		return nil
	}
	if legacy, known := legacyHTTPAuthentication[authentication]; known {
		parameters["authentication"] = nodes.HTTPAuthGeneric
		parameters["genericAuthType"] = legacy
		return []Unsupported{httpGenericAuthIssue(legacy, "authentication")}
	}
	switch authentication {
	case nodes.HTTPAuthGeneric:
		parameters["authentication"] = nodes.HTTPAuthGeneric
		generic := stringParameter(node.Parameters, "genericAuthType")
		if generic == "" {
			return []Unsupported{{
				Field:  "genericAuthType",
				Reason: "this HTTP Request used generic authentication without naming its type; pick one and attach a credential of that type",
			}}
		}
		parameters["genericAuthType"] = generic
		return []Unsupported{httpGenericAuthIssue(generic, "genericAuthType")}
	case nodes.HTTPAuthPredefined:
		parameters["authentication"] = nodes.HTTPAuthPredefined
		named := stringParameter(node.Parameters, "nodeCredentialType")
		if named == "" {
			return []Unsupported{{
				Severity: SeverityBlocking, Field: "nodeCredentialType",
				Reason: "this HTTP Request used a predefined credential type without naming it; pick the credential type to sign with",
			}}
		}
		parameters["nodeCredentialType"] = named
		if nodes.HTTPSignable(named) {
			return []Unsupported{{
				Field: "nodeCredentialType",
				Reason: fmt.Sprintf("this HTTP Request signed its request with n8n's %s credential. Credentials are not imported: create %s and attach it before running the workflow.",
					named, credentialToCreate(named)),
			}}
		}
		if _, registered := credentials.Default().Get(named); registered {
			return []Unsupported{{
				Severity: SeverityBlocking, Field: "nodeCredentialType",
				Reason: fmt.Sprintf("this HTTP Request signed its request with n8n's %s credential, and KilasFlow's %s type cannot sign an HTTP request; "+
					"use a generic credential (for example %s) instead", named, named, httpGenericAlternatives()),
			}}
		}
		return []Unsupported{{
			Severity: SeverityBlocking, Field: "nodeCredentialType",
			Reason: fmt.Sprintf("this HTTP Request signed its request with n8n's %s credential, which KilasFlow has no credential type for; "+
				"switch to generic authentication with one of %s that carries the same secret", named, httpGenericAlternatives()),
		}}
	default:
		parameters["authentication"] = authentication
		return []Unsupported{{
			Severity: SeverityBlocking, Field: "authentication",
			Reason: fmt.Sprintf("this HTTP Request used n8n's %q authentication mode, which this server does not know", authentication),
		}}
	}
}

func httpGenericAuthIssue(generic, field string) Unsupported {
	if nodes.IsHTTPGenericAuthType(generic) {
		return Unsupported{
			Field: field,
			Reason: fmt.Sprintf("this HTTP Request authenticated with n8n's %s credential. Credentials are not imported: create %s and attach it before running the workflow.",
				generic, credentialToCreate(generic)),
		}
	}
	return Unsupported{
		Severity: SeverityBlocking, Field: field,
		Reason: fmt.Sprintf("this HTTP Request authenticated with n8n's %s credential, which KilasFlow has no credential type for; use one of %s instead",
			generic, httpGenericAlternatives()),
	}
}

func httpGenericAlternatives() string {
	return strings.Join(nodes.HTTPGenericAuthTypes(), ", ")
}

// httpAuthToN8N writes the node's authentication back in n8n's spelling. A
// node saved before the mode existed authenticates with whichever generic
// credential it carries, so that type is what n8n is told.
func httpAuthToN8N(node workflow.Node, parameters map[string]any) {
	authentication := stringParameter(node.Parameters, "authentication")
	generic := stringParameter(node.Parameters, "genericAuthType")
	if (authentication == "" || authentication == nodes.HTTPAuthGeneric) && generic == "" {
		// Generic mode with no type named signs with the first attached
		// generic credential, and n8n's generic mode has no such default:
		// it needs genericAuthType, so the type that signs is named.
		for _, candidate := range nodes.HTTPGenericAuthTypes() {
			if _, attached := node.Credentials[candidate]; attached {
				authentication, generic = nodes.HTTPAuthGeneric, candidate
				break
			}
		}
	}
	if authentication == nodes.HTTPAuthGeneric && generic == "" {
		// Nothing is attached, so nothing signs the request: in n8n's terms
		// that is no authentication, not a generic mode naming no type.
		authentication = nodes.HTTPAuthNone
	}
	if authentication == "" {
		return
	}
	parameters["authentication"] = authentication
	switch authentication {
	case nodes.HTTPAuthGeneric:
		if generic != "" {
			parameters["genericAuthType"] = generic
		}
	case nodes.HTTPAuthPredefined:
		if named := stringParameter(node.Parameters, "nodeCredentialType"); named != "" {
			parameters["nodeCredentialType"] = named
		}
	}
}

// httpFormPartsToKilas reads n8n's multipart `bodyParameters` into the node's
// form parts. A part's parameterType defaults to a text field, as in n8n.
func httpFormPartsToKilas(node Node, parameters map[string]any, issues []Unsupported) []Unsupported {
	wrapper, _ := node.Parameters["bodyParameters"].(map[string]any)
	entries, _ := wrapper["parameters"].([]any)
	parts := make([]any, 0, len(entries))
	for _, entry := range entries {
		fields, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		name := fromN8NValue(fields["name"])
		if text, isText := name.(string); isText && strings.TrimSpace(text) == "" {
			continue
		}
		kind := defaultString(stringParameter(fields, "parameterType"), nodes.HTTPFormText)
		part := map[string]any{"parameterType": kind, "name": name}
		switch kind {
		case nodes.HTTPFormBinary:
			part["inputDataFieldName"] = fromN8NValue(defaultValue(fields["inputDataFieldName"], "data"))
		case nodes.HTTPFormText:
			part["value"] = fromN8NValue(fields["value"])
		default:
			issues = append(issues, Unsupported{
				Severity: SeverityBlocking, Field: "bodyParameters",
				Reason: fmt.Sprintf("this node sends a multipart part of type %q, which this server does not build", kind),
			})
			continue
		}
		parts = append(parts, part)
	}
	parameters["formParts"] = map[string]any{nodes.HTTPFormPartsGroup: parts}
	return issues
}

func defaultValue(value any, fallback any) any {
	if text, isText := value.(string); value == nil || isText && text == "" {
		return fallback
	}
	return value
}

// httpFormPartsToN8N is the inverse of httpFormPartsToKilas.
func httpFormPartsToN8N(value any) map[string]any {
	collection, _ := value.(map[string]any)
	rows, _ := collection[nodes.HTTPFormPartsGroup].([]any)
	entries := make([]any, 0, len(rows))
	for _, row := range rows {
		fields, ok := row.(map[string]any)
		if !ok {
			continue
		}
		kind := defaultString(stringParameter(fields, "parameterType"), nodes.HTTPFormText)
		entry := map[string]any{"parameterType": kind, "name": toN8NValue(fields["name"])}
		if kind == nodes.HTTPFormBinary {
			entry["inputDataFieldName"] = toN8NValue(defaultValue(fields["inputDataFieldName"], "data"))
		} else {
			entry["value"] = toN8NValue(fields["value"])
		}
		entries = append(entries, entry)
	}
	return map[string]any{"parameters": entries}
}
