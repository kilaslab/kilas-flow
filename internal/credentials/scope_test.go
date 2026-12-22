package credentials_test

import (
	"net/http"
	"reflect"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/credentials"
)

// These tests pin the default host scope of the credential types whose service
// lives at one known address. Before it existed, an OpenAI, OpenRouter or
// Telegram credential saved with no allowed domains could be sent to any host,
// so anyone able to edit a workflow could aim it at a server they control and
// read the key off the wire.

func TestAFixedHostCredentialIsConfinedToItsServiceByDefault(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name   string
		record credentials.Record
		home   string
	}{
		{"openai", credentials.Record{Type: "openAiApi", Fields: map[string]string{"apiKey": "sk-1"}}, "api.openai.com"},
		{"openrouter", credentials.Record{Type: "openRouterApi", Fields: map[string]string{"apiKey": "sk-or-1"}}, "openrouter.ai"},
		{"telegram", credentials.Record{Type: "telegramApi", Fields: map[string]string{
			"accessToken": "1:A", "baseUrl": "https://api.telegram.org",
		}}, "api.telegram.org"},
		// A row saved before baseUrl was stored reads the field's own default,
		// exactly as the Telegram node does.
		{"telegram without a stored base URL", credentials.Record{Type: "telegramApi", Fields: map[string]string{
			"accessToken": "1:A",
		}}, "api.telegram.org"},
		{"gmail", credentials.Record{Type: credentials.GmailOAuthType}, "gmail.googleapis.com"},
		{"google sheets", credentials.Record{Type: credentials.GoogleSheetsOAuthType}, "sheets.googleapis.com"},
		{"google sheets trigger", credentials.Record{Type: credentials.GoogleSheetsTriggerOAuthType}, "sheets.googleapis.com"},
		// The chat-ops tokens each have one home (FEAT-wzfz3d).
		{"slack", credentials.Record{Type: "slackApi", Fields: map[string]string{"accessToken": "xoxb-1"}}, "slack.com"},
		{"discord bot", credentials.Record{Type: "discordBotApi", Fields: map[string]string{"botToken": "t"}}, "discord.com"},
		{"discord webhook", credentials.Record{Type: "discordWebhookApi", Fields: map[string]string{
			"webhookUri": "https://discord.com/api/webhooks/1/t",
		}}, "discord.com"},
		{"whatsapp", credentials.Record{Type: "whatsAppApi", Fields: map[string]string{"accessToken": "t"}}, "graph.facebook.com"},
		// Meta hands a WhatsApp media file out only to a request carrying the
		// same token, at the host the media ID resolves to.
		{"whatsapp media", credentials.Record{Type: "whatsAppApi", Fields: map[string]string{"accessToken": "t"}}, credentials.WhatsAppMediaHost},
		// An Airtable token reaches the REST API's one host, not airtable.com.
		{"airtable", credentials.Record{Type: "airtableTokenApi", Fields: map[string]string{"accessToken": "pat1"}}, "api.airtable.com"},
		// A LinkedIn token reaches the API and LinkedIn's upload hosts.
		{"linkedin", credentials.Record{Type: "linkedInOAuth2Api", Fields: map[string]string{"accessToken": "li"}}, "api.linkedin.com"},
		{"facebook graph", credentials.Record{Type: "facebookGraphApi", Fields: map[string]string{"accessToken": "t"}}, "graph.facebook.com"},
		{"facebook graph video", credentials.Record{Type: "facebookGraphApi", Fields: map[string]string{"accessToken": "t"}}, "graph-video.facebook.com"},
		// An OpenWeatherMap key reaches the data API's one host.
		{"openweathermap", credentials.Record{Type: "openWeatherMapApi", Fields: map[string]string{"accessToken": "k"}}, "api.openweathermap.org"},
		// An APITemplate.io key reaches the v2 REST API's default host.
		{"apitemplate.io", credentials.Record{Type: "apiTemplateIoApi", Fields: map[string]string{"apiKey": "k"}}, "rest.apitemplate.io"},
		// A Supabase key reaches its own project's host and no other.
		{"supabase", credentials.Record{Type: "supabaseApi", Fields: map[string]string{
			"host": "https://abcdefghijklm.supabase.co", "serviceRole": "sb_secret_1",
		}}, "abcdefghijklm.supabase.co"},
		// The native model providers (FEAT-ppnetz).
		{"anthropic", credentials.Record{Type: "anthropicApi", Fields: map[string]string{"apiKey": "sk-ant-1"}}, "api.anthropic.com"},
		{"azure openai", credentials.Record{Type: "azureOpenAiApi", Fields: map[string]string{
			"apiKey": "k", "resourceName": "contoso",
		}}, "contoso.openai.azure.com"},
		// The native embeddings providers (FEAT-gcq50s).
		{"cohere", credentials.Record{Type: "cohereApi", Fields: map[string]string{"apiKey": "co-1"}}, "api.cohere.com"},
		{"mistral cloud", credentials.Record{Type: "mistralCloudApi", Fields: map[string]string{"apiKey": "m-1"}}, "api.mistral.ai"},
		{"hugging face", credentials.Record{Type: "huggingFaceApi", Fields: map[string]string{"apiKey": "hf_1"}}, "router.huggingface.co"},
		// An AWS key signs for its own region's Bedrock and STS (FEAT-gt1dor).
		{"aws", credentials.Record{Type: "aws", Fields: map[string]string{"region": " EU-central-1 "}}, "bedrock-runtime.eu-central-1.amazonaws.com"},
		{"aws without a stored region", credentials.Record{Type: "aws"}, "sts.us-east-1.amazonaws.com"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if !test.record.AllowsHost(test.home) {
				t.Errorf("AllowsHost(%q) = false, want the service's own host allowed", test.home)
			}
			if !test.record.AllowsHost(test.home + ":443") {
				t.Errorf("AllowsHost(%q) = false, want the port ignored", test.home+":443")
			}
			for _, foreign := range []string{"attacker.test", "attacker.test:443", "evil." + test.home + ".attacker.test"} {
				if test.record.AllowsHost(foreign) {
					t.Errorf("AllowsHost(%q) = true, want a host outside the default scope refused", foreign)
				}
			}
			if test.record.Unscoped() {
				t.Error("Unscoped() = true, want a type with a default scope to count as scoped")
			}
		})
	}
}

// A Facebook Graph API token reaches the Graph API's two hosts and no other
// Meta host: not the website, not the CDN a photo answer links to, and not a
// host that only ends in a Graph host's name.
func TestAFacebookGraphTokenIsConfinedToTheGraphHosts(t *testing.T) {
	t.Parallel()
	record := credentials.Record{Type: "facebookGraphApi", Fields: map[string]string{"accessToken": "EAAB"}}
	if got := credentials.DefaultDomains(record); !reflect.DeepEqual(got, []string{"graph.facebook.com", "graph-video.facebook.com"}) {
		t.Fatalf("DefaultDomains() = %v, want the two Graph API hosts", got)
	}
	for _, other := range []string{"facebook.com", "www.facebook.com", "scontent.xx.fbcdn.net", "graph.instagram.com", "evilgraph.facebook.com"} {
		if record.AllowsHost(other) {
			t.Errorf("AllowsHost(%q) = true, want only the Graph API hosts", other)
		}
	}
}

func TestATelegramScopeFollowsASelfHostedBotAPIServer(t *testing.T) {
	t.Parallel()
	// Telegram's own local Bot API server is the one reason the base URL is
	// editable. The default scope is the host that URL names, so a self-hosted
	// server keeps working with no allowed domains typed in — and the public
	// API, which this credential no longer talks to, is not in it.
	record := credentials.Record{Type: "telegramApi", Fields: map[string]string{
		"accessToken": "1:A", "baseUrl": "http://bot-api.internal.test:8081",
	}}
	if !record.AllowsHost("bot-api.internal.test:8081") {
		t.Error("the configured Bot API server is refused")
	}
	for _, foreign := range []string{"api.telegram.org", "attacker.test"} {
		if record.AllowsHost(foreign) {
			t.Errorf("AllowsHost(%q) = true, want only the configured server", foreign)
		}
	}
	if got := record.EffectiveDomains(); !reflect.DeepEqual(got, []string{"bot-api.internal.test"}) {
		t.Errorf("EffectiveDomains() = %v, want the base URL's host", got)
	}
}

func TestAWAHAScopeFollowsItsOwnBaseURL(t *testing.T) {
	t.Parallel()
	record := credentials.Record{Type: "wahaApi", Fields: map[string]string{
		"baseUrl": "https://waha.example.test:3000", "apiKey": "k",
	}}
	if !record.AllowsHost("waha.example.test:3000") {
		t.Error("the WAHA instance the credential names is refused")
	}
	if record.AllowsHost("attacker.test") {
		t.Error("a WAHA key may be sent to a host other than its own instance")
	}

	// With no usable address there is no host to derive, and the credential is
	// as unscoped as it ever was — which the confinement rule refuses.
	empty := credentials.Record{Type: "wahaApi", Fields: map[string]string{"baseUrl": "not a url", "apiKey": "k"}}
	if !empty.Unscoped() {
		t.Error("a WAHA credential with no parseable base URL must read as unscoped")
	}
}

func TestAnAuthoredScopeReplacesTheDefault(t *testing.T) {
	t.Parallel()
	// An owner who fronts OpenAI with a gateway lists the gateway; the default
	// is only what an empty list means.
	record := credentials.Record{Type: "openAiApi", AllowedDomains: []string{"gateway.example.test"}}
	if !record.AllowsHost("gateway.example.test") {
		t.Error("the authored host is refused")
	}
	if record.AllowsHost("api.openai.com") {
		t.Error("the default was added to an authored list; it must replace it, not widen it")
	}
}

func TestAGenericHTTPCredentialKeepsNoDefaultScope(t *testing.T) {
	t.Parallel()
	record := credentials.Record{Type: "httpHeaderAuth", Fields: map[string]string{"name": "X-Key"}}
	if !record.AllowsHost("anything.example.test") {
		t.Error("a generic credential with no allowed domains must still reach any host for its owner")
	}
	if len(record.EffectiveDomains()) != 0 {
		t.Errorf("EffectiveDomains() = %v, want none: a generic type has no home host", record.EffectiveDomains())
	}
}

func TestUnscopedNamesTheCredentialsThatCouldBeSentAnywhere(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name   string
		record credentials.Record
		want   bool
	}{
		{"generic header, no domains", credentials.Record{Type: "httpHeaderAuth"}, true},
		{"generic bearer, no domains", credentials.Record{Type: "httpBearerAuth"}, true},
		{"generic custom, no domains", credentials.Record{Type: "httpCustomAuth"}, true},
		{"generic header, scoped", credentials.Record{Type: "httpHeaderAuth", AllowedDomains: []string{"partner.test"}}, false},
		{"openai default", credentials.Record{Type: "openAiApi"}, false},
		{"telegram default", credentials.Record{Type: "telegramApi"}, false},
		{"google default", credentials.Record{Type: credentials.GoogleDriveOAuthType}, false},
		// A database dials the host its own fields name, a file credential
		// names a path, and a JWT credential verifies requests arriving here:
		// none of them is placed on a request whose URL a node chooses.
		{"postgres", credentials.Record{Type: "postgres"}, false},
		{"mysql", credentials.Record{Type: "mysql"}, false},
		{"sqlite", credentials.Record{Type: "sqlite"}, false},
		{"jwt", credentials.Record{Type: "jwtAuth"}, false},
		{"hmac signer", credentials.Record{Type: "hmacAuth"}, false},
		{"whatsapp trigger", credentials.Record{Type: "whatsAppTriggerApi"}, false},
		// A type this server does not know — a pack since uninstalled — is
		// read the safe way: nothing says where it may go.
		{"unknown type", credentials.Record{Type: "pack.somethingApi"}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if got := test.record.Unscoped(); got != test.want {
				t.Errorf("Unscoped() = %v, want %v", got, test.want)
			}
		})
	}
}

func TestTheCatalogueCarriesEachTypesDefaultScope(t *testing.T) {
	t.Parallel()
	// OpenAI's key follows the credential's own base URL (n8n's `url`), which
	// defaults to api.openai.com; see TestAnOpenAICredentialCarriesAnOptionalBaseURL.
	openAI, _ := credentials.Lookup("openAiApi")
	if len(openAI.DefaultDomains) != 0 || openAI.DefaultDomainsFrom != "url" {
		t.Errorf("openAiApi default scope = %v/%q, want derived from url", openAI.DefaultDomains, openAI.DefaultDomainsFrom)
	}
	openRouter, _ := credentials.Lookup("openRouterApi")
	if !reflect.DeepEqual(openRouter.DefaultDomains, []string{"openrouter.ai"}) {
		t.Errorf("openRouterApi DefaultDomains = %v, want openrouter.ai", openRouter.DefaultDomains)
	}
	for _, typeID := range []string{"telegramApi", "wahaApi"} {
		definition, _ := credentials.Lookup(typeID)
		if definition.DefaultDomainsFrom != "baseUrl" {
			t.Errorf("%s DefaultDomainsFrom = %q, want baseUrl", typeID, definition.DefaultDomainsFrom)
		}
	}
	header, _ := credentials.Lookup("httpHeaderAuth")
	if len(header.DefaultDomains) != 0 || header.DefaultDomainsFrom != "" {
		t.Errorf("httpHeaderAuth carries a default scope %v/%q, want none", header.DefaultDomains, header.DefaultDomainsFrom)
	}
}

func TestApplyDefaultDomainsMaterialisesOnlyAFixedList(t *testing.T) {
	t.Parallel()
	openRouter := credentials.Record{Type: "openRouterApi"}
	credentials.ApplyDefaultDomains(&openRouter)
	if !reflect.DeepEqual(openRouter.AllowedDomains, []string{"openrouter.ai"}) {
		t.Errorf("AllowedDomains = %v, want the fixed default stored", openRouter.AllowedDomains)
	}
	// A scope derived from a field is computed when it is read, never stored:
	// a stored copy would go stale the moment the owner moved the base URL.
	telegram := credentials.Record{Type: "telegramApi", Fields: map[string]string{"baseUrl": "https://api.telegram.org"}}
	credentials.ApplyDefaultDomains(&telegram)
	if len(telegram.AllowedDomains) != 0 {
		t.Errorf("AllowedDomains = %v, want a derived scope left unstored", telegram.AllowedDomains)
	}
	authored := credentials.Record{Type: "openAiApi", AllowedDomains: []string{"gateway.example.test"}}
	credentials.ApplyDefaultDomains(&authored)
	if !reflect.DeepEqual(authored.AllowedDomains, []string{"gateway.example.test"}) {
		t.Errorf("AllowedDomains = %v, want an authored list untouched", authored.AllowedDomains)
	}
}

// A redirect is held to the default scope, not merely to the first host: a
// credential whose domains come from its type names domains, so it is not
// "unbounded" in the redirect rule's sense.
func TestARedirectScopeReadsTheEffectiveDomains(t *testing.T) {
	t.Parallel()
	openAI := credentials.Record{Type: "openAiApi"}.RedirectScope()
	if openAI.Unbounded {
		t.Error("an OpenAI key with its default scope reads as unbounded")
	}
	if openAI.AllowsHost("attacker.test") || !openAI.AllowsHost("api.openai.com") {
		t.Error("the redirect scope does not follow the default domains")
	}
	if !(credentials.Record{Type: "httpHeaderAuth"}).RedirectScope().Unbounded {
		t.Error("a generic credential with no domains must still read as unbounded")
	}
}

// An Anthropic key is signed with both headers the Messages API reads, so an
// HTTP Request node or the credential test using it reaches Anthropic the way
// the chat model does.
func TestAnAnthropicCredentialSignsWithTheKeyAndTheAPIVersion(t *testing.T) {
	t.Parallel()
	credentialType, found := credentials.Default().Get("anthropicApi")
	if !found {
		t.Fatal("anthropicApi is not registered")
	}
	request, err := http.NewRequest(http.MethodGet, "https://api.anthropic.com/v1/models", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := credentials.ApplyAuthentication(request, credentialType, map[string]string{"apiKey": "sk-ant-1"}); err != nil {
		t.Fatalf("ApplyAuthentication() error = %v", err)
	}
	if request.Header.Get("x-api-key") != "sk-ant-1" || request.Header.Get("anthropic-version") != "2023-06-01" {
		t.Errorf("headers = %v, want x-api-key and anthropic-version", request.Header)
	}
	if request.Header.Get("Authorization") != "" {
		t.Error("an Anthropic key was sent as a bearer token")
	}
	// A gateway the owner named is where the key goes, and nowhere else.
	gateway := credentials.Record{Type: "anthropicApi", Fields: map[string]string{"apiKey": "k", "url": "https://llm-gw.example.test"}}
	if !gateway.AllowsHost("llm-gw.example.test") || gateway.AllowsHost("api.anthropic.com") {
		t.Errorf("EffectiveDomains() = %v, want the gateway's host only", gateway.EffectiveDomains())
	}
}

// TestTheEmbeddingsProviderCredentialsKeepTheirKeySecretAndScoped pins the
// three types the native embeddings nodes added (FEAT-gcq50s): n8n's field
// keys, the key marked secret so the API never returns it, a bearer
// signature, and a default scope that keeps the key on the provider.
func TestTheEmbeddingsProviderCredentialsKeepTheirKeySecretAndScoped(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		id      string
		allowed []string
		refused []string
	}{
		{"cohereApi", []string{"api.cohere.com"}, []string{"api.cohere.ai.attacker.test", "api.mistral.ai"}},
		{"mistralCloudApi", []string{"api.mistral.ai"}, []string{"mistral.ai.attacker.test", "api.cohere.com"}},
		// Anyone can run an Inference Endpoint, so none is in the default scope.
		{"huggingFaceApi", []string{"huggingface.co", "router.huggingface.co"},
			[]string{"huggingface.co.attacker.test", "abc123.us-east-1.aws.endpoints.huggingface.cloud", "endpoints.huggingface.cloud.attacker.test"}},
	} {
		t.Run(test.id, func(t *testing.T) {
			t.Parallel()
			credentialType, found := credentials.Default().Get(test.id)
			if !found {
				t.Fatalf("%s is not registered", test.id)
			}
			if !reflect.DeepEqual(credentialType.Secrets, []string{"apiKey"}) {
				t.Errorf("Secrets = %v, want [apiKey]", credentialType.Secrets)
			}
			for _, field := range credentialType.Properties {
				if field.Key == "apiKey" && (field.TypeOptions == nil || !field.TypeOptions.Password || !field.Required) {
					t.Errorf("apiKey is not a required password field: %+v", field)
				}
			}
			request, err := http.NewRequest(http.MethodPost, "https://"+test.allowed[0]+"/x", nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := credentials.ApplyAuthentication(request, credentialType, map[string]string{"apiKey": "key-1"}); err != nil {
				t.Fatalf("ApplyAuthentication() error = %v", err)
			}
			if got := request.Header.Get("Authorization"); got != "Bearer key-1" {
				t.Errorf("Authorization = %q, want the key as a bearer token", got)
			}
			record := credentials.Record{Type: test.id, Fields: map[string]string{"apiKey": "key-1"}}
			for _, host := range test.allowed {
				if !record.AllowsHost(host) {
					t.Errorf("AllowsHost(%q) = false, want the provider allowed", host)
				}
			}
			for _, host := range test.refused {
				if record.AllowsHost(host) {
					t.Errorf("AllowsHost(%q) = true, want a foreign host refused", host)
				}
			}
			if record.Unscoped() {
				t.Error("Unscoped() = true, want a default scope")
			}
		})
	}
	// A Cohere gateway the owner named is where the key goes, and nowhere else.
	gateway := credentials.Record{Type: "cohereApi", Fields: map[string]string{"apiKey": "k", "url": "https://cohere-gw.example.test"}}
	if !gateway.AllowsHost("cohere-gw.example.test") || gateway.AllowsHost("api.cohere.com") {
		t.Errorf("EffectiveDomains() = %v, want the gateway's host only", gateway.EffectiveDomains())
	}
}

// An Airtable token is good for the REST API alone. The web app's host, and
// the attachment hosts a record's fields link to, are other places the token
// has no business going.
func TestAnAirtableTokenIsConfinedToTheRESTAPIHost(t *testing.T) {
	t.Parallel()
	record := credentials.Record{Type: "airtableTokenApi", Fields: map[string]string{"accessToken": "pat1"}}
	if got := credentials.DefaultDomains(record); len(got) != 1 || got[0] != "api.airtable.com" {
		t.Fatalf("DefaultDomains() = %v, want exactly api.airtable.com", got)
	}
	for _, other := range []string{"airtable.com", "www.airtable.com", "dl.airtable.com", "v5.airtableusercontent.com"} {
		if record.AllowsHost(other) {
			t.Errorf("AllowsHost(%q) = true, want only api.airtable.com", other)
		}
	}
}

// A LinkedIn token goes to LinkedIn's API and to the hosts LinkedIn hands out
// image uploads on, and to nothing that only looks like them.
func TestALinkedInTokenIsConfinedToLinkedInsHosts(t *testing.T) {
	t.Parallel()
	record := credentials.Record{Type: credentials.LinkedInOAuthType, Fields: map[string]string{"accessToken": "li-1"}}
	for _, inside := range []string{"api.linkedin.com", "www.linkedin.com", "media.licdn.com"} {
		if !record.AllowsHost(inside) {
			t.Errorf("AllowsHost(%q) = false, want LinkedIn's own host allowed", inside)
		}
	}
	for _, outside := range []string{"linkedin.com.evil.test", "evillinkedin.com", "lnkd.in", "licdn.com.example", "example.com"} {
		if record.AllowsHost(outside) {
			t.Errorf("AllowsHost(%q) = true, want the token kept to LinkedIn", outside)
		}
	}
}
