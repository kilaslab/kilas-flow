package credentials

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// Placement is where a credential puts its secret on an outbound request.
type Placement string

const (
	// PlacementHeader sets a named header.
	PlacementHeader Placement = "header"
	// PlacementQuery sets a named query parameter.
	PlacementQuery Placement = "query"
	// PlacementBasic sends RFC 7617 basic auth.
	PlacementBasic Placement = "basicAuth"
	// PlacementBearer sends an Authorization bearer token.
	PlacementBearer Placement = "bearer"
	// PlacementPath substitutes credential fields into the request's path.
	//
	// Telegram's Bot API puts the token in the path — /bot<token>/sendMessage
	// — which no header or query placement can express. A node writes the
	// marker `{credential.accessToken}` and the substitution happens *here*,
	// inside the package that already holds the secret: the alternative was
	// exposing the token to the expression evaluator through `$credentials`,
	// which carries non-secret fields only and is meant to keep carrying only
	// those.
	//
	// It is also not the same as declaring no authentication, which still means
	// "this credential cannot sign an HTTP request" and is still refused.
	PlacementPath Placement = "path"
	// PlacementCustom merges a JSON template into the request: an object with an
	// optional `headers` object and an optional `qs` object, whose values are
	// sent as written. It is n8n's Custom Auth shape, and it exists because one
	// credential can legitimately inject several headers and query parameters
	// that the single-Name placements cannot express.
	PlacementCustom Placement = "custom"
	// PlacementGoogleServiceAccount is a Google service account: the bearer
	// token is minted from the account's key for the scopes the calling node
	// needs (see ServiceAccountTokens), so it cannot be placed from the fields
	// alone. A generic request — an HTTP Request node, a pack — is refused
	// with a reason rather than sent unsigned.
	PlacementGoogleServiceAccount Placement = "googleServiceAccount"
	// PlacementAWSSigV4 is an AWS access key: a request carries a Signature
	// Version 4 made for one service and region, which only the node calling
	// that service knows. A generic request is refused, as it is for a Google
	// service account.
	PlacementAWSSigV4 Placement = "awsSigV4"
	// PlacementSupabaseManagement is a Supabase account's token. It reads the
	// keys of the account's projects, so only SupabaseManagement sends it, and
	// a generic request is refused.
	PlacementSupabaseManagement Placement = "supabaseManagement"
)

// credentialPathMarker is what a node writes where a credential field goes.
var credentialPathMarker = regexp.MustCompile(`\{credential\.([A-Za-z0-9_]+)\}`)

// Authentication describes how a credential authenticates a request, as data.
//
// This replaces a switch on the type ID. The point is that a new credential
// type needs no Go change: `wahaApi` is
// `{header, "X-Api-Key", "{{ apiKey }}"}` and nothing else. A type that does
// not authenticate an HTTP request at all — postgres, mysql, sqlite — declares
// none, and Apply refuses it by absence rather than by a default branch, which
// is a better error anyway.
type Authentication struct {
	Placement Placement `json:"placement"`
	// Name is the header or query parameter name, where the placement needs one.
	Name string `json:"name,omitempty"`
	// Value is a template over field keys, written `{{ key }}`.
	Value string `json:"value,omitempty"`
	// User and Password name the fields basic auth draws from.
	User     string `json:"user,omitempty"`
	Password string `json:"password,omitempty"`
	// DefaultHeader and DefaultHeaderValue name one header, its value a
	// template over field keys like Value, that the credential adds only
	// where the request does not already carry a header of that name (in
	// any case). It is for a version header an API requires, such as
	// Notion-Version: a request that names its own version keeps it. Kept as
	// two strings so the descriptor stays comparable. Built-in types only; a
	// pack cannot declare it.
	DefaultHeader      string `json:"-"`
	DefaultHeaderValue string `json:"-"`
	// BearerWhenJWT also sends Value as `Authorization: Bearer …`, but only
	// when it is a JWT (three dot-separated parts, the first a base64url JSON
	// header). Supabase reads a legacy service_role key, a JWT, from apikey
	// and as the bearer token, and a newer secret key, not a JWT, from apikey
	// alone. Built-in types only; a pack cannot declare it.
	BearerWhenJWT bool `json:"-"`
}

// TestRequest is an optional probe proving a credential actually works.
type TestRequest struct {
	Method string `json:"method,omitempty"`
	// URL is a template over field keys, so a credential carrying its own base
	// URL can probe its own instance.
	URL string `json:"url"`
	// ExpectStatusBelow passes when the response code is under this value.
	// Zero means "any 2xx or 3xx".
	ExpectStatusBelow int `json:"expectStatusBelow,omitempty"`
	// ForbiddenNote, when set, makes a 403 a pass that reports this text: the
	// probe's service accepted the credential and refused only what it was asked,
	// which for a probe that needs a scope an operator may have dropped is not a
	// broken credential. A 401 stays a failure.
	ForbiddenNote string `json:"forbiddenNote,omitempty"`
	// ExpectJSONTrue names a top-level field of the JSON answer that must be
	// true for the probe to pass. It is for a service that answers 200 to a
	// refused credential and says so in the body, as Slack's Web API does with
	// `ok`. Only that one verdict is read; the rest of the body is discarded.
	ExpectJSONTrue string `json:"expectJsonTrue,omitempty"`
	// FallbackURL, a template like URL on the same host, is probed instead
	// when URL answers 401 or 403, and its answer is the verdict. It is for a
	// service with two kinds of credential that only one check endpoint
	// accepts, as Cloudflare's user token check refuses an account-owned
	// token. A credential neither endpoint accepts still fails. Built-in
	// types only.
	FallbackURL string `json:"-"`
}

// Type is one registered credential type.
//
// Its fields are described in the same language a node's parameters use, so a
// credential gets conditional visibility and password masking for free rather
// than through a parallel model that would drift.
type Type struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
	Description string `json:"description,omitempty"`
	// Properties describe the fields in the shared language.
	Properties []property.PropertyDefinition `json:"properties"`
	// Secrets names the fields the API never returns after they are stored.
	//
	// Deliberately separate from `typeOptions.password`, which only masks a
	// field in the UI. Conflating them would make a masked-but-readable field
	// start coming back as the placeholder, and users would overwrite real
	// values with it.
	Secrets []string `json:"secrets,omitempty"`
	// Authenticate says how this type signs an outbound request. Nil means it
	// does not authenticate HTTP at all.
	Authenticate *Authentication `json:"authenticate,omitempty"`
	// Test is an optional probe.
	Test *TestRequest `json:"test,omitempty"`
	// Dial is an optional connection test for a service no HTTP probe can
	// reach — a mail server whose handshake itself proves the credential.
	// Where Test names a URL, Dial names a protocol, and RunDialTest speaks
	// it. The two are mutually exclusive by construction: a type either
	// answers HTTP or it does not.
	Dial *DialTest `json:"dial,omitempty"`
	// DefaultDomains is the host scope a credential of this type carries when
	// its author saved none. It is for a type whose service lives at one known
	// address: without it, an empty list lets the key go anywhere a workflow
	// editor points it. See EffectiveDomains.
	DefaultDomains []string `json:"defaultDomains,omitempty"`
	// DefaultDomainsFrom names a field holding a URL whose host is the default
	// scope, for a type whose address is part of the credential itself — a
	// self-hosted instance, or a Bot API server that may be Telegram's own or a
	// local one. The credential's owner sets that field, and an embedded guest
	// or an agent token cannot edit a credential, so the host it names is one
	// the owner chose. Ignored when DefaultDomains is set.
	DefaultDomainsFrom string `json:"defaultDomainsFrom,omitempty"`
	// NeverSentOverHTTP marks a type whose secret the host never places on an
	// outbound HTTP request whose URL a node chooses: a database credential
	// dials the host its own fields name, a file credential names a path, and a
	// JWT credential verifies requests arriving here. Such a credential has no
	// request to re-point, so it is never Unscoped. It defaults to false, so a
	// type a pack registers without saying is treated as one that is sent —
	// the safe reading.
	NeverSentOverHTTP bool `json:"neverSentOverHttp,omitempty"`
	// DefaultDomainsSuffix makes DefaultDomainsFrom name a field holding one
	// DNS label rather than a URL: the default scope is that label followed by
	// this suffix, as a Zendesk subdomain is the first label of
	// <subdomain>.zendesk.com. A value that is not one plain label scopes the
	// credential to no reachable host. Built-in types only.
	DefaultDomainsSuffix string `json:"-"`
	// DefaultDomainsPrefixes, with DefaultDomainsSuffix, puts each of these
	// before the label, one host for each: an AWS region is the middle of
	// bedrock-runtime.<region>.amazonaws.com. Built-in types only.
	DefaultDomainsPrefixes []string `json:"-"`
	// HTTPSOnly refuses to sign a request sent over plain http, except to a
	// host on this machine (localhost or a loopback address): the secret
	// would otherwise cross the network readable by anyone on the path. The
	// domain scope is a host and says nothing of the scheme, so this is the
	// half that does. Built-in types only.
	HTTPSOnly bool `json:"-"`
}

// Registry holds the credential types this installation supports.
//
// A value rather than a package-level map, in the shape of the node registry,
// because a map cannot be extended by a node pack and a pack that needs
// `wahaApi` or `telegramApi` cannot edit this package.
//
// There is a package-level `defaultRegistry` below all the same, built once
// from the built-in types. It exists for callers that have no registry of their
// own to thread through. cmd/kilasflow extends it once at composition with the
// types directory node packs and community packages declare; a test or tool
// that registers its own builds a private registry and passes it. An earlier version of this comment claimed the
// package-level form had been avoided, which was not true of the file it sat
// in.
type Registry struct {
	types map[string]Type
}

// NewRegistry creates an empty credential registry.
func NewRegistry() *Registry { return &Registry{types: map[string]Type{}} }

// Register adds one type during composition.
func (registry *Registry) Register(credentialType Type) error {
	if registry == nil {
		return fmt.Errorf("credential registry is not initialised")
	}
	if strings.TrimSpace(credentialType.ID) == "" || strings.TrimSpace(credentialType.DisplayName) == "" {
		return fmt.Errorf("credential type ID and display name are required")
	}
	if _, exists := registry.types[credentialType.ID]; exists {
		return fmt.Errorf("credential type %q is already registered", credentialType.ID)
	}
	seen := map[string]struct{}{}
	for _, field := range credentialType.Properties {
		if field.Key == "" || field.Label == "" || !property.Known(field.Kind) {
			return fmt.Errorf("credential type %q has an invalid field", credentialType.ID)
		}
		if _, exists := seen[field.Key]; exists {
			return fmt.Errorf("credential type %q has duplicate field %q", credentialType.ID, field.Key)
		}
		// The store keeps its own bookkeeping beside the public fields under
		// a "$" key and lists secret names comma-separated, so a field named
		// either way would collide with it.
		if strings.HasPrefix(field.Key, "$") || strings.Contains(field.Key, ",") {
			return fmt.Errorf("credential type %q has field %q, and a field key may not start with $ or contain a comma", credentialType.ID, field.Key)
		}
		seen[field.Key] = struct{}{}
	}
	for _, secret := range credentialType.Secrets {
		if _, declared := seen[secret]; !declared {
			return fmt.Errorf("credential type %q marks unknown field %q as secret", credentialType.ID, secret)
		}
	}
	registry.types[credentialType.ID] = credentialType
	return nil
}

// Get returns one type.
func (registry *Registry) Get(id string) (Type, bool) {
	credentialType, found := registry.look(id)
	return cloneType(credentialType), found
}

// look is Get for a caller that changes nothing of it.
func (registry *Registry) look(id string) (Type, bool) {
	if registry == nil {
		return Type{}, false
	}
	credentialType, found := registry.types[id]
	return credentialType, found
}

// List returns every type in stable order.
func (registry *Registry) List() []Type {
	if registry == nil {
		return []Type{}
	}
	list := make([]Type, 0, len(registry.types))
	for _, credentialType := range registry.types {
		list = append(list, cloneType(credentialType))
	}
	sort.Slice(list, func(left, right int) bool { return list[left].ID < list[right].ID })
	return list
}

func cloneType(credentialType Type) Type {
	credentialType.Properties = append([]property.PropertyDefinition(nil), credentialType.Properties...)
	credentialType.Secrets = append([]string(nil), credentialType.Secrets...)
	credentialType.DefaultDomains = append([]string(nil), credentialType.DefaultDomains...)
	credentialType.DefaultDomainsPrefixes = append([]string(nil), credentialType.DefaultDomainsPrefixes...)
	if credentialType.Authenticate != nil {
		authentication := *credentialType.Authenticate
		credentialType.Authenticate = &authentication
	}
	if credentialType.Test != nil {
		test := *credentialType.Test
		credentialType.Test = &test
	}
	if credentialType.Dial != nil {
		dial := *credentialType.Dial
		credentialType.Dial = &dial
	}
	return credentialType
}

// SignsAnyRequest reports whether the type can authenticate an arbitrary HTTP
// request it is handed. A type with no authentication cannot, and neither can
// a Google service account, whose token is minted for the scopes of the one
// node that uses it, nor an AWS key, whose signature names one service, nor a
// Supabase account's token, which reads its projects' keys;
// ApplyAuthentication refuses them all, so a caller that checks a type up
// front (a pack being loaded, say) asks this instead of looking at
// Authenticate alone.
func (credentialType Type) SignsAnyRequest() bool {
	if credentialType.Authenticate == nil {
		return false
	}
	switch credentialType.Authenticate.Placement {
	case PlacementGoogleServiceAccount, PlacementAWSSigV4, PlacementSupabaseManagement:
		return false
	}
	return true
}

// basicUser is the user name of basic authentication. User names a field, or is
// a template over fields where the user name is built, as Zendesk's
// `<email>/token` is.
func basicUser(descriptor *Authentication, fields map[string]string) string {
	if strings.Contains(descriptor.User, "{{") {
		return expand(descriptor.User, fields)
	}
	return fields[descriptor.User]
}

// ApplyAuthentication signs a request from a type's declared descriptor.
//
// A type with no descriptor is refused by absence: postgres and mysql do not
// authenticate an HTTP request, and saying "this type cannot authenticate an
// HTTP request" is a better error than a default branch reached by accident.
func ApplyAuthentication(request *http.Request, credentialType Type, fields map[string]string) error {
	descriptor := credentialType.Authenticate
	if descriptor == nil {
		return fmt.Errorf("credential type %q cannot authenticate an HTTP request", credentialType.ID)
	}
	if credentialType.HTTPSOnly && !strings.EqualFold(request.URL.Scheme, "https") && !loopbackHost(request.URL.Hostname()) {
		return fmt.Errorf("a %s credential is sent only over https:// (http:// only to a host on this machine), "+
			"so its secret never crosses the network unencrypted", credentialType.DisplayName)
	}
	switch descriptor.Placement {
	case PlacementGoogleServiceAccount:
		return fmt.Errorf("credential type %q signs in with a token minted for one node's scopes, "+
			"so only a node that supports Google service accounts can use it", credentialType.ID)
	case PlacementAWSSigV4:
		return fmt.Errorf("credential type %q signs a request for one AWS service, "+
			"so only a node that calls that service can use it", credentialType.ID)
	case PlacementSupabaseManagement:
		return fmt.Errorf("credential type %q signs in to a Supabase account, which only the Supabase node uses; "+
			"sign another request to a project with a supabaseApi credential", credentialType.ID)
	case PlacementPath:
		substituted := credentialPathMarker.ReplaceAllStringFunc(request.URL.Path, func(match string) string {
			return fields[credentialPathMarker.FindStringSubmatch(match)[1]]
		})
		if substituted == request.URL.Path {
			return fmt.Errorf("credential type %q expects a {credential.…} marker in the request path", credentialType.ID)
		}
		// RawPath is cleared so the URL re-encodes from the substituted Path;
		// leaving it would send the marker.
		request.URL.Path, request.URL.RawPath = substituted, ""
	case PlacementBasic:
		request.SetBasicAuth(basicUser(descriptor, fields), fields[descriptor.Password])
	case PlacementBearer:
		request.Header.Set("Authorization", "Bearer "+expand(descriptor.Value, fields))
	case PlacementHeader:
		name := strings.TrimSpace(expand(descriptor.Name, fields))
		if name == "" {
			return fmt.Errorf("credential header name is empty")
		}
		request.Header.Set(name, expand(descriptor.Value, fields))
	case PlacementQuery:
		name := strings.TrimSpace(expand(descriptor.Name, fields))
		if name == "" {
			return fmt.Errorf("credential query parameter name is empty")
		}
		query := safehttp.Query(request.URL.RawQuery)
		query.Set(name, expand(descriptor.Value, fields))
		request.URL.RawQuery = query.Encode()
	case PlacementCustom:
		template := expand(descriptor.Value, fields)
		var decoded map[string]json.RawMessage
		if err := json.Unmarshal([]byte(template), &decoded); err != nil {
			return fmt.Errorf("credential %q holds a template that does not parse as JSON", credentialType.ID)
		}
		for key := range decoded {
			if key != "headers" && key != "qs" {
				return fmt.Errorf("credential %q holds a template with unsupported key %q; only headers and qs are sent", credentialType.ID, key)
			}
		}
		headers := map[string]string{}
		query := map[string]string{}
		if raw, present := decoded["headers"]; present {
			if err := json.Unmarshal(raw, &headers); err != nil {
				return fmt.Errorf("credential %q holds a headers object that does not read as strings", credentialType.ID)
			}
		}
		if raw, present := decoded["qs"]; present {
			if err := json.Unmarshal(raw, &query); err != nil {
				return fmt.Errorf("credential %q holds a qs object that does not read as strings", credentialType.ID)
			}
		}
		if len(headers) == 0 && len(query) == 0 {
			return fmt.Errorf("credential %q holds a template with neither headers nor qs", credentialType.ID)
		}
		for _, name := range sortedKeys(headers) {
			// A header name is a token, not free text. Trimming it and
			// refusing whitespace, a colon or a line break is the same guard
			// the single-header placement makes, and it is here because one
			// template can add several headers to a request whose URL the node
			// author chose: a name carrying a line break is how a second
			// header gets smuggled in through the name.
			if name == "" || name != strings.TrimSpace(name) || strings.ContainsAny(name, " \t\r\n:") {
				return fmt.Errorf("credential %q holds a headers object with an unusable name %q", credentialType.ID, name)
			}
			request.Header.Set(name, headers[name])
		}
		if len(query) > 0 {
			values := safehttp.Query(request.URL.RawQuery)
			for _, name := range sortedKeys(query) {
				values.Set(name, query[name])
			}
			request.URL.RawQuery = values.Encode()
		}
	default:
		return fmt.Errorf("credential type %q declares unsupported placement %q", credentialType.ID, descriptor.Placement)
	}
	if descriptor.BearerWhenJWT {
		if key := expand(descriptor.Value, fields); looksLikeJWT(key) {
			request.Header.Set("Authorization", "Bearer "+key)
		}
	}
	if name := descriptor.DefaultHeader; name != "" && request.Header.Get(name) == "" {
		// A value drawn from an empty field is not sent: an empty header
		// says nothing the service could read, and Google Ads answers one
		// with a less useful error than it gives a missing one.
		if value := expand(descriptor.DefaultHeaderValue, fields); strings.TrimSpace(value) != "" {
			request.Header.Set(name, value)
		}
	}
	return nil
}

// looksLikeJWT reports a compact JWT: three dot-separated parts, the first a
// base64url JSON header, which always begins `eyJ` (`{"`).
func looksLikeJWT(value string) bool {
	return strings.HasPrefix(value, "eyJ") && strings.Count(value, ".") == 2
}

// loopbackHost reports a host that never leaves this machine: exactly
// localhost, or a loopback address (127.0.0.0/8, ::1). A name under
// .localhost is not one: RFC 6761 only asks resolvers to keep it local, and a
// resolver or hosts file that does not sends it across the network.
func loopbackHost(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// fieldMarker is a `{{ key }}` or `{{key}}` reference in a descriptor template.
var fieldMarker = regexp.MustCompile(`\{\{ ([^\s{}]+) \}\}|\{\{([^\s{}]+)\}\}`)

// TemplateFields returns the field keys a descriptor template references with
// `{{ key }}` markers, in the order they appear. A pack's validator uses it to
// refuse a template naming a field its type does not declare, which expand
// would otherwise send as written.
func TemplateFields(template string) []string {
	var keys []string
	for _, parts := range fieldMarker.FindAllStringSubmatch(template, -1) {
		key := parts[1]
		if key == "" {
			key = parts[2]
		}
		keys = append(keys, key)
	}
	return keys
}

// ExpandTemplate is expand for a caller outside this package: a pack validator
// fills a custom placement's template with placeholders to check its shape.
func ExpandTemplate(template string, fields map[string]string) string {
	return expand(template, fields)
}

// expand substitutes `{{ key }}` references from the credential's own fields.
//
// Deliberately not the expression evaluator: a descriptor is written by whoever
// declares the credential type, and the full grammar would let it read run-time
// data while signing a request.
//
// One pass over the template, and a substituted value is never read again.
// Substituting field by field in map order did re-read it: a value that held
// another field's marker was expanded on the runs that reached that field
// second, so the same credential could sign differently from one call to the
// next, and a name holding `{{ value }}` could move the secret into the name.
// A marker naming no field is left as written, as it always was.
func expand(template string, fields map[string]string) string {
	return fieldMarker.ReplaceAllStringFunc(template, func(marker string) string {
		parts := fieldMarker.FindStringSubmatch(marker)
		key := parts[1]
		if key == "" {
			key = parts[2]
		}
		if value, found := fields[key]; found {
			return value
		}
		return marker
	})
}

// expandURL is expand for a URL template that joins a field to a path, as in
// `{{ url }}/models`: a base URL saved with a trailing slash would otherwise
// probe `/v1//models`, which a strict router answers 404.
func expandURL(template string, fields map[string]string) string {
	result := template
	for key, value := range fields {
		joined := strings.TrimRight(strings.TrimSpace(value), "/") + "/"
		result = strings.ReplaceAll(result, "{{ "+key+" }}/", joined)
		result = strings.ReplaceAll(result, "{{"+key+"}}/", joined)
	}
	return expand(result, fields)
}

// WithDefaults returns the fields with every declared default filled in where
// the credential left the field empty. The caller's map is not modified.
//
// A field with a default is optional because the default is what an empty
// value means, so every reader of the field has to read it the same way: the
// probe, a pack template reading `$credentials`, and the scope DefaultDomains
// derives.
func (credentialType Type) WithDefaults(fields map[string]string) map[string]string {
	filled := make(map[string]string, len(fields)+len(credentialType.Properties))
	for key, value := range fields {
		filled[key] = value
	}
	for _, declared := range credentialType.Properties {
		fallback, _ := declared.Default.(string)
		if fallback != "" && strings.TrimSpace(filled[declared.Key]) == "" {
			filled[declared.Key] = fallback
		}
	}
	return filled
}

// WithDefaults is Type.WithDefaults for a type named by ID. An unregistered
// type's fields come back as a copy, unchanged.
func WithDefaults(typeID string, fields map[string]string) map[string]string {
	credentialType, _ := Default().Get(typeID)
	return credentialType.WithDefaults(fields)
}

// sortedKeys returns a map's keys in a stable order, so two applications of the
// same request are identical.
func sortedKeys(values map[string]string) []string {
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Fields renders a type's properties in the older flat shape.
//
// The API and the editor read a credential type as a list of fields with a
// `secret` flag, and that contract is unchanged by the properties underneath
// becoming the shared language. Masking and non-disclosure stay two separate
// flags: `typeOptions.password` hides a field in the UI, `Secrets` stops the
// API ever returning it. A field that is masked but readable must keep coming
// back with its real value, or users overwrite it with the placeholder.
func (credentialType Type) Fields() []Field {
	secret := make(map[string]struct{}, len(credentialType.Secrets))
	for _, key := range credentialType.Secrets {
		secret[key] = struct{}{}
	}
	fields := make([]Field, 0, len(credentialType.Properties))
	for _, declared := range credentialType.Properties {
		_, withheld := secret[declared.Key]
		fallback, _ := declared.Default.(string)
		masked := withheld || (declared.TypeOptions != nil && declared.TypeOptions.Password)
		fields = append(fields, Field{
			Key: declared.Key, Label: declared.Label, Description: declared.Description,
			Kind: fieldKind(declared), Options: append([]property.PropertyOption(nil), declared.Options...),
			Required: declared.Required, Default: fallback, Secret: withheld, Masked: masked,
			VisibleWhen: append([]property.VisibilityCondition(nil), declared.VisibleWhen...),
		})
	}
	return fields
}

// fieldKind is the control a credential field is edited with, read from the
// shared property language: a string with rows is multi-line, a string asking
// for a JSON code editor is JSON, and a kind a credential cannot hold as a
// string falls back to a text input.
func fieldKind(declared property.PropertyDefinition) FieldKind {
	switch declared.Kind {
	case property.KindNumber:
		return FieldKindNumber
	case property.KindBoolean:
		return FieldKindBoolean
	case property.KindOptions:
		return FieldKindOptions
	case property.KindJSON:
		return FieldKindJSON
	case property.KindString:
		if options := declared.TypeOptions; options != nil {
			if options.Editor == property.EditorCode && options.EditorLanguage == property.EditorLanguageJSON {
				return FieldKindJSON
			}
			if options.Rows > 0 {
				return FieldKindMultiline
			}
		}
	}
	return FieldKindString
}

// Definition renders a type in the shape the existing API returns.
func (credentialType Type) Definition() Definition {
	return Definition{
		ID: credentialType.ID, DisplayName: credentialType.DisplayName,
		Description: credentialType.Description, Fields: credentialType.Fields(),
		DefaultDomains:     append([]string(nil), credentialType.DefaultDomains...),
		DefaultDomainsFrom: credentialType.DefaultDomainsFrom,

		DefaultDomainPatterns: credentialType.defaultDomainPatterns(),
	}
}

// defaultDomainPatterns spells the hosts DefaultDomains builds from a label,
// with {field} in its place, or nil for a type scoped some other way.
func (credentialType Type) defaultDomainPatterns() []string {
	if len(credentialType.DefaultDomains) > 0 || credentialType.DefaultDomainsFrom == "" || credentialType.DefaultDomainsSuffix == "" {
		return nil
	}
	return credentialType.hostsForLabel("{" + credentialType.DefaultDomainsFrom + "}")
}

// hostsForLabel puts a label between the type's prefixes and its suffix.
func (credentialType Type) hostsForLabel(label string) []string {
	if len(credentialType.DefaultDomainsPrefixes) == 0 {
		return []string{label + credentialType.DefaultDomainsSuffix}
	}
	hosts := make([]string, len(credentialType.DefaultDomainsPrefixes))
	for index, prefix := range credentialType.DefaultDomainsPrefixes {
		hosts[index] = prefix + label + credentialType.DefaultDomainsSuffix
	}
	return hosts
}

// defaultRegistry holds the built-in types.
//
// It exists so the package-level Lookup, List, Validate and Apply keep working
// while call sites are threaded to an explicit registry. It is built once and
// never mutated afterwards, which is the property the package-level map could
// not offer: a map is writable by anything that can see it.
//
// Default is that registry itself — a *Registry, not a copy, and its map is
// not synchronised. Composition may extend it once at boot — a directory node
// pack's credentialTypes, then a community package's credential types, register
// here before any goroutine reads it — and nothing may write to it afterwards.
var defaultRegistry = func() *Registry {
	registry := NewRegistry()
	if err := RegisterAll(registry); err != nil {
		panic(fmt.Sprintf("built-in credential types are invalid: %v", err))
	}
	return registry
}()

// Default is the built-in credential registry.
func Default() *Registry { return defaultRegistry }

// RunTest probes a credential through the instance's egress policy.
//
// The credential's own AllowedDomains narrow the policy further, so a scoped
// credential cannot be used to reach anywhere its workflows could not. That
// bound follows the request through redirects as well: a hop outside the
// credential's domains stops the chain with the last in-scope response instead
// of carrying the secret onward.
func RunTest(ctx context.Context, credentialType Type, record Record, fields map[string]string, policy safehttp.Policy) (string, error) {
	if credentialType.Test == nil {
		return "", fmt.Errorf("this credential type has no test defined")
	}
	if credentialType.Authenticate != nil && credentialType.Authenticate.Placement == PlacementGoogleServiceAccount {
		return runServiceAccountTest(ctx, credentialType, record, fields, policy)
	}
	if credentialType.Authenticate != nil && credentialType.Authenticate.Placement == PlacementAWSSigV4 {
		return runAWSTest(ctx, credentialType, record, fields, policy)
	}
	if credentialType.Authenticate != nil && credentialType.Authenticate.Placement == PlacementSupabaseManagement {
		return runSupabaseTest(ctx, NewSupabaseManagement(policy, nil), record, fields)
	}
	// An optional field left empty probes the address its type declares, the
	// one a node using the credential falls back to.
	fields = credentialType.WithDefaults(fields)
	target := expandURL(credentialType.Test.URL, fields)
	if target == "" {
		return "", fmt.Errorf("this credential type's test has no URL")
	}
	status, body, err := runTestRequest(ctx, credentialType, record, fields, policy, target)
	if err != nil {
		return "", err
	}
	if fallback := credentialType.Test.FallbackURL; fallback != "" &&
		(status == http.StatusUnauthorized || status == http.StatusForbidden) {
		if status, body, err = runTestRequest(ctx, credentialType, record, fields, policy, expandURL(fallback, fields)); err != nil {
			return "", err
		}
	}
	if status == http.StatusForbidden && credentialType.Test.ForbiddenNote != "" {
		return credentialType.Test.ForbiddenNote, nil
	}
	limit := credentialType.Test.ExpectStatusBelow
	if limit == 0 {
		limit = 400
	}
	if status >= limit {
		return "", fmt.Errorf("the service answered %d", status)
	}
	if field := credentialType.Test.ExpectJSONTrue; field != "" {
		var answer map[string]any
		if err := json.Unmarshal(body, &answer); err != nil {
			return "", fmt.Errorf("the service answered %d with a body that is not the JSON this test reads", status)
		}
		if accepted, _ := answer[field].(bool); !accepted {
			return "", fmt.Errorf("the service answered %d and did not accept the credential", status)
		}
	}
	return fmt.Sprintf("the service answered %d", status), nil
}

// runTestRequest sends one probe of a credential test to target and answers
// its status and drained body.
func runTestRequest(ctx context.Context, credentialType Type, record Record, fields map[string]string, policy safehttp.Policy, target string) (int, []byte, error) {
	parsed, err := url.Parse(target)
	if err != nil {
		return 0, nil, fmt.Errorf("the test URL is not a valid URL")
	}
	if !record.AllowsHost(parsed.Hostname()) {
		return 0, nil, fmt.Errorf("this credential is not allowed to reach %s", parsed.Hostname())
	}
	// The deployment's own bound comes first and is named, as it is for a
	// node: the tenant typed this URL, and "could not be reached" would send
	// them looking for a network fault that is a policy. The client below
	// checks every request again, so this is the readable copy of the rule,
	// not the only one.
	if err := policy.CheckURL(parsed); err != nil {
		return 0, nil, fmt.Errorf("the test URL is not allowed by this deployment's outbound policy: %w", err)
	}

	method := strings.ToUpper(credentialType.Test.Method)
	if method == "" {
		method = http.MethodGet
	}
	// The scope rides on the request context so the redirect chain re-checks it.
	// The check above covers the URL the credential's own test names; without
	// this, a 30x from that URL carries the header or query secret to a host
	// AllowedDomains never named, because Go strips only Authorization and
	// Cookie on a cross-host hop. AllowsHost is handed the full host:port and
	// ignores the port half, exactly as the check above does with the hostname.
	// A credential naming no domains is held to the test URL's own host.
	request, err := http.NewRequestWithContext(
		safehttp.WithCredentialScope(ctx, record.RedirectScope()),
		method, target, nil,
	)
	if err != nil {
		return 0, nil, fmt.Errorf("the test request could not be built")
	}
	if credentialType.Authenticate != nil {
		if err := ApplyAuthentication(request, credentialType, fields); err != nil {
			return 0, nil, err
		}
	}

	response, err := safehttp.NewClient(policy).Do(request)
	if err != nil {
		return 0, nil, fmt.Errorf("the service could not be reached")
	}
	defer response.Body.Close()
	// The body is drained and discarded rather than returned: returning it
	// would turn pass/fail into a general-purpose fetch. The one thing read
	// from it is the verdict field a type names, in RunTest.
	body, _, _ := policy.ReadResponse(response)
	return response.StatusCode, body, nil
}
