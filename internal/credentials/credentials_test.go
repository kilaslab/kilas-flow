package credentials_test

import (
	"bytes"
	"errors"
	"github.com/kilaslab/kilas-flow/internal/fielderr"
	"github.com/kilaslab/kilas-flow/internal/property"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/credentials"
)

func testKey() []byte {
	key := make([]byte, 32)
	for index := range key {
		key[index] = byte(index)
	}
	return key
}

func TestCipherRoundTripsAPayload(t *testing.T) {
	t.Parallel()

	cipher, err := credentials.NewCipher(testKey())
	if err != nil {
		t.Fatalf("NewCipher() error = %v", err)
	}
	payload := map[string]string{"user": "ada", "password": "hunter2"}
	aad := credentials.CredentialAAD("default", "cred_1", "httpBasicAuth")

	sealed, err := cipher.Seal(payload, aad)
	if err != nil {
		t.Fatalf("Seal() error = %v", err)
	}
	if bytes.Contains(sealed, []byte("hunter2")) {
		t.Fatalf("ciphertext contains the plaintext secret: %q", sealed)
	}

	opened, err := cipher.Open(sealed, aad)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	if opened["password"] != "hunter2" || opened["user"] != "ada" {
		t.Fatalf("Open() = %#v, want the original payload", opened)
	}
}

func TestCipherProducesADifferentCiphertextEachTime(t *testing.T) {
	t.Parallel()

	cipher, _ := credentials.NewCipher(testKey())
	payload := map[string]string{"token": "same"}
	aad := credentials.CredentialAAD("default", "cred_1", "httpBearerAuth")

	first, _ := cipher.Seal(payload, aad)
	second, _ := cipher.Seal(payload, aad)

	// A fresh nonce per seal keeps equal secrets from being visibly equal in
	// the database.
	if bytes.Equal(first, second) {
		t.Fatal("two encryptions of the same payload produced identical ciphertext")
	}
}

func TestCipherRejectsATamperedOrForeignCiphertext(t *testing.T) {
	t.Parallel()

	cipher, _ := credentials.NewCipher(testKey())
	aad := credentials.CredentialAAD("default", "cred_1", "httpBearerAuth")
	sealed, _ := cipher.Seal(map[string]string{"token": "value"}, aad)

	tampered := append([]byte(nil), sealed...)
	tampered[len(tampered)-1] ^= 0xff
	if _, err := cipher.Open(tampered, aad); err == nil {
		t.Error("a tampered ciphertext decrypted successfully")
	}

	otherKey := testKey()
	otherKey[0] ^= 0xff
	other, _ := credentials.NewCipher(otherKey)
	if _, err := other.Open(sealed, aad); err == nil {
		t.Error("a ciphertext decrypted under the wrong key")
	}

	if _, err := cipher.Open([]byte("too short"), aad); err == nil {
		t.Error("a truncated ciphertext decrypted successfully")
	}
}

func TestNewCipherRequiresA256BitKey(t *testing.T) {
	t.Parallel()

	for _, size := range []int{0, 16, 31, 33} {
		if _, err := credentials.NewCipher(make([]byte, size)); err == nil {
			t.Errorf("NewCipher() accepted a %d-byte key", size)
		}
	}
}

func TestTypesDescribeTheirFieldsForAGenericEditor(t *testing.T) {
	t.Parallel()

	for _, id := range []string{"httpBasicAuth", "httpHeaderAuth", "httpBearerAuth"} {
		definition, found := credentials.Lookup(id)
		if !found {
			t.Fatalf("credential type %q is not registered", id)
		}
		if definition.DisplayName == "" || len(definition.Fields) == 0 {
			t.Errorf("credential type %q has no editor metadata", id)
		}
		hasSecret := false
		for _, field := range definition.Fields {
			if field.Key == "" || field.Label == "" {
				t.Errorf("credential type %q has an unlabelled field", id)
			}
			hasSecret = hasSecret || field.Secret
		}
		if !hasSecret {
			t.Errorf("credential type %q declares no secret field", id)
		}
	}
	if _, found := credentials.Lookup("nope"); found {
		t.Error("an unknown credential type resolved")
	}

	// FEAT-wcr6en: each field names the control it is edited with, and an
	// options field lists its choices, its own default among them.
	for id, kinds := range map[string]map[string]credentials.FieldKind{
		"httpBasicAuth":  {"user": credentials.FieldKindString, "password": credentials.FieldKindString},
		"httpCustomAuth": {"json": credentials.FieldKindJSON},
		"jwtAuth": {
			"keyType": credentials.FieldKindOptions, "algorithm": credentials.FieldKindOptions,
			"publicKey": credentials.FieldKindMultiline, "secret": credentials.FieldKindString,
			// A one-line field would drop the line breaks of the PEM key pasted in it.
			"privateKey": credentials.FieldKindMultiline,
		},
		"postgres": {"port": credentials.FieldKindNumber, "sslMode": credentials.FieldKindOptions, "host": credentials.FieldKindString},
		"mysql":    {"port": credentials.FieldKindNumber, "tls": credentials.FieldKindOptions},
		"smtp":     {"port": credentials.FieldKindNumber, "secure": credentials.FieldKindBoolean, "disableStartTls": credentials.FieldKindBoolean},
		"imap":     {"port": credentials.FieldKindNumber, "secure": credentials.FieldKindBoolean, "allowUnauthorizedCerts": credentials.FieldKindBoolean},
		"redis": {
			"port": credentials.FieldKindNumber, "database": credentials.FieldKindNumber,
			"ssl": credentials.FieldKindBoolean, "disableTlsVerification": credentials.FieldKindBoolean,
		},
	} {
		definition, _ := credentials.Lookup(id)
		seen := map[string]bool{}
		for _, field := range definition.Fields {
			want, pinned := kinds[field.Key]
			if !pinned {
				continue
			}
			seen[field.Key] = true
			if field.Kind != want {
				t.Errorf("%s %s kind = %q, want %q", id, field.Key, field.Kind, want)
			}
			if field.Kind != credentials.FieldKindOptions {
				if len(field.Options) != 0 {
					t.Errorf("%s %s lists options without being an options field", id, field.Key)
				}
				continue
			}
			offered := false
			for _, option := range field.Options {
				offered = offered || option.Value == field.Default
			}
			if !offered {
				t.Errorf("%s %s options %v do not offer its default %q", id, field.Key, field.Options, field.Default)
			}
		}
		for key := range kinds {
			if !seen[key] {
				t.Errorf("%s has no %s field", id, key)
			}
		}
	}
	// No field is left without a kind, a pack's or a built-in's.
	for _, definition := range credentials.List() {
		for _, field := range definition.Fields {
			if field.Kind == "" {
				t.Errorf("%s %s has no kind", definition.ID, field.Key)
			}
		}
	}
}

func TestValidateRejectsMissingRequiredFieldsAndUnknownKeys(t *testing.T) {
	t.Parallel()

	if err := credentials.Validate("httpBasicAuth", map[string]string{"user": "ada"}); err == nil {
		t.Error("a basic-auth credential without a password was accepted")
	}
	if err := credentials.Validate("httpBasicAuth", map[string]string{"user": "ada", "password": "x", "extra": "y"}); err == nil {
		t.Error("an unknown field was accepted")
	}
	if err := credentials.Validate("nope", map[string]string{}); err == nil {
		t.Error("an unknown credential type was accepted")
	}
	if err := credentials.Validate("httpBasicAuth", map[string]string{"user": "ada", "password": "x"}); err != nil {
		t.Errorf("a complete basic-auth credential was rejected: %v", err)
	}

	// FEAT-tjcr13: each refusal says which request field it is about and
	// names it by its label. `credential field "name" is required` was read
	// as the credential's own Name by people who had filled that in.
	for name, testCase := range map[string]struct {
		typeID  string
		fields  map[string]string
		field   string
		message string
	}{
		"required": {"httpHeaderAuth", map[string]string{"value": "v"}, "fields.name", "Header name is required."},
		"blank":    {"httpHeaderAuth", map[string]string{"name": "  ", "value": "v"}, "fields.name", "Header name is required."},
		"unknown":  {"httpBasicAuth", map[string]string{"user": "ada", "password": "x", "extra": "y"}, "fields.extra", `HTTP Basic Auth has no field "extra".`},
		"type":     {"nope", map[string]string{}, "type", `Credential type "nope" is not supported.`},
	} {
		var located *fielderr.Error
		if err := credentials.Validate(testCase.typeID, testCase.fields); !errors.As(err, &located) {
			t.Errorf("%s: Validate() error = %v, want a located refusal", name, err)
		} else if located.Field != testCase.field || located.Message != testCase.message {
			t.Errorf("%s: refusal = %q at %q, want %q at %q", name, located.Message, located.Field, testCase.message, testCase.field)
		}
	}
}

func TestApplyAttachesAuthenticationToARequest(t *testing.T) {
	t.Parallel()

	basic, _ := http.NewRequest(http.MethodGet, "https://api.test/", nil)
	if err := credentials.Apply(basic, "httpBasicAuth", map[string]string{"user": "ada", "password": "hunter2"}); err != nil {
		t.Fatalf("Apply() basic error = %v", err)
	}
	user, password, ok := basic.BasicAuth()
	if !ok || user != "ada" || password != "hunter2" {
		t.Errorf("basic auth = (%q, %q, %v), want the credential", user, password, ok)
	}

	bearer, _ := http.NewRequest(http.MethodGet, "https://api.test/", nil)
	if err := credentials.Apply(bearer, "httpBearerAuth", map[string]string{"token": "abc123"}); err != nil {
		t.Fatalf("Apply() bearer error = %v", err)
	}
	if got := bearer.Header.Get("Authorization"); got != "Bearer abc123" {
		t.Errorf("bearer header = %q, want %q", got, "Bearer abc123")
	}

	header, _ := http.NewRequest(http.MethodGet, "https://api.test/", nil)
	if err := credentials.Apply(header, "httpHeaderAuth", map[string]string{"name": "X-Api-Key", "value": "k-1"}); err != nil {
		t.Fatalf("Apply() header error = %v", err)
	}
	if got := header.Header.Get("X-Api-Key"); got != "k-1" {
		t.Errorf("custom header = %q, want %q", got, "k-1")
	}
}

func TestQueryAuthPlacesItsParameter(t *testing.T) {
	t.Parallel()

	request, _ := http.NewRequest(http.MethodGet, "https://api.test/x?a=1", nil)
	if err := credentials.Apply(request, "httpQueryAuth", map[string]string{"name": "api_key", "value": "k-1"}); err != nil {
		t.Fatalf("Apply() query error = %v", err)
	}
	if got := request.URL.RawQuery; got != "a=1&api_key=k-1" {
		t.Errorf("query = %q, want %q", got, "a=1&api_key=k-1")
	}

	// A ";" in the address is text: its part was left out of the request that was signed.
	for typeID, fields := range map[string]map[string]string{
		"httpQueryAuth":  {"name": "api_key", "value": "k-1"},
		"httpCustomAuth": {"json": `{"qs":{"api_key":"k-1"}}`},
	} {
		request, _ = http.NewRequest(http.MethodGet, "https://api.test/x?ids=1;2&b=3", nil)
		if err := credentials.Apply(request, typeID, fields); err != nil {
			t.Fatal(err)
		}
		if got, want := request.URL.RawQuery, "api_key=k-1&b=3&ids=1%3B2"; got != want {
			t.Errorf("%s: query = %q, want %q", typeID, got, want)
		}
	}
}

func TestCustomAuthAppliesItsTemplate(t *testing.T) {
	t.Parallel()

	request, _ := http.NewRequest(http.MethodGet, "https://api.test/x", nil)
	template := `{"headers":{"X-Api-Key":"k-2"},"qs":{"tenant":"acme"}}`
	if err := credentials.Apply(request, "httpCustomAuth", map[string]string{"json": template}); err != nil {
		t.Fatalf("Apply() custom error = %v", err)
	}
	if got := request.Header.Get("X-Api-Key"); got != "k-2" {
		t.Errorf("custom header = %q, want %q", got, "k-2")
	}
	if got := request.URL.Query().Get("tenant"); got != "acme" {
		t.Errorf("custom query = %q, want %q", got, "acme")
	}

	empty, _ := http.NewRequest(http.MethodGet, "https://api.test/x", nil)
	if err := credentials.Apply(empty, "httpCustomAuth", map[string]string{"json": `{"headers":{}}`}); err == nil {
		t.Error("a template with neither headers nor qs was accepted")
	}

	unsupported, _ := http.NewRequest(http.MethodGet, "https://api.test/x", nil)
	err := credentials.Apply(unsupported, "httpCustomAuth", map[string]string{"json": `{"body":{"x":"1"}}`})
	if err == nil || !strings.Contains(err.Error(), "body") {
		t.Errorf("a template naming an unsupported key = %v, want an error naming body", err)
	}

	// A header name is a token, and one template can add several headers to a
	// request whose URL the node author chose — so an empty name, padding, or a
	// line break inside the name is refused rather than sent.
	for name, template := range map[string]string{
		"empty":        `{"headers":{"":"x"}}`,
		"padded":       `{"headers":{" X-Api-Key":"x"}}`,
		"line break":   `{"headers":{"X-Api-Key\r\nX-Injected":"x"}}`,
		"space inside": `{"headers":{"X Api-Key":"x"}}`,
		"colon inside": `{"headers":{"X-Api-Key:":"x"}}`,
	} {
		request, _ := http.NewRequest(http.MethodGet, "https://api.test/x", nil)
		if err := credentials.Apply(request, "httpCustomAuth", map[string]string{"json": template}); err == nil {
			t.Errorf("%s: the header name in %s was accepted", name, template)
		}
	}
}

func TestAllowsHostScopesACredentialToItsDomains(t *testing.T) {
	t.Parallel()

	record := credentials.Record{AllowedDomains: []string{"api.test", "*.internal.test"}}

	for host, want := range map[string]bool{
		"api.test":               true,
		"API.TEST":               true,
		"api.test:443":           true,
		"svc.internal.test":      true,
		"deep.svc.internal.test": true,
		"internal.test":          false,
		"evil.test":              false,
		"api.test.evil.test":     false,
	} {
		if got := record.AllowsHost(host); got != want {
			t.Errorf("AllowsHost(%q) = %v, want %v", host, got, want)
		}
	}

	// No declared scope means the credential is unrestricted, which stays an
	// explicit decision the API surfaces rather than a silent default.
	unrestricted := credentials.Record{}
	if !unrestricted.AllowsHost("anything.test") {
		t.Error("a credential with no declared domains rejected a host")
	}
}

func TestRedactedRemovesEverySecretFieldValue(t *testing.T) {
	t.Parallel()

	fields := credentials.Redacted("httpBasicAuth", map[string]string{"user": "ada", "password": "hunter2"})

	if fields["user"] != "ada" {
		t.Errorf("non-secret field = %q, want it preserved", fields["user"])
	}
	if strings.Contains(fields["password"], "hunter2") {
		t.Errorf("secret field leaked: %q", fields["password"])
	}
	if fields["password"] == "" {
		t.Error("a set secret must still be reported as set")
	}

	// FEAT-fqmh01: an optional secret the payload does not hold is not set, so
	// it reads as empty instead of as stored, absent and empty alike.
	google := credentials.Redacted(credentials.GoogleDriveOAuthType, map[string]string{
		"clientId": "tenant-cid", "clientSecret": "tenant-csec", "refresh_token": "",
	})
	if google["clientSecret"] != credentials.RedactedValue {
		t.Errorf("clientSecret = %q, want the mask for a secret that is set", google["clientSecret"])
	}
	for _, key := range []string{"access_token", "refresh_token"} {
		if value, present := google[key]; !present || value != "" {
			t.Errorf("%s = %q (present %v), want empty for a secret that was never set", key, value, present)
		}
	}
	// A required secret is always set on a stored credential.
	if basic := credentials.Redacted("httpBasicAuth", map[string]string{"user": "ada"}); basic["password"] != credentials.RedactedValue {
		t.Errorf("password = %q, want the mask for a required secret", basic["password"])
	}
}

// The chat-ops types are redacted like every other: each token, signing
// secret and webhook URL is withheld, and the one identifier that is not a
// secret is kept.
func TestRedactedWithholdsTheChatOpsSecrets(t *testing.T) {
	t.Parallel()

	for typeID, fields := range map[string]map[string]string{
		"slackApi":           {"accessToken": "SECRET-a", "signatureSecret": "SECRET-b"},
		"discordBotApi":      {"botToken": "SECRET-a"},
		"facebookGraphApi":   {"accessToken": "SECRET-a"},
		"discordWebhookApi":  {"webhookUri": "https://discord.com/api/webhooks/1/SECRET-a"},
		"whatsAppApi":        {"accessToken": "SECRET-a", "businessAccountId": "1029384756"},
		"whatsAppTriggerApi": {"clientId": "44556677", "clientSecret": "SECRET-a", "verifyToken": "SECRET-b"},
		"airtableTokenApi":   {"accessToken": "SECRET-a"},
		"pineconeApi":        {"apiKey": "SECRET-a"},
	} {
		redacted := credentials.Redacted(typeID, fields)
		for key, value := range redacted {
			if strings.Contains(value, "SECRET") {
				t.Errorf("%s.%s leaked through redaction: %q", typeID, key, value)
			}
			if value == "" {
				t.Errorf("%s.%s is reported as unset, want a set secret reported as set", typeID, key)
			}
		}
		for _, public := range []string{"businessAccountId", "clientId"} {
			if original, present := fields[public]; present && redacted[public] != original {
				t.Errorf("%s.%s = %q, want the non-secret identifier preserved", typeID, public, redacted[public])
			}
		}
	}
}

func TestRedactedRecordMasksOnlyTheSecretsTheStoreRecordedAsSet(t *testing.T) {
	t.Parallel()

	safe := credentials.RedactedRecord(credentials.Record{
		Type:       "jwtAuth",
		Fields:     map[string]string{"keyType": "passphrase", "algorithm": "HS256"},
		SetSecrets: []string{"secret"},
	})
	if safe["secret"] != credentials.RedactedValue {
		t.Errorf("secret = %q, want the mask", safe["secret"])
	}
	if safe["privateKey"] != "" {
		t.Errorf("privateKey = %q, want empty for a secret that was never set", safe["privateKey"])
	}
	if safe["keyType"] != "passphrase" {
		t.Errorf("keyType = %q, want the public value", safe["keyType"])
	}

	// A row from before the store kept the record cannot say, so every secret
	// is reported as stored: the editor then keeps a value rather than
	// prompting for one that exists.
	legacy := credentials.RedactedRecord(credentials.Record{
		Type:   "jwtAuth",
		Fields: map[string]string{"keyType": "passphrase", "algorithm": "HS256"},
	})
	if legacy["secret"] != credentials.RedactedValue || legacy["privateKey"] != credentials.RedactedValue {
		t.Errorf("legacy row = %#v, want every secret masked", legacy)
	}
}

func TestIntersectDomainsAdmitsOnlyWhatBothScopesAdmit(t *testing.T) {
	t.Parallel()

	for name, testCase := range map[string]struct {
		first, second []string
		want          []string
		ok            bool
	}{
		"unrestricted first":      {nil, []string{"api.test"}, []string{"api.test"}, true},
		"unrestricted second":     {[]string{"API.test."}, []string{" "}, []string{"api.test"}, true},
		"both unrestricted":       {nil, nil, []string{}, true},
		"same exact host":         {[]string{"db.corp.test"}, []string{"db.corp.test"}, []string{"db.corp.test"}, true},
		"exact under a wildcard":  {[]string{"*.corp.test"}, []string{"db.corp.test"}, []string{"db.corp.test"}, true},
		"wildcard over the exact": {[]string{"db.corp.test"}, []string{"*.corp.test"}, []string{"db.corp.test"}, true},
		"narrower wildcard wins":  {[]string{"*.corp.test"}, []string{"*.eu.corp.test"}, []string{"*.eu.corp.test"}, true},
		"bare parent is not a subdomain": {
			[]string{"*.corp.test"}, []string{"corp.test"}, nil, false,
		},
		"disjoint": {[]string{"db.corp.test"}, []string{"attacker.test"}, nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			got, ok := credentials.IntersectDomains(testCase.first, testCase.second)
			if ok != testCase.ok {
				t.Fatalf("IntersectDomains() ok = %v, want %v (scope %#v)", ok, testCase.ok, got)
			}
			if !ok {
				return
			}
			if strings.Join(got, ",") != strings.Join(testCase.want, ",") {
				t.Fatalf("IntersectDomains() = %#v, want %#v", got, testCase.want)
			}
		})
	}
}

func TestARegisteredFieldCannotCollideWithTheStoresBookkeeping(t *testing.T) {
	t.Parallel()

	for _, key := range []string{credentials.SetSecretsKey, "$other", "a,b"} {
		registry := credentials.NewRegistry()
		err := registry.Register(credentials.Type{
			ID: "collides", DisplayName: "Collides",
			Properties: []property.PropertyDefinition{{Key: key, Label: "Field", Kind: property.KindString}},
		})
		if err == nil {
			t.Errorf("Register() accepted field key %q", key)
		}
	}
}

// Not parallel: t.Setenv mutates process state.
func TestKeyFromEnvironmentAcceptsBase64AndHex(t *testing.T) {
	t.Setenv("KF_TEST_KEY_B64", "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=")
	key, err := credentials.KeyFromEnvironment("KF_TEST_KEY_B64")
	if err != nil || len(key) != 32 {
		t.Fatalf("KeyFromEnvironment(base64) = (%d bytes, %v), want 32 bytes", len(key), err)
	}

	t.Setenv("KF_TEST_KEY_HEX", "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f")
	hexKey, err := credentials.KeyFromEnvironment("KF_TEST_KEY_HEX")
	if err != nil || !bytes.Equal(hexKey, key) {
		t.Fatalf("KeyFromEnvironment(hex) = (%x, %v), want the same key", hexKey, err)
	}

	t.Setenv("KF_TEST_KEY_SHORT", "dG9vLXNob3J0")
	if _, err := credentials.KeyFromEnvironment("KF_TEST_KEY_SHORT"); err == nil {
		t.Error("a short key was accepted")
	}

	if _, err := credentials.KeyFromEnvironment("KF_TEST_KEY_ABSENT"); !errors.Is(err, credentials.ErrNoKey) {
		t.Errorf("missing key error = %v, want ErrNoKey", err)
	}
}

// TestEveryStoredCredentialTypeStillResolves is the migration guarantee.
//
// A stored credential row is keyed by its type ID and its sealed payload by its
// field keys. Changing either — even by tidying a name — makes an existing
// credential unresolvable with no way to recover it, so every ID and every
// field key is pinned here as a literal rather than derived from the registry,
// which would assert nothing.
func TestEveryStoredCredentialTypeStillResolves(t *testing.T) {
	t.Parallel()

	want := map[string][]string{
		"httpBasicAuth":        {"user", "password"},
		"httpHeaderAuth":       {"name", "value"},
		"httpBearerAuth":       {"token"},
		"jwtAuth":              {"keyType", "secret", "publicKey", "privateKey", "algorithm"},
		"hmacAuth":             {"secret", "signatureHeader", "algorithm", "timestampHeader", "tolerance", "signedContent"},
		"httpQueryAuth":        {"name", "value"},
		"httpCustomAuth":       {"json"},
		"postgres":             {"host", "port", "database", "user", "password", "sslMode"},
		"mysql":                {"host", "port", "database", "user", "password", "tls"},
		"sqlite":               {"path"},
		"wahaApi":              {"baseUrl", "apiKey"},
		"telegramApi":          {"accessToken", "baseUrl"},
		"openAiApi":            {"apiKey", "url"},
		"openRouterApi":        {"apiKey"},
		"googleGeminiApi":      {"apiKey"},
		"smtp":                 {"user", "password", "host", "port", "secure", "disableStartTls"},
		"imap":                 {"user", "password", "host", "port", "secure", "allowUnauthorizedCerts"},
		"googleDriveOAuth2Api": {"clientId", "clientSecret", "access_token", "refresh_token", "expiry", "scope", "account"},
		"gmailOAuth2":          {"clientId", "clientSecret", "access_token", "refresh_token", "expiry", "scope", "account"},
	}
	// Added one by one rather than inside the literal: a longer key would make
	// gofmt realign every line above, for no change to them.
	for _, id := range []string{"googleSheetsOAuth2Api", "googleSheetsTriggerOAuth2Api"} {
		want[id] = []string{"clientId", "clientSecret", "access_token", "refresh_token", "expiry", "scope", "account"}
	}
	want["redis"] = []string{"password", "user", "host", "port", "database", "ssl", "disableTlsVerification"}
	want["rabbitmq"] = []string{"hostname", "port", "username", "password", "vhost", "ssl", "ca", "disableTlsVerification"}
	// The chat-ops types (FEAT-wzfz3d), under n8n's IDs and field keys.
	want["slackApi"] = []string{"accessToken", "signatureSecret"}
	want["discordBotApi"] = []string{"botToken"}
	want["discordWebhookApi"] = []string{"webhookUri"}
	want["whatsAppApi"] = []string{"accessToken", "businessAccountId"}
	want["whatsAppTriggerApi"] = []string{"clientId", "clientSecret", "verifyToken"}
	// The Facebook Graph API's access token, under n8n's ID and field.
	want["facebookGraphApi"] = []string{"accessToken"}
	// The SerpAPI tool's key (FEAT-nq1vsx), under n8n's ID and field.
	want["serpApi"] = []string{"apiKey"}
	// The generic OAuth2 credential (FEAT-c81kp3), under n8n's ID and keys.
	want["oAuth2Api"] = []string{
		"grantType", "authUrl", "accessTokenUrl", "clientId", "clientSecret", "scope",
		"authQueryParameters", "authentication", "access_token", "refresh_token", "expiry",
	}
	// The Qdrant vector store's instance (FEAT-bvyc0b), under n8n's ID and fields.
	want["qdrantApi"] = []string{"apiKey", "qdrantUrl"}
	// The OpenWeatherMap node's key, under n8n's ID and field.
	want["openWeatherMapApi"] = []string{"accessToken"}
	// The APITemplate.io node's key, under n8n's ID and field.
	want["apiTemplateIoApi"] = []string{"apiKey"}
	// The Supabase Vector Store's project and key, under n8n's ID and fields.
	want["supabaseApi"] = []string{"host", "serviceRole"}
	// The Google Calendar and Google Docs types (FEAT-2m24nh), under n8n's IDs.
	// YouTube's is n8n's ID too (youTubeOAuth2Api), on the same Google fields.
	// Google Tasks' is n8n's ID too (googleTasksOAuth2Api).
	for _, id := range []string{"googleCalendarOAuth2Api", "googleDocsOAuth2Api", "googleTasksOAuth2Api", "youTubeOAuth2Api"} {
		want[id] = []string{"clientId", "clientSecret", "access_token", "refresh_token", "expiry", "scope", "account"}
	}
	// The native model providers (FEAT-ppnetz), under n8n's IDs and fields.
	want["anthropicApi"] = []string{"apiKey", "url"}
	want["azureOpenAiApi"] = []string{"apiKey", "resourceName", "apiVersion", "endpoint"}
	// The native embeddings providers (FEAT-gcq50s), under n8n's IDs and fields.
	want["cohereApi"] = []string{"apiKey", "url"}
	want["mistralCloudApi"] = []string{"apiKey"}
	want["huggingFaceApi"] = []string{"apiKey"}
	// The Google service account, under n8n's ID and field keys.
	want["googleApi"] = []string{"email", "privateKey", "delegatedEmail", "region"}
	// An AWS access key (FEAT-gt1dor), under n8n's ID and field keys.
	want["aws"] = []string{"region", "accessKeyId", "secretAccessKey", "sessionToken"}
	// Airtable's personal access token, under n8n's ID and field.
	want["airtableTokenApi"] = []string{"accessToken"}
	// Pinecone's API key, under n8n's ID and field.
	want["pineconeApi"] = []string{"apiKey"}
	// A WordPress site and its application password, under n8n's ID and
	// fields, without n8n's switch that skips certificate checks.
	want["wordpressApi"] = []string{"url", "username", "password"}
	// A LinkedIn access token, under n8n's ID.
	want["linkedInOAuth2Api"] = []string{"accessToken"}
	// The types an HTTP Request in Predefined Credential Type mode signs
	// with in n8n's templates (FEAT-c81kp3), under n8n's IDs and fields.
	want["githubApi"] = []string{"server", "user", "accessToken"}
	want["googleAnalyticsOAuth2Api"] = []string{"clientId", "clientSecret", "access_token", "refresh_token", "expiry", "scope", "account"}
	// More types n8n's templates sign an HTTP Request with, under n8n's IDs
	// and fields.
	want["todoistApi"] = []string{"apiKey"}
	want["googlePalmApi"] = []string{"host", "apiKey"}
	want["virusTotalApi"] = []string{"accessToken"}
	want["zendeskApi"] = []string{"subdomain", "email", "apiToken"}
	want["notionApi"] = []string{"apiKey"}
	want["cloudflareApi"] = []string{"apiToken"}
	want["wooCommerceApi"] = []string{"url", "consumerKey", "consumerSecret"}
	want["googleOAuth2Api"] = []string{"clientId", "clientSecret", "access_token", "refresh_token", "expiry", "scope", "account"}
	want["googleAdsOAuth2Api"] = []string{"clientId", "clientSecret", "access_token", "refresh_token", "expiry", "scope", "account", "developerToken"}
	// An Outlook mailbox through Microsoft Graph, under n8n's ID; connected
	// with the same popup as the Google types.
	want["microsoftOutlookOAuth2Api"] = []string{"clientId", "clientSecret", "tenantId", "access_token", "refresh_token",
		"expiry", "scope", "useShared", "userPrincipalName", "account"}
	// The signed-in account's own OneDrive workbooks, connected the same way.
	want["microsoftExcelOAuth2Api"] = []string{"clientId", "clientSecret", "tenantId", "access_token", "refresh_token",
		"expiry", "scope", "account"}
	// A Reddit account under n8n's ID, connected with the same popup.
	want["redditOAuth2Api"] = []string{"clientId", "clientSecret", "access_token", "refresh_token", "expiry", "scope", "account"}
	// A Slack app connected to a workspace under n8n's ID, with the same
	// popup: the bot token, and the user token message search needs.
	want["slackOAuth2Api"] = []string{"clientId", "clientSecret", "scope", "userScope", "signatureSecret", "access_token",
		"refresh_token", "expiry", "user_access_token", "user_refresh_token", "user_expiry", "account"}
	// A Kafka cluster, under n8n's ID and fields.
	want["kafka"] = []string{"clientId", "brokers", "ssl", "ca", "cert", "key", "allowUnauthorizedCerts",
		"authentication", "username", "password", "saslMechanism"}

	// A Supabase account under n8n's ID, connected with the same popup; its
	// permissions are the OAuth app's, so it has no scope.
	want["supabaseOAuth2Api"] = []string{"clientId", "clientSecret", "access_token", "refresh_token", "expiry", "account"}

	registry := credentials.NewRegistry()
	if err := credentials.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	if got := len(registry.List()); got != len(want) {
		t.Errorf("registry holds %d types, want %d", got, len(want))
	}

	for id, keys := range want {
		credentialType, found := registry.Get(id)
		if !found {
			t.Errorf("credential type %q is no longer registered; every stored row of that type is unresolvable", id)
			continue
		}
		got := make([]string, 0, len(credentialType.Properties))
		for _, field := range credentialType.Properties {
			got = append(got, field.Key)
		}
		if len(got) != len(keys) {
			t.Errorf("%s field keys = %v, want %v", id, got, keys)
			continue
		}
		for index, key := range keys {
			if got[index] != key {
				t.Errorf("%s field %d = %q, want %q", id, index, got[index], key)
			}
		}
		// And a stored payload of that shape round-trips through the same
		// validation it was written under.
		payload := map[string]string{}
		for _, key := range keys {
			payload[key] = "value-" + key
		}
		if err := credentials.Validate(id, payload); err != nil {
			t.Errorf("a stored %s payload no longer validates: %v", id, err)
		}
	}
}

// TestAuthenticationIsDescribedNotSwitched is the point of the descriptor: a
// new credential type needs no Go change.
func TestAuthenticationIsDescribedNotSwitched(t *testing.T) {
	t.Parallel()

	registry := credentials.NewRegistry()
	if err := credentials.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	// A brand-new type, registered here with no change to the package. It is
	// deliberately not one this server ships: the claim under test is that a
	// type nobody wrote Go for still authenticates.
	if err := registry.Register(credentials.Type{
		ID: "exampleFixedHeaderApi", DisplayName: "Example fixed-header API",
		Properties: []property.PropertyDefinition{
			{Key: "baseUrl", Label: "Base URL", Kind: property.KindString, Required: true},
			{Key: "apiKey", Label: "API key", Kind: property.KindString, Required: true,
				TypeOptions: &property.TypeOptions{Password: true}},
		},
		Secrets:      []string{"apiKey"},
		Authenticate: &credentials.Authentication{Placement: credentials.PlacementHeader, Name: "X-Example-Key", Value: "{{ apiKey }}"},
	}); err != nil {
		t.Fatalf("Register(exampleFixedHeaderApi) error = %v", err)
	}

	for name, testCase := range map[string]struct {
		id     string
		fields map[string]string
		check  func(*testing.T, *http.Request)
	}{
		"basic": {
			id: "httpBasicAuth", fields: map[string]string{"user": "ada", "password": "secret"},
			check: func(t *testing.T, request *http.Request) {
				user, password, ok := request.BasicAuth()
				if !ok || user != "ada" || password != "secret" {
					t.Errorf("basic auth = %q/%q (ok %t)", user, password, ok)
				}
			},
		},
		"bearer": {
			id: "httpBearerAuth", fields: map[string]string{"token": "t-123"},
			check: func(t *testing.T, request *http.Request) {
				if got := request.Header.Get("Authorization"); got != "Bearer t-123" {
					t.Errorf("Authorization = %q", got)
				}
			},
		},
		"named header": {
			id: "httpHeaderAuth", fields: map[string]string{"name": "X-Api-Key", "value": "k-1"},
			check: func(t *testing.T, request *http.Request) {
				if got := request.Header.Get("X-Api-Key"); got != "k-1" {
					t.Errorf("X-Api-Key = %q", got)
				}
			},
		},
		"a type added with no Go change": {
			id: "exampleFixedHeaderApi", fields: map[string]string{"baseUrl": "https://api.test", "apiKey": "k-1"},
			check: func(t *testing.T, request *http.Request) {
				if got := request.Header.Get("X-Example-Key"); got != "k-1" {
					t.Errorf("X-Example-Key = %q, want the key applied", got)
				}
			},
		},
		// The shipped WAHA type is the same shape with the header name pinned,
		// which is what lets a generated pack authenticate with no Go at all.
		"the shipped WAHA type": {
			id: "wahaApi", fields: map[string]string{"baseUrl": "https://waha.test", "apiKey": "k-waha"},
			check: func(t *testing.T, request *http.Request) {
				if got := request.Header.Get("X-Api-Key"); got != "k-waha" {
					t.Errorf("X-Api-Key = %q, want the WAHA key", got)
				}
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			credentialType, _ := registry.Get(testCase.id)
			request := httptest.NewRequest(http.MethodGet, "https://example.test/x", nil)
			if err := credentials.ApplyAuthentication(request, credentialType, testCase.fields); err != nil {
				t.Fatalf("ApplyAuthentication() error = %v", err)
			}
			testCase.check(t, request)
		})
	}
}

// TestADatabaseCredentialRefusesToSignAnHTTPRequest covers refusal by absence.
// Saying "this type cannot authenticate an HTTP request" is a better error than
// a default branch reached by accident.
func TestADatabaseCredentialRefusesToSignAnHTTPRequest(t *testing.T) {
	t.Parallel()

	for _, id := range []string{"postgres", "mysql", "sqlite"} {
		credentialType, _ := credentials.Default().Get(id)
		request := httptest.NewRequest(http.MethodGet, "https://example.test/x", nil)
		err := credentials.ApplyAuthentication(request, credentialType, map[string]string{"password": "p"})
		if err == nil {
			t.Errorf("%s signed an HTTP request", id)
			continue
		}
		if !strings.Contains(err.Error(), id) {
			t.Errorf("%s error = %v, want it to name the type", id, err)
		}
	}
}

// TestAFieldValueIsNeverExpandedAsATemplate pins field templating to one pass.
// It used to substitute field by field in map order, so a value that happened
// to contain another field's marker was expanded again on some runs and not on
// others — which could put the secret where the descriptor put the name.
func TestAFieldValueIsNeverExpandedAsATemplate(t *testing.T) {
	t.Parallel()

	queryAuth, _ := credentials.Default().Get("httpQueryAuth")
	for name, test := range map[string]struct {
		fields map[string]string
		want   string
	}{
		"value names the name": {map[string]string{"name": "token", "value": "{{ name }}"}, "token=%7B%7B+name+%7D%7D"},
		"name names the value": {map[string]string{"name": "{{ value }}", "value": "s3cret"}, "%7B%7B+value+%7D%7D=s3cret"},
		"compact marker":       {map[string]string{"name": "token", "value": "{{name}}"}, "token=%7B%7Bname%7D%7D"},
		"marker with no field": {map[string]string{"name": "token", "value": "{{ other }}"}, "token=%7B%7B+other+%7D%7D"},
		"both name each other": {map[string]string{"name": "{{ value }}", "value": "{{ name }}"}, "%7B%7B+value+%7D%7D=%7B%7B+name+%7D%7D"},
	} {
		// Map order differs between ranges, so every pass has to agree.
		for range 100 {
			request := httptest.NewRequest(http.MethodGet, "https://api.example.test/items", nil)
			if err := credentials.ApplyAuthentication(request, queryAuth, test.fields); err != nil {
				t.Fatalf("%s: ApplyAuthentication() error = %v", name, err)
			}
			if got := request.URL.RawQuery; got != test.want {
				t.Fatalf("%s: query = %q, want %q", name, got, test.want)
			}
		}
	}
}

// TestADatabaseCredentialFormDefaultsToAVerifiedConnection keeps the form in
// step with sqlnode, which verifies the server's certificate when the field is
// empty: a new credential starts on the same mode an empty one gets.
func TestADatabaseCredentialFormDefaultsToAVerifiedConnection(t *testing.T) {
	t.Parallel()

	for id, want := range map[string]struct{ key, value string }{
		"postgres": {"sslMode", "verify-full"},
		"mysql":    {"tls", "true"},
	} {
		credentialType, _ := credentials.Default().Get(id)
		found := false
		for _, field := range credentialType.Fields() {
			if field.Key != want.key {
				continue
			}
			found = true
			if field.Default != want.value {
				t.Errorf("%s %s default = %q, want %q", id, want.key, field.Default, want.value)
			}
		}
		if !found {
			t.Errorf("%s has no %s field", id, want.key)
		}
	}
}

// TestRegistryRefusesDuplicatesAndUnknownSecrets keeps the registry honest.
func TestRegistryRefusesDuplicatesAndUnknownSecrets(t *testing.T) {
	t.Parallel()

	registry := credentials.NewRegistry()
	base := credentials.Type{
		ID: "test.type", DisplayName: "Test",
		Properties: []property.PropertyDefinition{
			{Key: "token", Label: "Token", Kind: property.KindString},
		},
	}
	if err := registry.Register(base); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	if err := registry.Register(base); err == nil {
		t.Error("a duplicate credential type ID was accepted")
	}

	colliding := credentials.Type{
		ID: "test.collide", DisplayName: "Collide",
		Properties: []property.PropertyDefinition{
			{Key: "token", Label: "Token", Kind: property.KindString},
			{Key: "token", Label: "Token again", Kind: property.KindString},
		},
	}
	err := registry.Register(colliding)
	if err == nil {
		t.Error("colliding field keys were accepted")
	} else if !strings.Contains(err.Error(), "token") {
		t.Errorf("error = %v, want the offending key named", err)
	}

	if err := registry.Register(credentials.Type{
		ID: "test.badsecret", DisplayName: "Bad secret",
		Properties: []property.PropertyDefinition{{Key: "a", Label: "A", Kind: property.KindString}},
		Secrets:    []string{"nonexistent"},
	}); err == nil {
		t.Error("a secret naming an unknown field was accepted")
	}
}

// TestMaskingAndNonDisclosureAreSeparateFlags is the trap the ticket names.
//
// A field masked in the UI is not the same as a field the API never returns.
// Conflating them would make a masked-but-readable field come back as the
// placeholder, and users would overwrite real values with it.
func TestMaskingAndNonDisclosureAreSeparateFlags(t *testing.T) {
	t.Parallel()

	credentialType := credentials.Type{
		ID: "test.flags", DisplayName: "Flags",
		Properties: []property.PropertyDefinition{
			// Masked in the UI but readable back.
			{Key: "pin", Label: "PIN", Kind: property.KindString,
				TypeOptions: &property.TypeOptions{Password: true}},
			// Masked and never returned.
			{Key: "token", Label: "Token", Kind: property.KindString,
				TypeOptions: &property.TypeOptions{Password: true}},
		},
		Secrets: []string{"token"},
	}

	fields := credentialType.Fields()
	byKey := map[string]bool{}
	for _, field := range fields {
		byKey[field.Key] = field.Secret
	}
	if byKey["pin"] {
		t.Error("a password-masked field was marked non-disclosable; its real value must still be readable")
	}
	if !byKey["token"] {
		t.Error("a declared secret was not marked non-disclosable")
	}

	// A third flag the flat shape carries from the property language: when a
	// field is shown. The JWT type's three key fields each belong to one key
	// type, and a form that showed all of them asked for a passphrase and a
	// PEM key at once.
	jwt, _ := credentials.Lookup("jwtAuth")
	shownFor := map[string]any{}
	for _, field := range jwt.Fields {
		if len(field.VisibleWhen) == 1 && field.VisibleWhen[0].Key == "keyType" {
			shownFor[field.Key] = field.VisibleWhen[0].Equals
		} else if len(field.VisibleWhen) != 0 {
			t.Errorf("jwtAuth %s visibleWhen = %+v, want one keyType condition or none", field.Key, field.VisibleWhen)
		}
	}
	if len(shownFor) != 3 || shownFor["secret"] != "passphrase" || shownFor["publicKey"] != "pemKey" || shownFor["privateKey"] != "pemKey" {
		t.Errorf("jwtAuth conditional fields = %v, want secret for a passphrase and both keys for a PEM key", shownFor)
	}
	if len(fields[0].VisibleWhen) != 0 {
		t.Errorf("a field with no rule carries visibleWhen = %+v", fields[0].VisibleWhen)
	}
}
