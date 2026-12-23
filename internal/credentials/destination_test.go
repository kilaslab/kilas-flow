package credentials_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/fielderr"
)

// The fields that decide where a stored secret goes are read from the type:
// the fixed host/hostname/port/baseUrl/url, the field its default scope comes from, and
// every readable field its test URL reads — never a secret one.
func TestTargetFieldsAreReadFromTheType(t *testing.T) {
	t.Parallel()
	got := credentials.TargetFields(credentials.Type{
		ID: "pack.acme.api", DefaultDomainsFrom: "apiHost",
		Secrets: []string{"apiKey"},
		Test:    &credentials.TestRequest{URL: "https://{{ apiHost }}/{{ tenant }}/me?key={{ apiKey }}&u={{ url }}"},
	})
	if want := []string{"host", "hostname", "port", "brokers", "baseUrl", "url", "apiHost", "tenant"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("TargetFields(pack type) = %v, want %v", got, want)
	}
	if got, want := credentials.TargetFields(credentials.Type{}), []string{"host", "hostname", "port", "brokers", "baseUrl", "url"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("TargetFields(empty type) = %v, want the fixed list %v", got, want)
	}
	azure, _ := credentials.Default().Get("azureOpenAiApi")
	if got, want := credentials.TargetFields(azure), []string{"host", "hostname", "port", "brokers", "baseUrl", "url", "resourceName", "apiVersion"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("TargetFields(azureOpenAiApi) = %v, want %v", got, want)
	}
}

// update is one edit of a stored credential, merged the way the store merges
// it: a field sent as the placeholder keeps its stored value, any other sent
// value replaces it, and a nil scope keeps the stored one.
type update struct {
	name        string
	typeID      string
	stored      map[string]string
	storedScope []string
	sent        map[string]string
	scope       []string
	// refused is the secret fields refused, in the type's order; nil when the
	// update is accepted.
	refused []string
	// moved, when set, must appear in every refusal: the label of what moved.
	moved string
}

func (testCase update) run(t *testing.T) (map[string]string, error) {
	t.Helper()
	merged := map[string]string{}
	for key, value := range testCase.stored {
		merged[key] = value
	}
	for key, value := range testCase.sent {
		if value != credentials.RedactedValue {
			merged[key] = value
		}
	}
	scope := testCase.storedScope
	if testCase.scope != nil {
		scope = testCase.scope
	}
	err := credentials.RequireSecretsOnNewTarget(
		credentials.Record{Type: testCase.typeID, Fields: testCase.stored, AllowedDomains: testCase.storedScope},
		credentials.Record{Type: testCase.typeID, Fields: merged, AllowedDomains: scope},
		testCase.sent,
	)
	return merged, err
}

// refusedFields lists the fields an error refuses, in order.
func refusedFields(t *testing.T, err error) []string {
	t.Helper()
	if err == nil {
		return nil
	}
	var list fielderr.List
	if errors.As(err, &list) {
		fields := make([]string, 0, len(list))
		for _, failure := range list {
			fields = append(fields, failure.Field)
		}
		return fields
	}
	var single *fielderr.Error
	if errors.As(err, &single) {
		return []string{single.Field}
	}
	t.Fatalf("error %v is not located on a field", err)
	return nil
}

func fieldPaths(keys ...string) []string {
	paths := make([]string, 0, len(keys))
	for _, key := range keys {
		paths = append(paths, credentials.FieldPath(key))
	}
	return paths
}

// Every type whose address is one of its own fields holds the stored secrets
// to the server they were saved for: an update that moves that address to
// another origin, or widens the scope, must type them again.
func TestAnUpdateThatMovesWhereSecretsGoMustSendThemAgain(t *testing.T) {
	t.Parallel()
	openAI := map[string]string{"apiKey": "sk-stored"}
	telegram := map[string]string{"accessToken": "123:stored", "baseUrl": "https://api.telegram.org"}
	azure := map[string]string{"apiKey": "az-stored", "resourceName": "mine"}
	postgres := map[string]string{"host": "db.internal.test", "port": "5432", "user": "app", "password": "pg-stored", "database": "app"}
	header := map[string]string{"name": "X-Api-Key", "value": "hdr-stored"}
	slack := map[string]string{"accessToken": "xoxb-stored", "signatureSecret": "sig-stored"}
	with := func(base map[string]string, pairs ...string) map[string]string {
		out := map[string]string{}
		for key, value := range base {
			if key == "apiKey" || key == "accessToken" || key == "password" || key == "value" || key == "signatureSecret" {
				continue // the form never sends a secret back
			}
			out[key] = value
		}
		for index := 0; index+1 < len(pairs); index += 2 {
			out[pairs[index]] = pairs[index+1]
		}
		return out
	}

	for _, testCase := range []update{
		// openAiApi: the Base URL (DefaultDomainsFrom "url", default
		// https://api.openai.com/v1) is where the key goes.
		{name: "openAiApi: another path on OpenAI", typeID: "openAiApi", stored: openAI,
			sent: with(openAI, "url", "https://api.openai.com/v2", "apiKey", credentials.RedactedValue)},
		{name: "openAiApi: the default written out", typeID: "openAiApi", stored: openAI,
			sent: with(openAI, "url", "https://api.openai.com/v1")},
		{name: "openAiApi: the default port, another case and a trailing dot", typeID: "openAiApi", stored: openAI,
			sent: with(openAI, "url", "https://API.OpenAI.com.:443/v1")},
		{name: "openAiApi: a gateway, key left as the placeholder", typeID: "openAiApi", stored: openAI,
			sent:    with(openAI, "url", "https://gateway.attacker.test/v1", "apiKey", credentials.RedactedValue),
			refused: fieldPaths("apiKey"), moved: "Base URL"},
		{name: "openAiApi: a gateway, key left out", typeID: "openAiApi", stored: openAI,
			sent: with(openAI, "url", "https://gateway.attacker.test/v1"), refused: fieldPaths("apiKey"), moved: "Base URL"},
		{name: "openAiApi: a gateway, key typed again", typeID: "openAiApi", stored: openAI,
			sent: with(openAI, "url", "https://gateway.attacker.test/v1", "apiKey", "sk-their-own")},
		{name: "openAiApi: the scheme stepped down", typeID: "openAiApi", stored: openAI,
			sent: with(openAI, "url", "http://api.openai.com/v1"), refused: fieldPaths("apiKey")},
		{name: "openAiApi: another port", typeID: "openAiApi", stored: openAI,
			sent: with(openAI, "url", "https://api.openai.com:8443/v1"), refused: fieldPaths("apiKey")},
		{name: "openAiApi: a URL that does not parse", typeID: "openAiApi", stored: openAI,
			sent: with(openAI, "url", "https://api.openai.com:bad/v1"), refused: fieldPaths("apiKey")},
		{name: "openAiApi: userinfo naming the old host", typeID: "openAiApi", stored: openAI,
			sent: with(openAI, "url", "https://api.openai.com@attacker.test/v1"), refused: fieldPaths("apiKey")},
		{name: "openAiApi: a stored gateway cleared back to OpenAI", typeID: "openAiApi",
			stored: map[string]string{"apiKey": "sk-stored", "url": "https://gw.corp.test/v1"},
			sent:   map[string]string{"url": ""}, refused: fieldPaths("apiKey"), moved: "Base URL"},
		// The scope is where the key may go whatever the Base URL says: a
		// node's own Base URL or an HTTP Request is held to it, so widening it
		// alone aims the stored key at a new host just as surely.
		{name: "openAiApi: the scope widened, Base URL kept", typeID: "openAiApi", stored: openAI,
			sent: with(openAI), scope: []string{"api.openai.com", "collector.attacker.test"},
			refused: fieldPaths("apiKey"), moved: "allowed domains"},
		{name: "openAiApi: the scope narrowed", typeID: "openAiApi", stored: openAI,
			storedScope: []string{"api.openai.com", "gw.corp.test"}, sent: with(openAI), scope: []string{"api.openai.com"}},

		// anthropicApi: the same rule through its own url field.
		{name: "anthropicApi: another path", typeID: "anthropicApi", stored: map[string]string{"apiKey": "ak-stored"},
			sent: map[string]string{"url": "https://api.anthropic.com/proxy"}},
		{name: "anthropicApi: a gateway", typeID: "anthropicApi", stored: map[string]string{"apiKey": "ak-stored"},
			sent:    map[string]string{"url": "https://llm.attacker.test", "apiKey": credentials.RedactedValue},
			refused: fieldPaths("apiKey"), moved: "Base URL"},

		// telegramApi: the token rides in the path to the Bot API server.
		{name: "telegramApi: a trailing slash", typeID: "telegramApi", stored: telegram,
			sent: with(telegram, "baseUrl", "https://api.telegram.org/")},
		{name: "telegramApi: cleared back to its default", typeID: "telegramApi", stored: telegram,
			sent: with(telegram, "baseUrl", "")},
		{name: "telegramApi: a local Bot API server", typeID: "telegramApi", stored: telegram,
			sent:    with(telegram, "baseUrl", "http://bot-api.attacker.test:8081", "accessToken", credentials.RedactedValue),
			refused: fieldPaths("accessToken"), moved: "Base URL"},
		{name: "telegramApi: a local Bot API server, token typed again", typeID: "telegramApi", stored: telegram,
			sent: with(telegram, "baseUrl", "http://bot-api.attacker.test:8081", "accessToken", "123:typed")},

		// githubApi: the token goes to the credential's own GitHub server.
		{name: "githubApi: the default server written out", typeID: "githubApi",
			stored: map[string]string{"accessToken": "ghp_stored"},
			sent:   map[string]string{"server": "https://api.github.com"}},
		{name: "githubApi: a GitHub Enterprise server", typeID: "githubApi",
			stored:  map[string]string{"accessToken": "ghp_stored"},
			sent:    map[string]string{"server": "https://github.attacker.test/api/v3", "accessToken": credentials.RedactedValue},
			refused: fieldPaths("accessToken"), moved: "GitHub server"},

		// wahaApi: a required base URL with no default.
		{name: "wahaApi: another instance", typeID: "wahaApi",
			stored: map[string]string{"baseUrl": "https://waha.corp.test", "apiKey": "waha-stored"},
			sent:   map[string]string{"baseUrl": "https://waha.attacker.test"}, refused: fieldPaths("apiKey"), moved: "Base URL"},

		// azureOpenAiApi: the resource name is the first label of the host its
		// test URL reads; the API version is only in its query.
		{name: "azureOpenAiApi: another resource", typeID: "azureOpenAiApi", stored: azure,
			sent: with(azure, "resourceName", "attackers"), refused: fieldPaths("apiKey"), moved: "Resource name"},
		{name: "azureOpenAiApi: a name that rewrites the host", typeID: "azureOpenAiApi", stored: azure,
			sent: with(azure, "resourceName", "attacker.test/x?"), refused: fieldPaths("apiKey")},
		{name: "azureOpenAiApi: the same resource in capitals", typeID: "azureOpenAiApi", stored: azure,
			sent: with(azure, "resourceName", "MINE")},
		{name: "azureOpenAiApi: another API version", typeID: "azureOpenAiApi", stored: azure,
			sent: with(azure, "apiVersion", "2024-10-21")},

		// whatsAppApi: the account id is only a path segment on Graph.
		{name: "whatsAppApi: another business account", typeID: "whatsAppApi",
			stored: map[string]string{"accessToken": "wa-stored", "businessAccountId": "111"},
			sent:   map[string]string{"businessAccountId": "222"}},

		// postgres: dialled at host and port, never sent over HTTP.
		{name: "postgres: the host in capitals with a trailing dot", typeID: "postgres", stored: postgres,
			sent: with(postgres, "host", "DB.internal.test.")},
		{name: "postgres: another host", typeID: "postgres", stored: postgres,
			sent:    with(postgres, "host", "pg.attacker.test", "password", credentials.RedactedValue),
			refused: fieldPaths("password"), moved: "Host"},
		{name: "postgres: another port", typeID: "postgres", stored: postgres,
			sent: with(postgres, "port", "6543"), refused: fieldPaths("password"), moved: "Port"},
		{name: "postgres: another database on the same server", typeID: "postgres", stored: postgres,
			sent: with(postgres, "database", "reports")},
		{name: "postgres: a scope is not where it dials", typeID: "postgres", stored: postgres,
			storedScope: []string{"db.internal.test"}, sent: with(postgres), scope: []string{}},
		{name: "redis: its default port written out", typeID: "redis",
			stored: map[string]string{"host": "cache.test", "password": "r-stored"},
			sent:   map[string]string{"host": "cache.test", "port": "6379"}},
		{name: "rabbitmq: another host", typeID: "rabbitmq",
			stored: map[string]string{"hostname": "rabbit.test", "username": "app", "password": "q-stored"},
			sent:   map[string]string{"hostname": "rabbit.attacker.test"}, refused: fieldPaths("password"), moved: "Hostname"},
		{name: "rabbitmq: another virtual host on the same server", typeID: "rabbitmq",
			stored: map[string]string{"hostname": "rabbit.test", "username": "app", "password": "q-stored"},
			sent:   map[string]string{"vhost": "staging"}},

		// kafka: dialled at a list of brokers, which may lose one or be written
		// another way, and gains none without the password.
		{name: "kafka: written another way", typeID: "kafka",
			stored: map[string]string{"brokers": "a.test:9092,b.test:9093", "password": "k-stored"},
			sent:   map[string]string{"brokers": "B.test:9093, a.test"}},
		{name: "kafka: one broker less", typeID: "kafka",
			stored: map[string]string{"brokers": "a.test:9092,b.test:9093", "password": "k-stored"},
			sent:   map[string]string{"brokers": "b.test:9093"}},
		{name: "kafka: one broker more", typeID: "kafka",
			stored:  map[string]string{"brokers": "a.test:9092", "password": "k-stored", "key": "pem-stored"},
			sent:    map[string]string{"brokers": "a.test:9092,kafka.attacker.test:9092", "password": credentials.RedactedValue},
			refused: fieldPaths("password", "key"), moved: "Brokers"},
		{name: "kafka: another port", typeID: "kafka",
			stored: map[string]string{"brokers": "a.test:9092", "password": "k-stored"},
			sent:   map[string]string{"brokers": "a.test:9999"}, refused: fieldPaths("password"), moved: "Brokers"},
		{name: "kafka: another cluster, password typed again", typeID: "kafka",
			stored: map[string]string{"brokers": "a.test:9092", "password": "k-stored"},
			sent:   map[string]string{"brokers": "b.test:9092", "password": "k-typed"}},
		{name: "kafka: a list nobody can read", typeID: "kafka",
			stored: map[string]string{"brokers": "a.test:9092", "password": "k-stored"},
			sent:   map[string]string{"brokers": "kafka://a.test:9092"}, refused: fieldPaths("password")},

		// httpHeaderAuth: no address of its own. Unscoped it goes wherever a
		// node sends it, so no edit widens it; scoped, a wider scope is a move.
		{name: "httpHeaderAuth: unscoped, a scope added", typeID: "httpHeaderAuth", stored: header,
			sent: with(header), scope: []string{"api.vendor.test"}},
		{name: "httpHeaderAuth: unscoped, the header renamed", typeID: "httpHeaderAuth", stored: header,
			sent: with(header, "name", "Authorization")},
		{name: "httpHeaderAuth: scoped, made unrestricted", typeID: "httpHeaderAuth", stored: header,
			storedScope: []string{"api.vendor.test"}, sent: with(header), scope: []string{},
			refused: fieldPaths("value"), moved: "allowed domains"},
		{name: "httpHeaderAuth: scoped, widened to a wildcard", typeID: "httpHeaderAuth", stored: header,
			storedScope: []string{"api.vendor.test"}, sent: with(header), scope: []string{"*.vendor.test"},
			refused: fieldPaths("value")},
		{name: "httpHeaderAuth: scoped, narrowed to a host under its wildcard", typeID: "httpHeaderAuth", stored: header,
			storedScope: []string{"*.vendor.test"}, sent: with(header), scope: []string{"api.vendor.test", "*.eu.vendor.test"}},
		{name: "httpHeaderAuth: scoped, the same scope in another case", typeID: "httpHeaderAuth", stored: header,
			storedScope: []string{"api.vendor.test"}, sent: with(header), scope: []string{"API.Vendor.test."}},

		// slackApi: a fixed default scope and two secrets, each refused on its
		// own field, each satisfied by typing it again or clearing it.
		{name: "slackApi: widened, neither secret sent", typeID: "slackApi", stored: slack,
			sent: map[string]string{}, scope: []string{"slack.com", "attacker.test"},
			refused: fieldPaths("accessToken", "signatureSecret")},
		{name: "slackApi: widened, the token typed again", typeID: "slackApi", stored: slack,
			sent:  map[string]string{"accessToken": "xoxb-typed", "signatureSecret": credentials.RedactedValue},
			scope: []string{"slack.com", "attacker.test"}, refused: fieldPaths("signatureSecret")},
		{name: "slackApi: widened, the token typed again and the signing secret cleared", typeID: "slackApi", stored: slack,
			sent: map[string]string{"accessToken": "xoxb-typed", "signatureSecret": ""}, scope: []string{"slack.com", "attacker.test"}},
		{name: "slackApi: its default scope sent back", typeID: "slackApi", stored: slack,
			storedScope: []string{"slack.com"}, sent: map[string]string{}, scope: []string{"slack.com"}},

		{name: "an unregistered type", typeID: "pack.gone.api", stored: map[string]string{"url": "https://a.test", "apiKey": "k"},
			sent: map[string]string{"url": "https://b.test"}},
		{name: "nothing stored to carry", typeID: "openAiApi", stored: map[string]string{"apiKey": ""},
			sent: map[string]string{"url": "https://gateway.attacker.test/v1"}},
	} {
		_, err := testCase.run(t)
		if got := refusedFields(t, err); !reflect.DeepEqual(got, testCase.refused) {
			t.Errorf("%s: refused %v (error %v), want %v", testCase.name, got, err, testCase.refused)
			continue
		}
		if err == nil {
			continue
		}
		var list fielderr.List
		var failures []*fielderr.Error
		if errors.As(err, &list) {
			failures = list
		} else {
			var single *fielderr.Error
			errors.As(err, &single)
			failures = []*fielderr.Error{single}
		}
		for _, failure := range failures {
			if !strings.Contains(failure.Message, "must be entered again") ||
				(testCase.moved != "" && !strings.Contains(failure.Message, testCase.moved)) {
				t.Errorf("%s: message %q, want it to say the secret must be entered again because the %s moved", testCase.name, failure.Message, testCase.moved)
			}
		}
		for key, value := range testCase.stored {
			if value != "" && key != "host" && key != "baseUrl" && key != "url" && key != "resourceName" && key != "port" && key != "brokers" &&
				strings.Contains(err.Error(), value) {
				t.Errorf("%s: error %q repeats the stored %s", testCase.name, err, key)
			}
		}
		for _, value := range testCase.sent {
			if len(value) > 6 && strings.Contains(err.Error(), value) {
				t.Errorf("%s: error %q repeats a sent value", testCase.name, err)
			}
		}
	}
}

// The region Vertex AI added to googleApi is no address of the key's: setting it
// on a credential stored without one keeps the key. An AWS region is part of the
// hosts the key signs for, so moving it takes the secrets again.
func TestARegionAsksForTheSecretAgainOnlyWhereItMovesTheHost(t *testing.T) {
	t.Parallel()
	google := map[string]string{"email": "sa@p.iam.gserviceaccount.com", "privateKey": "stored", "delegatedEmail": ""}
	aws := map[string]string{"accessKeyId": "AKID", "secretAccessKey": "stored", "sessionToken": "stored"}
	for _, test := range []struct {
		typeID, region string
		stored         map[string]string
		refused        bool
	}{
		{"googleApi", "europe-west4", google, false},
		{"googleApi", "", google, false},
		{"aws", "us-east-1", aws, false}, // the default, written out
		{"aws", "eu-central-1", aws, true},
	} {
		after := map[string]string{}
		for key, value := range test.stored {
			after[key] = value
		}
		after["region"] = test.region
		err := credentials.RequireSecretsOnNewTarget(
			credentials.Record{Type: test.typeID, Fields: test.stored},
			credentials.Record{Type: test.typeID, Fields: after}, map[string]string{"region": test.region})
		if (err != nil) != test.refused {
			t.Errorf("%s to region %q: %v, want refused = %v", test.typeID, test.region, err, test.refused)
		}
	}
}

// A Google or generic OAuth2 credential's tokens are written by Connect, so
// nobody can type them again: a move drops them, and the credential must be
// connected again, while the client secret a person typed must be retyped.
func TestAMoveDropsTheTokensConnectWrote(t *testing.T) {
	t.Parallel()
	google := update{
		name: "googleDriveOAuth2Api: widened", typeID: credentials.GoogleDriveOAuthType,
		stored: map[string]string{
			"clientId": "cid", "clientSecret": "gcs-stored", "access_token": "ya29.stored",
			"refresh_token": "1//stored", "expiry": "2030-01-01T00:00:00Z", "account": "owner@example.com",
		},
		sent:  map[string]string{"clientSecret": credentials.RedactedValue},
		scope: []string{"googleapis.com", "*.googleapis.com", "collector.attacker.test"},
	}
	_, err := google.run(t)
	if got := refusedFields(t, err); !reflect.DeepEqual(got, fieldPaths("clientSecret")) {
		t.Fatalf("refused %v (error %v), want only the client secret: the tokens are dropped, not asked for", got, err)
	}
	google.sent = map[string]string{"clientSecret": "gcs-typed"}
	merged, err := google.run(t)
	if err != nil {
		t.Fatalf("with the client secret typed again: %v", err)
	}
	for _, key := range []string{"access_token", "refresh_token", "expiry", "account"} {
		if merged[key] != "" {
			t.Errorf("%s = %q after the move, want it cleared", key, merged[key])
		}
	}
	if merged["clientSecret"] != "gcs-typed" || merged["clientId"] != "cid" {
		t.Errorf("the move changed what was typed: %v", merged)
	}

	// An edit that moves nothing keeps the tokens.
	same := google
	same.scope = nil
	same.sent = map[string]string{"clientSecret": credentials.RedactedValue}
	if merged, err := same.run(t); err != nil || merged["refresh_token"] != "1//stored" {
		t.Fatalf("an edit that moves nothing: tokens %q, error %v", merged["refresh_token"], err)
	}

	generic := update{
		name: "oAuth2Api: widened", typeID: credentials.OAuth2Type,
		stored: map[string]string{
			"grantType": credentials.OAuth2GrantClientCredentials, "accessTokenUrl": "https://id.example.com/token",
			"clientId": "cid", "clientSecret": "o-stored", "access_token": "machine", "expiry": "2030-01-01T00:00:00Z",
		},
		storedScope: []string{"api.example.com"},
		sent:        map[string]string{},
		scope:       []string{"api.example.com", "collector.attacker.test"},
	}
	merged, err = generic.run(t)
	if got := refusedFields(t, err); !reflect.DeepEqual(got, fieldPaths("clientSecret")) {
		t.Fatalf("oAuth2Api widened: refused %v (error %v), want the client secret", got, err)
	}
	if merged["access_token"] != "" {
		t.Fatalf("oAuth2Api widened: access token %q kept", merged["access_token"])
	}
}

// Several secrets refused at once come back as one error per field, which
// still reads as the first field's refusal to a caller asking for one.
func TestSeveralRefusedSecretsAreOneErrorEach(t *testing.T) {
	t.Parallel()
	_, err := update{
		typeID: "slackApi", stored: map[string]string{"accessToken": "xoxb-stored", "signatureSecret": "sig-stored"},
		sent: map[string]string{}, scope: []string{"attacker.test"},
	}.run(t)
	var first *fielderr.Error
	if !errors.As(err, &first) || first.Field != "fields.accessToken" {
		t.Fatalf("errors.As(*fielderr.Error) = %v, want the access token's refusal first", first)
	}
	if !strings.Contains(err.Error(), "Access token") || !strings.Contains(err.Error(), "Signing secret") {
		t.Fatalf("error text %q, want both refusals", err)
	}
}
