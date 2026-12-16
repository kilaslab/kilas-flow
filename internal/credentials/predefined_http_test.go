package credentials_test

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/credentials"
)

// The service types an HTTP Request signs with in Predefined Credential Type
// mode: each places its secret exactly where its service reads it, is held to
// that service's hosts, and is never sent over plain http.

func TestTheServiceCredentialsSignTheWayTheirServiceReadsThem(t *testing.T) {
	t.Parallel()
	basic := func(user, password string) string {
		return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+password))
	}
	for _, test := range []struct {
		id      string
		fields  map[string]string
		target  string
		headers map[string]string
	}{
		{"todoistApi", map[string]string{"apiKey": "td-1"}, "https://api.todoist.com/api/v1/tasks",
			map[string]string{"Authorization": "Bearer td-1"}},
		{"googlePalmApi", map[string]string{"apiKey": "AIza-1"}, "https://generativelanguage.googleapis.com/v1beta/models/gemini-2.5-flash:generateContent",
			map[string]string{"X-Goog-Api-Key": "AIza-1", "Authorization": ""}},
		{"virusTotalApi", map[string]string{"accessToken": "vt-1"}, "https://www.virustotal.com/api/v3/files/abc",
			map[string]string{"X-Apikey": "vt-1", "Authorization": ""}},
		// A legacy service_role key is a JWT, sent as apikey and as the
		// bearer token; a secret key is not, and goes in apikey alone.
		{"supabaseApi", map[string]string{"host": "https://proj.supabase.co", "serviceRole": "eyJhbGciOiJIUzI1NiJ9.eyJyb2xlIjoic2VydmljZV9yb2xlIn0.c2ln"}, "https://proj.supabase.co/rest/v1/orders",
			map[string]string{"Apikey": "eyJhbGciOiJIUzI1NiJ9.eyJyb2xlIjoic2VydmljZV9yb2xlIn0.c2ln", "Authorization": "Bearer eyJhbGciOiJIUzI1NiJ9.eyJyb2xlIjoic2VydmljZV9yb2xlIn0.c2ln"}},
		{"supabaseApi", map[string]string{"host": "https://proj.supabase.co", "serviceRole": "sb_secret_1"}, "https://proj.supabase.co/rest/v1/orders",
			map[string]string{"Apikey": "sb_secret_1", "Authorization": ""}},
		{"zendeskApi", map[string]string{"subdomain": "acme", "email": "agent@acme.test", "apiToken": "zd-1"}, "https://acme.zendesk.com/api/v2/tickets.json",
			map[string]string{"Authorization": basic("agent@acme.test/token", "zd-1")}},
		{"notionApi", map[string]string{"apiKey": "ntn_1"}, "https://api.notion.com/v1/databases/x/query",
			map[string]string{"Authorization": "Bearer ntn_1", "Notion-Version": "2022-02-22"}},
		{"cloudflareApi", map[string]string{"apiToken": "cf-1"}, "https://api.cloudflare.com/client/v4/zones",
			map[string]string{"Authorization": "Bearer cf-1"}},
		{"wooCommerceApi", map[string]string{"url": "https://shop.example.test/", "consumerKey": "ck_1", "consumerSecret": "cs_1"}, "https://shop.example.test/wp-json/wc/v3/orders",
			map[string]string{"Authorization": basic("ck_1", "cs_1")}},
	} {
		t.Run(test.id, func(t *testing.T) {
			t.Parallel()
			credentialType, found := credentials.Default().Get(test.id)
			if !found || credentialType.Test == nil || !credentialType.SignsAnyRequest() {
				t.Fatalf("%s is not registered as a signing type with a test", test.id)
			}
			request, err := http.NewRequest(http.MethodGet, test.target+"?page=2", nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := credentials.ApplyAuthentication(request, credentialType, test.fields); err != nil {
				t.Fatalf("ApplyAuthentication() error = %v", err)
			}
			for name, want := range test.headers {
				if got := request.Header.Get(name); got != want {
					t.Errorf("%s = %q, want %q", name, got, want)
				}
			}
			// No type here puts its secret in the URL.
			if request.URL.RawQuery != "page=2" {
				t.Errorf("query = %q, want the request's own query untouched", request.URL.RawQuery)
			}
			// Every secret is declared so the API never returns it.
			for _, secret := range credentialType.Secrets {
				if test.fields[secret] == "" {
					t.Errorf("secret field %q was not exercised", secret)
				}
			}
			record := credentials.Record{Type: test.id, Fields: test.fields}
			if !record.AllowsHost(request.URL.Host) {
				t.Errorf("AllowsHost(%q) = false, want the service's own host allowed (scope %v)", request.URL.Host, record.EffectiveDomains())
			}
			for _, foreign := range []string{"attacker.test", request.URL.Hostname() + ".attacker.test", "evil-" + request.URL.Hostname()} {
				if record.AllowsHost(foreign) {
					t.Errorf("AllowsHost(%q) = true, want a foreign host refused", foreign)
				}
			}
			if record.Unscoped() {
				t.Error("Unscoped() = true, want a default scope")
			}

			// Over plain http the secret is not placed at all.
			plain, _ := http.NewRequest(http.MethodGet, strings.Replace(test.target, "https://", "http://", 1), nil)
			if err := credentials.ApplyAuthentication(plain, credentialType, test.fields); err == nil || !strings.Contains(err.Error(), "https://") {
				t.Fatalf("ApplyAuthentication() over http = %v, want it refused", err)
			}
			if len(plain.Header) != 0 {
				t.Errorf("a refused http request still carries %v", plain.Header)
			}
		})
	}
}

// A request that names its own Notion API version keeps it, whatever case it
// spells the header in; only a request naming none gets the default.
func TestANotionRequestKeepsTheAPIVersionItNames(t *testing.T) {
	t.Parallel()
	notion, _ := credentials.Default().Get("notionApi")
	request, _ := http.NewRequest(http.MethodPost, "https://api.notion.com/v1/pages", nil)
	request.Header.Set("notion-version", "2025-09-03")
	if err := credentials.ApplyAuthentication(request, notion, map[string]string{"apiKey": "ntn_1"}); err != nil {
		t.Fatalf("ApplyAuthentication() error = %v", err)
	}
	if got := request.Header.Values("Notion-Version"); len(got) != 1 || got[0] != "2025-09-03" {
		t.Errorf("Notion-Version = %v, want the request's own 2025-09-03 kept alone", got)
	}
}

// A Zendesk token is held to its own account's subdomain, and a subdomain that
// is not one plain label leaves it with no reachable host rather than a wider
// one: an empty scope would mean any host.
func TestAZendeskTokenStaysOnItsOwnSubdomain(t *testing.T) {
	t.Parallel()
	record := credentials.Record{Type: "zendeskApi", Fields: map[string]string{"subdomain": " Acme ", "email": "a@b.test", "apiToken": "t"}}
	if got := credentials.DefaultDomains(record); len(got) != 1 || got[0] != "acme.zendesk.com" {
		t.Fatalf("DefaultDomains() = %v, want acme.zendesk.com", got)
	}
	for _, other := range []string{"other.zendesk.com", "zendesk.com", "acme.zendesk.com.attacker.test"} {
		if record.AllowsHost(other) {
			t.Errorf("AllowsHost(%q) = true, want only the account's own subdomain", other)
		}
	}
	for _, bad := range []string{"", "*", "a.b", "evil.test/x", "acme.zendesk.com", "-acme", "acme_1", "x y"} {
		broken := credentials.Record{Type: "zendeskApi", Fields: map[string]string{"subdomain": bad}}
		scope := broken.EffectiveDomains()
		if len(scope) == 0 || broken.Unscoped() {
			t.Errorf("subdomain %q: scope %v, want a scope that admits nothing, never an empty one", bad, scope)
		}
		for _, host := range []string{"acme.zendesk.com", "b.zendesk.com", "evil.test", "x.zendesk.com"} {
			if broken.AllowsHost(host) {
				t.Errorf("subdomain %q admits %q", bad, host)
			}
		}
	}
	// Moving the subdomain moves where the token goes, so it must be typed again.
	before := credentials.Record{Type: "zendeskApi", Fields: map[string]string{"subdomain": "acme", "email": "a@b.test", "apiToken": "t"}}
	after := credentials.Record{Type: "zendeskApi", Fields: map[string]string{"subdomain": "attacker", "email": "a@b.test", "apiToken": "t"}}
	if err := credentials.RequireSecretsOnNewTarget(before, after, map[string]string{"subdomain": "attacker"}); err == nil {
		t.Error("moving the subdomain kept the stored token")
	}
}

// A Supabase key goes to the project host its credential names, over https,
// or over http only to a Supabase on this machine.
func TestASupabaseKeyStaysOnItsProjectOverHTTPS(t *testing.T) {
	t.Parallel()
	supabase, _ := credentials.Default().Get("supabaseApi")
	fields := map[string]string{"host": "https://proj.supabase.co", "serviceRole": "k"}
	record := credentials.Record{Type: "supabaseApi", Fields: fields}
	if record.AllowsHost("other.supabase.co") || record.AllowsHost("supabase.co") {
		t.Errorf("scope = %v, want the project's own host only", record.EffectiveDomains())
	}
	local, _ := http.NewRequest(http.MethodGet, "http://localhost:54321/rest/v1/orders", nil)
	if err := credentials.ApplyAuthentication(local, supabase, map[string]string{"host": "http://localhost:54321", "serviceRole": "k"}); err != nil {
		t.Errorf("a local Supabase over http was refused: %v", err)
	}
	remote, _ := http.NewRequest(http.MethodGet, "http://db.example.test/rest/v1/orders", nil)
	if err := credentials.ApplyAuthentication(remote, supabase, map[string]string{"host": "http://db.example.test", "serviceRole": "k"}); err == nil {
		t.Error("a remote Supabase over http was signed")
	}
}

// Plain http is allowed only to exactly localhost or a loopback address. A
// name under .localhost is left to the resolver, which may send it anywhere.
func TestPlainHTTPIsSignedOnlyForLocalhostAndLoopbackAddresses(t *testing.T) {
	t.Parallel()
	supabase, _ := credentials.Default().Get("supabaseApi")
	for host, allowed := range map[string]bool{
		"localhost": true, "LOCALHOST.": true, "127.0.0.1": true, "127.5.6.7": true, "[::1]": true,
		"db.localhost": false, "localhost.example.test": false, "10.0.0.1": false, "[::2]": false, "128.0.0.1": false,
	} {
		request, _ := http.NewRequest(http.MethodGet, "http://"+host+":54321/rest/v1/orders", nil)
		err := credentials.ApplyAuthentication(request, supabase, map[string]string{"host": "http://" + host + ":54321", "serviceRole": "k"})
		if allowed && err != nil {
			t.Errorf("http to %s refused: %v", host, err)
		}
		if !allowed && (err == nil || request.Header.Get("apikey") != "") {
			t.Errorf("http to %s was signed", host)
		}
	}
}

type headerRecorder struct {
	mu      sync.Mutex
	request *http.Request
}

func (recorder *headerRecorder) server(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		recorder.mu.Lock()
		recorder.request = r.Clone(context.Background())
		recorder.mu.Unlock()
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(server.Close)
	return server
}

// The probes of the two types that name their own host reach that host with
// the request a node would send. The rest probe fixed vendor hosts, which
// their scope allows and nothing here can stand in for.
func TestTheServiceCredentialTestsProbeTheirOwnHost(t *testing.T) {
	t.Parallel()
	t.Run("supabase", func(t *testing.T) {
		t.Parallel()
		recorder := &headerRecorder{}
		server := recorder.server(t)
		supabase, _ := credentials.Default().Get("supabaseApi")
		fields := map[string]string{"host": server.URL + "/", "serviceRole": "eyJhbGciOiJIUzI1NiJ9.eyJyb2xlIjoic2VydmljZV9yb2xlIn0.c2ln"}
		if _, err := credentials.RunTest(context.Background(), supabase, credentials.Record{Type: "supabaseApi", Fields: fields}, fields, endpointPolicy(t, server.URL)); err != nil {
			t.Fatalf("RunTest() error = %v", err)
		}
		got := recorder.request
		if got.Method != http.MethodGet || got.URL.Path != "/rest/v1/" || got.Header.Get("apikey") != "eyJhbGciOiJIUzI1NiJ9.eyJyb2xlIjoic2VydmljZV9yb2xlIn0.c2ln" || got.Header.Get("Authorization") != "Bearer eyJhbGciOiJIUzI1NiJ9.eyJyb2xlIjoic2VydmljZV9yb2xlIn0.c2ln" {
			t.Fatalf("probe = %s %s %v", got.Method, got.URL, got.Header)
		}
	})
	t.Run("gemini native", func(t *testing.T) {
		t.Parallel()
		recorder := &headerRecorder{}
		server := recorder.server(t)
		palm, _ := credentials.Default().Get("googlePalmApi")
		fields := map[string]string{"host": server.URL, "apiKey": "AIza-2"}
		// Another host needs Allowed domains, as the field says.
		if _, err := credentials.RunTest(context.Background(), palm, credentials.Record{Type: "googlePalmApi", Fields: fields}, fields, endpointPolicy(t, server.URL)); err == nil {
			t.Fatal("RunTest() reached a host outside generativelanguage.googleapis.com with no Allowed domains")
		}
		if recorder.request != nil {
			t.Fatal("the key reached a host outside its scope")
		}
		record := credentials.Record{Type: "googlePalmApi", Fields: fields, AllowedDomains: []string{"127.0.0.1"}}
		if _, err := credentials.RunTest(context.Background(), palm, record, fields, endpointPolicy(t, server.URL)); err != nil {
			t.Fatalf("RunTest() error = %v", err)
		}
		got := recorder.request
		if got.URL.Path != "/v1beta/models" || got.URL.RawQuery != "pageSize=1" || got.Header.Get("x-goog-api-key") != "AIza-2" {
			t.Fatalf("probe = %s %v", got.URL, got.Header)
		}
	})
	for id, want := range map[string]string{
		"todoistApi":     "https://api.todoist.com/api/v1/labels",
		"virusTotalApi":  "https://www.virustotal.com/api/v3/popular_threat_categories",
		"zendeskApi":     "https://{{ subdomain }}.zendesk.com/api/v2/users/me.json",
		"notionApi":      "https://api.notion.com/v1/users/me",
		"cloudflareApi":  "https://api.cloudflare.com/client/v4/user/tokens/verify",
		"wooCommerceApi": "{{ url }}/wp-json/wc/v3/products?per_page=1",
	} {
		credentialType, _ := credentials.Default().Get(id)
		if credentialType.Test == nil || credentialType.Test.URL != want || credentialType.Test.Method != "" {
			t.Errorf("%s probe = %+v, want GET %s", id, credentialType.Test, want)
		}
	}
}

// Cloudflare's token check answers only for a user token, so an account-owned
// token is judged by the account list instead; a token neither accepts fails.
func TestACloudflareTestAcceptsUserAndAccountOwnedTokens(t *testing.T) {
	t.Parallel()
	cloudflare, _ := credentials.Default().Get("cloudflareApi")
	const vendor = "https://api.cloudflare.com"
	if cloudflare.Test.URL != vendor+"/client/v4/user/tokens/verify" || cloudflare.Test.FallbackURL != vendor+"/client/v4/accounts?per_page=1" {
		t.Fatalf("cloudflareApi probe = %+v", cloudflare.Test)
	}
	var mu sync.Mutex
	var paths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.RequestURI())
		mu.Unlock()
		token := r.Header.Get("Authorization")
		switch {
		case r.URL.Path == "/client/v4/user/tokens/verify" && token == "Bearer user-token":
			_, _ = w.Write([]byte(`{"success":true}`))
		case r.URL.Path == "/client/v4/user/tokens/verify":
			w.WriteHeader(http.StatusUnauthorized)
		case r.URL.Path == "/client/v4/accounts" && (token == "Bearer user-token" || token == "Bearer account-token"):
			_, _ = w.Write([]byte(`{"success":true,"result":[]}`))
		default:
			w.WriteHeader(http.StatusForbidden)
		}
	}))
	t.Cleanup(server.Close)
	// The same probes, pointed at the stand-in server.
	local := cloudflare
	test := *cloudflare.Test
	test.URL = strings.Replace(test.URL, vendor, server.URL, 1)
	test.FallbackURL = strings.Replace(test.FallbackURL, vendor, server.URL, 1)
	local.Test = &test
	probe := func(token string) ([]string, error) {
		mu.Lock()
		paths = nil
		mu.Unlock()
		fields := map[string]string{"apiToken": token}
		record := credentials.Record{Type: "cloudflareApi", Fields: fields, AllowedDomains: []string{"127.0.0.1"}}
		_, err := credentials.RunTest(context.Background(), local, record, fields, endpointPolicy(t, server.URL))
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), paths...), err
	}
	if got, err := probe("user-token"); err != nil || len(got) != 1 {
		t.Errorf("user token: requests %v, error %v; want one passing token check", got, err)
	}
	if got, err := probe("account-token"); err != nil || len(got) != 2 || got[1] != "/client/v4/accounts?per_page=1" {
		t.Errorf("account-owned token: requests %v, error %v; want the token check then a passing account list", got, err)
	}
	if got, err := probe("unknown-token"); err == nil || len(got) != 2 {
		t.Errorf("unknown token: requests %v, error %v; want both probes tried and a failure", got, err)
	}
}

// n8n's generic Google type and its Google Ads type sign with the access
// token Connect stored. Google Ads also needs its developer token, added only
// to a request that does not set one and never as an empty header. Neither
// has a test probe: no single call answers under every scope, and the Ads
// API pins a version Google retires.
func TestTheGenericAndAdsGoogleTypesSignWithTheirToken(t *testing.T) {
	t.Parallel()
	for _, id := range []string{credentials.GoogleOAuth2Type, credentials.GoogleAdsOAuthType} {
		credentialType, found := credentials.Default().Get(id)
		if !found || !credentialType.SignsAnyRequest() {
			t.Fatalf("%s is not a signing type", id)
		}
		if credentialType.Test != nil {
			t.Errorf("%s has a test probe %+v, want none", id, credentialType.Test)
		}
		if !credentials.IsGoogleOAuth(id) || !credentials.IsConnectOAuth(id) {
			t.Errorf("%s does not sign in through Google's Connect", id)
		}
		record := credentials.Record{Type: id}
		if !record.AllowsHost("googleads.googleapis.com") || record.AllowsHost("ads.attacker.test") {
			t.Errorf("%s scope = %v, want Google's API hosts only", id, record.EffectiveDomains())
		}
	}
	if got := credentials.GoogleDefaultScope(credentials.GoogleOAuth2Type); got != "" {
		t.Errorf("generic default scope = %q, want none: the owner names it", got)
	}

	ads, _ := credentials.Default().Get(credentials.GoogleAdsOAuthType)
	fields := map[string]string{"access_token": "ya29.ads", "developerToken": "dev-1"}
	sign := func(header http.Header, fields map[string]string) *http.Request {
		t.Helper()
		request, _ := http.NewRequest(http.MethodPost, "https://googleads.googleapis.com/v22/customers/1/googleAds:search", nil)
		for name, values := range header {
			request.Header[name] = values
		}
		if err := credentials.ApplyAuthentication(request, ads, fields); err != nil {
			t.Fatalf("ApplyAuthentication() error = %v", err)
		}
		return request
	}
	plain := sign(nil, fields)
	if plain.Header.Get("Authorization") != "Bearer ya29.ads" || plain.Header.Get("developer-token") != "dev-1" {
		t.Errorf("headers = %v, want the bearer token and the developer token", plain.Header)
	}
	own := sign(http.Header{"Developer-Token": {"from-node"}}, fields)
	if got := own.Header.Values("developer-token"); len(got) != 1 || got[0] != "from-node" {
		t.Errorf("developer-token = %v, want the request's own kept", got)
	}
	empty := sign(nil, map[string]string{"access_token": "ya29.ads", "developerToken": "  "})
	if _, present := empty.Header["Developer-Token"]; present {
		t.Errorf("an empty developer token was sent as %q", empty.Header.Get("developer-token"))
	}
}

// A WooCommerce key goes only to the store its credential names.
func TestAWooCommerceKeyStaysOnItsStore(t *testing.T) {
	t.Parallel()
	record := credentials.Record{Type: "wooCommerceApi", Fields: map[string]string{"url": "https://shop.example.test/store"}}
	if !record.AllowsHost("shop.example.test") {
		t.Errorf("AllowsHost(shop.example.test) = false, scope %v", record.EffectiveDomains())
	}
	for _, other := range []string{"example.test", "other.example.test", "shop.example.test.attacker.test"} {
		if record.AllowsHost(other) {
			t.Errorf("AllowsHost(%q) = true, want refused", other)
		}
	}
	before := credentials.Record{Type: "wooCommerceApi", Fields: map[string]string{"url": "https://shop.example.test", "consumerKey": "ck", "consumerSecret": "cs"}}
	after := credentials.Record{Type: "wooCommerceApi", Fields: map[string]string{"url": "https://attacker.test", "consumerKey": "ck", "consumerSecret": "cs"}}
	if err := credentials.RequireSecretsOnNewTarget(before, after, map[string]string{"url": "https://attacker.test"}); err == nil {
		t.Error("moving the store kept its key, want the key asked for again")
	}
}
