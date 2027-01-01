package credentials

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/kilaslab/kilas-flow/internal/fielderr"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// KeySize is the AES-256 master key length in bytes.
const KeySize = 32

// RedactedValue marks a secret field that is set but withheld. It is a
// non-empty placeholder so an editor can tell "configured" from "empty"
// without ever receiving the secret.
const RedactedValue = "••••••••"

// SetSecretsKey is where the store records, beside the public fields, which
// secret fields hold a value. No credential type may declare a key starting
// with "$", so it cannot collide with a field, and the store lifts it out into
// Record.SetSecrets before any caller sees the field map.
const SetSecretsKey = "$setSecrets"

// MaxNameLength is the most characters a credential's name may have, counted
// in runes after surrounding whitespace is trimmed. A name is a label in a
// picker, and one longer than this only pushes the node panel off-screen.
const MaxNameLength = 120

// ValidateName checks a credential name as the store will save it: trimmed,
// non-empty, and at most MaxNameLength runes.
//
// stored is the name the credential already has ("" for a new one). A name
// equal to it, once trimmed, is not held to the length cap: rows saved before
// the cap existed keep their names, and an update that sends the name back
// unchanged (an edit form, a token refresh) still goes through. Only setting
// a new name is refused.
func ValidateName(name, stored string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fielderr.New("name", "Name is required.")
	}
	if name == stored {
		return nil
	}
	if count := utf8.RuneCountInString(name); count > MaxNameLength {
		return fielderr.New("name", "Name must be at most %d characters; this one has %d.", MaxNameLength, count)
	}
	return nil
}

// ErrNoKey reports that the configured environment variable holds no key.
var ErrNoKey = errors.New("credential encryption key is not set")

// Record is one stored credential. Fields is populated only while a caller
// legitimately holds the decrypted payload; persisted rows keep it sealed.
type Record struct {
	ID       string
	TenantID string
	Name     string
	Type     string
	Fields   map[string]string
	// SetSecrets names the secret fields that hold a value, read from storage
	// without decrypting the payload. Nil means the row predates the record,
	// and every secret is then assumed set.
	SetSecrets []string
	// AllowedDomains scopes where this credential may be sent, as its author
	// saved it. An empty list means the type's default scope, which is
	// unrestricted only for a type that has none — see EffectiveDomains. On an
	// update, nil means "keep the stored scope" and a non-nil empty list
	// clears it.
	AllowedDomains []string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// AllowsHost reports whether this credential may be sent to a host. A leading
// `*.` matches any subdomain but never the bare parent domain, so scoping to
// `*.internal.test` does not silently authorize `internal.test` itself.
//
// The scope checked is the effective one, so a credential saved with no list
// is still held to its type's default. Every place a credential is applied
// asks this method, which is why the default is resolved here rather than in
// each of them.
func (record Record) AllowsHost(host string) bool {
	domains := record.EffectiveDomains()
	if len(domains) == 0 {
		return true
	}
	host = strings.ToLower(strings.TrimSuffix(hostWithoutPort(host), "."))
	for _, domain := range domains {
		domain = strings.ToLower(strings.TrimSpace(domain))
		if domain == "" {
			continue
		}
		if suffix, wildcard := strings.CutPrefix(domain, "*."); wildcard {
			if strings.HasSuffix(host, "."+suffix) {
				return true
			}
			continue
		}
		if host == domain {
			return true
		}
	}
	return false
}

// IntersectDomains returns the scope that admits exactly the hosts both scopes
// admit. An empty scope is unrestricted, so it yields the other one unchanged.
//
// Two non-empty scopes that share no host yield ok false, never an empty
// list: an empty list means unrestricted, and returning one would turn "no
// host is allowed by both" into "every host is".
func IntersectDomains(first, second []string) (scope []string, ok bool) {
	first, second = scopeEntries(first), scopeEntries(second)
	if len(first) == 0 {
		return second, true
	}
	if len(second) == 0 {
		return first, true
	}
	seen := map[string]struct{}{}
	for _, left := range first {
		for _, right := range second {
			entry, overlaps := intersectEntry(left, right)
			if !overlaps {
				continue
			}
			if _, duplicate := seen[entry]; duplicate {
				continue
			}
			seen[entry] = struct{}{}
			scope = append(scope, entry)
		}
	}
	return scope, len(scope) > 0
}

// scopeEntries normalises a scope the way AllowsHost reads it.
func scopeEntries(domains []string) []string {
	entries := make([]string, 0, len(domains))
	for _, domain := range domains {
		domain = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(domain)), ".")
		if domain != "" {
			entries = append(entries, domain)
		}
	}
	return entries
}

// intersectEntry is the overlap of two scope entries: an exact host when one
// side names it and the other admits it, the narrower wildcard when one
// wildcard's domain sits under the other's.
func intersectEntry(left, right string) (string, bool) {
	leftSuffix, leftWildcard := strings.CutPrefix(left, "*.")
	rightSuffix, rightWildcard := strings.CutPrefix(right, "*.")
	switch {
	case !leftWildcard && !rightWildcard:
		return left, left == right
	case !leftWildcard:
		return left, strings.HasSuffix(left, "."+rightSuffix)
	case !rightWildcard:
		return right, strings.HasSuffix(right, "."+leftSuffix)
	case leftSuffix == rightSuffix || strings.HasSuffix(leftSuffix, "."+rightSuffix):
		return left, true
	case strings.HasSuffix(rightSuffix, "."+leftSuffix):
		return right, true
	}
	return "", false
}

// RedirectScope is the bound this credential places on a request's redirect
// chain: its domains when it names any, and the first request's host when it
// names none. Every caller that attaches a credential to a request attaches
// this, so the two halves cannot be assembled differently in two places.
//
// "Names none" is asked of the effective scope: a credential whose domains come
// from its type's default — an OpenAI key held to api.openai.com — is bounded
// by that default across a redirect too, not merely pinned to the first host.
func (record Record) RedirectScope() safehttp.CredentialScope {
	return safehttp.CredentialScope{AllowsHost: record.AllowsHost, Unbounded: len(record.EffectiveDomains()) == 0}
}

func hostWithoutPort(host string) string {
	if index := strings.LastIndex(host, ":"); index > 0 && !strings.Contains(host[index:], "]") {
		return host[:index]
	}
	return host
}

// FieldKind names the control a credential field is edited with. A credential's
// values are strings at rest whatever the kind: the kind chooses the input, it
// never changes what is stored.
type FieldKind string

const (
	// FieldKindString is a single-line text input.
	FieldKindString FieldKind = "string"
	// FieldKindNumber is a number input; the value is stored as its digits.
	FieldKindNumber FieldKind = "number"
	// FieldKindBoolean is a switch; the value is stored as "true" or "false".
	FieldKindBoolean FieldKind = "boolean"
	// FieldKindOptions is a single choice among Options.
	FieldKindOptions FieldKind = "options"
	// FieldKindJSON is a multi-line JSON editor.
	FieldKindJSON FieldKind = "json"
	// FieldKindMultiline is a multi-line text input, for a PEM key for example.
	FieldKindMultiline FieldKind = "multiline"
)

// Field is one credential input, described so the editor can render a generic
// form instead of a per-type one.
type Field struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	// Kind is the control the field is edited with. Every value is still sent
	// and stored as a string.
	Kind FieldKind `json:"kind" enum:"string,number,boolean,options,json,multiline" doc:"Control the field is edited with. The value is a string whatever the kind: a number as its digits, a boolean as true or false, JSON as its text."`
	// Options are the choices of an options field.
	Options  []property.PropertyOption `json:"options,omitempty" doc:"Choices of an options field"`
	Required bool                      `json:"required"`
	// Default is what a fresh credential starts with.
	//
	// It matters for a field that is required *and* almost always the same
	// value — a Bot API base URL, say. Without it, "required" means every user
	// types the same string, and a required field with no suggestion is how a
	// credential form gets abandoned.
	Default string `json:"default,omitempty"`
	// Secret fields are never returned by the API after they are stored.
	Secret bool `json:"secret"`
	// Masked fields are hidden on screen while they are typed: every secret
	// field, and a readable field whose property sets typeOptions.password. A
	// masked field that is not secret still comes back with its real value.
	Masked bool `json:"masked,omitempty" doc:"Hidden on screen while typed; true for every secret field and for a readable field the type masks"`
	// VisibleWhen hides the field until other fields hold the named values:
	// entries naming one key are alternatives, and every key named must match.
	// It only chooses what a form shows. A hidden field's value is stored and
	// validated like any other.
	VisibleWhen []property.VisibilityCondition `json:"visibleWhen,omitempty" doc:"Show the field only while other fields hold these values: entries for the same key are alternatives, and every key named must match. Absent for a field that is always shown."`
}

// Definition describes one supported credential type.
type Definition struct {
	ID          string  `json:"id"`
	DisplayName string  `json:"displayName"`
	Description string  `json:"description,omitempty"`
	Fields      []Field `json:"fields"`
	// DefaultDomains and DefaultDomainsFrom tell an editor what an empty
	// allowed-domains list means for this type; see Type.
	DefaultDomains     []string `json:"defaultDomains,omitempty"`
	DefaultDomainsFrom string   `json:"defaultDomainsFrom,omitempty"`
	// DefaultDomainPatterns are the hosts of a type whose DefaultDomainsFrom
	// field is one label of them, with {field} where its value goes.
	DefaultDomainPatterns []string `json:"defaultDomainPatterns,omitempty"`
}

// Lookup returns one credential type definition.
func Lookup(id string) (Definition, bool) {
	credentialType, found := Default().Get(id)
	if !found {
		return Definition{}, false
	}
	return credentialType.Definition(), true
}

// List returns every credential type in stable order.
func List() []Definition {
	types := Default().List()
	list := make([]Definition, 0, len(types))
	for _, credentialType := range types {
		list = append(list, credentialType.Definition())
	}
	return list
}

// Validate checks a payload against its type's declared fields. Unknown keys
// are rejected rather than stored, so a typo cannot silently disable auth.
//
// Every refusal is a fielderr.Error located on the request field it is about
// ("type", "fields.<key>") and worded with the field's label, so a form can
// put it under the input a person sees rather than quote a key at them.
func Validate(typeID string, fields map[string]string) error {
	definition, found := Lookup(typeID)
	if !found {
		return fielderr.New("type", "Credential type %q is not supported.", typeID)
	}
	known := make(map[string]Field, len(definition.Fields))
	for _, field := range definition.Fields {
		known[field.Key] = field
	}
	// Sorted so the same payload is always refused for the same key.
	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if _, ok := known[key]; !ok {
			return fielderr.New(FieldPath(key), "%s has no field %q.", definition.DisplayName, key)
		}
	}
	for _, field := range definition.Fields {
		if field.Required && strings.TrimSpace(fields[field.Key]) == "" {
			return fielderr.New(FieldPath(field.Key), "%s is required.", field.Label)
		}
	}
	if typeID == GoogleServiceAccountType {
		return checkServiceAccount(fields)
	}
	return nil
}

// Complete fills in, in fields, what a type reads out of another field, before
// the payload is validated, tested or stored. It never replaces a value.
func Complete(typeID string, fields map[string]string) {
	if typeID == GoogleServiceAccountType {
		completeServiceAccount(fields)
	}
}

// FieldPath is where a credential field sits in a request body, the location
// a refusal about it carries.
func FieldPath(key string) string { return "fields." + key }

// FieldLabel is the label a form shows for a field, or the key itself for a
// field the type does not declare.
func FieldLabel(typeID, key string) string {
	if definition, found := Lookup(typeID); found {
		for _, field := range definition.Fields {
			if field.Key == key && field.Label != "" {
				return field.Label
			}
		}
	}
	return key
}

// Redacted returns a complete payload's field values safe to send to a client:
// non-secret values as stored, secret values replaced by a set/unset marker.
//
// The payload is the whole one, both halves, so a secret that is not in it is
// not set. An optional secret that is absent or empty therefore reads as
// empty: the mask means "a value is stored here", and showing it for a key
// that was never written tells the editor something false. A caller holding
// only the public half of a stored row uses RedactedRecord, which knows which
// secrets the store recorded.
func Redacted(typeID string, fields map[string]string) map[string]string {
	definition, found := Lookup(typeID)
	if !found {
		return map[string]string{}
	}
	safe := make(map[string]string, len(definition.Fields))
	for _, field := range definition.Fields {
		value, present := fields[field.Key]
		if !field.Secret {
			if present {
				safe[field.Key] = value
			}
			continue
		}
		// A required secret is always set on a stored credential, so it is
		// masked even when the caller left it out.
		if value == "" && !field.Required {
			safe[field.Key] = ""
			continue
		}
		safe[field.Key] = RedactedValue
	}
	return safe
}

// RedactedRecord is Redacted for a record read without its payload: the mask
// appears only for a secret the store recorded as set, and an unset secret
// reads as empty.
//
// A row written before the store kept that record has nil SetSecrets, and
// every one of its secrets is masked: nothing short of decrypting it can say
// which are set, and over-reporting "stored" is the safe error, since the
// editor then keeps a value rather than asking for one.
func RedactedRecord(record Record) map[string]string {
	definition, found := Lookup(record.Type)
	if !found {
		return map[string]string{}
	}
	set := make(map[string]struct{}, len(record.SetSecrets))
	for _, key := range record.SetSecrets {
		set[key] = struct{}{}
	}
	safe := make(map[string]string, len(definition.Fields))
	for _, field := range definition.Fields {
		if !field.Secret {
			if value, present := record.Fields[field.Key]; present {
				safe[field.Key] = value
			}
			continue
		}
		if _, stored := set[field.Key]; stored || record.SetSecrets == nil {
			safe[field.Key] = RedactedValue
			continue
		}
		safe[field.Key] = ""
	}
	return safe
}

// Split separates a payload into its secret and non-secret halves.
//
// Only the secret half is encrypted. Keeping the rest in plaintext lets a
// listing show a username or header name without the master key being used to
// satisfy an ordinary read, which keeps the key on the smallest possible path.
// Unknown keys are dropped: Validate has already rejected them for any write
// that reaches storage.
func Split(typeID string, fields map[string]string) (secret, public map[string]string) {
	secret, public = map[string]string{}, map[string]string{}
	definition, found := Lookup(typeID)
	if !found {
		return secret, public
	}
	for _, field := range definition.Fields {
		value, present := fields[field.Key]
		if !present {
			continue
		}
		if field.Secret {
			secret[field.Key] = value
			continue
		}
		public[field.Key] = value
	}
	return secret, public
}

// Apply attaches this credential's authentication to an outbound request.
func Apply(request *http.Request, typeID string, fields map[string]string) error {
	credentialType, found := Default().Get(typeID)
	if !found {
		return fmt.Errorf("credential type %q is not supported", typeID)
	}
	if IsOAuth(typeID) && strings.TrimSpace(fields["access_token"]) == "" {
		// Said here rather than sent as "Authorization: Bearer " with nothing
		// after it, which every API answers with a 401 that names nothing.
		if UsesConnect(typeID, fields) {
			return fmt.Errorf("this %s credential holds no access token: press Connect on it", credentialType.DisplayName)
		}
		return fmt.Errorf("this %s credential holds no access token", credentialType.DisplayName)
	}
	return ApplyAuthentication(request, credentialType, fields)
}

// KeyFromEnvironment reads the master key from an environment variable.
//
// The key never comes from the config file: a config file is routinely
// committed, copied between environments, and included in support bundles.
// Base64 and hex are both accepted so operators can paste whichever their
// secret manager emits.
func KeyFromEnvironment(name string) ([]byte, error) {
	decoded, _, err := KeyFromEnvironmentFormat(name)
	return decoded, err
}

// KeyFromEnvironmentFormat is KeyFromEnvironment that also reports how the
// value was encoded, so boot can warn about a raw string.
func KeyFromEnvironmentFormat(name string) ([]byte, KeyFormat, error) {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return nil, 0, fmt.Errorf("%w: set %s", ErrNoKey, name)
	}
	decoded, format, err := ParseKey(raw)
	if err != nil {
		return nil, 0, fmt.Errorf("%s %w", name, err)
	}
	return decoded, format, nil
}
