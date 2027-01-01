package n8n

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// CredentialType is what MoveCredentials has to know of a credential type here.
type CredentialType struct {
	ID       string
	Fields   []string
	Required []string
}

func (kind CredentialType) has(field string) bool { return slices.Contains(kind.Fields, field) }

// MovedCredential is one credential of an n8n export as this server can store it.
// Fields holds secrets. Everything else may be shown: no text here repeats a value.
type MovedCredential struct {
	Name           string
	N8NType        string
	Type           string
	Fields         map[string]string
	AllowedDomains []string
	// Notes says what to look at afterwards, such as a setting that has no place here.
	Notes []string
	// Problem says why the credential cannot be stored; empty when it can.
	Problem string
}

// ErrEncryptedCredentials reports an export whose secrets only n8n can read.
var ErrEncryptedCredentials = errors.New("the credentials in this file are still encrypted: export them again with " +
	"n8n export:credentials --all --decrypted --output=credentials.json")

// ErrNoCredentials reports a file that is no export of credentials.
var ErrNoCredentials = errors.New("this is no credentials export of n8n, which is a list of credentials that each have a name, a type and data")

// MoveCredentials reads what `n8n export:credentials --decrypted` writes, as one file or
// one of several, and makes of each credential what a type of this server holds. types
// are those the server has.
//
// The error says nothing of what the file holds.
func MoveCredentials(export []byte, types []CredentialType) ([]MovedCredential, error) {
	var list []exportedCredential
	if json.Unmarshal(export, &list) != nil {
		var one exportedCredential
		if json.Unmarshal(export, &one) != nil {
			return nil, ErrNoCredentials
		}
		list = []exportedCredential{one}
	}
	known := map[string]CredentialType{}
	for _, kind := range types {
		known[kind.ID] = kind
	}
	moved := make([]MovedCredential, 0, len(list))
	for _, credential := range list {
		if credential.Type == "" || len(credential.Data) == 0 {
			return nil, ErrNoCredentials
		}
		var data map[string]any
		if json.Unmarshal(credential.Data, &data) != nil {
			return nil, ErrEncryptedCredentials
		}
		moved = append(moved, moveCredential(credential, data, known))
	}
	return moved, nil
}

type exportedCredential struct {
	Name string          `json:"name"`
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
	// Managed is a credential of n8n's own, such as the one for its free credits.
	Managed bool `json:"isManaged"`
}

// movedType is where a credential type of n8n's goes when this server has none of its
// name, or keeps the same under other names.
type movedType struct {
	to string
	// fields gives the name here of a field that n8n calls something else.
	fields map[string]string
	// host is the address of the service, for a key that goes into a type that any
	// service can have.
	host string
}

var movedTypes = map[string]movedType{
	"mySql":                 {to: "mysql"},
	"googleAnalyticsOAuth2": {to: "googleAnalyticsOAuth2Api"},
	"wahaApi":               {to: "wahaApi", fields: map[string]string{"url": "baseUrl"}},
	// The chat model node signs in to these with a bearer token; see
	// credentialEquivalents.
	"groqApi":     {to: "httpBearerAuth", fields: map[string]string{"apiKey": "token"}, host: "api.groq.com"},
	"deepSeekApi": {to: "httpBearerAuth", fields: map[string]string{"apiKey": "token"}, host: "api.deepseek.com"},
	"xAiApi":      {to: "httpBearerAuth", fields: map[string]string{"apiKey": "token"}, host: "api.x.ai"},
}

// quietFields are fields of n8n's whose loss changes nothing: what its form shows or
// hides, and what this server knows by itself for a type that signs in. An expression in
// one of them is n8n's own default.
var quietFields = map[string]bool{
	"allowedHttpRequestDomains": true, "allowedDomains": true, "httpWarning": true, "notice": true,
	"oauthTokenData": true, "grantType": true, "authUrl": true, "accessTokenUrl": true, "authQueryParameters": true,
	"authentication": true, "scope": true, "customScopes": true, "enabledScopes": true, "userScope": true,
	"serverUrl": true, "useDynamicClientRegistration": true, "usePkce": true, "clientCredentialType": true,
	"tokenExpiredStatusCode": true, "jweEnabled": true, "jwksUri": true, "inlineJwks": true,
	"sendAdditionalBodyProperties": true, "additionalBodyProperties": true,
	"inpersonate": true, "temporaryCredentials": true, "maxConnections": true, "connectTimeout": true,
	"graphApiBaseUrl": true, "organizationSupport": true, "legacy": true, "passwordless": true,
	"endpointType": true, "url": true,
}

// unusedFields are what a switch of n8n's leaves without effect while it is off. The
// switch itself says enough when it is on.
var unusedFields = map[string][]string{
	"sshTunnel":       {"sshAuthenticateWith", "sshHost", "sshPort", "sshUser", "sshPassword", "privateKey", "passphrase"},
	"header":          {"headerName", "headerValue"},
	"customEndpoints": nil,
	"httpNode":        {"scopes"},
}

func moveCredential(credential exportedCredential, data map[string]any, known map[string]CredentialType) MovedCredential {
	moved := MovedCredential{Name: strings.TrimSpace(credential.Name), N8NType: credential.Type, Fields: map[string]string{}}
	rule, renamed := movedTypes[credential.Type]
	if !renamed {
		rule = movedType{to: credential.Type}
	}
	kind, here := known[rule.to]
	if credential.Managed {
		moved.Problem = "it is n8n's own and works only there"
		return moved
	}
	if !here {
		moved.Problem = "no credential type here holds it"
		return moved
	}
	moved.Type = kind.ID
	if moved.Name == "" {
		moved.Problem = "it has no name: give it one in n8n and export again"
		return moved
	}

	unused := map[string]bool{}
	for control, fields := range unusedFields {
		if _, there := data[control]; there {
			for _, field := range fields {
				unused[field] = true
			}
		}
	}
	var lost, expressions []string
	for _, field := range sortedKeys(data) {
		value, plain := credentialText(data[field])
		if !plain || value == "" || unused[field] && !kind.has(field) {
			continue
		}
		target := field
		if name, other := rule.fields[field]; other {
			target = name
		}
		switch {
		case strings.HasPrefix(value, "="):
			if !quietFields[field] {
				expressions = append(expressions, field)
			}
		case kind.has(target):
			moved.Fields[target] = value
		case !quietFields[field] && value != "false":
			lost = append(lost, field)
		}
	}
	lost = adjustCredential(credential.Type, kind, data, &moved, lost)
	moveTokens(kind, data, &moved)
	if !moveDomains(rule, data, &moved) {
		expressions = append(expressions, "allowedDomains")
	}

	if len(expressions) > 0 {
		moved.Notes = append(moved.Notes, "n8n read "+strings.Join(expressions, ", ")+" from an expression, such as an external secret: enter it here by hand")
	}
	if len(lost) > 0 {
		moved.Notes = append(moved.Notes, "not taken over: "+strings.Join(lost, ", "))
	}
	var missing []string
	for _, field := range kind.Required {
		if strings.TrimSpace(moved.Fields[field]) == "" {
			missing = append(missing, field)
		}
	}
	if len(missing) > 0 {
		moved.Problem = "the export has no " + strings.Join(missing, ", ") + ", which it needs here: create it by hand"
	}
	return moved
}

// adjustCredential settles what n8n keeps in another form, and returns what is lost for
// good.
func adjustCredential(n8nType string, kind CredentialType, data map[string]any, moved *MovedCredential, lost []string) []string {
	text := func(field string) string { value, _ := credentialText(data[field]); return value }
	settled := func(fields ...string) {
		lost = slices.DeleteFunc(lost, func(field string) bool { return slices.Contains(fields, field) })
	}
	switch n8nType {
	case "postgres":
		settled("ssl", "allowUnauthorizedCerts")
		switch mode := text("ssl"); {
		case text("allowUnauthorizedCerts") == "true":
			moved.Fields["sslMode"] = "require"
		case mode == "require", mode == "disable", mode == "verify-ca", mode == "verify-full":
			moved.Fields["sslMode"] = mode
		case mode == "verify":
			moved.Fields["sslMode"] = "verify-full"
		default:
			moved.Fields["sslMode"] = "disable"
			moved.Notes = append(moved.Notes, "n8n used this database without TLS when it could, so SSL mode is disable: choose another one if the server needs TLS")
		}
	case "mySql":
		settled("ssl")
		moved.Fields["tls"] = strconv.FormatBool(text("ssl") == "true")
	case "googleApi":
		if text("inpersonate") != "true" {
			delete(moved.Fields, "delegatedEmail")
		}
	case "linkedInOAuth2Api":
		settled("clientId", "clientSecret")
		moved.Notes = append(moved.Notes, "holds LinkedIn's access token of today: paste a new one when it runs out")
	case "aws":
		if text("temporaryCredentials") != "true" {
			delete(moved.Fields, "sessionToken")
		}
	}
	// Microsoft's types keep the tenant in the address people sign in at.
	if kind.has("tenantId") && moved.Fields["tenantId"] == "" {
		if address, err := url.Parse(text("authUrl")); err == nil && address.Hostname() == "login.microsoftonline.com" {
			if tenant, _, found := strings.Cut(strings.TrimPrefix(address.Path, "/"), "/"); found {
				moved.Fields["tenantId"] = tenant
			}
		}
	}
	// What n8n asks for by itself is not what the nodes here need.
	if text("customScopes") != "true" {
		delete(moved.Fields, "userScope")
	}
	return lost
}

// expiredToken has a token renewed at its first use: n8n says how long one lasts and not
// since when.
const expiredToken = "1970-01-01T00:00:00Z"

// moveTokens takes over the sign-in itself, so that nobody has to connect the account
// again.
func moveTokens(kind CredentialType, data map[string]any, moved *MovedCredential) {
	if !kind.has("access_token") && kind.ID != "linkedInOAuth2Api" {
		return
	}
	token, _ := data["oauthTokenData"].(map[string]any)
	text := func(from map[string]any, field string) string { value, _ := from[field].(string); return value }
	access, refresh := text(token, "access_token"), text(token, "refresh_token")
	if kind.ID == "linkedInOAuth2Api" {
		delete(moved.Fields, "accessToken")
		if access != "" {
			moved.Fields["accessToken"] = access
		}
		return
	}
	if access == "" && refresh == "" {
		if moved.Fields["grantType"] != "clientCredentials" {
			moved.Notes = append(moved.Notes, "no account was connected in n8n: open the credential here and press Connect")
		}
		return
	}
	if access != "" {
		moved.Fields["access_token"] = access
	}
	if refresh != "" {
		moved.Fields["refresh_token"], moved.Fields["expiry"] = refresh, expiredToken
	}
	// Slack gives a token for the person beside the one for the app.
	if person, signed := token["authed_user"].(map[string]any); signed && kind.has("user_access_token") {
		if value := text(person, "access_token"); value != "" {
			moved.Fields["user_access_token"] = value
		}
	}
}

// moveDomains takes over where a credential may be sent. It reports false for a list
// that n8n reads from an expression.
//
// A list with nothing in it lets a credential go nowhere in n8n and anywhere here, so
// that it is said.
func moveDomains(rule movedType, data map[string]any, moved *MovedCredential) bool {
	if rule.host != "" {
		host := rule.host
		if address, _ := data["url"].(string); address != "" {
			if parsed, err := url.Parse(address); err == nil && parsed.Hostname() != "" {
				host = parsed.Hostname()
			}
		}
		moved.AllowedDomains = []string{host}
	}
	which, _ := data["allowedHttpRequestDomains"].(string)
	if which == "" || which == "all" {
		return true
	}
	list, _ := data["allowedDomains"].(string)
	expression := strings.HasPrefix(strings.TrimSpace(list), "=")
	var domains []string
	if which == "domains" && !expression {
		domains = strings.FieldsFunc(list, func(letter rune) bool { return letter == ',' || unicode.IsSpace(letter) })
	}
	if len(domains) > 0 {
		moved.AllowedDomains = domains
	} else if rule.host == "" {
		moved.Notes = append(moved.Notes, "n8n limited which hosts it may go to, and that limit did not come along: "+
			"fill in Allowed hosts here, or it may go to any host that its type allows")
	}
	return which != "domains" || !expression
}

// credentialText is a field as the text this server keeps, or false for one that holds
// more than a value.
func credentialText(value any) (string, bool) {
	switch value := value.(type) {
	case string:
		return value, true
	case bool:
		return strconv.FormatBool(value), true
	case float64:
		return strconv.FormatFloat(value, 'f', -1, 64), true
	case nil:
		return "", true
	default:
		return "", false
	}
}

// String shows a credential without what it holds, for a log or a test that prints one.
func (moved MovedCredential) String() string {
	return fmt.Sprintf("%s (%s as %s, %d fields)", moved.Name, moved.N8NType, moved.Type, len(moved.Fields))
}
