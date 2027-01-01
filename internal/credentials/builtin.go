package credentials

import (
	"fmt"

	"github.com/kilaslab/kilas-flow/internal/property"
)

// RegisterAll registers the credential types this server ships with.
//
// Every ID and every field key is byte-identical to what the package-level map
// held, because a stored credential row is keyed by that ID and its sealed
// payload by those keys: change one and an existing credential stops resolving
// with no way to recover it.
func RegisterAll(registry *Registry) error {
	for _, credentialType := range []Type{
		{
			ID: "httpBasicAuth", DisplayName: "HTTP Basic Auth",
			Description: "Sends an RFC 7617 Authorization header.",
			Properties: []property.PropertyDefinition{
				{Key: "user", Label: "User", Kind: property.KindString, Required: true},
				{
					Key: "password", Label: "Password", Kind: property.KindString, Required: true,
					TypeOptions: &property.TypeOptions{Password: true},
				},
			},
			Secrets:      []string{"password"},
			Authenticate: &Authentication{Placement: PlacementBasic, User: "user", Password: "password"},
		},
		{
			ID: "httpHeaderAuth", DisplayName: "HTTP Header Auth",
			Description: "Sends a fixed header, for example an API key.",
			Properties: []property.PropertyDefinition{
				{Key: "name", Label: "Header name", Kind: property.KindString, Required: true},
				{
					Key: "value", Label: "Header value", Kind: property.KindString, Required: true,
					TypeOptions: &property.TypeOptions{Password: true},
				},
			},
			Secrets: []string{"value"},
			// The header name is itself a field, so this one descriptor covers
			// every fixed-header API — including WAHA's X-Api-Key, which needs
			// no Go change at all.
			Authenticate: &Authentication{
				Placement: PlacementHeader, Name: "{{ name }}", Value: "{{ value }}",
			},
		},
		{
			ID: "httpBearerAuth", DisplayName: "HTTP Bearer Auth",
			Description: "Sends an Authorization: Bearer header.",
			Properties: []property.PropertyDefinition{
				{
					Key: "token", Label: "Token", Kind: property.KindString, Required: true,
					TypeOptions: &property.TypeOptions{Password: true},
				},
			},
			Secrets:      []string{"token"},
			Authenticate: &Authentication{Placement: PlacementBearer, Value: "{{ token }}"},
		},
		{
			ID: "jwtAuth", DisplayName: "JWT Auth",
			Description: "Holds the key that verifies incoming JSON Web Tokens, and signs them in the JWT node.",
			Properties: []property.PropertyDefinition{
				{
					Key: "keyType", Label: "Key type", Kind: property.KindOptions, Required: true, Default: "passphrase",
					Options: []property.PropertyOption{
						{Label: "Passphrase", Value: "passphrase"},
						{Label: "PEM key", Value: "pemKey"},
					},
				},
				{
					Key: "secret", Label: "Secret", Kind: property.KindString,
					TypeOptions: &property.TypeOptions{Password: true},
					VisibleWhen: []property.VisibilityCondition{{Key: "keyType", Equals: "passphrase"}},
					Description: "The shared secret tokens are signed and verified with. Use at least 32 random characters.",
				},
				{
					Key: "publicKey", Label: "Public key", Kind: property.KindString,
					TypeOptions: &property.TypeOptions{Rows: 6},
					VisibleWhen: []property.VisibilityCondition{{Key: "keyType", Equals: "pemKey"}},
					Description: "PEM-encoded public key (RSA or ECDSA) the token signature is checked against.",
				},
				{
					// Rows, because a one-line field drops the line breaks a PEM key needs.
					Key: "privateKey", Label: "Private key", Kind: property.KindString,
					TypeOptions: &property.TypeOptions{Password: true, Rows: 6},
					VisibleWhen: []property.VisibilityCondition{{Key: "keyType", Equals: "pemKey"}},
					Description: "PEM-encoded private key the JWT node signs with. Verifying needs only the public key.",
				},
				{
					Key: "algorithm", Label: "Algorithm", Kind: property.KindOptions, Required: true, Default: "HS256",
					Options: []property.PropertyOption{
						{Label: "HS256", Value: "HS256"}, {Label: "HS384", Value: "HS384"}, {Label: "HS512", Value: "HS512"},
						{Label: "RS256", Value: "RS256"}, {Label: "RS384", Value: "RS384"}, {Label: "RS512", Value: "RS512"},
						{Label: "ES256", Value: "ES256"}, {Label: "ES384", Value: "ES384"}, {Label: "ES512", Value: "ES512"},
						{Label: "PS256", Value: "PS256"}, {Label: "PS384", Value: "PS384"}, {Label: "PS512", Value: "PS512"},
					},
				},
			},
			Secrets: []string{"secret", "privateKey"},
			// No Authenticate descriptor: this credential verifies callers
			// arriving at us and signs tokens for them, it does not sign our
			// outbound requests.
			NeverSentOverHTTP: true,
		},
		{
			ID: "hmacAuth", DisplayName: "HMAC Signature",
			Description: "Holds the shared secret that verifies HMAC-signed requests arriving at an API endpoint.",
			Properties: []property.PropertyDefinition{
				{
					Key: "secret", Label: "Secret", Kind: property.KindString, Required: true,
					TypeOptions: &property.TypeOptions{Password: true},
					Description: "The shared secret the caller signs each request with.",
				},
				{
					Key: "signatureHeader", Label: "Signature header", Kind: property.KindString, Required: true, Default: "X-Signature",
					Description: "The header carrying the hex digest, bare or prefixed as sha256=… or sha512=….",
				},
				{
					Key: "algorithm", Label: "Algorithm", Kind: property.KindOptions, Required: true, Default: "sha256",
					Options: []property.PropertyOption{
						{Label: "HMAC-SHA256", Value: "sha256"}, {Label: "HMAC-SHA512", Value: "sha512"},
					},
				},
				{
					Key: "timestampHeader", Label: "Timestamp header", Kind: property.KindString, Default: "X-Signature-Timestamp",
					Description: "The header carrying the time of signing in unix seconds. The signature then covers \"<timestamp>.<body>\" (with Signed content set to the request, a first \"<timestamp>\\n\" line), " +
						"and a request signed outside the tolerance is refused, so a captured request cannot be replayed later. " +
						"Leave empty for senders that sign the body alone.",
				},
				{
					Key: "tolerance", Label: "Tolerance (seconds)", Kind: property.KindNumber, Default: "300",
					Description: "How far the timestamp may be from this server's clock, 1 to 3600. Defaults to 300.",
				},
				{
					Key: "signedContent", Label: "Signed content", Kind: property.KindOptions, Default: "body",
					Options: []property.PropertyOption{
						{Label: "Body", Value: "body"},
						{Label: "Method, path, query and body", Value: "request"},
					},
					Description: "What the signature covers. Body is what webhook senders sign. " +
						"Method, path, query and body signs \"<timestamp>\\n<METHOD>\\n<path?query>\\n<body>\" " +
						"(no timestamp line without a timestamp header), so a signature only opens the one address it was made for.",
				},
			},
			Secrets: []string{"secret"},
			// No Authenticate descriptor: this credential verifies callers
			// arriving at us, it does not sign our outbound requests.
			NeverSentOverHTTP: true,
		},
		{
			ID: "httpQueryAuth", DisplayName: "HTTP Query Auth",
			Description: "Sends a fixed query parameter, for example ?api_key=…",
			Properties: []property.PropertyDefinition{
				{Key: "name", Label: "Query parameter name", Kind: property.KindString, Required: true},
				{
					Key: "value", Label: "Query parameter value", Kind: property.KindString, Required: true,
					TypeOptions: &property.TypeOptions{Password: true},
				},
			},
			Secrets:      []string{"value"},
			Authenticate: &Authentication{Placement: PlacementQuery, Name: "{{ name }}", Value: "{{ value }}"},
		},
		{
			ID: "httpCustomAuth", DisplayName: "HTTP Custom Auth",
			Description: "Sends several headers and query parameters described by a JSON template, for example {\"headers\":{\"X-Api-Key\":\"abc\"},\"qs\":{\"tenant\":\"acme\"}}.",
			Properties: []property.PropertyDefinition{
				{
					Key: "json", Label: "JSON", Kind: property.KindJSON, Required: true,
					TypeOptions: &property.TypeOptions{Password: true},
					Description: "An object with optional headers and qs objects. Every value is sent as written; the body is not modifiable from here.",
				},
			},
			Secrets:      []string{"json"},
			Authenticate: &Authentication{Placement: PlacementCustom, Value: "{{ json }}"},
		},
		{
			ID: "postgres", DisplayName: "PostgreSQL",
			Description: "Connects to a PostgreSQL database you own.",
			Properties: []property.PropertyDefinition{
				{Key: "host", Label: "Host", Kind: property.KindString, Required: true},
				{Key: "port", Label: "Port", Kind: property.KindNumber, Description: "Defaults to 5432."},
				{Key: "database", Label: "Database", Kind: property.KindString, Required: true},
				{Key: "user", Label: "User", Kind: property.KindString, Required: true},
				{
					Key: "password", Label: "Password", Kind: property.KindString, Required: true,
					TypeOptions: &property.TypeOptions{Password: true},
				},
				{
					Key: "sslMode", Label: "SSL mode", Kind: property.KindOptions, Default: "verify-full",
					Options: []property.PropertyOption{
						{Label: "Verify certificate and host (verify-full)", Value: "verify-full"},
						{Label: "Verify certificate (verify-ca)", Value: "verify-ca"},
						{Label: "Encrypt without verifying (require)", Value: "require"},
						{Label: "Off (disable)", Value: "disable"},
					},
					Description: "verify-full (the default) checks the server's certificate and host name; verify-ca checks the certificate only; require encrypts without checking either; disable sends everything in the clear.",
				},
			},
			Secrets: []string{"password"},
			// No Authenticate descriptor: a database credential does not sign
			// an HTTP request, and refusing by absence is a better error than a
			// default branch.
			NeverSentOverHTTP: true,
		},
		{
			ID: "mysql", DisplayName: "MySQL",
			Description: "Connects to a MySQL or MariaDB database you own.",
			Properties: []property.PropertyDefinition{
				{Key: "host", Label: "Host", Kind: property.KindString, Required: true},
				{Key: "port", Label: "Port", Kind: property.KindNumber, Description: "Defaults to 3306."},
				{Key: "database", Label: "Database", Kind: property.KindString, Required: true},
				{Key: "user", Label: "User", Kind: property.KindString, Required: true},
				{
					Key: "password", Label: "Password", Kind: property.KindString, Required: true,
					TypeOptions: &property.TypeOptions{Password: true},
				},
				{
					Key: "tls", Label: "TLS", Kind: property.KindOptions, Default: "true",
					Options: []property.PropertyOption{
						{Label: "Verify certificate and host (true)", Value: "true"},
						{Label: "Encrypt without verifying (skip-verify)", Value: "skip-verify"},
						{Label: "Encrypt if the server offers it (preferred)", Value: "preferred"},
						{Label: "Off (false)", Value: "false"},
					},
					Description: "true (the default) checks the server's certificate and host name; skip-verify encrypts without checking; preferred encrypts only when the server offers it, without checking; false sends everything in the clear.",
				},
			},
			Secrets:           []string{"password"},
			NeverSentOverHTTP: true,
		},
		{
			ID: "telegramApi", DisplayName: "Telegram",
			Description: "A Telegram bot token from BotFather.",
			Properties: []property.PropertyDefinition{
				{
					Key: "accessToken", Label: "Access token", Kind: property.KindString, Required: true,
					TypeOptions: &property.TypeOptions{Password: true},
					Description: "The token BotFather gave you, in the form 123456:ABC-DEF…",
				},
				{
					// Optional: a credential that leaves it empty reads this
					// default wherever the field is used (the probe, a pack's
					// `$credentials.baseUrl`, the scope below), so a token
					// alone is a complete Telegram credential, as the docs say.
					Key: "baseUrl", Label: "Base URL", Kind: property.KindString,
					Default:     "https://api.telegram.org",
					Description: "Where the Bot API lives. Leave it empty unless you run Telegram's own local Bot API server.",
				},
			},
			Secrets: []string{"accessToken"},
			// The Bot API puts the token in the *path* —
			// https://api.telegram.org/bot<token>/method — so there is no
			// header or query parameter to place. Saying that explicitly is
			// what distinguishes it from a credential that cannot sign an HTTP
			// request at all, which is still refused.
			Authenticate: &Authentication{Placement: PlacementPath},
			// getMe is the Bot API's own "who am I" call: it needs nothing but
			// the token, changes nothing, and refuses a revoked token.
			Test: &TestRequest{URL: "{{ baseUrl }}/bot{credential.accessToken}/getMe"},
			// The token goes wherever baseUrl says, so the default scope is
			// that host rather than api.telegram.org: a local Bot API server
			// keeps working with no domains typed, and the token still cannot
			// be aimed at a host the owner never configured.
			DefaultDomainsFrom: "baseUrl",
		},
		{
			ID: "wahaApi", DisplayName: "WAHA",
			Description: "A self-hosted WAHA instance: its base URL and its API key.",
			Properties: []property.PropertyDefinition{
				{
					Key: "baseUrl", Label: "Base URL", Kind: property.KindString, Required: true,
					Description: "Where the WAHA instance is, for example https://waha.example.com.",
				},
				{
					Key: "apiKey", Label: "API key", Kind: property.KindString, Required: true,
					TypeOptions: &property.TypeOptions{Password: true},
				},
			},
			Secrets: []string{"apiKey"},
			// The base URL is deliberately *not* secret. A declarative pack
			// reads it as `{{ $credentials.baseUrl }}` to build every request,
			// and `$credentials` exposes non-secret fields only — so marking it
			// secret would leave the pack with no address to call.
			Authenticate: &Authentication{
				Placement: PlacementHeader, Name: "X-Api-Key", Value: "{{ apiKey }}",
			},
			// Self-hosted, so there is no fixed address; the instance the
			// owner named is the one place its key belongs.
			DefaultDomainsFrom: "baseUrl",
		},
		{
			// n8n's ID and field keys, so an imported WordPress node asks for a
			// credential of the name it was authored against. n8n's fourth
			// field, a switch that skips TLS certificate checks, is left out on
			// purpose: a stored credential that names it is refused as an
			// unknown field.
			ID: "wordpressApi", DisplayName: "WordPress",
			Description: "A WordPress site's address and an application password, sent as HTTP basic auth to the site's REST API.",
			Properties: []property.PropertyDefinition{
				{
					Key: "url", Label: "Site URL", Kind: property.KindString, Required: true,
					Description: "The address WordPress is installed at, such as https://example.com or https://example.com/blog. " +
						"The REST API is read under it, at /wp-json/wp/v2. Use https://: the WordPress node refuses http://, " +
						"which would send the application password unencrypted, except for a site on this machine (localhost).",
				},
				{
					Key: "username", Label: "Username", Kind: property.KindString, Required: true,
					Description: "The WordPress user the application password belongs to.",
				},
				{
					Key: "password", Label: "Application password", Kind: property.KindString, Required: true,
					TypeOptions: &property.TypeOptions{Password: true},
					Description: "An application password from that user's profile page (Users, Profile, Application Passwords), " +
						"not the password used to log in.",
				},
			},
			Secrets:      []string{"password"},
			Authenticate: &Authentication{Placement: PlacementBasic, User: "username", Password: "password"},
			// The signed-in user's own record: it answers 401 to a wrong
			// application password and changes nothing.
			Test: &TestRequest{URL: "{{ url }}/wp-json/wp/v2/users/me"},
			// Self-hosted, so the address is the credential's own: the site the
			// owner named is the one host the password may go to.
			DefaultDomainsFrom: "url",
		},
		{
			ID: "openAiApi", DisplayName: "OpenAI",
			Description: "An OpenAI API key, or the key and address of an OpenAI-compatible endpoint.",
			Properties: []property.PropertyDefinition{
				{
					Key: "apiKey", Label: "API key", Kind: property.KindString, Required: true,
					TypeOptions: &property.TypeOptions{Password: true},
					Description: "A key from platform.openai.com, in the form sk-…, or the key an OpenAI-compatible endpoint expects.",
				},
				{
					// n8n's key is `url`, so an imported credential keeps the
					// endpoint it named. A chat model whose own base URL is left
					// at OpenAI's reads this one instead.
					Key: "url", Label: "Base URL", Kind: property.KindString,
					Default:     "https://api.openai.com/v1",
					Description: "Leave it empty for OpenAI. Set it to reach an OpenAI-compatible endpoint, such as a gateway or a local Ollama at http://localhost:11434/v1.",
				},
			},
			Secrets: []string{"apiKey"},
			// The field key is n8n's `apiKey`, not the generic `token`, because
			// a node declares which credential *type* it accepts and an
			// imported workflow names `openAiApi` — so the two have to be the
			// same type, and a stored payload of one must read as the other.
			Authenticate: &Authentication{Placement: PlacementBearer, Value: "{{ apiKey }}"},
			Test:         &TestRequest{URL: "{{ url }}/models"},
			// The key goes wherever the base URL says, so the default scope is
			// that host: OpenAI itself when the field is empty, and the gateway
			// or compatible endpoint the owner named otherwise. A workflow
			// editor cannot edit a credential, so it still cannot aim the key
			// at a host the owner never chose.
			DefaultDomainsFrom: "url",
		},
		{
			// Google's own credential ID, so an imported workflow that names
			// `googleGeminiApi` finds a type of exactly that name — the same
			// rule every provider credential here follows.
			ID: "googleGeminiApi", DisplayName: "Google Gemini",
			Description: "A Google AI Studio API key for the Gemini models.",
			Properties: []property.PropertyDefinition{
				{
					Key: "apiKey", Label: "API key", Kind: property.KindString, Required: true,
					TypeOptions: &property.TypeOptions{Password: true},
					Description: "A key from Google AI Studio (aistudio.google.com), in the form AIza….",
				},
			},
			Secrets:      []string{"apiKey"},
			Authenticate: &Authentication{Placement: PlacementBearer, Value: "{{ apiKey }}"},
			// The OpenAI-compatible catalogue Gemini publishes, which answers
			// with the model list and refuses a revoked key, unlike a probe
			// that would pass on anything reachable.
			Test:           &TestRequest{URL: "https://generativelanguage.googleapis.com/v1beta/openai/models"},
			DefaultDomains: []string{"generativelanguage.googleapis.com"},
		},
		{
			ID: "openRouterApi", DisplayName: "OpenRouter",
			Description: "An OpenRouter API key.",
			Properties: []property.PropertyDefinition{
				{
					Key: "apiKey", Label: "API key", Kind: property.KindString, Required: true,
					TypeOptions: &property.TypeOptions{Password: true},
					Description: "A key from openrouter.ai, in the form sk-or-…",
				},
			},
			Secrets:      []string{"apiKey"},
			Authenticate: &Authentication{Placement: PlacementBearer, Value: "{{ apiKey }}"},
			// n8n probes /key here rather than /models: OpenRouter serves its
			// model catalogue unauthenticated, so /models answers 200 for a key
			// that is expired or revoked and the test would pass on a
			// credential that cannot complete anything.
			Test:           &TestRequest{URL: "https://openrouter.ai/api/v1/key"},
			DefaultDomains: []string{"openrouter.ai"},
		},
		{
			// n8n's ID and field keys, so an imported Anthropic Chat Model
			// asks for a type of exactly this name.
			ID: "anthropicApi", DisplayName: "Anthropic",
			Description: "An Anthropic API key, for the Anthropic Chat Model and its native Messages API.",
			Properties: []property.PropertyDefinition{
				{
					Key: "apiKey", Label: "API key", Kind: property.KindString, Required: true,
					TypeOptions: &property.TypeOptions{Password: true},
					Description: "A key from the Claude Console (platform.claude.com), in the form sk-ant-….",
				},
				{
					Key: "url", Label: "Base URL", Kind: property.KindString,
					Default:     "https://api.anthropic.com",
					Description: "Leave it empty for Anthropic. Set it to reach the Messages API through a gateway or a proxy.",
				},
			},
			Secrets: []string{"apiKey"},
			// Two headers, which a single-header placement cannot say: the key
			// in x-api-key, and the API version every call to Anthropic must
			// name. So an HTTP Request node using the credential, and the
			// test below, are signed the way the chat model signs its calls.
			Authenticate: &Authentication{
				Placement: PlacementCustom,
				Value:     `{"headers":{"x-api-key":"{{ apiKey }}","anthropic-version":"2023-06-01"}}`,
			},
			// The model catalogue: free, and 401 for a key Anthropic does not
			// know.
			Test: &TestRequest{URL: "{{ url }}/v1/models"},
			// The key goes where the base URL says: api.anthropic.com when the
			// field is empty, the gateway the owner named otherwise.
			DefaultDomainsFrom: "url",
		},
		{
			// n8n's ID and field keys, so an imported Azure OpenAI Chat Model
			// asks for a type of exactly this name.
			ID: "azureOpenAiApi", DisplayName: "Azure OpenAI",
			Description: "An Azure OpenAI resource's key, name and API version, for the Azure OpenAI Chat Model.",
			Properties: []property.PropertyDefinition{
				{
					Key: "apiKey", Label: "API key", Kind: property.KindString, Required: true,
					TypeOptions: &property.TypeOptions{Password: true},
					Description: "One of the resource's two keys, from Keys and Endpoint in the Azure portal.",
				},
				{
					Key: "resourceName", Label: "Resource name", Kind: property.KindString, Required: true,
					Description: "The resource's name, the first label of https://<name>.openai.azure.com.",
				},
				{
					Key: "apiVersion", Label: "API version", Kind: property.KindString, Required: true,
					Default:     "2025-03-01-preview",
					Description: "The api-version every call sends.",
				},
				{
					Key: "endpoint", Label: "Endpoint", Kind: property.KindString,
					Description: "Leave it empty to use https://<resource name>.openai.azure.com. A custom endpoint outside the default domains needs Allowed domains set to its host.",
				},
			},
			Secrets:      []string{"apiKey"},
			Authenticate: &Authentication{Placement: PlacementHeader, Name: "api-key", Value: "{{ apiKey }}"},
			// Azure's data-plane model list, which answers 401 to a key the
			// resource does not hold.
			Test: &TestRequest{URL: "https://{{ resourceName }}.openai.azure.com/openai/models?api-version={{ apiVersion }}"},
			// Every resource lives under one of Azure's two OpenAI hosts, so
			// the key cannot be aimed anywhere else unless its owner says so.
			DefaultDomains: []string{"*.openai.azure.com", "*.cognitiveservices.azure.com"},
		},
		// The embeddings providers that do not speak OpenAI's protocol, under
		// n8n's IDs and field keys, so an imported Embeddings Cohere, Mistral
		// Cloud or Hugging Face Inference node asks for a type of exactly
		// that name.
		{
			ID: "cohereApi", DisplayName: "Cohere",
			Description: "A Cohere API key, for the Embeddings Cohere and Reranker Cohere nodes.",
			Properties: []property.PropertyDefinition{
				{
					Key: "apiKey", Label: "API key", Kind: property.KindString, Required: true,
					TypeOptions: &property.TypeOptions{Password: true},
					Description: "A key from dashboard.cohere.com, under API keys.",
				},
				{
					// n8n's key is `url`. api.cohere.ai, n8n's default, still
					// answers; api.cohere.com is the address Cohere documents.
					Key: "url", Label: "Base URL", Kind: property.KindString,
					Default:     "https://api.cohere.com",
					Description: "Leave it as it is for Cohere. Set it only to reach Cohere's API through a gateway or a proxy.",
				},
			},
			Secrets:      []string{"apiKey"},
			Authenticate: &Authentication{Placement: PlacementBearer, Value: "{{ apiKey }}"},
			// The model catalogue, one entry: free, and 401 for a key Cohere
			// does not know.
			Test: &TestRequest{URL: "{{ url }}/v1/models?page_size=1"},
			// The key goes where the base URL says: api.cohere.com when the
			// field is left alone, the gateway the owner named otherwise.
			DefaultDomainsFrom: "url",
		},
		{
			ID: "mistralCloudApi", DisplayName: "Mistral Cloud",
			Description: "A Mistral AI API key, for the Embeddings Mistral Cloud node.",
			Properties: []property.PropertyDefinition{
				{
					Key: "apiKey", Label: "API key", Kind: property.KindString, Required: true,
					TypeOptions: &property.TypeOptions{Password: true},
					Description: "A key from console.mistral.ai, under API Keys.",
				},
			},
			Secrets:      []string{"apiKey"},
			Authenticate: &Authentication{Placement: PlacementBearer, Value: "{{ apiKey }}"},
			// The model catalogue, which refuses a key Mistral does not know.
			Test:           &TestRequest{URL: "https://api.mistral.ai/v1/models"},
			DefaultDomains: []string{"api.mistral.ai"},
		},
		{
			ID: "huggingFaceApi", DisplayName: "Hugging Face",
			Description: "A Hugging Face access token, for the Embeddings Hugging Face Inference and Hugging Face Inference Model nodes.",
			Properties: []property.PropertyDefinition{
				{
					Key: "apiKey", Label: "Access token", Kind: property.KindString, Required: true,
					TypeOptions: &property.TypeOptions{Password: true},
					Description: "A token from huggingface.co/settings/tokens, in the form hf_…, allowed to make calls to Inference Providers.",
				},
			},
			Secrets:      []string{"apiKey"},
			Authenticate: &Authentication{Placement: PlacementBearer, Value: "{{ apiKey }}"},
			// whoami answers 401 for a token Hugging Face does not know.
			Test: &TestRequest{URL: "https://huggingface.co/api/whoami-v2"},
			// The Hub and its inference router only. Anyone can run a dedicated
			// Inference Endpoint under *.endpoints.huggingface.cloud, so a
			// custom endpoint URL needs the owner to add its host to Allowed
			// domains, or a workflow author could send the token to their own.
			DefaultDomains: []string{"huggingface.co", "router.huggingface.co"},
		},
		{
			ID: "qdrantApi", DisplayName: "Qdrant",
			Description: "A Qdrant instance, for the Qdrant vector store: its URL and, when the instance has one, its API key.",
			Properties: []property.PropertyDefinition{
				{
					// Optional: a local Qdrant runs without a key, and Qdrant
					// ignores the header when it has none configured.
					Key: "apiKey", Label: "API key", Kind: property.KindString,
					TypeOptions: &property.TypeOptions{Password: true},
					Description: "The instance's API key. Leave it empty for a Qdrant that runs without one.",
				},
				{
					Key: "qdrantUrl", Label: "Qdrant URL", Kind: property.KindString, Required: true,
					Description: "Where the instance's REST API is, for example https://xyz.eu-central-1-0.aws.cloud.qdrant.io:6333 or http://localhost:6333.",
				},
			},
			Secrets: []string{"apiKey"},
			// Qdrant reads its key from the api-key header.
			Authenticate: &Authentication{Placement: PlacementHeader, Name: "api-key", Value: "{{ apiKey }}"},
			// Listing collections reads nothing a vector store writes, and a
			// keyed instance refuses an unknown key with 401.
			Test: &TestRequest{URL: "{{ qdrantUrl }}/collections"},
			// The key goes wherever the URL says, so the default scope is that
			// host: a workflow editor cannot aim it at a host the owner never
			// configured.
			DefaultDomainsFrom: "qdrantUrl",
		},
		{
			ID: "githubApi", DisplayName: "GitHub",
			Description: "A GitHub personal access token, for the GitHub node and for an HTTP Request that signs in as GitHub.",
			Properties: []property.PropertyDefinition{
				{
					Key: "server", Label: "GitHub server", Kind: property.KindString, Default: "https://api.github.com",
					Description: "The REST API's base URL. Change it only for GitHub Enterprise Server, for example https://github.example.com/api/v3.",
				},
				{
					Key: "user", Label: "User", Kind: property.KindString,
					Description: "Your GitHub username. Optional: the token alone signs requests.",
				},
				{
					Key: "accessToken", Label: "Access token", Kind: property.KindString, Required: true,
					TypeOptions: &property.TypeOptions{Password: true},
					Description: "A personal access token (classic or fine-grained) with the scopes your requests need.",
				},
			},
			Secrets: []string{"accessToken"},
			// GitHub's REST API, as n8n signs it.
			Authenticate: &Authentication{Placement: PlacementHeader, Name: "Authorization", Value: "token {{ accessToken }}"},
			// The signed-in user: free, changes nothing, and 401 for a bad token.
			Test: &TestRequest{URL: "{{ server }}/user"},
			// The token goes wherever the server field says: api.github.com
			// unless an Enterprise host was typed, and no other host.
			DefaultDomainsFrom: "server",
		},
		// More types n8n's templates sign an HTTP Request with in Predefined
		// Credential Type mode, under n8n's IDs and field keys so an imported
		// node asks for a credential of exactly that name. Each is held to its
		// service's hosts, or to the instance its own fields name, and is
		// never sent over plain http.
		{
			ID: "todoistApi", DisplayName: "Todoist",
			Description: "A Todoist API token, sent as a bearer token to Todoist's API.",
			Properties: []property.PropertyDefinition{
				{
					Key: "apiKey", Label: "API token", Kind: property.KindString, Required: true,
					TypeOptions: &property.TypeOptions{Password: true},
					Description: "The token under Settings, Integrations, Developer in Todoist.",
				},
			},
			Secrets:      []string{"apiKey"},
			Authenticate: &Authentication{Placement: PlacementBearer, Value: "{{ apiKey }}"},
			// The account's labels: a read that changes nothing and answers
			// 401 to a token Todoist does not know.
			Test:           &TestRequest{URL: "https://api.todoist.com/api/v1/labels"},
			DefaultDomains: []string{"api.todoist.com"},
			HTTPSOnly:      true,
		},
		{
			// n8n keeps the Gemini key for its native API in this type. The
			// googleGeminiApi type here signs the OpenAI-compatible endpoint
			// with a bearer token, which the native endpoints refuse, so this
			// is a type of its own rather than an alias of that one.
			ID: "googlePalmApi", DisplayName: "Google Gemini (native API)",
			Description: "A Google AI Studio API key for Gemini's native REST API (generateContent, embedContent), sent in the x-goog-api-key header.",
			Properties: []property.PropertyDefinition{
				{
					Key: "host", Label: "Host", Kind: property.KindString, Required: true,
					Default:     "https://generativelanguage.googleapis.com",
					Description: "The API's base URL. Leave it as it is; another host needs Allowed domains set to it.",
				},
				{
					Key: "apiKey", Label: "API key", Kind: property.KindString, Required: true,
					TypeOptions: &property.TypeOptions{Password: true},
					Description: "A key from Google AI Studio (aistudio.google.com), in the form AIza….",
				},
			},
			Secrets: []string{"apiKey"},
			// n8n puts the key in the `key` query parameter; Google reads the
			// same key from this header, which keeps it out of the URL and so
			// out of logs and error messages that quote one.
			Authenticate: &Authentication{Placement: PlacementHeader, Name: "x-goog-api-key", Value: "{{ apiKey }}"},
			// One entry of the model catalogue: free, and 400 or 403 for a key
			// Google does not accept.
			Test:           &TestRequest{URL: "{{ host }}/v1beta/models?pageSize=1"},
			DefaultDomains: []string{"generativelanguage.googleapis.com"},
			HTTPSOnly:      true,
		},
		{
			ID: "virusTotalApi", DisplayName: "VirusTotal",
			Description: "A VirusTotal API key, sent in the x-apikey header to the v3 API.",
			Properties: []property.PropertyDefinition{
				{
					Key: "accessToken", Label: "API key", Kind: property.KindString, Required: true,
					TypeOptions: &property.TypeOptions{Password: true},
					Description: "The key on your VirusTotal profile, under API key.",
				},
			},
			Secrets:      []string{"accessToken"},
			Authenticate: &Authentication{Placement: PlacementHeader, Name: "x-apikey", Value: "{{ accessToken }}"},
			// A fixed list that scans nothing and answers 401 to a key
			// VirusTotal does not know.
			Test:           &TestRequest{URL: "https://www.virustotal.com/api/v3/popular_threat_categories"},
			DefaultDomains: []string{"www.virustotal.com"},
			HTTPSOnly:      true,
		},
		{
			ID: "zendeskApi", DisplayName: "Zendesk",
			Description: "A Zendesk agent's email and an API token, sent as basic auth to the account's own subdomain.",
			Properties: []property.PropertyDefinition{
				{
					Key: "subdomain", Label: "Subdomain", Kind: property.KindString, Required: true,
					Description: "The first part of your Zendesk address: acme for https://acme.zendesk.com. " +
						"Letters, digits and hyphens only; anything else leaves the credential with no host it may be sent to.",
				},
				{
					Key: "email", Label: "Email", Kind: property.KindString, Required: true,
					Description: "The email of the Zendesk user the token acts as.",
				},
				{
					Key: "apiToken", Label: "API token", Kind: property.KindString, Required: true,
					TypeOptions: &property.TypeOptions{Password: true},
					Description: "A token from Admin Center, Apps and integrations, Zendesk API.",
				},
			},
			Secrets: []string{"apiToken"},
			// Zendesk's token auth: the user name is the email followed by
			// /token, and the password is the token.
			Authenticate: &Authentication{Placement: PlacementBasic, User: "{{ email }}/token", Password: "apiToken"},
			// The signed-in user: a read that changes nothing, and 401 for a
			// token the account does not hold.
			Test: &TestRequest{URL: "https://{{ subdomain }}.zendesk.com/api/v2/users/me.json"},
			// The account's own subdomain, not every Zendesk account.
			DefaultDomainsFrom:   "subdomain",
			DefaultDomainsSuffix: ".zendesk.com",
			HTTPSOnly:            true,
		},
		{
			ID: "notionApi", DisplayName: "Notion",
			Description: "A Notion integration's secret, sent as a bearer token with a Notion-Version header.",
			Properties: []property.PropertyDefinition{
				{
					Key: "apiKey", Label: "Internal integration secret", Kind: property.KindString, Required: true,
					TypeOptions: &property.TypeOptions{Password: true},
					Description: "The secret of an internal integration (notion.so/my-integrations). Share each page or database the workflow uses with the integration.",
				},
			},
			Secrets: []string{"apiKey"},
			// Every Notion call must name an API version. A request that names
			// its own keeps it; one that names none gets 2022-02-22, the
			// version n8n's notionApi credential sends, so an imported
			// template gets the response shapes it was built against (2022-06-28
			// changed how page properties and relations come back, and
			// 2025-09-03 moved database queries to data sources).
			Authenticate: &Authentication{
				Placement: PlacementBearer, Value: "{{ apiKey }}",
				DefaultHeader: "Notion-Version", DefaultHeaderValue: "2022-02-22",
			},
			// The integration's own bot user: no page access needed, and 401
			// for a secret Notion does not know.
			Test:           &TestRequest{URL: "https://api.notion.com/v1/users/me"},
			DefaultDomains: []string{"api.notion.com"},
			HTTPSOnly:      true,
		},
		{
			ID: "cloudflareApi", DisplayName: "Cloudflare",
			Description: "A Cloudflare API token, sent as a bearer token to Cloudflare's v4 API.",
			Properties: []property.PropertyDefinition{
				{
					Key: "apiToken", Label: "API token", Kind: property.KindString, Required: true,
					TypeOptions: &property.TypeOptions{Password: true},
					Description: "A user API token (My Profile, API Tokens) or an account-owned token (Manage Account, API Tokens), with the permissions the workflow's calls need. The legacy Global API Key is not a token and does not work here.",
				},
			},
			Secrets:      []string{"apiToken"},
			Authenticate: &Authentication{Placement: PlacementBearer, Value: "{{ apiToken }}"},
			// Cloudflare's own token check: it needs no permission and changes
			// nothing, but it answers only for a user token. An account-owned
			// token is refused there, so a 401 or 403 falls back to listing
			// one account, which either kind of token may read.
			Test: &TestRequest{
				URL:         "https://api.cloudflare.com/client/v4/user/tokens/verify",
				FallbackURL: "https://api.cloudflare.com/client/v4/accounts?per_page=1",
			},
			DefaultDomains: []string{"api.cloudflare.com"},
			HTTPSOnly:      true,
		},
		{
			// A WooCommerce REST API key pair, under n8n's ID and field keys.
			// WooCommerce reads a key over https as basic auth (consumer key
			// as the user, consumer secret as the password). n8n's option to
			// put the pair in the query string instead is not offered: it
			// writes both secrets into every URL, and so into every log line
			// and error message that quotes one.
			ID: "wooCommerceApi", DisplayName: "WooCommerce",
			Description: "A WooCommerce store's address and REST API key, sent as basic auth over https to the store's REST API.",
			Properties: []property.PropertyDefinition{
				{
					Key: "url", Label: "Store URL", Kind: property.KindString, Required: true,
					Description: "The address WordPress and WooCommerce are installed at, such as https://shop.example.com. " +
						"The key is sent only to this host, and only over https:// (http:// only to a store on this machine).",
				},
				{
					Key: "consumerKey", Label: "Consumer key", Kind: property.KindString, Required: true,
					TypeOptions: &property.TypeOptions{Password: true},
					Description: "From WooCommerce, Settings, Advanced, REST API, in the form ck_….",
				},
				{
					Key: "consumerSecret", Label: "Consumer secret", Kind: property.KindString, Required: true,
					TypeOptions: &property.TypeOptions{Password: true},
					Description: "The secret shown once beside the consumer key, in the form cs_….",
				},
			},
			Secrets:      []string{"consumerKey", "consumerSecret"},
			Authenticate: &Authentication{Placement: PlacementBasic, User: "consumerKey", Password: "consumerSecret"},
			// One product: a read any key with read access may make, and 401
			// for a key the store does not know.
			Test: &TestRequest{URL: "{{ url }}/wp-json/wc/v3/products?per_page=1"},
			// Self-hosted, so the store the owner named is the one host the
			// key may go to.
			DefaultDomainsFrom: "url",
			HTTPSOnly:          true,
		},
		{
			ID: "serpApi", DisplayName: "SerpAPI",
			Description: "A SerpAPI key, for the SerpAPI tool's Google searches.",
			Properties: []property.PropertyDefinition{
				{
					Key: "apiKey", Label: "API key", Kind: property.KindString, Required: true,
					TypeOptions: &property.TypeOptions{Password: true},
					Description: "The private key from serpapi.com/manage-api-key.",
				},
			},
			Secrets: []string{"apiKey"},
			// SerpAPI reads its key from the query string only.
			Authenticate: &Authentication{Placement: PlacementQuery, Name: "api_key", Value: "{{ apiKey }}"},
			// The Account API: free, spends no search credit, and answers 401
			// for a key it does not know.
			Test:           &TestRequest{URL: "https://serpapi.com/account.json"},
			DefaultDomains: []string{"serpapi.com"},
		},
		{
			// n8n's ID and field key, so an imported OpenWeatherMap node asks
			// for a credential of the name it was authored against.
			ID: "openWeatherMapApi", DisplayName: "OpenWeatherMap",
			Description: "An OpenWeatherMap API key, for the OpenWeatherMap node's current weather and forecast calls.",
			Properties: []property.PropertyDefinition{
				{
					Key: "accessToken", Label: "API key", Kind: property.KindString, Required: true,
					TypeOptions: &property.TypeOptions{Password: true},
					Description: "The key listed under API keys in your openweathermap.org account. A new key can take a while to start working.",
				},
			},
			Secrets: []string{"accessToken"},
			// OpenWeatherMap reads its key from the appid query parameter only.
			Authenticate: &Authentication{Placement: PlacementQuery, Name: "appid", Value: "{{ accessToken }}"},
			// One current-weather read at fixed coordinates: it needs no
			// geocoding, and the API answers 401 to a key it does not know.
			Test:           &TestRequest{URL: "https://api.openweathermap.org/data/2.5/weather?lat=0&lon=0"},
			DefaultDomains: []string{"api.openweathermap.org"},
		},
		{
			// n8n's ID and field key, so an imported APITemplate.io node asks
			// for the credential it was authored against.
			ID: "apiTemplateIoApi", DisplayName: "APITemplate.io",
			Description: "An APITemplate.io API key, for the APITemplate.io node's image and PDF generation.",
			Properties: []property.PropertyDefinition{
				{
					Key: "apiKey", Label: "API key", Kind: property.KindString, Required: true,
					TypeOptions: &property.TypeOptions{Password: true},
					Description: "The key shown under API Integration in your APITemplate.io account.",
				},
			},
			Secrets:      []string{"apiKey"},
			Authenticate: &Authentication{Placement: PlacementHeader, Name: "X-API-KEY", Value: "{{ apiKey }}"},
			// One template listed: it creates nothing, and the API refuses a
			// key it does not know.
			Test:           &TestRequest{URL: "https://rest.apitemplate.io/v2/list-templates?limit=1"},
			DefaultDomains: []string{"rest.apitemplate.io"},
			// The key would otherwise cross the network in the clear.
			HTTPSOnly: true,
		},
		{
			// n8n's ID and field keys, so an imported Supabase node or Supabase
			// Vector Store asks for a credential of the name it was authored
			// against.
			ID: "supabaseApi", DisplayName: "Supabase",
			Description: "A Supabase project's address and its service role or secret key, for the Supabase node, the Supabase Vector Store and an HTTP Request.",
			Properties: []property.PropertyDefinition{
				{
					Key: "host", Label: "Host", Kind: property.KindString, Required: true,
					Description: "The project URL from the API settings, for example https://abcdefghijklm.supabase.co, or your self-hosted Supabase's address. " +
						"Use https://: the key is never sent over http://, except to a Supabase on this machine (localhost or a loopback address).",
				},
				{
					Key: "serviceRole", Label: "Service role secret", Kind: property.KindString, Required: true,
					TypeOptions: &property.TypeOptions{Password: true},
					Description: "The legacy service_role key or a secret key (sb_secret_…). It bypasses row-level security, " +
						"so it is only ever sent to the host above.",
				},
			},
			Secrets: []string{"serviceRole"},
			// Supabase reads a key from the apikey header, the new secret keys
			// from nowhere else; they are not JWTs, so they are never sent as a
			// bearer token. A legacy service_role key is a JWT, which PostgREST
			// also reads as the bearer token for the role. The Supabase Vector
			// Store and an HTTP Request both sign through this, so they sign
			// alike.
			Authenticate: &Authentication{Placement: PlacementHeader, Name: "apikey", Value: "{{ serviceRole }}", BearerWhenJWT: true},
			// The REST API's root, which answers only to a key the project
			// knows.
			Test: &TestRequest{URL: "{{ host }}/rest/v1/"},
			// The key goes to the project the owner named and nowhere else: a
			// workflow editor cannot edit the credential, so it cannot aim a
			// key that bypasses row-level security at a host of its choosing.
			DefaultDomainsFrom: "host",
			// Nor over plain http to anywhere but this machine.
			HTTPSOnly: true,
		},
		// The sign-in to a Supabase account, n8n's second one for its Supabase
		// node, with the same Connect popup.
		supabaseOAuthType(),
		{
			ID: "smtp", DisplayName: "SMTP",
			Description: "Sends email through an SMTP server.",
			Properties: []property.PropertyDefinition{
				{Key: "user", Label: "User", Kind: property.KindString},
				{
					Key: "password", Label: "Password", Kind: property.KindString,
					TypeOptions: &property.TypeOptions{Password: true},
					Description: "Leave user and password empty for an internal relay that does not authenticate.",
				},
				{Key: "host", Label: "Host", Kind: property.KindString, Required: true},
				{Key: "port", Label: "Port", Kind: property.KindNumber, Default: "465",
					Description: "Defaults to 465, the implicit-TLS port."},
				{
					Key: "secure", Label: "SSL/TLS", Kind: property.KindBoolean, Default: "true",
					Description: "On (the default) connects with TLS from the start, usually port 465. Off connects in clear and upgrades with STARTTLS when the server offers it, usually port 587.",
				},
				{
					Key: "disableStartTls", Label: "Disable STARTTLS", Kind: property.KindBoolean, Default: "false",
					Description: "Leave the connection unencrypted when the credential's SSL/TLS is off. Only for a relay you know is reachable in the clear.",
				},
			},
			Secrets: []string{"password"},
			// No Authenticate descriptor and no HTTP probe: this credential
			// dials the host its own fields name and speaks SMTP, which no
			// header or query placement expresses. The connection test is the
			// dial kind (RunDialTest), which is what a send itself does.
			NeverSentOverHTTP: true,
			Dial:              &DialTest{Protocol: "smtp"},
		},
		{
			ID: "imap", DisplayName: "IMAP",
			Description: "Reads a mailbox over IMAP.",
			Properties: []property.PropertyDefinition{
				{Key: "user", Label: "User", Kind: property.KindString, Required: true},
				{
					Key: "password", Label: "Password", Kind: property.KindString, Required: true,
					TypeOptions: &property.TypeOptions{Password: true},
				},
				{Key: "host", Label: "Host", Kind: property.KindString, Required: true},
				{Key: "port", Label: "Port", Kind: property.KindNumber, Default: "993"},
				{
					Key: "secure", Label: "SSL/TLS", Kind: property.KindBoolean, Default: "true",
					Description: "On (the default) connects with TLS from the start. Off connects in clear and upgrades with STARTTLS when the server offers it.",
				},
				{
					Key: "allowUnauthorizedCerts", Label: "Allow self-signed certificates", Kind: property.KindBoolean, Default: "false",
					Description: "Connect even when the server's certificate cannot be verified.",
				},
			},
			Secrets:           []string{"password"},
			NeverSentOverHTTP: true,
			Dial:              &DialTest{Protocol: "imap"},
		},
		{
			ID: "redis", DisplayName: "Redis",
			Description: "Connects to a Redis server you own.",
			Properties: []property.PropertyDefinition{
				{
					Key: "password", Label: "Password", Kind: property.KindString,
					TypeOptions: &property.TypeOptions{Password: true},
					Description: "Leave user and password empty for a server that does not authenticate.",
				},
				{Key: "user", Label: "User", Kind: property.KindString,
					Description: "The ACL user. Leave it empty to log in with the password alone."},
				{Key: "host", Label: "Host", Kind: property.KindString, Required: true},
				{Key: "port", Label: "Port", Kind: property.KindNumber, Default: "6379"},
				{Key: "database", Label: "Database number", Kind: property.KindNumber, Default: "0"},
				{
					Key: "ssl", Label: "SSL", Kind: property.KindBoolean, Default: "false",
					Description: "Connect with TLS and check the server's certificate and host name.",
				},
				{
					Key: "disableTlsVerification", Label: "Disable TLS verification (insecure)", Kind: property.KindBoolean, Default: "false",
					Description: "Connect even when the server's certificate cannot be verified. Only read when SSL is on.",
				},
			},
			Secrets: []string{"password"},
			// No Authenticate descriptor and no HTTP probe, for the reason the
			// mail types have none: this credential dials the host its own
			// fields name and speaks Redis. Its test is the dial kind.
			NeverSentOverHTTP: true,
			Dial:              &DialTest{Protocol: "redis"},
		},
		{
			// n8n's ID and field keys.
			ID: "kafka", DisplayName: "Kafka",
			Description: "Connects to a Kafka cluster, or one that speaks its protocol, such as Redpanda.",
			Properties: []property.PropertyDefinition{
				{Key: "clientId", Label: "Client ID", Kind: property.KindString,
					Description: "What the cluster's logs and quotas call this client. Empty is kilasflow."},
				{Key: "brokers", Label: "Brokers", Kind: property.KindString, Required: true,
					Description: "host:port of one or more brokers, separated by commas. They name the rest of the cluster, and this server must reach every address they name."},
				{
					Key: "ssl", Label: "SSL", Kind: property.KindBoolean, Default: "true",
					Description: "Connect with TLS and check each broker's certificate and host name.",
				},
				{
					Key: "ca", Label: "CA certificates", Kind: property.KindString,
					TypeOptions: &property.TypeOptions{Rows: 4},
					Description: "PEM certificates to trust instead of the public authorities, for a cluster with certificates of your own. Only read when SSL is on.",
				},
				{
					Key: "cert", Label: "Client certificate", Kind: property.KindString,
					TypeOptions: &property.TypeOptions{Rows: 4},
					Description: "PEM, for a cluster that asks clients for one. Only read when SSL is on.",
				},
				{
					Key: "key", Label: "Client private key", Kind: property.KindString,
					TypeOptions: &property.TypeOptions{Password: true, Rows: 4},
					Description: "PEM, without a passphrase. Only read when SSL is on.",
				},
				{
					Key: "allowUnauthorizedCerts", Label: "Disable TLS verification (insecure)", Kind: property.KindBoolean, Default: "false",
					Description: "Connect even when a broker's certificate cannot be verified. Only read when SSL is on.",
				},
				{Key: "authentication", Label: "Authentication", Kind: property.KindBoolean, Default: "false",
					Description: "Log in with a user and password (SASL)."},
				{Key: "username", Label: "Username", Kind: property.KindString},
				{
					Key: "password", Label: "Password", Kind: property.KindString,
					TypeOptions: &property.TypeOptions{Password: true},
				},
				{
					Key: "saslMechanism", Label: "SASL mechanism", Kind: property.KindOptions, Default: "plain",
					Options: []property.PropertyOption{
						{Label: "Plain", Value: "plain"},
						{Label: "SCRAM-SHA-256", Value: "scram-sha-256"},
						{Label: "SCRAM-SHA-512", Value: "scram-sha-512"},
					},
					Description: "Plain sends the password as it is: without SSL, anyone on the way can read it. SCRAM never sends it.",
				},
			},
			Secrets: []string{"password", "key"},
			// Dialled, never sent over HTTP, like Redis above.
			NeverSentOverHTTP: true,
			Dial:              &DialTest{Protocol: "kafka"},
		},
		{
			// n8n's ID and field keys. Its client certificate fields are not
			// offered: logging in with one is not implemented.
			ID: "rabbitmq", DisplayName: "RabbitMQ",
			Description: "Connects to a RabbitMQ server over AMQP 0-9-1.",
			Properties: []property.PropertyDefinition{
				{Key: "hostname", Label: "Hostname", Kind: property.KindString, Required: true,
					Description: "The host name alone, such as rabbit.example.com."},
				{Key: "port", Label: "Port", Kind: property.KindNumber,
					Description: "Leave it empty for the usual one: 5672, or 5671 with SSL."},
				{Key: "username", Label: "User", Kind: property.KindString, Required: true},
				{
					Key: "password", Label: "Password", Kind: property.KindString, Required: true,
					TypeOptions: &property.TypeOptions{Password: true},
				},
				{Key: "vhost", Label: "Vhost", Kind: property.KindString, Default: "/",
					Description: "The virtual host. A hosted RabbitMQ often names it after the user."},
				{
					Key: "ssl", Label: "SSL", Kind: property.KindBoolean, Default: "false",
					Description: "Connect with TLS and check the server's certificate and host name.",
				},
				{
					Key: "ca", Label: "CA certificates", Kind: property.KindString,
					TypeOptions: &property.TypeOptions{Rows: 4},
					Description: "PEM certificates to trust instead of the public authorities, for a server with a certificate of your own. Only read when SSL is on.",
				},
				{
					Key: "disableTlsVerification", Label: "Disable TLS verification (insecure)", Kind: property.KindBoolean, Default: "false",
					Description: "Connect even when the server's certificate cannot be verified. Only read when SSL is on.",
				},
			},
			Secrets: []string{"password"},
			// Dialled, never sent over HTTP, like Redis above.
			NeverSentOverHTTP: true,
			Dial:              &DialTest{Protocol: "rabbitmq"},
		},
		googleDriveOAuthType("googleDriveOAuth2Api", "Google Drive OAuth2",
			"Connects to Google Drive. Client ID and secret can be from your Google Cloud project or the platform app.",
			"https://www.googleapis.com/auth/drive"),
		gmailOAuthType("gmailOAuth2", "Gmail OAuth2",
			"Connects to Gmail. Client ID and secret can be from your Google Cloud project or the platform app.",
			"https://www.googleapis.com/auth/gmail.modify"),
		// n8n's two Sheets types, under the IDs an imported workflow names. Their
		// default scopes are the least each node needs, not n8n's wider lists:
		// an import never carries a credential, so nothing depends on those.
		// The action node reads and writes cells (spreadsheets); the trigger
		// only reads (spreadsheets.readonly); both list spreadsheets for the
		// picker (drive.metadata.readonly, a restricted Google scope). The
		// action node also deletes spreadsheets, which only Drive does, and
		// drive.file lets it delete the ones it made or opened and no other
		// file. The field stays editable: an operator whose OAuth client is not
		// verified for the Drive scope can drop it and still use the url and id
		// locator modes.
		googleSheetsOAuthType(GoogleSheetsOAuthType, "Google Sheets OAuth2",
			"Connects to Google Sheets. Client ID and secret can be from your Google Cloud project or the platform app.",
			"https://www.googleapis.com/auth/spreadsheets https://www.googleapis.com/auth/drive.metadata.readonly https://www.googleapis.com/auth/drive.file"),
		googleSheetsOAuthType(GoogleSheetsTriggerOAuthType, "Google Sheets Trigger OAuth2",
			"Connects the Google Sheets Trigger. Client ID and secret can be from your Google Cloud project or the platform app.",
			"https://www.googleapis.com/auth/spreadsheets.readonly https://www.googleapis.com/auth/drive.metadata.readonly"),
		// n8n's service-account type, which its Google nodes share. Here the
		// Google Sheets node, its trigger and Embeddings Google Vertex accept
		// it; the scopes are each call's own, not the credential's.
		googleServiceAccountType(),
		awsType(),
		// n8n's Calendar and Docs types (FEAT-2m24nh), under the IDs an imported
		// workflow names. Calendar asks for the calendar scope, which covers
		// events, free/busy and the calendar list the Test button reads. Docs
		// asks for documents (read, create, batchUpdate) and drive.file, which
		// lets the node place a document it creates in a folder without
		// reaching the rest of the user's Drive.
		googleCalendarOAuthType(GoogleCalendarOAuthType, "Google Calendar OAuth2",
			"Connects to Google Calendar. Client ID and secret can be from your Google Cloud project or the platform app.",
			"https://www.googleapis.com/auth/calendar"),
		googleDocsOAuthType(GoogleDocsOAuthType, "Google Docs OAuth2",
			"Connects to Google Docs. Client ID and secret can be from your Google Cloud project or the platform app.",
			"https://www.googleapis.com/auth/documents https://www.googleapis.com/auth/drive.file"),
		// n8n's Google Tasks type, under the ID an imported workflow names.
		// The tasks scope covers every call the node makes (listing, reading,
		// adding, changing, moving and removing tasks) and the task-list read
		// its Test button makes.
		googleTasksOAuthType(GoogleTasksOAuthType, "Google Tasks OAuth2",
			"Connects to Google Tasks. Client ID and secret can be from your Google Cloud project or the platform app.",
			"https://www.googleapis.com/auth/tasks"),
		// n8n's YouTube type, under the ID an imported YouTube node or HTTP
		// Request node names. youtube covers every call the YouTube node
		// makes (listing, writing, rating, deleting and uploading videos,
		// playlists and their items, and channels), so it is the only scope
		// asked for. youtube.force-ssl, which captions and comment threads
		// need, is not: the node calls neither, and an operator whose HTTP
		// Request calls do can add it to the editable scope field.
		youTubeOAuthType(YouTubeOAuthType, "YouTube OAuth2",
			"Connects to YouTube. Client ID and secret can be from your Google Cloud project or the platform app.",
			"https://www.googleapis.com/auth/youtube"),
		// Google Analytics, read only: the Google Analytics node reads GA4
		// Data API reports with it, and n8n's HTTP Request templates sign
		// with it too (Predefined Credential Type).
		googleAnalyticsOAuthType(GoogleAnalyticsOAuthType, "Google Analytics OAuth2",
			"Connects to Google Analytics, read only. Client ID and secret can be from your Google Cloud project or the platform app.",
			"https://www.googleapis.com/auth/analytics.readonly"),
		// n8n's generic Google type, whose scopes are the owner's, and its
		// Google Ads type, which adds the developer token: n8n's templates
		// sign HTTP Request calls with both (Predefined Credential Type).
		googleGenericOAuthType(),
		googleAdsOAuthType(),
		// n8n's generic OAuth2 client (FEAT-c81kp3), under its ID and field
		// keys, for the HTTP Request node's escape hatch to any OAuth2 API.
		oAuth2CredentialType(),
		// n8n's Outlook type, signed in through the Microsoft identity platform
		// with the same Connect popup as the Google types.
		microsoftOutlookOAuthType(),
		microsoftExcelOAuthType(),
		// n8n's Reddit type, signed in through Reddit's own endpoints with
		// the same Connect popup.
		redditOAuthType(),
		// The chat-ops types (FEAT-wzfz3d), under n8n's own IDs and field keys so
		// an imported workflow asks for a credential of exactly the name it was
		// authored against. Each is confined to its vendor's API host by
		// default: a bot token has one legitimate destination.
		{
			ID: "slackApi", DisplayName: "Slack",
			Description: "A Slack app's bot token, and the signing secret the Slack Trigger verifies requests with.",
			Properties: []property.PropertyDefinition{
				{
					Key: "accessToken", Label: "Access token", Kind: property.KindString, Required: true,
					TypeOptions: &property.TypeOptions{Password: true},
					Description: "The Bot User OAuth Token from your Slack app's OAuth & Permissions page, in the form xoxb-…, or its User OAuth Token (xoxp-…). Message search takes only a user token.",
				},
				{
					Key: "signatureSecret", Label: "Signing secret", Kind: property.KindString,
					TypeOptions: &property.TypeOptions{Password: true},
					Description: "The Signing Secret from your Slack app's Basic Information page. The Slack Trigger refuses every request without it; the Slack node does not use it.",
				},
			},
			Secrets:      []string{"accessToken", "signatureSecret"},
			Authenticate: &Authentication{Placement: PlacementBearer, Value: "{{ accessToken }}"},
			// auth.test is the Web API's own "who am I". Slack answers 200 to a
			// revoked token and says so in the body, so the status alone would
			// pass a credential that cannot post anything.
			Test:           &TestRequest{Method: "POST", URL: "https://slack.com/api/auth.test", ExpectJSONTrue: "ok"},
			DefaultDomains: []string{"slack.com"},
		},
		// n8n's Slack OAuth type, signed in through Slack's OAuth v2 install
		// flow with the same Connect popup.
		slackOAuthType(),
		{
			ID: "discordBotApi", DisplayName: "Discord Bot",
			Description: "A Discord application's bot token.",
			Properties: []property.PropertyDefinition{
				{
					Key: "botToken", Label: "Bot token", Kind: property.KindString, Required: true,
					TypeOptions: &property.TypeOptions{Password: true},
					Description: "The token from your application's Bot page in the Discord developer portal.",
				},
			},
			Secrets: []string{"botToken"},
			// Discord's own scheme word, not Bearer: a bot token sent as a
			// bearer token is refused.
			Authenticate:   &Authentication{Placement: PlacementHeader, Name: "Authorization", Value: "Bot {{ botToken }}"},
			Test:           &TestRequest{URL: "https://discord.com/api/v10/users/@me"},
			DefaultDomains: []string{"discord.com"},
		},
		{
			ID: "discordWebhookApi", DisplayName: "Discord Webhook",
			Description: "A Discord channel webhook. The URL is the whole secret: anyone holding it can post to the channel.",
			Properties: []property.PropertyDefinition{
				{
					Key: "webhookUri", Label: "Webhook URL", Kind: property.KindString, Required: true,
					TypeOptions: &property.TypeOptions{Password: true},
					Description: "The URL Discord shows under Channel settings, Integrations, Webhooks, in the form https://discord.com/api/webhooks/ID/TOKEN.",
				},
			},
			Secrets: []string{"webhookUri"},
			// No Authenticate descriptor: the URL itself authenticates, and the
			// Discord node posts to it only after checking that it is a webhook
			// address on Discord's own host. Reading the webhook back is
			// Discord's documented way to check one, and changes nothing.
			Test:           &TestRequest{URL: "{{ webhookUri }}"},
			DefaultDomains: []string{"discord.com", "discordapp.com"},
		},
		{
			ID: "whatsAppApi", DisplayName: "WhatsApp Business Cloud",
			Description: "A Meta access token for the WhatsApp Business Cloud API, and the business account it belongs to.",
			Properties: []property.PropertyDefinition{
				{
					Key: "accessToken", Label: "Access token", Kind: property.KindString, Required: true,
					TypeOptions: &property.TypeOptions{Password: true},
					Description: "A system-user or app access token with the whatsapp_business_messaging permission.",
				},
				{
					Key: "businessAccountId", Label: "Business account ID", Kind: property.KindString, Required: true,
					Description: "The WhatsApp Business Account ID from the app's WhatsApp, API Setup page.",
				},
			},
			Secrets:      []string{"accessToken"},
			Authenticate: &Authentication{Placement: PlacementBearer, Value: "{{ accessToken }}"},
			// A read of the account's own phone numbers: it needs the token and
			// the account to belong together, and sends nothing to anyone.
			Test: &TestRequest{URL: WhatsAppGraphAPIRoot + "/{{ businessAccountId }}/phone_numbers"},
			// The Graph API, and the host a media ID's download URL names:
			// Meta hands the file out only to a request carrying this token.
			DefaultDomains: WhatsAppDefaultDomains,
		},
		{
			// n8n's ID and field key, so an imported Facebook Graph API node asks
			// for a credential of the name it was authored against.
			ID: "facebookGraphApi", DisplayName: "Facebook Graph API",
			Description: "A Meta access token, sent to the Graph API as its access_token query parameter.",
			Properties: []property.PropertyDefinition{
				{
					Key: "accessToken", Label: "Access token", Kind: property.KindString, Required: true,
					TypeOptions: &property.TypeOptions{Password: true},
					Description: "A user, page or system-user access token from the Meta app, with the permissions the workflow's calls need.",
				},
			},
			Secrets: []string{"accessToken"},
			// The Graph API reads its token from the query string, and that is
			// where n8n's node puts it.
			Authenticate: &Authentication{Placement: PlacementQuery, Name: "access_token", Value: "{{ accessToken }}"},
			// Reading the token's own user or page needs no permission beyond
			// the token being valid.
			Test: &TestRequest{URL: "https://graph.facebook.com/me"},
			// The Graph API and the host it takes video uploads at.
			DefaultDomains: []string{"graph.facebook.com", "graph-video.facebook.com"},
		},
		{
			ID: "whatsAppTriggerApi", DisplayName: "WhatsApp Trigger",
			Description: "What the WhatsApp Trigger checks Meta's requests with: the app secret that signs every delivery, and the verify token of the callback handshake.",
			Properties: []property.PropertyDefinition{
				{
					Key: "clientId", Label: "App ID", Kind: property.KindString,
					Description: "The Meta app's ID. Kept for reference; nothing is sent with it.",
				},
				{
					Key: "clientSecret", Label: "App secret", Kind: property.KindString, Required: true,
					TypeOptions: &property.TypeOptions{Password: true},
					Description: "The App Secret from the Meta app's Basic settings. Meta signs every delivery with it.",
				},
				{
					Key: "verifyToken", Label: "Verify token", Kind: property.KindString, Required: true,
					TypeOptions: &property.TypeOptions{Password: true},
					Description: "A value you choose and type into the Verify token box when you set the callback URL in the Meta app's WhatsApp configuration.",
				},
			},
			Secrets: []string{"clientSecret", "verifyToken"},
			// It verifies requests arriving here and is never placed on an
			// outbound one, so there is nothing to probe and nowhere to re-point.
			NeverSentOverHTTP: true,
		},
		{
			// n8n's ID and field key, so an imported Pinecone vector store asks
			// for a credential of the name it was authored against.
			ID: "pineconeApi", DisplayName: "Pinecone",
			Description: "A Pinecone API key, for the Pinecone Vector Store. It reaches the control plane and the project's index hosts, all under pinecone.io.",
			Properties: []property.PropertyDefinition{
				{
					Key: "apiKey", Label: "API key", Kind: property.KindString, Required: true,
					TypeOptions: &property.TypeOptions{Password: true},
					Description: "A key from the Pinecone console (app.pinecone.io), under API Keys. It reaches every index in its project.",
				},
			},
			Secrets: []string{"apiKey"},
			// The key goes in Api-Key, and every call names the API version it
			// was written against, so an HTTP Request node signed with this
			// credential gets the same answers the vector store reads.
			Authenticate: &Authentication{
				Placement: PlacementCustom,
				Value:     `{"headers":{"Api-Key":"{{ apiKey }}","X-Pinecone-Api-Version":"2026-04"}}`,
			},
			// Listing the project's indexes reads nothing in them.
			Test: &TestRequest{URL: "https://api.pinecone.io/indexes"},
			// The control plane and the index hosts it hands out, which are
			// <index>-<id>.svc.<environment>.pinecone.io.
			DefaultDomains: []string{"api.pinecone.io", "*.pinecone.io"},
		},
		{
			// n8n's ID and field key, so an imported Airtable node asks for a
			// credential of the name it was authored against.
			ID: "airtableTokenApi", DisplayName: "Airtable Personal Access Token",
			Description: "An Airtable personal access token, sent as a bearer token to Airtable's REST API.",
			Properties: []property.PropertyDefinition{
				{
					Key: "accessToken", Label: "Access token", Kind: property.KindString, Required: true,
					TypeOptions: &property.TypeOptions{Password: true},
					Description: "Create one at airtable.com/create/tokens with the data.records:read and data.records:write scopes " +
						"(and schema.bases:read for the base, table and column pickers), and grant it the bases the workflow uses.",
				},
			},
			Secrets:      []string{"accessToken"},
			Authenticate: &Authentication{Placement: PlacementBearer, Value: "{{ accessToken }}"},
			// whoami needs no scope at all, so it checks the token and nothing
			// the token may legitimately lack.
			Test:           &TestRequest{URL: "https://api.airtable.com/v0/meta/whoami"},
			DefaultDomains: []string{"api.airtable.com"},
		},
		{
			// n8n's ID, so an imported LinkedIn node asks for a credential of
			// the name it was authored against. n8n runs LinkedIn's sign-in
			// flow to fill it; here the access token that flow ends in is
			// pasted, as the Connect flow is Google's alone.
			ID: LinkedInOAuthType, DisplayName: "LinkedIn OAuth2",
			Description: "A LinkedIn OAuth 2.0 access token, sent as a bearer token to LinkedIn's API. " +
				"It needs the openid, profile and w_member_social scopes to post as yourself, and w_organization_social to post as a page you administer.",
			Properties: []property.PropertyDefinition{
				{
					Key: "accessToken", Label: "Access token", Kind: property.KindString, Required: true,
					TypeOptions: &property.TypeOptions{Password: true},
					Description: "A member access token for your LinkedIn app, for example from the OAuth token tool in LinkedIn's developer portal, " +
						"granted openid, profile and w_member_social (and w_organization_social to post as an organization). " +
						"LinkedIn's member tokens last 60 days; paste a new one when it expires.",
				},
			},
			Secrets:      []string{"accessToken"},
			Authenticate: &Authentication{Placement: PlacementBearer, Value: "{{ accessToken }}"},
			// The OpenID userinfo call names the member the token belongs to;
			// a token minted without openid/profile is refused it with a 403
			// and can still post when the node names the person.
			Test: &TestRequest{
				URL: "https://api.linkedin.com/v2/userinfo",
				ForbiddenNote: "the token is valid, but it lacks the openid and profile scopes this check reads; " +
					"the LinkedIn node then needs the person ID set to post as a member.",
			},
			// The API, and the hosts LinkedIn hands out image uploads on. The
			// node sends the token to an upload address only when it is https on
			// one of these.
			DefaultDomains: []string{"*.linkedin.com", "*.licdn.com"},
		},
		{
			ID: "sqlite", DisplayName: "SQLite file",
			Description: "Opens a SQLite file in this workspace's own directory on the server. The file is created on first use if it does not exist.",
			Properties: []property.PropertyDefinition{
				{Key: "path", Label: "File path", Kind: property.KindString, Required: true, Description: "Path inside this workspace's SQLite directory, for example orders.db or reports/q1.db. Absolute paths and .. are refused."},
			},
			NeverSentOverHTTP: true,
		},
	} {
		if err := registry.Register(credentialType); err != nil {
			return fmt.Errorf("register credential types: %w", err)
		}
	}
	return nil
}
