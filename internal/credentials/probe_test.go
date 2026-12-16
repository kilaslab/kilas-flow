package credentials_test

// BUG-epy2se: a Telegram credential could not be saved without the base URL the
// docs say to leave empty and had no probe, and an OpenAI credential had no
// base URL, so one pointed at an OpenAI-compatible endpoint always failed its
// test against api.openai.com.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// probeRecorder answers 200 to a request carrying want in its path and
// Authorization header, 401 to anything else, and records the path it saw.
type probeRecorder struct {
	mu   sync.Mutex
	path string
	auth string
}

func (recorder *probeRecorder) server(t *testing.T, wantPath, wantAuth string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		recorder.mu.Lock()
		recorder.path, recorder.auth = r.URL.Path, r.Header.Get("Authorization")
		recorder.mu.Unlock()
		if r.URL.Path != wantPath || r.Header.Get("Authorization") != wantAuth {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(server.Close)
	return server
}

// endpointPolicy is the default egress policy with exactly one loopback
// endpoint granted, never allow_private_networks.
func endpointPolicy(t *testing.T, serverURL string) safehttp.Policy {
	t.Helper()
	policy := safehttp.DefaultPolicy()
	if policy.AllowPrivateNetworks {
		t.Fatal("the default policy allows private networks, which would make this test prove nothing")
	}
	policy.AllowedPrivateEndpoints = []string{endpointOf(t, serverURL)}
	return policy
}

func TestATelegramCredentialSavesWithoutABaseURL(t *testing.T) {
	t.Parallel()
	if err := credentials.Validate("telegramApi", map[string]string{"accessToken": "123:abc"}); err != nil {
		t.Fatalf("Validate() = %v, want a token alone to be a complete Telegram credential", err)
	}
	definition, _ := credentials.Lookup("telegramApi")
	for _, field := range definition.Fields {
		if field.Key != "baseUrl" {
			continue
		}
		if field.Required {
			t.Error("baseUrl is required, but the docs tell people to leave it empty")
		}
		if field.Default != "https://api.telegram.org" {
			t.Errorf("baseUrl default = %q, want https://api.telegram.org", field.Default)
		}
	}
}

func TestWithDefaultsFillsOnlyWhatTheCredentialLeftEmpty(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name   string
		fields map[string]string
		want   string
	}{
		{"absent", map[string]string{"accessToken": "1:A"}, "https://api.telegram.org"},
		{"blank", map[string]string{"accessToken": "1:A", "baseUrl": "  "}, "https://api.telegram.org"},
		{"set", map[string]string{"accessToken": "1:A", "baseUrl": "http://bot-api.internal.test:8081"}, "http://bot-api.internal.test:8081"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			filled := credentials.WithDefaults("telegramApi", test.fields)
			if filled["baseUrl"] != test.want {
				t.Errorf("baseUrl = %q, want %q", filled["baseUrl"], test.want)
			}
			if filled["accessToken"] != "1:A" {
				t.Errorf("accessToken = %q, want the stored value untouched", filled["accessToken"])
			}
		})
	}
	// The caller's map is not written to: it may be the resolved credential.
	original := map[string]string{"accessToken": "1:A"}
	credentials.WithDefaults("telegramApi", original)
	if _, written := original["baseUrl"]; written {
		t.Error("WithDefaults wrote into the caller's map")
	}
}

func TestATelegramCredentialProbesGetMeOnItsOwnBotAPIServer(t *testing.T) {
	t.Parallel()
	recorder := &probeRecorder{}
	server := recorder.server(t, "/bot123:abc/getMe", "")
	telegram, _ := credentials.Default().Get("telegramApi")
	if telegram.Test == nil {
		t.Fatal("telegramApi declares no probe")
	}

	fields := map[string]string{"accessToken": "123:abc", "baseUrl": server.URL}
	record := credentials.Record{Type: "telegramApi", Fields: fields}
	detail, err := credentials.RunTest(context.Background(), telegram, record, fields, endpointPolicy(t, server.URL))
	if err != nil {
		t.Fatalf("RunTest() = %v (path %q), want getMe to answer", err, recorder.path)
	}
	if !strings.Contains(detail, "200") {
		t.Errorf("detail = %q, want the status named", detail)
	}

	wrong := map[string]string{"accessToken": "999:nope", "baseUrl": server.URL}
	if _, err := credentials.RunTest(context.Background(), telegram,
		credentials.Record{Type: "telegramApi", Fields: wrong}, wrong, endpointPolicy(t, server.URL)); err == nil ||
		!strings.Contains(err.Error(), "401") {
		t.Fatalf("RunTest() with a wrong token = %v, want the 401 reported", err)
	}
}

func TestAnOpenAICredentialCarriesAnOptionalBaseURL(t *testing.T) {
	t.Parallel()
	if err := credentials.Validate("openAiApi", map[string]string{"apiKey": "sk-1"}); err != nil {
		t.Fatalf("Validate() = %v, want the base URL optional", err)
	}
	definition, _ := credentials.Lookup("openAiApi")
	var found bool
	for _, field := range definition.Fields {
		if field.Key != "url" {
			continue
		}
		found = true
		if field.Required || field.Secret {
			t.Errorf("url field = %#v, want optional and readable", field)
		}
		if field.Default != "https://api.openai.com/v1" {
			t.Errorf("url default = %q, want https://api.openai.com/v1", field.Default)
		}
	}
	if !found {
		t.Fatalf("openAiApi fields = %#v, want n8n's url key", definition.Fields)
	}

	// The key's home follows the base URL its owner set, and is OpenAI itself
	// when none is set.
	plain := credentials.Record{Type: "openAiApi", Fields: map[string]string{"apiKey": "sk-1"}}
	if !plain.AllowsHost("api.openai.com") || plain.AllowsHost("attacker.test") {
		t.Errorf("an OpenAI credential with no base URL scopes to %v, want api.openai.com only", plain.EffectiveDomains())
	}
	gateway := credentials.Record{Type: "openAiApi", Fields: map[string]string{
		"apiKey": "sk-1", "url": "https://gateway.example.test/v1",
	}}
	if !gateway.AllowsHost("gateway.example.test") || gateway.AllowsHost("api.openai.com") {
		t.Errorf("an OpenAI credential pointed at a gateway scopes to %v, want the gateway only", gateway.EffectiveDomains())
	}
}

func TestAnOpenAICredentialProbesModelsUnderItsBaseURL(t *testing.T) {
	t.Parallel()
	recorder := &probeRecorder{}
	server := recorder.server(t, "/v1/models", "Bearer ollama")
	openAI, _ := credentials.Default().Get("openAiApi")

	fields := map[string]string{"apiKey": "ollama", "url": server.URL + "/v1/"}
	record := credentials.Record{Type: "openAiApi", Fields: fields}
	if _, err := credentials.RunTest(context.Background(), openAI, record, fields, endpointPolicy(t, server.URL)); err != nil {
		t.Fatalf("RunTest() = %v (path %q, auth %q), want the compatible endpoint's /models to answer",
			err, recorder.path, recorder.auth)
	}
}

// probeAt is a credential type's own probe aimed at a stand-in: the
// descriptor is the registered one, and only the address is replaced, because
// the chat-ops types probe a fixed vendor host no test may reach.
func probeAt(t *testing.T, typeID, serverURL string) credentials.Type {
	t.Helper()
	credentialType, found := credentials.Default().Get(typeID)
	if !found || credentialType.Test == nil {
		t.Fatalf("%s declares no probe", typeID)
	}
	fixed, err := url.Parse(credentialType.Test.URL)
	if err != nil {
		t.Fatalf("%s probe URL: %v", typeID, err)
	}
	credentialType.Test.URL = serverURL + fixed.Path
	return credentialType
}

// FEAT-wzfz3d: Slack answers 200 to auth.test for a revoked token and says so
// in the body, so the probe reads `ok` instead of trusting the status.
func TestASlackCredentialProbeReadsSlacksOwnVerdict(t *testing.T) {
	t.Parallel()
	slack, _ := credentials.Default().Get("slackApi")
	if slack.Test == nil || slack.Test.URL != "https://slack.com/api/auth.test" || slack.Test.ExpectJSONTrue != "ok" {
		t.Fatalf("slackApi probe = %#v, want auth.test judged by its ok field", slack.Test)
	}

	var mu sync.Mutex
	var method, path, authorization string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		method, path, authorization = r.Method, r.URL.Path, r.Header.Get("Authorization")
		mu.Unlock()
		if r.Header.Get("Authorization") == "Bearer xoxb-good" {
			_, _ = w.Write([]byte(`{"ok":true,"team":"Acme"}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":false,"error":"invalid_auth"}`))
	}))
	t.Cleanup(server.Close)
	probe := probeAt(t, "slackApi", server.URL)
	host := []string{strings.Split(endpointOf(t, server.URL), ":")[0]}

	good := map[string]string{"accessToken": "xoxb-good"}
	if _, err := credentials.RunTest(context.Background(), probe,
		credentials.Record{Type: "slackApi", Fields: good, AllowedDomains: host}, good, endpointPolicy(t, server.URL)); err != nil {
		t.Fatalf("RunTest() = %v, want a working token to pass", err)
	}
	mu.Lock()
	if method != http.MethodPost || path != "/api/auth.test" || authorization != "Bearer xoxb-good" {
		t.Errorf("probe sent %s %s with %q, want POST /api/auth.test with the bearer token", method, path, authorization)
	}
	mu.Unlock()

	revoked := map[string]string{"accessToken": "xoxb-revoked"}
	_, err := credentials.RunTest(context.Background(), probe,
		credentials.Record{Type: "slackApi", Fields: revoked, AllowedDomains: host}, revoked, endpointPolicy(t, server.URL))
	if err == nil || !strings.Contains(err.Error(), "did not accept") {
		t.Fatalf("RunTest() with a revoked token = %v, want a failure although Slack answered 200", err)
	}
	if strings.Contains(err.Error(), "xoxb-revoked") {
		t.Errorf("the failure carries the token: %v", err)
	}

	// With no domains of its own the credential keeps its type's scope, so
	// the probe will not carry the token to any other host.
	if _, err := credentials.RunTest(context.Background(), probe,
		credentials.Record{Type: "slackApi", Fields: good}, good, endpointPolicy(t, server.URL)); err == nil ||
		!strings.Contains(err.Error(), "not allowed to reach") {
		t.Fatalf("RunTest() outside slack.com = %v, want the default scope to refuse it", err)
	}
}

func TestTheDiscordAndWhatsAppCredentialsProbeAReadOnlyCall(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		typeID   string
		fixed    string
		fields   map[string]string
		wantPath string
		wantAuth string
	}{
		{"discordBotApi", "https://discord.com/api/v10/users/@me", map[string]string{"botToken": "bot-1"}, "/api/v10/users/@me", "Bot bot-1"},
		{"whatsAppApi", credentials.WhatsAppGraphAPIRoot + "/{{ businessAccountId }}/phone_numbers",
			map[string]string{"accessToken": "meta-1", "businessAccountId": "1029"}, "/" + credentials.WhatsAppGraphAPIVersion + "/1029/phone_numbers", "Bearer meta-1"},
		{"airtableTokenApi", "https://api.airtable.com/v0/meta/whoami", map[string]string{"accessToken": "pat-1"}, "/v0/meta/whoami", "Bearer pat-1"},
		{"linkedInOAuth2Api", "https://api.linkedin.com/v2/userinfo", map[string]string{"accessToken": "li-1"}, "/v2/userinfo", "Bearer li-1"},
	} {
		t.Run(test.typeID, func(t *testing.T) {
			t.Parallel()
			registered, _ := credentials.Default().Get(test.typeID)
			if registered.Test == nil || registered.Test.URL != test.fixed {
				t.Fatalf("%s probe = %#v, want %s", test.typeID, registered.Test, test.fixed)
			}
			recorder := &probeRecorder{}
			server := recorder.server(t, test.wantPath, test.wantAuth)
			probe := registered
			probe.Test.URL = strings.Replace(test.fixed, test.fixed[:strings.Index(test.fixed[8:], "/")+8], server.URL, 1)
			record := credentials.Record{Type: test.typeID, Fields: test.fields, AllowedDomains: []string{strings.Split(endpointOf(t, server.URL), ":")[0]}}

			if _, err := credentials.RunTest(context.Background(), probe, record, test.fields, endpointPolicy(t, server.URL)); err != nil {
				t.Fatalf("RunTest() = %v (path %q, auth %q), want the probe to pass", err, recorder.path, recorder.auth)
			}
			wrong := map[string]string{}
			for key, value := range test.fields {
				wrong[key] = value
			}
			for _, secret := range registered.Secrets {
				wrong[secret] = "revoked"
			}
			if _, err := credentials.RunTest(context.Background(), probe,
				credentials.Record{Type: test.typeID, Fields: wrong, AllowedDomains: record.AllowedDomains}, wrong, endpointPolicy(t, server.URL)); err == nil ||
				!strings.Contains(err.Error(), "401") {
				t.Fatalf("RunTest() with a revoked token = %v, want the 401 reported", err)
			}
		})
	}
}

// The trigger's credential verifies requests arriving here. It is never sent
// anywhere, so it has no probe to run and no host to be pointed at.
func TestTheWhatsAppTriggerCredentialIsNeverSentOut(t *testing.T) {
	t.Parallel()
	trigger, found := credentials.Default().Get("whatsAppTriggerApi")
	if !found {
		t.Fatal("whatsAppTriggerApi is not registered")
	}
	if trigger.Test != nil || trigger.Authenticate != nil || !trigger.NeverSentOverHTTP {
		t.Errorf("whatsAppTriggerApi = %#v, want no probe, no placement, and never sent over HTTP", trigger)
	}
}

// The Facebook Graph API credential signs as the Graph API reads a token and
// as n8n's node sends it: the access_token query parameter, with no
// Authorization header. Its probe reads the token's own user or page.
func TestTheFacebookGraphCredentialSignsWithTheAccessTokenParameter(t *testing.T) {
	t.Parallel()
	registered, found := credentials.Default().Get("facebookGraphApi")
	if !found {
		t.Fatal("facebookGraphApi is not registered")
	}
	if registered.Test == nil || registered.Test.URL != "https://graph.facebook.com/me" {
		t.Fatalf("facebookGraphApi probe = %#v, want a read of /me", registered.Test)
	}
	var mu sync.Mutex
	var seenToken, seenAuthorization, seenPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seenToken, seenAuthorization, seenPath = r.URL.Query().Get("access_token"), r.Header.Get("Authorization"), r.URL.Path
		mu.Unlock()
		if r.URL.Query().Get("access_token") != "EAAB-good" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"Invalid OAuth access token","type":"OAuthException","code":190}}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"1029","name":"Ada"}`))
	}))
	t.Cleanup(server.Close)
	probe := registered
	probe.Test = &credentials.TestRequest{URL: server.URL + "/me"}
	domains := []string{strings.Split(endpointOf(t, server.URL), ":")[0]}

	good := map[string]string{"accessToken": "EAAB-good"}
	if _, err := credentials.RunTest(context.Background(), probe,
		credentials.Record{Type: "facebookGraphApi", Fields: good, AllowedDomains: domains}, good, endpointPolicy(t, server.URL)); err != nil {
		t.Fatalf("RunTest() = %v, want the probe to pass", err)
	}
	mu.Lock()
	if seenPath != "/me" || seenToken != "EAAB-good" || seenAuthorization != "" {
		t.Errorf("probe sent path %q, access_token %q, Authorization %q; want /me with the token as access_token alone", seenPath, seenToken, seenAuthorization)
	}
	mu.Unlock()

	revoked := map[string]string{"accessToken": "EAAB-revoked"}
	_, err := credentials.RunTest(context.Background(), probe,
		credentials.Record{Type: "facebookGraphApi", Fields: revoked, AllowedDomains: domains}, revoked, endpointPolicy(t, server.URL))
	if err == nil || !strings.Contains(err.Error(), "400") {
		t.Fatalf("RunTest() with a revoked token = %v, want the 400 reported", err)
	}
	if strings.Contains(err.Error(), "EAAB-revoked") {
		t.Errorf("the failure carries the token: %v", err)
	}
}

// An OpenWeatherMap key is probed with one read the API answers for any valid
// key. The key rides in appid, beside the probe's own query, and is never sent
// in a header; a key the API refuses fails the probe without the key appearing
// in what the tenant is told.
func TestTheOpenWeatherMapCredentialProbesWithTheKeyInTheQuery(t *testing.T) {
	t.Parallel()
	registered, found := credentials.Default().Get("openWeatherMapApi")
	if !found {
		t.Fatal("openWeatherMapApi is not registered")
	}
	const fixed = "https://api.openweathermap.org/data/2.5/weather?lat=0&lon=0"
	if registered.Test == nil || registered.Test.URL != fixed {
		t.Fatalf("openWeatherMapApi probe = %#v, want %s", registered.Test, fixed)
	}
	if len(registered.Secrets) != 1 || registered.Secrets[0] != "accessToken" {
		t.Fatalf("Secrets = %v, want the key alone", registered.Secrets)
	}

	var (
		mu      sync.Mutex
		queries []url.Values
		headers []http.Header
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		queries, headers = append(queries, r.URL.Query()), append(headers, r.Header.Clone())
		mu.Unlock()
		if r.URL.Path != "/data/2.5/weather" || r.URL.Query().Get("appid") != "owm-key-1" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"cod":401,"message":"Invalid API key."}`))
			return
		}
		_, _ = w.Write([]byte(`{"cod":200,"name":""}`))
	}))
	t.Cleanup(server.Close)
	probe := registered
	probe.Test = &credentials.TestRequest{URL: strings.Replace(fixed, "https://api.openweathermap.org", server.URL, 1)}
	host := strings.Split(endpointOf(t, server.URL), ":")[0]

	fields := map[string]string{"accessToken": "owm-key-1"}
	if _, err := credentials.RunTest(context.Background(), probe,
		credentials.Record{Type: "openWeatherMapApi", Fields: fields, AllowedDomains: []string{host}}, fields, endpointPolicy(t, server.URL)); err != nil {
		t.Fatalf("RunTest() = %v, want the probe to pass", err)
	}
	wrong := map[string]string{"accessToken": "owm-revoked-9"}
	_, err := credentials.RunTest(context.Background(), probe,
		credentials.Record{Type: "openWeatherMapApi", Fields: wrong, AllowedDomains: []string{host}}, wrong, endpointPolicy(t, server.URL))
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("RunTest() with a refused key = %v, want the 401 reported", err)
	}
	if strings.Contains(err.Error(), "owm-revoked-9") {
		t.Errorf("RunTest() error %q echoes the key", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(queries) != 2 {
		t.Fatalf("the stand-in received %d probes, want 2", len(queries))
	}
	if queries[0].Get("lat") != "0" || queries[0].Get("lon") != "0" {
		t.Errorf("probe query = %v, want the probe's own lat and lon kept beside the key", queries[0])
	}
	for index, header := range headers {
		for name, values := range header {
			for _, value := range values {
				if strings.Contains(value, "owm-") {
					t.Errorf("probe %d sent the key in header %s", index, name)
				}
			}
		}
	}
	if redacted := credentials.Redacted("openWeatherMapApi", fields); redacted["accessToken"] != credentials.RedactedValue {
		t.Errorf("Redacted() = %v, want the key withheld", redacted)
	}
}

// An OpenWeatherMap key is good for the data API alone: not the website, and
// not the other API hosts the same company runs.
func TestAnOpenWeatherMapKeyIsConfinedToTheDataAPIHost(t *testing.T) {
	t.Parallel()
	record := credentials.Record{Type: "openWeatherMapApi", Fields: map[string]string{"accessToken": "k"}}
	if got := credentials.DefaultDomains(record); len(got) != 1 || got[0] != "api.openweathermap.org" {
		t.Fatalf("DefaultDomains() = %v, want exactly api.openweathermap.org", got)
	}
	for _, other := range []string{"openweathermap.org", "pro.openweathermap.org", "tile.openweathermap.org", "home.openweathermap.org"} {
		if record.AllowsHost(other) {
			t.Errorf("AllowsHost(%q) = true, want only api.openweathermap.org", other)
		}
	}
}

// A Supabase key is probed at its own project's REST root, in the apikey
// header and nowhere else: a secret key is not a JWT, so it never rides as a
// bearer token, and the default scope is the project host the owner typed.
func TestTheSupabaseCredentialProbesItsOwnProjectWithTheKeyInApikey(t *testing.T) {
	t.Parallel()
	registered, found := credentials.Default().Get("supabaseApi")
	if !found {
		t.Fatal("supabaseApi is not registered")
	}
	if registered.Test == nil || registered.Test.URL != "{{ host }}/rest/v1/" {
		t.Fatalf("supabaseApi probe = %#v, want the project's REST root", registered.Test)
	}
	if len(registered.Secrets) != 1 || registered.Secrets[0] != "serviceRole" {
		t.Fatalf("Secrets = %v, want the key alone", registered.Secrets)
	}

	var (
		mu      sync.Mutex
		paths   []string
		headers []http.Header
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths, headers = append(paths, r.URL.Path), append(headers, r.Header.Clone())
		mu.Unlock()
		if r.Header.Get("apikey") != "sb_secret_good" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"message":"Invalid API key"}`))
			return
		}
		_, _ = w.Write([]byte(`{"swagger":"2.0"}`))
	}))
	t.Cleanup(server.Close)
	host := strings.Split(endpointOf(t, server.URL), ":")[0]

	fields := map[string]string{"host": server.URL, "serviceRole": "sb_secret_good"}
	if got := credentials.DefaultDomains(credentials.Record{Type: "supabaseApi", Fields: fields}); len(got) != 1 || got[0] != host {
		t.Fatalf("DefaultDomains() = %v, want the project host %s alone", got, host)
	}
	if _, err := credentials.RunTest(context.Background(), registered,
		credentials.Record{Type: "supabaseApi", Fields: fields}, fields, endpointPolicy(t, server.URL)); err != nil {
		t.Fatalf("RunTest() = %v, want the probe to pass", err)
	}
	wrong := map[string]string{"host": server.URL, "serviceRole": "sb_secret_revoked"}
	_, err := credentials.RunTest(context.Background(), registered,
		credentials.Record{Type: "supabaseApi", Fields: wrong}, wrong, endpointPolicy(t, server.URL))
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("RunTest() with a refused key = %v, want the 401 reported", err)
	}
	if strings.Contains(err.Error(), "sb_secret_revoked") {
		t.Errorf("RunTest() error %q echoes the key", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(paths) != 2 || paths[0] != "/rest/v1/" {
		t.Fatalf("the stand-in received %v, want two probes of /rest/v1/", paths)
	}
	if got := headers[0].Get("Authorization"); got != "" {
		t.Errorf("probe sent Authorization %q, want the key in apikey only", got)
	}
	if redacted := credentials.Redacted("supabaseApi", fields); redacted["serviceRole"] != credentials.RedactedValue || redacted["host"] != server.URL {
		t.Errorf("Redacted() = %v, want the key withheld and the host shown", redacted)
	}
}

// An APITemplate.io key is probed by listing one template, sent in the
// X-API-KEY header and nowhere else; a refused key fails the probe without
// the key in the message.
func TestTheAPITemplateIoCredentialProbesWithTheKeyInItsHeader(t *testing.T) {
	t.Parallel()
	registered, found := credentials.Default().Get("apiTemplateIoApi")
	if !found {
		t.Fatal("apiTemplateIoApi is not registered")
	}
	const fixed = "https://rest.apitemplate.io/v2/list-templates?limit=1"
	if registered.Test == nil || registered.Test.URL != fixed {
		t.Fatalf("apiTemplateIoApi probe = %#v, want %s", registered.Test, fixed)
	}
	var (
		mu    sync.Mutex
		paths []string
		keys  []string
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths, keys = append(paths, r.URL.String()), append(keys, r.Header.Get("X-API-KEY"))
		mu.Unlock()
		if r.Header.Get("X-API-KEY") != "tpl-key-1" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"status":"error","message":"Invalid API key"}`))
			return
		}
		_, _ = w.Write([]byte(`{"status":"success","templates":[]}`))
	}))
	t.Cleanup(server.Close)
	probe := registered
	probe.Test = &credentials.TestRequest{URL: strings.Replace(fixed, "https://rest.apitemplate.io", server.URL, 1)}
	host := strings.Split(endpointOf(t, server.URL), ":")[0]

	fields := map[string]string{"apiKey": "tpl-key-1"}
	if _, err := credentials.RunTest(context.Background(), probe,
		credentials.Record{Type: "apiTemplateIoApi", Fields: fields, AllowedDomains: []string{host}}, fields, endpointPolicy(t, server.URL)); err != nil {
		t.Fatalf("RunTest() = %v, want the probe to pass", err)
	}
	wrong := map[string]string{"apiKey": "tpl-revoked-9"}
	_, err := credentials.RunTest(context.Background(), probe,
		credentials.Record{Type: "apiTemplateIoApi", Fields: wrong, AllowedDomains: []string{host}}, wrong, endpointPolicy(t, server.URL))
	if err == nil || !strings.Contains(err.Error(), "401") || strings.Contains(err.Error(), "tpl-revoked-9") {
		t.Fatalf("RunTest() with a refused key = %v, want the 401 reported without the key", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(paths) != 2 || paths[0] != "/v2/list-templates?limit=1" || keys[0] != "tpl-key-1" {
		t.Errorf("probes = %v with keys %v, want the template list signed with X-API-KEY", paths, keys)
	}
	if record := (credentials.Record{Type: "apiTemplateIoApi", Fields: fields}); record.AllowsHost("api.apitemplate.io") || !record.AllowsHost("rest.apitemplate.io") {
		t.Error("the default scope is not the v2 REST host alone")
	}
}
