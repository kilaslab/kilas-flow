package credentials

import (
	"maps"
	"slices"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/fielderr"
	"github.com/kilaslab/kilas-flow/internal/kafkaclient"
)

// This file decides whether an update moves where a credential's stored
// secrets are sent, and refuses such an update unless it brings the secrets
// with it.
//
// Update keeps a secret the request leaves out or sends as the redaction
// placeholder, which is what the form sends for a secret nobody retyped. The
// API never returns a secret, so whoever edits a credential need not know it.
// Without this rule that editor could point the credential at a server they run
// — an OpenAI key's Base URL, a Telegram Bot API server, a database host — and
// the next run or credential test would send the stored key there: a way to
// read a secret the API never shows. A secret has to be typed again, or
// cleared, in the same update that moves it, so whoever moves it already knows
// it.

// fixedTargetFields are field names that say where a secret goes whatever type
// declares them: a database or mail server's host and port, a cluster's brokers,
// and the base URL of an HTTP service.
var fixedTargetFields = []string{"host", "hostname", "port", "brokers", "baseUrl", "url"}

// TargetFields are the fields of a credential type that decide where its
// stored secrets are sent: the fixed names (host, hostname, port, brokers, baseUrl, url), the
// field its default scope is read from (DefaultDomainsFrom), and every
// readable field its test URL is built from. A node pack names its own fields,
// so the fixed list alone would let an edit to `apiHost` aim a stored key at a
// host the caller just typed.
//
// It is read from the type's metadata, never kept as a list of types. The
// Authenticate descriptor adds nothing: it says how a secret is placed on a
// request (a header, a query parameter, a path segment), never which host the
// request goes to, which is the node's URL held to the credential's scope.
//
// The unsaved-credential test compares these fields exactly before it fills a
// placeholder from storage. An update compares where they point, by origin,
// in RequireSecretsOnNewTarget.
func TargetFields(credentialType Type) []string {
	keys := append([]string(nil), fixedTargetFields...)
	seen := make(map[string]bool, len(keys))
	for _, key := range keys {
		seen[key] = true
	}
	add := func(key string) {
		if key != "" && !seen[key] {
			seen[key] = true
			keys = append(keys, key)
		}
	}
	add(credentialType.DefaultDomainsFrom)
	if credentialType.Test != nil {
		for _, key := range testTargetFields(credentialType) {
			add(key)
		}
	}
	return keys
}

// testTargetFields are the readable fields a type's test URL is built from.
func testTargetFields(credentialType Type) []string {
	if credentialType.Test == nil {
		return nil
	}
	secret := secretSet(credentialType)
	var keys []string
	for _, key := range TemplateFields(credentialType.Test.URL) {
		if !secret[key] {
			keys = append(keys, key)
		}
	}
	return keys
}

// RequireSecretsOnNewTarget refuses an update that moves where a credential's
// stored secrets are sent while keeping them.
//
// before is the credential as stored: its type, its whole payload (both
// halves) and its saved scope. after is what the update is about to store: the
// merged payload, and the scope it will hold (the stored one when the request
// sent none). sent is the fields the request itself sent.
//
// The update moves the secrets when any of these changes:
//
//   - a URL-valued target field — the DefaultDomainsFrom field, `url`,
//     `baseUrl` — points at another origin;
//   - `host`, `hostname` or `port`, for a type that declares a host, names
//     another server;
//   - `brokers`, a cluster's list, names a server it did not name before;
//   - the type's test URL, built from the fields before and after, points at
//     another origin, which catches a field that is only a part of the host,
//     such as Azure's resource name, and ignores one that is only in the path;
//   - for the generic `oAuth2Api`, its access token URL or authorization URL
//     points at another origin (the client secret goes to the token endpoint,
//     and the authorization URL is the same server's front door);
//   - the scope widens: the scope the credential will be held to admits a host
//     the stored one did not, which an unrestricted stored scope never does.
//     A type never sent over HTTP (a database, a mail server, a JWT key) has
//     no request whose URL a node chooses, so its scope is not compared.
//
// An origin is the scheme, host and port, compared case-insensitively, with a
// trailing dot on the host ignored and an omitted port read as the scheme's
// default. A field left empty reads as its declared default, so writing the
// default out moves nothing. A value that does not parse, or names no host,
// is a move: an edit that cannot be read as staying put is treated as moving.
// So is a target field cleared where it has no default. A path, query or
// fragment change on the same origin is not a move: the same server answers.
//
// When the update moves the secrets, every declared secret that would still be
// stored must have been sent in the update — typed again, or cleared with an
// empty string. Each one that was not is refused with a field error located on
// it, so the form shows the sentence under the input that has to be filled.
// The tokens Connect wrote for an OAuth2, Google or Supabase account credential are not typed by
// anyone, so a move clears them instead, and the credential must be connected
// again. Nothing is refused when nothing is stored.
//
// The refusal names the field that moved, never a value.
func RequireSecretsOnNewTarget(before, after Record, sent map[string]string) error {
	credentialType, found := Default().Get(after.Type)
	if !found || len(credentialType.Secrets) == 0 {
		return nil
	}
	reason := targetMove(credentialType, before, after)
	if reason == "" {
		return nil
	}
	forgetConnectedTokens(after.Type, after.Fields)
	labels := fieldLabels(credentialType)
	var failures []*fielderr.Error
	for _, key := range credentialType.Secrets {
		if strings.TrimSpace(after.Fields[key]) == "" {
			// Nothing will be stored, so nothing is carried anywhere.
			continue
		}
		if value, present := sent[key]; present && value != RedactedValue {
			continue
		}
		failures = append(failures, fielderr.New(FieldPath(key),
			"%s must be entered again: %s, and a stored secret is only sent where it was saved for.",
			labels[key], reason))
	}
	return fielderr.Of(failures)
}

// targetMove is why an update moves where the secrets go, as the clause of a
// sentence, or empty when it does not.
func targetMove(credentialType Type, before, after Record) string {
	labels := fieldLabels(credentialType)
	if IsOAuth2(credentialType.ID) {
		for _, field := range oAuth2SecretBoundURLs {
			// A URL set where none was stored (an authorization URL added when
			// the grant moves from client credentials to authorization code),
			// or one cleared, points the client secret nowhere new: it goes to
			// the token endpoint, which a grant without one cannot use.
			old := strings.TrimSpace(before.Fields[field.key])
			updated := strings.TrimSpace(after.Fields[field.key])
			if old == "" || updated == "" || old == updated || sameURLOrigin(old, updated) {
				continue
			}
			return "this change moves the " + field.label + " to another server (scheme, host or port)"
		}
	}

	old := credentialType.WithDefaults(before.Fields)
	updated := credentialType.WithDefaults(after.Fields)
	declared := make(map[string]bool, len(credentialType.Properties))
	for _, property := range credentialType.Properties {
		declared[property.Key] = true
	}
	secret := secretSet(credentialType)

	for _, key := range []string{credentialType.DefaultDomainsFrom, "url", "baseUrl"} {
		if key == "" || !declared[key] || secret[key] {
			continue
		}
		if movedURL(old[key], updated[key]) {
			return "this change moves the " + labels[key] + " to another server (scheme, host or port)"
		}
	}

	for _, host := range []string{"host", "hostname"} {
		if !declared[host] {
			continue
		}
		if normalHost(old[host]) != normalHost(updated[host]) {
			return "this change moves the " + labels[host] + " to another server"
		}
		if declared["port"] && strings.TrimSpace(old["port"]) != strings.TrimSpace(updated["port"]) {
			return "this change moves the " + labels["port"] + " to another server"
		}
	}

	if declared["brokers"] && addsBroker(old["brokers"], updated["brokers"]) {
		return "this change adds a server to the " + labels["brokers"]
	}

	if fields := testTargetFields(credentialType); len(fields) > 0 &&
		movedURL(expandURL(credentialType.Test.URL, old), expandURL(credentialType.Test.URL, updated)) {
		for _, key := range fields {
			if strings.TrimSpace(old[key]) != strings.TrimSpace(updated[key]) {
				return "this change moves the server its " + labels[key] + " points at (scheme, host or port)"
			}
		}
		return "this change moves the server its test is sent to (scheme, host or port)"
	}

	if !credentialType.NeverSentOverHTTP && scopeWidened(before, after) {
		return "this change lets it be sent to hosts its allowed domains did not admit"
	}
	return ""
}

// movedURL reports whether two URLs a target field holds name different
// origins. Equal text never moves; otherwise both must parse to the same
// origin, so a value that does not parse, or was cleared, moves.
func movedURL(before, after string) bool {
	before, after = strings.TrimSpace(before), strings.TrimSpace(after)
	if before == after {
		return false
	}
	return !sameURLOrigin(before, after)
}

// addsBroker reports whether a list of brokers names one the stored list does
// not. A list that cannot be read, before or after, counts as another one.
func addsBroker(before, after string) bool {
	if strings.TrimSpace(before) == strings.TrimSpace(after) {
		return false
	}
	known, err := kafkaclient.ParseBrokers(strings.ToLower(before))
	if err != nil {
		return true
	}
	updated, err := kafkaclient.ParseBrokers(strings.ToLower(after))
	if err != nil {
		return true
	}
	for _, broker := range updated {
		if !slices.Contains(known, broker) {
			return true
		}
	}
	return false
}

// normalHost reads a host field the way a scope reads a host: case, the
// surrounding space and a trailing dot do not count.
func normalHost(host string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
}

// scopeWidened reports whether after's effective scope admits a host before's
// did not. An unrestricted stored scope cannot be widened; an unrestricted new
// one widens any other.
func scopeWidened(before, after Record) bool {
	old := scopeEntries(before.EffectiveDomains())
	if len(old) == 0 {
		return false
	}
	updated := scopeEntries(after.EffectiveDomains())
	if len(updated) == 0 {
		return true
	}
	for _, entry := range updated {
		if !scopeAdmits(old, entry) {
			return true
		}
	}
	return false
}

// scopeAdmits reports whether every host entry admits is also admitted by
// scope: an exact host scope matches, or a wildcard at or under one of scope's
// wildcards.
func scopeAdmits(scope []string, entry string) bool {
	for _, allowed := range scope {
		if overlap, ok := intersectEntry(entry, allowed); ok && overlap == entry {
			return true
		}
	}
	return false
}

// ReadableFields is what is left of a record whose sealed half does not open: the
// fields that were stored in the clear, without what a finished Connect recorded beside
// the tokens, which are gone.
func ReadableFields(record Record) map[string]string {
	fields := maps.Clone(record.Fields)
	if fields == nil {
		fields = map[string]string{}
	}
	if IsOAuth2(record.Type) || IsConnectOAuth(record.Type) {
		for _, key := range connectedFields {
			delete(fields, key)
		}
	}
	return fields
}

// connectedFields is what Connect writes, which nobody types.
var connectedFields = []string{"access_token", "refresh_token", "expiry", GoogleAccountField}

// RequireEverySecret refuses an update of a credential whose stored secrets cannot be
// read unless it brings each of them, typed again or cleared with an empty string: what
// it left out could not be kept, and would be gone without a word. The tokens of a
// finished Connect are not asked for, since nobody can type them; the credential has to
// be connected again. A row from before the store recorded which secrets are set is
// asked for all that its type has.
func RequireEverySecret(stored Record, sent map[string]string) error {
	credentialType, found := Default().Get(stored.Type)
	if !found {
		return nil
	}
	labels := fieldLabels(credentialType)
	connects := IsOAuth2(stored.Type) || IsConnectOAuth(stored.Type)
	var failures []*fielderr.Error
	for _, key := range credentialType.Secrets {
		if stored.SetSecrets != nil && !slices.Contains(stored.SetSecrets, key) || connects && slices.Contains(connectedFields, key) {
			continue
		}
		if value, present := sent[key]; present && value != RedactedValue {
			continue
		}
		failures = append(failures, fielderr.New(FieldPath(key),
			"%s must be entered again: this server cannot read the stored one, which was saved with another encryption key.", labels[key]))
	}
	return fielderr.Of(failures)
}

// forgetConnectedTokens clears the tokens Connect or a token request wrote,
// and the account Connect recorded, from an OAuth2, Google or Supabase account
// credential about to be stored. Nobody types them, so they cannot be sent again; a token
// issued while the credential pointed elsewhere is dropped instead.
func forgetConnectedTokens(typeID string, merged map[string]string) {
	if !IsOAuth2(typeID) && !IsGoogleOAuth(typeID) && !IsSupabaseOAuth(typeID) {
		return
	}
	for _, key := range []string{"access_token", "refresh_token", "expiry", GoogleAccountField} {
		if _, present := merged[key]; present {
			merged[key] = ""
		}
	}
}

func secretSet(credentialType Type) map[string]bool {
	secret := make(map[string]bool, len(credentialType.Secrets))
	for _, key := range credentialType.Secrets {
		secret[key] = true
	}
	return secret
}

// fieldLabels maps each declared field to the label the form shows, or its key
// where it has none.
func fieldLabels(credentialType Type) map[string]string {
	labels := make(map[string]string, len(credentialType.Properties))
	for _, property := range credentialType.Properties {
		labels[property.Key] = property.Key
		if property.Label != "" {
			labels[property.Key] = property.Label
		}
	}
	return labels
}
